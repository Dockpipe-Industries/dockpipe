#pragma once

#include "DockpipeChoices.h"
#include "RemoteCommand.h"

#include <QJsonDocument>
#include <QLabel>
#include <QMessageBox>
#include <QPointer>
#include <QPushButton>
#include <QVBoxLayout>

// Each registration owns its health query. Recovery occupies the shared action
// slot until the exact request is rejected or applied and checked again.
class BrokerTunnelPanel final : public QWidget {
    Q_OBJECT

public:
    BrokerTunnelPanel(const QString &directory, const QString &endpoint, RemoteCommand &actions)
        : m_directory(directory), m_endpoint(endpoint), m_actions(&actions)
    {
        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);
        m_health = new QLabel(tr("Checking tunnel health…"));
        m_health->setObjectName("brokerTunnelHealth");
        m_health->setTextFormat(Qt::PlainText);
        m_health->setWordWrap(true);
        m_health->setTextInteractionFlags(Qt::TextSelectableByMouse);
        layout->addWidget(m_health);

        m_result = new QLabel;
        m_result->setObjectName("tunnelRecoveryResult");
        m_result->setTextFormat(Qt::PlainText);
        m_result->setWordWrap(true);
        m_result->hide();
        layout->addWidget(m_result);

        m_recover = new QPushButton(tr("Recover tunnel…"));
        m_recover->setObjectName("recoverBrokerTunnel");
        m_recover->setAccessibleName(tr("Recover tunnel for %1").arg(directory));
        m_recover->hide();
        layout->addWidget(m_recover, 0, Qt::AlignLeft);
        connect(&actions, &RemoteCommand::busyChanged, m_recover, &QPushButton::setDisabled);
        connect(m_recover, &QPushButton::clicked, this, [this] { previewRecovery(); });

        m_program = DockpipeChoices::operatorDockpipeBinary();
        connect(&m_command, &RemoteCommand::output, this, [this](const QString &text) {
            m_diagnostic = (m_diagnostic + text).right(2048);
        });
    }

protected:
    void showEvent(QShowEvent *event) override
    {
        QWidget::showEvent(event);
        if (!m_checked) {
            m_checked = true;
            checkHealth();
        }
    }

private:
    void checkHealth()
    {
        m_recover->hide();
        m_health->setText(tr("Checking tunnel health…"));
        if (m_program.isEmpty()) {
            m_health->setText(tr("Tunnel health unavailable. Check the Dockpipe CLI."));
            return;
        }

        m_command.runBounded(m_program, {"remote", "tunnel-health", "--state", m_directory, "--auth", "never"},
            [this](bool ok, const QByteArray &output) {
                const auto health = QJsonDocument::fromJson(output).object();
                const QString connector = health.value("connector").toString();
                const QString reachability = health.value("public").toString();
                if (!ok || connector.isEmpty() || reachability.isEmpty()) {
                    m_health->setText(tr("Tunnel health unavailable. Check remote access and refresh to retry."));
                } else {
                    QStringList lines;
                    if (reachability != "verified" && connector != "unconfigured")
                        lines << tr("Warning — public access to this broker is unverified. Workers may be unable to connect.");

                    lines << tr("Tunnel connector: %1").arg(connector);
                    lines << tr("Signed public check: %1").arg(reachability);
                    const QString last = health.value("last_verified").toString();
                    lines << tr("Last verified: %1").arg(last.isEmpty() ? tr("Never") : last);
                    const int workers = health.value("live_workers").toInt(-1);
                    lines << tr("Live workers: %1").arg(workers < 0 ? tr("Unknown") : QString::number(workers));
                    const QString failure = health.value("failure").toString();
                    if (!failure.isEmpty())
                        lines << tr("Failure: %1").arg(failure);
                    m_health->setText(lines.join(QLatin1Char('\n')));
                    m_recover->setVisible(health.value("can_recover").toBool());
                }

                if (m_recovering)
                    finishRecovery();
                else
                    m_recover->setEnabled(m_actions && !m_actions->busy());
            }, 45000, 64 * 1024);
    }

    void previewRecovery()
    {
        if (m_command.busy() || !m_actions || !m_actions->trackExternalOperation(this, [this] {
                if (m_confirmation)
                    m_confirmation->reject();
                else
                    m_command.cancel();
            }))
            return;

        m_recovering = true;
        m_result->setText(tr("Preparing recovery preview…"));
        m_result->show();
        m_command.runBounded(m_program, {"remote", "tunnel-recover", "--state", m_directory, "--dry-run", "--auth", "auto"},
            [this](bool ok, const QByteArray &output) {
                const auto preview = QJsonDocument::fromJson(output).object();
                const QString id = preview.value("id").toString();
                const QString summary = preview.value("summary").toString();
                if (!ok || id.trimmed().isEmpty() || summary.trimmed().isEmpty()) {
                    m_result->setText(tr("Recovery preview unavailable. No changes were requested."));
                    checkHealth();
                    return;
                }

                m_result->setText(tr("Waiting for approval."));
                const QString message = tr("Broker: %1\nState directory: %2\n\n%3\n\n"
                                           "Recovery may interrupt connections. Apply this request and check signed public access?")
                    .arg(m_endpoint, m_directory, summary);
                auto *dialog = new QMessageBox(QMessageBox::Warning, tr("Recover tunnel"), message,
                                               QMessageBox::Yes | QMessageBox::No, this);
                dialog->setObjectName(QStringLiteral("brokerTunnelRecoveryConfirmation"));
                m_confirmation = dialog;
                dialog->setAttribute(Qt::WA_DeleteOnClose);
                dialog->setTextFormat(Qt::PlainText);
                dialog->setDefaultButton(QMessageBox::No);
                connect(dialog, &QDialog::finished, this, [this, id](int answer) {
                    m_confirmation.clear();
                    if (answer != QMessageBox::Yes) {
                        m_result->setText(tr("Recovery cancelled."));
                        finishRecovery();
                        return;
                    }
                    applyRecovery(id);
                }, Qt::SingleShotConnection);
                dialog->open();
            }, 150000, 64 * 1024);
    }

    void applyRecovery(const QString &id)
    {
        m_diagnostic.clear();
        m_result->setText(tr("Recovering tunnel and verifying public access…"));
        m_command.runBounded(m_program, {"remote", "tunnel-recover", "--state", m_directory,
                                         "--approve", id, "--auth", "auto"},
            [this, id](bool ok, const QByteArray &output) {
                if (ok) {
                    m_result->setText(tr("Recovery request completed."));
                } else {
                    const QString detail = (m_diagnostic + QString::fromUtf8(output)).trimmed().right(2048);
                    m_result->setText(tr("Recovery %1 could not be confirmed. Check the current health before retrying.\n%2")
                                          .arg(id, detail));
                }
                checkHealth();
            }, 270000, 64 * 1024);
    }

    void finishRecovery()
    {
        m_recovering = false;
        if (m_actions)
            m_actions->completeExternalOperation();
    }

    const QString m_directory;
    const QString m_endpoint;
    QString m_program;
    QPointer<RemoteCommand> m_actions;
    RemoteCommand m_command;
    QPointer<QMessageBox> m_confirmation;
    QLabel *m_health = nullptr;
    QLabel *m_result = nullptr;
    QPushButton *m_recover = nullptr;
    QString m_diagnostic;
    bool m_checked = false;
    bool m_recovering = false;
};
