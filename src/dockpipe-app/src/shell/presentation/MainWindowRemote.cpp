#include "MainWindow.h"
#include "WorkspaceSplitView.h"
#include "RemoteBrowserWidget.h"

#include "DashboardPage.h"
#include "DashboardWidgetFactory.h"
#include "DockpipeChoices.h"
#include "DockerObservabilityWidget.h"
#include "EnvironmentsPage.h"
#include "MachineSelectionComboBox.h"
#include "ProjectFilesWidget.h"
#include "ProjectGitClient.h"
#include "ProjectGitWidget.h"
#include "RemoteAccessMonitor.h"
#include "RemoteCommand.h"
#include "RemoteDesktopWidget.h"
#include "RemoteFeatureClient.h"
#include "RemoteWidget.h"
#include "ContentDialog.h"
#include "RemoteFeatureRecoveryDialog.h"
#include "RemoteGitContext.h"
#include "RemoteWorkspaceFilesDispatch.h"
#include "TerminalWidget.h"
#include "TerminalHub.h"
#include "WorkspaceFilesController.h"
#include "WorkspaceMachineMenu.h"
#include "WorkflowEditorWidget.h"

#include <QHBoxLayout>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFormLayout>
#include <QJsonDocument>
#include <QVBoxLayout>
#include <QComboBox>
#include <QSignalBlocker>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QRegularExpression>
#include <QResizeEvent>
#include <QSet>
#include <QStatusBar>
#include <QStackedWidget>
#include <QStandardItemModel>
#include <QTimer>
#include <QTemporaryFile>
#include <memory>

void MainWindow::setupWorkspaceMachineMenu(QHBoxLayout *layout)
{
    m_workspaceMachineMenu = new WorkspaceMachineMenu(this);
    layout->addWidget(m_workspaceMachineMenu);
    layout->addWidget(RemoteFeatureRecoveryDialog::createButton(this,
        [this](const QJsonObject &reference, const QJsonObject &) {
            if (m_dashboardFactory)
                m_dashboardFactory->terminals().releaseRecoveredSession(reference);
        }));
    connect(m_workspaceMachineMenu, &WorkspaceMachineMenu::contextRequested,
            this, [this](const QJsonObject &target, const QString &root) { chooseWorkspaceMachine(target, root); });
    connect(m_workspaceMachineMenu, &WorkspaceMachineMenu::groupContextRequested,
            this, &MainWindow::chooseWorkspaceMachine);
    connect(m_workspaceMachineMenu, &WorkspaceMachineMenu::refreshRequested,
            this, &MainWindow::refreshWorkspaceMachines);
    connect(m_remoteAccess, &RemoteAccessMonitor::unlockFinished, this, [this](bool succeeded) {
        if (succeeded)
            refreshWorkspaceMachines();
    });
    connect(m_remoteAccess, &RemoteAccessMonitor::changed, this, [this] {
        const bool unlocked = m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked;
        if (!unlocked)
            m_environmentsPage->setMachineCapabilities({});
        if (!unlocked) {
            m_connectionGroups = {};
            m_workspaceMachineMenu->setConnectionGroups({});
        }
        if (!unlocked && m_terminalWidget)
            m_terminalWidget->setWorkspaceTarget(
                m_workspaceMachineMenu->currentTarget().isEmpty() ? QJsonObject{}
                    : QJsonObject{{"target", m_workspaceMachineMenu->currentTarget()}},
                m_workspaceMachineMenu->currentRoot());
        updateWorkspaceMachineAccess();
        updateWorkspaceMachineLabels();
        if (unlocked && !m_remoteAccess->busy() && (m_remoteAccess->scopedClient() || m_workspaceMachineMenu->catalog().isEmpty()))
            refreshWorkspaceMachines();
    });
    connect(m_dockerWidget, &DockerObservabilityWidget::remoteExecRequested,
            this, &MainWindow::openRemoteContainerExec);
    m_dockerWidget->setFeatureCatalog({});
    updateWorkspaceMachineAccess();
    if (m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked)
        QTimer::singleShot(0, this, &MainWindow::refreshWorkspaceMachines);
}

void MainWindow::updateWorkspaceMachineAccess()
{
    const bool unlocked = m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked;
    for (auto *browser : findChildren<RemoteBrowserWidget *>())
        browser->setScopedAccess(m_remoteAccess->scopedClient());
    for (auto *menu : findChildren<WorkspaceMachineMenu *>()) {
        menu->setConnectionGroups(m_connectionGroups);
        menu->setPairedNodes(m_pairedMachines);
        menu->setAccessUnlocked(unlocked);
        if (!menu->property("remoteAccessConnected").toBool()) {
            connect(menu, &WorkspaceMachineMenu::unlockRequested, m_remoteAccess, &RemoteAccessMonitor::unlock);
            menu->setProperty("remoteAccessConnected", true);
        }
    }
    for (auto *desktop : findChildren<RemoteDesktopWidget *>())
        desktop->setConnectionGroups(unlocked ? m_connectionGroups : QJsonArray{});
    if (m_terminalWidget && m_workspaceMachineMenu) {
        m_terminalWidget->setMachineTargets(m_pairedMachines, m_workspaceMachineMenu->catalog(),
            unlocked, m_connectionGroups);
    }
}

QJsonObject MainWindow::currentSharedMachineCatalog() const
{
    if (!m_workspaceMachineMenu || m_workspaceMachineMenu->currentTarget().isEmpty())
        return {};
    for (const auto &value : m_workspaceMachineMenu->catalog()) {
        const auto catalog = value.toObject();
        if (catalog.value("target").toObject() == m_workspaceMachineMenu->currentTarget())
            return catalog;
    }
    return {{"target", m_workspaceMachineMenu->currentTarget()}};
}

void MainWindow::refreshWorkspaceMachines()
{
    if (m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked) {
        statusBar()->showMessage(m_remoteAccess->detail(), 8000);
        return;
    }
    if (property("workspaceMachineCatalogPending").toBool())
        return;
    refreshConnectionGroups();
    setProperty("workspaceMachineCatalogPending", true);
    RemoteFeatureClient::catalog(this, [this](const RemoteFeatureClient::Result &result) {
        setProperty("workspaceMachineCatalogPending", false);
        if (result.outcome != RemoteFeatureClient::Outcome::Success) {
            statusBar()->showMessage(result.error, 8000);
            return;
        }
        const auto catalog = result.value.toArray();
        m_workspaceMachineMenu->setCatalog(catalog);
        if (m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked)
            m_environmentsPage->setMachineCapabilities(catalog);
        if (m_browserWidget)
            m_browserWidget->setMachineCatalog(catalog, m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked);
        const auto selectedCatalog = currentSharedMachineCatalog();
        m_dockerWidget->setFeatureCatalog(selectedCatalog);
        m_dockerWidget->setEnabled(m_workspaceMachineMenu->currentTarget().isEmpty()
            || selectedCatalog.value("docker_read").toBool());
        if (m_terminalWidget && m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked) {
            m_terminalWidget->setWorkspaceTarget(currentSharedMachineCatalog(), m_workspaceMachineMenu->currentRoot());
            refreshTerminalRemoteContainers();
        }
        if (m_dashboardFactory)
            m_dashboardFactory->setMachineCatalog(catalog);
        for (const auto &page : m_dashboardPages) {
            if (page)
                page->setMachineCatalog(catalog);
        }
        updateWorkspaceMachineAccess();
        updateWorkspaceMachineLabels();
        if (m_remoteAccess->scopedClient() && m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked)
            m_remoteWidget->refreshScopedMachines();
    });
}

QJsonObject MainWindow::connectionGroup(const QString &name) const
{
    for (const auto &entry : m_connectionGroups) {
        const auto group = entry.toObject();
        if (group.value("name").toString() == name)
            return group;
    }
    return {};
}

void MainWindow::refreshConnectionGroups()
{
    if (m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked)
        return;
    if (m_connectionGroupsPending) {
        m_connectionGroupsRefreshAgain = true;
        return;
    }

    QString error;
    const auto program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        if (m_openConnectionGroupsAfterRefresh)
            statusBar()->showMessage(error, 8000);
        m_openConnectionGroupsAfterRefresh = false;
        return;
    }

    m_connectionGroupsPending = true;
    auto *command = new RemoteCommand(this);
    command->run(program, {"remote", "group-list", "--auth", "never"},
                 [this, command](bool ok, const QByteArray &output) {
        command->deleteLater();
        m_connectionGroupsPending = false;
        const auto result = QJsonDocument::fromJson(output);
        const bool available = ok && result.isArray()
            && m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked;
        m_connectionGroups = available ? result.array() : QJsonArray{};
        updateWorkspaceMachineAccess();
        updateWorkspaceMachineLabels();
        if (m_openConnectionGroupsAfterRefresh) {
            m_openConnectionGroupsAfterRefresh = false;
            if (available)
                showConnectionGroups();
            else
                statusBar()->showMessage(tr("Could not load blue/green targets from the broker."), 8000);
        }
        if (m_connectionGroupsRefreshAgain) {
            m_connectionGroupsRefreshAgain = false;
            refreshConnectionGroups();
        }
    });
}

void MainWindow::openConnectionGroups()
{
    if (m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked) {
        statusBar()->showMessage(tr("Unlock remote access to manage blue/green targets."), 8000);
        return;
    }

    m_openConnectionGroupsAfterRefresh = true;
    refreshConnectionGroups();
}

namespace {
class TargetActions final : public QDialogButtonBox {
public:
    explicit TargetActions(QWidget *parent) : QDialogButtonBox(Save | Cancel, parent)
    {
        setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Fixed);
    }

protected:
    void resizeEvent(QResizeEvent *event) override
    {
        QDialogButtonBox::resizeEvent(event);
        if (event->oldSize().width() == event->size().width())
            return;

        auto *focused = focusWidget();
        const bool restoreFocus = focused && focused->hasFocus() && isAncestorOf(focused);

        // Measure the actual translated row, including platform button spacing.
        setOrientation(Qt::Horizontal);
        if (sizeHint().width() > event->size().width())
            setOrientation(Qt::Vertical);

        // Some styles hide and reinsert the buttons when rebuilding the row.
        if (restoreFocus && !focused->hasFocus() && focused->isVisible() && focused->isEnabled())
            focused->setFocus(Qt::OtherFocusReason);
    }
};
}

void MainWindow::showConnectionGroups()
{
    auto *dialog = new dockpipe::ui::ContentDialog(this, tr("Blue/green targets"));
    auto *content = new QWidget;
    auto *layout = new QFormLayout(content);
    layout->setContentsMargins(0, 0, 0, 0);
    layout->setRowWrapPolicy(QFormLayout::WrapLongRows);
    layout->setFieldGrowthPolicy(QFormLayout::AllNonFixedFieldsGrow);

    auto *groups = new QComboBox(dialog);
    groups->addItem(tr("New target"));
    for (const auto &item : m_connectionGroups) {
        const auto group = item.toObject();
        groups->addItem(group.value("name").toString(), group);
    }
    auto *name = new QLineEdit(dialog);
    name->setPlaceholderText(tr("Target name"));
    const QString blueLabel = tr("Blue");
    const QString greenLabel = tr("Green");
    auto *blue = new dockpipe::ui::MachineSelectionComboBox(blueLabel, dialog);
    auto *green = new dockpipe::ui::MachineSelectionComboBox(greenLabel, dialog);
    for (const auto &value : m_pairedMachineRecords) {
        const auto data = value.toObject();
        const auto node = data.value("node").toString();
        const auto fingerprint = data.value("fingerprint").toString();
        if (node.isEmpty() || fingerprint.isEmpty())
            continue;
        const QJsonObject member{{"node", node}, {"fingerprint", fingerprint}};
        blue->addItem(node, member);
        green->addItem(node, member);
    }
    blue->setCurrentIndex(-1);
    green->setCurrentIndex(-1);
    layout->addRow(tr("Target"), groups);
    layout->addRow(tr("Name"), name);
    layout->addRow(blueLabel, blue);
    layout->addRow(greenLabel, green);
    auto *detail = new QLabel(dialog);
    detail->setWordWrap(true);
    detail->setTextFormat(Qt::PlainText);
    layout->addRow(detail);
    auto *buttons = new TargetActions(dialog);
    auto *use = buttons->addButton(tr("Use in Run on"), QDialogButtonBox::ActionRole);
    use->setEnabled(false);
    dialog->setContent(content, buttons, 540);

    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
    connect(groups, &QComboBox::currentIndexChanged, dialog, [groups, name, blue, green, detail, use]() {
        const auto group = groups->currentData().toJsonObject();
        name->setText(group.value("name").toString());
        name->setReadOnly(!group.isEmpty());
        const auto members = group.value("members").toArray();
        blue->setCurrentIndex(members.size() == 2 ? blue->findData(members.at(0).toObject()) : -1);
        green->setCurrentIndex(members.size() == 2 ? green->findData(members.at(1).toObject()) : -1);
        const auto online = group.value("online").toArray();
        if (group.isEmpty())
            detail->clear();
        else if (online.isEmpty())
            detail->setText(tr("No machines online."));
        else if (online.size() == 1)
            detail->setText(tr("%1 is online.").arg(online.first().toObject().value("node").toString()));
        else
            detail->setText(tr("Both machines are online. Choose a machine when you run."));
        use->setEnabled(!group.isEmpty());
    });
    connect(use, &QPushButton::clicked, dialog, [this, dialog, groups]() {
        m_preferredConnectionGroup = groups->currentData().toJsonObject().value("name").toString();
        dialog->accept();
        openWorkflowPicker();
    });
    connect(buttons, &QDialogButtonBox::accepted, dialog, [this, dialog, buttons, name, blue, green, detail]() {
        const auto first = blue->currentData().toJsonObject();
        const auto second = green->currentData().toJsonObject();
        const auto groupName = name->text().trimmed();
        if (groupName.isEmpty() || first.isEmpty() || second.isEmpty() || first == second) {
            detail->setText(tr("Enter a name and choose two different paired machines."));
            return;
        }

        QString error;
        const auto program = DockpipeChoices::operatorDockpipeBinary(&error);
        if (program.isEmpty()) {
            detail->setText(error);
            return;
        }
        auto requestFile = std::make_shared<QTemporaryFile>();
        const QJsonObject request{{"name", groupName}, {"members", QJsonArray{first, second}}};
        const QByteArray payload = QJsonDocument(request).toJson(QJsonDocument::Compact);
        if (!requestFile->open() || requestFile->write(payload) != payload.size() || !requestFile->flush()) {
            detail->setText(tr("Could not prepare the blue/green target."));
            return;
        }
        requestFile->close();

        buttons->setEnabled(false);
        auto *command = new RemoteCommand(dialog);
        connect(command, &RemoteCommand::output, detail, [detail](const QString &message) {
            detail->setText(message.trimmed().right(1024));
        });
        command->run(program, {"remote", "group-save", "--request", requestFile->fileName(), "--auth", "never"},
                     [this, dialog, buttons, requestFile, command](bool ok, const QByteArray &) {
            command->deleteLater();
            buttons->setEnabled(true);
            if (ok) {
                refreshConnectionGroups();
                dialog->accept();
            }
        });
    });
    dialog->openFor(focusWidget(), groups);
}

void MainWindow::updateWorkspaceMachineLabels()
{
    if (!m_workspaceMachineMenu)
        return;
    const bool local = m_workspaceMachineMenu->currentTarget().isEmpty();
    const QSignalBlocker runBlocker(m_runTarget);
    const QSignalBlocker pickerBlocker(m_pickerTarget);
    m_runTarget->clear();
    m_runTarget->addItem(tr("This computer"), QString());
    for (const auto &node : m_pairedMachines)
        m_runTarget->addItem(node, node);
    const auto selectedNode = m_workspaceMachineMenu->currentTarget().value("node").toString();
    if (m_runTarget->findData(selectedNode) < 0)
        m_runTarget->addItem(tr("%1 · Unavailable").arg(selectedNode), selectedNode);
    m_runTarget->setCurrentIndex(m_runTarget->findData(selectedNode));
    dockpipe::ui::refreshMachineSelectionLabel(*m_runTarget);

    const auto selectedDelivery = m_pickerTarget->currentData().toJsonObject();
    m_pickerTarget->clear();
    m_pickerTarget->addItem(m_workspaceMachineMenu->text());
    for (const auto &item : m_connectionGroups) {
        const auto group = item.toObject();
        const auto name = group.value("name").toString();
        const auto online = group.value("online").toArray();
        QString label = tr("%1 · No machines online").arg(name);
        if (online.size() == 1)
            label = tr("%1 · %2 online").arg(name, online.first().toObject().value("node").toString());
        else if (online.size() == 2)
            label = tr("%1 · Choose a machine").arg(name);
        m_pickerTarget->addItem(label, QJsonObject{{"group", name}});
    }
    QSet<QString> deliveryNodes;
    for (const auto &entry : m_workspaceMachineMenu->catalog()) {
        const auto catalog = entry.toObject();
        const auto target = catalog.value("target").toObject();
        if (!catalog.value("workflow_only").toBool() || target.value("node").toString().isEmpty()
            || m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked)
            continue;
        deliveryNodes.insert(target.value("node").toString());
        m_pickerTarget->addItem(target.value("node").toString(), QVariant::fromValue(target));
    }
    auto *deliveryModel = qobject_cast<QStandardItemModel *>(m_pickerTarget->model());
    for (const auto &node : m_pairedMachines) {
        if (deliveryNodes.contains(node))
            continue;
        m_pickerTarget->addItem(tr("%1 · Workflow access unavailable").arg(node));
        if (deliveryModel)
            deliveryModel->item(m_pickerTarget->count() - 1)->setEnabled(false);
    }
    if (!selectedDelivery.isEmpty()) {
        const auto data = QVariant::fromValue(selectedDelivery);
        int index = m_pickerTarget->findData(data);
        if (index < 0) {
            const auto name = selectedDelivery.value("group").toString(selectedDelivery.value("node").toString());
            m_pickerTarget->addItem(tr("%1 · Unavailable").arg(name), data);
            index = m_pickerTarget->count() - 1;
            if (deliveryModel)
                deliveryModel->item(index)->setEnabled(false);
        }
        m_pickerTarget->setCurrentIndex(index);
    }
    m_pickerTarget->setEnabled(m_pickerTarget->count() > 1);
    dockpipe::ui::refreshMachineSelectionLabel(*m_pickerTarget);
    updateWorkflowPreview();
    if (local)
        return;

    const QString rootId = m_workspaceMachineMenu->currentRoot();
    QString label = rootId.isEmpty() ? tr("Shared folders") : rootId;
    for (const auto &value : currentSharedMachineCatalog().value("roots").toArray()) {
        const auto root = value.toObject();
        if (root.value("id").toString() != rootId)
            continue;
        const QString name = root.value("name").toString();
        if (!name.isEmpty())
            label = name;
        break;
    }
    m_workspaceButton->setText(label);
    m_workspaceButton->setToolTip(m_workspaceMachineMenu->text());
    const auto group = m_workspaceMachineMenu->currentGroup();
    m_workspacePath->setText(group.isEmpty() ? m_workspaceMachineMenu->currentTarget().value("node").toString() : group);
    m_workspacePath->setToolTip(m_workspaceMachineMenu->text());
}

void MainWindow::chooseWorkspaceMachine(const QJsonObject &target, const QString &root, const QString &group)
{
    if (property("workspaceMachineSwitching").toBool()
        || property("workspaceChangePending").toBool() || property("leaveConfirmationPending").toBool())
        return;
    if (!property("workspaceMachineCommitFailed").toBool()
        && target == m_workspaceMachineMenu->currentTarget() && root == m_workspaceMachineMenu->currentRoot()
        && group == m_workspaceMachineMenu->currentGroup())
        return;

    QJsonObject catalog;
    QJsonObject rootGrant;
    if (!target.isEmpty()) {
        if (m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked) {
            m_remoteAccess->unlock();
            return;
        }
        for (const auto &value : m_workspaceMachineMenu->catalog()) {
            const auto candidate = value.toObject();
            if (candidate.value("target").toObject() == target) {
                catalog = candidate;
                break;
            }
        }
        for (const auto &value : catalog.value("roots").toArray()) {
            if (value.toObject().value("id").toString() == root)
                rootGrant = value.toObject();
        }
        if (catalog.isEmpty() || (!root.isEmpty() && rootGrant.isEmpty())) {
            statusBar()->showMessage(tr("This machine or root changed. Refresh machines and select it again."), 8000);
            return;
        }
    }

    bool protectedWork = (m_workflowEditor && m_workflowEditor->operationPending())
        || m_projectFiles->hasUnsavedChanges() || m_projectFiles->filesOperationPending()
        || !m_projectGit->confirmLeave() || m_dockerWidget->controlPending();
    for (auto *client : m_projectGit->findChildren<ProjectGitClient *>())
        protectedWork = protectedWork || client->busy();
    if (auto *message = m_projectGit->findChild<QLineEdit *>("gitCommitMessage"))
        protectedWork = protectedWork || !message->text().trimmed().isEmpty();
    if (protectedWork) {
        statusBar()->showMessage(tr("Save or discard open drafts and finish active operations before changing machines."), 10000);
        return;
    }
    QString error;
    for (const auto &page : m_dashboardPages) {
        if (page && !page->canChangeSharedMachineContext(&error)) {
            statusBar()->showMessage(error, 10000);
            return;
        }
    }

    // All checks above are side-effect free. Commit without yielding to the event
    // loop so another view cannot start a write between context checks and binding.
    setProperty("workspaceMachineSwitching", true);
    const auto denyCommit = [this, target, root, group](const QString &detail) {
    // No request is redirected to localhost. Preserve the exact attempted
    // selection and deny interaction if an unexpected commit precondition fails.
    m_projectFiles->setEnabled(false);
    m_projectGit->setEnabled(false);
    m_dockerWidget->setEnabled(false);
    for (const auto &page : m_dashboardPages) {
        if (page)
            page->setEnabled(false);
    }
    if (m_terminalWidget)
        m_terminalWidget->setEnabled(false);
    m_workspaceMachineMenu->setCurrent(target, root, group);
    setProperty("workspaceMachineCommitFailed", true);
    setProperty("workspaceMachineSwitching", false);
    statusBar()->showMessage(detail.isEmpty()
        ? tr("Choose another computer or reconnect this machine before running.") : detail, 10000);
    };
    WorkspaceFilesClient::Context files;
    files.generation = WorkspaceFilesController::get(m_projectFiles)->reader->context().generation + 1;
    if (target.isEmpty()) {
        files.localRoot = m_settings.projectFolder;
    } else {
        files.kind = WorkspaceFilesClient::Context::Kind::Remote;
        files.nodeId = target.value("node").toString();
        files.fingerprint = target.value("fingerprint").toString();
        files.workerGeneration = target.value("generation").toString();
        files.rootId = root;
        files.writeGranted = rootGrant.value("files_write").toBool();
    }
    const bool filesAccepted = WorkspaceFilesController::configure(m_projectFiles, files,
        target.isEmpty() ? WorkspaceFilesClient::RemoteDispatch{} : RemoteWorkspaceFilesDispatch::create(m_projectFiles));
    const bool gitAccepted = target.isEmpty()
        ? RemoteGitContext::configureLocal(m_projectGit, m_settings.projectFolder, &error)
        : RemoteGitContext::configure(m_projectGit, target, root, rootGrant, &error);
    const bool containersAccepted = m_dockerWidget->setFeatureCatalog(catalog, &error);
    if (!filesAccepted || !gitAccepted || !containersAccepted) {
        denyCommit(error);
        return;
    }
    m_projectFiles->setEnabled(target.isEmpty() || rootGrant.value("files_read").toBool());
    m_projectGit->setEnabled(target.isEmpty() || rootGrant.value("git_read").toBool());
    m_dockerWidget->setEnabled(target.isEmpty() || catalog.value("docker_read").toBool());
    bool dashboardsAccepted = true;
    if (m_dashboardFactory)
        dashboardsAccepted = m_dashboardFactory->setSharedMachineContext(catalog, root, &error);
    for (const auto &page : m_dashboardPages) {
        if (page) {
            const bool accepted = page->setSharedMachineContext(catalog, root, &error);
            dashboardsAccepted = accepted && dashboardsAccepted;
            page->setEnabled(accepted);
        }
    }
    if (!dashboardsAccepted) {
        denyCommit(error);
        return;
    }
    if (m_terminalWidget) {
        m_terminalWidget->setEnabled(true);
        m_terminalWidget->setWorkspaceTarget(catalog, root);
    }
    m_workspaceMachineMenu->setCurrent(target, root, group);
    refreshTerminalRemoteContainers();
    if (target.isEmpty())
        updateBasicPage();
    else
        updateWorkspaceMachineLabels();
    setProperty("workspaceMachineCommitFailed", false);
    setProperty("workspaceMachineSwitching", false);
    if (m_projectGit->isEnabled())
        m_projectGit->refresh();
}

void MainWindow::refreshTerminalRemoteContainers()
{
    if (!m_terminalWidget || m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked)
        return;
    if (m_stack->currentWidget() != m_terminalWidget && m_splitView->sidePage() != m_terminalWidget)
        return;

    const auto catalog = currentSharedMachineCatalog();
    const auto target = catalog.value("target").toObject();
    if (target.isEmpty() || !catalog.value("docker_exec").toBool() || !catalog.value("docker_read").toBool()
        || catalog.value("terminal_epoch").toString().isEmpty())
        return;

    const auto request = RemoteFeatureClient::prepareIntent(target, {}, "containers.snapshot", {});
    RemoteFeatureClient::invoke(m_terminalWidget, request, [this, catalog, target](const auto &result) {
        if (m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked || currentSharedMachineCatalog() != catalog)
            return;

        QMap<QString, QString> containers;
        const auto snapshot = result.value.toObject();
        const auto rows = snapshot.value("containers").toArray();
        if (result.outcome == RemoteFeatureClient::Outcome::Success && snapshot.value("available").toBool()
            && rows.size() <= 256) {
            static const QRegularExpression fullId(QStringLiteral("\\A[0-9a-f]{64}\\z"));
            for (const auto &entry : rows) {
                const auto row = entry.toObject();
                const auto id = row.value("ID").toString();
                const auto name = row.value("Names").toString();
                if (row.value("State") == "running" && fullId.match(id).hasMatch() && !name.isEmpty())
                    containers.insert(id, name);
            }
        }
        m_terminalWidget->setRemoteContainers(catalog, containers);
    });
}

void MainWindow::openRemoteContainerExec(const QJsonObject &catalog, const QString &container, const QString &shell)
{
    if (!m_dashboardFactory)
        return;
    auto *dialog = new QDialog(this);
    dialog->setObjectName("remoteContainerTerminal");
    dialog->setAttribute(Qt::WA_DeleteOnClose);
    dialog->setWindowTitle(tr("Container terminal · %1 · %2")
        .arg(catalog.value("target").toObject().value("node").toString(), container.left(12)));
    dialog->resize(1000, 640);
    auto *layout = new QVBoxLayout(dialog);
    auto *terminal = new TerminalWidget(m_dashboardFactory->terminals(), {}, dialog, TerminalWidget::Mode::Dashboard);
    QString error;
    if (!terminal->setContainerContext(catalog, container, shell, &error)) {
        dialog->deleteLater();
        statusBar()->showMessage(error, 10000);
        return;
    }
    layout->addWidget(terminal);
    dialog->show();
}
