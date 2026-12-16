#include "RemoteWidget.h"
#include "BrokerTunnelPanel.h"
#include "DesktopRegistrationWidget.h"
#include "RemoteAccessMonitor.h"
#include "InventoryListPresentation.h"
#include "AccessScopePicker.h"

#include <algorithm>
#include "DependencyChangeDialog.h"
#include "ContentDialog.h"
#include "HardwareKeyDialog.h"
#include "MachineSelectionComboBox.h"
#include "OperationFeedback.h"
#include "ResourceCanvas.h"
#include "ResponsiveWidth.h"
#include "ResponsiveDialog.h"
#include "CanvasIcons.h"
#include "DockpipeChoices.h"
#include "SetupTerminal.h"

#include <QApplication>
#include <QClipboard>
#include <QButtonGroup>
#include <QCheckBox>
#include <QFrame>
#include <QSettings>
#include <QComboBox>
#include <QSignalBlocker>
#include <QDateTime>
#include <QDir>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFormLayout>
#include <QFileDialog>
#include <QFileInfo>
#include <QMenu>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QProcess>
#include <QPushButton>
#include <QResizeEvent>
#include <QScrollArea>
#include <QScroller>
#include <QStackedWidget>
#include <QStandardPaths>
#include <QSysInfo>
#include <QTableWidget>
#include <QTimer>
#include <QUrl>
#include <QVBoxLayout>
#include <QShowEvent>
#include <functional>
#include <memory>
#include <utility>

#ifdef Q_OS_WIN
#include <shlobj.h>
#endif

namespace {
enum Page { Overview, Pairing, Connection, Setup };
constexpr int MachineFingerprintRole = Qt::UserRole + 1;
constexpr int MachineAccessGroupRole = Qt::UserRole + 2;
constexpr int PairingClientRole = Qt::UserRole + 3;

void applyMachineFormWidth(QWidget *content, int width)
{
    const bool compact = width < dockpipe::ui::compactWidth;
    for (auto *form : content->findChildren<QFormLayout *>())
        form->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::DontWrapRows);
    for (auto *row : content->findChildren<QHBoxLayout *>()) {
        if (row->property("mobileMachineActions").toBool())
            row->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
    }

    const int minimumHeight = compact ? dockpipe::ui::touchTarget : 0;
    for (auto *button : content->findChildren<QPushButton *>())
        button->setMinimumHeight(minimumHeight);
    for (auto *field : content->findChildren<QLineEdit *>())
        field->setMinimumHeight(minimumHeight);
}

class MachineFormScroll final : public QScrollArea {
public:
    explicit MachineFormScroll(std::function<void()> resized) : m_resized(std::move(resized)) {}

protected:
    void showEvent(QShowEvent *event) override
    {
        QScrollArea::showEvent(event);
        applyResponsiveLayout();
    }

    void resizeEvent(QResizeEvent *event) override
    {
        QScrollArea::resizeEvent(event);
        if (width() != event->oldSize().width())
            applyResponsiveLayout();
    }

private:
    void applyResponsiveLayout()
    {
        if (!widget())
            return;

        applyMachineFormWidth(widget(), width());
        if (m_resized)
            QTimer::singleShot(0, this, m_resized);
    }

    std::function<void()> m_resized;
};
}

class MachinePageStack final : public QStackedWidget {
public:
    explicit MachinePageStack(std::function<void()> pairingResized)
        : m_pairingResized(std::move(pairingResized))
    {
        connect(this, &QStackedWidget::currentChanged, this, [this] {
            updateVisibleForm();
        });
    }

    void addScreen(QScrollArea *scroll)
    {
        m_inlineScrollAreas.append(scroll);
        addWidget(scroll);
    }

    void setDialogMode(bool dialogMode)
    {
        if (m_dialogMode == dialogMode)
            return;

        const QSignalBlocker blocker(this);
        const int selected = currentIndex();
        m_dialogMode = dialogMode;
        layout()->setSizeConstraint(dialogMode ? QLayout::SetNoConstraint : QLayout::SetDefaultConstraint);
        if (dialogMode)
            setMinimumSize(0, 0);
        else
            setMaximumHeight(QWIDGETSIZE_MAX);

        for (int index = Pairing; index < count(); ++index) {
            auto *scroll = m_inlineScrollAreas[index];
            QWidget *previous = widget(index);
            removeWidget(previous);
            previous->hide();

            if (dialogMode) {
                insertWidget(index, scroll->takeWidget());
            } else {
                scroll->setWidget(previous);
                insertWidget(index, scroll);
            }
        }

        setCurrentIndex(selected);
        updateVisibleForm();
    }

    QSize sizeHint() const override
    {
        if (m_dialogMode && currentWidget())
            return currentWidget()->sizeHint();

        return QStackedWidget::sizeHint();
    }

    QSize minimumSizeHint() const override
    {
        return m_dialogMode ? QSize(0, 0) : QStackedWidget::minimumSizeHint();
    }

    bool hasHeightForWidth() const override
    {
        return m_dialogMode && currentWidget();
    }

    int heightForWidth(int width) const override
    {
        if (!m_dialogMode || !currentWidget())
            return QStackedWidget::heightForWidth(width);

        auto *layout = currentWidget()->layout();
        return layout && layout->hasHeightForWidth() ? layout->totalHeightForWidth(width)
                                                     : currentWidget()->sizeHint().height();
    }

protected:
    bool event(QEvent *event) override
    {
        const bool handled = QStackedWidget::event(event);
        if (m_dialogMode && event->type() == QEvent::LayoutRequest)
            fitVisiblePage();

        return handled;
    }

    void resizeEvent(QResizeEvent *event) override
    {
        QStackedWidget::resizeEvent(event);
        if (event->size().width() != event->oldSize().width())
            updateVisibleForm();
    }

private:
    void updateVisibleForm()
    {
        if (!m_dialogMode || currentIndex() <= Overview)
            return;

        applyMachineFormWidth(currentWidget(), width());
        if (currentIndex() == Pairing)
            QTimer::singleShot(0, this, m_pairingResized);
        fitVisiblePage();
    }

    void fitVisiblePage()
    {
        if (currentIndex() <= Overview)
            return;

        // Qt's stacked layout otherwise measures the tallest page at this
        // width, including setup steps the user has not opened.
        const int height = qMax(0, heightForWidth(qMax(1, width())));
        if (maximumHeight() != height)
            setMaximumHeight(height);
        updateGeometry();
    }

    QList<QScrollArea *> m_inlineScrollAreas;
    std::function<void()> m_pairingResized;
    bool m_dialogMode = false;
};

namespace {

#ifdef Q_OS_WIN
QString installedWindowsInputHelper()
{
    const SC_HANDLE manager = OpenSCManagerW(nullptr, nullptr, SC_MANAGER_CONNECT);
    if (!manager)
        return {};

    const SC_HANDLE service = OpenServiceW(manager, L"DockpipeDesktopInput", SERVICE_QUERY_STATUS);
    CloseServiceHandle(manager);
    if (!service)
        return {};

    SERVICE_STATUS status{};
    const bool running = QueryServiceStatus(service, &status) && status.dwCurrentState == SERVICE_RUNNING;
    CloseServiceHandle(service);
    if (!running)
        return {};

    PWSTR programs = nullptr;
    if (FAILED(SHGetKnownFolderPath(FOLDERID_ProgramFilesX64, KF_FLAG_DONT_VERIFY, nullptr, &programs)))
        return {};

    const QDir root(QDir::fromNativeSeparators(QString::fromWCharArray(programs)));
    CoTaskMemFree(programs);
    const QString path = root.filePath(QStringLiteral("Dockpipe Desktop Input/dockpipe-desktop-input-helper.exe"));
    const QFileInfo helper(path);
    return helper.isFile() && !helper.isSymLink() && helper.canonicalFilePath().compare(QDir::cleanPath(path), Qt::CaseInsensitive) == 0
        ? path : QString();
}
#endif

QLabel *textLabel(const QString &text, const char *style = "appSubtitle")
{
    auto *label = new QLabel(text);
    label->setTextFormat(Qt::PlainText);
    label->setWordWrap(true);
    label->setObjectName(QString::fromUtf8(style));
    label->setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Maximum);
    return label;
}

QList<int> choosePermissionDestinations(QWidget *parent, const QStringList &names, int sourceIndex)
{
    dockpipe::ui::ResponsiveDialog dialog(parent);
    dialog.setObjectName("pairingBulkMachinesDialog");
    dialog.setWindowTitle(QObject::tr("Apply permissions to machines"));
    auto *layout = new QVBoxLayout(&dialog);
    layout->addWidget(textLabel(QObject::tr("Copy selected permissions from %1. Other permissions on the selected machines stay as they are.")
                                    .arg(names.at(sourceIndex)), "hintText"));
    layout->addWidget(textLabel(QObject::tr("Choose specific folders, containers, and workflows on each machine."), "hintText"));

    auto *selectAll = new QPushButton(QObject::tr("Select all"));
    layout->addWidget(selectAll, 0, Qt::AlignLeft);
    auto *scroll = new QScrollArea;
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setObjectName("pairingPermissionScroll");
    scroll->viewport()->setObjectName("pairingPermissionViewport");
    auto *page = new QWidget;
    page->setObjectName("pairingPermissionPage");
    auto *list = new QVBoxLayout(page);
    scroll->setWidget(page);
    layout->addWidget(scroll, 1);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    auto *apply = buttons->addButton(QObject::tr("Apply permissions"), QDialogButtonBox::AcceptRole);
    apply->setEnabled(false);
    QObject::connect(buttons, &QDialogButtonBox::accepted, &dialog, &QDialog::accept);
    QObject::connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
    layout->addWidget(buttons);

    QList<QPair<int, QCheckBox *>> targets;
    const auto updateApply = [&] {
        apply->setEnabled(std::any_of(targets.cbegin(), targets.cend(), [](const auto &target) {
            return target.second->isChecked();
        }));
    };
    for (int index = 0; index < names.size(); ++index) {
        if (index == sourceIndex)
            continue;

        auto machineName = names.at(index);
        machineName.replace('&', "&&");
        auto *check = new QCheckBox(machineName);
        check->setMinimumHeight(30);
        targets.append({index, check});
        list->addWidget(check);
        QObject::connect(check, &QCheckBox::toggled, &dialog, updateApply);
    }
    list->addStretch();
    QObject::connect(selectAll, &QPushButton::clicked, &dialog, [&] {
        for (const auto &target : std::as_const(targets))
            target.second->setChecked(true);
    });

    QList<int> selected;
    dialog.setResponsiveLayout(QSize(420, 390), [](bool) {});
    if (dialog.exec() == QDialog::Accepted) {
        for (const auto &target : std::as_const(targets)) {
            if (target.second->isChecked())
                selected.append(target.first);
        }
    }

    return selected;
}

QVBoxLayout *pageLayout(QWidget *page)
{
    auto *layout = new QVBoxLayout(page);
    layout->setContentsMargins(0, 0, 0, 0);
    layout->setSpacing(12);
    layout->setAlignment(Qt::AlignTop);
    return layout;
}

QTableWidget *table(const QStringList &headers)
{
    auto *view = new QTableWidget(0, headers.size());
    view->setHorizontalHeaderLabels(headers);
    view->horizontalHeader()->setSectionResizeMode(QHeaderView::Stretch);
    view->setSelectionBehavior(QAbstractItemView::SelectRows);
    view->setSelectionMode(QAbstractItemView::SingleSelection);
    view->setEditTriggers(QAbstractItemView::NoEditTriggers);
    view->setShowGrid(false);
    view->verticalHeader()->hide();
    view->verticalHeader()->setDefaultSectionSize(48);
    view->setFixedHeight(220);
    return view;
}

QPushButton *actionButton(const QString &text, QHBoxLayout *row, const char *style = "secondaryButton")
{
    auto *button = new QPushButton(text);
    button->setObjectName(QString::fromUtf8(style));
    row->addWidget(button);
    return button;
}

QHBoxLayout *machineActionRow()
{
    auto *row = new QHBoxLayout;
    row->setProperty("mobileMachineActions", true);
    return row;
}
}

RemoteWidget::RemoteWidget(QWidget *parent)
    : QWidget(parent), m_command(this), m_securityStatusCommand(this), m_pairingNoticeCommand(this)
{
    setObjectName(QStringLiteral("machinesWorkspace"));
    setAttribute(Qt::WA_StyledBackground, true);
    m_management = new QWidget;
    m_management->setObjectName(QStringLiteral("machinesManagement"));
    auto *root = new QVBoxLayout(m_management);
    root->setContentsMargins(20, 16, 20, 16);
    root->setSpacing(14);

    m_pages = new MachinePageStack([this] { updatePairingStepHeight(); });
    m_pages->setObjectName(QStringLiteral("machinePages"));
    // Each screen scrolls independently so hidden setup forms cannot enlarge the overview.
    const auto addPage = [this](QWidget *page) {
        const bool overview = page->objectName() == "machinesOverview";
        const bool pairing = page->objectName() == "addMachinePage";
        auto *scroll = overview ? new QScrollArea : new MachineFormScroll(pairing
            ? std::function<void()>([this]() { updatePairingStepHeight(); }) : std::function<void()>{});
        scroll->setObjectName(QStringLiteral("machineScroll"));
        scroll->setFrameShape(QFrame::NoFrame);
        scroll->setWidgetResizable(true);
        scroll->viewport()->setObjectName(QStringLiteral("machineScrollViewport"));
        if (page->objectName().isEmpty())
            page->setObjectName(QStringLiteral("machineFormPage"));
        auto *content = new QWidget;
        content->setObjectName(QStringLiteral("machineContent"));
        content->setAttribute(Qt::WA_StyledBackground);
        auto *layout = pageLayout(content);
        if (overview)
            page->setMinimumWidth(500);
        else
            page->setMaximumWidth(qMin(page->maximumWidth(), 1440));
        page->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Maximum);
        layout->addWidget(page);
        layout->addStretch();
        scroll->setWidget(content);
        if (!overview)
            QScroller::grabGesture(scroll->viewport(), QScroller::TouchGesture);
        m_pages->addScreen(scroll);
    };
    addPage(buildOverview());
    addPage(buildPairing());
    addPage(buildConnection());
    addPage(buildSetup());
    root->addWidget(m_pages, 1);
    m_operationFeedback = new dockpipe::ui::OperationFeedback(m_management);
    m_status = m_operationFeedback->messageLabel();
    m_status->setObjectName(QStringLiteral("machineStatus"));
    m_status->setProperty("dockpipeText", QStringLiteral("hint"));
    root->addWidget(m_operationFeedback);

    auto *footer = new QHBoxLayout;
    auto *details = actionButton(tr("Show details"), footer, "quietButton");
    m_detailsToggle = details;
    details->setCheckable(true);
    details->hide();
    connect(m_connectionSettings, &QPushButton::toggled, this, [details](bool expanded) {
        details->setVisible(expanded || details->isChecked());
    });
    footer->addStretch();
    m_cancel = actionButton(tr("Cancel current operation"), footer, "quietButton");
    m_cancel->hide();
    root->addLayout(footer);
    m_output = new QPlainTextEdit;
    m_output->setObjectName(QStringLiteral("machineDetails"));
    m_output->setReadOnly(true);
    m_output->setMaximumBlockCount(1000);
    m_output->setFixedHeight(140);
    m_output->hide();
    root->addWidget(m_output);
    connect(details, &QPushButton::toggled, this, [this, details](bool expanded) {
        details->setVisible(expanded || m_connectionSettings->isChecked());
        m_output->setVisible(expanded);
        details->setText(expanded ? tr("Hide details") : tr("Show details"));
    });
    connect(m_cancel, &QPushButton::clicked, this, [this] {
        m_interactiveCancelRequested = m_interactiveCommand;
        m_command.cancel();
    });
    connect(&m_command, &RemoteCommand::output, this, [this](const QString &text) {
        m_output->appendPlainText(text.trimmed());
    });
    connect(&m_command, &RemoteCommand::standardOutput, this, [this](const QByteArray &data) {
        m_pendingOutput += QString::fromUtf8(data);
        while (m_pendingOutput.contains(QLatin1Char('\n'))) {
            const int end = m_pendingOutput.indexOf(QLatin1Char('\n'));
            const auto event = QJsonDocument::fromJson(m_pendingOutput.left(end).toUtf8()).object();
            m_pendingOutput.remove(0, end + 1);
            if (event.value("status").toString() == "pending" && !event.value("code").toString().isEmpty()) {
                m_pairingCode->setText(event.value("code").toString());
                m_pairingCode->show();
            }
        }
    });
    connect(&m_command, &RemoteCommand::hardwareKeyPrompt, this, [this](const QJsonObject &prompt) {
        if (!m_command.busy())
            return;
        if (!m_hardwareKeyDialog) {
            auto *dialog = new HardwareKeyDialog(this);
            m_hardwareKeyDialog = dialog;
            dialog->setAttribute(Qt::WA_DeleteOnClose);
            connect(dialog, &QDialog::rejected, &m_command, &RemoteCommand::cancel);
            connect(dialog, &HardwareKeyDialog::responseReady,
                    &m_command, &RemoteCommand::submitHardwareKeyResponse);
        }
        m_hardwareKeyDialog->showPrompt(prompt);
        m_hardwareKeyDialog->open();
    });
    connect(&m_command, &RemoteCommand::hardwareKeyStatus, this, [this](const QString &message) {
        if (m_hardwareKeyDialog)
            m_hardwareKeyDialog->showStatus(message);
    });
    connect(&m_command, &RemoteCommand::hardwareKeyUnavailable, this, [this]() {
        if (m_pages->currentIndex() == Pairing && m_pairingSteps->currentIndex() == 2)
            m_pairingKeyError->show();
    });
    connect(&m_command, &RemoteCommand::busyChanged, this, [this](bool busy) {
        if (!busy && m_hardwareKeyDialog) {
            m_hardwareKeyDialog->accept();
            m_hardwareKeyDialog.clear();
        }
    });
    connect(&m_command, &RemoteCommand::busyChanged, this, &RemoteWidget::updateActions);
    connect(&m_command, &RemoteCommand::busyChanged, this, [this](bool busy) {
        if (!busy && m_workerServiceRefreshPending) {
            QTimer::singleShot(0, this, [this] {
                if (m_workerServiceRefreshPending && !m_command.busy())
                    refresh();
            });
        }
    });
    m_pairingTimer = new QTimer(this);
    m_pairingTimer->setInterval(5000);
    connect(m_pairingTimer, &QTimer::timeout, this, [this]() {
        if ((isVisible() || m_environmentFlow) && m_pages->currentIndex() == Pairing && !m_command.busy())
            refreshPairings();
    });
    m_pairingNoticeTimer = new QTimer(this);
    m_pairingNoticeTimer->setInterval(10000);
    connect(m_pairingNoticeTimer, &QTimer::timeout, this, &RemoteWidget::pollPairingNotifications);
    m_securityStatusTimer = new QTimer(this);
    m_securityStatusTimer->setInterval(10000);
    connect(m_securityStatusTimer, &QTimer::timeout, this, [this]() {
        const int page = m_pages->currentIndex();
        if ((isVisible() && page == Overview) || (m_environmentFlow && page == Setup))
            refreshSecurityStatus();
    });
    updateActions();
    m_canvasManagementHost = new QWidget;
    auto *inspectorLayout = new QVBoxLayout(m_canvasManagementHost);
    inspectorLayout->setContentsMargins(0, 0, 0, 0);
    inspectorLayout->addWidget(m_machineSettingsPanel);
    m_canvas = new ResourceCanvas("machines", tr("Machines"),
        tr("Pairing and access relationships · Connection health is not checked here"),
        m_canvasManagementHost, this, false);
    m_canvas->setDetailsLabel(tr("Machine settings"));
    m_canvas->setCompactDetails(true);
    m_machineSettingsDialog = new QDialog(this);
    m_machineSettingsDialog->setObjectName("machineSettingsDialog");
    m_machineSettingsDialog->setWindowModality(Qt::WindowModal);
    m_machineSettingsDialog->resize(520, 300);
    auto *settingsLayout = new QVBoxLayout(m_machineSettingsDialog);
    auto *closeSettings = new QDialogButtonBox(QDialogButtonBox::Close);
    connect(closeSettings, &QDialogButtonBox::rejected, m_machineSettingsDialog, &QDialog::reject);
    settingsLayout->addWidget(closeSettings);
    connect(m_machineSettingsDialog, &QDialog::finished, this, [this]() {
        m_canvasManagementHost->layout()->addWidget(m_machineSettingsPanel);
        m_machineSettingsPanel->show();
    });
    m_managementDialog = new dockpipe::ui::ContentDialog(this, tr("Machine setup"));
    m_managementDialog->setObjectName("machineSetupDialog");
    m_managementFooter = new QWidget(m_managementDialog);
    auto *managementFooterLayout = new QVBoxLayout(m_managementFooter);
    managementFooterLayout->setContentsMargins(0, 0, 0, 0);
    m_managementFooter->hide();
    m_managementDialog->setCompactLayout([this](bool compact) {
        applyMachineFormWidth(m_managementFooter, compact ? dockpipe::ui::compactWidth - 1
                                                         : dockpipe::ui::compactWidth);
    });
    connect(m_managementDialog, &QDialog::finished, this, &RemoteWidget::finishEnvironmentFlow);

    auto *workspaceLayout = new QVBoxLayout(this);
    workspaceLayout->setContentsMargins(0, 0, 0, 0);
    workspaceLayout->setSpacing(0);
    auto *toolbar = new QHBoxLayout;
    toolbar->setContentsMargins(20, 20, 20, 8);
    auto *heading = new QVBoxLayout;
    heading->setSpacing(5);
    heading->addWidget(textLabel(tr("Machines"), "machinesTitle"));
    heading->addWidget(textLabel(tr("Manage trusted computers and workflow access."), "machinesSubtitle"));
    toolbar->addLayout(heading, 1);
    m_canvasAdd = new QPushButton(tr("Add machine"));
    m_canvasAdd->setObjectName("primaryButton");
    connect(m_canvasAdd, &QPushButton::clicked, this, &RemoteWidget::openPairingOrConnectionSetup);
    toolbar->addWidget(m_canvasAdd, 0, Qt::AlignVCenter);
    auto *switcher = new QFrame;
    switcher->setObjectName(QStringLiteral("machinesViewSwitcher"));
    switcher->setSizePolicy(QSizePolicy::Maximum, QSizePolicy::Fixed);
    auto *switcherLayout = new QHBoxLayout(switcher);
    switcherLayout->setContentsMargins(3, 3, 3, 3);
    switcherLayout->setSpacing(2);
    auto *viewButtons = new QButtonGroup(this);
    m_canvasView = new QPushButton(tr("Canvas"));
    m_canvasView->setObjectName(QStringLiteral("machinesCanvasView"));
    m_canvasView->setAccessibleName(tr("Machines canvas view"));
    m_canvasView->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Branch));
    m_listView = new QPushButton(tr("List"));
    m_listView->setObjectName(QStringLiteral("machinesListView"));
    m_listView->setAccessibleName(tr("Machines list view"));
    m_listView->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::List));
    for (auto *button : {m_canvasView, m_listView}) {
        button->setCheckable(true);
        viewButtons->addButton(button);
        switcherLayout->addWidget(button);
    }
    toolbar->addWidget(switcher, 0, Qt::AlignVCenter);
    workspaceLayout->addLayout(toolbar);
    m_views = new QStackedWidget;
    m_views->setObjectName(QStringLiteral("machinesViews"));
    m_views->addWidget(m_canvas);
    m_listManagementHost = new QWidget;
    auto *listLayout = new QVBoxLayout(m_listManagementHost);
    listLayout->setContentsMargins(0, 0, 0, 0);
    m_views->addWidget(m_listManagementHost);
    workspaceLayout->addWidget(m_views, 1);
    connect(m_canvasView, &QPushButton::clicked, this, [this]() { setListView(false); });
    connect(m_listView, &QPushButton::clicked, this, [this]() { setListView(true); });
    connect(m_canvas, &ResourceCanvas::resourceSelected, this, [this](const QString &id) {
        m_nodes->clearSelection();
        for (int row = 0; row < m_nodes->rowCount(); ++row) {
            if (m_nodes->item(row, 0)->text() == id) {
                m_machineSearch->clear();
                m_accessFilter->setCurrentIndex(0);
                m_nodes->selectRow(row);
                break;
            }
        }
        m_settingsNode = id;
        m_machineSettingsError->hide();
        updateMachineSettings();
    });
    setListView(QSettings().value("machines/viewMode", "canvas").toString() == "list");
    updateMachineGraph();

}

QWidget *RemoteWidget::buildOverview()
{
    auto *page = new QWidget;
    auto *layout = pageLayout(page);
    m_overviewLayout = layout;
    page->setObjectName(QStringLiteral("machinesOverview"));
    auto *actions = new QHBoxLayout;
    auto *add = actionButton(tr("Add machine"), actions, "primaryButton");
    connect(add, &QPushButton::clicked, this, &RemoteWidget::openPairingOrConnectionSetup);
    actions->addStretch();
    auto *refreshButton = actionButton(tr("Refresh"), actions, "quietButton");
    m_actions.append(refreshButton);
    connect(refreshButton, &QPushButton::clicked, this, [this]() { refresh(true); });
    m_connectionSettings = actionButton(tr("Connection settings"), actions);
    m_connectionSettings->setObjectName("machinesConnectionSettings");
    m_connectionSettings->setCheckable(true);
    layout->addLayout(actions);

    auto *connectionCard = new QFrame;
    m_connectionCard = connectionCard;
    connectionCard->setObjectName(QStringLiteral("machinesConnectionCard"));
    auto *connectionLayout = new QVBoxLayout(connectionCard);
    connectionLayout->setContentsMargins(16, 14, 16, 14);
    connectionLayout->setSpacing(8);
    auto *connectionHeading = machineActionRow();
    connectionHeading->addWidget(textLabel(tr("Remote connection"), "sectionTitle"), 1);
    connectionLayout->addLayout(connectionHeading);
    m_connectionSummary = textLabel(tr("Loading connection details…"));
    m_connectionSummary->setObjectName(QStringLiteral("remoteConnectionSummary"));
    m_connectionSummary->setTextInteractionFlags(Qt::TextSelectableByMouse);
    connectionLayout->addWidget(m_connectionSummary);
    m_serviceRegistrations = new QVBoxLayout;
    connectionLayout->addLayout(m_serviceRegistrations);
#ifdef Q_OS_MACOS
    connectionLayout->addWidget(new DesktopRegistrationWidget(connectionCard));
#endif
    m_brokerServiceHint = textLabel(QString(), "hintText");
    m_workerServiceHint = textLabel(QString(), "hintText");
    m_updateBrokerService = new QPushButton(tr("Update connection service…"));
    m_updateWorkerService = new QPushButton(tr("Update work service…"));
    m_brokerServiceHint->setObjectName(QStringLiteral("brokerServiceHint"));
    m_workerServiceHint->setObjectName(QStringLiteral("workerServiceHint"));
    m_removeBrokerService = new QPushButton(tr("Remove broker service…"));
    m_removeWorkerService = new QPushButton(tr("Remove worker service…"));
    const auto addServiceNotice = [&](QLabel *hint, QPushButton *update, QPushButton *remove) {
        connectionLayout->addWidget(hint);
        hint->hide();
        for (auto *button : {update, remove}) {
            button->setObjectName(QStringLiteral("secondaryButton"));
            connectionLayout->addWidget(button, 0, Qt::AlignLeft);
            m_actions.append(button);
            button->hide();
        }
    };
    addServiceNotice(m_brokerServiceHint, m_updateBrokerService, m_removeBrokerService);
    addServiceNotice(m_workerServiceHint, m_updateWorkerService, m_removeWorkerService);
    connect(m_removeBrokerService, &QPushButton::clicked, this, [this] { changeService("broker", false); });
    connect(m_removeWorkerService, &QPushButton::clicked, this, [this] { changeService("worker", false); });
    connect(m_updateBrokerService, &QPushButton::clicked, this, [this]() { replaceService("broker"); });
    connect(m_updateWorkerService, &QPushButton::clicked, this, [this]() { replaceService("worker"); });
    m_securityStatus = textLabel(tr("Checking remote access lock status…"), "hintText");
    m_securityStatus->setObjectName(QStringLiteral("remoteLockStatus"));
    m_securityStatus->setMaximumWidth(320);
    m_securityStatus->setSizePolicy(QSizePolicy::Maximum, QSizePolicy::Preferred);
    connectionHeading->addWidget(m_securityStatus);
    auto *inventoryCard = new QFrame;
    inventoryCard->setObjectName(QStringLiteral("machinesInventoryCard"));
    auto *inventoryLayout = new QVBoxLayout(inventoryCard);
    inventoryLayout->setContentsMargins(16, 16, 16, 16);
    inventoryLayout->setSpacing(10);
    auto *inventoryHeading = new QHBoxLayout;
    inventoryHeading->addWidget(textLabel(tr("Your machines"), "sectionTitle"));
    inventoryHeading->addStretch();
    inventoryLayout->addLayout(inventoryHeading);
    layout->addWidget(inventoryCard);
    m_overviewHint = textLabel(tr("Loading machines…"));

    m_review = new QPushButton;
    m_review->setObjectName(QStringLiteral("secondaryButton"));
    m_review->hide();
    connect(m_review, &QPushButton::clicked, this, [this]() {
        showPage(Pairing);
        setPairingStep(2);
    });
    inventoryHeading->addWidget(m_review);
    m_nodes = table({tr("Machine"), tr("Access"), tr("Details"), QString()});
    m_nodes->horizontalHeader()->setSectionResizeMode(3, QHeaderView::Fixed);
    m_nodes->setColumnWidth(3, 110);
    m_nodes->setToolTip(tr("Access shows pairing permission. Connection health is not checked here."));
    m_nodes->setObjectName(QStringLiteral("managedMachines"));
    dockpipe::ui::styleInventoryList(*m_nodes, dockpipe::ui::InventoryListStyle::Inset);
    m_nodes->horizontalHeader()->setMinimumSectionSize(110);
    m_nodes->horizontalHeader()->setSectionResizeMode(0, QHeaderView::Interactive);
    m_nodes->horizontalHeader()->setSectionResizeMode(1, QHeaderView::Interactive);
    m_nodes->setColumnWidth(0, 190);
    m_nodes->setColumnWidth(1, 160);
    auto *filters = new QHBoxLayout;
    m_machineSearch = new QLineEdit;
    m_machineSearch->setObjectName(QStringLiteral("machinesSearch"));
    m_machineSearch->setPlaceholderText(tr("Search machines…"));
    m_machineSearch->setAccessibleName(tr("Search machines"));
    m_machineSearch->setClearButtonEnabled(true);
    m_machineSearch->addAction(CanvasIcons::icon(CanvasIcons::Symbol::Search), QLineEdit::LeadingPosition);
    filters->addWidget(m_machineSearch, 1);
    m_accessFilter = new QComboBox;
    m_accessFilter->setObjectName(QStringLiteral("machinesAccessFilter"));
    m_accessFilter->setAccessibleName(tr("Filter machine access"));
    m_accessFilter->addItem(tr("All access states"), QString());
    m_accessFilter->addItem(tr("Paired"), QStringLiteral("paired"));
    m_accessFilter->addItem(tr("Invitations"), QStringLiteral("invited"));
    m_accessFilter->addItem(tr("Access removed"), QStringLiteral("revoked"));
    filters->addWidget(m_accessFilter);
    inventoryLayout->addLayout(filters);
    m_listResults = textLabel(tr("Refresh to load managed machines."), "hintText");
    m_listResults->setObjectName(QStringLiteral("machinesListResults"));
    inventoryLayout->addWidget(m_listResults);
    inventoryLayout->addWidget(m_nodes);
    m_machineSettingsPanel = new QWidget;
    m_machineSettingsPanel->setObjectName("machineSettingsPanel");
    auto *machineSettingsLayout = new QVBoxLayout(m_machineSettingsPanel);
    machineSettingsLayout->setContentsMargins(20, 20, 20, 20);
    machineSettingsLayout->setSpacing(16);
    m_selectedMachine = textLabel(tr("Select a machine to view its settings."), "machineSelectionCard");
    m_selectedMachine->setObjectName(QStringLiteral("machinesSelectedAccess"));
    m_selectedMachine->setTextInteractionFlags(Qt::TextSelectableByMouse);
    machineSettingsLayout->addWidget(m_selectedMachine);
    m_localSettings = new QPushButton(tr("Configure this computer…"));
    connect(m_localSettings, &QPushButton::clicked, this, [this]() { showPage(Setup); });
    machineSettingsLayout->addWidget(m_localSettings, 0, Qt::AlignLeft);
    m_localSettings->hide();
    m_machineSettingsError = textLabel(QString(), "hintText");
    m_machineSettingsError->setObjectName("machineSettingsError");
    machineSettingsLayout->addWidget(m_machineSettingsError);
    m_machineSettingsError->hide();
    connect(m_nodes, &QTableWidget::cellDoubleClicked, this, [this](int row, int) {
        if (m_nodes->item(row, 0))
            openMachineSettings(m_nodes->item(row, 0)->text());
    });
    connect(m_machineSearch, &QLineEdit::textChanged, this, &RemoteWidget::updateMachineList);
    connect(m_accessFilter, qOverload<int>(&QComboBox::currentIndexChanged), this, &RemoteWidget::updateMachineList);
    connect(m_nodes, &QTableWidget::itemSelectionChanged, this, &RemoteWidget::updateMachineList);
    auto *management = new QHBoxLayout;
    m_revoke = actionButton(tr("Remove access…"), management, "quietButton");
    m_actions.append(m_revoke);
    m_removeMachine = actionButton(tr("Remove machine…"), management, "quietButton");
    m_actions.append(m_removeMachine);
    connect(m_removeMachine, &QPushButton::clicked, this, [this]() {
        if (m_settingsNode.isEmpty() || m_settingsNode.startsWith('@'))
            return;
        const QString node = m_settingsNode;
        QString confirmation = tr("Remove %1 from your managed machines? Its saved enrollment and pairing records will be deleted and its credential will stop working. Job history is kept. To reconnect it later, pair it again.").arg(node);
        if (m_brokerServiceNeedsUpdate)
            confirmation += tr("\n\nThe broker service must be updated first. Continuing replaces its configuration with the current Dockpipe installation and restarts it. This replaces custom service settings and interrupts active remote work. Other machines' pairing and remote-access settings are preserved.");
        if (QMessageBox::question(this, tr("Remove machine"),
                confirmation,
                QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
            return;
        if (m_brokerServiceNeedsUpdate) {
            run({"service", "--role", "broker", "--replace"}, [this, node](bool ok, const QByteArray &) {
                if (ok) {
                    m_brokerServiceNeedsUpdate = false;
                    removeMachine(node);
                } else {
                    m_status->setText(tr("The broker service update failed. %1 has not been removed. See details below.").arg(node));
                    m_status->show();
                    m_detailsToggle->setChecked(true);
                    m_machineSettingsError->setText(m_status->text() + "\n" + m_output->toPlainText().right(2048));
                    m_machineSettingsError->show();
                }
            }, 35000);
        } else {
            removeMachine(node);
        }
    });
    management->addStretch();
    connect(m_nodes, &QTableWidget::itemSelectionChanged, this, &RemoteWidget::updateActions);
    connect(m_revoke, &QPushButton::clicked, this, [this]() {
        if (m_settingsNode.isEmpty() || m_settingsNode.startsWith('@'))
            return;
        const QString node = m_settingsNode;
        if (QMessageBox::question(this, tr("Remove machine access"),
                tr("Remove access for %1? Its credential will stop working. This does not undo work already executed.").arg(node),
                QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
            return;
        run({"revoke", "--id", node}, [this](bool ok, const QByteArray &) {
            if (ok) {
                refresh();
            } else {
                m_machineSettingsError->setText(tr("Could not remove access.\n%1").arg(m_output->toPlainText().right(2048)));
                m_machineSettingsError->show();
            }
        });
    });
    machineSettingsLayout->addLayout(management);
    machineSettingsLayout->addStretch();
    inventoryLayout->addWidget(m_overviewHint);
    auto *dependencies = new QPushButton(tr("Dependency update and recovery…"), this);
    dependencies->setObjectName(QStringLiteral("dependencyChangeNavigation"));
    connectionLayout->addWidget(dependencies, 0, Qt::AlignLeft);
    connect(dependencies, &QPushButton::clicked, this, [this]() {
        DependencyChangeDialog dialog(m_workdir, this);
        dialog.exec();
    });
    auto *setupActions = new QHBoxLayout;
    auto *setup = actionButton(tr("Set up remote access…"), setupActions, "quietButton");
    setup->setObjectName(QStringLiteral("remoteSetupNavigation"));
    setupActions->addStretch();
    connect(setup, &QPushButton::clicked, this, [this]() { showPage(Setup); });
    connectionLayout->addLayout(setupActions);
    layout->addWidget(connectionCard);
    connectionCard->hide();
    connect(m_connectionSettings, &QPushButton::toggled, connectionCard, [this](bool expanded) {
        m_connectionCard->setVisible(m_environmentFlow || expanded);
    });
    m_openProviderSetup = setup;
    return page;
}

QWidget *RemoteWidget::buildPairing()
{
    auto *page = new QWidget;
    page->setObjectName("addMachinePage");
    page->setMaximumWidth(720);
    auto *layout = pageLayout(page);
    auto *back = new QPushButton(tr("← Machines"));
    m_pairingBack = back;
    back->setObjectName("quietButton");
    connect(back, &QPushButton::clicked, this, &RemoteWidget::leaveManagementPage);
    layout->addWidget(back, 0, Qt::AlignLeft);
    m_pairingTitle = textLabel(tr("Add machine"), "machinesTitle");
    layout->addWidget(m_pairingTitle);
    m_pairingProgress = textLabel(QString(), "machineMetricCaption");
    m_pairingProgress->setObjectName("machinePairingProgress");
    layout->addWidget(m_pairingProgress);
    auto *card = new QFrame;
    card->setObjectName("machinePairingBody");
    auto *cardLayout = new QVBoxLayout(card);
    cardLayout->setContentsMargins(0, 8, 0, 0);
    m_pairingSteps = new QStackedWidget;
    m_pairingSteps->setObjectName("machinePairingSteps");
    cardLayout->addWidget(m_pairingSteps);
    layout->addWidget(card);

    auto *prepare = new QWidget;
    prepare->setObjectName("machinePairingStep");
    auto *prepareLayout = pageLayout(prepare);
    prepareLayout->addWidget(textLabel(tr("Add another computer"), "sectionTitle"));
    prepareLayout->addWidget(textLabel(tr("Connect a computer so it can receive workflows from here. Have Dockpipe open on that computer before you begin.")));
    m_windowHint = textLabel(tr("Start pairing accepts requests for 15 minutes. You still approve each computer before it gets access."), "hintText");
    prepareLayout->addWidget(m_windowHint);
    auto *startActions = new QHBoxLayout;
    m_startPairing = actionButton(tr("Start pairing"), startActions, "primaryButton");
    m_startPairing->setObjectName("machinePairingStart");
    m_actions.append(m_startPairing);
    startActions->addStretch();
    prepareLayout->addLayout(startActions);
    auto *connectHere = new QPushButton(tr("Connect this computer instead"));
    connectHere->setObjectName("quietButton");
    connect(connectHere, &QPushButton::clicked, this, [this]() { showPage(Connection); });
    prepareLayout->addWidget(connectHere, 0, Qt::AlignLeft);
    prepareLayout->addStretch();
    m_pairingSteps->addWidget(prepare);
    connect(m_startPairing, &QPushButton::clicked, this, [this]() {
        if (m_pairingEndpoint.isEmpty()) {
            showPage(Setup);
            return;
        }
        run({"pairing-open"}, [this](bool ok, const QByteArray &) {
            if (!ok)
                return;
            m_requestOutcome.clear();
            m_windowHint->setText(tr("Requests are accepted for 15 minutes. Each computer still needs your approval."));
            m_brokerAvailable = true;
            setPairingStep(1);
            m_pairingTimer->start();
            refreshPairings();
        });
    });

    auto *instructions = new QWidget;
    instructions->setObjectName("machinePairingStep");
    auto *instructionsLayout = pageLayout(instructions);
    instructionsLayout->addWidget(textLabel(tr("On the other computer"), "sectionTitle"));
    instructionsLayout->addWidget(textLabel(tr("In Dockpipe, open connection setup for that computer, select Connect this computer, then enter this address and request pairing.")));
    m_pairingAddress = textLabel(QString(), "machinesSelectedAccess");
    m_pairingAddress->setObjectName("machinePairingAddress");
    m_pairingAddress->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_pairingAddress->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    instructionsLayout->addWidget(m_pairingAddress);
    auto *copy = new QPushButton(tr("Copy address"));
    copy->setObjectName("machinePairingCopyAddress");
    connect(copy, &QPushButton::clicked, this, [this]() {
        if (!m_pairingEndpoint.isEmpty())
            QApplication::clipboard()->setText(m_pairingEndpoint);
    });
    instructionsLayout->addWidget(copy, 0, Qt::AlignLeft);
    m_pairingWaiting = textLabel(tr("Leave this screen open. A request will appear when the other computer is ready."), "hintText");
    instructionsLayout->addWidget(m_pairingWaiting);
    auto *waitingActions = machineActionRow();
    m_reviewPairing = actionButton(tr("Review request"), waitingActions, "primaryButton");
    m_reviewPairing->setObjectName("machinePairingReview");
    m_actions.append(m_reviewPairing);
    connect(m_reviewPairing, &QPushButton::clicked, this, [this]() { setPairingStep(2); });
    auto *checkAgain = actionButton(tr("Check again"), waitingActions, "quietButton");
    m_actions.append(checkAgain);
    connect(checkAgain, &QPushButton::clicked, this, &RemoteWidget::refreshPairings);
    auto *close = actionButton(tr("Stop pairing"), waitingActions, "quietButton");
    m_actions.append(close);
    waitingActions->addStretch();
    instructionsLayout->addLayout(waitingActions);
    connect(close, &QPushButton::clicked, this, [this]() {
        run({"pairing-close"}, [this](bool ok, const QByteArray &) {
            if (ok) {
                m_windowHint->setText(tr("Pairing stopped. Start again when you are ready to add a computer."));
                setPairingStep(0);
                refreshPairings();
            }
        });
    });
    instructionsLayout->addStretch();
    m_pairingSteps->addWidget(instructions);

    auto *review = new QWidget;
    review->setObjectName("machinePairingStep");
    auto *reviewLayout = pageLayout(review);
    reviewLayout->addWidget(textLabel(tr("Compare the verification code"), "sectionTitle"));
    m_pairingHint = textLabel(tr("Select the request and compare its code with the other computer. Approve only if they match."));
    reviewLayout->addWidget(m_pairingHint);
    reviewLayout->addWidget(textLabel(tr("Connect a physical FIDO2 security key to this computer before approving. If you have not registered a key, use Register pairing key in connection setup."), "hintText"));
    m_pairingKeyError = textLabel(tr("No accessible security key was detected. Plug in your registered key and try again. If it is already connected, check your device permissions."), "hintText");
    m_pairingKeyError->setObjectName(QStringLiteral("machinePairingKeyError"));
    m_pairingKeyError->hide();
    reviewLayout->addWidget(m_pairingKeyError);
    m_pairings = table({tr("Machine"), tr("Verification code"), tr("Expires")});
    m_pairings->setFixedHeight(150);
    m_pairings->setObjectName("pairingRequests");
    reviewLayout->addWidget(m_pairings);
    auto *decisions = machineActionRow();
    m_approve = actionButton(tr("Approve with security key"), decisions, "primaryButton");
    m_deny = actionButton(tr("Deny request"), decisions, "quietButton");
    decisions->addStretch();
    auto *refreshButton = actionButton(tr("Check for requests"), decisions, "quietButton");
    m_actions.append(m_approve);
    m_actions.append(m_deny);
    m_actions.append(refreshButton);
    connect(m_approve, &QPushButton::clicked, this, [this]() { decidePairing(true); });
    connect(m_deny, &QPushButton::clicked, this, [this]() { decidePairing(false); });
    connect(refreshButton, &QPushButton::clicked, this, &RemoteWidget::refreshPairings);
    connect(m_pairings, &QTableWidget::itemSelectionChanged, this, &RemoteWidget::updateActions);
    reviewLayout->addLayout(decisions);
    auto *instructionsButton = new QPushButton(tr("Back to connection instructions"));
    instructionsButton->setObjectName("quietButton");
    connect(instructionsButton, &QPushButton::clicked, this, [this]() { setPairingStep(1); });
    reviewLayout->addWidget(instructionsButton, 0, Qt::AlignLeft);
    reviewLayout->addStretch();
    m_pairingSteps->addWidget(review);

    auto *complete = new QWidget;
    complete->setObjectName("machinePairingStep");
    auto *completeLayout = pageLayout(complete);
    m_pairingSuccess = textLabel(QString(), "sectionTitle");
    completeLayout->addWidget(m_pairingSuccess);
    completeLayout->addWidget(textLabel(tr("Finish joining the network on the other computer. To receive workflows, open Already paired? Manage access there and choose Start receiving work.")));
    auto *done = new QPushButton(tr("Done"));
    done->setObjectName("primaryButton");
    connect(done, &QPushButton::clicked, this, &RemoteWidget::leaveManagementPage);
    completeLayout->addWidget(done, 0, Qt::AlignLeft);
    completeLayout->addStretch();
    m_pairingSteps->addWidget(complete);
    setPairingStep(0);
    return page;
}

void RemoteWidget::setPairingStep(int step)
{
    m_pairingSteps->setCurrentIndex(step);
    const QStringList progress{tr("1 of 3 · Prepare"), tr("2 of 3 · Connect"), tr("3 of 3 · Approve"), tr("Pairing complete")};
    m_pairingProgress->setText(progress.value(step));
    updatePairingStepHeight();
}

void RemoteWidget::updatePairingStepHeight()
{
    QWidget *content = m_pairingSteps->currentWidget();
    content->ensurePolished();
    const int contentWidth = m_managementDialog ? qBound(1, m_pairingSteps->width(), 620) : 460;
    int contentHeight = content->layout()->totalHeightForWidth(contentWidth);
    if (contentHeight < 0)
        contentHeight = content->sizeHint().height();
    m_pairingSteps->setFixedHeight(qMax(160, contentHeight));
}

QWidget *RemoteWidget::buildConnection()
{
    auto *page = new QWidget;
    auto *layout = pageLayout(page);
    auto *back = new QPushButton(tr("← Machines"));
    m_connectionBack = back;
    back->setAutoDefault(false);
    back->setObjectName(QStringLiteral("quietButton"));
    connect(back, &QPushButton::clicked, this, [this]() {
        if (m_connectionFromSetup)
            showPage(Setup);
        else
            leaveManagementPage();
    });
    layout->addWidget(back, 0, Qt::AlignLeft);
    m_connectionTitle = textLabel(tr("Connect to a network"), "sectionTitle");
    layout->addWidget(m_connectionTitle);
    layout->addWidget(textLabel(tr("Enter the address from the person who manages the network.")));
    auto *form = new QFormLayout;
    form->setSpacing(12);
    m_endpoint = new QLineEdit;
    m_endpoint->setObjectName(QStringLiteral("machinePairingEndpoint"));
    m_endpoint->setPlaceholderText(tr("https://your-network.example.com"));
    m_endpointError = textLabel(tr("Enter a valid remote address starting with https://."), "hintText");
    m_endpointError->setObjectName(QStringLiteral("machinePairingEndpointError"));
    m_endpointError->hide();
    m_name = new QLineEdit(QSysInfo::machineHostName().section('.', 0, 0));
    form->addRow(tr("Network address"), m_endpoint);
    form->addRow(m_endpointError);
    form->addRow(tr("Name for this computer"), m_name);
    layout->addLayout(form);
    for (const auto &message : {tr("A network owner approves this computer using a registered security key."),
             tr("After approval, open Settings → Security to sign in. The network’s access policy controls which machines and features you can use.")}) {
        auto *help = textLabel(message, "");
        help->setProperty("dockpipeText", QStringLiteral("supporting"));
        layout->addWidget(help);
    }
    m_connectionActionHost = new QWidget;
    auto *actionHostLayout = new QVBoxLayout(m_connectionActionHost);
    actionHostLayout->setContentsMargins(0, 0, 0, 0);
    m_connectionActions = new QWidget;
    auto *actions = new QHBoxLayout(m_connectionActions);
    actions->setContentsMargins(0, 0, 0, 0);
    m_request = actionButton(tr("Request pairing"), actions, "primaryButton");
    m_actions.append(m_request);
    actions->addStretch();
    actionHostLayout->addWidget(m_connectionActions);
    layout->addWidget(m_connectionActionHost);
    connect(m_endpoint, &QLineEdit::textChanged, this, &RemoteWidget::updateActions);
    connect(m_name, &QLineEdit::textChanged, this, &RemoteWidget::updateActions);
    connect(m_request, &QPushButton::clicked, this, [this]() {
        m_connectionDone->hide();
        m_pairingCode->clear();
        m_pairingCode->hide();
        run({"pair", "--endpoint", m_endpoint->text().trimmed(), "--node", m_name->text().trimmed()},
            [this](bool ok, const QByteArray &) {
                m_pairingCode->hide();
                if (!ok)
                    return;
                m_status->setText(tr("Connected to the network. Open Settings → Security to set up scoped access and sign in. To receive workflows, open Already paired? Manage access and choose Start receiving work."));
                m_status->show();
                m_connectionDone->show();
            }, 16 * 60 * 1000);
        m_status->setText(tr("Waiting for approval. Compare the code below on the managing computer."));
    });
    m_pairingCode = textLabel(QString(), "pairingCode");
    m_pairingCode->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_pairingCode->setStyleSheet(QStringLiteral("font-size: 26px; font-weight: 600; padding: 12px 0;"));
    m_pairingCode->hide();
    layout->addWidget(m_pairingCode);
    m_workerServiceRecovery = new QPushButton(tr("Already paired? Manage access"));
    m_workerServiceRecovery->setObjectName("machineConnectionRecovery");
    m_workerServiceRecovery->setCheckable(true);
    m_workerServiceRecovery->setAutoDefault(false);
    layout->addWidget(m_workerServiceRecovery, 0, Qt::AlignLeft);
    auto *recovery = new QWidget;
    auto *recoveryLayout = pageLayout(recovery);
    recoveryLayout->addWidget(textLabel(tr("Restart receiving workflows without pairing again. Keep this computer awake while work runs."), "hintText"));
    auto *serviceActions = machineActionRow();
    auto *start = actionButton(tr("Start receiving work"), serviceActions);
    m_actions.append(start);
    auto *terminal = actionButton(tr("Enable Terminal"), serviceActions);
    terminal->setObjectName("machineConnectionEnableTerminal");
    m_actions.append(terminal);
    serviceActions->addStretch();
    connect(start, &QPushButton::clicked, this, [this] {
        const QString warning = secondRoleWarning(false);
        if (!warning.isEmpty() && QMessageBox::question(this, tr("Start receiving work"),
                tr("Install and start the worker service?") + warning,
                QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
            return;

        startWorkerService();
    });
    connect(terminal, &QPushButton::clicked, this, [this] {
        const auto answer = QMessageBox::question(this, tr("Enable Terminal"),
            tr("Allow the managing computer to open a shell with your account's permissions, starting in your home folder? "
               "Dockpipe will start or restart the background worker.") + secondRoleWarning(false),
            QMessageBox::Yes | QMessageBox::No, QMessageBox::No);
        if (answer == QMessageBox::Yes)
            enableHomeTerminal(false);
    });
    recoveryLayout->addLayout(serviceActions);
    layout->addWidget(recovery);
    recovery->hide();
    connect(m_workerServiceRecovery, &QPushButton::toggled, recovery, &QWidget::setVisible);
#ifdef Q_OS_WIN
    m_windowsAdministratorInput = new QPushButton(tr("Set up administrator input…"));
    m_windowsAdministratorInput->setObjectName(QStringLiteral("windowsAdministratorInputSetup"));
    m_windowsAdministratorInput->setToolTip(tr("Authorize the Windows component for administrator input in Remote Desktop."));
    m_actions.append(m_windowsAdministratorInput);
    layout->addWidget(m_windowsAdministratorInput, 0, Qt::AlignLeft);
    m_windowsAdministratorInput->hide();
    connect(m_windowsAdministratorInput, &QPushButton::clicked, this, [this] {
        const QString helper = installedWindowsInputHelper();
        if (helper.isEmpty()) {
            m_status->setText(tr("Install and start the Dockpipe Desktop Input component in Windows first."));
        } else if (!QProcess::startDetached(helper, {QStringLiteral("--authorize-console")})) {
            m_status->setText(tr("Windows could not start administrator input approval."));
        } else {
            m_status->setText(tr("Complete the administrator input approval on this Windows desktop."));
        }
        m_status->show();
    });
#endif
    m_connectionDone = new QPushButton(tr("Done"));
    m_connectionDone->setObjectName(QStringLiteral("connectionSetupDone"));
    connect(m_connectionDone, &QPushButton::clicked, this, &RemoteWidget::leaveManagementPage);
    layout->addWidget(m_connectionDone, 0, Qt::AlignLeft);
    m_connectionDone->hide();
    return page;
}

bool RemoteWidget::showServiceRegistrations(const QJsonObject &info)
{
    while (auto *item = m_serviceRegistrations->takeAt(0)) {
        auto *widget = item->widget();
        if (auto *button = qobject_cast<QPushButton *>(widget))
            m_actions.removeAll(button);

        widget->hide();
        widget->deleteLater();
        delete item;
    }

    m_hasBrokerRegistration = m_brokerInstalled;
    m_hasWorkerRegistration = m_workerInstalled;
    bool needsAttention = false;
    const auto services = info.value("services").toArray();
    if (!services.isEmpty())
        m_serviceRegistrations->addWidget(textLabel(tr("Local services"), "sectionTitle"));

    QSet<QString> tunnelDirectories;
    for (const auto &entry : services) {
        const auto service = entry.toObject();
        const QString role = service.value("role").toString();
        if (role != "broker" && role != "worker")
            continue;

        const bool broker = role == "broker";
        if (broker)
            m_hasBrokerRegistration = true;
        else
            m_hasWorkerRegistration = true;

        const QString name = service.value("name").toString();
        const QString directory = service.value("state_directory").toString();
        const QString status = service.value("status").toString("unknown");
        const QString state = service.value("state").toString("unavailable");
        if (state != "current" || (status != "running" && status != "disabled"))
            needsAttention = true;

        QStringList lines;
        lines << tr("%1 · %2 · %3").arg(broker ? tr("Broker") : tr("Worker"), status, state);
        lines << tr("Registration: %1 (%2)").arg(name, service.value("manager").toString());
        lines << tr("Endpoint: %1").arg(service.value("endpoint").toString(tr("Unavailable")));
        lines << tr("State directory: %1").arg(directory);
        const QString detail = service.value("detail").toString();
        if (!detail.isEmpty())
            lines << detail;

        auto *summary = textLabel(lines.join(QLatin1Char('\n')), "serviceRegistration");
        summary->setTextFormat(Qt::PlainText);
        summary->setTextInteractionFlags(Qt::TextSelectableByMouse);
        m_serviceRegistrations->addWidget(summary);
        if (broker && !directory.isEmpty() && !tunnelDirectories.contains(directory)) {
            tunnelDirectories.insert(directory);
            m_serviceRegistrations->addWidget(new BrokerTunnelPanel(directory, service.value("endpoint").toString(), m_command));
        }

        if (name.isEmpty() || directory.isEmpty() || service.value("manager").toString().isEmpty())
            continue;

        const auto addAction = [&](const QString &title, bool enable) {
            auto *button = new QPushButton(title);
            button->setObjectName(enable ? "enableRegistration" : "removeRegistration");
            button->setAccessibleName(tr("%1 %2").arg(title, name));
            button->setEnabled(!m_command.busy());
            m_serviceRegistrations->addWidget(button, 0, Qt::AlignLeft);
            m_actions.append(button);
            connect(button, &QPushButton::clicked, this, [this, role, service, enable] {
                changeService(role, enable, service);
            });
        };
        if (service.value("can_enable").toBool())
            addAction(broker ? tr("Enable broker…") : tr("Enable worker…"), true);
        if (service.value("can_remove").toBool())
            addAction(broker ? tr("Remove broker…") : tr("Remove worker…"), false);
    }

    const auto warnings = info.value("service_warnings").toArray();
    for (const auto &warning : warnings)
        m_serviceRegistrations->addWidget(textLabel(warning.toString(), "hintText"));

    return needsAttention || !warnings.isEmpty();
}

void RemoteWidget::updateServiceNotices(const QJsonObject &info)
{
    const auto brokerService = info.value("broker").toObject().value("service").toObject();
    const QString brokerState = brokerService.value("state").toString();
    const auto worker = info.value("worker").toObject();
    const auto workerService = worker.value("service").toObject();
#ifdef Q_OS_WIN
    m_windowsAdministratorInput->setVisible(!worker.value("node").toString().isEmpty());
#endif
    const QString workerState = workerService.value("state").toString();
    const bool windowsBootWorker = workerService.value("manager").toString() == "windows-service";
    const bool bootWorkerRunning = workerState == "current" && workerService.value("status").toString() == "running";
    m_brokerPending = brokerService.value("pending").toBool();
    m_workerPending = workerService.value("pending").toBool();
    m_brokerInstalled = brokerState == "current" || brokerState == "update-required";
    m_workerInstalled = workerState == "current" || workerState == "update-required";
    const bool hasInventory = info.value("services").isArray() || info.contains("service_warnings");
    const bool inventoryNeedsAttention = showServiceRegistrations(info);
    m_removeBrokerService->setVisible(!hasInventory && m_brokerInstalled);
    m_removeWorkerService->setVisible(!hasInventory && m_workerInstalled && !windowsBootWorker);

    m_brokerServiceNeedsUpdate = brokerState == "update-required" && brokerService.value("status").toString() != "disabled";
    const bool serviceNeedsAttention = m_brokerPending || m_workerPending || inventoryNeedsAttention || m_brokerServiceNeedsUpdate || workerState == "update-required"
        || (windowsBootWorker && !bootWorkerRunning);
    m_connectionSettings->setText(serviceNeedsAttention
        ? tr("Connection settings · Service needs attention") : tr("Connection settings"));

    const auto update = [](const QString &state, bool pending, bool managesConnections, QLabel *hint, QPushButton *button) {
        if (pending && state != "unavailable") {
            hint->setText(tr("Service activation is incomplete. Retry to finish the installation."));
            button->setText(managesConnections ? tr("Retry broker activation…") : tr("Retry worker activation…"));
            hint->show();
            button->show();
            return;
        }

        const bool needsUpdate = state == "update-required";
        const bool missing = state == "missing";
        const bool unavailable = state == "unavailable";

        if (needsUpdate) {
            hint->setText(managesConnections ? tr("The service that manages connections needs an update.")
                                            : tr("The service that receives work needs an update."));
        } else if (missing) {
            hint->setText(managesConnections ? tr("Broker settings saved. The connection service is not installed.")
                                            : tr("Worker settings saved. The work service is not installed."));
        } else if (unavailable) {
            hint->setText(managesConnections ? tr("Dockpipe couldn't check the connection service.")
                                            : tr("Dockpipe couldn't check the work service."));
        } else {
            hint->clear();
        }

        if (missing)
            button->setText(managesConnections ? tr("Install broker service…") : tr("Install worker service…"));
        else
            button->setText(managesConnections ? tr("Update connection service…") : tr("Update work service…"));

        hint->setVisible(needsUpdate || missing || unavailable);
        button->setVisible(needsUpdate || missing);
    };
    update(brokerState, m_brokerPending, true, m_brokerServiceHint, m_updateBrokerService);
    if (hasInventory && brokerService.value("status").toString() == "disabled") {
        m_updateBrokerService->hide();
        m_brokerServiceHint->hide();
    }

    if (windowsBootWorker) {
        m_workerServiceHint->setText(bootWorkerRunning ? tr("The Windows work service is running.")
            : tr("Check the Dockpipe Worker in Windows Services."));
        m_workerServiceHint->show();
        m_updateWorkerService->hide();
        m_workerServiceRecovery->setChecked(false);
    } else {
        update(workerState, m_workerPending, false, m_workerServiceHint, m_updateWorkerService);
    }
    const bool disabledWorker = hasInventory && workerService.value("status").toString() == "disabled";
    if (disabledWorker) {
        m_workerServiceRecovery->setChecked(false);
        m_updateWorkerService->hide();
        m_workerServiceHint->hide();
    }
    m_workerServiceRecovery->setVisible(!windowsBootWorker && !disabledWorker);
}

void RemoteWidget::updateWorkerServiceOnStartup(const QJsonObject &service)
{
    if (m_checkedWorkerUpdate)
        return;

    m_checkedWorkerUpdate = true;
    if (service.value("status").toString() == "disabled"
        || service.value("state").toString() != "update-required"
        || service.value("manager").toString() == "windows-service") {
        return;
    }

    QString error;
    const auto program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        emit serviceProblemChanged(QStringLiteral("worker"), error);
        return;
    }

    connect(&m_workerUpdateCommand, &RemoteCommand::output, this, [this](const QString &text) {
        m_workerUpdateOutput = (m_workerUpdateOutput + text).right(4096);
    });
    m_workerUpdateCommand.run(program, {"remote", "service", "--role", "worker", "--update", "--auth", "never"},
        [this](bool ok, const QByteArray &) {
            if (!ok) {
                const auto details = m_workerUpdateOutput.trimmed();
                emit serviceProblemChanged(QStringLiteral("worker"),
                    details.isEmpty() ? tr("The work service could not be updated.") : details);
                return;
            }

            emit serviceProblemChanged(QStringLiteral("worker"), {});
            m_workerServiceRefreshPending = true;
            if (!m_command.busy())
                refresh();
        }, 45000);
}

void RemoteWidget::removeMachine(const QString &node)
{
    run({"remove", "--id", node}, [this, node](bool ok, const QByteArray &) {
        if (ok) {
            m_machineSettingsDialog->accept();
            m_settingsNode.clear();
            m_machineSettingsError->hide();
            refresh();
        } else {
            m_status->setText(tr("Could not remove %1. Its entry is unchanged. See details below.").arg(node));
            m_status->show();
            m_detailsToggle->setChecked(true);
            m_machineSettingsError->setText(m_status->text() + "\n" + m_output->toPlainText().right(2048));
            m_machineSettingsError->show();
        }
    });
}

void RemoteWidget::changeService(const QString &role, bool enable, const QJsonObject &registration)
{
    const bool broker = role == "broker";
    if (m_command.busy() || (!broker && m_workerUpdateCommand.busy()))
        return;

    QStringList command{"service", "--role", role};
    QString notice;
    if (!registration.isEmpty()) {
        const QString name = registration.value("name").toString();
        const QString directory = registration.value("state_directory").toString();
        const QString manager = registration.value("manager").toString();
        command << "--state" << directory << "--registration" << name << "--manager" << manager;
        notice = tr("Registration: %1 (%2)\nEndpoint: %3\nState directory: %4\n\n")
            .arg(name, manager, registration.value("endpoint").toString(), directory);
    }

    QString title;
    if (enable) {
        title = broker ? tr("Enable broker service") : tr("Enable worker service");
        notice += broker ? tr("Enable and start this broker to manage connections?")
                         : tr("Enable and start this worker to accept remote work?");
        if ((broker && m_hasWorkerRegistration) || (!broker && m_hasBrokerRegistration))
            notice += tr("\n\nThis computer has both broker and worker registrations.");
        command << "--enable";
    } else {
        title = broker ? tr("Remove broker service") : tr("Remove worker service");
        notice += broker
            ? tr("Stop and remove this broker service? Machines using this broker may lose their connection.")
            : tr("Stop and remove this worker service? Active work may be interrupted and this worker will stop accepting jobs.");
        notice += tr("\n\nDockpipe keeps pairing and remote settings for reinstall. Other registrations are unchanged.");
        command << "--uninstall";
    }

    QMessageBox confirmation(QMessageBox::Question, title, notice, QMessageBox::Yes | QMessageBox::No, this);
    confirmation.setTextFormat(Qt::PlainText);
    confirmation.setDefaultButton(QMessageBox::No);
    if (confirmation.exec() != QMessageBox::Yes)
        return;

    run(command, [this, enable](bool ok, const QByteArray &output) {
        if (enable && !ok)
            m_serviceDiagnostic = (m_output->toPlainText() + QString::fromUtf8(output)).trimmed().right(4096);
        // Even a failed uninstall may already have stopped or removed the job.
        refresh();
    }, 45000);
}

QString RemoteWidget::secondRoleWarning(bool addingBroker) const
{
    if (addingBroker && m_hasWorkerRegistration && !m_brokerInstalled)
        return tr("\n\nThis computer already has a worker service. Installing a broker will give it both roles.");

    if (!addingBroker && m_hasBrokerRegistration && !m_workerInstalled)
        return tr("\n\nThis computer already has a broker service. Installing a worker will give it both roles.");

    return {};
}

void RemoteWidget::replaceService(const QString &role)
{
    const bool managesConnections = role == "broker";
    if (!managesConnections && m_workerUpdateCommand.busy())
        return;

    const QString title = managesConnections ? m_updateBrokerService->text() : m_updateWorkerService->text();
    const bool installed = managesConnections ? m_brokerInstalled : m_workerInstalled;
    const QString notice = installed
        ? tr("Replace this background service's configuration with the current Dockpipe installation and restart it? "
             "This replaces custom service settings and interrupts active remote work. Pairing and remote-access settings are preserved.")
        : tr("Install and start this service on this computer using the saved settings?") + secondRoleWarning(managesConnections);
    if (QMessageBox::question(this, title, notice,
            QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
        return;
    QStringList command{"service", "--role", role};
    if (installed || (managesConnections ? m_brokerPending : m_workerPending))
        command << "--replace";

    run(command, [this, managesConnections](bool ok, const QByteArray &output) {
        if (ok) {
            refresh();
            return;
        }

        // A failed activation may already have written a pending marker.
        // Refresh just the inventory so no automatic update retries the mutation.
        m_serviceDiagnostic = (m_output->toPlainText() + QString::fromUtf8(output)).trimmed().right(4096);
        run({"info", "--services"}, [this, managesConnections](bool loaded, const QByteArray &snapshot) {
            const auto document = QJsonDocument::fromJson(snapshot);
            if (loaded && document.isObject())
                updateServiceNotices(document.object());

            m_status->setText(managesConnections
                ? tr("The connection service change did not finish. Your pairing is preserved. See details before trying again.")
                : tr("The work service change did not finish. Your pairing is preserved. See details before trying again."));
            m_status->show();
        }, 30000);
    }, 45000);
}

void RemoteWidget::startWorkerService(bool terminalSetupFailed)
{
    m_connectionDone->hide();
    run({"service", "--role", "worker"}, [this, terminalSetupFailed](bool ok, const QByteArray &) {
        m_status->setText(ok
            ? tr("Work service startup requested. On the computer that manages connections, look for this computer under Run on.")
            : tr("Could not start the work service. Your pairing is preserved. See details, then choose Start receiving work to retry."));
        if (ok && terminalSetupFailed)
            m_status->setText(tr("Work service startup requested. Terminal setup failed. Use Manage access to retry."));
        if (ok && m_environmentFlow)
            m_connectionDone->show();

    });
    m_status->setText(tr("Starting the background worker service…"));
}

void RemoteWidget::enableHomeTerminal(bool pairingCompleted)
{
    run({"features-config", "--terminal-home"}, [this, pairingCompleted](bool ok, const QByteArray &) {
        if (!ok) {
            if (pairingCompleted) {
                startWorkerService(true);
                return;
            }
            m_status->setText(tr("Dockpipe could not enable Terminal. See details in Connection setup."));
            m_detailsToggle->setChecked(true);
            return;
        }
        if (pairingCompleted) {
            startWorkerService();
            return;
        }

        run({"service", "--role", "worker", "--replace"}, [this](bool started, const QByteArray &) {
            m_status->setText(started ? tr("Terminal access enabled. Refresh Terminal on the managing computer.")
                                      : tr("Terminal access is saved. Start the worker service to bring it online."));
            if (started && m_environmentFlow)
                m_connectionDone->show();
        }, 35000);
        m_status->setText(tr("Restarting the background worker…"));
    });
    m_status->setText(tr("Enabling Terminal access…"));
}

QWidget *RemoteWidget::buildSetup()
{
    auto *page = new QWidget;
    auto *layout = pageLayout(page);
    auto *back = new QPushButton(tr("← Machines"));
    m_setupBack = back;
    back->setObjectName(QStringLiteral("quietButton"));
    connect(back, &QPushButton::clicked, this, &RemoteWidget::leaveManagementPage);
    layout->addWidget(back, 0, Qt::AlignLeft);
    auto *connectionHost = new QWidget;
    m_setupConnectionLayout = pageLayout(connectionHost);
    connectionHost->hide();
    layout->addWidget(textLabel(tr("Network settings"), "sectionTitle"));
    auto *connectComputer = new QPushButton(tr("Connect to a network…"));
    connectComputer->setObjectName(QStringLiteral("primaryButton"));
    connect(connectComputer, &QPushButton::clicked, this, [this]() { showPage(Connection); });
    layout->addWidget(connectComputer, 0, Qt::AlignLeft);
    layout->addWidget(textLabel(tr("Use the address of an existing Dockpipe network."), "hintText"));
    layout->addWidget(textLabel(tr("Dockpipe Cloud networks are planned."), "hintText"));

    m_hostedSetupToggle = new QPushButton(tr("Connect to a hosted network"));
    m_hostedSetupToggle->setObjectName(QStringLiteral("hostedBrokerSetup"));
    m_hostedSetupToggle->setCheckable(true);
    layout->addWidget(m_hostedSetupToggle, 0, Qt::AlignLeft);
    auto *hostedSetup = new QWidget;
    m_hostedSetupLayout = pageLayout(hostedSetup);
    layout->addWidget(hostedSetup);

    m_advancedSetupToggle = new QPushButton(tr("Advanced"));
    m_advancedSetupToggle->setObjectName(QStringLiteral("advancedBrokerSetup"));
    m_advancedSetupToggle->setAccessibleDescription(tr("Create a network on this computer or manage its pairing keys."));
    m_advancedSetupToggle->setCheckable(true);
    layout->addWidget(m_advancedSetupToggle, 0, Qt::AlignLeft);
    m_advancedSetup = new QWidget;
    m_advancedSetupLayout = pageLayout(m_advancedSetup);
    layout->addWidget(m_advancedSetup);

    m_providerSetup = new QWidget;
    auto *providerLayout = pageLayout(m_providerSetup);
    m_hostedSetupLayout->addWidget(m_providerSetup);
    auto *form = new QFormLayout;
    form->setSpacing(12);
    m_resolver = new QComboBox;
    m_resolver->setObjectName(QStringLiteral("remoteResolver"));
    m_resolver->setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
    m_hostname = new QLineEdit;
    m_hostname->setObjectName(QStringLiteral("remoteHostname"));
    m_hostname->setPlaceholderText(tr("remote.example.com"));
    m_hostnameLabel = textLabel(tr("Public hostname (if required)"));
    form->addRow(tr("Provider"), m_resolver);
    form->addRow(m_hostnameLabel, m_hostname);
    providerLayout->addLayout(form);
    m_setup = new QPushButton(tr("Set up remote access…"));
    m_setup->setObjectName(QStringLiteral("primaryButton"));
    providerLayout->addWidget(m_setup, 0, Qt::AlignLeft);
    m_installProvider = new QPushButton(tr("Install provider…"));
    m_installProvider->setObjectName(QStringLiteral("installRemoteProvider"));
    connect(m_installProvider, &QPushButton::clicked, this, [this]() {
        if (m_setupProviderMode == ProviderSetupMode::Hosted)
            emit installProviderRequested(QStringLiteral("remote.broker"));
        else if (m_setupProviderMode == ProviderSetupMode::Local)
            emit installProviderRequested(QStringLiteral("remote.edge"));
    });
    providerLayout->addWidget(m_installProvider, 0, Qt::AlignLeft);
    m_setupHint = textLabel(QString());
    m_setupHint->setObjectName(QStringLiteral("remoteSetupHint"));
    providerLayout->addWidget(m_setupHint);
    auto *check = new QPushButton(tr("Check connection"));
    check->setObjectName(QStringLiteral("checkRemoteConnection"));
    m_actions.append(check);
    connect(check, &QPushButton::clicked, this, &RemoteWidget::refresh);
    layout->addWidget(check, 0, Qt::AlignLeft);
    layout->addWidget(connectionHost);
    connect(m_hostedSetupToggle, &QPushButton::clicked, this, [this](bool expanded) {
        setSetupProviderMode(expanded ? ProviderSetupMode::Hosted : ProviderSetupMode::Choices);
    });
    connect(m_advancedSetupToggle, &QPushButton::clicked, this, [this](bool expanded) {
        setSetupProviderMode(expanded ? ProviderSetupMode::Local : ProviderSetupMode::Choices);
    });
    connect(m_resolver, QOverload<int>::of(&QComboBox::currentIndexChanged), this, [this]() {
        m_preferredResolver = m_resolver->currentData().toString();
        updateSetup();
    });
    connect(m_hostname, &QLineEdit::textChanged, this, &RemoteWidget::updateSetup);
    connect(m_setup, &QPushButton::clicked, this, [this]() {
        if (m_setupProviderMode == ProviderSetupMode::Choices || m_resolver->currentIndex() < 0)
            return;

        const QString provider = m_resolver->currentData().toString();
        const bool hosted = m_setupProviderMode == ProviderSetupMode::Hosted;
        const QString notice = hosted
            ? tr("Sign in using %1? Its package may install dependencies and open browser authentication. Your broker will be hosted by the provider.").arg(provider)
            : tr("Set up %1 using %2? This may install dependencies, create a public tunnel and DNS record, and start a broker user service.")
                  .arg(m_hostname->text().trimmed(), provider) + secondRoleWarning(true);
        if (QMessageBox::question(this, tr("Set up remote access"), notice,
                QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
            return;
        QStringList arguments{"remote", "setup", "--resolver", provider};
        if (!hosted)
            arguments << "--hostname" << m_hostname->text().trimmed();
        if (!m_workdir.isEmpty())
            arguments << "--workdir" << m_workdir;
        QString error;
        m_status->show();
        if (openSetupTerminal(DockpipeChoices::preferredDockpipeBinary(m_workdir), arguments, &error)) {
            m_status->setText(tr("Continue setup in the terminal. When it finishes, choose Check connection."));
        } else {
            m_status->setText(error);
        }
    });
    m_advancedSetupLayout->addWidget(textLabel(tr("Pairing security keys"), "sectionTitle"));
    m_advancedSetupLayout->addWidget(textLabel(tr("Register a physical security key before approving machines. Stop the broker before registering. For the first key, choose a trusted manufacturer attestation-root PEM file; Dockpipe does not download or select trust roots for you."), "hintText"));
    auto *registerKey = new QPushButton(tr("Register pairing key…"), page);
    registerKey->setObjectName(QStringLiteral("registerPairingKey"));
    auto *registrationChoices = new QMenu(registerKey);
    auto *firstKey = registrationChoices->addAction(tr("Register first pairing key…"));
    auto *spareKey = registrationChoices->addAction(tr("Add spare pairing key…"));
    registerKey->setMenu(registrationChoices);
    m_actions.append(registerKey);
    m_advancedSetupLayout->addWidget(registerKey, 0, Qt::AlignLeft);
    const auto registerPairingKey = [this](bool first) {
        QStringList arguments{"security-key-register", "--interaction", "gui"};
        if (first) {
            const QString roots = QFileDialog::getOpenFileName(this,
                tr("Choose trusted manufacturer attestation roots"), QString(),
                tr("PEM certificates (*.pem);;All files (*)"));
            if (roots.isEmpty())
                return;
            arguments << "--attestation-roots" << roots;
        }
        run(arguments, [this](bool ok, const QByteArray &) {
            m_status->setText(ok ? tr("Pairing security key registered.")
                : tr("Security-key registration did not complete. Check details before retrying."));
            m_status->show();
        }, 240000);
    };
    connect(firstKey, &QAction::triggered, this, [registerPairingKey]() { registerPairingKey(true); });
    connect(spareKey, &QAction::triggered, this, [registerPairingKey]() { registerPairingKey(false); });
    setSetupProviderMode(ProviderSetupMode::Choices);
    return page;
}

void RemoteWidget::openPairingOrConnectionSetup()
{
    showPage(m_pairingEndpoint.isEmpty() ? Setup : Pairing);
}

void RemoteWidget::beginEnvironmentPairing()
{
    beginEnvironmentFlow(m_pairingEndpoint.isEmpty() ? Setup : Pairing);
}

void RemoteWidget::setPairingNotificationsEnabled(bool enabled)
{
    if (m_pairingNotificationsEnabled == enabled)
        return;
    m_pairingNotificationsEnabled = enabled;
    updatePairingNotificationPolling();
}

void RemoteWidget::openPairingReview(const QString &code)
{
    if (code.isEmpty() || !m_pairingNotificationsEnabled || !m_localPairingOwner || m_command.busy())
        return;

    m_requestedPairingCode = code;
    if (m_environmentFlow)
        showPage(Pairing);
    else
        beginEnvironmentFlow(Pairing);
}

void RemoteWidget::updatePairingNotificationPolling()
{
    if (m_pairingNotificationsEnabled && m_localPairingOwner) {
        if (!m_pairingNoticeTimer->isActive()) {
            m_pairingNoticeTimer->start();
            QTimer::singleShot(0, this, &RemoteWidget::pollPairingNotifications);
        }
        return;
    }

    m_pairingNoticeTimer->stop();
    ++m_pairingNoticeGeneration;
    m_pairingNoticeCommand.cancel();
    m_requestedPairingCode.clear();
    emit pendingPairingsChanged({});
    emit pairingPollProblemChanged({});
}

void RemoteWidget::pollPairingNotifications()
{
    if (!m_pairingNotificationsEnabled || !m_localPairingOwner || m_pairingNoticeCommand.busy()
        || m_command.busy() || m_pairingTimer->isActive())
        return;

    QString error;
    const auto program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        emit pairingPollProblemChanged(error);
        return;
    }

    m_pairingNoticeCommand.run(program, {"remote", "pairings", "--auth", "never"},
        [this, generation = m_pairingNoticeGeneration](bool ok, const QByteArray &output) {
            if (generation != m_pairingNoticeGeneration || !m_pairingNotificationsEnabled || !m_localPairingOwner)
                return;

            const auto requests = QJsonDocument::fromJson(output);
            if (!ok || !requests.isArray()) {
                emit pairingPollProblemChanged(tr("Couldn't check requests. Use Check for requests to retry."));
                return;
            }

            emit pairingPollProblemChanged({});
            emit pendingPairingsChanged(requests.array());
        }, 5000);
}

void RemoteWidget::beginEnvironmentConnectionSetup()
{
    beginEnvironmentFlow(Setup);
}

void RemoteWidget::beginEnvironmentNetworkJoin()
{
    beginEnvironmentFlow(Connection);
}

void RemoteWidget::beginEnvironmentHostedNetworkJoin()
{
    beginEnvironmentFlow(Setup);
    setSetupProviderMode(ProviderSetupMode::Hosted);
}

void RemoteWidget::beginEnvironmentNetworkCreation()
{
    beginEnvironmentFlow(Setup);
    setSetupProviderMode(ProviderSetupMode::Local);
}

void RemoteWidget::openBrokerBackup()
{
    QString error;
    const QString program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        QMessageBox::warning(window(), tr("Broker backup"), error);
        return;
    }

    auto *dialog = new dockpipe::ui::ResponsiveDialog(window());
    dialog->setObjectName(QStringLiteral("brokerBackupDialog"));
    dialog->setWindowTitle(tr("Back up this broker"));
    dialog->setAttribute(Qt::WA_DeleteOnClose);
    auto *layout = new QVBoxLayout(dialog);
    auto *description = new QLabel(tr("Stop the local broker before creating a backup. Keep the passphrase somewhere safe. "
                                      "You’ll need it to restore the backup."));
    description->setWordWrap(true);
    layout->addWidget(description);

    auto *form = new QFormLayout;
    auto *passphrase = new QLineEdit;
    passphrase->setEchoMode(QLineEdit::Password);
    auto *confirmation = new QLineEdit;
    confirmation->setEchoMode(QLineEdit::Password);
    form->addRow(tr("Passphrase"), passphrase);
    form->addRow(tr("Confirm passphrase"), confirmation);
    layout->addLayout(form);
    auto *feedback = new QLabel(tr("Use at least 12 characters."));
    feedback->setTextFormat(Qt::PlainText);
    feedback->setWordWrap(true);
    layout->addWidget(feedback);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel, dialog);
    auto *save = buttons->addButton(tr("Save backup…"), QDialogButtonBox::ActionRole);
    save->setObjectName(QStringLiteral("saveBrokerBackup"));
    layout->addWidget(buttons);
    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);

    auto *command = new RemoteCommand(dialog);
    auto diagnostics = std::make_shared<QString>();
    const auto updateSave = [command, passphrase, confirmation, save] {
        const auto text = passphrase->text();
        save->setEnabled(!command->busy() && text.toUcs4().size() >= 12 && text.toUtf8().size() <= 1024
                         && text == confirmation->text());
    };
    connect(passphrase, &QLineEdit::textChanged, dialog, updateSave);
    connect(confirmation, &QLineEdit::textChanged, dialog, updateSave);
    connect(command, &RemoteCommand::busyChanged, dialog, updateSave);
    connect(command, &RemoteCommand::output, dialog, [diagnostics](const QString &text) {
        if (diagnostics->size() < 4096)
            diagnostics->append(text.left(4096 - diagnostics->size()));
    });
    connect(dialog, &QDialog::rejected, command, &RemoteCommand::cancel);
    updateSave();

    connect(save, &QPushButton::clicked, dialog, [=] {
        const auto path = QFileDialog::getSaveFileName(dialog, tr("Save encrypted broker backup"),
            QDir(QStandardPaths::writableLocation(QStandardPaths::DocumentsLocation)).filePath(
                QStringLiteral("dockpipe-broker.dpbak")),
            tr("Dockpipe broker backup (*.dpbak)"), nullptr, QFileDialog::DontConfirmOverwrite);
        if (path.isEmpty())
            return;

        auto input = passphrase->text().toUtf8() + '\n';
        passphrase->clear();
        confirmation->clear();
        feedback->setText(tr("Creating encrypted backup…"));
        passphrase->setEnabled(false);
        confirmation->setEnabled(false);
        diagnostics->clear();
        command->run(program, {QStringLiteral("remote"), QStringLiteral("backup"),
                               QStringLiteral("--output"), path, QStringLiteral("--passphrase-stdin")},
            [=](bool succeeded, const QByteArray &) {
                if (succeeded) {
                    feedback->setText(tr("Encrypted backup saved to %1.").arg(path));
                    buttons->button(QDialogButtonBox::Cancel)->setText(tr("Close"));
                    return;
                }
                passphrase->setEnabled(true);
                confirmation->setEnabled(true);
                const QString detail = diagnostics->trimmed();
                feedback->setText(detail.isEmpty() ? tr("Dockpipe couldn’t create the backup.") : detail);
                passphrase->setFocus();
            }, 300000);
        command->submitPrivateInput(std::move(input));
    });
    dialog->setResponsiveLayout(QSize(510, 245), [form, buttons](bool compact) {
        form->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::DontWrapRows);
        for (auto *button : buttons->buttons())
            button->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
    });
    dialog->open();
}

void RemoteWidget::beginEnvironmentFlow(int page)
{
    if (m_environmentFlow)
        return;

    m_environmentFlow = true;
    m_setupConnectionLayout->addWidget(m_connectionCard);
    m_setupConnectionLayout->parentWidget()->show();
    m_connectionCard->show();
    m_openProviderSetup->hide();
    m_connectionDone->hide();
    m_pairingKeyError->hide();
    m_securityStatusTimer->start();

    showPage(page);
    if (page != Pairing || !m_brokerAvailable)
        refresh();
}

void RemoteWidget::leaveManagementPage()
{
    if (m_environmentFlow) {
        m_managementDialog->accept();
        return;
    }

    showPage(Overview);
}

void RemoteWidget::finishEnvironmentFlow()
{
    if (!m_environmentFlow)
        return;

    m_environmentFlow = false;
    if (m_interactiveCommand) {
        m_interactiveCancelRequested = true;
        m_command.cancel();
        m_operationFeedback->reset();
    }
    if (!isVisible())
        m_securityStatusTimer->stop();

    m_overviewLayout->addWidget(m_connectionCard);
    m_connectionCard->setVisible(m_connectionSettings->isChecked());
    m_setupConnectionLayout->parentWidget()->hide();
    m_openProviderSetup->show();
    m_connectionDone->hide();
    if (m_listView->isChecked())
        mountManagementList();

    showPage(Overview);
    emit environmentFlowFinished();
}

void RemoteWidget::showPage(int index)
{
    const int previous = m_pages->currentIndex();
    if (index == Connection)
        m_connectionFromSetup = previous == Setup;
    if (index == Setup && previous != Connection && previous != Setup)
        setSetupProviderMode(ProviderSetupMode::Choices);

    m_pages->setCurrentIndex(index);
    updateManagementPresentation();
    if (index == Pairing)
        setPairingStep(0);
    if (m_environmentFlow || m_canvasView->isChecked()) {
        if (index == Overview) {
            if (m_managementDialog->isVisible())
                m_managementDialog->reject();
        } else if (!m_managementDialog->isVisible()) {
            auto *opener = QApplication::focusWidget();
            mountManagementDialog();
            m_managementDialog->openFor(opener, index == Connection ? m_endpoint : nullptr,
                                       dockpipe::ui::ContentDialog::Lifetime::Reusable);
        }
    }

    if (!m_command.busy()) {
        m_status->clear();
        m_status->hide();
    }
    if (index == Pairing && m_brokerAvailable) {
        m_pairingTimer->start();
        if (!m_command.busy())
            refreshPairings();
    } else {
        m_pairingTimer->stop();
    }
    if ((index == Overview && isVisible()) || (index == Setup && m_environmentFlow))
        refreshSecurityStatus();
}

void RemoteWidget::mountManagementDialog()
{
    if (m_managementDialog->isAncestorOf(m_management))
        return;

    m_management->layout()->setSizeConstraint(QLayout::SetNoConstraint);
    m_management->setMinimumSize(0, 0);
    m_pages->setDialogMode(true);
    m_managementDialog->setContent(m_management, m_managementFooter, 700);
    m_management->show();
}

void RemoteWidget::mountManagementList()
{
    m_managementDialog->takeBody();
    m_management->layout()->setSizeConstraint(QLayout::SetDefaultConstraint);
    m_pages->setDialogMode(false);
    m_listManagementHost->layout()->addWidget(m_management);
    m_management->show();
}

void RemoteWidget::updateManagementPresentation()
{
    const bool inDialog = m_environmentFlow || (m_canvasView && m_canvasView->isChecked());
    m_management->layout()->setContentsMargins(inDialog ? 0 : 20, inDialog ? 0 : 16,
                                               inDialog ? 0 : 20, inDialog ? 0 : 16);
    m_management->layout()->setSpacing(inDialog ? 8 : 14);
    const QString backLabel = m_environmentFlow ? tr("← Environments") : tr("← Machines");
    for (auto *back : {m_pairingBack, m_setupBack})
        back->setText(backLabel);
    m_connectionBack->setText(m_connectionFromSetup ? tr("← Network settings") : backLabel);
    m_pairingBack->setVisible(m_environmentFlow || !inDialog);
    m_pairingTitle->setVisible(!inDialog);
    m_connectionTitle->setVisible(!inDialog);
    auto *actionHost = inDialog ? m_managementFooter : m_connectionActionHost;
    if (m_connectionActions->parentWidget() != actionHost)
        actionHost->layout()->addWidget(m_connectionActions);
    m_connectionActionHost->setVisible(!inDialog);
    m_managementFooter->setVisible(inDialog && m_pages->currentIndex() == Connection);
    if (m_managementDialog) {
        const QStringList titles{tr("Machines"), tr("Allow computers to join"), tr("Connect to a network"), tr("Network settings")};
        m_managementDialog->setWindowTitle(titles.value(m_pages->currentIndex(), tr("Machine setup")));
    }
}

void RemoteWidget::showEvent(QShowEvent *event)
{
    QWidget::showEvent(event);
    if (m_securityStatusTimer)
        m_securityStatusTimer->start();
    if (m_pages && m_pages->currentIndex() == Overview)
        refreshSecurityStatus();
}

void RemoteWidget::updateActions()
{
    const bool idle = !m_command.busy();
    for (auto *button : m_actions)
        button->setEnabled(idle);
    if (!m_request || !m_cancel)
        return;
    updateSetup();
    const bool loadingConnection = m_pages->currentIndex() == Connection && !m_interactiveCommand;
    m_cancel->setVisible(!idle && !loadingConnection);
    m_cancel->setEnabled(!idle && !loadingConnection);
    m_endpoint->setEnabled(idle || loadingConnection);
    m_name->setEnabled(idle || loadingConnection);
    const QString address = m_endpoint->text().trimmed();
    const QUrl endpoint(address);
    const bool validEndpoint = endpoint.isValid() && endpoint.scheme() == "https" && !endpoint.host().isEmpty();
    const bool showEndpointError = !address.isEmpty() && !validEndpoint;
    m_endpointError->setVisible(showEndpointError);
    m_endpoint->setAccessibleDescription(showEndpointError ? m_endpointError->text() : QString());
    m_request->setEnabled(idle && validEndpoint && !m_name->text().trimmed().isEmpty());
    const auto *pairing = m_pairings->item(m_pairings->currentRow(), 0);
    const bool scopedPairing = pairing && pairing->data(PairingClientRole).toBool();
    m_approve->setText(scopedPairing ? tr("Choose access…") : tr("Approve with security key"));
    m_approve->setEnabled(idle && pairing);
    m_deny->setEnabled(idle && pairing);
    m_reviewPairing->setVisible(m_pairings->rowCount() > 0);
    m_reviewPairing->setEnabled(idle && m_pairings->rowCount() > 0);
    m_startPairing->setText(m_pairingEndpoint.isEmpty() ? tr("Set up connection") : tr("Start pairing"));
    updateMachineSettings();
}

void RemoteWidget::setWorkdir(const QString &workdir)
{
    m_workdir = workdir;
}

void RemoteWidget::run(const QStringList &arguments, RemoteCommand::Completion completion,
                       int timeoutMs, bool allowAuthentication)
{
    if (m_command.busy())
        return;
    if (allowAuthentication && timeoutMs < 150000)
        timeoutMs = 150000;
    if (!m_serviceDiagnostic.isEmpty() && (arguments.first() == "info" || arguments.first() == "nodes")) {
        m_output->setPlainText(m_serviceDiagnostic);
        m_detailsToggle->setChecked(true);
    } else {
        m_serviceDiagnostic.clear();
        m_output->clear();
    }
    m_pendingOutput.clear();
    const bool listing = arguments.first() == "nodes" || arguments.first() == "pairings" || arguments.first() == "info";
    QStringList args{"remote"};
    args.append(arguments);
    args << QStringLiteral("--auth")
         << (allowAuthentication ? QStringLiteral("auto") : QStringLiteral("never"));
    QString program;
    QString error;
    const auto serviceRole = arguments.first() == "service"
        ? arguments.value(arguments.indexOf(QStringLiteral("--role")) + 1) : QString();
    program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        m_status->setText(error);
        m_status->show();
        m_output->appendPlainText(error);
        if (!serviceRole.isEmpty())
            emit serviceProblemChanged(serviceRole, error);
        return;
    }
    if (arguments.first() == "info")
        m_workerServiceRefreshPending = false;

    m_interactiveCommand = !listing;
    m_interactiveCancelRequested = false;
    const auto ticket = listing ? 0 : m_operationFeedback->begin(tr("Working…"));
    m_command.run(program, args,
                  [this, completion, serviceRole, ticket](bool ok, const QByteArray &output) {
        using Outcome = dockpipe::ui::OperationFeedback::Outcome;
        m_interactiveCommand = false;
        const bool cancelled = std::exchange(m_interactiveCancelRequested, false);
        if (!ok && !cancelled)
            m_detailsToggle->show();

        const auto outcome = cancelled ? Outcome::Cancelled : (ok ? Outcome::Succeeded : Outcome::Failed);
        QString status;
        if (cancelled)
            status = QCoreApplication::translate("WorkflowRunStateDelegate", "Cancelled");
        else if (!ok)
            status = tr("Could not complete this step. See details for the error; saved setup is preserved.");

        if (ticket) {
            m_operationFeedback->finish(ticket, outcome, status);
        } else {
            m_status->setText(status);
            m_status->setVisible(!status.isEmpty());
        }

        if (!serviceRole.isEmpty() && !cancelled) {
            QString details;
            if (!ok) {
                details = m_output->toPlainText().trimmed().right(4096);
                if (details.isEmpty())
                    details = tr("The background service change did not finish.");
            }
            emit serviceProblemChanged(serviceRole, details);
        }
        if (completion)
            completion(ok, output);
        if (!m_status->text().isEmpty())
            m_status->show();
    }, timeoutMs);
}

void RemoteWidget::refreshScopedMachines()
{
    if (!m_command.busy())
        refreshNodes(false, true);
}

void RemoteWidget::refreshNodes(bool allowAuthentication, bool scoped)
{
    run({"nodes"}, [this, allowAuthentication, scoped](bool ok, const QByteArray &data) {
        m_brokerAvailable = ok;
        m_machineInventoryLoaded = ok;
        const int selectedRow = m_nodes->currentRow();
        const QString selectedName = selectedRow < 0 ? QString() : m_nodes->item(selectedRow, 0)->text();
        const QSignalBlocker selectionBlocker(m_nodes);
        m_nodes->setRowCount(0);
        if (!ok) {
            m_overviewHint->setText(tr("Couldn't load managed machines. Retry, or use Connect this computer to join a machine you've already set up."));
            m_review->hide();
            updateMachineGraph();
            emit pairedMachinesChanged({});
            emit nodesChanged({});
            updateActions();
            return;
        }
        const auto nodes = QJsonDocument::fromJson(data).array();
        QStringList paired;
        QJsonArray pairedMachines;
        for (const auto &value : nodes) {
            const auto node = value.toObject();
            const QString name = node.value("node").toString();
            const QString status = node.value("status").toString();
            const QString fingerprint = node.value("fingerprint").toString();
            QString access = status;
            QString explanation;
            if (status == "paired") {
                access = tr("Paired");
                explanation = tr("Broker enrollment is active.");
                paired.append(name);
                pairedMachines.append(node);
            } else if (status == "invited") {
                access = tr("Invitation created");
                explanation = tr("Not connected yet — use Add another machine");
            } else if (status == "revoked") {
                access = tr("Access removed");
                explanation = tr("Pair again to restore access");
            }

            const int row = m_nodes->rowCount();
            m_nodes->insertRow(row);
            auto *nameItem = new QTableWidgetItem(name);
            nameItem->setData(Qt::UserRole, status);
            nameItem->setData(MachineFingerprintRole, fingerprint);
            nameItem->setData(MachineAccessGroupRole, node.value("access_group").toString());
            m_nodes->setItem(row, 0, nameItem);
            m_nodes->setItem(row, 1, new QTableWidgetItem(access));
            auto *meaning = new QTableWidgetItem(explanation);
            meaning->setToolTip(explanation);
            m_nodes->setItem(row, 2, meaning);
            auto *settings = new QPushButton(tr("Settings"));
            settings->setObjectName("machineRowSettings");
            settings->setAccessibleName(tr("Settings for %1").arg(name));
            settings->setEnabled(!m_command.busy());
            connect(&m_command, &RemoteCommand::busyChanged, settings, [settings](bool busy) {
                settings->setEnabled(!busy);
            });
            connect(settings, &QPushButton::clicked, this, [this, name]() { openMachineSettings(name); });
            m_nodes->setCellWidget(row, 3, settings);
            settings->setVisible(!node.contains("access"));
            if (name == selectedName)
                m_nodes->selectRow(row);
        }
        m_nodes->setVisible(!nodes.isEmpty());
        const int tableHeight = m_nodes->horizontalHeader()->sizeHint().height()
            + nodes.size() * m_nodes->verticalHeader()->defaultSectionSize() + 4;
        m_nodes->setFixedHeight(qBound(90, tableHeight, 260));
        m_overviewHint->setText(nodes.isEmpty() ? tr("No machines added yet. Choose Add another machine to get started.")
                                               : tr("Add a computer here, then choose it when launching a workflow."));
        updateMachineGraph();
        emit pairedMachinesChanged(pairedMachines);
        emit nodesChanged(paired);
        updateActions();
        const bool hasScopedRecords = std::any_of(nodes.cbegin(), nodes.cend(), [](const auto &value) {
            return value.toObject().contains("access");
        });
        if (!scoped && !hasScopedRecords)
            refreshPairings(allowAuthentication);
    }, allowAuthentication ? 150000 : 30000, allowAuthentication);
}

void RemoteWidget::refreshSecurityStatus()
{
    if (!m_operatorConfigured || !m_securityStatus || m_securityStatusCommand.busy())
        return;

    QString error;
    const QString program = DockpipeChoices::operatorDockpipeBinary(&error);
    if (program.isEmpty()) {
        m_securityStatus->setText(tr("Remote access lock status unavailable: %1").arg(error));
        return;
    }

    m_securityStatusCommand.run(program,
        {QStringLiteral("remote"), QStringLiteral("security-status"),
         QStringLiteral("--auth"), QStringLiteral("never")},
        [this, scope = m_securityScope](bool ok, const QByteArray &output) {
            if (scope != m_securityScope) {
                refreshSecurityStatus();
                return;
            }
            if (!m_operatorConfigured)
                return;
            if (!ok) {
                m_securityStatus->setText(tr("Remote access lock status unavailable. Open Settings > Security for details."));
                return;
            }

            const QJsonDocument document = QJsonDocument::fromJson(output);
            if (!document.isObject()) {
                m_securityStatus->setText(tr("Remote access lock status unavailable: invalid response."));
                return;
            }

            const QJsonObject status = document.object();
            if (!status.value(QStringLiteral("authority_available")).isBool()
                || !status.value(QStringLiteral("locked")).isBool()) {
                m_securityStatus->setText(tr("Remote access lock status unavailable: incomplete response."));
                return;
            }
            if (!status.value(QStringLiteral("authority_available")).toBool()) {
                m_securityStatus->setText(tr("Remote access lock status unavailable: no local security authority."));
                return;
            }

            const bool locked = status.value(QStringLiteral("locked")).toBool();
            QString text = locked ? tr("Remote access is locked.") : tr("Remote access is unlocked.");
            if (!status.value(QStringLiteral("supported")).toBool()) {
                const QJsonObject capabilities = status.value(QStringLiteral("capabilities")).toObject();
                QStringList unavailable;
                if (!capabilities.value(QStringLiteral("screen_lock")).toBool())
                    unavailable.append(tr("screen lock"));
                if (!capabilities.value(QStringLiteral("sleep")).toBool())
                    unavailable.append(tr("sleep"));
                if (!unavailable.isEmpty())
                    text += tr(" Native %1 detection unavailable; remote authority still enforces its lock policy.")
                        .arg(unavailable.join(tr(" and ")));
            }
            m_securityStatus->setText(text);
        }, 5000);
}

void RemoteWidget::refreshPairings(bool allowAuthentication)
{
    run({"pairings"}, [this](bool ok, const QByteArray &requests) {
        ++m_pairingNoticeGeneration;
        const auto result = QJsonDocument::fromJson(requests);
        if (!ok || !result.isArray()) {
            m_requestedPairingCode.clear();
            if (m_localPairingOwner)
                emit pendingPairingsChanged({});
            m_pairingTimer->stop();
            m_pairings->setRowCount(0);
            m_review->hide();
            updateActions();
            m_pairingHint->setText(tr("Couldn't check requests. Use Check for requests to retry."));
            m_pairingWaiting->setText(tr("Couldn't check for requests. Choose Check again to retry."));
            setPairingStep(m_pairingSteps->currentIndex());
            return;
        }
        const auto requestedCode = std::exchange(m_requestedPairingCode, {});
        const int selectedRow = m_pairings->currentRow();
        const QString selectedCode = !requestedCode.isEmpty() ? requestedCode
            : selectedRow < 0 ? QString() : m_pairings->item(selectedRow, 1)->text();
        const auto pending = result.array();
        if (m_pairingNotificationsEnabled && m_localPairingOwner) {
            emit pairingPollProblemChanged({});
            emit pendingPairingsChanged(pending);
        }

        m_pairings->setRowCount(0);
        bool requestFound = false;
        for (const auto &value : pending) {
            const auto request = value.toObject();
            const int row = m_pairings->rowCount();
            m_pairings->insertRow(row);
            auto *machine = new QTableWidgetItem(request.value("node").toString());
            machine->setData(PairingClientRole, request.value("client").isObject());
            m_pairings->setItem(row, 0, machine);
            const QString code = request.value("code").toString();
            m_pairings->setItem(row, 1, new QTableWidgetItem(code));
            const auto expiry = QDateTime::fromString(request.value("expires_at").toString(), Qt::ISODate);
            m_pairings->setItem(row, 2, new QTableWidgetItem(expiry.toLocalTime().toString("HH:mm")));
            if (selectedCode == code) {
                m_pairings->selectRow(row);
                requestFound = true;
            }
        }
        const int count = m_pairings->rowCount();
        m_pairingWaiting->setText(count == 0
            ? tr("Waiting for the other computer. Requests appear here automatically.")
            : tr("A connection request is ready. Review it to continue."));
        m_reviewPairing->setText(count == 1 ? tr("Review request") : tr("Review requests (%1)").arg(count));
        m_pairings->setVisible(count > 0);
        m_pairings->setFixedHeight(qBound(90, 42 + count * 48, 190));
        m_pairingHint->setText(count == 0 ? tr("No requests yet. Continue on the other computer; requests appear here automatically.")
                                          : tr("Select a request. Approve only when the other computer shows the same code."));
        if (count == 0 && !m_requestOutcome.isEmpty())
            m_pairingHint->setText(m_requestOutcome);
        m_review->setText(tr("Review connection requests (%1)").arg(count));
        m_review->setVisible(count > 0);
        updateActions();
        if (!requestedCode.isEmpty()) {
            if (!requestFound)
                m_pairingHint->setText(tr("This request is no longer pending."));
            setPairingStep(2);
        } else {
            setPairingStep(m_pairingSteps->currentIndex());
        }
    }, allowAuthentication ? 150000 : 30000, allowAuthentication);
}

QJsonArray RemoteWidget::reviewPairingAccess(const QString &name, const QString &code)
{
    struct Feature {
        const char *id;
        const char *label;
        const char *scope;
        const char *section = nullptr;
    };
    const Feature features[] = {
        {"monitoring.system", QT_TR_NOOP("System monitoring"), nullptr, QT_TR_NOOP("Monitoring")},
        {"monitoring.containers", QT_TR_NOOP("Container monitoring"), nullptr},
        {"desktop.view", QT_TR_NOOP("View desktop"), nullptr, QT_TR_NOOP("Remote desktop")},
        {"desktop.control", QT_TR_NOOP("Control desktop"), nullptr},
        {"desktop.administrator-input", QT_TR_NOOP("Windows administrator input"), nullptr},
        {"files.read", QT_TR_NOOP("Read files"), "roots", QT_TR_NOOP("Files")},
        {"files.write", QT_TR_NOOP("Edit files"), "roots"},
        {"git.read", QT_TR_NOOP("Read Git"), "roots", QT_TR_NOOP("Git")},
        {"git.write", QT_TR_NOOP("Change Git"), "roots"},
        {"git.publish", QT_TR_NOOP("Publish Git changes"), "roots"},
        {"terminal.host", QT_TR_NOOP("Full terminal access"), "roots", QT_TR_NOOP("Terminal")},
        {"terminal.restricted", QT_TR_NOOP("Restricted terminal"), "roots"},
        {"terminal.container", QT_TR_NOOP("Container shell"), "containers"},
        {"containers.read", QT_TR_NOOP("Read containers"), "containers", QT_TR_NOOP("Containers")},
        {"containers.control", QT_TR_NOOP("Manage containers"), "containers"},
        {"browser.connect", QT_TR_NOOP("Browser"), "addresses", QT_TR_NOOP("Browser and workflows")},
        {"workflows.run", QT_TR_NOOP("Run workflows"), "profiles"},
    };
    struct Permission {
        QString id;
        QCheckBox *check;
        AccessScopePicker *scope;
    };
    struct Machine {
        QString name;
        QString fingerprint;
        QScrollArea *scroll;
        QList<Permission> permissions;
    };

    dockpipe::ui::ResponsiveDialog dialog(this);
    dialog.setObjectName("pairingAccessDialog");
    dialog.setWindowTitle(tr("Review access for %1").arg(name));
    auto *catalog = new AccessChoiceCatalog(&dialog);
    auto *layout = new QVBoxLayout(&dialog);
    auto *heading = textLabel(tr("Match the verification code on %1.").arg(name), "hintText");
    heading->setTextFormat(Qt::PlainText);
    layout->addWidget(heading);

    auto *verificationCode = textLabel(code, "sectionTitle");
    verificationCode->setTextFormat(Qt::PlainText);
    verificationCode->setTextInteractionFlags(Qt::TextSelectableByMouse);
    verificationCode->setAccessibleName(tr("Verification code %1").arg(code));
    layout->addWidget(verificationCode);

    auto *machines = new dockpipe::ui::MachineSelectionComboBox(tr("Machine"));
    machines->setObjectName("pairingAccessMachine");
    machines->setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
    auto *machineLabel = new QLabel(tr("&Machine"));
    machineLabel->setBuddy(machines);
    auto *machineLayout = new QBoxLayout(QBoxLayout::LeftToRight);
    machineLayout->addWidget(machineLabel);
    machineLayout->addWidget(machines, 1);
    layout->addLayout(machineLayout);
    auto *applyBulk = new QPushButton(tr("Apply to machines…"));
    applyBulk->setObjectName("applyPairingPermissionsToMachines");
    applyBulk->setEnabled(false);
    layout->addWidget(applyBulk, 0, Qt::AlignLeft);

    auto *pages = new QStackedWidget;
    pages->setObjectName("pairingAccessFeatures");
    layout->addWidget(pages, 1);

    QList<Machine> destinations;
    for (int row = 0; row < m_nodes->rowCount(); ++row) {
        const auto *node = m_nodes->item(row, 0);
        const auto fingerprint = node->data(MachineFingerprintRole).toString();
        if (node->data(Qt::UserRole).toString() != "paired" || node->text() == name || fingerprint.isEmpty())
            continue;

        auto *scroll = new QScrollArea;
        scroll->setObjectName("pairingPermissionScroll");
        scroll->viewport()->setObjectName("pairingPermissionViewport");
        scroll->setWidgetResizable(true);
        scroll->setFrameShape(QFrame::NoFrame);
        auto *page = new QWidget;
        page->setObjectName("pairingPermissionPage");
        auto *permissions = new QVBoxLayout(page);
        permissions->setContentsMargins(14, 10, 14, 10);
        permissions->setSpacing(6);
        scroll->setWidget(page);
        pages->addWidget(scroll);
        machines->addItem(node->text());

        Machine machine{node->text(), fingerprint, scroll, {}};
        for (const auto &feature : features) {
            if (feature.section) {
                auto *section = textLabel(tr(feature.section), "sectionTitle");
                permissions->addSpacing(6);
                permissions->addWidget(section);
            }

            const auto featureId = QString::fromLatin1(feature.id);
            auto *check = new QCheckBox(tr(feature.label));
            check->setMinimumHeight(30);
            permissions->addWidget(check);
            if (featureId == QStringLiteral("terminal.host")) {
                const auto description = tr("Runs with the worker account’s permissions. The selected folder only sets where the shell starts.");
                check->setToolTip(description);
                check->setAccessibleDescription(description);
            }

            AccessScopePicker *scope = nullptr;
            if (feature.scope) {
                scope = new AccessScopePicker(featureId, QString::fromLatin1(feature.scope), {},
                                              catalog, [machineName = machine.name, fingerprint] {
                    return qMakePair(machineName, fingerprint);
                });
                scope->setAccessibleName(tr("%1 access on %2").arg(tr(feature.label), machine.name));
                auto *scopeLayout = new QHBoxLayout;
                scopeLayout->setContentsMargins(24, 0, 0, 0);
                scopeLayout->addWidget(scope);
                permissions->addLayout(scopeLayout);
                scope->hide();
                connect(check, &QCheckBox::toggled, scope, [scroll, scope](bool enabled) {
                    scope->setVisible(enabled);
                    if (enabled) {
                        QTimer::singleShot(0, scope, [scroll, scope] {
                            if (scope->isVisible())
                                scroll->ensureWidgetVisible(scope);
                        });
                    }
                });
            }
            machine.permissions.append({featureId, check, scope});
        }
        permissions->addStretch();
        destinations.append(std::move(machine));
    }

    if (destinations.isEmpty()) {
        QMessageBox::information(this, tr("No paired machines"), tr("Pair a destination machine before granting access to this device."));
        return {};
    }

    connect(machines, &QComboBox::currentIndexChanged, pages, &QStackedWidget::setCurrentIndex);
    auto *selection = textLabel(tr("Select the permissions to grant."), "hintText");
    layout->addWidget(selection);

    auto *error = textLabel({}, "hintText");
    error->setAccessibleName(tr("Permission selection error"));
    error->hide();
    layout->addWidget(error);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    auto *approve = buttons->addButton(tr("Approve with security key"), QDialogButtonBox::AcceptRole);
    approve->setEnabled(false);
    connect(buttons, &QDialogButtonBox::rejected, &dialog, &QDialog::reject);
    layout->addWidget(buttons);

    applyBulk->setVisible(destinations.size() > 1);
    bool applyingBulk = false;
    const auto updateSelection = [&] {
        int permissionCount = 0;
        for (int index = 0; index < destinations.size(); ++index) {
            const auto &machine = destinations.at(index);
            const int count = std::count_if(machine.permissions.cbegin(), machine.permissions.cend(),
                                           [](const Permission &permission) { return permission.check->isChecked(); });
            machines->setItemText(index, count ? tr("%1 (%2)").arg(machine.name).arg(count) : machine.name);
            permissionCount += count;
            if (index == machines->currentIndex())
                applyBulk->setEnabled(count > 0);
        }

        if (permissionCount == 0)
            selection->setText(tr("Select the permissions to grant."));
        else if (permissionCount == 1)
            selection->setText(tr("1 permission selected"));
        else
            selection->setText(tr("%1 permissions selected").arg(permissionCount));
        approve->setEnabled(permissionCount > 0);
        error->hide();
    };
    for (const auto &machine : std::as_const(destinations)) {
        for (const auto &permission : machine.permissions) {
            connect(permission.check, &QCheckBox::toggled, &dialog, [&] {
                if (!applyingBulk)
                    updateSelection();
            });
            if (permission.scope)
                permission.scope->setSelectionChanged([error] { error->hide(); });
        }
    }

    connect(machines, &QComboBox::currentIndexChanged, &dialog, updateSelection);
    connect(applyBulk, &QPushButton::clicked, &dialog, [&] {
        const int sourceIndex = machines->currentIndex();
        QStringList names;
        for (const auto &machine : std::as_const(destinations))
            names.append(machine.name);

        const auto targets = choosePermissionDestinations(&dialog, names, sourceIndex);
        if (targets.isEmpty())
            return;

        const auto &source = destinations.at(sourceIndex);
        applyingBulk = true;
        for (const int targetIndex : targets) {
            const auto &target = destinations.at(targetIndex);
            for (int index = 0; index < source.permissions.size(); ++index) {
                const auto &permission = source.permissions.at(index);
                if (!permission.check->isChecked())
                    continue;

                const auto &targetPermission = target.permissions.at(index);
                if (targetPermission.scope)
                    targetPermission.scope->copyForDestination(*permission.scope);

                targetPermission.check->setChecked(true);
            }
        }
        applyingBulk = false;
        updateSelection();
    });

    QJsonArray grants;
    connect(approve, &QPushButton::clicked, &dialog, [&] {
        QJsonArray candidate;
        for (int index = 0; index < destinations.size(); ++index) {
            const auto &machine = destinations.at(index);
            QJsonArray permissions;
            for (const auto &permission : machine.permissions) {
                if (!permission.check->isChecked())
                    continue;

                QJsonObject grant{{"feature", permission.id}};
                if (permission.scope && !permission.scope->write(grant)) {
                    machines->setCurrentIndex(index);
                    permission.check->setFocus();
                    error->setText(tr("Choose the allowed scope for %1 on %2.").arg(permission.check->text(), machine.name));
                    error->show();
                    machine.scroll->ensureWidgetVisible(permission.scope);
                    return;
                }

                permissions.append(grant);
            }

            if (!permissions.isEmpty()) {
                const QJsonObject destination{{"node", machine.name}, {"fingerprint", machine.fingerprint}};
                candidate.append(QJsonObject{{"destination", destination}, {"grants", permissions}});
            }
        }

        if (!candidate.isEmpty()) {
            grants = candidate;
            dialog.accept();
        }
    });
    dialog.setResponsiveLayout(QSize(540, 610), [machineLayout](bool compact) {
        machineLayout->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
    });
    dialog.exec();
    return grants;
}

void RemoteWidget::decidePairing(bool approve)
{
    const int row = m_pairings->currentRow();
    if (row < 0)
        return;
    const QString code = m_pairings->item(row, 1)->text();
    const QString name = m_pairings->item(row, 0)->text();
    const bool scopedClient = m_pairings->item(row, 0)->data(PairingClientRole).toBool();
    QJsonArray grants;
    if (approve && scopedClient) {
        const bool wasRefreshing = m_pairingTimer->isActive();
        m_pairingTimer->stop();
        grants = reviewPairingAccess(name, code);
        if (wasRefreshing)
            m_pairingTimer->start();
        if (grants.isEmpty())
            return;
    } else if (approve && QMessageBox::question(this, tr("Verify this machine"),
            tr("Does %1 show exactly this code?\n\n%2\n\nApprove only if you can verify it on that machine.").arg(name, code),
            QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
        return;
    QStringList arguments{approve ? "approve" : "deny", "--code", code};
    m_pairingKeyError->hide();
    if (approve)
        arguments << "--interaction" << "gui";
    if (!grants.isEmpty())
        arguments << "--pairing-grants" << QString::fromUtf8(QJsonDocument(grants).toJson(QJsonDocument::Compact));

    run(arguments, [this, approve, name, scopedClient](bool ok, const QByteArray &) {
        if (ok) {
            if (!approve)
                m_requestOutcome = tr("Request from %1 denied.").arg(name);
            else if (scopedClient)
                m_requestOutcome = tr("%1 is paired with the selected access. Return to that device to connect.").arg(name);
            else
                m_requestOutcome = tr("%1 is paired. Start the worker on that computer to receive workflows.").arg(name);
            if (approve) {
                m_pairingSuccess->setText(tr("%1 is paired").arg(name));
                setPairingStep(3);
            }
            refresh();
        }
    }, approve ? 240000 : 30000);
}

void RemoteWidget::setResolvers(const QVector<ResolverMeta> &resolvers)
{
    m_resolvers = resolvers;
    populateSetupProviders();
}

void RemoteWidget::selectResolver(const QString &name)
{
    m_preferredResolver = name;
    populateSetupProviders();
}

void RemoteWidget::setSetupProviderMode(ProviderSetupMode mode)
{
    m_setupProviderMode = mode;
    const bool hosted = mode == ProviderSetupMode::Hosted;
    const bool local = mode == ProviderSetupMode::Local;

    m_hostedSetupToggle->setChecked(hosted);
    m_advancedSetupToggle->setChecked(local);
    if (hosted)
        m_hostedSetupLayout->addWidget(m_providerSetup);
    if (local)
        m_advancedSetupLayout->insertWidget(0, m_providerSetup);

    m_providerSetup->setVisible(hosted || local);
    m_advancedSetup->setVisible(local);
    populateSetupProviders();
}

void RemoteWidget::populateSetupProviders()
{
    const QSignalBlocker blocker(m_resolver);
    m_resolver->clear();

    if (m_setupProviderMode != ProviderSetupMode::Choices) {
        const QString setupMode = m_setupProviderMode == ProviderSetupMode::Hosted
            ? QStringLiteral("hosted") : QStringLiteral("local");
        for (const auto &resolver : m_resolvers) {
            if (resolver.remoteSetup != setupMode)
                continue;

            QString label = resolver.title.isEmpty() ? resolver.name : resolver.title;
            if (!resolver.version.isEmpty())
                label += " · " + resolver.version;
            m_resolver->addItem(label, resolver.name);
            m_resolver->setItemData(m_resolver->count() - 1, resolver.description, Qt::ToolTipRole);
        }

        const int preferred = m_resolver->findData(m_preferredResolver);
        const int saved = m_resolver->findData(m_savedResolver);
        if (preferred >= 0)
            m_resolver->setCurrentIndex(preferred);
        else if (saved >= 0)
            m_resolver->setCurrentIndex(saved);
    }

    updateSetup();
}

void RemoteWidget::updateSetup()
{
    const bool idle = !m_command.busy();
    const bool available = m_resolver->currentIndex() >= 0;
    const bool hosted = m_setupProviderMode == ProviderSetupMode::Hosted;
    m_resolver->setEnabled(idle && available);
    m_installProvider->setEnabled(idle);
    m_installProvider->setText(available ? tr("Add provider…") : tr("Install provider…"));
    m_hostname->setVisible(available && !hosted);
    m_hostnameLabel->setVisible(available && !hosted);
    m_hostname->setEnabled(idle);
    m_setup->setEnabled(idle && available && (hosted || !m_hostname->text().trimmed().isEmpty()));
    m_setup->setText(hosted ? tr("Sign in and connect…") : tr("Create a network…"));
    if (!available) {
        m_setupHint->setText(tr("Install a provider to continue. You'll return here with it selected, ready to complete setup."));
        return;
    }
    const QString mode = hosted ? tr("Your provider runs the connection service for you.")
                                : tr("This computer manages connections. Your provider connects it to your public hostname. Keep this computer available for remote work.");
    QStringList details{mode};
    const QString description = m_resolver->currentData(Qt::ToolTipRole).toString();
    if (!description.isEmpty())
        details.append(description);
    details.append(hosted
        ? tr("Setup opens a terminal for browser sign-in and checks your connection. When it finishes, choose Check connection.")
        : tr("Setup opens a terminal for installation and browser sign-in, then configures your connection service. When it finishes, choose Check connection."));
    m_setupHint->setText(details.join("\n\n"));
}

void RemoteWidget::refresh(bool allowAuthentication)
{
    refreshInfo(allowAuthentication, true);
}

void RemoteWidget::refreshInfo(bool allowAuthentication, bool requestInventory)
{
    QStringList arguments{"info"};
    if (requestInventory)
        arguments << "--services";
    run(arguments, [this, allowAuthentication, requestInventory](bool ok, const QByteArray &data) {
        if (!ok && requestInventory) {
            refreshInfo(allowAuthentication, false);
            return;
        }
        const auto document = QJsonDocument::fromJson(data);
        if (!ok || !document.isObject()) {
            m_connectionSummary->setText(tr("Connection details unavailable. Update the CLI if it does not support remote info."));
            updateServiceNotices({});
            m_localConnectionRole.clear();
            m_graphRemoteEndpoint.clear();
            m_graphRemoteManager.clear();
            m_pairingEndpoint.clear();
            m_localPairingOwner = false;
            updatePairingNotificationPolling();
            m_pairingAddress->setText(tr("Connection address unavailable."));
            emit networkContextChanged({}, {}, false, {}, false);
            if (m_operatorConfigured)
                refreshNodes(allowAuthentication);
            return;
        }
        const auto info = document.object();
        const bool operatorConfigured = RemoteAccessMonitor::needsOperatorAccess(info);
        const bool roleChanged = m_roleKnown ? m_operatorConfigured != operatorConfigured : operatorConfigured;
        m_securityScope = QJsonDocument(QJsonObject{
            {"root", info.value("state_directory")},
            {"operator", info.value("scoped_endpoint")},
            {"broker", info.value("broker")}
        }).toJson(QJsonDocument::Compact);
        m_roleKnown = true;
        m_operatorConfigured = operatorConfigured;
        m_securityStatus->setVisible(operatorConfigured);
        if (!operatorConfigured)
            m_securityStatus->clear();
        if (roleChanged)
            emit operatorRoleChanged();
        if (operatorConfigured && (isVisible() || m_environmentFlow))
            refreshSecurityStatus();

        updateServiceNotices(requestInventory ? info : QJsonObject{});
        const auto broker = info.value("broker").toObject();
        const auto worker = info.value("worker").toObject();
        const auto workerService = worker.value("service").toObject();
        const auto brokerService = broker.value("service").toObject();
        const bool inventory = info.value("services").isArray() || info.contains("service_warnings");
        if (requestInventory && (!inventory || workerService.value("status").toString() == "running"))
            updateWorkerServiceOnStartup(workerService);

        const auto active = [](const QJsonObject &service) {
            const QString status = service.value("status").toString();
            return service.value("state").toString() != "missing" && (status.isEmpty() || status == "running");
        };
        const bool localBroker = broker.value("mode").toString() == "local";
        const bool managesConnections = localBroker && (broker.value("broker_active").toBool()
            || active(brokerService) || (brokerService.value("status").toString() == "unknown"
                                        && brokerService.value("state").toString() != "missing"));
        m_localPairingOwner = managesConnections;
        updatePairingNotificationPolling();
        const bool receivesWork = !worker.isEmpty() && active(workerService);
        const bool brokerAvailable = !broker.isEmpty() && (!localBroker || managesConnections);
        const QString address = broker.value("endpoint").toString();
        const QString workSource = worker.value("endpoint").toString();
        emit networkContextChanged(brokerAvailable ? address : QString(), receivesWork ? workSource : QString(),
                                   true, info.value("scoped_endpoint").toString(), managesConnections);
        const bool sameManager = !address.isEmpty() && !workSource.isEmpty()
            && QUrl(address).matches(QUrl(workSource), QUrl::StripTrailingSlash);

        m_localConnectionRole.clear();
        if (managesConnections && receivesWork)
            m_localConnectionRole = tr("Manages connections and receives work");
        else if (managesConnections)
            m_localConnectionRole = tr("Manages connections");
        else if (receivesWork)
            m_localConnectionRole = tr("Receives work");

        m_graphRemoteEndpoint = !receivesWork || (managesConnections && sameManager) ? QString() : workSource;
        m_graphRemoteManager = tr("Connection manager");
        QStringList summary;

        if (!broker.isEmpty()) {
            const auto resolver = broker.value("resolver").toObject();
            QString provider = resolver.value("title").toString();
            const QString name = resolver.value("name").toString();
            if (name != m_savedResolver) {
                m_savedResolver = name;
                populateSetupProviders();
            }
            if (provider.isEmpty())
                provider = name;
            if (!name.isEmpty() && provider != name)
                provider += " (" + name + ")";
            const QString version = resolver.value("version").toString();
            if (!version.isEmpty())
                provider = provider.isEmpty() ? version : provider + " · " + version;

            if (managesConnections) {
                const QString computerName = QSysInfo::machineHostName();
                summary.append(computerName.isEmpty() ? tr("This computer manages connections.")
                    : tr("This computer (%1) manages connections.").arg(computerName));
            } else if (!localBroker) {
                summary.append(tr("A hosted service manages connections."));
                if (sameManager)
                    m_graphRemoteManager = tr("Hosted connection manager");
            }
            if (brokerAvailable && !provider.isEmpty())
                summary.append(tr("Provider: %1").arg(provider));
            if (brokerAvailable && !address.isEmpty())
                summary.append(tr("Connection address: %1").arg(address));

            if (localBroker && m_hostname->text().isEmpty())
                m_hostname->setText(QUrl(address).host());
        }

        if (receivesWork) {
            const QString workerName = worker.value("node").toString();
            summary.append(workerName.isEmpty() ? tr("This computer receives work.")
                : tr("This computer receives work as %1.").arg(workerName));
            if (sameManager && (!localBroker || managesConnections)) {
                summary.append(managesConnections ? tr("Work comes from this computer's connection service.")
                                                  : tr("Work comes from the hosted service above."));
            } else if (!workSource.isEmpty()) {
                summary.append(tr("Work comes from the connection manager at %1.").arg(workSource));
            }
        }

        if (summary.isEmpty()) {
            if (m_hasBrokerRegistration || m_hasWorkerRegistration)
                summary.append(tr("Review the local services below."));
            else if (broker.isEmpty() && worker.isEmpty())
                summary.append(tr("Set up remote access or connect this computer to receive work."));
            else
                summary.append(tr("Connection settings are saved. Check local service status below."));
        }
        m_connectionSummary->setText(summary.join(QLatin1Char('\n')));

        if (brokerAvailable) {
            m_pairingEndpoint = address;
            m_pairingAddress->setText(address);
            refreshNodes(allowAuthentication);
            return;
        }
        m_pairingEndpoint.clear();
        m_pairingAddress->setText(tr("Set up a connection before adding another computer."));
        m_brokerAvailable = false;
        m_machineInventoryLoaded = false;
        m_pairingTimer->stop();
        m_nodes->setRowCount(0);
        m_nodes->hide();
        m_review->hide();
        m_overviewHint->setText(tr("Use a computer that manages connections to view its machines."));
        updateMachineGraph();
        emit pairedMachinesChanged({});
        emit nodesChanged({});
        updateActions();
    }, allowAuthentication ? 150000 : 30000, allowAuthentication);
}

void RemoteWidget::updateMachineGraph()
{
    updateMachineList();
    if (!m_canvas)
        return;
    QVector<ResourceNode> nodes;
    QVector<ResourceEdge> edges;
    nodes.append({"@local", "computer", tr("This computer"), m_connectionSummary->text(),
                  m_localConnectionRole, 0});
    if (!m_graphRemoteEndpoint.isEmpty()) {
        nodes.append({"@broker", "broker", m_graphRemoteManager, m_graphRemoteEndpoint,
                      tr("Configured address"), 1});
        edges.append({"@local", "@broker", tr("Receives work from this address"), false});
    }
    for (int row = 0; row < m_nodes->rowCount(); ++row) {
        const auto *machine = m_nodes->item(row, 0);
        const QString name = machine->text();
        const QString access = m_nodes->item(row, 1)->text();
        const QString explanation = m_nodes->item(row, 2)->text();
        const QString fingerprint = machine->data(MachineFingerprintRole).toString();
        QStringList details{tr("Pairing · %1").arg(access.isEmpty() ? tr("Unknown") : access)};
        if (!explanation.isEmpty())
            details.append(explanation);
        if (!fingerprint.isEmpty())
            details.append(tr("Machine fingerprint · %1…").arg(fingerprint.left(16)));

        ResourceNode node{name, "machine", name, details.join(QLatin1Char('\n')), access, 1};
        node.accessGroup = machine->data(MachineAccessGroupRole).toString();
        if (node.accessGroup.isEmpty())
            edges.append({"@local", name, tr("Access relationship: %1").arg(access), false});
        nodes.append(node);
    }
    m_canvas->setGraph(nodes, edges);
    emit machineInventoryChanged(nodes, edges);
}

void RemoteWidget::setListView(bool list)
{
    if (m_machineSettingsDialog->isVisible())
        m_machineSettingsDialog->reject();
    m_managementDialog->reject();
    if (list)
        mountManagementList();
    else
        mountManagementDialog();
    m_views->setCurrentWidget(list ? m_listManagementHost : m_canvas);
    m_listView->setChecked(list);
    m_canvasView->setChecked(!list);
    updateManagementPresentation();
    if (m_pages->currentIndex() == Pairing)
        setPairingStep(m_pairingSteps->currentIndex());
    m_canvasAdd->setVisible(!list);
    if (!list && m_pages->currentIndex() != Overview)
        m_managementDialog->openFor(m_canvasView, nullptr, dockpipe::ui::ContentDialog::Lifetime::Reusable);
    QSettings().setValue("machines/viewMode", list ? "list" : "canvas");
}

void RemoteWidget::updateMachineList()
{
    if (!m_machineSearch)
        return;

    const QString search = m_machineSearch->text().trimmed();
    const QString access = m_accessFilter->currentData().toString();
    int visible = 0;
    for (int row = 0; row < m_nodes->rowCount(); ++row) {
        const auto *name = m_nodes->item(row, 0);
        if (!name || !m_nodes->item(row, 1) || !m_nodes->item(row, 2))
            continue;
        const QString state = name->data(Qt::UserRole).toString();
        const QString searchable = name->text() + QLatin1Char(' ') + m_nodes->item(row, 1)->text()
            + QLatin1Char(' ') + m_nodes->item(row, 2)->text();
        const bool matches = searchable.contains(search, Qt::CaseInsensitive)
            && (access.isEmpty() || state == access);
        m_nodes->setRowHidden(row, !matches);
        if (matches)
            ++visible;
    }
    m_overviewHint->setVisible(!m_machineInventoryLoaded || m_nodes->rowCount() == 0);
    const bool hasVisibleMachines = m_machineInventoryLoaded && visible > 0;
    m_nodes->setVisible(hasVisibleMachines);

    if (!m_machineInventoryLoaded) {
        m_listResults->setText(tr("Managed machine inventory is unavailable. Refresh to check access."));
    } else if (m_nodes->rowCount() == 0) {
        m_listResults->setText(tr("No managed machines yet. Add another machine to grant access."));
    } else if (visible == 0) {
        m_listResults->setText(tr("No machines match your search and access filter."));
    } else if (visible == m_nodes->rowCount()) {
        m_listResults->setText(visible == 1 ? tr("1 machine") : tr("%1 machines").arg(visible));
    } else {
        m_listResults->setText(tr("%1 of %2 machines")
                               .arg(visible).arg(m_nodes->rowCount()));
    }
    const int row = m_nodes->currentRow();
    const bool selected = row >= 0 && m_nodes->item(row, 0) && m_nodes->item(row, 2)
        && !m_nodes->isRowHidden(row) && m_nodes->selectionModel()->isRowSelected(row, QModelIndex());
    if (m_listView && m_listView->isChecked() && !m_machineSettingsDialog->isVisible())
        m_settingsNode = selected ? m_nodes->item(row, 0)->text() : QString();
    updateMachineSettings();
}

void RemoteWidget::openMachineSettings(const QString &node)
{
    m_machineSettingsError->hide();
    for (int row = 0; row < m_nodes->rowCount(); ++row) {
        if (m_nodes->item(row, 0)->text() == node) {
            m_nodes->selectRow(row);
            break;
        }
    }
    m_settingsNode = node;
    m_machineSettingsDialog->setWindowTitle(tr("%1 settings").arg(node));
    auto *layout = qobject_cast<QVBoxLayout *>(m_machineSettingsDialog->layout());
    layout->insertWidget(0, m_machineSettingsPanel, 1);
    m_machineSettingsPanel->show();
    updateMachineSettings();
    m_machineSettingsDialog->adjustSize();
    m_machineSettingsDialog->open();
}

void RemoteWidget::updateMachineSettings()
{
    if (!m_machineSettingsPanel)
        return;
    int row = -1;
    for (int index = 0; index < m_nodes->rowCount(); ++index) {
        if (m_nodes->item(index, 0)->text() == m_settingsNode) {
            row = index;
            break;
        }
    }
    const bool available = m_machineInventoryLoaded && row >= 0;
    const bool idle = !m_command.busy();
    m_revoke->setVisible(available);
    m_removeMachine->setVisible(available);
    m_revoke->setEnabled(available && idle && m_nodes->item(row, 0)->data(Qt::UserRole).toString() != "revoked");
    m_removeMachine->setEnabled(available && idle);
    m_selectedMachine->show();
    m_localSettings->setVisible(m_settingsNode == "@local");
    if (available) {
        const QString fingerprint = m_nodes->item(row, 0)->data(MachineFingerprintRole).toString();
        QString details = m_nodes->item(row, 2)->text();
        if (!fingerprint.isEmpty())
            details += QStringLiteral("\n") + tr("Machine fingerprint · %1").arg(fingerprint);

        m_selectedMachine->setText(tr("%1 · %2\n\n%3")
            .arg(m_settingsNode, m_nodes->item(row, 1)->text(), details));
    } else if (m_settingsNode == "@local") {
        m_selectedMachine->setText(tr("This computer\n\n%1\n\n%2")
            .arg(m_connectionSummary->text(), m_securityStatus->text()));
    } else if (m_settingsNode == "@broker") {
        m_selectedMachine->setText(tr("%1\n\nConfigured address: %2")
            .arg(m_graphRemoteManager, m_graphRemoteEndpoint));
    } else {
        m_selectedMachine->setText(m_settingsNode.isEmpty()
            ? tr("Select a machine to view its settings.")
            : tr("%1\n\nThis machine is no longer in the available inventory.").arg(m_settingsNode));
    }
}
