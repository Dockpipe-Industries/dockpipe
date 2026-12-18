#include "LocalWorkerDialog.h"

#include "HardwareKeyDialog.h"
#include <QDialogButtonBox>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QVBoxLayout>

LocalWorkerDialog::LocalWorkerDialog(QWidget *parent, QString binary, QString address, QString node, bool paired)
    : ResponsiveDialog(parent), m_binary(std::move(binary)), m_address(std::move(address))
{
    setWindowTitle(tr("Enable this computer as a worker"));
    setObjectName("localWorkerDialog");
    auto *layout = new QVBoxLayout(this);
    auto *summary = new QLabel(tr("This computer manages %1. It can also run a background worker. "
                                  "Existing permissions stay in place. New workers start without file, shell or workflow access.").arg(m_address));
    summary->setTextFormat(Qt::PlainText);
    summary->setWordWrap(true);
    layout->addWidget(summary);
    m_node = new QLineEdit(node);
    m_node->setReadOnly(paired);
    auto *label = new QLabel(tr("&Worker name"));
    label->setBuddy(m_node);
    layout->addWidget(label);
    layout->addWidget(m_node);
    m_status = new QLabel;
    m_status->setTextFormat(Qt::PlainText);
    m_status->setWordWrap(true);
    layout->addWidget(m_status, 1);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    m_action = buttons->addButton(tr("Continue"), QDialogButtonBox::ActionRole);
    m_action->setObjectName("localWorkerAction");
    layout->addWidget(buttons);
    connect(buttons, &QDialogButtonBox::rejected, this, &QDialog::reject);
    connect(m_action, &QPushButton::clicked, this, [this] {
        if (m_next)
            (this->*m_next)();
        else
            accept();
    });

    auto *key = new HardwareKeyDialog(this);
    connect(&m_broker, &RemoteCommand::hardwareKeyPrompt, key, [key](const QJsonObject &prompt) {
        key->showPrompt(prompt);
        key->open();
    });
    connect(&m_broker, &RemoteCommand::hardwareKeyStatus, key, &HardwareKeyDialog::showStatus);
    connect(key, &HardwareKeyDialog::responseReady, &m_broker, &RemoteCommand::submitHardwareKeyResponse);
    connect(key, &QDialog::rejected, &m_broker, &RemoteCommand::cancel);
    connect(&m_broker, &RemoteCommand::busyChanged, key, [key](bool busy) {
        if (!busy && key->isVisible())
            key->accept();
    });
    connect(&m_broker, &RemoteCommand::output, this, [this](const QString &message) {
        m_diagnostic = message.trimmed().right(320);
    });
    connect(&m_broker, &RemoteCommand::hardwareKeyUnavailable, this, [this] {
        m_diagnostic = tr("Connect your registered security key and retry.");
    });
    connect(&m_request, &RemoteCommand::standardOutput, this, [this](const QByteArray &line) {
        const auto event = QJsonDocument::fromJson(line).object();
        if (event.value("status") != "pending" || event.value("node").toString() != m_node->text())
            return;

        m_code = event.value("code").toString();
        if (!m_code.isEmpty())
            reviewRequest();
    });
    if (paired)
        showAction(tr("This computer is paired. Enable its worker and install the background service?"),
                   tr("Enable worker"), &LocalWorkerDialog::enableWorker);
    else
        showAction(tr("Open pairing for 15 minutes and request approval here. You’ll confirm with your security key before installation."),
                   tr("Start pairing"), &LocalWorkerDialog::startPairing);
    setResponsiveLayout(QSize(560, 350), [](bool) {});
}

void LocalWorkerDialog::showAction(const QString &message, const QString &label, Action action)
{
    m_status->setText(message);
    m_action->setText(label);
    m_action->setEnabled(true);
    m_next = action;
}

void LocalWorkerDialog::run(QStringList arguments, const QString &progress, std::function<void(const QByteArray &)> success)
{
    if (m_broker.busy())
        return;

    m_action->setEnabled(false);
    m_status->setText(progress);
    m_diagnostic.clear();
    arguments.prepend("remote");
    arguments << "--auth" << "auto";
    const auto requestedCode = m_code;
    m_broker.run(m_binary, arguments, [this, success, requestedCode](bool ok, const QByteArray &output) {
        if (m_pairingResult != PairingResult::Waiting) {
            finishPairing(m_pairingResult == PairingResult::Approved);
            return;
        }

        if (!m_code.isEmpty() && m_code != requestedCode) {
            reviewRequest();
            return;
        }

        if (!ok) {
            m_status->setText(tr("Could not finish this step. %1").arg(m_diagnostic));
            m_action->setEnabled(true);
            return;
        }

        success(output);
    }, 240000);
}

void LocalWorkerDialog::startPairing()
{
    m_node->setText(m_node->text().trimmed());
    if (m_node->text().isEmpty()) {
        m_status->setText(tr("Enter a worker name."));
        return;
    }

    run({"pairing-open"}, tr("Opening pairing…"), [this](const QByteArray &) {
        m_node->setReadOnly(true);
        m_status->setText(tr("Waiting for the local pairing request…"));
        m_request.run(m_binary, {"remote", "pair", "--endpoint", m_address, "--node", m_node->text()},
                      [this](bool ok, const QByteArray &) {
            finishPairing(ok);
        }, 16 * 60 * 1000);
    });
}

void LocalWorkerDialog::finishPairing(bool approved)
{
    m_code.clear();
    if (m_broker.busy()) {
        m_pairingResult = approved ? PairingResult::Approved : PairingResult::Failed;
        if (!approved)
            m_broker.cancel();
        return;
    }

    m_pairingResult = PairingResult::Waiting;
    if (approved) {
        showAction(tr("Pairing confirmed. Enable the local worker and install its service?"),
                   tr("Enable worker"), &LocalWorkerDialog::enableWorker);
    } else {
        showAction(tr("Pairing did not finish. Check the network address and retry with the same name."),
                   tr("Retry pairing"), &LocalWorkerDialog::startPairing);
    }
}

void LocalWorkerDialog::reviewRequest()
{
    m_next = &LocalWorkerDialog::reviewRequest;
    m_action->setText(tr("Check again"));
    const auto code = m_code;
    run({"pairings"}, tr("Checking the request against this broker…"), [this, code](const QByteArray &output) {
        if (code.isEmpty() || code != m_code)
            return;

        const auto pending = QJsonDocument::fromJson(output).array();
        for (const auto &value : pending) {
            const auto request = value.toObject();
            if (request.value("status") != "pending" || request.value("node").toString() != m_node->text()
                || request.value("code").toString() != code || request.contains("client"))
                continue;

            showAction(tr("Both sides show %1 for %2. Approve this computer with your security key?").arg(code, m_node->text()),
                       tr("Approve with security key"), &LocalWorkerDialog::approveRequest);
            return;
        }

        showAction(tr("No matching worker request on this broker. No access was granted."),
                   tr("Check again"), &LocalWorkerDialog::reviewRequest);
    });
}

void LocalWorkerDialog::approveRequest()
{
    if (m_code.isEmpty() || !m_request.busy())
        return;

    run({"approve", "--code", m_code, "--interaction", "gui"}, tr("Waiting for security key approval…"),
        [this](const QByteArray &) {
            m_status->setText(tr("Waiting for this computer to confirm pairing…"));
        });
}

void LocalWorkerDialog::enableWorker()
{
    run({"enable-local-worker", "--node", m_node->text()}, tr("Checking the approved worker identity…"),
        [this](const QByteArray &) {
            m_next = &LocalWorkerDialog::installService;
            m_action->setText(tr("Retry installation"));
            installService();
        });
}

void LocalWorkerDialog::installService()
{
    run({"service", "--role", "worker"}, tr("Installing the worker service…"), [this](const QByteArray &) {
        showAction(tr("Worker startup requested. Use Manage access to enable Terminal separately. Review device permissions before granting access."),
                   tr("Done"), nullptr);
    });
}
