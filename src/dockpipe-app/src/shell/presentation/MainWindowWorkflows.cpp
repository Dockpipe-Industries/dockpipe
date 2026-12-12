#include "MainWindow.h"
#include "InventoryListPresentation.h"
#include "WorkspaceMachineMenu.h"

#include "DockpipeChoices.h"
#include "WorkflowEditorWidget.h"
#include "ProjectFilesWidget.h"
#include "ProjectGitWidget.h"
#include "CanvasIcons.h"
#include "CanvasPanel.h"
#include "ActivityWidget.h"
#include "ExecutionExplorer.h"
#include "MachineSelectionComboBox.h"
#include "RemoteAccessMonitor.h"
#include "RemoteCommand.h"
#include "ContentDialog.h"
#include "ResponsivePanes.h"
#include <QJsonDocument>
#include <QJsonObject>
#include <memory>

#include <QApplication>
#include <QDialogButtonBox>
#include <QComboBox>
#include <QDialog>
#include <QDir>
#include <QFileDialog>
#include <QFileInfo>
#include <QFontDatabase>
#include <QFrame>
#include <QGridLayout>
#include <QHBoxLayout>
#include <QInputDialog>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QMessageBox>
#include <QMenu>
#include <QPainter>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QShortcut>
#include <QSettings>
#include <QScrollArea>
#include <QSignalBlocker>
#include <QSplitter>
#include <QStatusBar>
#include <QStyledItemDelegate>
#include <QTimer>
#include <QTabBar>
#include <QStackedWidget>
#include <QVBoxLayout>

namespace {

class WorkflowPickerRows final : public QStyledItemDelegate {
public:
    using QStyledItemDelegate::QStyledItemDelegate;

    void paint(QPainter *painter, const QStyleOptionViewItem &option, const QModelIndex &) const override
    {
        const QRect row = option.rect;
        const bool selected = option.state.testFlag(QStyle::State_Selected);
        const bool hovered = option.state.testFlag(QStyle::State_MouseOver);
        const bool focused = option.state.testFlag(QStyle::State_HasFocus);
        QColor ink = option.palette.color(QPalette::Text);
        if (selected || hovered) {
            QColor fill = option.palette.color(QPalette::Highlight);
            fill.setAlphaF(selected ? 0.10 : 0.05);
            painter->fillRect(row, fill);
        }

        ink.setAlphaF(0.10);
        painter->fillRect(row.x(), row.bottom(), row.width(), 1, ink);
        if (selected) {
            const QColor accent = option.palette.color(QPalette::Highlight);
            const int width = focused ? 3 : 2;
            const int x = option.direction == Qt::RightToLeft ? row.right() - width + 1 : row.x();
            painter->fillRect(x, row.y(), width, row.height(), accent);
        }
    }
};

} // namespace

void MainWindow::setupAdvancedPage(QWidget *page)
{
    page->setObjectName("workflowWorkspacePage");
    page->setAttribute(Qt::WA_StyledBackground, true);
    auto *root = new QVBoxLayout(page);
    root->setContentsMargins(0, 0, 0, 0);
    root->setSpacing(0);
    auto *header = new QHBoxLayout;
    m_workflowHeader = header;
    header->setContentsMargins(24, 12, 24, 8);
    auto *title = new QLabel(tr("Workflows"));
    title->setObjectName("workflowSectionTitle");
    header->addWidget(title);
    m_workflowSections = new QTabBar;
    m_workflowSections->setObjectName("workflowSections");
    m_workflowSections->setExpanding(false);
    m_workflowSections->setDrawBase(false);
    m_workflowSections->addTab(tr("Editor"));
    m_workflowSections->addTab(tr("Running"));
    m_workflowSections->addTab(tr("History"));
    header->addWidget(m_workflowSections);
    m_workflowSectionPicker = new QComboBox;
    m_workflowSectionPicker->setObjectName(QStringLiteral("workflowSectionPicker"));
    m_workflowSectionPicker->setAccessibleName(tr("Workflow section"));
    m_workflowSectionPicker->setStyleSheet(QStringLiteral("QComboBox { min-height: %1px; }").arg(dockpipe::ui::touchTarget));
    for (int index = 0; index < m_workflowSections->count(); ++index)
        m_workflowSectionPicker->addItem(m_workflowSections->tabText(index));

    connect(m_workflowSectionPicker, &QComboBox::currentIndexChanged, m_workflowSections, &QTabBar::setCurrentIndex);
    connect(m_workflowSections, &QTabBar::currentChanged, m_workflowSectionPicker, &QComboBox::setCurrentIndex);
    header->addWidget(m_workflowSectionPicker);
    m_workflowSectionPicker->hide();
    header->addStretch();
    auto *runLogs = new QPushButton(tr("Logs && remote jobs"));
    runLogs->setObjectName("workflowRunLogsButton");
    runLogs->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Terminal));
    header->addWidget(runLogs);
    connect(runLogs, &QPushButton::clicked, this, [this]() { openWorkflowRunLogs(); });
    root->addLayout(header);
    m_workflowViews = new QStackedWidget;
    m_workflowViews->setObjectName("workflowViews");
    m_workflowViews->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Ignored);
    root->addWidget(m_workflowViews, 1);
    m_workflowEditor = new WorkflowEditorWidget(m_settings.projectFolder,
        DockpipeChoices::preferredDockpipeBinary(m_settings.projectFolder), page);
    m_workflowViews->addWidget(m_workflowEditor);
    m_workflowRuns = new ExecutionExplorer;
    m_workflowViews->addWidget(m_workflowRuns);
    connect(m_workflowSections, &QTabBar::currentChanged, this, [this](int section) {
        m_workflowRuns->setHistory(section == 2);
        m_workflowRuns->setWorkdir(m_settings.projectFolder);
        m_workflowViews->setCurrentIndex(section == 0 ? 0 : 1);
        if (m_workspaceBar && m_stack->currentWidget() == m_advancedPage)
            m_workspaceBar->setVisible(section > 0);
        m_workflowRuns->setActive(section > 0 && m_advancedPage->isVisible());
    });
    connect(m_workflowEditor, &WorkflowEditorWidget::browseRequested, this, &MainWindow::openWorkflowPicker);
    connect(m_workflowEditor, &WorkflowEditorWidget::documentChanged, this, [this](const QString &path) {
        m_canvasContext = Context{};
        if (!path.isEmpty()) {
            m_canvasContext = Context::createNew();
            m_canvasContext.workdir = m_workflowEditor->workdir();
            if (m_canvasContext.workdir.isEmpty())
                m_canvasContext.workdir = QFileInfo(path).absolutePath();
            m_canvasContext.workflowFile = path;
            m_canvasContext.label = m_workflowEditor->workflowName();
            if (m_canvasContext.label.isEmpty())
                m_canvasContext.label = QFileInfo(path).completeBaseName();
            m_canvasContext.dockpipeBinary = DockpipeChoices::preferredDockpipeBinary(m_canvasContext.workdir);
        }
        if (path.isEmpty())
            setWorkflowConsoleVisible(false);
        refreshInlineConsole();
    });
    connect(m_workflowEditor, &WorkflowEditorWidget::workflowSaved, this, [this](const QString &) {
        startWorkflowCatalogDiscovery();
    });
    connect(m_workflowEditor, &WorkflowEditorWidget::runRequested, this, [this](const QString &) {
        onLaunch();
    });

    m_consolePanel = new CanvasPanel("output");
    m_consolePanel->setObjectName("workflowTerminalPanel");
    auto *consoleLayout = new QVBoxLayout(m_consolePanel);
    consoleLayout->setContentsMargins(16, 8, 16, 8);
    consoleLayout->setSpacing(6);
    auto *consoleTitleBar = new QWidget;
    consoleTitleBar->setObjectName("canvasOutputTitleBar");
    auto *consoleHeader = new QHBoxLayout(consoleTitleBar);
    consoleHeader->setContentsMargins(0, 0, 0, 0);
    static_cast<CanvasPanel *>(m_consolePanel)->setDragHandle(consoleTitleBar);
    m_consoleTitle = new QLabel(tr("Run output"));
    m_consoleTitle->setObjectName("consoleTitle");
    consoleHeader->addWidget(m_consoleTitle, 1);
    auto *stop = new QPushButton(tr("Stop"));
    auto *logs = new QPushButton(tr("Full logs"));
    auto *hide = new QPushButton(tr("Hide"));
    hide->setToolTip(tr("Hide output (Ctrl+` / ⌘`)"));
    for (auto *control : {stop, logs, hide})
        consoleHeader->addWidget(control);
    connect(stop, &QPushButton::clicked, this, &MainWindow::onStop);
    connect(logs, &QPushButton::clicked, this, &MainWindow::onOpenLogs);
    connect(hide, &QPushButton::clicked, this, [this]() { setWorkflowConsoleVisible(false); });
    consoleLayout->addWidget(consoleTitleBar);
    m_consoleMeta = new QLabel;
    m_consoleMeta->setObjectName("consoleMeta");
    m_consoleMeta->setTextFormat(Qt::PlainText);
    m_consoleMeta->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    consoleLayout->addWidget(m_consoleMeta);
    m_console = new QPlainTextEdit;
    m_console->setObjectName("inlineConsole");
    m_console->setReadOnly(true);
    m_console->setLineWrapMode(QPlainTextEdit::NoWrap);
    m_console->setFont(QFontDatabase::systemFont(QFontDatabase::FixedFont));
    m_console->setMaximumBlockCount(10000);
    m_console->setMinimumHeight(70);
    consoleLayout->addWidget(m_console, 1);
    auto *input = new QLineEdit;
    input->setObjectName("workflowRunInput");
    input->setPlaceholderText(tr("Send input to the running workflow…"));
    input->setFont(QFontDatabase::systemFont(QFontDatabase::FixedFont));
    consoleLayout->addWidget(input);
    connect(input, &QLineEdit::returnPressed, this, [this, input]() {
        Context *context = currentContext();
        if (context && m_sessions.isRunning(context->id)) {
            m_sessions.sendInput(context->id, input->text());
            input->clear();
        }
    });
    auto *bottomBar = new QFrame;
    bottomBar->setObjectName("workflowCanvasBar");
    auto *bottom = new QHBoxLayout(bottomBar);
    bottom->setContentsMargins(5, 5, 5, 5);
    m_consoleToggle = new QPushButton(tr("Output"));
    m_consoleToggle->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Terminal));
    m_consoleToggle->setObjectName("workflowConsoleToggle");
    m_consoleToggle->setCheckable(true);
    m_consoleToggle->setToolTip(tr("Toggle run output (Ctrl+` / ⌘`)"));
    connect(m_consoleToggle, &QPushButton::toggled, this, &MainWindow::setWorkflowConsoleVisible);
    bottom->addWidget(m_consoleToggle);
    auto *activity = new QPushButton(tr("Runs && logs"));
    activity->setObjectName("workflowActivityButton");
    activity->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Workflow));
    bottom->addWidget(activity);
    connect(activity, &QPushButton::clicked, this, [this]() { openWorkflowRunLogs(); });
    auto *shortcuts = new QPushButton;
    shortcuts->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Keyboard));
    shortcuts->setObjectName("workflowShortcuts");
    shortcuts->setAccessibleName(tr("Keyboard shortcuts"));
    shortcuts->setToolTip(tr("Keyboard shortcuts"));
    bottom->addWidget(shortcuts);
    connect(shortcuts, &QPushButton::clicked, this, [this]() {
        QMessageBox::information(this, tr("Canvas shortcuts"),
            tr("Ctrl / ⌘ + P     Switch workflow\nCtrl / ⌘ + S     Save workflow\nCtrl / ⌘ + `     Toggle output\n\nScroll to zoom · Drag the background to pan\nSelect a card to edit its properties"));
    });
    m_runTarget = new dockpipe::ui::MachineSelectionComboBox(tr("Run on"));
    m_runTarget->setObjectName("runTarget");
    m_runTarget->setAccessibleDescription(tr("Choose the computer with the shared machine selector."));
    m_runTarget->addItem(CanvasIcons::icon(CanvasIcons::Symbol::Monitor), tr("This computer"), QString());
    m_runTarget->setEnabled(false);
    bottom->addWidget(m_runTarget);
    m_workflowEditor->setConsoleWidgets(m_consolePanel, bottomBar);

    auto *toggleOutput = new QShortcut(QKeySequence(Qt::CTRL | Qt::Key_QuoteLeft), page);
    toggleOutput->setContext(Qt::WidgetWithChildrenShortcut);
    connect(toggleOutput, &QShortcut::activated, this, [this]() {
        setWorkflowConsoleVisible(m_consolePanel->isHidden());
    });
    auto *picker = new QShortcut(QKeySequence(Qt::CTRL | Qt::Key_P), page);
    picker->setContext(Qt::WidgetWithChildrenShortcut);
    connect(picker, &QShortcut::activated, this, &MainWindow::openWorkflowPicker);
    setupWorkflowPicker();
    m_basicLaunchingTimer = new QTimer(this);
    m_basicLaunchingTimer->setInterval(1000);
    connect(m_basicLaunchingTimer, &QTimer::timeout, this, [this]() {
        if (m_basicLaunchingContextId.isEmpty()) {
            m_basicLaunchingTimer->stop();
            return;
        }
        const bool stillRunning = m_sessions.isRunning(m_basicLaunchingContextId);
        const SessionInfo si = m_sessions.info(m_basicLaunchingContextId);
        if (!stillRunning || si.ready || si.status == SessionStatus::Failed || si.status == SessionStatus::Stopped) {
            m_basicLaunchingContextId.clear();
            m_basicLaunchingWorkflowId.clear();
            m_basicLaunchingTimer->stop();
            refreshSessionUi();
        }
    });

}

void MainWindow::updateWorkflowLayout(bool compact)
{
    if (!m_workflowHeader || m_workflowSectionPicker->isHidden() == !compact)
        return;

    m_workflowHeader->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
    m_workflowHeader->setContentsMargins(compact ? 8 : 24, compact ? 8 : 12, compact ? 8 : 24, 8);
    m_workflowSections->setVisible(!compact);
    m_workflowSectionPicker->setVisible(compact);
    auto *logs = m_advancedPage->findChild<QPushButton *>("workflowRunLogsButton");
    logs->setStyleSheet(compact ? QStringLiteral("QPushButton { min-height: %1px; }").arg(dockpipe::ui::touchTarget)
                                : QString());
}

void MainWindow::openWorkflowRunLogs(bool remote)
{
    if (!m_workflowRunLogs) {
        m_workflowRunLogs = new QDialog(this);
        m_workflowRunLogs->setObjectName("workflowRunLogs");
        m_workflowRunLogs->setWindowTitle(tr("Workflow logs & remote jobs"));
        m_workflowRunLogs->resize(1050, 700);
        auto *layout = new QVBoxLayout(m_workflowRunLogs);
        layout->setSizeConstraint(QLayout::SetNoConstraint);
        auto *scope = new QLabel(tr("Local logs are scoped to this workspace. Remote jobs includes all broker jobs."));
        scope->setWordWrap(true);
        layout->addWidget(scope);
        layout->addWidget(m_activityWidget);
        m_activityWidget->show();
        m_activityWidget->setWorkspaceFilter(true);
    }
    m_activityWidget->setWorkdir(m_settings.projectFolder);
    m_activityWidget->refreshLocal();
    if (remote)
        m_activityWidget->showRemoteJobs();
    m_workflowRunLogs->resize(m_workflowRunLogs->size().boundedTo((size() - QSize(24, 48)).expandedTo(QSize(1, 1))));
    m_workflowRunLogs->show();
    m_workflowRunLogs->raise();
    m_workflowRunLogs->activateWindow();
}

void MainWindow::setupWorkflowPicker()
{
    auto *picker = new dockpipe::ui::ContentDialog(this, tr("Workflows"));
    m_workflowPicker = picker;
    picker->setObjectName("workflowPicker");
    m_recentWorkflowKeys = QSettings().value("workflowStudio/recentWorkflows").toStringList().mid(0, 12);

    auto *body = new QWidget;
    auto *pickerLayout = new QVBoxLayout(body);
    pickerLayout->setContentsMargins(0, 0, 0, 0);
    pickerLayout->setSpacing(12);

    m_search = new QLineEdit(body);
    m_search->setObjectName(QStringLiteral("surfaceSearch"));
    m_search->setClearButtonEnabled(true);
    const QString searchPrompt = QCoreApplication::translate("ExecutionExplorer", "Search workflows or tasks…");
    m_search->setAccessibleName(searchPrompt);
    m_search->setAccessibleDescription(tr("Search workflows by label, folder, workflow, resolver…"));
    m_search->setPlaceholderText(searchPrompt);
    m_search->addAction(CanvasIcons::icon(CanvasIcons::Symbol::Search), QLineEdit::LeadingPosition);
    connect(m_search, &QLineEdit::textChanged, this, &MainWindow::onAdvancedSearchChanged);
    pickerLayout->addWidget(m_search);

    m_advancedSearchTimer = new QTimer(this);
    m_advancedSearchTimer->setSingleShot(true);
    m_advancedSearchTimer->setInterval(120);
    connect(m_advancedSearchTimer, &QTimer::timeout, this, &MainWindow::applyAdvancedContextFilter);

    auto *listPanel = new QFrame;
    listPanel->setObjectName(QStringLiteral("listPanel"));
    auto *listOuter = new QVBoxLayout(listPanel);
    listOuter->setContentsMargins(0, 0, 0, 0);

    m_list = new QListWidget(listPanel);
    dockpipe::ui::styleInventoryList(*m_list, dockpipe::ui::InventoryListStyle::Embedded);
    m_list->setObjectName("workflowPickerList");
    // Qt places index widgets inside the styled item content rectangle.
    // The row widget owns the insets so its text stays centered in the painted row.
    m_list->setStyleSheet(QStringLiteral(
        "QListWidget#workflowPickerList { padding: 0; }"
        "QListWidget#workflowPickerList::item { margin: 0; padding: 0; border: none; }"));
    m_list->setFrameShape(QFrame::NoFrame);
    m_list->setSpacing(0);
    m_list->setMouseTracking(true);
    m_list->setItemDelegate(new WorkflowPickerRows(m_list));

    m_emptyState = new QFrame;
    m_emptyState->setObjectName(QStringLiteral("emptyState"));
    auto *emptyLay = new QVBoxLayout(m_emptyState);
    emptyLay->setContentsMargins(28, 36, 28, 36);
    emptyLay->setSpacing(8);
    m_emptyTitle = new QLabel(tr("No workflows yet"));
    m_emptyTitle->setObjectName(QStringLiteral("emptyTitle"));
    m_emptyTitle->setAlignment(Qt::AlignCenter);
    m_emptyBody = new QLabel(
        tr("Open a project folder with File → Open project folder."));
    m_emptyBody->setObjectName(QStringLiteral("emptyBody"));
    m_emptyBody->setWordWrap(true);
    m_emptyBody->setAlignment(Qt::AlignCenter);
    emptyLay->addWidget(m_emptyTitle);
    emptyLay->addWidget(m_emptyBody);

    listOuter->addWidget(m_emptyState, 1);
    listOuter->addWidget(m_list, 1);
    m_emptyState->hide();
    m_list->hide();

    auto *browser = new dockpipe::ui::ResponsivePanes;
    browser->tabBar()->setObjectName("workflowPickerPanes");
    browser->addPane(listPanel, tr("Workflows"));
    auto *previewPanel = new QFrame;
    previewPanel->setObjectName("workflowPreviewPanel");
    auto *previewLayout = new QVBoxLayout(previewPanel);
    previewLayout->setSpacing(10);
    auto *previewScroll = new QScrollArea;
    previewScroll->setObjectName("workflowPreviewScroll");
    previewScroll->setFrameShape(QFrame::NoFrame);
    previewScroll->setWidgetResizable(true);
    previewScroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    auto *previewContent = new QWidget;
    auto *previewDetails = new QVBoxLayout(previewContent);
    previewDetails->setContentsMargins(0, 0, 0, 0);
    previewDetails->setSpacing(2);
    m_workflowPreview = new QLabel;
    m_workflowPreview->setObjectName("workflowPreview");
    m_workflowPreview->setWordWrap(true);
    m_workflowPreview->setTextFormat(Qt::RichText);
    m_workflowPreview->setAlignment(Qt::AlignTop | Qt::AlignLeft);
    m_workflowPreview->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_workflowPreview->setMargin(0);
    previewDetails->addWidget(m_workflowPreview);

    m_hint = new QLabel;
    m_hint->setObjectName(QStringLiteral("hintText"));
    m_hint->setTextFormat(Qt::PlainText);
    m_hint->setTextInteractionFlags(Qt::TextSelectableByMouse);
    m_hint->setWordWrap(true);
    m_hint->hide();
    previewDetails->addWidget(m_hint);
    previewDetails->addStretch();
    previewScroll->setWidget(previewContent);
    previewScroll->viewport()->setAutoFillBackground(false);
    previewContent->setAutoFillBackground(false);
    previewLayout->addWidget(previewScroll, 1);

    auto *targetLayout = new QHBoxLayout;
    targetLayout->setSpacing(10);
    auto *targetLabel = new QLabel(tr("Run on"));
    targetLabel->setObjectName(QStringLiteral("sectionTitle"));
    targetLabel->setToolTip(tr("The selected computer needs the tools and platform required by this workflow."));
    targetLayout->addWidget(targetLabel);
    m_pickerTarget = new dockpipe::ui::MachineSelectionComboBox(tr("Run on"));
    m_pickerTarget->setObjectName("workflowPickerTarget");
    m_pickerTarget->setEnabled(false);
    m_pickerTarget->setAccessibleDescription(tr("Use the shared machine or choose a worker for this workflow."));
    m_pickerTarget->addItem(m_runTarget->currentText());
    connect(m_pickerTarget, &QComboBox::currentIndexChanged, this, &MainWindow::updateWorkflowPreview);
    targetLabel->setBuddy(m_pickerTarget);
    targetLayout->addWidget(m_pickerTarget, 1);
    previewLayout->addLayout(targetLayout);
    browser->addPane(previewPanel, tr("Details"));
    browser->setExpandedSizes({344, 540});
    pickerLayout->addWidget(browser, 1);
    auto *footer = new QWidget;
    auto *buttons = new QGridLayout(footer);
    buttons->setContentsMargins(0, 0, 0, 0);
    auto *file = new QPushButton(tr("Open YAML file…"), picker);
    file->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Folder));
    auto *refresh = new QPushButton(tr("Refresh"), picker);
    auto *cancel = new QPushButton(tr("Cancel"));
    auto *open = new QPushButton(tr("Edit on canvas"));
    m_pickerEdit = open;
    open->setObjectName("openWorkflowOnCanvas");
    m_pickerRun = new QPushButton(tr("Run"));
    m_pickerRun->setObjectName("runPickedWorkflow");
    m_pickerRun->setProperty("dialogPrimary", true);
    m_pickerRun->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Play));
    // Search Enter must never execute a workflow accidentally.
    for (auto *control : {file, refresh, cancel, open, m_pickerRun})
        control->setAutoDefault(false);
    m_pickerClone = new QPushButton(tr("Clone to workflows"), picker);
    m_pickerClone->setObjectName("clonePickedWorkflow");
    m_pickerClone->setAutoDefault(false);
    connect(m_pickerClone, &QPushButton::clicked, this, [this]() {
        if (const auto *selected = currentAdvancedDisplayContext())
            cloneWorkflow(selected->workflow);
    });
    auto *actions = new QPushButton(tr("More actions"));
    actions->setAutoDefault(false);
    auto *actionsMenu = new QMenu(actions);
    actionsMenu->setStyleSheet(QStringLiteral("QMenu::item { min-height: %1px; }").arg(dockpipe::ui::touchTarget));
    connect(actionsMenu, &QMenu::aboutToShow, this, [actionsMenu, file, refresh, clone = m_pickerClone] {
        actionsMenu->clear();
        for (auto *button : {file, refresh, clone}) {
            if (button == clone && !button->property("workflowCloneAvailable").toBool())
                continue;

            auto *action = actionsMenu->addAction(button->text(), button, &QPushButton::click);
            action->setEnabled(button->isEnabled());
        }
    });
    actions->setMenu(actionsMenu);
    picker->setContent(body, footer, 960);
    picker->setCompactLayout([this, buttons, browser, previewLayout, file, refresh, cancel, open, actions](bool compact) {
        m_workflowPicker->setProperty("compactWorkflowPicker", compact);
        const int controlHeight = compact ? dockpipe::ui::touchTarget : 0;
        // Qt applies this height inside the padding and border.
        const QString buttonStyle = compact
            ? QStringLiteral("QPushButton { min-height: %1px; padding: 4px 10px; }").arg(controlHeight - 10)
            : QString();
        for (auto *button : {file, refresh, cancel, open, m_pickerRun, m_pickerClone, actions}) {
            buttons->removeWidget(button);
            button->setStyleSheet(buttonStyle);
        }
        // The splitter can shrink, but the picker still needs a usable list and preview.
        browser->setMinimumHeight(compact ? 336 : 376);
        m_pickerTarget->setMinimumHeight(controlHeight);
        m_search->setMinimumHeight(controlHeight);
        const int previewInset = compact ? 12 : 16;
        previewLayout->setContentsMargins(previewInset, previewInset, previewInset, previewInset);
        file->setVisible(!compact);
        refresh->setVisible(!compact);
        m_pickerClone->setVisible(!compact && m_pickerClone->property("workflowCloneAvailable").toBool());
        actions->setVisible(compact);
        buttons->setColumnStretch(2, compact ? 0 : 1);
        if (compact) {
            buttons->addWidget(actions, 0, 0);
            buttons->addWidget(cancel, 0, 1);
            buttons->addWidget(open, 1, 0);
            buttons->addWidget(m_pickerRun, 1, 1);
        } else {
            buttons->addWidget(file, 0, 0);
            buttons->addWidget(refresh, 0, 1);
            buttons->addWidget(cancel, 0, 3);
            buttons->addWidget(m_pickerClone, 0, 4);
            buttons->addWidget(open, 0, 5);
            buttons->addWidget(m_pickerRun, 0, 6);
        }
    });
    connect(file, &QPushButton::clicked, this, [this] {
        const auto generation = m_workflowPickerGeneration;
        auto *chooser = new QFileDialog(m_workflowPicker, tr("Open workflow"),
            m_settings.projectFolder, tr("Workflow YAML (*.yml *.yaml)"));
        chooser->setFileMode(QFileDialog::ExistingFile);
        chooser->setAttribute(Qt::WA_DeleteOnClose);
        connect(chooser, &QFileDialog::fileSelected, this, [this, generation](const QString &path) {
            m_workflowEditor->openWorkflowAsync(path, [this, generation](bool opened) {
                if (opened && generation == m_workflowPickerGeneration && m_workflowPicker->isVisible())
                    m_workflowPicker->accept();
            });
        });
        chooser->QDialog::open();
    });
    connect(picker, &QDialog::finished, this, [this] { refreshInlineConsole(); });
    connect(refresh, &QPushButton::clicked, this, &MainWindow::startWorkflowCatalogDiscovery);
    connect(cancel, &QPushButton::clicked, m_workflowPicker, &QDialog::reject);
    connect(open, &QPushButton::clicked, this, &MainWindow::openPickedWorkflow);
    connect(m_pickerRun, &QPushButton::clicked, this, &MainWindow::runPickedWorkflow);
    connect(m_list, &QListWidget::currentItemChanged, this, [this]() { updateWorkflowPreview(); });
    connect(m_list, &QListWidget::itemActivated, browser, [browser] { browser->showPane(1); });
    connect(m_list, &QListWidget::itemClicked, browser, [browser] {
        if (!browser->tabBar()->isHidden())
            browser->showPane(1);
    });
    connect(m_search, &QLineEdit::textEdited, browser, [browser] { browser->showPane(0); });
    connect(m_search, &QLineEdit::returnPressed, m_list, qOverload<>(&QWidget::setFocus));
    updateWorkflowPreview();

}

void MainWindow::openWorkflowPicker()
{
    if (m_workflowPicker->isVisible())
        return;

    ++m_workflowPickerGeneration;
    auto *opener = focusWidget();
    m_pickerTarget->setCurrentIndex(0);
    updateWorkspaceMachineLabels();
    if (!m_preferredConnectionGroup.isEmpty()) {
        const int index = m_pickerTarget->findData(QJsonObject{{"group", m_preferredConnectionGroup}});
        m_preferredConnectionGroup.clear();
        if (index >= 0)
            m_pickerTarget->setCurrentIndex(index);
    }
    if (m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked)
        refreshWorkspaceMachines();
    startWorkflowCatalogDiscovery();
    updateWorkflowPreview();
    const QSize available = (size() - QSize(24, 48)).expandedTo(QSize(1, 1));
    m_workflowPicker->setMaximumSize(QSize(960, 650).boundedTo(available));
    m_workflowPicker->openFor(opener, m_search, dockpipe::ui::ContentDialog::Lifetime::Reusable);
    m_search->selectAll();
}

void MainWindow::openPickedWorkflow()
{
    const Context *selected = currentAdvancedDisplayContext();
    if (!selected)
        return;
    const Context context = *selected;
    const WorkflowMeta meta = findWorkflowMeta(context.workdir, context.workflow, context.workflowFile);
    if (meta.source == "vscode") {
        cloneWorkflow(meta.workflowId);
        return;
    }
    const QString path = context.workflowFile.isEmpty() ? meta.configPath : context.workflowFile;
    if (path.isEmpty()) {
        auto *message = new QMessageBox(QMessageBox::Information, tr("Workflow source unavailable"),
            tr("This workflow does not expose its YAML source. Refresh the catalog or open a YAML file."),
            QMessageBox::Ok, m_workflowPicker);
        message->setAttribute(Qt::WA_DeleteOnClose);
        message->QDialog::open();
        return;
    }
    const auto generation = m_workflowPickerGeneration;
    m_workflowEditor->openWorkflowAsync(path, [this, generation](bool opened) {
        if (opened && generation == m_workflowPickerGeneration && m_workflowPicker->isVisible())
            m_workflowPicker->accept();
    });
}

void MainWindow::setWorkflowConsoleVisible(bool visible)
{
    m_workflowEditor->setConsoleVisible(visible);
    const QSignalBlocker blocker(m_consoleToggle);
    m_consoleToggle->setChecked(visible);

}

Context *MainWindow::activeWorkflowContext()
{
    return m_canvasContext.workflowFile.isEmpty() ? nullptr : &m_canvasContext;
}

void MainWindow::setWorkflowWorkspaceAsync(const QString &workdir, std::function<void(bool)> completion)
{
    if (m_workspaceMachineMenu && !m_workspaceMachineMenu->currentTarget().isEmpty()) {
        if (property("workspaceChangePending").toBool() || property("leaveConfirmationPending").toBool()) {
            completion(false);
            return;
        }
        // Workflow sources keep their local workspace. The shared remote target
        // must not become a local Files/Git target when source projects change.
        setProperty("workspaceChangePending", true);
        m_workflowEditor->setWorkspaceAsync(workdir, DockpipeChoices::preferredDockpipeBinary(workdir),
            [this, completion = std::move(completion)](bool accepted) {
                setProperty("workspaceChangePending", false);
                completion(accepted);
            });
        return;
    }
    if (property("workspaceChangePending").toBool() || property("leaveConfirmationPending").toBool()) {
        completion(false);
        return;
    }
    if (m_projectGit && m_projectGit->busy()) {
        statusBar()->showMessage(tr("Wait for the Git action to finish, or cancel it in Git before changing projects."), 8000);
        completion(false);
        return;
    }
    setProperty("workspaceChangePending", true);
    const QPointer<MainWindow> guard(this);
    auto filesFinished = [guard, workdir, completion = std::move(completion)](bool accepted) mutable {
        if (!guard)
            return;
        if (!accepted) {
            guard->setProperty("workspaceChangePending", false);
            completion(false);
            return;
        }
        auto workflowFinished = [guard, workdir, completion = std::move(completion)](bool accepted) mutable {
            if (!guard)
                return;
            if (!accepted) {
                guard->setProperty("workspaceChangePending", false);
                completion(false);
                return;
            }
            auto switched = [guard, workdir, completion = std::move(completion)](bool accepted) {
                if (!guard)
                    return;
                if (accepted && guard->m_projectGit)
                    guard->m_projectGit->setWorkdir(workdir);
                guard->setProperty("workspaceChangePending", false);
                completion(accepted);
            };
            if (guard->m_projectFiles)
                guard->m_projectFiles->setRootAsync(workdir, std::move(switched));
            else
                switched(true);
        };
        if (guard->m_workflowEditor)
            guard->m_workflowEditor->setWorkspaceAsync(workdir, DockpipeChoices::preferredDockpipeBinary(workdir),
                                                      std::move(workflowFinished));
        else
            workflowFinished(true);
    };
    auto gitFinished = [guard, filesFinished = std::move(filesFinished)](bool accepted) mutable {
        if (!guard)
            return;
        if (!accepted) {
            filesFinished(false);
            return;
        }
        if (guard->m_projectFiles)
            guard->m_projectFiles->confirmLeaveAsync(std::move(filesFinished));
        else
            filesFinished(true);
    };
    if (m_projectGit)
        m_projectGit->confirmLeaveAsync(std::move(gitFinished));
    else
        gitFinished(true);
}

void MainWindow::updateWorkflowPreview()
{
    if (!m_workflowPreview || !m_pickerRun || !m_pickerEdit)
        return;
    const Context *selected = currentAdvancedDisplayContext();
    bool unavailable = property("workspaceMachineCommitFailed").toBool();
    if (m_workspaceMachineMenu) {
        const auto delivery = m_pickerTarget->currentData().toJsonObject();
        const auto group = delivery.isEmpty() ? m_workspaceMachineMenu->currentGroup()
            : delivery.value("group").toString();
        const auto target = delivery.isEmpty() ? m_workspaceMachineMenu->currentTarget() : delivery;
        const auto root = delivery.isEmpty() ? m_workspaceMachineMenu->currentRoot() : QString();
        bool present = false;
        if (!delivery.isEmpty() || !group.isEmpty())
            unavailable = m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked;
        if (!group.isEmpty()) {
            present = !connectionGroup(group).value("online").toArray().isEmpty();
        } else {
            for (const auto &entry : m_workspaceMachineMenu->catalog()) {
                const auto catalog = entry.toObject();
                if (catalog.value("target").toObject() != target)
                    continue;
                present = root.isEmpty();
                for (const auto &grant : catalog.value("roots").toArray())
                    present = present || grant.toObject().value("id").toString() == root;
            }
        }
        unavailable = unavailable || ((!target.isEmpty() || !group.isEmpty()) && !present);
    }
    m_pickerRun->setEnabled(selected && !unavailable && !m_advancedDiscoveryLoading);
    const WorkflowMeta selectedMeta = selected
        ? findWorkflowMeta(selected->workdir, selected->workflow, selected->workflowFile) : WorkflowMeta{};
    m_pickerRun->setEnabled(m_pickerRun->isEnabled() && selectedMeta.supported);
    m_pickerRun->setToolTip(selectedMeta.catalogDescription());
    m_pickerEdit->setEnabled(selected && selectedMeta.source != "vscode");
    const bool cloneable = selected && selectedMeta.cloneable;
    m_pickerClone->setProperty("workflowCloneAvailable", cloneable);
    m_pickerClone->setVisible(cloneable && !m_workflowPicker->property("compactWorkflowPicker").toBool());
    m_pickerClone->setEnabled(!m_workflowCloneBusy);
    m_hint->setVisible(selected);
    if (!selected) {
        m_workflowPreview->setText(tr("<h3>Select a workflow</h3><p>Review its purpose and inputs here, then choose Run or Edit on canvas.</p>"));
        return;
    }
    const QString title = selectedMeta.displayName.isEmpty() ? selected->label : selectedMeta.displayName;
    const QString description = selectedMeta.catalogDescription();
    QString text = QStringLiteral("<body style='font-weight:400'><h2 style='margin:0 0 7px; font-weight:600'>%1</h2>")
        .arg(title.toHtmlEscaped());
    if (!description.isEmpty()) {
        text += QStringLiteral("<p style='margin:0 0 12px'>%1</p>")
            .arg(description.toHtmlEscaped().replace(QLatin1Char('\n'), QStringLiteral("<br>")));
    }

    if (unavailable) {
        text += QStringLiteral("<p style='margin:0 0 12px; font-weight:600'>%1</p>")
            .arg(tr("This run target is unavailable. Choose another computer or reconnect it in Environments.").toHtmlEscaped());
    }

    text += QStringLiteral("<p style='margin:0 0 4px; font-weight:600'>%1</p>").arg(tr("Inputs").toHtmlEscaped());
    if (selectedMeta.inputs.isEmpty()) {
        text += QStringLiteral("<p style='margin:0 0 12px'>%1</p>")
            .arg(tr("No declared inputs. The workflow may prompt while running.").toHtmlEscaped());
    } else {
        text += QStringLiteral("<ul style='margin-top:0'>");
        for (const auto &input : selectedMeta.inputs) {
            text += "<li><b>" + input.fieldName.toHtmlEscaped() + "</b>";
            if (!input.description.isEmpty())
                text += " — " + input.description.toHtmlEscaped();
            text += "</li>";
        }
        text += QStringLiteral("</ul><p style='margin:4px 0 12px'>%1</p>")
            .arg(tr("Required values are requested before launch. Saved values are reused.").toHtmlEscaped());
    }

    text += QStringLiteral("<p style='margin:0; font-weight:600'>%1</p></body>").arg(tr("Workspace").toHtmlEscaped());
    m_workflowPreview->setText(text);
    m_hint->setText(selected->workdir);
}

void MainWindow::runPickedWorkflow()
{
    const Context *selected = currentAdvancedDisplayContext();
    if (!selected)
        return;
    const Context context = *selected;
    m_pickerRun->setEnabled(false);
    const auto delivery = m_pickerTarget->currentData().toJsonObject();
    const auto group = delivery.value("group").toString();
    const auto generation = m_workflowPickerGeneration;
    const QPointer<QDialog> picker = m_workflowPicker;
    const auto complete = [this, picker, generation](bool started) {
        if (!picker || generation != m_workflowPickerGeneration || !picker->isVisible())
            return;

        if (started)
            picker->accept();
        updateWorkflowPreview();
    };
    if (!group.isEmpty()) {
        launchConnectionGroup(context, group, complete);
    } else if (delivery.isEmpty()) {
        launchWorkflow(context, complete);
    } else {
        launchWorkflow(context, delivery, {}, {}, {}, complete);
    }
}

void MainWindow::launchConnectionGroup(const Context &context, const QString &group,
                                       WorkflowLaunchCompletion completion)
{
    const auto online = connectionGroup(group).value("online").toArray();
    if (online.isEmpty() || m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked) {
        QMessageBox::information(this, tr("Run target unavailable"),
            tr("No machines in this blue/green target are available. Refresh machines and try again."));
        if (completion)
            completion(false);
        return;
    }

    if (online.size() == 1)
        return launchWorkflow(context, online.first().toObject(), {}, group, {}, std::move(completion));

    auto *dialog = new dockpipe::ui::ContentDialog(this, tr("Choose a machine"));
    auto *body = new QWidget;
    auto *layout = new QVBoxLayout(body);
    auto *choice = new QComboBox;
    choice->setAccessibleName(group);
    for (const auto &entry : online) {
        const auto candidate = entry.toObject();
        choice->addItem(candidate.value("node").toString(), candidate);
    }
    layout->addWidget(choice);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel);
    connect(buttons, &QDialogButtonBox::accepted, dialog, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
    connect(dialog, &QDialog::finished, this,
            [this, context, group, choice, completion = std::move(completion)](int result) {
        if (result == QDialog::Accepted) {
            const auto target = choice->currentData().toJsonObject();
            launchWorkflow(context, target, {}, group, target.value("node").toString(), completion);
        } else if (completion) {
            completion(false);
        }
    });
    dialog->setContent(body, buttons, 400);
    dialog->openFor(QApplication::focusWidget(), choice);
}

void MainWindow::cloneWorkflow(const QString &workflowId)
{
    if (m_workflowCloneBusy)
        return;
    const QString workdir = m_settings.projectFolder;
    const WorkflowMeta meta = findWorkflowMeta(workdir, workflowId, QString());
    if (!meta.cloneable)
        return;
    m_workflowCloneBusy = true;
    updateWorkflowPreview();
    auto *command = new RemoteCommand(this);
    auto diagnostics = std::make_shared<QString>();
    connect(command, &RemoteCommand::output, this, [diagnostics](const QString &text) {
        constexpr qsizetype maximumDiagnosticCharacters = 65536;
        if (diagnostics->size() < maximumDiagnosticCharacters)
            diagnostics->append(text.left(maximumDiagnosticCharacters - diagnostics->size()));
    });
    const QStringList arguments{"workflow", "clone", workflowId, "--workdir", workdir, "--format", "json"};
    command->run(DockpipeChoices::preferredDockpipeBinary(workdir), arguments,
        [this, command, workdir, diagnostics](bool success, const QByteArray &output) {
            command->deleteLater();
            m_workflowCloneBusy = false;
            const QJsonDocument document = QJsonDocument::fromJson(output);
            const QString path = document.object().value("config_path").toString();
            if (!success || path.isEmpty()) {
                QMessageBox::warning(this, tr("Clone failed"),
                    diagnostics->isEmpty() ? tr("Dockpipe could not clone this workflow.") : *diagnostics);
            } else {
                statusBar()->showMessage(tr("Cloned workflow to %1").arg(path), 10000);
                if (m_settings.projectFolder == workdir)
                    startWorkflowCatalogDiscovery();
            }
            updateWorkflowPreview();
        });
}
