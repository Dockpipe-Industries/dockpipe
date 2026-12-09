#include "EditContextDialog.h"
#include "DockpipeChoices.h"
#include "FormField.h"
#include "Theme.h"

#include <QComboBox>
#include <QDialogButtonBox>
#include <QFileDialog>
#include <QFormLayout>
#include <QGroupBox>
#include <QLineEdit>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QScrollArea>
#include <QScroller>
#include <QVBoxLayout>

namespace {

void fillCombo(QComboBox *cb, const QStringList &items, const QString &current)
{
    cb->clear();
    cb->setEditable(true);
    cb->setInsertPolicy(QComboBox::NoInsert);
    cb->addItems(items);
    cb->setCurrentText(current);
}

} // namespace

EditContextDialog::EditContextDialog(const Context &ctx, QWidget *parent)
    : ContentDialog(parent, tr("Edit context"))
    , m_original(ctx)
{
    m_label = new QLineEdit(ctx.label);
    m_workdir = new QLineEdit(ctx.workdir);
    m_workdir->setReadOnly(true);

    m_workflow = new QComboBox;
    m_workflowFile = new QComboBox;
    m_resolver = new QComboBox;
    m_strategy = new QComboBox;
    m_runtime = new QComboBox;

    m_dockpipe = new QLineEdit(ctx.dockpipeBinary);
    m_env = new QLineEdit(ctx.envFile);

    m_extraEnv = new QPlainTextEdit;
    m_extraEnv->setTabChangesFocus(true);
    m_extraEnv->setMaximumHeight(140);
    m_extraEnv->setPlainText(ctx.extraDockpipeEnv.join(QLatin1Char('\n')));

    populateCombos(ctx.workdir);

    using dockpipe::ui::FormField;
    const auto addGroup = [](const QString &title) {
        auto *group = new QGroupBox(title);
        auto *form = new QFormLayout(group);
        form->setSpacing(10);
        form->setHorizontalSpacing(16);
        form->setFieldGrowthPolicy(QFormLayout::AllNonFixedFieldsGrow);
        return form;
    };
    auto *general = addGroup(tr("General"));
    auto *workflow = addGroup(tr("Workflow"));
    auto *execution = addGroup(tr("Execution"));
    auto *wfBrowse = new QPushButton(tr("Browse…"));
    wfBrowse->setAccessibleName(tr("Browse for a workflow file"));
    setDockpipeActionStyle(*wfBrowse, LauncherActionStyle::Secondary);
    auto *envBrowse = new QPushButton(tr("Browse…"));
    envBrowse->setAccessibleName(tr("Browse for an environment file"));
    setDockpipeActionStyle(*envBrowse, LauncherActionStyle::Secondary);

    const QList<FormField *> fields{
        new FormField(*general, *m_label, tr("Label")),
        new FormField(*general, *m_workdir, tr("Workdir")),
        new FormField(*workflow, *m_workflow, tr("Workflow name")),
        new FormField(*workflow, *m_workflowFile, tr("Workflow file"), {}, FormField::Requirement::Unspecified, wfBrowse),
        new FormField(*workflow, *m_env, tr("Env file"), {}, FormField::Requirement::Optional, envBrowse),
        new FormField(*workflow, *m_extraEnv, tr("Extra dockpipe env"),
            tr("Enter one KEY=value assignment per line."), FormField::Requirement::Optional),
        new FormField(*execution, *m_resolver, tr("Resolver")),
        new FormField(*execution, *m_strategy, tr("Strategy")),
        new FormField(*execution, *m_runtime, tr("Runtime")),
        new FormField(*execution, *m_dockpipe, tr("dockpipe binary")),
    };

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel);
    setDockpipeActionStyle(*buttons->button(QDialogButtonBox::Ok), LauncherActionStyle::Primary);
    setDockpipeActionStyle(*buttons->button(QDialogButtonBox::Cancel), LauncherActionStyle::Secondary);

    auto *content = new QWidget;
    auto *sections = new QVBoxLayout(content);
    sections->setContentsMargins(0, 0, 4, 0);
    for (auto *form : {general, workflow, execution})
        sections->addWidget(form->parentWidget());

    setContent(content, buttons, 640);
    if (auto *scroll = findChild<QScrollArea *>(QStringLiteral("dialogContentScroll")))
        QScroller::grabGesture(scroll->viewport(), QScroller::TouchGesture);
    setCompactLayout([general, workflow, execution, fields, buttons](bool compact) {
        for (auto *form : {general, workflow, execution})
            form->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::WrapLongRows);
        for (auto *field : fields)
            field->setCompact(compact);
        for (auto *button : buttons->buttons())
            button->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
    });

    connect(buttons, &QDialogButtonBox::accepted, this, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, this, &QDialog::reject);
    connect(wfBrowse, &QPushButton::clicked, this, &EditContextDialog::browseWorkflowFile);
    connect(envBrowse, &QPushButton::clicked, this, &EditContextDialog::browseEnvFile);
}

void EditContextDialog::populateCombos(const QString &workdir)
{
    DockpipeChoices ch;
    ch.scan(DockpipeChoices::findRepoRoot(workdir), workdir);

    fillCombo(m_workflow, ch.workflowNames, m_original.workflow);
    fillCombo(m_workflowFile, ch.workflowConfigPaths, m_original.workflowFile);
    fillCombo(m_resolver, ch.resolvers, m_original.resolver);
    fillCombo(m_strategy, ch.strategies, m_original.strategy);
    fillCombo(m_runtime, ch.runtimes, m_original.runtime);
}

void EditContextDialog::browseWorkflowFile()
{
    const QString path = QFileDialog::getOpenFileName(
        this, tr("Workflow file"), QString(),
        tr("YAML (*.yml *.yaml);;All files (*)"));
    if (!path.isEmpty())
        m_workflowFile->setCurrentText(path);
}

void EditContextDialog::browseEnvFile()
{
    const QString path = QFileDialog::getOpenFileName(this, tr("Env file"), QString(),
                                                      tr("Env (*.env *.sh);;All files (*)"));
    if (!path.isEmpty())
        m_env->setText(path);
}

Context EditContextDialog::editedContext() const
{
    Context c = m_original;
    c.label = m_label->text();
    c.workflow = m_workflow->currentText().trimmed();
    c.workflowFile = m_workflowFile->currentText().trimmed();
    c.resolver = m_resolver->currentText().trimmed();
    c.strategy = m_strategy->currentText().trimmed();
    c.runtime = m_runtime->currentText().trimmed();
    c.dockpipeBinary = m_dockpipe->text().trimmed();
    c.envFile = m_env->text().trimmed();
    c.extraDockpipeEnv.clear();
    const QStringList raw = m_extraEnv->toPlainText().split(QLatin1Char('\n'));
    for (QString line : raw) {
        line = line.trimmed();
        if (line.isEmpty() || line.startsWith(QLatin1Char('#')))
            continue;
        c.extraDockpipeEnv.append(line);
    }
    return c;
}
