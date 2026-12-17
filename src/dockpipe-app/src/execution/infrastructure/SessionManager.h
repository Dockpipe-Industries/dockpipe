#pragma once

#include "Context.h"
#include "SessionLaunchOptions.h"
#include "LauncherUiExport.h"

#include <QHash>
#include <QObject>
#include <QPointer>
#include <QProcess>
#include <QQueue>
#include <QByteArray>
#include <QStringList>

enum class SessionStatus { Stopped, Starting, Running, Failed };

struct SessionInfo {
    QString contextId;
    SessionStatus status = SessionStatus::Stopped;
    QString logPath;
    QString program;
    QStringList arguments;
    qint64 pid = 0;
    QString errorString;
    bool ready = false;
    bool stopRequested = false;
    bool notifyWorkflowOutcome = true;
};

class DOCKPIPE_LAUNCHER_UI_EXPORT SessionManager : public QObject {
    Q_OBJECT
public:
    explicit SessionManager(QObject *parent = nullptr);

    SessionInfo info(const QString &contextId) const;
    bool isRunning(const QString &contextId) const;
    bool isReady(const QString &contextId) const;

    /// Build dockpipe argv (program + args) for a context.
    static QStringList dockpipeArguments(const Context &ctx);
    static QStringList dockpipeArguments(const Context &ctx, const SessionLaunchOptions &options);
    static QString readinessMarker();

    // True admits an asynchronous start. Observe sessionStarted/sessionFailed
    // for the result; false rejects the request before a process is admitted.
    bool launch(const Context &ctx, const QString &logsDir);
    bool launch(const Context &ctx, const QString &logsDir, const SessionLaunchOptions &options);
    void stop(const QString &contextId);
    bool hasSessions() const { return !m_processes.isEmpty(); }
    // Call after quit confirmation. Reject further launches while the CLI
    // records final outcomes for all sessions owned by this manager.
    void beginShutdown();
    void sendInput(const QString &contextId, const QString &text);
    bool replyToPrompt(const QString &contextId, quint64 promptId, const QString &text);

signals:
    void shutdownFinished();
    void sessionStarted(const QString &contextId);
    void sessionReady(const QString &contextId);
    void sessionStopped(const QString &contextId, int exitCode, QProcess::ExitStatus);
    void sessionFailed(const QString &contextId, const QString &error);
    void sessionOutput(const QString &contextId, const QString &text);
    void sessionPrompt(const QString &contextId, const QString &payload, quint64 promptId);
    void sessionPromptInvalidated(quint64 promptId);

private:
    void showNextPrompt(const QString &contextId);
    void invalidatePrompt(const QString &contextId);

    bool m_shuttingDown = false;
    quint64 m_nextPromptId = 0;
    QHash<QString, quint64> m_pendingPrompts;
    QHash<QString, QQueue<QString>> m_queuedPrompts;
    QHash<QString, QPointer<QProcess>> m_processes;
    QHash<QString, SessionInfo> m_info;
    QHash<QString, QByteArray> m_pendingOutput;
};
