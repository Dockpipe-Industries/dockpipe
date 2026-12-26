#include "EnvironmentsPage.h"

#include "AccessMatrixDialog.h"
#include "CanvasIcons.h"
#include "ContentDialog.h"
#include "DockpipeChoices.h"
#include "EnvironmentDialog.h"
#include "InventoryListPresentation.h"
#include "InventoryStatusBadge.h"
#include "OperationFeedback.h"
#include "ResourceCanvas.h"
#include "ResponsivePageHeader.h"
#include "ResponsivePanes.h"
#include "ResponsiveWidth.h"

#include <QComboBox>
#include <QCheckBox>
#include <QCryptographicHash>
#include <QDateTime>
#include <QDialog>
#include <QDialogButtonBox>
#include <QDesktopServices>
#include <QDir>
#include <QFileDialog>
#include <QFile>
#include <QFileInfo>
#include <QFormLayout>
#include <QFrame>
#include <QGridLayout>
#include <QHeaderView>
#include <QJsonObject>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QUuid>
#include <QLocale>
#include <QMenu>
#include <QPlainTextEdit>
#include <QProcess>
#include <QPointer>
#include <QPushButton>
#include <QRegularExpression>
#include <QResizeEvent>
#include <QSaveFile>
#include <QScroller>
#include <QSignalBlocker>
#include <QSizePolicy>
#include <QSpinBox>
#include <QSplitter>
#include <QStackedWidget>
#include <QTabBar>
#include <QTabWidget>
#include <QTabWidget>
#include <QTemporaryFile>
#include <QTreeWidget>
#include <QUrl>
#include <QVBoxLayout>
#include <algorithm>
#include <memory>
#include <utility>

namespace {

constexpr qsizetype maxExplicitFiles = 2048;
const QString localHostId = QStringLiteral("@local");
const QString virtualMachinePrefix = QStringLiteral("vm:");
const QString accessGroupPrefix = QStringLiteral("@access-group:");
// Retain observations for at most three intervals of the VM page's existing
// five-second poll, measured from the start of the provider's observation.
constexpr qint64 maxVmObservationAgeMs = 15000;

qint64 remainingVmObservation(qint64 observedAt)
{
    const auto now = QDateTime::currentMSecsSinceEpoch();
    if (observedAt <= 0 || observedAt > now || now - observedAt >= maxVmObservationAgeMs)
        return 0;
    return maxVmObservationAgeMs - (now - observedAt);
}

QLabel *definitionDetails()
{
    auto *label = new QLabel;
    label->setTextFormat(Qt::PlainText);
    label->setTextInteractionFlags(Qt::TextSelectableByMouse);
    label->setWordWrap(true);
    label->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    return label;
}

QString definitionName(const EnvironmentDefinition &definition)
{
    return definition.name.isEmpty() ? QFileInfo(definition.path).fileName() : definition.name;
}

bool yamlDefinition(const QString &path)
{
    const auto extension = QFileInfo(path).suffix();
    return extension.compare(QStringLiteral("yaml"), Qt::CaseInsensitive) == 0
        || extension.compare(QStringLiteral("yml"), Qt::CaseInsensitive) == 0;
}

dockpipe::ui::InventoryStatusTone inventoryTone(ResourceStatus status)
{
    using dockpipe::ui::InventoryStatusTone;
    switch (status) {
    case ResourceStatus::Running:
        return InventoryStatusTone::Positive;
    case ResourceStatus::Warning:
        return InventoryStatusTone::Warning;
    case ResourceStatus::Error:
        return InventoryStatusTone::Error;
    case ResourceStatus::Neutral:
    case ResourceStatus::Inactive:
        return InventoryStatusTone::Neutral;
    }

    return InventoryStatusTone::Neutral;
}

}

EnvironmentsPage::EnvironmentsPage(QWidget *parent)
    : QWidget(parent), m_client(this)
{
    setObjectName(QStringLiteral("environmentsPage"));
    auto *frame = new QVBoxLayout(this);
    frame->setContentsMargins(0, 0, 0, 0);
    m_back = new QPushButton(tr("← Environments"));
    m_back->hide();
    frame->addWidget(m_back, 0, Qt::AlignLeft);
    m_sections = new QStackedWidget(this);
    m_sections->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    frame->addWidget(m_sections, 1);
    m_inventory = new QWidget(m_sections);
    m_sections->addWidget(m_inventory);

    auto *layout = new QVBoxLayout(m_inventory);
    layout->setContentsMargins(0, 0, 0, 0);

    m_viewTabs = new QTabBar;
    m_viewTabs->setObjectName(QStringLiteral("environmentViewTabs"));
    m_viewTabs->setDrawBase(false);
    m_viewTabs->setElideMode(Qt::ElideRight);
    m_viewTabs->addTab(tr("Canvas"));
    m_viewTabs->addTab(tr("List"));
    m_networkButton = new QPushButton;
    m_networkButton->setObjectName(QStringLiteral("environmentsNetwork"));
    auto *networkMenu = new QMenu(m_networkButton);
    m_networkButton->setMenu(networkMenu);
    m_currentNetwork = networkMenu->addAction(QString());
    m_currentNetwork->setEnabled(false);
    m_workNetwork = networkMenu->addAction(QString());
    m_workNetwork->setEnabled(false);
    m_networkSignIn = networkMenu->addAction(tr("Sign in to network…"), this,
        &EnvironmentsPage::networkSignInRequested);
    m_networkSignIn->setObjectName(QStringLiteral("signInToNetwork"));
    setNetworkSignIn(NetworkSignIn::Hidden);
    networkMenu->addSeparator();
    networkMenu->addAction(tr("Connect to a network…"), this, &EnvironmentsPage::connectNetworkRequested)
        ->setObjectName(QStringLiteral("connectNetwork"));
    networkMenu->addAction(tr("Connect to a hosted network…"), this, &EnvironmentsPage::connectHostedNetworkRequested);
    networkMenu->addAction(tr("New access policy…"), this, &EnvironmentsPage::createAccessMatrix)
        ->setObjectName(QStringLiteral("createNetworkAccessPolicy"));
    networkMenu->addAction(tr("Edit active access policy…"), this, &EnvironmentsPage::editActiveAccessMatrix);
    auto *advanced = networkMenu->addMenu(tr("Advanced"));
    advanced->addAction(tr("Create a network…"), this, &EnvironmentsPage::createNetworkRequested)
        ->setObjectName(QStringLiteral("createNetwork"));
    m_enrollmentAction = advanced->addAction(tr("Allow computers to join…"), this,
        &EnvironmentsPage::networkEnrollmentRequested);
    m_enrollmentAction->setObjectName(QStringLiteral("allowNetworkEnrollment"));
    m_brokerBackup = advanced->addAction(tr("Back up this broker…"), this, &EnvironmentsPage::brokerBackupRequested);
    m_brokerBackup->setObjectName(QStringLiteral("backupNetworkBroker"));
    advanced->addAction(tr("Network settings…"), this, &EnvironmentsPage::networkSettingsRequested);
    setNetworkContext({}, {}, false);
    m_groupsButton = new QPushButton(tr("Blue/green targets…"));
    m_groupsButton->setObjectName(QStringLiteral("environmentBlueGreenTargets"));
    connect(m_groupsButton, &QPushButton::clicked, this, &EnvironmentsPage::blueGreenTargetsRequested);
    m_refreshButton = new QPushButton(tr("Refresh"));
    m_addButton = new QPushButton(tr("Add Environment"));
    m_addButton->setObjectName(QStringLiteral("primaryButton"));
    m_toolbarMore = new QPushButton(tr("More…"));
    m_toolbarMore->setAccessibleName(tr("More environment actions"));
    auto *moreActions = new QMenu(m_toolbarMore);
    moreActions->setStyleSheet(QStringLiteral("QMenu::item { min-height: %1px; }").arg(dockpipe::ui::touchTarget));
    auto *groupsAction = moreActions->addAction(m_groupsButton->text(), m_groupsButton, &QPushButton::click);
    auto *refreshAction = moreActions->addAction(m_refreshButton->text(), m_refreshButton, &QPushButton::click);
    connect(moreActions, &QMenu::aboutToShow, this, [this, groupsAction, refreshAction] {
        groupsAction->setEnabled(m_groupsButton->isEnabled());
        refreshAction->setEnabled(m_refreshButton->isEnabled());
    });
    m_toolbarMore->setMenu(moreActions);

    auto *actions = new QWidget;
    auto *actionLayout = new QHBoxLayout(actions);
    actionLayout->setContentsMargins(0, 0, 0, 0);
    actionLayout->setSpacing(8);
    actionLayout->addStretch();
    actionLayout->addWidget(m_groupsButton);
    actionLayout->addWidget(m_refreshButton);
    actionLayout->addWidget(m_toolbarMore);
    actionLayout->addWidget(m_addButton);
    layout->addWidget(new dockpipe::ui::ResponsivePageHeader(m_networkButton, m_viewTabs, actions));

    m_status = new QLabel;
    m_status->setObjectName(QStringLiteral("environmentDefinitionsStatus"));
    m_status->setTextFormat(Qt::PlainText);
    m_status->setContentsMargins(20, 0, 20, 0);
    m_status->setWordWrap(true);
    m_status->hide();
    layout->addWidget(m_status);

    m_inventoryFeedback = new dockpipe::ui::OperationFeedback;
    m_inventoryFeedback->setObjectName(QStringLiteral("environmentInventoryFeedback"));
    m_inventoryFeedback->setContentsMargins(20, 0, 20, 0);
    m_inventoryFeedback->hide();
    layout->addWidget(m_inventoryFeedback);

    m_views = new QStackedWidget(this);
    m_canvas = new ResourceCanvas(QStringLiteral("environments"), tr("Environments"),
        tr("Hosts, virtual machines, and containers"), buildInspector(true), m_views);
    m_canvas->setDetailsLabel(tr("Details"));
    m_canvas->setCompactDetails(true, 300);
    m_canvas->setResponsiveControls(true);
    m_views->addWidget(m_canvas);

    auto *table = new QWidget;
    auto *tableLayout = new QVBoxLayout(table);
    tableLayout->setContentsMargins(20, 12, 20, 20);
    auto *title = new QLabel(tr("Environments"));
    title->setObjectName(QStringLiteral("sectionTitle"));
    tableLayout->addWidget(title);
    m_listPanes = new dockpipe::ui::ResponsivePanes(table);
    m_listPanes->tabBar()->setObjectName(QStringLiteral("environmentListPanes"));

    auto *inventoryPane = new QWidget;
    auto *inventoryLayout = new QVBoxLayout(inventoryPane);
    inventoryLayout->setContentsMargins(0, 0, 0, 0);
    auto *listToolbar = new QHBoxLayout;
    m_listSearch = new QLineEdit;
    m_listSearch->setObjectName(QStringLiteral("environmentInventorySearch"));
    m_listSearch->setAccessibleName(tr("Search environments"));
    m_listSearch->setPlaceholderText(tr("Search environments…"));
    m_listSearch->setClearButtonEnabled(true);
    m_listSearch->addAction(CanvasIcons::icon(CanvasIcons::Symbol::Search), QLineEdit::LeadingPosition);
    listToolbar->addWidget(m_listSearch, 1);
    m_listCount = new QLabel;
    m_listCount->setObjectName(QStringLiteral("environmentInventoryCount"));
    m_listCount->setProperty("dockpipeText", "hint");
    m_listCount->setWordWrap(true);
    listToolbar->addWidget(m_listCount);
    inventoryLayout->addLayout(listToolbar);

    m_list = new QTreeWidget;
    m_list->setObjectName(QStringLiteral("environmentDefinitionsList"));
    m_list->setAccessibleName(tr("Environment inventory"));
    dockpipe::ui::styleInventoryList(*m_list, dockpipe::ui::InventoryListStyle::Inset);
    m_list->setRootIsDecorated(false);
    m_list->setUniformRowHeights(true);
    m_list->setSelectionBehavior(QAbstractItemView::SelectRows);
    m_list->setEditTriggers(QAbstractItemView::NoEditTriggers);
    m_list->setTextElideMode(Qt::ElideRight);
    m_list->setHeaderLabels({tr("Name"), tr("Type"), tr("Location"), tr("Status")});
    m_list->header()->setDefaultAlignment(Qt::AlignLeft | Qt::AlignVCenter);
    m_list->header()->setStretchLastSection(false);
    m_list->header()->setSectionResizeMode(0, QHeaderView::Stretch);
    for (const int column : {1, 2, 3})
        m_list->header()->setSectionResizeMode(column, QHeaderView::ResizeToContents);
    m_list->setItemDelegateForColumn(3, new dockpipe::ui::InventoryStatusBadge(m_list));
    inventoryLayout->addWidget(m_list, 1);

    m_listEmpty = new QLabel;
    m_listEmpty->setObjectName(QStringLiteral("environmentInventoryEmpty"));
    m_listEmpty->setProperty("dockpipeText", "hint");
    m_listEmpty->setWordWrap(true);
    m_listEmpty->setAlignment(Qt::AlignHCenter | Qt::AlignTop);
    inventoryLayout->addWidget(m_listEmpty, 1);
    connect(m_listSearch, &QLineEdit::textChanged, this, &EnvironmentsPage::filterInventoryList);
    filterInventoryList();

    auto *listInspector = EnvironmentDialog::scrollContent(buildInspector(false));
    QScroller::grabGesture(m_list->viewport(), QScroller::TouchGesture);
    m_listPanes->addPane(inventoryPane, tr("Inventory"));
    m_listPanes->addPane(listInspector, tr("Details"));
    m_listPanes->splitter()->setStretchFactor(0, 3);
    m_listPanes->splitter()->setStretchFactor(1, 1);
    m_listPanes->setExpandedSizes({760, 280});
    tableLayout->addWidget(m_listPanes, 1);
    m_views->addWidget(table);
    layout->addWidget(m_views, 1);

    connect(m_viewTabs, &QTabBar::currentChanged, this, [this](int index) {
        m_views->setCurrentIndex(index);
        if (m_views->currentWidget() == m_canvas && !m_selectedPath.isEmpty()) {
            const QSignalBlocker block(m_canvas);
            if (m_selectedPath.startsWith(accessGroupPrefix))
                m_canvas->focusAccessGroup(m_selectedPath.sliced(accessGroupPrefix.size()));
            else
                m_canvas->focusResource(m_selectedPath);
        }
    });
    connect(m_list, &QTreeWidget::currentItemChanged, this, [this](QTreeWidgetItem *item) {
        selectDefinition(item ? item->data(0, Qt::UserRole).toString() : QString());
    });
    connect(m_list, &QTreeWidget::itemActivated, this, [this] {
        if (m_listPanes->tabBar()->isVisible())
            m_listPanes->showPane(1);
    });
    connect(m_canvas, &ResourceCanvas::resourceSelected, this, &EnvironmentsPage::selectDefinition);
    connect(m_canvas, &ResourceCanvas::accessGroupSelected, this, [this](const QString &name) {
        selectDefinition(accessGroupPrefix + name);
    });
    connect(m_addButton, &QPushButton::clicked, this, &EnvironmentsPage::addEnvironment);
    connect(m_refreshButton, &QPushButton::clicked, this, &EnvironmentsPage::refresh);
    connect(m_back, &QPushButton::clicked, this, [this]() { showControls(m_inventory); });
    connect(&m_client, &EnvironmentDefinitionsClient::loaded, this, [this](const auto &definitions) {
        const auto ticket = std::exchange(m_inventoryTicket, 0);
        if (ticket) {
            m_inventoryFeedback->finish(ticket, dockpipe::ui::OperationFeedback::Outcome::Succeeded);
            m_inventoryFeedback->hide();
            m_refreshButton->setEnabled(true);
        } else if (m_inventoryFeedback->outcome() == dockpipe::ui::OperationFeedback::Outcome::Failed) {
            resetInventoryFeedback();
        }
        emit inventoryProblemChanged(m_workdir, {});
        showDefinitions(definitions);
    });
    connect(&m_client, &EnvironmentDefinitionsClient::failed, this, [this](const QString &error) {
        for (auto &definition : m_definitions) {
            if (!definition.runtimeState.isEmpty()) {
                definition.runtimeState = QStringLiteral("unverified");
                definition.runtimeRunId.clear();
                definition.runtimeContainerId.clear();
                definition.composeServices = {};
            }
        }
        renderDefinitions();
        emit containerTargetsChanged();
        const auto ticket = std::exchange(m_inventoryTicket, 0);
        if (ticket) {
            m_inventoryFeedback->finish(ticket, dockpipe::ui::OperationFeedback::Outcome::Failed, error);
            m_refreshButton->setEnabled(true);
        } else {
            if (m_inventoryFeedback->outcome() == dockpipe::ui::OperationFeedback::Outcome::Failed)
                resetInventoryFeedback();
            emit inventoryProblemChanged(m_workdir, error);
        }
    });
    m_inventoryRefresh.setInterval(5000);
    connect(&m_inventoryRefresh, &QTimer::timeout, this, [this]() {
        if (!m_client.isLoading()) {
            loadInventory(false);
            if (m_active)
                emit runtimeInventoryRequested();
        }
    });
    m_vmExpiry.setSingleShot(true);
    m_vmExpiry.setTimerType(Qt::PreciseTimer);
    connect(&m_vmExpiry, &QTimer::timeout, this, [this]() {
        setVmObservations({}, 0);
    });
    updateInventoryLayout(false);
    selectDefinition({});
}

EnvironmentsPage::~EnvironmentsPage()
{
    // QProcess can emit finished while QWidget is deleting the page's children.
    for (auto *process : {m_generation, m_operatorCommand}) {
        if (!process)
            continue;

        process->disconnect(this);
        process->kill();
    }
}

void EnvironmentsPage::resizeEvent(QResizeEvent *event)
{
    QWidget::resizeEvent(event);
    const bool compact = dockpipe::ui::widthClass(event->size().width()) == dockpipe::ui::WidthClass::Compact;
    if (compact != m_compact)
        updateInventoryLayout(compact);
}

void EnvironmentsPage::updateInventoryLayout(bool compact)
{
    using dockpipe::ui::touchTarget;
    m_compact = compact;
    const int minimumHeight = compact ? touchTarget : 0;
    m_viewTabs->setMinimumHeight(minimumHeight);
    m_viewTabs->setStyleSheet(compact
        ? QStringLiteral("QTabBar::tab { min-width: %1px; min-height: %1px; }").arg(touchTarget)
        : QString());
    for (auto *button : {m_addButton, m_refreshButton, m_groupsButton, m_toolbarMore, m_networkButton, m_back})
        button->setMinimumHeight(minimumHeight);

    const bool auxiliaryHadFocus = m_groupsButton->hasFocus() || m_refreshButton->hasFocus();
    const bool menuHadFocus = m_toolbarMore->hasFocus();
    m_toolbarMore->setVisible(compact);
    m_groupsButton->setVisible(!compact);
    m_refreshButton->setVisible(!compact);
    if (compact && auxiliaryHadFocus)
        m_toolbarMore->setFocus(Qt::OtherFocusReason);
    else if (!compact && menuHadFocus)
        m_groupsButton->setFocus(Qt::OtherFocusReason);

    m_list->setColumnHidden(1, compact);
    m_list->setColumnHidden(2, compact);
    m_list->header()->setSectionResizeMode(3, compact ? QHeaderView::Stretch : QHeaderView::ResizeToContents);
    for (int index = 0; index < m_list->topLevelItemCount(); ++index) {
        auto *item = m_list->topLevelItem(index);
        item->setSizeHint(0, QSize(0, compact ? touchTarget : 46));
        if (item->data(0, Qt::UserRole).toString().startsWith(accessGroupPrefix))
            item->setText(3, compact ? tr("Access group") : QString());
    }
    m_canvasActions->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
    for (const auto &buttons : {m_edit, m_editAccessMatrix, m_apply, m_resourceControls}) {
        for (auto *button : buttons)
            button->setMinimumHeight(minimumHeight);
    }
}

void EnvironmentsPage::setNetworkContext(const QString &managedEndpoint, const QString &joinedEndpoint, bool known,
                                         const QString &scopedEndpoint, bool localBroker)
{
    QString endpoint = managedEndpoint.isEmpty() ? joinedEndpoint : managedEndpoint;
    if (!scopedEndpoint.isEmpty())
        endpoint = scopedEndpoint;

    const QUrl current(endpoint);
    QString name = current.host().isEmpty() ? endpoint : current.host();
    if (current.port() != -1)
        name += QStringLiteral(":%1").arg(current.port());
    const QString status = !known ? tr("Network status unavailable")
        : endpoint.isEmpty() ? tr("No network connected") : tr("Current network: %1").arg(endpoint);
    const QString title = name.isEmpty() ? tr("Network") : tr("Network · %1").arg(name);

    m_networkButton->setText(m_networkButton->fontMetrics().elidedText(title, Qt::ElideRight, 210));
    m_networkButton->setAccessibleName(title);
    m_networkButton->setToolTip(status);
    m_currentNetwork->setText(status);
    const bool separateWorkerNetwork = !endpoint.isEmpty() && !joinedEndpoint.isEmpty()
        && !current.matches(QUrl(joinedEndpoint), QUrl::StripTrailingSlash);
    m_workNetwork->setText(tr("This computer receives work from %1").arg(joinedEndpoint));
    m_workNetwork->setVisible(separateWorkerNetwork);
    m_enrollmentAction->setEnabled(!managedEndpoint.isEmpty());
    m_brokerBackup->setVisible(localBroker);
}

void EnvironmentsPage::setNetworkSignIn(NetworkSignIn state, const QString &account)
{
    m_networkSignIn->setVisible(state != NetworkSignIn::Hidden);
    m_networkSignIn->setEnabled(state == NetworkSignIn::Ready);

    switch (state) {
    case NetworkSignIn::Hidden:
    case NetworkSignIn::Ready:
        m_networkSignIn->setText(tr("Sign in to network…"));
        break;
    case NetworkSignIn::Busy:
        m_networkSignIn->setText(tr("Signing in…"));
        break;
    case NetworkSignIn::SignedIn:
        m_networkSignIn->setText(account.isEmpty() ? tr("Signed in")
            : tr("Signed in as %1").arg(QString(account).replace(QLatin1Char('&'), QStringLiteral("&&"))));
        break;
    case NetworkSignIn::Unavailable:
        m_networkSignIn->setText(tr("Network sign-in unavailable"));
        break;
    }
}

void EnvironmentsPage::setWorkspace(const QString &workdir)
{
    if (m_workdir == workdir)
        return;

    emit inventoryProblemChanged(m_workdir, {});
    m_workdir = workdir;
    m_files.clear();
    m_savedPolicyPath.clear();
    m_client.cancel();
    resetInventoryFeedback();
    m_vmExpiry.stop();
    m_vmStates.clear();
    m_virtualMachineInventory = {};
    m_vmObservedAt = 0;
    showDefinitions({});
    if (m_active)
        refresh();
    else if (m_terminalInventoryActive)
        loadInventory(false);
}

void EnvironmentsPage::setActive(bool active)
{
    if (m_active == active)
        return;

    m_active = active;
    if (m_active) {
        if (remainingVmObservation(m_vmObservedAt) == 0)
            setVmObservations({}, 0);
        refresh();
        m_inventoryRefresh.start();
    } else {
        resetInventoryFeedback();
        if (!m_terminalInventoryActive) {
            m_inventoryRefresh.stop();
            m_client.cancel();
        }
    }
    emit virtualMachineControlsActivityChanged(virtualMachineControlsActive());
}

void EnvironmentsPage::setTerminalInventoryActive(bool active)
{
    if (m_terminalInventoryActive == active)
        return;

    m_terminalInventoryActive = active;
    if (active) {
        if (!m_client.isLoading())
            loadInventory(false);
        m_inventoryRefresh.start();
    } else if (!m_active) {
        m_inventoryRefresh.stop();
        m_client.cancel();
    }
}

QMap<QString, QString> EnvironmentsPage::runningContainerTargets() const
{
    QMap<QString, QString> targets;
    for (const auto &definition : m_definitions) {
        if (!definition.runtimeContainerId.isEmpty() && runtimeState(definition) == "running")
            targets.insert(definition.runtimeContainerId, definitionName(definition));
    }
    return targets;
}

void EnvironmentsPage::showInventory()
{
    showControls(m_inventory);
}

void EnvironmentsPage::setVirtualMachineControls(QWidget *controls)
{
    if (m_virtualMachineControls == controls)
        return;

    if (m_virtualMachineControls) {
        if (m_sections->currentWidget() == m_virtualMachineControls)
            showControls(m_inventory);
        m_sections->removeWidget(m_virtualMachineControls);
    }
    m_virtualMachineControls = controls;
    if (controls)
        m_sections->addWidget(controls);
    selectDefinition(m_selectedPath);
}

void EnvironmentsPage::showControls(QWidget *controls)
{
    if (!controls || m_sections->currentWidget() == controls)
        return;

    m_sections->setCurrentWidget(controls);
    m_back->setVisible(controls != m_inventory);
    emit virtualMachineControlsActivityChanged(virtualMachineControlsActive());
}

void EnvironmentsPage::showVirtualMachineControls()
{
    showControls(m_virtualMachineControls);
}

bool EnvironmentsPage::virtualMachineControlsActive() const
{
    return m_active && m_virtualMachineControls && m_sections->currentWidget() == m_virtualMachineControls;
}

void EnvironmentsPage::setMachineInventory(const QVector<ResourceNode> &nodes, const QVector<ResourceEdge> &edges)
{
    m_machineNodes = nodes;
    m_machineEdges = edges;
    renderDefinitions();
}

void EnvironmentsPage::setPairedMachines(const QJsonArray &machines)
{
    m_pairedMachines = machines;
}

void EnvironmentsPage::setMachineCapabilities(const QJsonArray &catalog)
{
    m_machineCapabilities = catalog;
    renderDefinitions();
}

void EnvironmentsPage::setVirtualMachineInventory(const QJsonArray &resources)
{
    m_virtualMachineInventory = resources;
    renderDefinitions();
}

void EnvironmentsPage::setVmObservations(const QHash<QString, QString> &states, qint64 observedAt)
{
    const auto remaining = remainingVmObservation(observedAt);
    const auto observations = remaining > 0 ? states : QHash<QString, QString>{};
    const bool renewed = !observations.isEmpty() && remainingVmObservation(m_vmObservedAt) == 0;
    m_vmObservedAt = remaining > 0 ? observedAt : 0;
    if (remaining > 0 && !observations.isEmpty())
        m_vmExpiry.start(int(remaining));
    else
        m_vmExpiry.stop();

    if (!renewed && m_vmStates == observations)
        return;
    m_vmStates = observations;
    renderDefinitions();
}

void EnvironmentsPage::refresh()
{
    loadInventory(true);
    emit runtimeInventoryRequested();
    emit machineRefreshRequested();
}

void EnvironmentsPage::loadInventory(bool foreground)
{
    if (foreground) {
        m_inventoryTicket = m_inventoryFeedback->begin(tr("Reading environment definitions…"));
        m_status->hide();
        m_inventoryFeedback->show();
        m_refreshButton->setEnabled(false);
    }

    m_client.load(m_workdir, m_files);
}

void EnvironmentsPage::resetInventoryFeedback()
{
    m_inventoryTicket = 0;
    m_inventoryFeedback->reset();
    m_inventoryFeedback->hide();
    m_refreshButton->setEnabled(true);
}

void EnvironmentsPage::addEnvironment()
{
    auto *dialog = new dockpipe::ui::ContentDialog(this, tr("Add Environment"));
    dialog->setObjectName(QStringLiteral("environmentTypePicker"));
    auto *options = new QWidget;
    auto *tiles = new QGridLayout(options);
    tiles->setContentsMargins(0, 0, 0, 0);
    tiles->setSpacing(10);

    enum ChoiceResult { CreateVm = 2, CreateContainer, ImportFile };

    struct Choice {
        QString kind;
        QString title;
        QString description;
        CanvasIcons::Symbol icon;
        ChoiceResult result;
    };
    const Choice choices[]{
        {"vm", tr("Virtual machine"), tr("Choose an operating system and configure a VM."), CanvasIcons::Symbol::Monitor, CreateVm},
        {"container", tr("Container"), tr("Choose an image and configure a Docker container."), CanvasIcons::Symbol::Apps, CreateContainer},
        {"file", tr("Import YAML"), tr("Open existing environment definitions."), CanvasIcons::Symbol::Code, ImportFile},
    };
    QVector<QPushButton *> typeButtons;
    for (const auto &choice : choices) {
        auto *tile = new QPushButton;
        tile->setObjectName(QStringLiteral("environmentTypeTile"));
        tile->setProperty("environmentKind", choice.kind);
        tile->setAccessibleName(choice.title);
        tile->setAccessibleDescription(choice.description);
        tile->setAutoDefault(false);
        tile->setMinimumHeight(120);
        tile->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);

        auto *content = new QVBoxLayout(tile);
        content->setContentsMargins(16, 14, 16, 14);
        content->setSpacing(5);
        auto *icon = new QLabel;
        icon->setPixmap(CanvasIcons::icon(choice.icon).pixmap(QSize(22, 22), devicePixelRatioF()));
        auto *title = new QLabel(choice.title);
        title->setObjectName(QStringLiteral("environmentTileTitle"));
        title->setWordWrap(true);
        auto *description = new QLabel(choice.description);
        description->setObjectName(QStringLiteral("hintText"));
        description->setWordWrap(true);
        for (auto *label : {icon, title, description}) {
            label->setAttribute(Qt::WA_TransparentForMouseEvents);
            content->addWidget(label);
        }
        content->addStretch();
        typeButtons.append(tile);

        connect(tile, &QPushButton::clicked, dialog, [dialog, result = choice.result] {
            dialog->done(result);
        });
    }

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
    dialog->setContent(options, buttons, 640);
    dialog->setCompactLayout([tiles, typeButtons, buttons](bool compact) {
        const int columns = compact ? 1 : 2;
        tiles->setColumnStretch(0, 1);
        tiles->setColumnStretch(1, compact ? 0 : 1);
        for (int index = 0; index < typeButtons.size(); ++index) {
            auto *tile = typeButtons.at(index);
            tile->setMinimumHeight(compact ? 100 : 120);
            tiles->addWidget(tile, index / columns, index % columns);
        }
        EnvironmentDialog::arrangeButtons(buttons, compact);
    });
    const QString workdir = m_workdir;
    connect(dialog, &QDialog::finished, this, [this, workdir](int result) {
        if (workdir != m_workdir)
            return;

        if (result == ImportFile)
            includeFiles();
        else if (result == CreateContainer)
            createContainerDefinition();
        else if (result == CreateVm)
            createVmDefinition();
    });
    dialog->openFor(m_addButton, typeButtons.first());
}

void EnvironmentsPage::createVmDefinition()
{
    if (m_generation)
        return;

    auto *dialog = new dockpipe::ui::ContentDialog(this, tr("Add Virtual Machine"));
    dialog->setObjectName(QStringLiteral("environmentVmForm"));
    auto *body = new QWidget;
    auto *layout = new QVBoxLayout(body);
    layout->setContentsMargins(0, 0, 0, 0);
    auto *host = new QLabel(tr("Runs on this computer’s VM provider."));
    host->setObjectName(QStringLiteral("hintText"));
    host->setWordWrap(true);
    layout->addWidget(host);
    auto *remoteHost = new QPushButton(tr("Open a remote host’s desktop…"));
    remoteHost->setObjectName(QStringLiteral("environmentRemoteVmHostDesktop"));
    remoteHost->setAutoDefault(false);
    remoteHost->setAccessibleDescription(tr("To create a VM on another computer, open its desktop and run this form there."));
    layout->addWidget(remoteHost, 0, Qt::AlignLeft);
    auto *form = new QFormLayout;
    auto *name = new QLineEdit;
    name->setPlaceholderText(tr("Development VM"));
    auto *os = new QComboBox;
    os->addItem(tr("Ubuntu"), QStringLiteral("ubuntu"));
    os->addItem(tr("Debian"), QStringLiteral("debian"));
    os->addItem(tr("Fedora"), QStringLiteral("fedora"));
    os->addItem(tr("Other Linux"), QStringLiteral("other-linux"));
    os->addItem(tr("Windows 11"), QStringLiteral("windows11"));
    auto *cpus = new QSpinBox;
    cpus->setMaximum(256);
    auto *memory = new QSpinBox;
    memory->setMaximum(1024);
    memory->setSuffix(tr(" GiB"));
    auto *disk = new QSpinBox;
    disk->setMaximum(16384);
    disk->setSuffix(tr(" GiB"));

    auto *media = new QLineEdit;
    media->setAccessibleName(tr("Installer ISO"));
    media->setPlaceholderText(tr("Installer ISO file"));
    auto *browse = new QPushButton(tr("Browse…"));
    auto *mediaLayout = new QHBoxLayout;
    mediaLayout->addWidget(media, 1);
    mediaLayout->addWidget(browse);
    const QString workdir = m_workdir;
    connect(browse, &QPushButton::clicked, dialog, [dialog, media, workdir] {
        auto *picker = new QFileDialog(dialog, tr("Select Installer ISO"), workdir, tr("ISO images (*.iso *.ISO)"));
        picker->setFileMode(QFileDialog::ExistingFile);
        picker->setAttribute(Qt::WA_DeleteOnClose);
        connect(picker, &QFileDialog::fileSelected, media, &QLineEdit::setText);
        picker->QDialog::open();
    });

    auto *scope = new QComboBox;
    scope->addItem(tr("Personal"), false);
    scope->addItem(tr("YAML file"), true);
    form->addRow(tr("Name"), name);
    form->addRow(tr("Operating system"), os);
    form->addRow(tr("CPUs"), cpus);
    form->addRow(tr("RAM"), memory);
    form->addRow(tr("Disk size"), disk);
    form->addRow(tr("Installer ISO"), mediaLayout);
    form->addRow(tr("Save to"), scope);
    layout->addLayout(form);

    auto *hint = new QLabel(tr("The ISO is optional when saving a definition. Disk size applies when the virtual disk is first created."));
    hint->setObjectName(QStringLiteral("hintText"));
    hint->setWordWrap(true);
    layout->addWidget(hint);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    auto *save = buttons->addButton(tr("Save Definition"), QDialogButtonBox::ActionRole);
    auto *create = buttons->addButton(tr("Create VM"), QDialogButtonBox::AcceptRole);
    create->setObjectName(QStringLiteral("primaryButton"));
    create->setDefault(true);
    constexpr int saveOnly = 2;
    constexpr int openRemoteHost = 3;
    connect(save, &QPushButton::clicked, dialog, [dialog] { dialog->done(saveOnly); });
    connect(remoteHost, &QPushButton::clicked, dialog, [dialog] { dialog->done(openRemoteHost); });

    const QRegularExpression whitespace(QStringLiteral("\\s+"));
    const QRegularExpression validName(QStringLiteral("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$"));
    const auto environmentName = [name, whitespace] { return name->text().trimmed().replace(whitespace, "-"); };
    const auto update = [create, save, media, validName, environmentName] {
        const bool valid = validName.match(environmentName()).hasMatch();
        const auto iso = media->text().trimmed();
        const bool isIso = QFileInfo(iso).suffix().compare(QStringLiteral("iso"), Qt::CaseInsensitive) == 0;
        save->setEnabled(valid && (iso.isEmpty() || isIso));
        create->setEnabled(valid && isIso);
    };
    struct Hardware {
        int cpus;
        int memory;
        int disk;
    };
    const QHash<QString, Hardware> defaults{
        {"ubuntu", {2, 4, 64}}, {"debian", {2, 2, 32}}, {"fedora", {4, 8, 64}},
        {"other-linux", {2, 4, 32}}, {"windows11", {4, 8, 80}},
    };
    const auto selectPreset = [os, cpus, memory, disk, defaults] {
        const auto selected = os->currentData().toString();
        const auto hardware = defaults.value(selected);
        const bool windows = selected == "windows11";
        cpus->setMinimum(windows ? 2 : 1);
        memory->setMinimum(windows ? 4 : 1);
        disk->setMinimum(windows ? 64 : 1);
        cpus->setValue(hardware.cpus);
        memory->setValue(hardware.memory);
        disk->setValue(hardware.disk);
    };
    connect(os, &QComboBox::currentIndexChanged, dialog, selectPreset);
    connect(name, &QLineEdit::textChanged, dialog, update);
    connect(media, &QLineEdit::textChanged, dialog, update);
    connect(buttons, &QDialogButtonBox::accepted, dialog, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
    dialog->setContent(body, buttons, 620);
    dialog->setCompactLayout([form, buttons, remoteHost, name, os, cpus, memory, disk, media, browse, scope](bool compact) {
        form->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::DontWrapRows);
        for (auto *field : QList<QWidget *>{remoteHost, name, os, cpus, memory, disk, media, browse, scope})
            field->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
        EnvironmentDialog::arrangeButtons(buttons, compact);
    });
    selectPreset();
    update();
    connect(dialog, &QDialog::finished, this,
        [this, workdir, environmentName, scope, os, cpus, memory, disk, media](int result) {
            if (workdir != m_workdir)
                return;

            if (result == openRemoteHost) {
                emit remoteVmHostDesktopRequested();
                return;
            }
            if (result != QDialog::Accepted && result != saveOnly)
                return;

            EnvironmentDefinition definition;
            definition.name = environmentName();
            definition.kind = QStringLiteral("vm");
            definition.scope = scope->currentData().toBool() ? QStringLiteral("explicit") : QStringLiteral("personal");
            QStringList arguments{"--os", os->currentData().toString(), "--cpus", QString::number(cpus->value()),
                "--memory-gib", QString::number(memory->value()), "--disk-gib", QString::number(disk->value())};
            if (!media->text().trimmed().isEmpty())
                arguments << "--installer-iso" << media->text().trimmed();
            saveDefinition(definition, arguments, result == QDialog::Accepted);
        });
    dialog->openFor(m_addButton, name);
}

void EnvironmentsPage::createContainerDefinition()
{
    if (m_generation)
        return;

    auto *dialog = new dockpipe::ui::ContentDialog(this, tr("Add Container"));
    dialog->setObjectName(QStringLiteral("environmentContainerForm"));
    auto *body = new QWidget;
    auto *layout = new QVBoxLayout(body);
    layout->setContentsMargins(0, 0, 0, 0);
    auto *host = new QLabel(tr("Runs on this computer’s Docker engine."));
    host->setObjectName(QStringLiteral("hintText"));
    host->setWordWrap(true);
    layout->addWidget(host);

    auto *tabs = new QTabWidget;
    layout->addWidget(tabs, 1);
    auto *general = new QWidget;
    auto *form = new QFormLayout(general);
    tabs->addTab(general, tr("General"));

    auto *name = new QLineEdit;
    name->setPlaceholderText(tr("Test Docker"));
    name->setToolTip(tr("Use letters, numbers, dots, underscores, or hyphens. Spaces become hyphens."));
    auto *base = new QComboBox;
    base->addItem(tr("Ubuntu 24.04"), QStringLiteral("ubuntu"));
    base->addItem(tr("Debian 13 Slim"), QStringLiteral("debian"));
    base->addItem(tr("Alpine 3.22"), QStringLiteral("alpine"));
    base->addItem(tr("NGINX on Alpine"), QStringLiteral("nginx"));
    base->addItem(tr("Custom image"), QString());
    auto *image = new QLineEdit;
    const auto exampleImageReference = QStringLiteral("registry.example.com/team/image:tag");
    image->setPlaceholderText(exampleImageReference);
    auto *startup = new QComboBox;
    startup->addItem(QString(), QString());
    startup->addItem(tr("Keep running for Terminal"), QStringLiteral("keep-running"));
    startup->addItem(tr("Run the image’s command"), QStringLiteral("image"));
    auto *network = new QComboBox;
    network->addItem(tr("Bridge"), QStringLiteral("bridge"));
    network->addItem(tr("No network"), QStringLiteral("none"));
    auto *security = new QComboBox;
    security->addItem(tr("Standard"), QStringLiteral("standard"));
    security->addItem(tr("Restricted capabilities"), QStringLiteral("restricted"));
    security->setToolTip(tr("Both profiles block privilege escalation. Restricted also drops all Linux capabilities."));
    auto *scope = new QComboBox;
    scope->addItem(tr("Personal"), false);
    scope->addItem(tr("YAML file"), true);

    form->addRow(tr("Name"), name);
    form->addRow(tr("Base OS or image"), base);
    form->addRow(tr("Docker image"), image);
    form->addRow(tr("Startup"), startup);
    form->addRow(tr("Network"), network);
    form->addRow(tr("Security"), security);
    form->addRow(tr("Save to"), scope);

    auto *advanced = new QWidget;
    auto *options = new QFormLayout(advanced);
    tabs->addTab(advanced, tr("Advanced"));
    auto *user = new QComboBox;
    user->addItem(tr("Use the image’s user"), QStringLiteral("image"));
    user->addItem(tr("Non-root user"), QStringLiteral("non-root"));
    auto *filesystem = new QComboBox;
    filesystem->addItem(tr("Writable"), false);
    filesystem->addItem(tr("Read-only"), true);
    auto *restart = new QComboBox;
    restart->addItem(tr("Do not restart"), QStringLiteral("no"));
    restart->addItem(tr("Restart unless stopped"), QStringLiteral("unless-stopped"));
    auto *storage = new QComboBox;
    storage->addItem(tr("No separate volume"), false);
    storage->addItem(tr("Persistent Docker volume"), true);
    auto *dataPath = new QLineEdit;
    const auto defaultContainerDataPath = QStringLiteral("/data");
    dataPath->setText(defaultContainerDataPath);
    auto *publish = new QCheckBox(tr("Publish a port on this computer"));
    auto *hostPort = new QSpinBox;
    auto *containerPort = new QSpinBox;
    for (auto *port : {hostPort, containerPort})
        port->setRange(1, 65535);
    hostPort->setValue(8080);
    containerPort->setValue(80);

    options->addRow(tr("Run as"), user);
    options->addRow(tr("Root filesystem"), filesystem);
    options->addRow(tr("Restart policy"), restart);
    options->addRow(tr("Storage"), storage);
    options->addRow(tr("Folder inside container"), dataPath);
    options->addRow(publish);
    options->addRow(tr("Local port"), hostPort);
    options->addRow(tr("Container port"), containerPort);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    auto *save = buttons->addButton(tr("Save Definition"), QDialogButtonBox::ActionRole);
    auto *create = buttons->addButton(tr("Create Container"), QDialogButtonBox::AcceptRole);
    create->setObjectName(QStringLiteral("primaryButton"));
    create->setDefault(true);
    constexpr int saveOnly = 2;
    connect(save, &QPushButton::clicked, dialog, [dialog] { dialog->done(saveOnly); });
    connect(buttons, &QDialogButtonBox::accepted, dialog, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);

    const QRegularExpression whitespace(QStringLiteral("\\s+"));
    const QRegularExpression validName(QStringLiteral("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$"));
    const auto environmentName = [name, whitespace] { return name->text().trimmed().replace(whitespace, "-"); };
    const auto update = [base, form, image, startup, storage, options, dataPath, network,
                         publish, hostPort, containerPort, validName, environmentName, create, save] {
        const auto preset = base->currentData().toString();
        const bool customImage = preset.isEmpty();
        form->setRowVisible(image, customImage);
        startup->setItemText(0, customImage || preset == "nginx"
            ? tr("Default (run the image’s command)") : tr("Default (keep running for Terminal)"));
        const bool separateVolume = storage->currentData().toBool();
        options->setRowVisible(dataPath, separateVolume);
        const bool connected = network->currentData().toString() == "bridge";
        publish->setEnabled(connected);
        options->setRowVisible(hostPort, connected && publish->isChecked());
        options->setRowVisible(containerPort, connected && publish->isChecked());
        const bool ready = validName.match(environmentName()).hasMatch()
            && (!customImage || !image->text().trimmed().isEmpty())
            && (!separateVolume || !dataPath->text().trimmed().isEmpty());
        create->setEnabled(ready);
        save->setEnabled(ready);
    };
    for (auto *combo : {base, network, storage})
        connect(combo, &QComboBox::currentIndexChanged, dialog, update);
    for (auto *field : {name, image, dataPath})
        connect(field, &QLineEdit::textChanged, dialog, update);
    connect(publish, &QCheckBox::toggled, dialog, update);
    update();
    dialog->setContent(body, buttons, 640);
    dialog->setCompactLayout([form, options, tabs, buttons, general, advanced](bool compact) {
        for (auto *page : {general, advanced}) {
            for (auto *field : page->findChildren<QWidget *>(QString{}, Qt::FindDirectChildrenOnly)) {
                if (!qobject_cast<QLabel *>(field))
                    field->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
            }
        }
        for (auto *section : {form, options})
            section->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::DontWrapRows);
        tabs->tabBar()->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
        EnvironmentDialog::arrangeButtons(buttons, compact);
    });
    const QString workdir = m_workdir;
    connect(dialog, &QDialog::finished, this,
        [this, workdir, environmentName, scope, base, network, security, user, restart, image,
         startup, filesystem, storage, dataPath, publish, hostPort, containerPort](int result) {
            if (workdir != m_workdir || (result != QDialog::Accepted && result != saveOnly))
                return;

            EnvironmentDefinition definition;
            definition.name = environmentName();
            definition.kind = QStringLiteral("container");
            definition.scope = scope->currentData().toBool() ? QStringLiteral("explicit") : QStringLiteral("personal");
            const auto preset = base->currentData().toString();
            QStringList arguments{"--network", network->currentData().toString(), "--security", security->currentData().toString(),
                "--user", user->currentData().toString(), "--restart", restart->currentData().toString()};
            if (preset.isEmpty())
                arguments << "--image" << image->text().trimmed();
            else
                arguments << "--preset" << preset;
            const auto command = startup->currentData().toString();
            if (!command.isEmpty())
                arguments << "--startup" << command;
            if (filesystem->currentData().toBool())
                arguments << "--read-only";
            if (storage->currentData().toBool())
                arguments << "--data-path" << dataPath->text().trimmed();
            if (publish->isEnabled() && publish->isChecked()) {
                arguments << "--host-port" << QString::number(hostPort->value())
                          << "--container-port" << QString::number(containerPort->value());
            }
            saveDefinition(definition, arguments, result == QDialog::Accepted);
        });
    dialog->openFor(m_addButton, name);
}

void EnvironmentsPage::saveDefinition(EnvironmentDefinition definition, QStringList arguments, bool start)
{
    if (m_generation)
        return;

    const QStringList command{"environment", "generate", "--kind", definition.kind, "--name", definition.name};
    const auto workdir = m_workdir;
    if (definition.scope == "explicit") {
        definition.path = QFileDialog::getSaveFileName(this, tr("Save environment definition"),
            QDir(workdir).filePath(definition.name + ".yaml"), tr("Environment definitions (*.yaml *.yml)"));
        if (definition.path.isEmpty())
            return;
        if (QFileInfo(definition.path).suffix().isEmpty())
            definition.path += QStringLiteral(".yaml");
        if (!yamlDefinition(definition.path) || (m_files.size() >= maxExplicitFiles && !m_files.contains(definition.path))) {
            m_status->setText(tr("Choose a YAML file and include at most 2,048 definitions."));
            m_status->show();
            return;
        }
        arguments << "--file" << definition.path;
    } else {
        arguments << "--personal";
        if (start)
            arguments << "--print-path";
    }

    auto *process = new QProcess(this);
    m_generation = process;
    process->setProgram(DockpipeChoices::preferredDockpipeBinary(workdir));
    process->setWorkingDirectory(workdir.isEmpty() ? QDir::homePath() : workdir);
    process->setArguments(command + arguments);
    process->setStandardInputFile(QProcess::nullDevice());
    if (!start || !definition.path.isEmpty())
        process->setStandardOutputFile(QProcess::nullDevice());
    const auto finish = [this, process, definition, workdir, start](bool ok) {
        if (m_generation != process)
            return;
        m_generation = nullptr;
        const auto diagnostic = QString::fromLocal8Bit(process->readAllStandardError().right(2048)).trimmed();
        auto savedDefinition = definition;
        if (ok && start && savedDefinition.path.isEmpty())
            savedDefinition.path = QString::fromUtf8(process->readAllStandardOutput().left(8192)).trimmed();
        process->deleteLater();
        if (ok) {
            if (!definition.path.isEmpty() && workdir == m_workdir && !m_files.contains(definition.path))
                m_files.append(definition.path);
            if (start && workdir == m_workdir && QDir::isAbsolutePath(savedDefinition.path)) {
                emit applyRequested(savedDefinition);
            }
            refresh();
        } else {
            m_status->setText(diagnostic.isEmpty() ? tr("Dockpipe could not save the environment definition.") : diagnostic);
            m_status->show();
        }
    };
    connect(process, &QProcess::errorOccurred, this, [finish](QProcess::ProcessError error) {
        if (error == QProcess::FailedToStart)
            finish(false);
    });
    connect(process, qOverload<int, QProcess::ExitStatus>(&QProcess::finished), this,
        [finish](int result, QProcess::ExitStatus status) { finish(result == 0 && status == QProcess::NormalExit); });
    QTimer::singleShot(15000, process, [process] {
        if (process->state() != QProcess::NotRunning)
            process->kill();
    });
    process->start();
}

QWidget *EnvironmentsPage::buildInspector(bool canvas)
{
    auto *panel = new QFrame;
    if (!canvas)
        panel->setObjectName(QStringLiteral("environmentInspector"));
    auto *layout = new QVBoxLayout(panel);
    layout->setContentsMargins(canvas ? 0 : 16, canvas ? 0 : 14, canvas ? 0 : 16, canvas ? 0 : 14);
    layout->setAlignment(Qt::AlignTop);
    auto *title = new QLabel;
    title->setObjectName(QStringLiteral("sectionTitle"));
    title->setWordWrap(true);
    title->setTextFormat(Qt::PlainText);
    m_inspectorTitles.append(title);
    layout->addWidget(title);

    auto *details = definitionDetails();
    if (canvas) {
        m_canvasDetails = details;
        details->setObjectName(QStringLiteral("environmentCanvasDefinition"));
    } else {
        m_listDetails = details;
        details->setObjectName(QStringLiteral("environmentListDefinition"));
    }
    layout->addWidget(details);

    auto *controls = new QPushButton;
    controls->setObjectName(QStringLiteral("environmentResourceControls"));
    m_resourceControls.append(controls);
    layout->addWidget(controls, 0, Qt::AlignLeft);
    connect(controls, &QPushButton::clicked, this, [this, controls] {
        const auto definition = std::find_if(m_definitions.cbegin(), m_definitions.cend(),
            [this](const auto &entry) { return entry.path == m_selectedPath; });
        if (definition != m_definitions.cend() && !definition->runtimeContainerId.isEmpty()
            && runtimeState(*definition) == "running") {
            emit resourceControlsRequested(QStringLiteral("container"), definition->runtimeContainerId, {});
            return;
        }
        if (definition != m_definitions.cend() && !definition->runtimeRunId.isEmpty()) {
            emit resourceControlsRequested(QStringLiteral("vm"), definition->runtimeRunId, definition->runtimeWorkdir);
            return;
        }
        const auto resource = std::find_if(m_externalNodes.cbegin(), m_externalNodes.cend(),
            [this](const auto &node) { return node.id == m_selectedPath; });
        if (resource != m_externalNodes.cend() && resource->kind == "compose-service") {
            const auto target = m_composeTargets.value(resource->id);
            const auto id = target.container;
            const auto path = target.path;
            if (path.isEmpty() || id.isEmpty())
                return;
            auto *menu = new QMenu(controls);
            menu->setAttribute(Qt::WA_DeleteOnClose);
            menu->addSection(resource->title);
            const auto addAction = [this, menu, id, path](const QString &label, const QString &action) {
                menu->addAction(label, this, [this, id, path, action] {
                    runOperatorCommand({action, "--file", path, "--container-id", id},
                        [this](const QByteArray &, const QString &error) {
                            m_composeFeedback = error;
                            refresh();
                        }, 65000);
                });
            };
            if (target.state == "running") {
                addAction(tr("Stop service container"), QStringLiteral("stop"));
                addAction(tr("Restart service container"), QStringLiteral("restart"));
            } else {
                addAction(tr("Start service container"), QStringLiteral("start"));
            }
            menu->addSeparator();
            menu->addAction(tr("Review service update…"), this, [this, target] {
                reviewComposeService(target);
            });
            menu->popup(controls->mapToGlobal(controls->rect().bottomLeft()));
            return;
        }
        if (resource != m_externalNodes.cend())
            emit resourceControlsRequested(resource->kind,
                resource->kind == "vm" ? resource->id.mid(virtualMachinePrefix.size()) : resource->id, {});
    });

    auto *actions = new QBoxLayout(canvas ? QBoxLayout::LeftToRight : QBoxLayout::TopToBottom);
    if (canvas)
        m_canvasActions = actions;
    auto *edit = new QPushButton(tr("Edit YAML"));
    edit->setObjectName(QStringLiteral("editEnvironmentDefinition"));
    m_edit.append(edit);
    actions->addWidget(edit);
    connect(edit, &QPushButton::clicked, this, &EnvironmentsPage::editDefinition);
    auto *editAccess = new QPushButton(tr("Edit access matrix…"));
    editAccess->setObjectName(QStringLiteral("editEnvironmentAccessMatrix"));
    m_editAccessMatrix.append(editAccess);
    actions->addWidget(editAccess);
    connect(editAccess, &QPushButton::clicked, this, &EnvironmentsPage::editAccessMatrix);
    auto *apply = new QPushButton(tr("Apply"));
    apply->setObjectName(QStringLiteral("applyEnvironmentDefinition"));
    m_apply.append(apply);
    actions->addWidget(apply);
    connect(apply, &QPushButton::clicked, this, [this, apply] {
        const auto definition = std::find_if(m_definitions.cbegin(), m_definitions.cend(),
            [this](const auto &entry) { return entry.path == m_selectedPath; });
        if (definition != m_definitions.cend() && apply->isEnabled())
            emit applyRequested(*definition);
    });
    actions->addStretch();
    layout->addLayout(actions);
    return panel;
}

void EnvironmentsPage::setApplying(const QString &path, bool applying)
{
    if (applying)
        m_applying.insert(path);
    else
        m_applying.remove(path);

    selectDefinition(m_selectedPath);
}

void EnvironmentsPage::includeFiles()
{
    const auto selected = QFileDialog::getOpenFileNames(this, tr("Include environment definition files"),
        m_workdir, tr("Environment definitions (*.yaml *.yml)"));
    if (selected.isEmpty())
        return;

    auto files = m_files + selected;
    files.removeDuplicates();
    if (files.size() > maxExplicitFiles) {
        m_status->setText(tr("Choose at most 2,048 definition files."));
        m_status->show();
        return;
    }

    m_files = files;
    refresh();
}

void EnvironmentsPage::editDefinition()
{
    const QFileInfo file(m_selectedPath);
    if (!yamlDefinition(m_selectedPath) || !file.isFile() || file.isSymLink()
        || file.canonicalFilePath() != QDir::cleanPath(file.absoluteFilePath())) {
        m_status->setText(tr("This definition file is unavailable. Refresh the definitions and try again."));
        m_status->show();
        return;
    }

    if (!QDesktopServices::openUrl(QUrl::fromLocalFile(m_selectedPath))) {
        m_status->setText(tr("Could not open the selected environment definition."));
        m_status->show();
    }
}

void EnvironmentsPage::runOperatorCommand(const QStringList &arguments,
                                              std::function<void(const QByteArray &, const QString &)> completed,
                                              int timeoutMs, const QString &command)
{
    if (m_operatorCommand) {
        completed({}, tr("Another environment operation is already running."));
        return;
    }

    QString error;
    const QString cli = DockpipeChoices::operatorDockpipeBinary(&error);
    if (cli.isEmpty()) {
        completed({}, error);
        return;
    }

    auto *process = new QProcess(this);
    m_operatorCommand = process;
    process->setProgram(cli);
    process->setArguments(QStringList{command} + arguments);
    process->setStandardInputFile(QProcess::nullDevice());
    const auto finish = [this, process, completed](bool ok) {
        if (m_operatorCommand != process)
            return;

        m_operatorCommand = nullptr;
        const auto result = process->readAllStandardOutput();
        auto diagnostic = QString::fromLocal8Bit(process->readAllStandardError().right(2048)).trimmed();
        process->deleteLater();
        if (!ok && diagnostic.isEmpty())
            diagnostic = tr("The environment operation did not complete.");
        completed(ok ? result : QByteArray{}, ok ? QString{} : diagnostic);
    };
    connect(process, &QProcess::errorOccurred, this, [finish](QProcess::ProcessError error) {
        if (error == QProcess::FailedToStart)
            finish(false);
    });
    connect(process, &QProcess::finished, this, [finish](int code, QProcess::ExitStatus status) {
        finish(status == QProcess::NormalExit && code == 0);
    });
    QTimer::singleShot(timeoutMs, process, [process] {
        if (process->state() != QProcess::NotRunning)
            process->kill();
    });
    process->start();
}

void EnvironmentsPage::reviewComposeService(const ComposeTarget &target)
{
    const QStringList arguments{"reconcile", "--file", target.path, "--service", target.service,
        "--container-id", target.container};
    if (!target.worker.isEmpty()) {
        showComposeReview(target, arguments, {});
        return;
    }

    runOperatorCommand(arguments, [this, target, arguments](const QByteArray &output, const QString &error) {
        const auto review = QJsonDocument::fromJson(output).object();
        static const QRegularExpression digest(QStringLiteral("^[a-f0-9]{64}$"));
        if (!error.isEmpty() || review.value("current_id").toString() != target.container
            || review.value("service").toString() != target.service
            || !digest.match(review.value("approve").toString()).hasMatch()) {
            m_status->setText(error.isEmpty() ? tr("Could not verify the service preview.") : error);
            m_status->show();
            return;
        }
        showComposeReview(target, arguments, review);
    });
}

void EnvironmentsPage::showComposeReview(const ComposeTarget &target, const QStringList &arguments, const QJsonObject &review)
{
    auto *dialog = new EnvironmentDialog(this);
    dialog->setAttribute(Qt::WA_DeleteOnClose);
    dialog->setWindowTitle(tr("Review Compose service update"));
    auto *layout = new QVBoxLayout(dialog);
    auto *notice = new QLabel(tr("Compose may replace %1. Review the project files, mounts, image and bindings before continuing.").arg(target.service), dialog);
    notice->setWordWrap(true);
    layout->addWidget(notice);

    auto *details = new QPlainTextEdit(dialog);
    details->setReadOnly(true);
    layout->addWidget(details, 1);
    auto *profile = new QLineEdit(dialog);
    auto *digest = new QLineEdit(dialog);
    const bool paired = !target.worker.isEmpty();
    if (paired) {
        details->setPlainText(tr("Worker  %1\nFingerprint  %2\nContainer  %3\n\nUse the installed profile and the approval digest reviewed on this worker.")
            .arg(target.worker, target.fingerprint, target.container));
        auto *form = new QFormLayout;
        form->setRowWrapPolicy(QFormLayout::WrapLongRows);
        form->addRow(tr("Worker profile"), profile);
        form->addRow(tr("Approval digest"), digest);
        layout->addLayout(form);
    } else {
        profile->hide();
        digest->hide();
        digest->setText(review.value("approve").toString());
        details->setPlainText(QString::fromUtf8(QJsonDocument(review).toJson()));
    }

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel, dialog);
    auto *apply = buttons->addButton(paired ? tr("Submit update") : tr("Update service"), QDialogButtonBox::AcceptRole);
    apply->setObjectName(QStringLiteral("applyReviewedComposeService"));
    buttons->button(QDialogButtonBox::Cancel)->setDefault(true);
    layout->addWidget(buttons);
    const auto validate = [profile, digest, paired, apply] {
        static const QRegularExpression name(QStringLiteral("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$"));
        static const QRegularExpression hash(QStringLiteral("^[a-f0-9]{64}$"));
        apply->setEnabled(hash.match(digest->text()).hasMatch() && (!paired || name.match(profile->text()).hasMatch()));
    };
    connect(profile, &QLineEdit::textChanged, dialog, validate);
    connect(digest, &QLineEdit::textChanged, dialog, validate);
    validate();

    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
    connect(apply, &QPushButton::clicked, dialog, [this, dialog, arguments, profile, digest, paired] {
        auto command = arguments + QStringList{"--approve", digest->text()};
        if (paired)
            command << "--profile" << profile->text() << "--job-id" << QUuid::createUuid().toString(QUuid::WithoutBraces);
        dialog->accept();
        runOperatorCommand(command, [this, paired](const QByteArray &output, const QString &error) {
            m_composeFeedback = error;
            if (error.isEmpty())
                m_composeFeedback = paired ? QString::fromUtf8(output).trimmed() : tr("Service update completed.");
            refresh();
        }, 130000);
    });
    dialog->setResponsiveLayout(QSize(640, 480), [buttons](bool compact) {
        EnvironmentDialog::arrangeButtons(buttons, compact);
    });
    dialog->open();
}

void EnvironmentsPage::previewAccessPolicy(const EnvironmentDefinition &definition, std::function<bool()> accessUnlocked)
{
    const QStringList arguments = definition.scope == "personal"
        ? QStringList{"apply", "--name", definition.name}
        : QStringList{"apply", "--file", definition.path};
    const auto report = [this](const QString &message) {
        m_status->setText(message);
        m_status->show();
    };
    runOperatorCommand(arguments, [this, arguments, accessUnlocked, report](const QByteArray &output, const QString &error) {
        const auto review = QJsonDocument::fromJson(output).object();
        const auto digest = review.value("digest").toString();
        static const QRegularExpression hash(QStringLiteral("^[a-f0-9]{64}$"));
        if (!error.isEmpty() || !hash.match(digest).hasMatch() || !review.value("policy").isObject()
            || (!review.value("previous").isNull() && !review.value("previous").isObject())) {
            report(error.isEmpty() ? tr("The broker did not return a valid policy preview.") : error);
            return;
        }

        auto *dialog = new EnvironmentDialog(this);
        dialog->setAttribute(Qt::WA_DeleteOnClose);
        dialog->setWindowTitle(tr("Review access policy"));
        auto *layout = new QVBoxLayout(dialog);
        auto *notice = new QLabel(tr("Applying replaces the broker’s active policy, including its groups, links, and access rules."), dialog);
        notice->setWordWrap(true);
        layout->addWidget(notice);
        auto *tabs = new QTabWidget(dialog);
        for (const auto &key : {QStringLiteral("policy"), QStringLiteral("previous")}) {
            const auto policy = review.value(key);
            auto *details = new QPlainTextEdit(tabs);
            details->setReadOnly(true);
            details->setPlainText(policy.isNull() ? tr("No active policy")
                : QString::fromUtf8(QJsonDocument(policy.toObject()).toJson()));
            tabs->addTab(details, key == "policy" ? tr("Proposed") : tr("Installed"));
        }
        layout->addWidget(tabs, 1);
        auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel, dialog);
        auto *apply = buttons->addButton(tr("Apply policy"), QDialogButtonBox::AcceptRole);
        apply->setObjectName(QStringLiteral("applyReviewedAccessPolicy"));
        buttons->button(QDialogButtonBox::Cancel)->setDefault(true);
        layout->addWidget(buttons);
        connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
        connect(apply, &QPushButton::clicked, dialog, [this, dialog, arguments, digest, accessUnlocked, report] {
            if (!accessUnlocked()) {
                dialog->reject();
                report(tr("Unlock remote access and preview the policy again."));
                return;
            }
            dialog->accept();
            runOperatorCommand(arguments + QStringList{"--approve", digest},
                [this, report](const QByteArray &, const QString &error) {
                    report(error.isEmpty() ? tr("Access policy saved to the broker and active.") : error);
                    if (error.isEmpty())
                        emit machineRefreshRequested();
                }, 150000);
        });
        dialog->setResponsiveLayout(QSize(720, 540), [buttons](bool compact) {
            EnvironmentDialog::arrangeButtons(buttons, compact);
        });
        dialog->open();
    }, 150000);
}

void EnvironmentsPage::createAccessMatrix()
{
    openAccessMatrix({}, {}, {});
}

void EnvironmentsPage::editActiveAccessMatrix()
{
    runOperatorCommand({QStringLiteral("access-policy"), QStringLiteral("--auth"), QStringLiteral("never")},
        [this](const QByteArray &output, const QString &error) {
            const auto policy = QJsonDocument::fromJson(output).object();
            if (!error.isEmpty() || !policy.value("rules").isArray()) {
                m_status->setText(error.isEmpty() ? tr("There is no active access policy on this network.") : error);
                m_status->show();
                return;
            }

            openAccessMatrix({}, {}, policy);
        }, 10000, QStringLiteral("remote"));
}

void EnvironmentsPage::editAccessMatrix()
{
    const QString path = m_selectedPath;
    runOperatorCommand({QStringLiteral("access-matrix"), QStringLiteral("--file"), path}, [this, path](const QByteArray &result, const QString &error) {
        if (m_selectedPath != path)
            return;

        const auto view = QJsonDocument::fromJson(result).object();
        const auto digest = view.value("sha256").toString();
        if (!error.isEmpty() || digest.isEmpty() || !view.value("rules").isArray()) {
            m_status->setText(error.isEmpty() ? tr("The access matrix could not be loaded.") : error);
            m_status->show();
            return;
        }

        openAccessMatrix(path, digest, view);
    });
}

void EnvironmentsPage::openAccessMatrix(const QString &path, const QString &digest, const QJsonObject &policy)
{
    auto *dialog = new AccessMatrixDialog(policy.value("rules").toArray(), m_pairedMachines, this,
        policy.value("access_groups").toArray(), policy.value("access_group_links").toArray());
    const bool creating = digest.isEmpty();
    const auto workdir = m_workdir;
    const auto policyName = policy.value("name").toString(QStringLiteral("access-policy"));
    connect(dialog, &AccessMatrixDialog::saveRequested, this,
        [this, dialog, originalPath = path, digest, creating, workdir, policyName](bool chooseFile) {
        const bool personal = creating && !chooseFile;
        const bool newFile = creating || chooseFile;
        auto path = originalPath;
        auto name = policyName;
        if (chooseFile) {
            const auto suggestedName = creating ? QStringLiteral("access-policy.yaml")
                : QFileInfo(originalPath).completeBaseName() + QStringLiteral("-copy.yaml");
            path = QFileDialog::getSaveFileName(dialog, tr("Save access policy as"),
                QDir(workdir).filePath(suggestedName),
                tr("Environment definitions (*.yaml *.yml)"), nullptr, QFileDialog::DontConfirmOverwrite);
            if (path.isEmpty())
                return;
            if (QFileInfo(path).suffix().isEmpty())
                path += QStringLiteral(".yaml");
            const QFileInfo file(path);
            name = file.completeBaseName();
            static const QRegularExpression validName(QStringLiteral("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$"));
            if (!yamlDefinition(path) || file.exists() || file.isSymLink() || !validName.match(name).hasMatch()
                || m_files.size() >= maxExplicitFiles) {
                dialog->setSaving(false, tr("Choose a new YAML filename using letters, numbers, hyphens, or underscores."));
                return;
            }
        }
        const auto pending = std::make_shared<QTemporaryFile>();
        const auto draft = QJsonDocument(dialog->draft()).toJson(QJsonDocument::Compact);
        if (!pending->open() || pending->write(draft) != draft.size() || !pending->flush()) {
            dialog->setSaving(false, tr("Could not prepare the access matrix for validation."));
            return;
        }
        pending->close();

        QStringList arguments{QStringLiteral("access-matrix"), QStringLiteral("--edit-file"), pending->fileName()};
        if (creating) {
            arguments << QStringLiteral("--name") << name;
            if (personal)
                arguments << QStringLiteral("--personal");
        } else {
            arguments << QStringLiteral("--file") << originalPath << QStringLiteral("--expected-sha256") << digest;
            if (chooseFile)
                arguments << QStringLiteral("--copy-name") << name;
        }

        dialog->setSaving(true);
        runOperatorCommand(arguments,
            [this, dialog = QPointer<AccessMatrixDialog>(dialog), pending, path, digest, personal, newFile, workdir]
            (const QByteArray &result, const QString &error) {
            if (!dialog)
                return;
            if (!error.isEmpty() || result.isEmpty() || result.size() > 65536) {
                dialog->setSaving(false, error.isEmpty() ? tr("The validated access matrix could not be saved.") : error);
                return;
            }

            auto savedPath = path;
            if (personal) {
                const auto saved = QJsonDocument::fromJson(result).object();
                savedPath = saved.value("path").toString();
                if (saved.value("scope").toString() != QStringLiteral("personal") || !QDir::isAbsolutePath(savedPath)) {
                    dialog->setSaving(false, tr("Could not confirm that the access policy was saved to your profile."));
                    return;
                }
            } else if (newFile) {
                const QFileInfo file(path);
                QTemporaryFile output(file.absoluteDir().filePath(QStringLiteral(".dockpipe-access-XXXXXX")));
                if (file.exists() || file.isSymLink() || !output.open() || output.write(result) != result.size()
                    || !output.flush()) {
                    dialog->setSaving(false, tr("Could not create the access policy. Check that the file does not already exist."));
                    return;
                }
                output.close();
                if (!output.rename(path)) {
                    dialog->setSaving(false, tr("Could not create the access policy. Check that the file does not already exist."));
                    return;
                }
                output.setAutoRemove(false);
            } else {
                const QFileInfo file(path);
                QFile input(path);
                if (!file.isFile() || file.isSymLink() || file.canonicalFilePath() != QDir::cleanPath(file.absoluteFilePath())
                    || !input.open(QIODevice::ReadOnly)
                    || QCryptographicHash::hash(input.read(65537), QCryptographicHash::Sha256).toHex() != digest.toLatin1()) {
                    dialog->setSaving(false, tr("The YAML file changed. Reopen the matrix to review the current policy."));
                    return;
                }
                input.close();

                if (QCryptographicHash::hash(result, QCryptographicHash::Sha256).toHex() != digest.toLatin1()) {
                    QSaveFile output(path);
                    if (!output.open(QIODevice::WriteOnly) || output.write(result) != result.size() || !output.commit()) {
                        dialog->setSaving(false, tr("Could not save the access policy YAML."));
                        return;
                    }
                }
            }

            if (newFile && m_workdir == workdir) {
                if (!personal && !m_files.contains(savedPath))
                    m_files.append(savedPath);
                m_savedPolicyPath = savedPath;
            }
            dialog->accept();
            refresh();
            m_status->setText(tr("Draft saved. Preview it before applying it to the broker."));
            m_status->show();
        });
    });
    dialog->openFor(focusWidget());
}

void EnvironmentsPage::showDefinitions(const QVector<EnvironmentDefinition> &definitions)
{
    m_definitions = definitions;
    m_status->hide();
    if (!m_composeFeedback.isEmpty()) {
        m_status->setText(std::exchange(m_composeFeedback, {}));
        m_status->show();
    }

    m_ambiguousDefinitions.clear();
    QSet<QString> seen;
    for (const auto &definition : m_definitions) {
        if (definition.instanceId.isEmpty())
            continue;
        if (seen.contains(definition.instanceId))
            m_ambiguousDefinitions.insert(definition.instanceId);
        seen.insert(definition.instanceId);
    }
    renderDefinitions();

    if (!m_savedPolicyPath.isEmpty()) {
        const auto saved = std::find_if(m_definitions.cbegin(), m_definitions.cend(),
            [this](const auto &definition) { return definition.path == m_savedPolicyPath; });
        if (saved != m_definitions.cend()) {
            const auto path = std::exchange(m_savedPolicyPath, QString{});
            selectDefinition(path);
            if (m_views->currentWidget() == m_canvas) {
                const QSignalBlocker blocker(m_canvas);
                if (m_canvas->focusResource(path))
                    m_canvas->showDetails();
                else
                    m_viewTabs->setCurrentIndex(1);
            }
            if (m_views->currentWidget() != m_canvas && m_list->currentItem())
                m_list->scrollToItem(m_list->currentItem());

            m_status->setText(tr("Draft saved. Preview it before applying it to the broker."));
            m_status->show();
        }
    }

    emit containerTargetsChanged();
}

void EnvironmentsPage::renderDefinitions()
{
    const QSignalBlocker block(m_list);
    m_list->clear();
    QVector<ResourceNode> nodes;
    QVector<ResourceEdge> edges = m_machineEdges;
    m_composeTargets.clear();
    QVector<ResourceNode> composeServices;
    nodes.reserve(m_definitions.size());
    QSet<QString> definitionInstances;

    for (const auto &definition : m_definitions) {
        if (!definition.instanceId.isEmpty())
            definitionInstances.insert(definition.instanceId);
        const QString name = definitionName(definition);
        const QString kind = definitionKind(definition);
        const QString source = definitionSource(definition);
        const QString status = definitionStatus(definition);
        const QString runtime = runtimeState(definition);
        const QString runtimeText = runtimeLabel(definition, runtime);
        auto *item = new QTreeWidgetItem(m_list, {name, kind, source, runtimeText.isEmpty() ? status : runtimeText});
        item->setData(0, Qt::UserRole, definition.path);
        item->setSizeHint(0, QSize(0, m_compact ? dockpipe::ui::touchTarget : 46));

        ResourceNode node;
        node.id = definition.path;
        node.kind = definition.kind;
        node.title = name;
        node.detail = kind.isEmpty() ? source : tr("%1 · %2").arg(kind, source);
        node.state = runtimeText.isEmpty() ? status : runtimeText;
        node.column = definition.error.isEmpty() ? (definition.kind == "vm" ? 0 : 1) : 2;
        node.status = definition.error.isEmpty() ? ResourceStatus::Neutral : ResourceStatus::Warning;
        if (runtime == "running")
            node.status = ResourceStatus::Running;
        else if (runtime == "stopped")
            node.status = ResourceStatus::Inactive;
        if (definition.kind == "compose") {
            if (!definition.composeWorker.isEmpty()) {
                for (const auto &entry : m_machineCapabilities) {
                    const auto target = entry.toObject().value("target").toObject();
                    if (target.value("node").toString() == definition.composeWorker
                        && target.value("fingerprint").toString() == definition.composeFingerprint) {
                        edges.append({definition.composeWorker, node.id, {}});
                        break;
                    }
                }
            }
            for (const auto &value : definition.composeServices) {
                const auto service = value.toObject();
                ResourceNode child;
                child.id = QStringLiteral("compose:") + definition.path + "/" + service.value("id").toString();
                child.kind = QStringLiteral("compose-service");
                child.title = definition.name + " / " + service.value("service").toString();
                const auto containerId = service.value("id").toString();
                child.detail = tr("Container %1").arg(containerId.left(12));
                m_composeTargets.insert(child.id, ComposeTarget{definition.path, containerId,
                    definition.composeWorker, service.value("state").toString(),
                    service.value("service").toString(), definition.composeFingerprint});
                child.column = 2;
                child.state = service.value("state").toString();
                if (child.state == "running")
                    child.status = ResourceStatus::Running;
                const auto health = service.value("health").toString();
                if (!health.isEmpty() && health != "none")
                    child.state += " · " + health;
                if (health == "unhealthy")
                    child.status = ResourceStatus::Warning;

                edges.append({node.id, child.id, {}});
                composeServices.append(child);
            }
        }
        if (!definition.runtimeState.isEmpty() && !runtime.isEmpty() && definition.composeWorker.isEmpty()) {
            node.column = 1;
            edges.append({localHostId, node.id, {}});
        }
        item->setToolTip(0, name);
        item->setToolTip(3, node.state);
        item->setData(3, dockpipe::ui::InventoryStatusBadge::toneRole, int(inventoryTone(node.status)));
        node.motionEligible = false;
        nodes.append(node);
    }
    m_externalNodes = m_machineNodes;
    m_externalNodes.append(composeServices);
    for (const auto &entry : m_virtualMachineInventory) {
        const auto resource = entry.toObject();
        if (definitionInstances.contains(resource.value("instance_id").toString()))
            continue;

        ResourceNode node;
        node.id = virtualMachinePrefix + resource.value("id").toString();
        node.kind = QStringLiteral("vm");
        node.title = resource.value("title").toString();
        node.state = resource.value("state").toString();
        node.column = 1;
        node.motionEligible = false;
        if (node.state == "running")
            node.status = ResourceStatus::Running;
        else if (node.state == "stopped")
            node.status = ResourceStatus::Inactive;
        edges.append({localHostId, node.id, {}});
        m_externalNodes.append(node);
    }
    const bool hasHost = std::any_of(m_externalNodes.cbegin(), m_externalNodes.cend(),
        [](const auto &node) { return node.id == localHostId; });
    const bool needsLocalHost = std::any_of(edges.cbegin(), edges.cend(),
        [](const auto &edge) { return edge.from == localHostId; });
    if (!hasHost && needsLocalHost) {
        ResourceNode host;
        host.id = localHostId;
        host.kind = QStringLiteral("computer");
        host.title = tr("This machine");
        host.motionEligible = false;
        m_externalNodes.append(host);
    }
    for (const auto &node : m_externalNodes) {
        QString location = node.kind == "machine" || node.kind == "broker" ? tr("Remote") : tr("Local");
        if (node.kind == "compose-service") {
            const auto worker = m_composeTargets.value(node.id).worker;
            if (!worker.isEmpty())
                location = worker;
        }
        auto *item = new QTreeWidgetItem(m_list, {node.title, resourceKind(node), location, node.state});
        item->setData(0, Qt::UserRole, node.id);
        item->setData(3, dockpipe::ui::InventoryStatusBadge::toneRole, int(inventoryTone(node.status)));
        item->setToolTip(0, node.title);
        item->setToolTip(3, node.state);
        item->setSizeHint(0, QSize(0, m_compact ? dockpipe::ui::touchTarget : 46));
        nodes.append(node);
    }
    QSet<QString> listedGroups;
    for (const auto &node : m_machineNodes) {
        const auto &group = node.accessGroup;
        if (group.isEmpty() || listedGroups.contains(group))
            continue;

        listedGroups.insert(group);
        auto *item = new QTreeWidgetItem(m_list, {group, tr("Access group"), tr("Remote"),
            m_compact ? tr("Access group") : QString()});
        item->setData(0, Qt::UserRole, accessGroupPrefix + group);
        item->setToolTip(0, group);
        item->setSizeHint(0, QSize(0, m_compact ? dockpipe::ui::touchTarget : 46));
    }

    const QString empty = tr("No environments yet. Choose Add Environment to get started.");
    m_canvas->setGraph(nodes, edges, nodes.isEmpty() ? empty : QString());
    selectDefinition(m_selectedPath);
    filterInventoryList();
}

void EnvironmentsPage::filterInventoryList()
{
    const QSignalBlocker block(m_list);
    const QString query = m_listSearch->text().trimmed();
    const int total = m_list->topLevelItemCount();
    int visible = 0;
    for (int row = 0; row < total; ++row) {
        auto *item = m_list->topLevelItem(row);
        bool matches = query.isEmpty();
        for (int column = 0; !matches && column < item->columnCount(); ++column)
            matches = item->text(column).contains(query, Qt::CaseInsensitive);

        item->setHidden(!matches);
        if (matches)
            ++visible;
    }

    m_listCount->setText(query.isEmpty() ? tr("%n environment(s)", nullptr, total)
                                        : tr("%1 of %2").arg(visible).arg(total));
    m_listEmpty->setVisible(visible == 0);
    m_list->setVisible(visible > 0);
    if (total == 0)
        m_listEmpty->setText(tr("No environments yet. Choose Add Environment to get started."));
    else
        m_listEmpty->setText(tr("No environments match your search."));
}

void EnvironmentsPage::selectDefinition(const QString &path)
{
    const auto found = std::find_if(m_definitions.cbegin(), m_definitions.cend(),
        [&path](const auto &definition) { return definition.path == path; });
    const auto resource = std::find_if(m_externalNodes.cbegin(), m_externalNodes.cend(),
        [&path](const auto &node) { return node.id == path; });
    QStringList groupMembers;
    const auto groupName = path.startsWith(accessGroupPrefix) ? path.sliced(accessGroupPrefix.size()) : QString();
    if (!groupName.isEmpty()) {
        for (const auto &node : m_machineNodes) {
            if (node.accessGroup == groupName)
                groupMembers.append(node.title);
        }
    }
    m_selectedPath = found == m_definitions.cend() && resource == m_externalNodes.cend()
        && groupMembers.isEmpty() ? QString() : path;
    const bool hasDefinition = found != m_definitions.cend();
    const bool editable = hasDefinition && found->error != "missing" && yamlDefinition(m_selectedPath);
    const bool applicable = hasDefinition && found->kind != "compose" && found->error.isEmpty() && yamlDefinition(m_selectedPath)
        && !m_applying.contains(m_selectedPath) && runtimeState(*found) != "running";
    for (auto *button : m_edit) {
        button->setVisible(hasDefinition);
        button->setEnabled(editable);
    }
    for (auto *button : m_editAccessMatrix) {
        button->setVisible(hasDefinition && found->kind == "access-policy");
        button->setEnabled(applicable);
    }
    for (auto *button : m_apply) {
        button->setVisible(hasDefinition);
        button->setEnabled(applicable);
        button->setText(hasDefinition && found->kind == "access-policy" ? tr("Preview access policy") : tr("Apply"));
    }
    const bool definitionConsole = m_virtualMachineControls && found != m_definitions.cend()
        && !found->runtimeRunId.isEmpty() && runtimeState(*found) == "running";
    const bool containerTerminal = hasDefinition && !found->runtimeContainerId.isEmpty()
        && runtimeState(*found) == "running";
    const bool resourceControls = resource != m_externalNodes.cend() && resource->kind != "broker"
        && resource->kind != "computer"
        && (resource->kind != "vm" || m_virtualMachineControls);
    const bool resourceConsole = resourceControls && resource->kind == "vm" && resource->state == "running";
    for (auto *button : m_resourceControls) {
        button->setText(containerTerminal ? tr("Open terminal")
            : definitionConsole || resourceConsole ? tr("Open VM console")
            : resourceControls && resource->kind == "vm" ? tr("Manage VM")
            : tr("Machine settings"));
        if (resourceControls && resource->kind == "compose-service")
            button->setText(tr("Manage service"));
        button->setVisible(containerTerminal || definitionConsole || resourceControls);
        bool enabled = containerTerminal || definitionConsole || resourceControls;
        if (resourceControls && resource->kind == "compose-service") {
            const auto target = m_composeTargets.value(resource->id);
            enabled = target.state == "running" || target.state == "exited" || target.state == "created";
            if (!target.worker.isEmpty()) {
                const bool granted = std::any_of(m_machineCapabilities.cbegin(), m_machineCapabilities.cend(),
                    [&target](const auto &entry) {
                        const auto catalog = entry.toObject();
                        const auto identity = catalog.value("target").toObject();
                        return identity.value("node").toString() == target.worker
                            && identity.value("fingerprint").toString() == target.fingerprint
                            && (catalog.value("docker_control").toBool()
                                || catalog.value("scoped_container_controls").toArray().contains(target.container));
                    });
                enabled = enabled && granted;
            }
        }
        button->setEnabled(enabled);
    }

    const QSignalBlocker block(m_list);
    QTreeWidgetItem *selected = nullptr;
    for (int row = 0; row < m_list->topLevelItemCount() && !m_selectedPath.isEmpty(); ++row) {
        auto *item = m_list->topLevelItem(row);
        if (item->data(0, Qt::UserRole).toString() == m_selectedPath) {
            selected = item;
            break;
        }
    }
    m_list->setCurrentItem(selected);

    QString detail = m_definitions.isEmpty() && m_externalNodes.isEmpty()
        ? tr("Choose Add Environment to get started.")
        : tr("Select an environment to see its status and actions.");
    QString title = tr("Environment details");
    if (found != m_definitions.cend()) {
        title = definitionName(*found);
        QStringList lines{definitionStatus(*found), QDir::toNativeSeparators(found->path)};
        if (found->error.isEmpty()) {
            lines << tr("Type  %1").arg(definitionKind(*found));
            if (!found->container.isEmpty()) {
                lines << tr("Image  %1").arg(found->container.value("image").toString());
                lines << (found->container.value("network") == "none" ? tr("No network") : tr("Bridge network"));
                if (found->container.value("security") == "restricted")
                    lines << tr("Restricted capabilities");
                if (found->container.value("read_only").toBool())
                    lines << tr("Read-only root filesystem");
                const auto port = found->container.value("publish").toObject();
                if (!port.isEmpty())
                    lines << tr("Local port  %1 → %2").arg(port.value("host").toInt()).arg(port.value("container").toInt());
                const auto folder = found->container.value("data_path").toString();
                if (!folder.isEmpty())
                    lines << tr("Persistent volume  %1").arg(folder);
            } else if (!found->vm.isEmpty()) {
                const QHash<QString, QString> systems{
                    {"ubuntu", tr("Ubuntu")}, {"debian", tr("Debian")}, {"fedora", tr("Fedora")},
                    {"other-linux", tr("Other Linux")}, {"windows11", tr("Windows 11")},
                };
                const auto os = found->vm.value("os").toString();
                lines << tr("Operating system  %1").arg(systems.value(os, os))
                      << tr("%1 CPU(s) · %2 GiB RAM · %3 GiB disk").arg(found->vm.value("cpus").toInt())
                          .arg(found->vm.value("memory_gib").toInt()).arg(found->vm.value("disk_gib").toInt());
                const auto iso = found->vm.value("installer_iso").toString();
                if (!iso.isEmpty())
                    lines << tr("Installer ISO  %1").arg(QDir::toNativeSeparators(iso));
                else if (found->instanceId.isEmpty())
                    lines << tr("Choose an installer ISO before the first boot.");
            } else {
                lines << tr("Provisioning workflow  %1").arg(found->workflow);
            }
            const auto observed = runtimeLabel(*found, runtimeState(*found));
            if (!observed.isEmpty())
                lines << observed;
            if (!found->package.isEmpty())
                lines << tr("Package  %1").arg(found->package);
            if (!found->storageProfile.isEmpty())
                lines << tr("Storage profile  %1").arg(found->storageProfile);
        }
        detail = lines.join('\n');
    } else if (resource != m_externalNodes.cend()) {
        title = resource->title;
        detail = resourceDetails(*resource);
    } else if (!groupMembers.isEmpty()) {
        title = groupName;
        detail = tr("Access group") + QLatin1Char('\n') + groupMembers.join(QLatin1Char('\n'));
    }
    for (auto *label : m_inspectorTitles)
        label->setText(title);
    m_canvasDetails->setText(detail);
    m_listDetails->setText(detail);
}

QString EnvironmentsPage::resourceKind(const ResourceNode &node) const
{
    if (node.kind == "vm")
        return tr("Virtual machine");
    if (node.kind == "compose-service")
        return tr("Compose service");
    if (node.kind == "broker")
        return tr("Managing broker");
    if (node.kind == "machine")
        return tr("Remote machine");
    return tr("Local computer");
}

QString EnvironmentsPage::resourceDetails(const ResourceNode &node) const
{
    QStringList lines{resourceKind(node)};
    if (!node.accessGroup.isEmpty())
        lines << tr("Access group: %1").arg(node.accessGroup);
    if (node.kind != "machine" || node.detail.isEmpty())
        lines << node.state;
    lines << node.detail;
    if (node.kind == "vm") {
        lines << tr("Host  This computer");
    } else if (node.kind == "machine") {
        bool hasReport = false;
        for (const auto &entry : m_machineCapabilities) {
            const auto catalog = entry.toObject();
            if (catalog.value("target").toObject().value("node").toString() != node.id)
                continue;

            hasReport = true;
            QStringList features;
            QStringList roots;
            const auto add = [&features](const QString &feature, bool granted) {
                if (granted && !features.contains(feature))
                    features.append(feature);
            };
            add(tr("Workflows"), catalog.value("workflow_only").toBool());
            add(tr("Containers"), catalog.value("docker_read").toBool());
            for (const auto &entry : catalog.value("roots").toArray()) {
                const auto root = entry.toObject();
                add(tr("Files"), root.value("files_read").toBool());
                add(tr("Git"), root.value("git_read").toBool());
                add(tr("Terminal"), root.value("terminal").toBool());
                add(tr("Restricted terminal"), root.value("restricted_terminal").toBool());
                const auto name = root.value("name").toString();
                if (!name.isEmpty())
                    roots.append(name);
            }
            if (!features.isEmpty())
                lines << tr("Reported access  %1").arg(features.join(tr(", ")));
            if (!roots.isEmpty())
                lines << tr("Workspace roots  %1").arg(roots.join(tr(", ")));
            const auto reported = QDateTime::fromString(catalog.value("received_at").toString(), Qt::ISODateWithMs);
            if (reported.isValid())
                lines << tr("Last report  %1").arg(QLocale().toString(reported.toLocalTime(), QLocale::ShortFormat));
            break;
        }
        if (!hasReport)
            lines << tr("No workspace feature report is available.");
    }
    lines.removeAll(QString());
    return lines.join('\n');
}

QString EnvironmentsPage::definitionStatus(const EnvironmentDefinition &definition) const
{
    if (definition.error == "missing")
        return tr("Definition file missing");
    if (definition.error == "name-mismatch")
        return tr("Name differs from filename");
    if (!definition.error.isEmpty())
        return tr("Invalid definition");
    return tr("Saved definition");
}

QString EnvironmentsPage::definitionKind(const EnvironmentDefinition &definition) const
{
    if (definition.kind == "vm")
        return tr("Virtual machine");
    if (definition.kind == "container")
        return tr("Container");
    if (definition.kind == "compose")
        return tr("Compose · %1").arg(definition.composeProject);
    if (definition.kind == "access-policy")
        return tr("Access policy");
    if (definition.kind == "blue-green")
        return tr("Blue/green target");
    return {};
}

QString EnvironmentsPage::definitionSource(const EnvironmentDefinition &definition) const
{
    if (!definition.composeWorker.isEmpty())
        return tr("Paired · %1").arg(definition.composeWorker);
    return definition.scope == "personal" ? tr("Personal") : tr("Selected file");
}

QString EnvironmentsPage::runtimeState(const EnvironmentDefinition &definition) const
{
    if (definition.kind == "compose")
        return definition.runtimeState;
    if (definition.instanceId.isEmpty() || m_ambiguousDefinitions.contains(definition.instanceId)) {
        return {};
    }
    if (!definition.runtimeState.isEmpty())
        return definition.runtimeState == "unverified" ? QString() : definition.runtimeState;
    if (definition.kind != "vm" || remainingVmObservation(m_vmObservedAt) == 0) {
        return {};
    }

    const auto state = m_vmStates.value(definition.instanceId);
    return state == "running" || state == "stopped" ? state : QString();
}

QString EnvironmentsPage::runtimeLabel(const EnvironmentDefinition &definition, const QString &state) const
{
    if (definition.kind == "compose" && state == "running")
        return tr("running");
    if (state == "running")
        return tr("Observed running");
    if (state == "stopped")
        return tr("Observed stopped");
    if (definition.kind == "compose")
        return tr("Runtime unavailable");
    return definition.kind == "vm" || !definition.instanceId.isEmpty() ? tr("Runtime unavailable") : QString();
}
