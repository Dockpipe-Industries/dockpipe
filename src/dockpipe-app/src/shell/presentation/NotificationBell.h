#pragma once

#include <QPointer>
#include <QMap>
#include <QDateTime>
#include <QVector>
#include <QToolButton>

class RemoteAccessMonitor;
class QDialog;
class QAction;
class QLabel;
class QPlainTextEdit;
class QPushButton;

class NotificationBell final : public QToolButton {
    Q_OBJECT
public:
    explicit NotificationBell(RemoteAccessMonitor &monitor, QWidget *parent = nullptr);
    enum class WorkflowOutcome { Completed, Failed, Stopped };
    void notifyWorkflow(const QString &title, const QString &logPath, WorkflowOutcome outcome);
    void notifyRemoteWorkflow(const QString &title, const QString &jobId, WorkflowOutcome outcome);
    void setPipeLangProblem(const QString &message);
    void setDesktopCodecTip(const QString &codecId, const QString &title, const QString &reason);
    struct PendingAction {
        QString id;
        QString title;
        QString actionLabel;
        QDateTime expiresAt;
        QString details;
    };
    void setPendingActions(const QString &source, const QVector<PendingAction> &actions);
    void setOperationFailure(const QString &source, const QString &id, const QString &title,
                             const QString &actionLabel, const QString &details);
    int pendingActionCount() const;
    int unreadCount() const;
    QWidget *createMachinesNotice(QWidget *parent);
    void machinesEntered();
    void machinesLeft();

signals:
    void pendingActionRequested(const QString &source, const QString &id);
    void securitySettingsRequested();
    void workflowLogsRequested(const QString &title, const QString &logPath);
    void workflowHistoryRequested();
    void remoteJobRequested(const QString &jobId);
    void configurePipeLangRequested();
    void stopPipeLangRequested();
    void desktopCodecInstallRequested(const QString &codecId);
    void desktopCodecTipDismissed(const QString &codecId);

private:
    void updateState();
    void showUnlockPrompt();

    struct WorkflowNotice {
        quint64 id;
        QString title;
        QString logPath;
        WorkflowOutcome outcome;
        QDateTime time;
        bool unread = true;
        QString remoteJob;
    };
    QMap<QString, QVector<PendingAction>> m_pendingActions;
    QVector<WorkflowNotice> m_workflows;
    QString m_pipeLangProblem;
    bool m_pipeLangUnread = false;
    QString m_desktopCodecId;
    QString m_desktopCodecTitle;
    QString m_desktopCodecReason;
    bool m_desktopCodecUnread = false;
    quint64 m_nextId = 0;
    RemoteAccessMonitor &m_monitor;
    QPointer<QLabel> m_notificationDetail;
    QPointer<QAction> m_unlockAction;
    QPointer<QDialog> m_prompt;
    QPointer<QPlainTextEdit> m_promptDetail;
    QPointer<QPushButton> m_promptUnlock;
    QPointer<QWidget> m_notice;
    QPointer<QLabel> m_noticeText;
    QPointer<QPushButton> m_noticeAction;
    bool m_machinesActive = false;
    bool m_visitPending = false;
    bool m_unlockRequested = false;
};
