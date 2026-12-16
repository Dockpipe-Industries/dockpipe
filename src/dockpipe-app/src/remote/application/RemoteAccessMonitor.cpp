#include "RemoteAccessMonitor.h"

#include "DockpipeChoices.h"
#include "HardwareKeyDialog.h"
#include "RemoteSignInDialogs.h"

#include <QApplication>
#include <QGuiApplication>
#include <QJsonDocument>
#include <QJsonObject>

RemoteAccessMonitor::RemoteAccessMonitor(QObject *parent)
    : QObject(parent), m_command(this)
{
    // One status child at a time, with a 30-second deadline and RemoteCommand's
    // existing 20 MiB output budget. Stop periodic work with the owning window.
    m_pollTimer.setInterval(15000);
    connect(&m_pollTimer, &QTimer::timeout, this, [this]() {
        if (QGuiApplication::applicationState() == Qt::ApplicationActive)
            refresh();
    });
    if (auto *application = qobject_cast<QGuiApplication *>(QCoreApplication::instance())) {
        connect(application, &QGuiApplication::applicationStateChanged, this,
                [this](Qt::ApplicationState state) {
            if (state == Qt::ApplicationActive)
                refresh();
        });
    }
    connect(&m_command, &RemoteCommand::output, this, &RemoteAccessMonitor::appendDiagnostics);
    const auto closeKeyDialog = [this] {
        if (m_hardwareKeyDialog) {
            m_hardwareKeyDialog->accept();
            m_hardwareKeyDialog.clear();
        }
    };
    connect(&m_command, &RemoteCommand::browserSignInRequested, this, closeKeyDialog);
    connect(&m_command, &RemoteCommand::builtinSignInRequested, this, closeKeyDialog);
    bindRemoteBrowserSignIn(m_command);
    connect(&m_command, &RemoteCommand::hardwareKeyPrompt, this, [this](const QJsonObject &prompt) {
        if (!m_unlocking)
            return;

        if (!m_hardwareKeyDialog) {
            auto *dialog = new HardwareKeyDialog(QApplication::activeWindow());
            m_hardwareKeyDialog = dialog;
            dialog->setAttribute(Qt::WA_DeleteOnClose);
            connect(dialog, &QDialog::rejected, this, &RemoteAccessMonitor::cancelUnlock);
            connect(dialog, &HardwareKeyDialog::responseReady,
                    &m_command, &RemoteCommand::submitHardwareKeyResponse);
        }

        m_hardwareKeyDialog->showPrompt(prompt);
        m_hardwareKeyDialog->open();
    });
    connect(&m_command, &RemoteCommand::hardwareKeyStatus, this, [this](const QString &message) {
        if (m_hardwareKeyDialog)
            m_hardwareKeyDialog->showStatus(message);
    });
    connect(&m_command, &RemoteCommand::busyChanged, this, [this](bool busy) {
        if (!busy && m_hardwareKeyDialog) {
            m_hardwareKeyDialog->accept();
            m_hardwareKeyDialog.clear();
        }
    });
    connect(this, &RemoteAccessMonitor::changed, this, [this] {
        if (!m_busy && m_refreshPending) {
            m_refreshPending = false;
            QTimer::singleShot(0, this, &RemoteAccessMonitor::refresh);
        }
    });
    m_pollTimer.start();
    QTimer::singleShot(0, this, &RemoteAccessMonitor::refresh);
}

RemoteAccessMonitor::~RemoteAccessMonitor()
{
    if (m_hardwareKeyDialog)
        m_hardwareKeyDialog->accept();
}

RemoteAccessMonitor::State RemoteAccessMonitor::state() const
{
    return m_state;
}

QString RemoteAccessMonitor::detail() const
{
    QString summary;
    switch (m_state) {
    case State::Inactive:
        return tr("This computer has no operator connection to unlock.");
    case State::Checking:
        summary = tr("Checking remote access security…");
        break;
    case State::Unlocked:
        summary = m_scopedClient ? tr("Signed in with scoped access.") : tr("Remote access is unlocked.");
        break;
    case State::Locked:
        summary = m_scopedClient ? tr("Sign in to continue.") : tr("Remote access is locked. Authenticate to continue.");
        break;
    case State::Unavailable:
        summary = tr("Remote access security is unavailable.");
        break;
    }
    if (!m_detail.isEmpty())
        summary += QLatin1Char('\n') + m_detail;
    if (!m_unlockError.isEmpty())
        summary += QLatin1Char('\n') + m_unlockError;
    return summary;
}

bool RemoteAccessMonitor::busy() const
{
    return m_busy;
}

bool RemoteAccessMonitor::needsOperatorAccess(const QJsonObject &info)
{
    if (!info.value("scoped_endpoint").toString().isEmpty())
        return true;

    const auto broker = info.value("broker").toObject();
    if (broker.isEmpty())
        return false;

    const auto service = broker.value("service").toObject();
    return broker.value("mode").toString() != "local" || broker.value("broker_active").toBool()
        || service.value("state").toString() != "missing";
}

void RemoteAccessMonitor::rolesChanged()
{
    if (m_busy) {
        m_refreshPending = true;
        return;
    }
    refresh();
}

void RemoteAccessMonitor::refresh()
{
    if (m_busy)
        return;

    QString error;
    const QString program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        setUnavailable(error);
        emit changed();
        return;
    }

    m_busy = true;
    m_diagnostics.clear();
    emit changed();
    m_command.run(program, {"remote", "info", "--auth", "never"},
                  [this](bool succeeded, const QByteArray &output) {
        const auto document = QJsonDocument::fromJson(output);
        if (!succeeded || !document.isObject()) {
            setUnavailable(tr("Could not read the remote connection configuration. %1")
                               .arg(QString::fromUtf8(m_diagnostics).trimmed()).trimmed());
            m_pollTimer.start();
        } else if (needsOperatorAccess(document.object())) {
            m_pollTimer.start();
            refreshStatus();
            return;
        } else {
            m_pollTimer.stop();
            m_state = State::Inactive;
            m_detail.clear();
            m_networkAccount.clear();
            m_unlockError.clear();
            m_scopedClient = false;
        }
        m_busy = false;
        emit changed();
    }, 30000);
}

void RemoteAccessMonitor::refreshStatus(bool finishingUnlock, bool unlockSucceeded)
{
    QString error;
    const QString program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        m_busy = false;
        m_unlocking = false;
        setUnavailable(error);
        emit changed();
        if (finishingUnlock)
            emit unlockFinished(false);
        return;
    }

    m_busy = true;
    m_diagnostics.clear();
    emit changed();
    m_command.run(program,
                  {QStringLiteral("remote"), QStringLiteral("security-status"),
                   QStringLiteral("--auth"), QStringLiteral("never")},
                  [this, finishingUnlock, unlockSucceeded](bool succeeded, const QByteArray &output) {
        applyStatus(succeeded, output);
        m_busy = false;
        m_unlocking = false;
        emit changed();
        if (finishingUnlock)
            emit unlockFinished(unlockSucceeded && m_state == State::Unlocked);
    }, 30000);
}

void RemoteAccessMonitor::unlock()
{
    if (m_busy || m_state == State::Inactive)
        return;

    QString error;
    const QString program = DockpipeChoices::operatorDockpipeBinary(&error);
    m_unlockError.clear();
    if (program.isEmpty()) {
        setUnavailable(error);
        emit changed();
        emit unlockFinished(false);
        return;
    }

    m_busy = true;
    m_unlocking = true;
    m_diagnostics.clear();
    emit changed();
    QStringList arguments{QStringLiteral("remote"), QStringLiteral("unlock"),
                          QStringLiteral("--auth"), QStringLiteral("auto")};
    if (m_scopedClient)
        arguments << QStringLiteral("--interaction") << QStringLiteral("gui");

    m_command.run(program, arguments, [this](bool succeeded, const QByteArray &) {
        m_unlocking = false;
        if (!succeeded) {
            m_unlockError = m_scopedClient
                ? tr("Sign-in was not completed. Check Settings → Security for details.")
                : tr("Unlock was not completed. %1").arg(QString::fromUtf8(m_diagnostics).trimmed()).trimmed();
        }
        // Always reconcile authority state, including a dismissed native prompt.
        // Authentication is never retried automatically.
        refreshStatus(true, succeeded);
    }, m_scopedClient ? 450000 : 150000);
}

void RemoteAccessMonitor::cancelUnlock()
{
    if (m_unlocking && m_command.busy())
        m_command.cancel();
}

void RemoteAccessMonitor::applyStatus(bool succeeded, const QByteArray &output)
{
    if (!succeeded) {
        setUnavailable(tr("Dockpipe could not read the remote access security status. %1")
            .arg(QString::fromUtf8(m_diagnostics).trimmed()).trimmed());
        return;
    }

    QJsonParseError error;
    const QJsonDocument document = QJsonDocument::fromJson(output, &error);
    if (error.error != QJsonParseError::NoError || !document.isObject()) {
        setUnavailable(tr("Dockpipe returned an invalid security status."));
        return;
    }

    const QJsonObject status = document.object();
    if (!status.value(QStringLiteral("supported")).isBool()
        || !status.value(QStringLiteral("authority_available")).isBool()
        || !status.value(QStringLiteral("locked")).isBool()) {
        setUnavailable(tr("Dockpipe returned an incomplete security status."));
        return;
    }

    m_scopedClient = status.value(QStringLiteral("scoped_client")).toBool();
    m_detail = status.value(QStringLiteral("detail")).toString();
    if (!status.value(QStringLiteral("authority_available")).toBool()) {
        if (m_detail == QStringLiteral("OS-owned remote security storage is unavailable on this platform")) {
            setUnavailable(tr("A paired computer can still receive work. Manage remote access from the computer that handles connections."));
            return;
        }
        setUnavailable(m_detail.isEmpty()
            ? tr("Start or update the local broker service, then check again.") : m_detail);
        return;
    }

    m_state = status.value(QStringLiteral("locked")).toBool() ? State::Locked : State::Unlocked;
    m_networkAccount = m_state == State::Unlocked && m_scopedClient
        ? status.value(QStringLiteral("network_user")).toObject().value(QStringLiteral("subject")).toString()
        : QString{};
    if (!status.value(QStringLiteral("supported")).toBool()) {
        if (!m_detail.isEmpty())
            m_detail += QLatin1Char('\n');
        m_detail += tr("Required native lock capabilities are unavailable; unlock will be refused.");
    }
    if (m_state == State::Unlocked)
        m_unlockError.clear();
}

void RemoteAccessMonitor::setUnavailable(const QString &detail)
{
    m_state = State::Unavailable;
    m_detail = detail;
    m_networkAccount.clear();
}

void RemoteAccessMonitor::appendDiagnostics(const QString &text)
{
    // Match the Security tab's diagnostic budget. Mark any truncation visibly.
    constexpr qsizetype maximumDiagnostics = 64 * 1024;
    const QByteArray marker("\n[diagnostics truncated]");
    const QByteArray bytes = text.toUtf8();
    const qsizetype remaining = maximumDiagnostics - m_diagnostics.size();
    if (remaining <= 0) {
        if (!bytes.isEmpty() && !m_diagnostics.endsWith(marker)) {
            m_diagnostics.truncate(maximumDiagnostics - marker.size());
            m_diagnostics.append(marker);
        }
        return;
    }
    if (bytes.size() <= remaining) {
        m_diagnostics.append(bytes);
        return;
    }
    if (remaining >= marker.size()) {
        m_diagnostics.append(bytes.left(remaining - marker.size()));
        m_diagnostics.append(marker);
    } else {
        m_diagnostics.truncate(maximumDiagnostics - marker.size());
        m_diagnostics.append(marker);
    }
}
