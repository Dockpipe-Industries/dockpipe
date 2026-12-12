#include "RemoteRunDialog.h"
#include "DockpipeChoices.h"
#include "FormField.h"
#include "Theme.h"

#include <QFormLayout>
#include <QHBoxLayout>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QVBoxLayout>
#include <QUuid>

#include <utility>

RemoteRunDialog::RemoteRunDialog(const Context &context, const QString &node, QWidget *parent)
    : ContentDialog(parent, tr("Run workflow on %1").arg(node)), m_context(context), m_node(node), m_command(this)
{
    m_job = QStringLiteral("launcher-") + QUuid::createUuid().toString(QUuid::WithoutBraces);
    auto *body = new QWidget;
    auto *root = new QVBoxLayout(body);
    root->setContentsMargins(0, 0, 0, 0);
    auto *workflow = new QLabel(tr("Workflow: %1").arg(context.label));
    workflow->setTextFormat(Qt::PlainText);
    workflow->setWordWrap(true);
    workflow->setObjectName(QStringLiteral("sectionTitle"));
    root->addWidget(workflow);
    auto *intro = new QLabel(tr("Review the source snapshot before sending. The worker uses the workflow's YAML settings. "
                               "Include required source files and unpacked package dependencies explicitly. Review the contents and never include credentials."));
    intro->setWordWrap(true);
    root->addWidget(intro);
    auto *form = new QFormLayout;
    root->addLayout(form);
    auto editor = [this, form](const QString &label, const QString &help) {
        auto *field = new QPlainTextEdit;
        field->setMaximumHeight(65);
        field->setTabChangesFocus(true);
        new dockpipe::ui::FormField(*form, *field, label, help, dockpipe::ui::FormField::Requirement::Optional);
        connect(field, &QPlainTextEdit::textChanged, this, &RemoteRunDialog::invalidatePreview);
        return field;
    };
    m_includes = editor(tr("Additional source paths"), tr("One path inside the project per line"));
    m_dependencies = editor(tr("Package dependencies"), tr("One unpacked package directory per line"));
    m_artifacts = editor(tr("Files to collect"), tr("One result path relative to the delivered project per line"));
    m_status = new QLabel(tr("Preview the snapshot to enable Run."));
    m_status->setWordWrap(true);
    root->addWidget(m_status);
    m_preview = new QPlainTextEdit;
    m_preview->setReadOnly(true);
    m_preview->setMaximumBlockCount(5000);
    m_preview->setAccessibleName(tr("Snapshot preview"));
    m_preview->setMinimumHeight(120);
    root->addWidget(m_preview, 1);
    auto *actions = new QWidget;
    auto *buttons = new QHBoxLayout(actions);
    buttons->setContentsMargins(0, 0, 0, 0);
    auto *preview = new QPushButton(tr("Preview files"));
    m_send = new QPushButton(tr("Run on %1").arg(node));
    m_send->setEnabled(false);
    auto *close = new QPushButton(tr("Close"));
    setDockpipeActionStyle(*preview, LauncherActionStyle::Secondary);
    setDockpipeActionStyle(*close, LauncherActionStyle::Secondary);
    setDockpipeActionStyle(*m_send, LauncherActionStyle::Primary);
    buttons->addWidget(preview);
    buttons->addStretch();
    buttons->addWidget(close);
    buttons->addWidget(m_send);
    setContent(body, actions, 720);
    setCompactLayout([form, buttons, preview, close, send = m_send](bool compact) {
        form->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::WrapLongRows);
        buttons->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
        for (auto *button : {preview, close, send})
            button->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
    });
    connect(close, &QPushButton::clicked, this, &RemoteRunDialog::reject);
    connect(&m_command, &RemoteCommand::output, this, [this](const QString &text) {
        m_preview->appendPlainText(text.trimmed());
    });
    connect(&m_command, &RemoteCommand::busyChanged, this, [this, preview](bool busy) {
        preview->setEnabled(!busy);
        m_includes->setEnabled(!busy);
        m_dependencies->setEnabled(!busy);
        m_artifacts->setEnabled(!busy);
        m_send->setEnabled(!busy && !m_digest.isEmpty());
    });
    connect(preview, &QPushButton::clicked, this, [this]() {
        invalidatePreview();
        m_preview->clear();
        auto args = arguments();
        args.append(QStringLiteral("--dry-run"));
        args << QStringLiteral("--auth") << QStringLiteral("auto");
        runRemote(args,
                      [this](bool ok, const QByteArray &data) {
            if (!ok) {
                m_status->setText(tr("Preview failed. Nothing was submitted."));
                return;
            }
            const auto doc = QJsonDocument::fromJson(data);
            m_digest = doc.object().value("submission").toObject().value("bundle_hash").toString();
            m_preview->setPlainText(QString::fromUtf8(doc.toJson(QJsonDocument::Indented)));
            m_send->setEnabled(!m_digest.isEmpty());
            m_status->setText(tr("Review these files. Run will reject changes made after this preview."));
        });
    });
    connect(m_send, &QPushButton::clicked, this, [this]() {
        auto args = arguments();
        args << "--expected-digest" << m_digest;
        args << QStringLiteral("--auth") << QStringLiteral("auto");
        runRemote(args,
                      [this](bool ok, const QByteArray &) {
            if (ok) {
                emit remoteJobSubmitted(m_job, m_context.label);
                accept();
            } else {
                m_status->setText(tr("Submission was not confirmed. Retry uses the same job ID; inspect Activity if the response was lost."));
            }
        });
    });
}

void RemoteRunDialog::reject()
{
    if (m_command.busy())
        m_command.cancel();
    ContentDialog::reject();
}

void RemoteRunDialog::setCapturedTarget(const QJsonObject &target, const QString &root)
{
    if (m_command.busy())
        return;
    invalidatePreview();
    setProperty("capturedWorkflowTarget", target);
    setProperty("capturedWorkflowRoot", root);
}

void RemoteRunDialog::setConnectionGroup(const QString &group, const QString &member)
{
    if (m_command.busy())
        return;

    invalidatePreview();
    m_group = group;
    m_groupMember = member;
}

void RemoteRunDialog::runRemote(const QStringList &arguments, RemoteCommand::Completion completion)
{
    QString error;
    const QString program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        if (completion)
            completion(false, error.toUtf8());
        m_status->setText(error);
        m_preview->setPlainText(error);
        return;
    }
    m_command.run(program, arguments, std::move(completion), 150000);
}

void RemoteRunDialog::invalidatePreview()
{
    m_digest.clear();
    if (m_send)
        m_send->setEnabled(false);
}

QStringList RemoteRunDialog::arguments() const
{
    QStringList args{"remote", "submit", "--node", m_node, "--id", m_job,
                     "--workdir", m_context.workdir, "--workflow-file", m_context.workflowFile};
    const auto target = property("capturedWorkflowTarget").toJsonObject();
    if (!m_group.isEmpty()) {
        args << "--group" << m_group;
        if (!m_groupMember.isEmpty())
            args << "--group-member" << m_groupMember;
    }
    if (!target.isEmpty()) {
        args << "--expected-fingerprint" << target.value("fingerprint").toString()
             << "--expected-generation" << target.value("generation").toString();
        const QString root = property("capturedWorkflowRoot").toString();
        if (!root.isEmpty())
            args << "--expected-root" << root;
    }
    auto append = [&args](const QString &flag, QPlainTextEdit *field) {
        for (const QString &line : field->toPlainText().split('\n')) {
            if (!line.trimmed().isEmpty())
                args << flag << line.trimmed();
        }
    };
    append("--include", m_includes);
    append("--dependency", m_dependencies);
    append("--artifact", m_artifacts);
    return args;
}
