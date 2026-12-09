#pragma once

#include "ContentDialog.h"
#include "Context.h"
#include "RemoteCommand.h"

class QLabel;
class QPlainTextEdit;
class QPushButton;

class RemoteRunDialog : public dockpipe::ui::ContentDialog {
    Q_OBJECT
public:
    RemoteRunDialog(const Context &context, const QString &node, QWidget *parent = nullptr);
    void setCapturedTarget(const QJsonObject &target, const QString &root);
    void setConnectionGroup(const QString &group, const QString &member);
    void reject() override;
signals:
    void remoteJobSubmitted(const QString &jobId, const QString &title);
private:
    void runRemote(const QStringList &arguments, RemoteCommand::Completion completion);
    QStringList arguments() const;
    void invalidatePreview();
    Context m_context;
    QString m_node;
    QString m_job;
    QString m_digest;
    QString m_group;
    QString m_groupMember;
    RemoteCommand m_command;
    QPlainTextEdit *m_includes;
    QPlainTextEdit *m_dependencies;
    QPlainTextEdit *m_artifacts;
    QPlainTextEdit *m_preview;
    QLabel *m_status;
    QPushButton *m_send = nullptr;
};
