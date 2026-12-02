#pragma once

#include "RemoteCommand.h"

#include <QWidget>

class QLabel;
class QCheckBox;
class QGroupBox;
class QPlainTextEdit;
class QPushButton;
class QSpinBox;
class QJsonObject;
class QBoxLayout;
class QFormLayout;
class QVBoxLayout;

class RemoteSecurityWidget final : public QWidget {
    Q_OBJECT
public:
    explicit RemoteSecurityWidget(QWidget *parent = nullptr);

    void refresh();

protected:
    void resizeEvent(QResizeEvent *event) override;

private:
    void run(const QStringList &arguments, int timeoutMs,
             bool allowAuthentication,
             RemoteCommand::Completion completion);
    void applyStatus(const QJsonObject &status);
    void setUnavailable(const QString &detail);
    void showDetail(const QString &detail);
    void clearOperationError();
    void setBusy(bool busy);
    void updateActions();

private slots:
    void savePolicy();

private:
    RemoteCommand m_command;
    QVBoxLayout *m_contentLayout = nullptr;
    QBoxLayout *m_actions = nullptr;
    QFormLayout *m_policyForm = nullptr;
    QCheckBox *m_lockLauncherWhenIdle = nullptr;
    QCheckBox *m_lockRemoteWithLauncher = nullptr;
    QLabel *m_status = nullptr;
    QLabel *m_capabilities = nullptr;
    QLabel *m_detail = nullptr;
    QGroupBox *m_policy = nullptr;
    QPushButton *m_detailsToggle = nullptr;
    QPlainTextEdit *m_details = nullptr;
    QLabel *m_idleLabel = nullptr;
    QSpinBox *m_idleSeconds = nullptr;
    QSpinBox *m_absoluteSeconds = nullptr;
    QCheckBox *m_lockOnScreenLock = nullptr;
    QCheckBox *m_lockOnSleep = nullptr;
    QPushButton *m_refresh = nullptr;
    QPushButton *m_unlock = nullptr;
    QPushButton *m_setupScoped = nullptr;
    QPushButton *m_lock = nullptr;
    QPushButton *m_savePolicy = nullptr;
    bool m_supported = false;
    bool m_scoped = false;
    bool m_canConfigureScoped = false;
    bool m_authorityAvailable = false;
    bool m_locked = false;
    bool m_idleSupported = false;
    bool m_screenLockSupported = false;
    bool m_sleepSupported = false;
    bool m_hasStatus = false;
    bool m_busy = false;
    bool m_policySavePending = false;
    QString m_operationError;
    QString m_operationDiagnostics;
    QByteArray m_commandDiagnostics;
};
