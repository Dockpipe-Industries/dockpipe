#pragma once

#include "Context.h"
#include "ContextStore.h"
#include "LauncherSettings.h"
#include "SessionManager.h"
#include "WorkflowCatalogData.h"
#include "DashboardStore.h"

#include <QFutureWatcher>
#include <QHash>
#include <QJsonArray>
#include <QSet>
#include <QMainWindow>
#include <QPointer>
#include <QSystemTrayIcon>
#include <functional>

class QCloseEvent;
class QMenu;
class QListWidget;
class WorkspaceNavigationList;
class QListWidgetItem;
class QLabel;
class QLineEdit;
class QPlainTextEdit;
class QFrame;
class QStackedWidget;
class WorkspaceSplitView;
class QTabWidget;
class QTabBar;
class QAction;
class QActionGroup;
class BasicModeWidget;
class BrowserWidget;
class RemoteBrowserWidget;
class TerminalWidget;
class WorkspaceMachineMenu;
class QHBoxLayout;
class BrowserLinkRouter;
class DashboardPage;
class DashboardWidgetFactory;
class QPushButton;
class DockerObservabilityWidget;
class QTimer;
class QComboBox;
class RemoteWidget;
class RemoteDesktopWidget;
class RemoteAccessMonitor;
class RemoteWorkflowMonitor;
class NotificationBell;
class ActivityWidget;
class ExecutionExplorer;
class WorkflowEditorWidget;
class ProjectFilesWidget;
class ProjectGitWidget;
class QDialog;
class QSplitter;
class QBoxLayout;
class QResizeEvent;
class LauncherWorkspaceSurface;
class PackageSurfacePage;
class EnvironmentsPage;
class NativeHostConnection;
class LauncherLock;

namespace dockpipe::ui {
class ContentDialog;
}

struct AsyncWorkflowCatalogResult {
    QString workdir;
    QString repoRoot;
    WorkflowCatalogData catalog;
};

class MainWindow : public QMainWindow {
#ifdef DOCKPIPE_ENABLE_QUALIFICATION
    friend class PackageDisplayQualification;
#endif
    Q_OBJECT
public:
    explicit MainWindow(QWidget *parent = nullptr);
    ~MainWindow() override;
    void setVisible(bool visible) override;

signals:
    void restartRequested();

protected:
    void paintEvent(QPaintEvent *event) override;
    void closeEvent(QCloseEvent *event) override;
    void changeEvent(QEvent *event) override;
    void resizeEvent(QResizeEvent *event) override;

private slots:
    void onLaunch();
    void onRelaunch();
    void onStop();
    void onStopAllForRepo();
    void onOpenLogs();
    void onOpenFolder();
    void onTrayActivate(QSystemTrayIcon::ActivationReason reason);
    void restoreLauncherWindow();
    void onSessionChanged();
    void rebuildUi();

    void onFileOpenProject();
    void onRefreshAppList();
    void onViewBasic();
    void onViewAdvanced();
    void onViewIconGrid();
    void onViewCompactList();
    void onOpenSettings();
    void onManagePackages();
    void onBasicLaunch(const QString &workflowId);
    void onBasicConfigure(const QString &workflowId);
    void cloneWorkflow(const QString &workflowId);
    void onBasicBackHome();
    void onBasicOpenRecent(const QString &absPath);
    void onBasicContinueLast();
    void activateHome();
    void onAbout();
    void onDismissThirdPartyDisclaimer();
    void onRestoreThirdPartyDisclaimer();
    void onAdvancedSearchChanged(const QString &text);
    void onSessionOutput(const QString &contextId, const QString &text);
    void onSessionPrompt(const QString &contextId, const QString &payload, quint64 promptId);

private:
    void setupMenuBar();
    void selectPage(int page);
    int selectedPage() const;
    void setupDashboards();
    void syncPackageSurfaces(const QVector<ResolverMeta> &providers);
    void removePackageSurface(const QString &id);
    void setPackagePageEnabled(const QString &id, bool enabled);
    QMenu *m_packagePagesMenu = nullptr;
    static SessionLaunchOptions workflowLaunchOptions(const WorkflowMeta &meta);
    bool launchPackageAwareContext(const Context &context, const SessionLaunchOptions &options,
        bool showDestination = true);
    void launchSurfaceWorkflow(const QString &workflowId, const QString &surfaceId,
                               const QString &actionId, const QString &resourceId);
    QVector<ResolverMeta> m_surfaceLaunchProviders;
    QMap<QString, QPointer<PackageSurfacePage>> m_surfacePages;
    void applyDefaultDashboardVisibility();
    void applyTilingAvailability();
    void createDashboard();
    void addDashboardNavigation(const DashboardDefinition &definition);
    void ensureDashboard(int page);
    void renameDashboard(const QString &id);
    void removeDashboard(const QString &id);
    QVector<DashboardDefinition> dashboardSnapshots() const;
    bool persistDashboards();
    void confirmDashboardCloseAsync(std::function<void(bool)> completion);
    void releaseDashboardWindows();
    void toggleDashboardFullscreen();
    void updateDashboardFullscreen();
    void updateStatusBarVisibility();
    void ensureBrowser();
    void ensureTerminal();
    void setupSideViews(QBoxLayout *workspaceLayout);
    void updateSideFocusActions();
    void showSideView(int page);
    void updateWorkspaceToolActivity(int page);
    void refreshWorkspaceResources();
    void refreshTerminalRemoteContainers();
    void openRemoteContainerExec(const QJsonObject &catalog, const QString &container, const QString &shell);
    void setupWorkspaceMachineMenu(QHBoxLayout *layout);
    void refreshWorkspaceMachines();
    void refreshConnectionGroups();
    void openConnectionGroups();
    void showConnectionGroups();
    QJsonObject connectionGroup(const QString &name) const;
    void chooseWorkspaceMachine(const QJsonObject &target, const QString &root, const QString &group = {});
    void updateWorkspaceMachineLabels();
    void updateWorkspaceMachineAccess();
    QJsonObject currentSharedMachineCatalog() const;
    void ensureCockpit();
    void applyCockpitAvailability();
    bool saveSettings(const LauncherSettings &settings);
    void offerLanguageRestart();
    void confirmQuitAsync(std::function<void(bool)> completion);
    bool canQuitWhileLocked() const;
    void openSettings(bool showSecurity);
    void setupAdvancedPage(QWidget *page);
    void updateWorkflowLayout(bool compact);
    void openWorkflowRunLogs(bool remote = false);
    void setupWorkflowPicker();
    void openWorkflowPicker();
    void openPickedWorkflow();
    void runPickedWorkflow();
    void updateWorkflowPreview();
    using WorkflowLaunchCompletion = std::function<void(bool)>;
    void launchWorkflow(const Context &display, WorkflowLaunchCompletion completion = {});
    void launchConnectionGroup(const Context &display, const QString &group,
                               WorkflowLaunchCompletion completion = {});
    void launchWorkflow(const Context &display, const QJsonObject &target, const QString &root,
                        const QString &group = {}, const QString &groupMember = {},
                        WorkflowLaunchCompletion completion = {});
    void launchResolvedWorkflow(const Context &display, const QJsonObject &target, const QString &root,
                                const QString &group, const QString &groupMember, const WorkflowMeta &meta,
                                WorkflowLaunchCompletion completion);
    void rememberWorkflowRun(const Context &context);
    void setWorkflowConsoleVisible(bool visible);
    void setWorkflowWorkspaceAsync(const QString &workdir, std::function<void(bool)> completion);
    void quitLauncher();
    bool showLockScreenIfLocked();
    Context *activeWorkflowContext();
    void applyUiMode();
    void clearContextList();
    void rebuildAdvancedContextList();
    void applyAdvancedContextFilter();
    void updateBasicPage();
    void refreshSessionUi();
    bool hasContext(const Context &c) const;
    Context *findContext(const QString &workdir, const QString &workflow, const QString &workflowFile);
    Context *ensureBasicWorkflowContext(const QString &workflowId);
    WorkflowMeta findWorkflowMeta(const QString &workdir, const QString &workflowId, const QString &workflowFile) const;
    void configureContextForWorkflow(Context &ctx, const WorkflowMeta &meta, bool forceDialog,
                                     std::function<void(Context *)> completion = {});
    bool openWorkflowConfig(const WorkflowMeta &meta);
    Context *findStoredContextForDisplay(const Context &display);
    Context *ensureStoredContextForDisplay(const Context &display);
    Context *currentAdvancedDisplayContext();
    Context *currentContext();
    QListWidgetItem *currentItem();
    void setupTray();
    void setupDisclaimerBar();
    void applyContextMenu(QListWidgetItem *item, const QPoint &globalPos);
    void refreshInlineConsole();
    void appendInlineConsole(const QString &text);
    QString currentContextCommandLine() const;
    void startAdvancedContextDiscovery();
    void startBasicAppDiscovery();
    void startWorkflowCatalogDiscovery();
    void applyWorkflowCatalogResult(const AsyncWorkflowCatalogResult &result);

    ContextStore m_store;
    SessionManager m_sessions;
    LauncherSettings m_settings;

    WorkspaceNavigationList *m_navigation = nullptr;
    QFrame *m_navigationRail = nullptr;
    QPushButton *m_compactNavigation = nullptr;
    QBoxLayout *m_workspaceBarLayout = nullptr;
    QLabel *m_workspaceBarLabel = nullptr;
    void updateWorkspaceLayout(bool dashboardFullscreen);
    QComboBox *m_runTarget = nullptr;
    RemoteDesktopWidget *m_remoteDesktopWidget = nullptr;
    RemoteWidget *m_remoteWidget = nullptr;
    RemoteAccessMonitor *m_remoteAccess = nullptr;
    RemoteWorkflowMonitor *m_remoteWorkflows = nullptr;
    NotificationBell *m_notifications = nullptr;
    ActivityWidget *m_activityWidget = nullptr;
    ExecutionExplorer *m_executionExplorer = nullptr;
    NativeHostConnection *m_nativeHost = nullptr;
    QTabWidget *m_executionTabs = nullptr;
    QStackedWidget *m_stack = nullptr;
    WorkspaceSplitView *m_splitView = nullptr;
    QWidget *m_sideViewButton = nullptr;
    QAction *m_focusSideBrowser = nullptr;
    QAction *m_switchTerminalFocus = nullptr;
    BasicModeWidget *m_basicWidget = nullptr;
    RemoteBrowserWidget *m_browserWidget = nullptr;
    TerminalWidget *m_terminalWidget = nullptr;
    WorkspaceMachineMenu *m_workspaceMachineMenu = nullptr;
    QStringList m_pairedMachines;
    QJsonArray m_pairedMachineRecords;
    QJsonArray m_connectionGroups;
    QString m_preferredConnectionGroup;
    bool m_connectionGroupsPending = false;
    bool m_connectionGroupsRefreshAgain = false;
    bool m_openConnectionGroupsAfterRefresh = false;
    BrowserLinkRouter *m_browserLinks = nullptr;
    DashboardWidgetFactory *m_dashboardFactory = nullptr;
    DashboardStore m_dashboardStore;
    QVector<DashboardDefinition> m_dashboards;
    QMap<QString, QPointer<DashboardPage>> m_dashboardPages;
    QPushButton *m_addDashboard = nullptr;
    QAction *m_addDashboardAction = nullptr;
    QActionGroup *m_pageGroup = nullptr;
    bool m_dashboardStoreReady = false;
    bool m_dashboardDirty = false;
    bool m_fullscreenWasMaximized = false;
    QAction *m_fullscreenAction = nullptr;
    QWidget *m_advancedPage = nullptr;
    QPushButton *m_workspaceButton = nullptr;
    QLabel *m_workspacePath = nullptr;
    DockerObservabilityWidget *m_dockerWidget = nullptr;
    EnvironmentsPage *m_environmentsPage = nullptr;
    QHash<QString, QString> m_environmentRuns;
    QSet<QString> m_connectionGroupApplyRuns;

    WorkflowEditorWidget *m_workflowEditor = nullptr;
    ProjectFilesWidget *m_projectFiles = nullptr;
    ProjectGitWidget *m_projectGit = nullptr;
    LauncherWorkspaceSurface *m_cockpit = nullptr;
    dockpipe::ui::ContentDialog *m_workflowPicker = nullptr;
    quint64 m_workflowPickerGeneration = 0;
    QWidget *m_consolePanel = nullptr;
    QPushButton *m_consoleToggle = nullptr;
    QWidget *m_workspaceBar = nullptr;
    Context m_canvasContext;
    struct GroupWorkflowRun {
        QJsonObject target;
        QString root;
        QString group;
        QString member;
    };
    QHash<QString, GroupWorkflowRun> m_groupWorkflowRuns;
    Context m_outputContext;
    QTabBar *m_workflowSections = nullptr;
    QComboBox *m_workflowSectionPicker = nullptr;
    QBoxLayout *m_workflowHeader = nullptr;
    QStackedWidget *m_workflowViews = nullptr;
    ExecutionExplorer *m_workflowRuns = nullptr;
    QDialog *m_workflowRunLogs = nullptr;
    QLabel *m_workflowPreview = nullptr;
    QPushButton *m_pickerRun = nullptr;
    QPushButton *m_pickerEdit = nullptr;
    QPushButton *m_pickerClone = nullptr;
    bool m_workflowCloneBusy = false;
    QComboBox *m_pickerTarget = nullptr;
    QStringList m_recentWorkflowKeys;
    QVector<WorkflowMeta> m_workspaceWorkflows;
    QSet<QString> m_pendingWorkflowMetadata;
    QListWidget *m_list = nullptr;
    QLabel *m_hint = nullptr;
    QLineEdit *m_search = nullptr;
    QTimer *m_advancedSearchTimer = nullptr;
    QTimer *m_basicLaunchingTimer = nullptr;
    QLabel *m_consoleTitle = nullptr;
    QLabel *m_consoleMeta = nullptr;
    QPlainTextEdit *m_console = nullptr;
    QFrame *m_emptyState = nullptr;
    QLabel *m_emptyTitle = nullptr;
    QLabel *m_emptyBody = nullptr;
    QSystemTrayIcon *m_tray = nullptr;
    LauncherLock *m_launcherLock = nullptr;

    QVector<QAction *> m_pageActions;
    QAction *m_actSidebar = nullptr;
    QAction *m_actIcons = nullptr;
    QAction *m_actList = nullptr;

    QWidget *m_disclaimerContainer = nullptr;
    QString m_consoleContextId;
    QVector<WorkflowMeta> m_basicApps;
    QVector<Context> m_advancedSourceContexts;
    QVector<Context> m_advancedContexts;
    QString m_basicLaunchingContextId;
    QString m_basicLaunchingWorkflowId;
    QFutureWatcher<AsyncWorkflowCatalogResult> *m_workflowCatalogWatcher = nullptr;
    QString m_advancedDiscoveryRequestedWorkdir;
    QString m_advancedDiscoveryRunningWorkdir;
    QString m_basicAppsRequestedWorkdir;
    QString m_basicAppsRunningWorkdir;
    QString m_workflowCatalogRequestedWorkdir;
    QString m_workflowCatalogRunningWorkdir;
    bool m_advancedDiscoveryLoading = false;
    bool m_basicAppsLoading = false;
    bool m_workflowCatalogRefreshPending = false;
};
