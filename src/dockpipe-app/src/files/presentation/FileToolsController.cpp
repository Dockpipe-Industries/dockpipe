#include "FileToolsController.h"
#include "CanvasIcons.h"
#include "DockpipeChoices.h"
#include "FileToolDialog.h"
#include "OperationFeedback.h"
#include "ProjectFilesWidget.h"
#include "WorkspaceFiles.h"
#include "WorkspaceFilesController.h"

#include <QAction>
#include <QCoreApplication>
#include <QFileInfo>
#include <QFutureWatcher>
#include <QHBoxLayout>
#include <QMenu>
#include <QTextDocument>
#include <QToolButton>
#include <QtConcurrent>
#include <algorithm>

namespace {
struct FileToolPreparation {
    Context context;
    QString error;
};

FileToolPreparation prepareFileTool(const QString &root, const QString &path,
                                    const ResolverMeta &provider, const PackageSurfaceActionMeta &action)
{
    const QFileInfo file(path);
    const QString canonicalRoot = QFileInfo(root).canonicalFilePath();
    const QString canonicalFile = file.canonicalFilePath();
    if (!WorkspaceFiles::contains(root, path) || !WorkspaceFiles::contains(canonicalRoot, canonicalFile)
        || !file.isFile() || !action.fileExtensions.contains(file.suffix().toLower())) {
        return {{}, QCoreApplication::translate("FileToolsController",
            "Choose a regular file inside the selected folder.")};
    }

    const QFileInfo workflow(action.workflow);
    const QString canonicalWorkflow = workflow.canonicalFilePath();
    if (action.workflow.isEmpty() || !WorkspaceFiles::contains(provider.surface.packageRoot, action.workflow)
        || !WorkspaceFiles::contains(provider.surface.packageRoot, canonicalWorkflow) || !workflow.isFile()) {
        return {{}, QCoreApplication::translate("FileToolsController",
            "The tool's workflow is no longer available inside its installed package.")};
    }

    QString error;
    const QString binary = DockpipeChoices::operatorDockpipeBinary(&error);
    if (binary.isEmpty())
        return {{}, error};

    Context context = Context::createNew();
    context.label = action.title;
    context.workdir = canonicalRoot;
    context.workflowFile = canonicalWorkflow;
    context.dockpipeBinary = binary;
    context.maximumOutputLineBytes = 1024 * 1024;
    context.extraDockpipeEnv = {"DOCKPIPE_FILE_PATH=" + canonicalFile,
        "DOCKPIPE_FILE_ROOT=" + context.workdir, "DOCKPIPE_FILE_ACTION_ID=" + action.id,
        "DOCKPIPE_FILE_SURFACE_ID=" + provider.surface.id};
    return {context, {}};
}

bool stillContributed(const QVector<ResolverMeta> &providers, const ResolverMeta &provider,
                      const PackageSurfaceActionMeta &action)
{
    return std::any_of(providers.cbegin(), providers.cend(), [&](const ResolverMeta &current) {
        if (current.surface.id != provider.surface.id || current.surface.packageRoot != provider.surface.packageRoot)
            return false;

        const auto &actions = current.surface.actions;
        return std::any_of(actions.cbegin(), actions.cend(), [&](const PackageSurfaceActionMeta &candidate) {
            return candidate.id == action.id && candidate.scope == action.scope
                && candidate.workflow == action.workflow && candidate.fileExtensions == action.fileExtensions;
        });
    });
}
}


void FileToolsController::attach(ProjectFilesWidget *files, const QVector<ResolverMeta> &providers)
{
    auto *controller = files->findChild<FileToolsController *>();
    if (!controller)
        controller = new FileToolsController(files);
    controller->m_providers.clear();
    for (const auto &provider : providers) {
        for (const auto &action : provider.surface.actions) {
            if (action.scope == "file") {
                controller->m_providers.append(provider);
                break;
            }
        }
    }
    controller->m_button->setVisible(!controller->m_providers.isEmpty());
}

FileToolsController::FileToolsController(ProjectFilesWidget *files) : QObject(files), m_files(files)
{
    auto *actions = files->findChild<QWidget *>("fileDocumentActions");
    m_button = new QToolButton(actions);
    m_button->setObjectName("filePackageTools");
    m_button->setText(tr("Tools"));
    m_button->setAccessibleName(tr("Package file tools"));
    m_button->setToolTip(tr("Tools provided by installed packages"));
    m_button->setToolButtonStyle(Qt::ToolButtonTextBesideIcon);
    m_button->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Code));
    m_menu = new QMenu(m_button);
    m_button->setMenu(m_menu);
    m_button->setPopupMode(QToolButton::InstantPopup);
    static_cast<QHBoxLayout *>(actions->layout())->insertWidget(0, m_button);
    auto *feedback = new dockpipe::ui::OperationFeedback(files);
    feedback->setObjectName("fileToolFeedback");
    files->layout()->addWidget(feedback);

    connect(m_menu, &QMenu::aboutToShow, this, &FileToolsController::rebuildMenu);
}

void FileToolsController::rebuildMenu()
{
    m_menu->clear();
    const QString extension = QFileInfo(m_files->currentPath()).suffix().toLower();
    bool available = false;
    for (const auto &provider : m_providers) {
        bool addedHeading = false;
        for (const auto &action : provider.surface.actions) {
            if (action.scope != "file" || !action.fileExtensions.contains(extension))
                continue;
            if (!addedHeading) {
                m_menu->addSection(provider.surface.title);
                addedHeading = true;
            }
            auto *item = m_menu->addAction(action.title);
            item->setData(provider.surface.id + ":" + action.id);
            connect(item, &QAction::triggered, this, [this, provider, action]() { run(provider, action); });
            available = true;
        }
    }
    if (!available)
        m_menu->addAction(tr("No package tools for this file type"))->setEnabled(false);
}

void FileToolsController::run(const ResolverMeta &provider, const PackageSurfaceActionMeta &action)
{
    using Feedback = dockpipe::ui::OperationFeedback;
    const auto *files = WorkspaceFilesController::get(m_files);
    const auto viewContext = files->reader->context();
    if (viewContext.kind == WorkspaceFilesClient::Context::Kind::Remote
        || findChild<QObject *>("fileToolPreparation", Qt::FindDirectChildrenOnly))
        return;

    if (m_dialog) {
        m_dialog->raise();
        m_dialog->activateWindow();
        return;
    }

    const QString root = m_files->rootPath();
    const QString path = m_files->currentPath();
    const QPointer<QTextDocument> document(m_files->currentDocument());
    if (root.isEmpty() || path.isEmpty() || !document)
        return;

    auto *feedback = static_cast<Feedback *>(m_files->findChild<QWidget *>("fileToolFeedback"));
    if (document->isModified()) {
        const auto ticket = feedback->begin(tr("Checking the saved file…"));
        feedback->finish(ticket, Feedback::Outcome::Failed,
            tr("Save this file before running a package tool."));
        return;
    }

    const auto ticket = feedback->begin(tr("Checking the saved file and installed tool…"));
    auto *preparation = new QFutureWatcher<FileToolPreparation>(this);
    preparation->setObjectName("fileToolPreparation");
    m_button->setEnabled(false);
    connect(preparation, &QFutureWatcher<FileToolPreparation>::finished, this,
        [this, preparation, feedback, ticket, viewContext, root, path, document, provider, action] {
            const auto result = preparation->result();
            preparation->setObjectName(QString());
            preparation->deleteLater();
            m_button->setEnabled(true);

            const auto *files = WorkspaceFilesController::get(m_files);
            if (!m_files->isVisible() || m_files->rootPath() != root || m_files->currentPath() != path
                || !(files->reader->context() == viewContext) || !document
                || m_files->currentDocument() != document || !stillContributed(m_providers, provider, action)) {
                feedback->finish(ticket, Feedback::Outcome::Cancelled);
                return;
            }
            if (document->isModified()) {
                feedback->finish(ticket, Feedback::Outcome::Failed,
                    tr("Save this file before running a package tool."));
                return;
            }
            if (!result.error.isEmpty()) {
                feedback->finish(ticket, Feedback::Outcome::Failed, result.error);
                return;
            }

            feedback->finish(ticket, Feedback::Outcome::Succeeded);
            m_dialog = new FileToolDialog(result.context, action.title, provider.surface.title, path, m_files);
            m_dialog->show();
        });
    preparation->setFuture(QtConcurrent::run([root, path, provider, action] {
        return prepareFileTool(root, path, provider, action);
    }));
}
