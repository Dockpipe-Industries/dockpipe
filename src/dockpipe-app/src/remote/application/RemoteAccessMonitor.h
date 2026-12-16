#pragma once

#include "LauncherUiExport.h"
#include "RemoteCommand.h"

#include <QObject>
#include <QPointer>
#include <QString>
#include <QTimer>

class HardwareKeyDialog;

// MainWindow owns the monitor. Background checks never request authentication;
// only an explicit unlock starts the CLI's native operating-system ceremony.
class DOCKPIPE_LAUNCHER_UI_EXPORT RemoteAccessMonitor : public QObject {
    Q_OBJECT
public:
    enum class State { Checking, Inactive, Unlocked, Locked, Unavailable };
    Q_ENUM(State)

    explicit RemoteAccessMonitor(QObject *parent = nullptr);
    ~RemoteAccessMonitor() override;

    /// Classifies a CLI snapshot without contacting the live security authority.
    static bool needsOperatorAccess(const QJsonObject &info);
    State state() const;
    QString detail() const;
    bool busy() const;
    bool scopedClient() const { return m_scopedClient; }
    QString networkAccount() const { return m_networkAccount; }

public slots:
    void refresh();
    /// Refresh now or queue a further check if a request is in flight.
    void rolesChanged();
    void unlock();
    void cancelUnlock();

signals:
    void changed();
    void unlockFinished(bool succeeded);

private:
    void refreshStatus(bool finishingUnlock = false, bool unlockSucceeded = false);
    void applyStatus(bool succeeded, const QByteArray &output);
    void setUnavailable(const QString &detail);
    void appendDiagnostics(const QString &text);

    State m_state = State::Checking;
    QString m_detail;
    QString m_networkAccount;
    QString m_unlockError;
    QByteArray m_diagnostics;
    bool m_busy = false;
    bool m_refreshPending = false;
    bool m_scopedClient = false;
    bool m_unlocking = false;
    QTimer m_pollTimer;
    QPointer<HardwareKeyDialog> m_hardwareKeyDialog;
    // Destroy the command before other members: its destructor clears callbacks
    // and performs bounded child-process cleanup without touching monitor state.
    RemoteCommand m_command;
};
