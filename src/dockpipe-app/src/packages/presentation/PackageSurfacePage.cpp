#include "PackageSurfacePage.h"
#include "InventoryListPresentation.h"
#include "ResponsiveWidth.h"

#include "PackageDisplayWidget.h"
#include "SurfaceLaunchEnvironment.h"
#include "Context.h"
#include "ContextStore.h"
#include "SessionManager.h"

#include <QComboBox>
#include <QDateTime>
#include <QHBoxLayout>
#include <QHeaderView>
#include <QResizeEvent>
#include <QShowEvent>
#include <QHideEvent>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QMenu>
#include <QAction>
#include <QMenuBar>
#include <QSignalBlocker>
#include <QSet>
#include <QTableWidget>
#include <QTimer>
#include <QVBoxLayout>
#include <algorithm>

namespace {
const QByteArray eventPrefix("::dockpipe-surface::");
constexpr int maximumOperationBytes = 2 * PackageSurfacePage::maximumEventBytes;
bool boundedText(const QJsonValue &value, int maximum = 4096)
{
    return value.isString() && value.toString().size() <= maximum;
}
}

PackageSurfacePage::PackageSurfacePage(SessionManager &sessions, QWidget *parent)
    : QWidget(parent), m_sessions(sessions), m_snapshotId(Context::createNew().id), m_actionId(Context::createNew().id)
{
    setObjectName("packageSurfacePage");
    auto *layout = new QVBoxLayout(this);
    m_toolbar = new QBoxLayout(QBoxLayout::TopToBottom);
    m_providerSelector = new QComboBox;
    m_providerSelector->setObjectName("surfaceProvider");
    m_providerSelector->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Fixed);
    m_toolbar->addWidget(m_providerSelector);
    m_resourceSelector = new QComboBox;
    m_resourceSelector->setObjectName("surfaceResourceSelector");
    m_resourceSelector->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Fixed);
    m_toolbar->addWidget(m_resourceSelector);
    m_menuBar = new QMenuBar;
    m_menuBar->setObjectName("surfaceMenuBar");
    auto *view = m_menuBar->addMenu(tr("View"));
    auto *details = view->addAction(tr("Details and operation output"));
    details->setCheckable(true);
    m_focusDisplay = view->addAction(tr("Focus package window"));
    m_focusDisplay->setObjectName("focusPackageWindow");
    m_focusDisplay->setShortcut(QKeySequence(Qt::Key_F6));
    m_focusDisplay->setShortcutContext(Qt::WidgetWithChildrenShortcut);
    m_focusDisplay->setVisible(false);
    addAction(m_focusDisplay);
    connect(m_focusDisplay, &QAction::triggered, this, &PackageSurfacePage::focusNavigationDisplay);
    m_actionsMenu = m_menuBar->addMenu(tr("Actions"));
    layout->addWidget(m_menuBar);
    m_refreshAction = view->addAction(tr("Refresh"));
    m_refreshAction->setObjectName("refreshPackageWindow");
    m_cancelAction = view->addAction(tr("Cancel operation"));
    m_refresh = new QPushButton(tr("Refresh"));
    m_refresh->setObjectName("surfaceRefresh");
    m_toolbarButtons = new QHBoxLayout;
    m_toolbarButtons->addWidget(m_refresh);
    m_cancel = new QPushButton(tr("Cancel operation"));
    m_cancel->setObjectName("surfaceCancel");
    m_toolbarButtons->addWidget(m_cancel);
    m_toolbar->addLayout(m_toolbarButtons);
    layout->addLayout(m_toolbar);
    m_status = new QLabel(tr("Choose a provider to inspect its resources."));
    m_status->setTextFormat(Qt::PlainText);
    m_status->setObjectName("surfaceStatus");
    m_status->setWordWrap(true);
    layout->addWidget(m_status);
    m_table = new QTableWidget(0, 2);
    dockpipe::ui::styleInventoryList(*m_table, dockpipe::ui::InventoryListStyle::Embedded);
    m_table->setObjectName("surfaceResources");
    m_table->setHorizontalHeaderLabels({tr("Resource"), tr("State")});
    m_table->horizontalHeader()->setSectionResizeMode(0, QHeaderView::Stretch);
    m_table->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_table->setSelectionMode(QAbstractItemView::SingleSelection);
    m_table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    layout->addWidget(m_table, 2);
    m_details = new QPlainTextEdit;
    m_details->setReadOnly(true);
    m_details->setObjectName("surfaceDetails");
    layout->addWidget(m_details, 1);
    m_details->hide();
    m_display = new PackageDisplayWidget;
    m_display->setObjectName("surfaceNativeDisplay");
    m_display->setMinimumHeight(200);
    m_display->hide();
    layout->insertWidget(3, m_display, 4);

    m_output = new QPlainTextEdit;
    m_output->setReadOnly(true);
    m_output->setMaximumBlockCount(200);
    m_output->setObjectName("surfaceOutput");
    layout->addWidget(m_output, 1);
    m_output->hide();
    connect(details, &QAction::toggled, this, [this](bool shown) {
        m_details->setVisible(shown);
        m_output->setVisible(shown);
    });
    connect(m_resourceSelector, &QComboBox::currentIndexChanged, this, [this](int index) {
        if (index >= 0 && index < m_resources.size())
            m_table->selectRow(index);
    });
    m_poll = new QTimer(this);
    m_poll->setInterval(5000);
    m_poll->setObjectName("surfacePoll");
    m_snapshotDeadline = new QTimer(this);
    m_snapshotDeadline->setSingleShot(true);
    m_launchDeadline = new QTimer(this);
    m_launchDeadline->setObjectName("surfaceLaunchDeadline");
    m_launchDeadline->setSingleShot(true);
    connect(m_launchDeadline, &QTimer::timeout, this, [this]() {
        cancelLaunch(m_expectedLaunchId);
        setStatus(tr("The launched resource did not report a matching display within 120 seconds."));
    });
    m_actionDeadline = new QTimer(this);
    m_actionDeadline->setSingleShot(true);
    connect(m_poll, &QTimer::timeout, this, &PackageSurfacePage::refresh);
    connect(m_refresh, &QPushButton::clicked, this, &PackageSurfacePage::refresh);
    connect(m_refreshAction, &QAction::triggered, m_refresh, &QPushButton::click);
    connect(m_cancelAction, &QAction::triggered, m_cancel, &QPushButton::click);
    connect(m_providerSelector, &QComboBox::currentIndexChanged, this, &PackageSurfacePage::selectProvider);
    connect(m_table, &QTableWidget::itemSelectionChanged, this, [this]() {
        m_navigationPending = false;
        if (m_table->currentRow() >= 0) {
            m_preferredResourceId.clear();
            cancelLaunch(m_expectedLaunchId);
        }
        showResource();
    });
    connect(m_cancel, &QPushButton::clicked, this, [this]() {
        if (m_actionBusy)
            failOperation(m_actionId, tr("Operation cancelled. Refresh to inspect the current state."));
        else if (m_snapshotBusy)
            failOperation(m_snapshotId, tr("Refresh cancelled. Displayed state is stale."));
    });
    connect(m_snapshotDeadline, &QTimer::timeout, this, [this]() {
        failOperation(m_snapshotId, tr("Refresh timed out. Displayed state is stale."));
    });
    connect(m_actionDeadline, &QTimer::timeout, this, [this]() {
        failOperation(m_actionId, tr("Operation timed out. Refresh to inspect the current state."));
    });
    connect(&m_sessions, &SessionManager::sessionOutput, this, &PackageSurfacePage::receiveOutput);
    connect(&m_sessions, &SessionManager::sessionFailed, this, [this](const QString &id, const QString &error) {
        if (id == m_pendingFocusSession)
            m_pendingFocusSession.clear();
        m_displayLaunches.remove(id);
        const bool terminal = !m_sessions.isRunning(id);
        failOperation(id, error);
        // Startup failures remove the process without emitting sessionStopped.
        // A running process still owns its slot until its stop notification.
        if (terminal && ownsSession(id)) {
            finishOperation(id, false);
            if (id == m_snapshotId)
                drainInventoryRequest();
        }
    });
    connect(&m_sessions, &SessionManager::sessionStopped, this, [this](const QString &id, int code, QProcess::ExitStatus status) {
        if (id == m_pendingFocusSession)
            m_pendingFocusSession.clear();
        m_displayLaunches.remove(id);
        finishOperation(id, code == 0 && status == QProcess::NormalExit);
        if (id == m_snapshotId) {
            drainInventoryRequest();
            if (m_navigationPending && !m_snapshotBusy)
                this->refresh();
        }
    });
    updateActions();
}

PackageSurfacePage::~PackageSurfacePage()
{
    disconnect(&m_sessions, nullptr, this, nullptr);
    cancelOperations();
}

void PackageSurfacePage::setWorkspace(const QString &workdir, const QString &binary)
{
    if (m_workdir == workdir && m_binary == binary)
        return;
    recordInventoryTransition("workspace-reset");
    cancelOperations();
    m_workdir = workdir;
    m_binary = binary;
    cancelLaunch(m_expectedLaunchId);
    resetNavigationDisplay();
    m_resources.clear();
    {
        const QSignalBlocker block(m_resourceSelector);
        m_resourceSelector->clear();
    }
    m_preferredResourceId.clear();
    emit resourceInventoryChanged({});
    emit instanceStatesObserved({}, 0);
    m_display->clearDisplay();
    m_display->hide();
    emit displaysChanged({});
    m_table->setRowCount(0);
    m_details->clear();
    m_output->clear();
    setStatus(tr("State has not been refreshed."));
    updateActions();
}

void PackageSurfacePage::setProviders(const QVector<ResolverMeta> &providers)
{
    bool unchanged = providers.size() == m_providers.size();
    for (int index = 0; unchanged && index < providers.size(); ++index) {
        const auto &before = m_providers[index];
        const auto &after = providers[index];
        unchanged = before.name == after.name && before.title == after.title && before.version == after.version
            && before.processSnapshot == after.processSnapshot
            && before.surface.id == after.surface.id && before.surface.title == after.surface.title
            && before.surface.packageRoot == after.surface.packageRoot
            && before.surface.snapshot == after.surface.snapshot && before.surface.actions.size() == after.surface.actions.size()
            && before.surface.nativeDisplay.interfaceVersion == after.surface.nativeDisplay.interfaceVersion
            && before.surface.nativeDisplay.packageRoot == after.surface.nativeDisplay.packageRoot
            && before.surface.nativeDisplay.libraries == after.surface.nativeDisplay.libraries;
        for (int action = 0; unchanged && action < before.surface.actions.size(); ++action) {
            const auto &left = before.surface.actions[action];
            const auto &right = after.surface.actions[action];
            unchanged = left.id == right.id && left.title == right.title && left.scope == right.scope
                && left.workflow == right.workflow && left.workflowId == right.workflowId
                && left.launchEnvironment == right.launchEnvironment;
        }
    }
    if (unchanged)
        return;
    recordInventoryTransition("providers-reset");
    const QString selected = m_providerSelector->currentData().toString();
    cancelOperations();
    m_providers = providers;
    m_providerSelector->blockSignals(true);
    m_providerSelector->clear();
    for (const auto &entry : providers)
        m_providerSelector->addItem(entry.title.isEmpty() ? entry.name : entry.title, entry.name);
    const int previous = m_providerSelector->findData(selected);
    if (previous >= 0)
        m_providerSelector->setCurrentIndex(previous);
    m_providerSelector->blockSignals(false);
    selectProvider();
}

const ResolverMeta *PackageSurfacePage::provider() const
{
    const int index = m_providerSelector->currentIndex();
    return index >= 0 && index < m_providers.size() ? &m_providers[index] : nullptr;
}

bool PackageSurfacePage::canDisablePage() const
{
    return !m_actionBusy && !m_sessions.isRunning(m_actionId);
}

void PackageSurfacePage::setActive(bool active)
{
    if (!active) {
        m_navigationPending = false;
        // A live panel may move to a dashboard while this page is away.
        // Return to the retained window without briefly taking the panel back.
        if (m_active && m_navigationDisplay && m_expectedLaunchId.isEmpty() && m_preferredResourceId.isEmpty()) {
            const QString id = navigationResourceId();
            if (!id.isEmpty() && selectedResource() != id) {
                m_active = false;
                selectResourceById(id);
            }
        }
    }
    if (active && !m_active && m_preferredResourceId.isEmpty() && selectedResource().isEmpty())
        m_selectInitialResource = true;
    if (active)
        m_pendingFocusSession.clear();
    m_active = active;
    updateActions();
    if (active && isVisible()) {
        m_poll->start();
        refresh();
    } else {
        m_poll->stop();
        if (m_snapshotBusy && !m_processOnlySnapshot)
            failOperation(m_snapshotId, tr("Refresh paused. Displayed state is stale."));
    }
}

void PackageSurfacePage::resizeEvent(QResizeEvent *event)
{
    QWidget::resizeEvent(event);
    updateToolbarLayout();
}

void PackageSurfacePage::updateToolbarLayout()
{
    const auto margins = layout()->contentsMargins();
    const int available = width() - margins.left() - margins.right();
    const int selectorWidth = std::max(m_providerSelector->sizeHint().width(),
                                       m_resourceSelector->sizeHint().width());
    const int required = 2 * selectorWidth + m_toolbarButtons->sizeHint().width() + 2 * m_toolbar->spacing();
    const bool compact = dockpipe::ui::widthClass(width()) == dockpipe::ui::WidthClass::Compact;
    const bool stack = compact && available < required;
    m_toolbar->setDirection(stack ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
    m_toolbar->setStretch(0, stack ? 0 : 1);
    if (stack)
        m_toolbar->setStretch(1, 0);
    else
        m_toolbar->setStretch(1, compact ? 1 : 2);
}

void PackageSurfacePage::showEvent(QShowEvent *event)
{
    QWidget::showEvent(event);
    if (m_active) {
        m_poll->start();
        QTimer::singleShot(0, this, &PackageSurfacePage::refresh);
    }
}

void PackageSurfacePage::hideEvent(QHideEvent *event)
{
    QWidget::hideEvent(event);
    m_navigationPending = false;
    m_poll->stop();
    if (m_snapshotBusy)
        failOperation(m_snapshotId, tr("Refresh paused. Displayed state is stale."));
}

void PackageSurfacePage::selectProvider()
{
    recordInventoryTransition("provider-selection-reset");
    m_preferredResourceId.clear();
    cancelOperations();
    cancelLaunch(m_expectedLaunchId);
    resetNavigationDisplay();
    m_resources.clear();
    {
        const QSignalBlocker block(m_resourceSelector);
        m_resourceSelector->clear();
    }
    emit resourceInventoryChanged({});
    emit instanceStatesObserved({}, 0);
    m_display->clearDisplay();
    m_display->hide();
    emit displaysChanged({});
    m_table->setRowCount(0);
    m_details->clear();
    m_output->clear();
    for (auto *button : m_actions.keys())
        delete button;
    m_actions.clear();
    if (const auto *selected = provider()) {
        for (const auto &action : selected->surface.actions) {
            auto *button = new QAction(action.title, this);
            button->setObjectName("surfaceAction-" + action.id);
            m_actions.insert(button, action);
            m_actionsMenu->addAction(button);
            connect(button, &QAction::triggered, this, [this, action]() { runAction(action); });
        }
    }
    setStatus(tr("State has not been refreshed."));
    updateActions();
    refresh();
}

QString PackageSurfacePage::selectedResource() const
{
    const int row = m_table->currentRow();
    return row >= 0 && row < m_resources.size() ? m_resources[row].id : QString();
}

void PackageSurfacePage::setStatus(const QString &text, bool routine)
{
    m_routineStatus = routine;
    m_status->setText(text);
    m_status->setVisible(!routine || !m_focusDisplay->isVisible());
}

void PackageSurfacePage::updateActions()
{
    updateToolbarLayout();
    const int row = m_table->currentRow();
    for (auto entry = m_actions.cbegin(); entry != m_actions.cend(); ++entry) {
        const bool available = entry.value().scope == "surface"
            || (row >= 0 && row < m_resources.size() && m_stateFresh && m_resources[row].actions.contains(entry.value().id));
        entry.key()->setEnabled(available && !m_actionBusy);
    }
    const bool hasDisplay = row >= 0 && row < m_resources.size() && (m_resources[row].displayProcessId > 0 || m_resources[row].packageDisplay);
    const bool displayVisible = hasDisplay && m_stateFresh && m_active && isVisible() && m_expectedLaunchId.isEmpty();
    // Keep at most one opted-in window attached while other package views
    // use the ordinary display. Never acquire a hidden process on refresh.
    const bool navigation = displayVisible && m_resources[row].displayProcessId > 0
        && m_resources[row].id == navigationResourceId();
    m_focusDisplay->setVisible(navigation);
    const bool direct = !navigationResourceId().isEmpty();
    m_providerSelector->setVisible(!direct);
    m_resourceSelector->setVisible(!direct || m_resources.size() > 1);
    m_refresh->setVisible(!navigation);
    m_cancel->setVisible(!navigation);
    m_refreshAction->setVisible(navigation);
    m_cancelAction->setVisible(navigation && (m_actionBusy || m_snapshotBusy));
    m_status->setVisible(!navigation || !m_routineStatus);
    if (navigation && !m_navigationDisplay) {
        m_navigationDisplay = new PackageDisplayWidget;
        m_navigationDisplay->setObjectName("surfaceNavigationDisplay");
        m_navigationDisplay->setMinimumHeight(200);
        m_navigationDisplay->setRetainProcessOnHide(true);
        m_navigationDisplay->hide();
        static_cast<QVBoxLayout *>(layout())->insertWidget(3, m_navigationDisplay, 4);
    }
    if (m_navigationDisplay && !navigation)
        m_navigationDisplay->hide();
    if (!displayVisible || navigation) {
        m_display->hide();
        m_display->clearDisplay();
    }
    m_table->setVisible(!hasDisplay);
    if (displayVisible) {
        const auto &resource = m_resources[row];
        PackageDisplayMeta display{resource.id, resource.title, resource.displayProcessId, resource.displayStartToken};
        if (resource.packageDisplay) {
            display.nativePackage = provider()->surface.nativeDisplay;
            display.options = resource.displayOptions;
            display.leaseId = resource.id;
        }
        auto *target = navigation ? m_navigationDisplay : m_display;
        target->setDisplay(display);
        target->show();
    }
    m_cancel->setEnabled(m_actionBusy || m_snapshotBusy);
    m_providerSelector->setEnabled(!m_actionBusy);
}

void PackageSurfacePage::showResource()
{
    m_details->clear();
    const int row = m_table->currentRow();
    const QSignalBlocker resourceBlock(m_resourceSelector);
    m_resourceSelector->setCurrentIndex(row);
    if (row >= 0 && row < m_resources.size()) {
        QStringList lines;
        for (auto detail = m_resources[row].details.cbegin(); detail != m_resources[row].details.cend(); ++detail)
            lines.append(detail.key() + ": " + detail.value());
        m_details->setPlainText(lines.join('\n'));
    }
    updateActions();
}

void PackageSurfacePage::resetNavigationDisplay()
{
    delete m_navigationDisplay;
    m_navigationDisplay = nullptr;
}

QString PackageSurfacePage::navigationResourceId() const
{
    if (m_providers.size() != 1 || !provider() || provider()->surface.actions.isEmpty())
        return {};
    const auto &actions = provider()->surface.actions;
    const auto &action = actions.first();
    const QString prefix = QStringLiteral("open-on-navigation.");
    if (action.scope != "surface" || !action.id.startsWith(prefix) || action.id.size() == prefix.size()
        || !supportsWorkflow(action.workflowId))
        return {};
    return action.id.mid(prefix.size());
}

void PackageSurfacePage::focusNavigationDisplay()
{
    if (!m_active || !isVisible())
        return;
    auto *display = m_navigationDisplay && m_navigationDisplay->isVisible() ? m_navigationDisplay : m_display;
    if (m_stateFresh && display->isVisible() && display->focusProcessDisplay())
        return;
    if (m_resourceSelector->isVisible() && m_resourceSelector->isEnabled())
        m_resourceSelector->setFocus(Qt::ShortcutFocusReason);
    else if (m_menuBar->isVisible() && m_menuBar->isEnabled())
        m_menuBar->setFocus(Qt::ShortcutFocusReason);
}

void PackageSurfacePage::openFromNavigation()
{
    if (!m_active || !isVisible() || m_workdir.isEmpty() || navigationResourceId().isEmpty()
        || m_actionBusy || !m_expectedLaunchId.isEmpty() || m_navigationPending || m_processOnlySnapshot)
        return;

    // Consume this gesture only after a successful visible snapshot. Background
    // refreshes and programmatic page selection never create a launch request.
    m_navigationPending = true;
    // A cancelled snapshot may still own the session after a workspace switch.
    // Its stop callback starts a fresh read only if the gesture is still pending.
    if (!m_snapshotBusy && !m_sessions.isRunning(m_snapshotId)) {
        refresh();
        if (!m_snapshotBusy)
            m_navigationPending = false;
    }
}

void PackageSurfacePage::finishNavigation()
{
    if (!m_navigationPending)
        return;
    m_navigationPending = false;
    if (!m_stateFresh || !isVisible() || !m_active || m_actionBusy || !m_expectedLaunchId.isEmpty()
        || !provider() || m_processOnlySnapshot)
        return;

    const auto action = provider()->surface.actions.first();
    const QString resourceId = navigationResourceId();
    for (const auto &resource : m_resources) {
        if (resource.id == resourceId && (resource.displayProcessId > 0 || resource.packageDisplay)) {
            selectResourceById(resourceId);
            return;
        }
    }
    runAction(action);
}

void PackageSurfacePage::refresh()
{
    if (!m_active || !isVisible() || !provider() || m_workdir.isEmpty() || m_snapshotBusy || m_sessions.isRunning(m_snapshotId))
        return;
    runWorkflow(provider()->surface.snapshot, QString(), QString(), true);
}

bool PackageSurfacePage::supportsWorkflow(const QString &workflowId) const
{
    int matchingProviders = 0;
    for (const auto &contribution : m_providers) {
        for (const auto &action : contribution.surface.actions) {
            if (action.scope != "surface" || action.workflowId != workflowId || workflowId.isEmpty())
                continue;
            ++matchingProviders;
        }
    }
    return matchingProviders == 1;
}

bool PackageSurfacePage::prepareLaunchContext(const QVector<ResolverMeta> &providers, Context &invocation,
                                              QString &surfaceId, QString &error)
{
    surfaceId.clear();
    const PackageSurfaceActionMeta *match = nullptr;
    const PackageSurfaceMeta *owner = nullptr;
    for (const auto &provider : providers) {
        for (const auto &action : provider.surface.actions) {
            if (action.scope != "surface" || action.workflowId.isEmpty() || action.workflowId != invocation.workflow)
                continue;
            if (match) {
                error = tr("The installed package launch action is ambiguous or unavailable.");
                return false;
            }
            match = &action;
            owner = &provider.surface;
        }
    }
    if (!match)
        return true;
    if (!SurfaceLaunchEnvironment::apply(invocation, *match, owner->packageRoot, error))
        return false;
    surfaceId = owner->id;
    return true;
}

void PackageSurfacePage::expectLaunch(const QString &workflowId, const QString &launchId, const QString &contextId)
{
    for (int index = 0; index < m_providers.size(); ++index) {
        for (const auto &action : m_providers[index].surface.actions) {
            if (action.scope == "surface" && action.workflowId == workflowId)
                m_providerSelector->setCurrentIndex(index);
        }
    }
    m_navigationPending = false;
    if (!contextId.isEmpty() && !launchId.isEmpty() && !navigationResourceId().isEmpty()
        && supportsWorkflow(workflowId))
        m_displayLaunches.insert(contextId, launchId);
    m_pendingFocusSession.clear();
    m_expectedLaunchId = launchId;
    m_displayReadyReceived = false;
    m_selectInitialResource = false;
    m_launchDeadline->start(120000);
    const QSignalBlocker blockSelection(m_table);
    m_table->clearSelection();
    m_table->setCurrentCell(-1, -1);
    updateActions();
}

void PackageSurfacePage::cancelLaunch(const QString &launchId)
{
    if (launchId.isEmpty() || m_expectedLaunchId != launchId)
        return;
    m_expectedLaunchId.clear();
    m_launchDeadline->stop();
    m_selectInitialResource = false;
    emit launchResolved(launchId);
    updateActions();
}

void PackageSurfacePage::refreshInventory()
{
    recordInventoryTransition("inventory-request");
    if (!provider() || m_workdir.isEmpty())
        return;
    m_inventoryRefreshPending = true;
    drainInventoryRequest();
}

void PackageSurfacePage::refreshProcessInventory()
{
    const auto selected = provider();
    if (m_providers.size() != 1 || !selected || !selected->processSnapshot || m_active
        || m_workdir.isEmpty() || m_snapshotBusy || m_sessions.isRunning(m_snapshotId)) {
        return;
    }

    runWorkflow(selected->surface.snapshot, {}, {}, true, true);
}

void PackageSurfacePage::drainInventoryRequest()
{
    if (!m_inventoryRefreshPending || m_snapshotBusy || m_sessions.isRunning(m_snapshotId))
        return;
    m_inventoryRefreshPending = false;
    if (provider() && !m_workdir.isEmpty())
        runWorkflow(provider()->surface.snapshot, QString(), QString(), true);
}

void PackageSurfacePage::recordInventoryTransition(const QString &transition)
{
    m_inventoryTransitions.append(transition);
    if (m_inventoryTransitions.size() > 32)
        m_inventoryTransitions.removeFirst();
}

QJsonObject PackageSurfacePage::inventoryDiagnostic() const
{
    return {{"transitions", QJsonArray::fromStringList(m_inventoryTransitions)},
        {"active", m_active}, {"visible", isVisible()}, {"snapshot_busy", m_snapshotBusy},
        {"snapshot_running", m_sessions.isRunning(m_snapshotId)},
        {"pending_request", m_inventoryRefreshPending}, {"provider_count", m_providers.size()},
        {"resource_count", m_resources.size()}, {"state_fresh", m_stateFresh},
        {"status", m_status->text().left(1024)}};
}

void PackageSurfacePage::runAction(const PackageSurfaceActionMeta &action)
{
    m_navigationPending = false;
    if (!provider() || m_actionBusy)
        return;
    const QString resource = action.scope == "resource" ? selectedResource() : QString();
    if (action.scope == "resource" && resource.isEmpty())
        return;
    if (!action.workflowId.isEmpty()) {
        emit publicWorkflowRequested(action.workflowId, provider()->surface.id, action.id, resource);
        return;
    }
    runWorkflow(action.workflow, action.id, resource, false);
}

void PackageSurfacePage::runWorkflow(const QString &file, const QString &action, const QString &resource, bool snapshot,
                                     bool processOnly)
{
    if (!provider() || file.isEmpty() || m_sessions.isRunning(snapshot ? m_snapshotId : m_actionId))
        return;
    Context context = Context::createNew();
    context.id = snapshot ? m_snapshotId : m_actionId;
    context.workdir = m_workdir;
    context.workflowFile = file;
    context.dockpipeBinary = m_binary;
    context.maximumOutputLineBytes = maximumEventBytes;
    SessionLaunchOptions options;
    options.notifyWorkflowOutcome = !snapshot;
    context.extraDockpipeEnv = {"DOCKPIPE_SURFACE_ID=" + provider()->surface.id,
        "DOCKPIPE_SURFACE_ACTION_ID=" + action, "DOCKPIPE_SURFACE_RESOURCE_ID=" + resource};
    m_pending[context.id].clear();
    m_received[context.id] = 0;
    m_failures.remove(context.id);
    if (snapshot) {
        recordInventoryTransition("snapshot-start");
        m_snapshotBusy = true;
        m_processOnlySnapshot = processOnly;
        if (processOnly)
            context.extraDockpipeEnv.append(QStringLiteral("DOCKPIPE_SURFACE_SNAPSHOT_MODE=process"));
        m_snapshotReceived = false;
        m_snapshotStartedAt = QDateTime::currentMSecsSinceEpoch();
        m_snapshotInstanceStates.clear();
        m_snapshotDeadline->start(30000);
    } else {
        m_actionBusy = true;
        m_output->clear();
        m_actionDeadline->start(120000);
    }
    setStatus(snapshot ? tr("Refreshing… Previous state is retained.") : tr("Operation running…"), snapshot);
    updateActions();
    if (!m_sessions.launch(context, ContextStore::logsDir(), options))
        finishOperation(context.id, false);
}

void PackageSurfacePage::requestDisplayFocus(const QString &session, const QString &text)
{
    const QString launch = m_displayLaunches.value(session);
    if (launch.isEmpty() || !m_navigationDisplay || m_actionBusy || !m_expectedLaunchId.isEmpty())
        return;
    const QString marker = QStringLiteral("::dockpipe-focus::") + launch;
    if (!text.contains(marker))
        return;
    const auto lines = text.split('\n');
    if (!lines.contains(marker) && !lines.contains(marker + '\r'))
        return;

    if (!m_active && (!m_stateFresh || !m_pendingFocusSession.isEmpty()) && !m_workdir.isEmpty() && provider()) {
        // Keep only the latest gesture. An interrupted poll may still be stopping.
        const bool needsRefresh = m_pendingFocusSession.isEmpty();
        m_pendingFocusSession = session;
        if (needsRefresh)
            refreshInventory();
        return;
    }
    focusCurrentDisplay(session);
}

void PackageSurfacePage::focusCurrentDisplay(const QString &session)
{
    const QString launch = m_displayLaunches.value(session);
    const QString target = navigationResourceId();
    if (launch.isEmpty() || target.isEmpty() || !m_navigationDisplay || !m_stateFresh
        || m_actionBusy || !m_expectedLaunchId.isEmpty())
        return;
    for (const auto &resource : m_resources) {
        if (resource.launchId != launch || resource.displayProcessId <= 0)
            continue;

        // A dashboard widget and its navigation window can share a launch.
        if (m_active != (resource.id == target))
            continue;
        if (!m_active) {
            emit navigationDisplayRequested(resource.id, resource.displayProcessId, resource.displayStartToken, target);
            return;
        }

        // X11 may route keys back under the pointer when an ancestor
        // holds focus. Both targets are siblings of the embedded window.
        QWidget *hostTarget = m_menuBar;
        if (m_resourceSelector->isVisible())
            hostTarget = m_resourceSelector;
        if (m_navigationDisplay->isVisible() && selectedResource() == target
            && m_navigationDisplay->matchesProcess(target, resource.displayProcessId, resource.displayStartToken)
            && m_navigationDisplay->focusProcessDisplay(hostTarget))
            hostTarget->setFocus(Qt::ShortcutFocusReason);
        return;
    }
}

void PackageSurfacePage::receiveOutput(const QString &id, const QString &text)
{
    const QString launch = m_displayLaunches.value(id);
    if (!launch.isEmpty()) {
        if (launch == m_expectedLaunchId && text.contains("::dockpipe-display-closed::")) {
            const QString closed = "::dockpipe-display-closed::" + launch;
            const auto lines = text.split('\n');
            if (lines.contains(closed) || lines.contains(closed + '\r')) {
                cancelLaunch(launch);
                return;
            }
        }
        if (launch == m_expectedLaunchId && !m_displayReadyReceived && m_active && isVisible()
            && text.contains("::dockpipe-display-ready::")) {
            const QString marker = "::dockpipe-display-ready::" + launch;
            const auto lines = text.split('\n');
            if (lines.contains(marker) || lines.contains(marker + '\r')) {
                m_displayReadyReceived = true;
                refreshInventory();
            }
        }
        requestDisplayFocus(id, text);
        return;
    }
    if ((id != m_snapshotId || !m_snapshotBusy) && (id != m_actionId || !m_actionBusy))
        return;
    if (m_failures.contains(id))
        return;
    const QByteArray data = text.toUtf8();
    m_received[id] += data.size();
    if (m_received[id] > maximumOperationBytes) {
        failOperation(id, tr("Package output exceeded the 2 MiB operation capacity."));
        return;
    }
    auto &pending = m_pending[id];
    pending += data;
    while (true) {
        const int newline = pending.indexOf('\n');
        if (newline < 0)
            break;
        const auto line = pending.left(newline);
        pending.remove(0, newline + 1);
        if (line.startsWith(eventPrefix)) {
            if (line.size() > maximumEventBytes) {
                failOperation(id, tr("Package event exceeded the 1 MiB capacity."));
                return;
            }
            QJsonParseError parse;
            const auto document = QJsonDocument::fromJson(line.mid(eventPrefix.size()), &parse);
            QString error;
            if (parse.error != QJsonParseError::NoError || !document.isObject() || !applyEvent(document.object(), error)) {
                failOperation(id, error.isEmpty() ? tr("Package returned an invalid surface event.") : error);
                return;
            }
            if (id == m_snapshotId && document.object().value("kind").toString() == "snapshot") {
                m_snapshotReceived = true;
                captureInstanceStates();
            }
        } else if (id == m_actionId) {
            m_output->appendPlainText(QString::fromUtf8(line).left(4096));
        }
    }
}

void PackageSurfacePage::failOperation(const QString &id, const QString &message)
{
    if ((id != m_snapshotId || !m_snapshotBusy) && (id != m_actionId || !m_actionBusy))
        return;
    if (m_failures.contains(id))
        return;
    m_failures[id] = message;
    if (id == m_snapshotId) {
        // Cancel only the gesture that belonged to this snapshot. A new
        // gesture can arrive while the failed session is stopping.
        m_navigationPending = false;
        recordInventoryTransition("snapshot-failed");
        m_stateFresh = false;
        emit instanceStatesObserved({}, 0);
    }
    setStatus(message);
    updateActions();
    if (id == m_actionId)
        m_output->appendPlainText(message);
    m_sessions.stop(id);
}

void PackageSurfacePage::finishOperation(const QString &id, bool success)
{
    const bool snapshot = id == m_snapshotId && m_snapshotBusy;
    const bool action = id == m_actionId && m_actionBusy;
    if (!snapshot && !action)
        return;
    if (!m_pending[id].isEmpty())
        receiveOutput(id, "\n");
    if (snapshot) {
        recordInventoryTransition(success ? "snapshot-finished" : "snapshot-finished-error");
        m_snapshotBusy = false;
        m_stateFresh = success && m_snapshotReceived && !m_failures.contains(id);
        m_snapshotDeadline->stop();
        if (m_processOnlySnapshot && !m_stateFresh)
            emit resourceInventoryChanged({});
    } else {
        m_actionBusy = false;
        m_actionDeadline->stop();
    }
    if (m_failures.contains(id))
        setStatus(m_failures.value(id));
    else if (!success || (snapshot && !m_snapshotReceived))
        setStatus(tr("Package operation failed or returned no snapshot. Displayed state is stale."));
    else
        setStatus(snapshot ? tr("State refreshed.") : tr("Operation completed. Refreshing state…"), snapshot);
    m_pending.remove(id);
    updateActions();
    if (snapshot) {
        if (!m_failures.contains(id))
            finishNavigation();
        if (m_stateFresh && m_providers.size() == 1)
            emit instanceStatesObserved(m_snapshotInstanceStates, m_snapshotStartedAt);
        else
            emit instanceStatesObserved({}, 0);
        if (m_processOnlySnapshot && m_active)
            QTimer::singleShot(0, this, &PackageSurfacePage::refresh);
        m_processOnlySnapshot = false;
        if (!m_pendingFocusSession.isEmpty() && !m_inventoryRefreshPending) {
            const QString session = m_pendingFocusSession;
            m_pendingFocusSession.clear();
            if (!m_active && m_stateFresh)
                focusCurrentDisplay(session);
        }
    } else {
        refresh();
    }
}

void PackageSurfacePage::cancelOperations()
{
    m_pendingFocusSession.clear();
    m_displayLaunches.clear();
    m_navigationPending = false;
    m_inventoryRefreshPending = false;
    m_snapshotDeadline->stop();
    m_actionDeadline->stop();
    if (m_snapshotBusy)
        m_sessions.stop(m_snapshotId);
    if (m_actionBusy)
        m_sessions.stop(m_actionId);
    m_snapshotBusy = false;
    m_processOnlySnapshot = false;
    m_actionBusy = false;
    m_stateFresh = false;
    m_snapshotStartedAt = 0;
    m_snapshotInstanceStates.clear();
    m_pending.clear();
}

void PackageSurfacePage::captureInstanceStates()
{
    // An instance reported by multiple resources is ambiguous, regardless of
    // whether the resources happen to agree about its state.
    m_snapshotInstanceStates.clear();
    for (const auto &resource : m_resources) {
        if (resource.instanceId.isEmpty())
            continue;

        if (m_snapshotInstanceStates.contains(resource.instanceId))
            m_snapshotInstanceStates[resource.instanceId].clear();
        else
            m_snapshotInstanceStates.insert(resource.instanceId, resource.state);
    }
}

void PackageSurfacePage::selectResourceById(const QString &id)
{
    m_navigationPending = false;
    m_preferredResourceId = id;
    m_selectInitialResource = false;
    for (int row = 0; row < m_resources.size(); ++row) {
        if (m_resources[row].id == id) {
            m_table->selectRow(row);
            m_preferredResourceId.clear();
            return;
        }
    }
    m_table->setCurrentCell(-1, -1);
    m_table->clearSelection();
    showResource();
}

bool PackageSurfacePage::applyEvent(const QJsonObject &event, QString &error)
{
    if (event.value("schema") != QJsonValue(1)) {
        error = tr("Unsupported package surface event schema.");
        return false;
    }
    if (event.value("kind").toString() == "progress") {
        if (!boundedText(event.value("message")) || !boundedText(event.value("phase"), 160)
            || (event.contains("resource_id") && !boundedText(event.value("resource_id"), 256))
            || (event.contains("percent") && (!event.value("percent").isDouble()
                || event.value("percent").toDouble() < 0 || event.value("percent").toDouble() > 100))) {
            error = tr("Invalid package progress event.");
            return false;
        }
        QString progress = event.value("phase").toString() + ": " + event.value("message").toString();
        if (event.contains("percent"))
            progress += QString(" (%1%)").arg(event.value("percent").toDouble());
        setStatus(progress);
        return true;
    }
    const auto values = event.value("resources");
    if (event.value("kind").toString() != "snapshot" || !values.isArray() || values.toArray().size() > maximumResources) {
        error = tr("Package snapshot is invalid or exceeds 256 resources.");
        return false;
    }
    QVector<Resource> resources;
    QSet<QString> seen;
    for (const auto &value : values.toArray()) {
        if (!value.isObject()) {
            error = tr("Invalid package resource.");
            return false;
        }
        const auto object = value.toObject();
        const QString id = object.value("id").toString();
        if (!boundedText(object.value("id"), 256) || id.isEmpty() || id.contains('\n') || id.contains('\r') || id.contains(QChar(0))
            || seen.contains(id) || !boundedText(object.value("title"), 160) || !boundedText(object.value("state"), 160)
            || !object.value("details").isObject() || object.value("details").toObject().size() > 32
            || !object.value("actions").isArray() || object.value("actions").toArray().size() > 32) {
            error = tr("Package resource fields exceed the surface contract.");
            return false;
        }
        seen.insert(id);
        Resource resource{id, object.value("title").toString(), object.value("state").toString(), {}, {}};
        const auto instance = object.value("instance_id").toString();
        if (instance.size() == 32)
            resource.instanceId = instance;
        if (object.contains("display")) {
            const auto value = object.value("display");
            const auto display = value.toObject();
            if (display.value("kind") == QJsonValue("package-native")) {
                if (!value.isObject() || display.size() != 2 || !display.value("options").isObject()
                    || !provider() || provider()->surface.nativeDisplay.interfaceVersion != 1
                    || !PackageDisplayWidget::validateOptions(display.value("options").toObject(), error)) {
                    if (error.isEmpty())
                        error = tr("Invalid package widget display options or missing installed factory.");
                    return false;
                }
                resource.packageDisplay = true;
                resource.displayOptions = display.value("options").toObject();
            } else {
                const auto pid = display.value("process_id");
                const auto token = display.value("process_start_token");
                const double number = pid.toDouble();
                const QString tokenText = token.toString();
                bool control = false;
                for (const auto character : tokenText)
                    control = control || character.unicode() < 32 || character.unicode() == 127;
                if (!value.isObject() || display.size() != 3 || display.value("kind") != QJsonValue("native-window")
                    || !pid.isDouble() || number < 1 || number > 2147483647 || number != qint64(number)
                    || !boundedText(token, 256) || tokenText.isEmpty() || control) {
                    error = tr("Invalid package native display identity.");
                    return false;
                }
                resource.displayProcessId = qint64(number);
                resource.displayStartToken = tokenText;
                resource.dashboardWidget = object.value("dashboard_widget").toBool();
            }
        }
        if (object.contains("launch_id")) {
            const auto launch = object.value("launch_id");
            const QString value = launch.toString();
            bool safe = !value.isEmpty() && value.size() <= 128;
            for (const auto character : value) {
                const bool asciiLetterOrDigit = character.unicode() < 128 && character.isLetterOrNumber();
                const bool punctuation = character == '-' || character == '_' || character == '.';
                safe = safe && (asciiLetterOrDigit || punctuation);
            }
            if (!launch.isString() || !safe) {
                error = tr("Invalid package resource launch identity.");
                return false;
            }
            resource.launchId = value;
        }
        const auto details = object.value("details").toObject();
        for (auto detail = details.begin(); detail != details.end(); ++detail) {
            if (detail.key().size() > 160 || !boundedText(detail.value())) {
                error = tr("Invalid package resource details.");
                return false;
            }
            resource.details.insert(detail.key(), detail.value().toString());
        }
        for (const auto &available : object.value("actions").toArray()) {
            if (!boundedText(available, 64)) {
                error = tr("Invalid package resource action.");
                return false;
            }
            resource.actions.append(available.toString());
        }
        resources.append(resource);
    }
    const QString selected = selectedResource();
    const QSignalBlocker resourceBlock(m_resourceSelector);
    m_resourceSelector->clear();
    for (const auto &resource : resources)
        m_resourceSelector->addItem(resource.title, resource.id);
    m_table->blockSignals(true);
    m_table->clearSelection();
    m_table->setCurrentCell(-1, -1);
    if (m_navigationDisplay && !m_processOnlySnapshot) {
        const bool present = std::any_of(resources.cbegin(), resources.cend(), [this](const Resource &resource) {
            return m_navigationDisplay->matchesProcess(resource.id, resource.displayProcessId, resource.displayStartToken);
        });
        if (!present)
            resetNavigationDisplay();
    }
    m_resources = resources;
    m_stateFresh = true;
    m_table->setRowCount(resources.size());
    for (int row = 0; row < resources.size(); ++row) {
        m_table->setItem(row, 0, new QTableWidgetItem(resources[row].title));
        m_table->setItem(row, 1, new QTableWidgetItem(resources[row].state));
        const auto requestedResource = m_preferredResourceId.isEmpty() ? selected : m_preferredResourceId;
        if (m_expectedLaunchId.isEmpty() && resources[row].id == requestedResource) {
            m_table->selectRow(row);
            m_preferredResourceId.clear();
        }
        if (!m_expectedLaunchId.isEmpty() && (resources[row].displayProcessId > 0 || resources[row].packageDisplay)
            && resources[row].launchId == m_expectedLaunchId) {
            const QString resolved = m_expectedLaunchId;
            m_expectedLaunchId.clear();
            m_launchDeadline->stop();
            m_table->selectRow(row);
            emit launchResolved(resolved);
        }
    }
    if (m_selectInitialResource && m_expectedLaunchId.isEmpty() && m_table->currentRow() < 0 && !resources.isEmpty()) {
        int initialRow = 0;
        for (int row = 0; row < resources.size(); ++row) {
            if (resources[row].displayProcessId > 0 || resources[row].packageDisplay) {
                initialRow = row;
                break;
            }
        }
        m_table->selectRow(initialRow);
    }
    m_selectInitialResource = false;
    m_table->blockSignals(false);
    QVector<PackageDisplayMeta> displays;
    QJsonArray inventory;
    for (const auto &resource : resources) {
        inventory.append(QJsonObject{{"id", resource.id}, {"title", resource.title},
            {"state", resource.state}, {"instance_id", resource.instanceId}});
        if (resource.displayProcessId > 0 || resource.packageDisplay) {
            PackageDisplayMeta display{resource.id, resource.title, resource.displayProcessId, resource.displayStartToken};
            if (resource.packageDisplay) {
                display.nativePackage = provider()->surface.nativeDisplay;
                display.options = resource.displayOptions;
                display.leaseId = resource.id;
            }
            // Saved keys have no provider component. Keep shared surfaces live-only.
            display.dashboardWidget = resource.dashboardWidget && m_providers.size() == 1;
            displays.append(display);
        }
    }
    recordInventoryTransition(QString("snapshot-published-%1").arg(displays.size()));
    if (!m_processOnlySnapshot)
        emit displaysChanged(displays);
    emit resourceInventoryChanged(inventory);
    showResource();
    return true;
}
