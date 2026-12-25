#include "ResourceCanvas.h"
#include "MainWindow.h"
#include "DashboardPage.h"
#include "ResponsiveWidth.h"
#include "WorkspaceNavigationList.h"
#include "WorkspaceSplitView.h"
#include "WindowCompositor.h"
#include "LauncherStatusBar.h"
#include "ProjectFilesWidget.h"
#include "FileToolsController.h"
#include "WorkspacePackageManager.h"
#include "PackageSurfacePage.h"
#include "ProjectGitWidget.h"
#include "GitConflictWidget.h"

#include "BasicModeWidget.h"
#include "BrowserWidget.h"
#include "RemoteBrowserWidget.h"
#include "BrowserLinkRouter.h"
#include "DashboardWidgetFactory.h"
#include "TerminalWidget.h"
#include "WorkspaceMachineMenu.h"
#include "TerminalPreferences.h"
#include "RemoteWidget.h"
#include "RemoteDesktopWidget.h"
#include "RemoteAccessMonitor.h"
#include "RemoteCommand.h"
#include "RemoteWorkflowMonitor.h"
#include "ApprovalInbox.h"
#include "NotificationBell.h"
#include <QDateTime>
#include <QToolBar>
#include "ActivityWidget.h"
#include <QTabWidget>
#include <QTabBar>
#include "ExecutionExplorer.h"
#include "RemoteRunDialog.h"
#include <QComboBox>
#include "ContextRowWidget.h"
#include "DockpipeChoices.h"
#include "DockerObservabilityWidget.h"
#include "EnvironmentsPage.h"
#include "GitHelper.h"
#include "LogViewerDialog.h"
#include "PackageManagerDialog.h"
#include "LauncherEnvironment.h"
#include "LauncherTranslations.h"
#include "PromptDialog.h"
#include "ContentDialog.h"
#include "SettingsDialog.h"
#include "WorkflowLaunchDialog.h"
#include "WorkflowEditorWidget.h"
#include "CanvasIcons.h"
#include "WorkflowCatalog.h"
#include "NativeHostConnection.h"

#include <QActionGroup>
#include <QToolButton>
#include <QApplication>
#include <QCloseEvent>
#include <QCoreApplication>
#include <QDesktopServices>
#include <QDir>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFileDialog>
#include <QFileInfo>
#include <QFile>
#include <QFrame>
#include <QHBoxLayout>
#include <QIcon>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QPlainTextEdit>
#include <QMenu>
#include <QMenuBar>
#include <QLocale>
#include <QMessageBox>
#include <QProcess>
#include <QProcessEnvironment>
#include <QPushButton>
#include <QPainter>
#include <QScrollBar>
#include <QSet>
#include <QSettings>
#include <QSignalBlocker>
#include <QSplitter>
#include <QResizeEvent>
#include <QStackedWidget>
#include <QStatusBar>
#include <QTimer>
#include <QUrl>
#include <QVBoxLayout>
#include <QWebEngineView>
#include <QFontDatabase>
#include <QGuiApplication>
#include <QRegularExpression>
#include <QtConcurrent>

#include <algorithm>
#include <functional>
#include <utility>

namespace {

constexpr int gitPageIndex = 6;
constexpr int browserPageIndex = 7;
constexpr int cockpitPageIndex = 8;
constexpr int terminalPageIndex = 9;
constexpr int desktopPageIndex = 10;
constexpr int workflowsPageIndex = 1;
constexpr int environmentsPageIndex = 2;
constexpr int containersPageIndex = 3;

QString statusLabel(SessionManager &sm, const QString &id, bool *runningOut, bool *failedOut)
{
    *runningOut = sm.isRunning(id);
    if (*runningOut) {
        *failedOut = false;
        return QObject::tr("Running");
    }
    const SessionInfo si = sm.info(id);
    if (si.status == SessionStatus::Failed) {
        *failedOut = true;
        return QObject::tr("Failed");
    }
    *failedOut = false;
    return QObject::tr("Ready");
}

bool contextMatchesFilter(const Context &c, const QString &filter)
{
    const QString needle = filter.trimmed().toCaseFolded();
    if (needle.isEmpty())
        return true;

    const QString haystack = QStringList{
                                 c.label,
                                 c.workdir,
                                 c.workflow,
                                 c.workflowFile,
                                 c.resolver,
                                 c.strategy,
                                 c.runtime,
                                 c.dockpipeBinary,
                                 c.envFile,
                                 c.id,
                             }
                                 .join(QLatin1Char('\n'))
                                 .toCaseFolded();
    return haystack.contains(needle);
}

QString contextDisplayKey(const Context &c)
{
    return QStringList{
        QDir::cleanPath(c.workdir),
        c.workflow,
        c.workflowFile,
        c.label,
        c.resolver,
        c.runtime,
    }.join(QLatin1Char('\x1f'));
}

QString shellQuote(QString s)
{
    if (s.isEmpty())
        return QStringLiteral("''");
    s.replace(QLatin1Char('\''), QStringLiteral("'\"'\"'"));
    if (s.contains(QRegularExpression(QStringLiteral("[\\s\"'`$&|;<>()\\[\\]{}*!?\\\\]"))))
        return QStringLiteral("'") + s + QStringLiteral("'");
    return s;
}

QMap<QString, QString> parseEnvAssignments(const QStringList &lines)
{
    QMap<QString, QString> out;
    for (const QString &raw : lines) {
        const QString line = raw.trimmed();
        if (line.isEmpty() || line.startsWith(QLatin1Char('#')))
            continue;
        const int idx = line.indexOf(QLatin1Char('='));
        if (idx <= 0)
            continue;
        const QString key = line.left(idx).trimmed();
        const QString value = key.startsWith("DOCKPIPE_VSCODE_INPUT_")
            ? raw.mid(raw.indexOf(QLatin1Char('=')) + 1) : line.mid(idx + 1);
        if (!key.isEmpty())
            out.insert(key, value);
    }
    return out;
}

QStringList formatEnvAssignments(const QMap<QString, QString> &values, const QSet<QString> &declaredInputNames)
{
    QStringList out;
    for (auto it = values.begin(); it != values.end(); ++it) {
        if (it.key().trimmed().isEmpty())
            continue;
        if (it.value().trimmed().isEmpty() && !declaredInputNames.contains(it.key())
            && !it.key().startsWith("DOCKPIPE_VSCODE_INPUT_"))
            continue;
        out.append(it.key() + QStringLiteral("=") + it.value());
    }
    return out;
}

QSet<QString> workflowModeledEnvNames(const WorkflowMeta &meta)
{
    QSet<QString> out;
    std::function<void(const QVector<WorkflowInputMeta> &)> walk = [&](const QVector<WorkflowInputMeta> &inputs) {
        for (const WorkflowInputMeta &input : inputs) {
            const QString envName = input.envName.trimmed().toUpper();
            if (!envName.isEmpty())
                out.insert(envName);
            if (!input.children.isEmpty())
                walk(input.children);
        }
    };
    walk(meta.inputs);
    return out;
}

QSet<QString> workflowModeledEnvPrefixes(const WorkflowMeta &meta)
{
    QSet<QString> out;
    std::function<void(const QVector<WorkflowInputMeta> &)> walk = [&](const QVector<WorkflowInputMeta> &inputs) {
        for (const WorkflowInputMeta &input : inputs) {
            const QString envName = input.envName.trimmed().toUpper();
            const int lastUnderscore = envName.lastIndexOf(QLatin1Char('_'));
            if (lastUnderscore > 0)
                out.insert(envName.left(lastUnderscore + 1));
            if (!input.children.isEmpty())
                walk(input.children);
        }
    };
    walk(meta.inputs);
    return out;
}

bool workflowNeedsConfigPromptInputs(const QVector<WorkflowInputMeta> &inputs, const QMap<QString, QString> &currentValues)
{
    for (const WorkflowInputMeta &input : inputs) {
        const QString envName = input.envName.trimmed().toUpper();
        if (!envName.isEmpty()) {
            if (currentValues.contains(envName))
                continue;
            if (!input.defaultValue.trimmed().isEmpty())
                continue;
            return true;
        }
        if (!input.children.isEmpty() && workflowNeedsConfigPromptInputs(input.children, currentValues))
            return true;
    }
    return false;
}

QMap<QString, QString> pruneStaleWorkflowValues(const WorkflowMeta &meta, const QMap<QString, QString> &currentValues)
{
    if (meta.inputs.isEmpty())
        return currentValues;
    const QSet<QString> modeledNames = workflowModeledEnvNames(meta);
    const QSet<QString> modeledPrefixes = workflowModeledEnvPrefixes(meta);
    QMap<QString, QString> out = currentValues;
    for (auto it = out.begin(); it != out.end();) {
        const QString key = it.key().trimmed().toUpper();
        bool inModeledNamespace = false;
        for (const QString &prefix : modeledPrefixes) {
            if (key.startsWith(prefix)) {
                inModeledNamespace = true;
                break;
            }
        }
        if (inModeledNamespace && !modeledNames.contains(key))
            it = out.erase(it);
        else
            ++it;
    }
    return out;
}

bool workflowNeedsConfigPrompt(const WorkflowMeta &meta, const QMap<QString, QString> &currentValues)
{
    return workflowNeedsConfigPromptInputs(meta.inputs, currentValues);
}

QVector<WorkflowMeta> appWorkflowsFromCatalog(const WorkflowCatalogData &catalog)
{
    QVector<WorkflowMeta> out;
    QStringList seenDisplayNames;
    for (const WorkflowMeta &m : catalog.workflows) {
        if (m.category.compare(QStringLiteral("app"), Qt::CaseInsensitive) != 0)
            continue;
        const QString displayKey = m.source == "vscode" ? m.workflowId
            : m.displayName.trimmed().toLower();
        if (!displayKey.isEmpty() && seenDisplayNames.contains(displayKey))
            continue;
        out.append(m);
        if (!displayKey.isEmpty())
            seenDisplayNames.append(displayKey);
    }
    return out;
}

QVector<Context> contextsFromCatalog(const QString &workdir, const QString &repoRoot, const WorkflowCatalogData &catalog)
{
    Q_UNUSED(repoRoot);
    const QString clean = QDir::cleanPath(workdir);

    QVector<Context> out;
    out.reserve(catalog.workflows.size());
    for (const WorkflowMeta &wf : catalog.workflows) {
        if (wf.workflowId.trimmed().isEmpty())
            continue;
        Context c = Context::createNew();
        c.workdir = clean;
        c.label = wf.displayName.isEmpty() ? wf.workflowId : wf.displayName;
        c.workflow = wf.workflowId;
        c.dockpipeBinary = DockpipeChoices::preferredDockpipeBinary(clean);
        out.append(c);
    }
    return out;
}


} // namespace

void MainWindow::paintEvent(QPaintEvent *event)
{
    // Alpha-capable windows have no automatic system background. Keep the app
    // opaque; terminal views explicitly clear only their own viewport later.
    if (testAttribute(Qt::WA_TranslucentBackground)) {
        QPainter painter(this);
        painter.fillRect(rect(), palette().color(QPalette::Window));
    }
    QMainWindow::paintEvent(event);
}

namespace {

class LauncherLockDialog final : public QDialog {
public:
    LauncherLockDialog()
        : QDialog(nullptr, Qt::Dialog | Qt::CustomizeWindowHint | Qt::WindowTitleHint)
    {
        setWindowModality(Qt::ApplicationModal);
    }

    void reject() override {}
};

} // namespace

class LauncherLock final : public QObject {
    Q_DECLARE_TR_FUNCTIONS(LauncherLock)

public:
    LauncherLock(MainWindow *owner, std::function<bool()> canQuit)
        : QObject(owner), m_command(this), m_canQuit(std::move(canQuit))
    {
        m_dialog.setObjectName(QStringLiteral("launcherLockScreen"));
        m_dialog.setWindowTitle(tr("Dockpipe is locked"));
        m_dialog.resize(420, 210);
        auto *layout = new QVBoxLayout(&m_dialog);
        auto *title = new QLabel(tr("Dockpipe is locked"), &m_dialog);
        layout->addWidget(title);
        m_feedback = new QLabel(&m_dialog);
        m_feedback->setWordWrap(true);
        m_feedback->setTextFormat(Qt::PlainText);
        layout->addWidget(m_feedback);
        auto *unlock = new QPushButton(tr("Unlock Dockpipe"), &m_dialog);
        unlock->setObjectName(QStringLiteral("unlockLauncher"));
        auto *quit = new QPushButton(tr("Quit Dockpipe"), &m_dialog);
        quit->setObjectName(QStringLiteral("quitLockedLauncher"));
        const QString touchStyle = QStringLiteral("QPushButton { min-height: %1px; }").arg(dockpipe::ui::touchTarget);
        unlock->setStyleSheet(touchStyle);
        quit->setStyleSheet(touchStyle);
        layout->addWidget(unlock);
        layout->addWidget(quit);
        connect(quit, &QPushButton::clicked, this, &LauncherLock::quit);
        connect(unlock, &QPushButton::clicked, this, [this] { unlockLauncher(); });
        connect(&m_command, &RemoteCommand::busyChanged, unlock, [unlock](bool busy) {
            unlock->setEnabled(!busy);
        });

        m_idle.setSingleShot(true);
        m_idle.setInterval(15 * 60 * 1000);
        connect(&m_idle, &QTimer::timeout, this, [this] {
            // Admit idle locking only after OS authentication has succeeded in this launcher session.
            if (m_authenticatedThisSession && QSettings().value("security/lockLauncherWhenIdle", true).toBool())
                lock();
        });
        qApp->installEventFilter(this);
        m_locked = QSettings().value("security/launcherLocked", false).toBool();
        if (m_locked)
            QTimer::singleShot(0, this, &LauncherLock::lock);
        else
            m_idle.start();
    }

    void lock()
    {
        if (m_dialog.isVisible())
            return;

        m_locked = true;
        m_idle.stop();
        QSettings().setValue("security/launcherLocked", true);
        m_feedback->clear();
        const auto *owner = qobject_cast<QWidget *>(parent());
        if (owner)
            m_dialog.resize(QSize(420, 210).boundedTo(owner->size()));

        for (auto *window : QApplication::topLevelWidgets()) {
            if (window == &m_dialog || !window->isVisible())
                continue;

            if (window->windowType() != Qt::Popup && window->windowType() != Qt::ToolTip)
                rememberWindow(window);
            window->hide();
        }
        m_dialog.show();
        m_dialog.raise();
        m_dialog.activateWindow();
        if (QSettings().value("security/lockRemoteWithLauncher", false).toBool()) {
            run(QStringLiteral("lock"), [this](bool ok, const QByteArray &) {
                if (!ok)
                    m_feedback->setText(tr("Dockpipe is locked. Remote sign-out could not be confirmed."));
            });
        }
    }

    bool isLocked() const { return m_locked; }

    void showFor(QWidget *window)
    {
        rememberWindow(window);
        if (!m_dialog.isVisible())
            lock();
        m_dialog.raise();
        m_dialog.activateWindow();
    }

    void setTrayMenu(QMenu *menu) { m_trayMenu = menu; }

    void quit()
    {
        const bool openDialog = std::any_of(m_hidden.cbegin(), m_hidden.cend(), [](const QPointer<QWidget> &window) {
            return window && qobject_cast<QDialog *>(window.data());
        });
        if (openDialog || !m_canQuit()) {
            m_feedback->setText(tr("Unlock Dockpipe to review open work before quitting."));
            return;
        }
        m_dialog.hide();
        QCoreApplication::exit(0);
    }

protected:
    bool eventFilter(QObject *watched, QEvent *event) override
    {
        if (m_locked && event->type() == QEvent::Show) {
            auto *window = qobject_cast<QWidget *>(watched);
            if (window && window->isWindow() && window != &m_dialog && window != m_trayMenu.data()) {
                // QWidget maps its native surface after the Show event. Suppress
                // that mapping, then hide once any modal exec loop has started.
                const bool wasOffscreen = window->testAttribute(Qt::WA_DontShowOnScreen);
                window->setAttribute(Qt::WA_DontShowOnScreen);
                const QPointer<QWidget> guard(window);
                QTimer::singleShot(0, this, [guard, wasOffscreen] {
                    if (guard) {
                        guard->hide();
                        if (guard)
                            guard->setAttribute(Qt::WA_DontShowOnScreen, wasOffscreen);
                    }
                });
                return true;
            }
        }
        if (!m_locked && (event->type() == QEvent::KeyPress ||
            event->type() == QEvent::MouseButtonPress || event->type() == QEvent::Wheel ||
            event->type() == QEvent::TouchBegin)) {
            m_idle.start();
        }
        return QObject::eventFilter(watched, event);
    }

private:
    void rememberWindow(QWidget *window)
    {
        if (!m_hidden.contains(window))
            m_hidden.append(window);
    }

    void run(const QString &command, RemoteCommand::Completion done)
    {
        QString error;
        const auto program = DockpipeChoices::operatorDockpipeBinary(&error);
        if (program.isEmpty()) {
            done(false, error.toUtf8());
            return;
        }
        m_command.run(program, {"remote", command, "--auth", "auto"}, std::move(done), 150000);
    }

    void unlockLauncher()
    {
        run(QStringLiteral("unlock-app"), [this](bool ok, const QByteArray &) {
            if (!ok) {
                m_feedback->setText(tr("Unlock was not completed. Try authenticating with your operating system again."));
                return;
            }
            QSettings().setValue("security/launcherLocked", false);
            m_authenticatedThisSession = true;
            m_locked = false;
            m_dialog.hide();
            const auto windows = std::exchange(m_hidden, {});
            for (const auto &window : windows) {
                if (window)
                    window->show();
            }
            m_idle.start();
        });
    }

    LauncherLockDialog m_dialog;
    QLabel *m_feedback = nullptr;
    QList<QPointer<QWidget>> m_hidden;
    QPointer<QMenu> m_trayMenu;
    QTimer m_idle;
    RemoteCommand m_command;
    std::function<bool()> m_canQuit;
    bool m_locked = false;
    bool m_authenticatedThisSession = false;
};

bool MainWindow::showLockScreenIfLocked()
{
    if (!m_launcherLock || !m_launcherLock->isLocked())
        return false;

    m_launcherLock->showFor(this);
    return true;
}

void MainWindow::setVisible(bool visible)
{
    if (!visible || !showLockScreenIfLocked())
        QMainWindow::setVisible(visible);
}

void MainWindow::restoreLauncherWindow()
{
    if (showLockScreenIfLocked())
        return;

    if (isMinimized())
        showNormal();
    else
        show();
    raise();
    activateWindow();
}

void MainWindow::quitLauncher()
{
    if (m_launcherLock && m_launcherLock->isLocked()) {
        m_launcherLock->quit();
        return;
    }

    confirmQuitAsync([](bool accepted) {
        // All leave checks and workflow stops have finished. Like restart,
        // explicit Quit must not send another close event or hide to the tray.
        if (accepted)
            QCoreApplication::exit(0);
    });
}

MainWindow::MainWindow(QWidget *parent) : QMainWindow(parent), m_sessions(this)
{
    prepareLauncherWindowCompositor(*this);
    setStatusBar(new LauncherStatusBar(this));
    connect(qApp, &QCoreApplication::aboutToQuit, this, &MainWindow::releaseDashboardWindows);
    // Allocate an alpha surface before native window creation only when opted in.
    // Changing this Qt attribute on an already mapped window is not portable.
    if (TerminalPreferences::instance()->settings().backgroundTarget == "desktop") {
        setAttribute(Qt::WA_TranslucentBackground);
        setAutoFillBackground(true);
    }
    const QString version = QCoreApplication::applicationVersion();
    setWindowTitle(version.startsWith("dev+") ? tr("Dockpipe — %1").arg(version)
                                             : tr("Dockpipe"));
    setWindowIcon(QGuiApplication::windowIcon());
    resize(1180, 780);

    m_settings.load();
    applyGlobalRootDefault(m_settings.globalRootOverride);
    const QStringList args = QCoreApplication::arguments();
    const bool startHome = args.contains(QStringLiteral("--start-home"));
    m_workflowCatalogWatcher = new QFutureWatcher<AsyncWorkflowCatalogResult>(this);

    connect(m_workflowCatalogWatcher, &QFutureWatcher<AsyncWorkflowCatalogResult>::finished, this, [this]() {
        const AsyncWorkflowCatalogResult result = m_workflowCatalogWatcher->result();
        m_workflowCatalogRunningWorkdir.clear();
        const QString requested = QDir::cleanPath(m_workflowCatalogRequestedWorkdir);
        const QString currentProject = QDir::cleanPath(m_settings.projectFolder);
        if (result.workdir == requested && result.workdir == currentProject)
            applyWorkflowCatalogResult(result);
        if (m_workflowCatalogRefreshPending || requested != result.workdir) {
            m_workflowCatalogRefreshPending = false;
            startWorkflowCatalogDiscovery();
        }
    });

    setupMenuBar();

    auto *central = new QWidget(this);
    central->setObjectName(QStringLiteral("mainCentral"));
    central->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    auto *outer = new QVBoxLayout(central);
    outer->setContentsMargins(0, 0, 0, 0);
    outer->setSpacing(0);

    m_stack = new QStackedWidget;
    m_stack->setObjectName("workspacePages");
    m_stack->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Ignored);
    m_basicWidget = new BasicModeWidget(this);
    m_advancedPage = new QWidget;
    setupAdvancedPage(m_advancedPage);

    m_stack->addWidget(m_basicWidget);
    m_stack->addWidget(m_advancedPage);
    m_remoteWidget = new RemoteWidget(this);
    connect(m_remoteWidget, &RemoteWidget::operatorRoleChanged, m_remoteAccess, &RemoteAccessMonitor::rolesChanged);
    m_remoteWidget->hide();
    const auto updatePairingNotifications = [this] {
        m_remoteWidget->setPairingNotificationsEnabled(m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked
            && !m_remoteAccess->scopedClient());
    };
    connect(m_remoteAccess, &RemoteAccessMonitor::changed, m_remoteWidget, updatePairingNotifications);
    updatePairingNotifications();
    attachApprovalInbox(*m_notifications, *m_remoteAccess);

    connect(m_remoteWidget, &RemoteWidget::pendingPairingsChanged, m_notifications, [this](const QJsonArray &requests) {
        QVector<NotificationBell::PendingAction> actions;
        for (const auto &value : requests) {
            const auto request = value.toObject();
            const auto code = request.value("code").toString();
            const auto node = request.value("node").toString();
            const auto expires = QDateTime::fromString(request.value("expires_at").toString(), Qt::ISODate);
            if (request.value("status").toString() == "pending" && !code.isEmpty() && !node.isEmpty() && expires.isValid())
                actions.append({code, node, tr("Review pairing request"), expires});
        }
        m_notifications->setPendingActions(QStringLiteral("network-pairing"), actions);
    });
    connect(m_remoteWidget, &RemoteWidget::serviceProblemChanged, m_notifications,
            [this](const QString &role, const QString &details) {
        const auto title = role == QStringLiteral("worker")
            ? tr("Work service change failed") : tr("Connection service change failed");
        m_notifications->setOperationFailure(QStringLiteral("remote-service"), role, title,
                                             tr("View details"), details);
    });
    connect(m_remoteWidget, &RemoteWidget::pairingPollProblemChanged, m_notifications,
            [this](const QString &details) {
        const auto title = QCoreApplication::translate(
            "RemoteWidget", "Couldn't check for requests. Choose Check again to retry.");
        m_notifications->setOperationFailure(QStringLiteral("pairing-requests"),
            QStringLiteral("refresh"), title, tr("View details"), details);
    });
    connect(m_notifications, &NotificationBell::pendingActionRequested, m_remoteWidget,
            [this](const QString &source, const QString &id) {
        if (source == QStringLiteral("network-pairing"))
            m_remoteWidget->openPairingReview(id);
    });
    connect(m_remoteAccess, &RemoteAccessMonitor::unlockFinished, this, [this](bool unlocked) {
        if (unlocked)
            m_remoteWidget->refresh();
    });
    m_activityWidget = new ActivityWidget(m_sessions, m_store, this);
    m_activityWidget->hide();
    m_environmentsPage = new EnvironmentsPage;
    connect(m_environmentsPage, &EnvironmentsPage::inventoryProblemChanged, m_notifications,
            [this](const QString &workdir, const QString &error) {
        const auto title = tr("Environments") + QStringLiteral(" · ") + QDir::toNativeSeparators(workdir);
        m_notifications->setOperationFailure(QStringLiteral("environments"), workdir, title,
                                             tr("View details"), error);
    });
    m_environmentsPage->setWorkspace(m_settings.projectFolder);
    auto *environmentsLayout = qobject_cast<QVBoxLayout *>(m_environmentsPage->layout());
    environmentsLayout->insertWidget(0, m_notifications->createMachinesNotice(m_environmentsPage));
    m_stack->addWidget(m_environmentsPage);
    connect(m_remoteWidget, &RemoteWidget::machineInventoryChanged,
        m_environmentsPage, &EnvironmentsPage::setMachineInventory);
    connect(m_remoteWidget, &RemoteWidget::pairedMachinesChanged,
        m_environmentsPage, &EnvironmentsPage::setPairedMachines);
    connect(m_remoteWidget, &RemoteWidget::networkContextChanged,
        m_environmentsPage, &EnvironmentsPage::setNetworkContext);
    connect(m_environmentsPage, &EnvironmentsPage::connectNetworkRequested,
        m_remoteWidget, &RemoteWidget::beginEnvironmentNetworkJoin);
    connect(m_environmentsPage, &EnvironmentsPage::networkSignInRequested,
        m_remoteAccess, &RemoteAccessMonitor::unlock);
    const auto updateNetworkSignIn = [this] {
        using SignIn = EnvironmentsPage::NetworkSignIn;
        using Access = RemoteAccessMonitor::State;
        const auto access = m_remoteAccess->state();
        SignIn signIn = SignIn::Hidden;
        if (m_remoteAccess->scopedClient()) {
            if (access == Access::Unlocked)
                signIn = SignIn::SignedIn;
            else if (m_remoteAccess->busy())
                signIn = SignIn::Busy;
            else if (access == Access::Locked)
                signIn = SignIn::Ready;
            else
                signIn = SignIn::Unavailable;
        }
        m_environmentsPage->setNetworkSignIn(signIn, m_remoteAccess->networkAccount());
    };
    connect(m_remoteAccess, &RemoteAccessMonitor::changed, m_environmentsPage, updateNetworkSignIn);
    updateNetworkSignIn();
    connect(m_remoteAccess, &RemoteAccessMonitor::unlockFinished, m_environmentsPage, [this](bool succeeded) {
        if (!succeeded && m_remoteAccess->scopedClient() && m_environmentsPage->isVisible())
            statusBar()->showMessage(m_remoteAccess->detail().section(QLatin1Char('\n'), -1), 8000);
    });
    connect(m_environmentsPage, &EnvironmentsPage::connectHostedNetworkRequested,
        m_remoteWidget, &RemoteWidget::beginEnvironmentHostedNetworkJoin);
    connect(m_environmentsPage, &EnvironmentsPage::createNetworkRequested,
        m_remoteWidget, &RemoteWidget::beginEnvironmentNetworkCreation);
    connect(m_environmentsPage, &EnvironmentsPage::networkSettingsRequested,
        m_remoteWidget, &RemoteWidget::beginEnvironmentConnectionSetup);
    connect(m_environmentsPage, &EnvironmentsPage::networkEnrollmentRequested,
        m_remoteWidget, &RemoteWidget::beginEnvironmentPairing);
    connect(m_environmentsPage, &EnvironmentsPage::brokerBackupRequested,
        m_remoteWidget, &RemoteWidget::openBrokerBackup);
    connect(m_environmentsPage, &EnvironmentsPage::remoteVmHostDesktopRequested,
        this, [this] { selectPage(desktopPageIndex); });
    connect(m_remoteWidget, &RemoteWidget::environmentFlowFinished,
        m_environmentsPage, &EnvironmentsPage::showInventory);
    connect(m_environmentsPage, &EnvironmentsPage::machineRefreshRequested, this, [this] {
        m_remoteWidget->setWorkdir(m_settings.projectFolder);
        m_remoteWidget->refresh();
        if (m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked)
            refreshWorkspaceMachines();
    });
    connect(m_environmentsPage, &EnvironmentsPage::blueGreenTargetsRequested,
            this, &MainWindow::openConnectionGroups);
    connect(m_environmentsPage, &EnvironmentsPage::resourceControlsRequested, this,
        [this](const QString &kind, const QString &id, const QString &workdir) {
            if (kind == "vm") {
                if (auto *page = m_surfacePages.value(QStringLiteral("dockpipe.vm")).data()) {
                    if (!workdir.isEmpty() && QFileInfo(workdir).isDir()) {
                        page->setWorkspace(workdir, DockpipeChoices::preferredDockpipeBinary(workdir));
                        page->setProperty("environmentConsoleWorkdir", workdir);
                    }
                    page->selectResourceById(id);
                    m_environmentsPage->showVirtualMachineControls();
                }
            } else if (kind == "container") {
                ensureTerminal();
                if (m_terminalWidget && m_terminalWidget->openEnvironmentContainer(id))
                    selectPage(terminalPageIndex);
            } else if (kind == "machine") {
                m_remoteWidget->openMachineSettings(id);
            }
        });
    m_dockerWidget = new DockerObservabilityWidget;
    m_stack->addWidget(m_dockerWidget);
    m_executionExplorer = new ExecutionExplorer(nullptr, ExecutionExplorer::Purpose::System);
    const QString nativeHostReference = qEnvironmentVariable("DOCKPIPE_NATIVE_HOST_CONNECTION");
    if (!nativeHostReference.isEmpty()) {
        m_nativeHost = new NativeHostConnection(nativeHostReference, this);
        m_executionExplorer->setNativeHostConnection(m_nativeHost);
        m_dockerWidget->setNativeHostConnection(m_nativeHost);
        connect(m_nativeHost, &NativeHostConnection::statusChanged, this, [this] {
            statusBar()->showMessage(m_nativeHost->label());
        });
    }
    m_executionTabs = new QTabWidget;
    m_executionTabs->setObjectName("executionTabs");
    m_executionTabs->setDocumentMode(true);
    m_executionTabs->tabBar()->setDrawBase(false);
    m_executionTabs->addTab(m_executionExplorer, tr("System"));
    m_executionTabs->tabBar()->hide();
    connect(m_activityWidget, &ActivityWidget::browseWorkflowsRequested, this, [this]() {
        if (m_workflowRunLogs)
            m_workflowRunLogs->hide();
        m_workflowSections->setCurrentIndex(0);
        selectPage(1);
    });
    m_stack->addWidget(m_executionTabs);
    m_projectFiles = new ProjectFilesWidget;
    m_projectFiles->setRoot(m_settings.projectFolder);
    connect(m_projectFiles, &ProjectFilesWidget::pipeLangProblemChanged, m_notifications, &NotificationBell::setPipeLangProblem);
    connect(m_notifications, &NotificationBell::configurePipeLangRequested, m_projectFiles, &ProjectFilesWidget::configurePipeLangServer);
    connect(m_notifications, &NotificationBell::stopPipeLangRequested, m_projectFiles, &ProjectFilesWidget::stopPipeLangServer);
    connect(m_projectFiles, &ProjectFilesWidget::workflowOpenRequested, this, [this](const QString &path) {
        m_workflowEditor->openWorkflowAsync(path, [this](bool opened) {
            if (opened)
                selectPage(1);
        });
    });
    m_stack->addWidget(m_projectFiles);
    m_projectGit = new ProjectGitWidget;
    connect(m_projectGit, &ProjectGitWidget::operationProblemChanged, m_notifications,
            [this](const QString &id, const QString &target, const QString &details) {
        const auto title = tr("Git") + QStringLiteral(" · ") + target;
        m_notifications->setOperationFailure(QStringLiteral("project-git"), id, title,
                                             tr("View details"), details);
    });
    m_projectGit->setWorkdir(m_settings.projectFolder);
    m_stack->addWidget(m_projectGit);
    auto *browserPlaceholder = new QLabel(tr("Opening Browser…"));
    browserPlaceholder->setObjectName("browserPlaceholder");
    browserPlaceholder->setAlignment(Qt::AlignCenter);
    m_stack->addWidget(browserPlaceholder);
    // Keep the optional cockpit unconstructed until the enabled entry is opened.
    auto *cockpitPlaceholder = new QWidget;
    cockpitPlaceholder->setObjectName("cockpitDisabledPlaceholder");
    m_stack->addWidget(cockpitPlaceholder);
    auto *terminalPlaceholder = new QWidget;
    terminalPlaceholder->setObjectName("terminalPlaceholder");
    m_stack->addWidget(terminalPlaceholder);
    m_remoteDesktopWidget = new RemoteDesktopWidget;
    m_remoteDesktopWidget->setAccessMonitor(m_remoteAccess);
    connect(m_remoteDesktopWidget, &RemoteDesktopWidget::installProviderRequested, this, &MainWindow::onManagePackages);
    connect(m_remoteDesktopWidget, &RemoteDesktopWidget::codecTipChanged, m_notifications, &NotificationBell::setDesktopCodecTip);
    connect(m_notifications, &NotificationBell::desktopCodecInstallRequested, m_remoteDesktopWidget, &RemoteDesktopWidget::installRecommendedCodec);
    connect(m_notifications, &NotificationBell::desktopCodecTipDismissed, m_remoteDesktopWidget, &RemoteDesktopWidget::dismissCodecTip);
    connect(m_remoteDesktopWidget, &RemoteDesktopWidget::providerSetupRequested, this, [this](const QString &workflow, const QString &surface, const QString &action) {
        launchSurfaceWorkflow(workflow, surface, action, {});
    });
    m_stack->addWidget(m_remoteDesktopWidget);
    connect(m_environmentsPage, &EnvironmentsPage::applyRequested, this, [this](const EnvironmentDefinition &definition) {
        Context context = Context::createNew();
        SessionLaunchOptions options;
        if (definition.scope == "personal") {
            context.workdir = m_settings.projectFolder.isEmpty() ? QDir::homePath() : m_settings.projectFolder;
            options.environmentDefinitionName = definition.name;
        } else {
            context.workdir = QFileInfo(definition.path).absolutePath();
            options.environmentDefinitionFile = definition.path;
        }
        context.dockpipeBinary = DockpipeChoices::preferredDockpipeBinary(context.workdir);

        if (definition.kind == "blue-green" || definition.kind == "access-policy") {
            if (m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked) {
                statusBar()->showMessage(tr("Unlock remote access to continue."), 8000);
                return;
            }
            if (definition.kind == "access-policy") {
                m_environmentsPage->previewAccessPolicy(definition, [this] {
                    return m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked;
                });
                return;
            }
            QString error;
            context.dockpipeBinary = DockpipeChoices::operatorDockpipeBinary(&error);
            if (context.dockpipeBinary.isEmpty()) {
                statusBar()->showMessage(error, 8000);
                return;
            }
            if (definition.kind == "blue-green")
                m_connectionGroupApplyRuns.insert(context.id);
        }

        m_environmentRuns.insert(context.id, definition.path);
        m_environmentsPage->setApplying(definition.path, true);
        if (!m_sessions.launch(context, ContextStore::logsDir(), options)) {
            m_environmentRuns.remove(context.id);
            m_connectionGroupApplyRuns.remove(context.id);
            m_environmentsPage->setApplying(definition.path, false);
        }
    });
    const auto finishEnvironmentRun = [this](const QString &id) {
        const auto path = m_environmentRuns.take(id);
        if (!path.isEmpty())
            m_environmentsPage->setApplying(path, false);
        if (m_connectionGroupApplyRuns.remove(id))
            refreshConnectionGroups();
    };
    connect(&m_sessions, &SessionManager::sessionStopped, m_environmentsPage, finishEnvironmentRun);
    connect(&m_sessions, &SessionManager::sessionFailed, m_environmentsPage, finishEnvironmentRun);
    connect(&m_sessions, &SessionManager::sessionStarted, m_workflowRuns, &ExecutionExplorer::refresh);
    connect(&m_sessions, &SessionManager::sessionStopped, m_workflowRuns, &ExecutionExplorer::refresh);
    connect(&m_sessions, &SessionManager::sessionFailed, m_workflowRuns, &ExecutionExplorer::refresh);

    auto *shell = new QHBoxLayout;
    shell->setSpacing(0);
    auto *rail = new QFrame;
    m_navigationRail = rail;
    rail->setObjectName(QStringLiteral("navigationRail"));
    rail->setFixedWidth(196);
    rail->setVisible(m_settings.sidebarVisible);
    auto *railLayout = new QVBoxLayout(rail);
    railLayout->setContentsMargins(16, 24, 16, 16);
    railLayout->setSpacing(12);
    auto *brand = new QLabel(tr("Dockpipe"));
    brand->setObjectName(QStringLiteral("appTitle"));
    railLayout->addWidget(brand);
    auto *tagline = new QLabel(tr("Your work. Anywhere."));
    tagline->setObjectName(QStringLiteral("appSubtitle"));
    railLayout->addWidget(tagline);
    m_navigation = new WorkspaceNavigationList;
    m_navigation->setObjectName(QStringLiteral("workspaceNavigation"));
    for (int page = 0; page < m_pageActions.size(); ++page) {
        auto *item = new QListWidgetItem(m_pageActions[page]->text(), m_navigation);
        item->setData(Qt::UserRole, page);
    }
    // Visual navigation order is independent of the stable page identities.
    m_navigation->addItem(m_navigation->takeItem(cockpitPageIndex));
    m_navigation->setSpacing(6);
    m_navigation->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    for (int i = 0; i < m_navigation->count(); ++i)
        m_navigation->item(i)->setSizeHint(QSize(140, 42));
    railLayout->addWidget(m_navigation, 1);
    m_addDashboard = new QPushButton(tr("+ Dashboard"));
    m_addDashboard->setObjectName("addDashboardButton");
    railLayout->addWidget(m_addDashboard);
    connect(m_addDashboard, &QPushButton::clicked, this, &MainWindow::createDashboard);
    auto *packages = new QPushButton(tr("Packages"));
    auto *settings = new QPushButton(tr("Settings"));
    railLayout->addWidget(packages);
    railLayout->addWidget(settings);
    connect(packages, &QPushButton::clicked, this, &MainWindow::onManagePackages);
    connect(settings, &QPushButton::clicked, this, &MainWindow::onOpenSettings);
    shell->addWidget(rail);
    auto *workspace = new QVBoxLayout;
    workspace->setContentsMargins(0, 0, 0, 0);
    workspace->setSpacing(0);
    m_compactNavigation = new QPushButton(tr("Navigate…"));
    m_compactNavigation->setObjectName(QStringLiteral("compactWorkspaceNavigation"));
    m_compactNavigation->setToolTip(tr("Navigate to another page"));
    m_compactNavigation->setMinimumSize(dockpipe::ui::touchTarget, dockpipe::ui::touchTarget);
    m_compactNavigation->setMaximumWidth(dockpipe::ui::compactWidth);
    m_compactNavigation->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    m_compactNavigation->setStyleSheet(QStringLiteral("QPushButton { min-height: %1px; }").arg(dockpipe::ui::touchTarget));
    auto *compactMenu = new QMenu(m_compactNavigation);
    compactMenu->setStyleSheet(QStringLiteral("QMenu::item { min-height: %1px; }").arg(dockpipe::ui::touchTarget));
    connect(compactMenu, &QMenu::aboutToShow, this, [this, compactMenu] {
        compactMenu->clear();
        for (int row = 0; row < m_navigation->count(); ++row) {
            const auto *item = m_navigation->item(row);
            if (item->isHidden() || !(item->flags() & Qt::ItemIsEnabled))
                continue;

            QString name = item->text();
            name.replace('&', "&&");
            const int page = item->data(Qt::UserRole).toInt();
            const QPointer<QWidget> target = m_stack->widget(page);
            auto *action = compactMenu->addAction(name, this, [this, target] {
                if (!target || m_stack->indexOf(target) < 0)
                    return;
                selectPage(m_stack->indexOf(target));
                if (auto *surface = qobject_cast<PackageSurfacePage *>(target.data()))
                    surface->openFromNavigation();
            });
            action->setCheckable(true);
            action->setChecked(page == selectedPage());
        }
        compactMenu->addSeparator();
        compactMenu->addAction(tr("Add dashboard…"), this, &MainWindow::createDashboard);
        compactMenu->addAction(tr("Packages"), this, &MainWindow::onManagePackages);
        compactMenu->addAction(tr("Settings"), this, &MainWindow::onOpenSettings);
    });
    m_compactNavigation->setMenu(compactMenu);
    workspace->addWidget(m_compactNavigation);
    connect(m_navigation, &QListWidget::itemChanged, this, [this](QListWidgetItem *item) {
        if (item == m_navigation->currentItem())
            m_navigation->updateCompactButton(*m_compactNavigation, m_compactNavigation->width());
    });
    auto *workspaceBar = new QFrame;
    m_workspaceBar = workspaceBar;
    workspaceBar->setObjectName(QStringLiteral("workspaceBar"));
    auto *workspaceLayout = new QHBoxLayout(workspaceBar);
    m_workspaceBarLayout = workspaceLayout;
    workspaceLayout->setContentsMargins(28, 12, 28, 12);
    workspaceLayout->setSpacing(12);
    auto *workspaceLabel = new QLabel(tr("WORKSPACE"));
    m_workspaceBarLabel = workspaceLabel;
    workspaceLabel->setObjectName(QStringLiteral("eyebrow"));
    workspaceLayout->addWidget(workspaceLabel);
    m_workspaceButton = new QPushButton;
    m_workspaceButton->setObjectName(QStringLiteral("workspaceSelector"));
    m_workspaceButton->setMaximumWidth(280);
    auto *workspaceMenu = new QMenu(m_workspaceButton);
    connect(workspaceMenu, &QMenu::aboutToShow, this, [this, workspaceMenu]() {
        workspaceMenu->clear();
        const auto target = m_workspaceMachineMenu->currentTarget();
        if (!target.isEmpty()) {
            if (m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked) {
                workspaceMenu->addAction(tr("Unlock remote access…"), m_remoteAccess, &RemoteAccessMonitor::unlock);
                return;
            }

            const auto roots = currentSharedMachineCatalog().value("roots").toArray();
            for (const auto &value : roots) {
                const auto root = value.toObject();
                const QString id = root.value("id").toString();
                if (id.isEmpty())
                    continue;

                const QString name = root.value("name").toString();
                QString label = name.isEmpty() ? id : name;
                label.replace('&', "&&");
                auto *action = workspaceMenu->addAction(label);
                action->setCheckable(true);
                action->setChecked(id == m_workspaceMachineMenu->currentRoot());
                connect(action, &QAction::triggered, this, [this, target, id]() { chooseWorkspaceMachine(target, id); });
            }
            if (workspaceMenu->actions().isEmpty())
                workspaceMenu->addAction(tr("No shared folders available"))->setEnabled(false);

            workspaceMenu->addSeparator();
            workspaceMenu->addAction(tr("Refresh shared folders"), this, &MainWindow::refreshWorkspaceMachines);
            return;
        }

        workspaceMenu->addAction(tr("Open folder…"), this, &MainWindow::onFileOpenProject);
        if (!m_settings.recentProjectFolders.isEmpty())
            workspaceMenu->addSeparator();
        for (const QString &folder : m_settings.recentProjectFolders) {
            auto *action = workspaceMenu->addAction(QDir::toNativeSeparators(folder));
            connect(action, &QAction::triggered, this, [this, folder]() { onBasicOpenRecent(folder); });
        }
    });
    m_workspaceButton->setMenu(workspaceMenu);
    workspaceLayout->addWidget(m_workspaceButton);
    m_workspacePath = new QLabel;
    m_workspacePath->setTextFormat(Qt::PlainText);
    m_workspacePath->setObjectName(QStringLiteral("workspacePath"));
    m_workspacePath->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    workspaceLayout->addWidget(m_workspacePath, 1);
    setupWorkspaceMachineMenu(workspaceLayout);
    workspace->addWidget(workspaceBar);
    m_splitView = new WorkspaceSplitView(m_stack);
    setupSideViews(workspaceLayout);
    workspace->addWidget(m_splitView, 1);
    shell->addLayout(workspace, 1);
    outer->addLayout(shell, 1);
    connect(m_navigation, &QListWidget::currentRowChanged, this, [this](int row) {
        const int page = row < 0 ? -1 : m_navigation->item(row)->data(Qt::UserRole).toInt();
        if (!m_stack->widget(page))
            return;

        m_splitView->restorePage();
        updateSideFocusActions();
        m_sideViewButton->setVisible(qobject_cast<PackageSurfacePage *>(m_stack->widget(page)) != nullptr);
        if (page == cockpitPageIndex) {
            if (!m_settings.cockpit.enabled) {
                selectPage(0);
                return;
            }
            ensureCockpit();
        }
        if (page == browserPageIndex && !m_browserWidget) {
            QTimer::singleShot(0, this, [this] {
                if (selectedPage() == browserPageIndex)
                    ensureBrowser();
            });
        }
        if (page == terminalPageIndex)
            ensureTerminal();
        if (!m_stack->widget(page)->property("dashboardId").toString().isEmpty())
            ensureDashboard(page);
        m_stack->setCurrentIndex(page);
        updateWorkspaceToolActivity(page);
        for (auto surface = m_surfacePages.cbegin(); surface != m_surfacePages.cend(); ++surface) {
            if (surface.value() && surface.key() != QStringLiteral("dockpipe.vm"))
                surface.value()->setActive(m_stack->widget(page) == surface.value());
        }
        updateDashboardFullscreen();
        m_workspaceBar->setVisible(page == 0 || (page == 1 && m_workflowSections->currentIndex() > 0)
            || page == 3 || page == 5 || page == 6
            || (page >= terminalPageIndex && page != desktopPageIndex));
        m_executionExplorer->setWorkdir(m_settings.projectFolder);
        m_executionExplorer->setActive(page == 4
            || (page == cockpitPageIndex && m_cockpit && m_cockpit->resourceSection() == "executions"));
        m_pageActions[page]->setChecked(true);
        m_actIcons->setEnabled(page == 0);
        m_actList->setEnabled(page == 0);
        if (page == 0) {
            m_settings.uiMode = QStringLiteral("basic");
            if (!m_settings.projectFolder.isEmpty())
                m_basicWidget->showWorkspacePage();
            updateBasicPage();
        } else if (page == 1) {
            m_settings.uiMode = QStringLiteral("advanced");
            startAdvancedContextDiscovery();
        } else if (page == 4) {
            refreshWorkspaceResources();
        } else if (page == cockpitPageIndex) {
            if (m_cockpit)
                m_cockpit->setWorkspace(m_settings.projectFolder);
        }
    });
    const auto openSurface = [this](QListWidgetItem *item) {
        if (item != m_navigation->currentItem() || item->data(Qt::UserRole).toInt() != m_stack->currentIndex())
            return;
        if (auto *surface = qobject_cast<PackageSurfacePage *>(m_stack->currentWidget()))
            surface->openFromNavigation();
    };
    connect(m_navigation, &QListWidget::itemClicked, this, openSurface);
    connect(m_navigation, &QListWidget::itemActivated, this, openSurface);
    connect(m_navigation, &QListWidget::itemClicked, this, [this](QListWidgetItem *item) {
        if (item->data(Qt::UserRole).toInt() == 2)
            m_notifications->machinesEntered();
    });
    connect(m_remoteWidget, &RemoteWidget::installProviderRequested, this, [this](const QString &capability) {
        auto *dialog = new PackageManagerDialog(m_settings.projectFolder, this);
        dialog->showRemoteProviders(capability);
        connect(dialog, &PackageManagerDialog::packageInstalled, dialog, [this, dialog](const QString &name) {
            m_remoteWidget->selectResolver(name);
            QTimer::singleShot(0, dialog, &QDialog::accept);
        });
        connect(dialog, &QDialog::finished, this, &MainWindow::startWorkflowCatalogDiscovery);
        dialog->openFor(QApplication::focusWidget());
    });
    connect(m_remoteWidget, &RemoteWidget::pairedMachinesChanged, this, [this](const QJsonArray &machines) {
        m_pairedMachineRecords = machines;
        m_pairedMachines.clear();
        for (const auto &machine : machines)
            m_pairedMachines.append(machine.toObject().value("node").toString());
        m_pairedMachines.removeAll(QString());
        m_pairedMachines.removeDuplicates();
        m_pairedMachines.sort();
        m_remoteDesktopWidget->setPairedMachines(machines);
        if (m_dashboardFactory)
            m_dashboardFactory->refreshRemoteDesktopMetadata();
        QStringList systemNodes;
        QStringList containerNodes;
        for (const auto &entry : machines) {
            const auto machine = entry.toObject();
            const auto node = machine.value("node").toString();
            const auto access = machine.value("access").toObject();
            if (node.isEmpty())
                continue;
            if (!machine.contains("access") || access.value("monitoring_system").toBool())
                systemNodes.append(node);
            if (!machine.contains("access") || access.value("monitoring_containers").toBool())
                containerNodes.append(node);
        }
        systemNodes.sort();
        containerNodes.sort();
        m_executionExplorer->setNodes(systemNodes);
        m_dockerWidget->setNodes(containerNodes);
        updateWorkspaceMachineAccess();
        updateWorkspaceMachineLabels();
    });
    QTimer::singleShot(0, m_remoteWidget, [this] { m_remoteWidget->refresh(); });
    connect(m_stack, &QStackedWidget::currentChanged, this, [this](int index) {
        if (selectedPage() != index)
            selectPage(index);
    });

    setCentralWidget(central);
    updateWorkspaceLayout(false);

    m_browserLinks = new BrowserLinkRouter(this);
    connect(m_browserLinks, &BrowserLinkRouter::openInDockPipe, this, [this](const QUrl &url) {
        ensureBrowser();
        selectPage(browserPageIndex);
        m_stack->setCurrentWidget(m_browserWidget);
        m_browserWidget->navigate(url);
        restoreLauncherWindow();
    });
    connect(m_browserLinks, &BrowserLinkRouter::failed, this, [this](const QString &message) {
        statusBar()->showMessage(message, 10000);
    });

    setupDisclaimerBar();
    applyCockpitAvailability();

    connect(m_basicWidget, &BasicModeWidget::packagesRequested, this, &MainWindow::onManagePackages);
    connect(m_basicWidget, &BasicModeWidget::openProjectRequested, this, &MainWindow::onFileOpenProject);
    connect(m_basicWidget, &BasicModeWidget::refreshAppsRequested, this, &MainWindow::onRefreshAppList);
    connect(m_basicWidget, &BasicModeWidget::launchRequested, this, &MainWindow::onBasicLaunch);
    connect(m_basicWidget, &BasicModeWidget::cloneRequested, this, &MainWindow::cloneWorkflow);
    connect(m_basicWidget, &BasicModeWidget::configureRequested, this, &MainWindow::onBasicConfigure);
    connect(m_basicWidget, &BasicModeWidget::recentProjectSelected, this, &MainWindow::onBasicOpenRecent);
    connect(m_basicWidget, &BasicModeWidget::continueLastRequested, this, &MainWindow::onBasicContinueLast);
    connect(m_basicWidget, &BasicModeWidget::backToHomeRequested, this, &MainWindow::onBasicBackHome);

    const auto workflowTitle = [this](const QString &id) {
        for (const auto &context : m_store.contexts) {
            if (context.id == id)
                return context.label.isEmpty() ? context.workflow : context.label;
        }
        return tr("Workflow");
    };
    connect(&m_sessions, &SessionManager::sessionStopped, this,
        [this, workflowTitle](const QString &id, int exitCode, QProcess::ExitStatus exitStatus) {
            const SessionInfo info = m_sessions.info(id);
            if (!info.notifyWorkflowOutcome)
                return;
            auto outcome = NotificationBell::WorkflowOutcome::Completed;
            if (info.stopRequested)
                outcome = NotificationBell::WorkflowOutcome::Stopped;
            else if (exitCode != 0 || exitStatus != QProcess::NormalExit)
                outcome = NotificationBell::WorkflowOutcome::Failed;
            m_notifications->notifyWorkflow(workflowTitle(id), info.logPath, outcome);
        });
    connect(&m_sessions, &SessionManager::sessionFailed, this,
        [this, workflowTitle](const QString &id, const QString &) {
            const SessionInfo info = m_sessions.info(id);
            // Runtime errors are followed by sessionStopped; startup failures are not.
            if (info.pid == 0 && info.notifyWorkflowOutcome)
                m_notifications->notifyWorkflow(workflowTitle(id), info.logPath, NotificationBell::WorkflowOutcome::Failed);
        });
    connect(m_notifications, &NotificationBell::workflowLogsRequested, this,
        [this](const QString &title, const QString &path) {
            LogViewerDialog dialog(tr("%1 logs").arg(title), path, QString(), false, this);
            dialog.exec();
        });
    connect(m_remoteWorkflows, &RemoteWorkflowMonitor::finished, this,
        [this](const QString &job, const QString &title, const QString &result) {
            auto outcome = NotificationBell::WorkflowOutcome::Completed;
            if (result == "failed")
                outcome = NotificationBell::WorkflowOutcome::Failed;
            else if (result == "cancelled")
                outcome = NotificationBell::WorkflowOutcome::Stopped;
            m_notifications->notifyRemoteWorkflow(title.isEmpty() ? tr("Remote workflow") : title, job, outcome);
        });
    connect(m_notifications, &NotificationBell::remoteJobRequested, this, [this](const QString &job) {
        openWorkflowRunLogs(true);
        m_activityWidget->showRemoteJob(job);
    });
    connect(m_notifications, &NotificationBell::workflowHistoryRequested, this, [this]() {
        selectPage(1);
        m_workflowSections->setCurrentIndex(2);
    });
    connect(&m_sessions, &SessionManager::sessionStarted, this, &MainWindow::onSessionChanged);
    connect(&m_sessions, &SessionManager::sessionReady, this, &MainWindow::onSessionChanged);
    connect(&m_sessions, &SessionManager::sessionStopped, this, &MainWindow::onSessionChanged);
    connect(&m_sessions, &SessionManager::sessionFailed, this, &MainWindow::onSessionChanged);
    connect(&m_sessions, &SessionManager::sessionOutput, this, &MainWindow::onSessionOutput);
    connect(&m_sessions, &SessionManager::sessionPrompt, this, &MainWindow::onSessionPrompt);
    connect(&m_sessions, &SessionManager::sessionFailed, this,
            [this](const QString &id, const QString &err) {
                for (const auto &surface : m_surfacePages) {
                    if (surface && surface->ownsSession(id))
                        return;
                }
                QMessageBox::warning(this, tr("Dockpipe"), err);
            });
    auto *trayAvailability = new QTimer(this);
    connect(trayAvailability, &QTimer::timeout, this, &MainWindow::setupTray);
    trayAvailability->start(5000);
    QTimer::singleShot(0, this, [this, startHome]() {
        m_store.load();
        setupDashboards();
        setupTray();
        if (startHome) {
            activateHome();
            QTimer::singleShot(200, this, [this]() {
                rebuildAdvancedContextList();
                refreshInlineConsole();
            });
            return;
        }
        rebuildUi();
        applyUiMode();
    });
}

void MainWindow::setupDisclaimerBar()
{
    if (m_settings.thirdPartyDisclaimerDismissed || m_disclaimerContainer)
        return;

    auto *wrap = new QWidget;
    auto *lay = new QHBoxLayout(wrap);
    lay->setContentsMargins(4, 0, 4, 0);
    lay->setSpacing(8);

    auto *disclaimer = new QLabel(
        tr("Notice: Dockpipe does not distribute third-party applications. Dockpipe workflows run on "
           "your machine; install tools from official vendor or distribution channels and accept each "
           "publisher’s terms."));
    disclaimer->setObjectName(QStringLiteral("disclaimerWatermark"));
    disclaimer->setWordWrap(true);
    disclaimer->setAlignment(Qt::AlignLeft | Qt::AlignVCenter);

    auto *dismiss = new QPushButton(tr("Dismiss"));
    dismiss->setObjectName(QStringLiteral("disclaimerDismiss"));
    dismiss->setCursor(Qt::PointingHandCursor);
    connect(dismiss, &QPushButton::clicked, this, &MainWindow::onDismissThirdPartyDisclaimer);

    lay->addWidget(disclaimer, 1);
    lay->addWidget(dismiss, 0, Qt::AlignTop);

    m_disclaimerContainer = wrap;
    statusBar()->addWidget(wrap, 1);
    updateStatusBarVisibility();
}

void MainWindow::onDismissThirdPartyDisclaimer()
{
    m_settings.thirdPartyDisclaimerDismissed = true;
    m_settings.save();
    if (!m_disclaimerContainer)
        return;
    statusBar()->removeWidget(m_disclaimerContainer);
    QWidget *w = m_disclaimerContainer;
    m_disclaimerContainer = nullptr;
    w->deleteLater();
    updateStatusBarVisibility();
}

void MainWindow::onRestoreThirdPartyDisclaimer()
{
    m_settings.thirdPartyDisclaimerDismissed = false;
    m_settings.save();
    setupDisclaimerBar();
}

void MainWindow::setupMenuBar()
{
    m_remoteAccess = new RemoteAccessMonitor(this);
    m_remoteWorkflows = new RemoteWorkflowMonitor(this);
    connect(m_remoteAccess, &RemoteAccessMonitor::changed, this, [this]() {
        m_remoteWorkflows->setAccessUnlocked(m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked);
    });
    m_notifications = new NotificationBell(*m_remoteAccess, menuBar());
#ifdef Q_OS_MACOS
    // The macOS menu bar is global and cannot host a widget accessory.
    auto *notifications = new QToolBar(tr("Remote access"), this);
    notifications->setObjectName("remoteAccessToolbar");
    notifications->setMovable(false);
    notifications->setFloatable(false);
    auto *spacer = new QWidget(notifications);
    spacer->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Preferred);
    notifications->addWidget(spacer);
    notifications->addWidget(m_notifications);
    addToolBar(Qt::TopToolBarArea, notifications);
    setUnifiedTitleAndToolBarOnMac(true);
#else
    menuBar()->setCornerWidget(m_notifications, Qt::TopRightCorner);
#endif
    connect(m_notifications, &NotificationBell::securitySettingsRequested, this, [this]() {
        openSettings(true);
    });
    QMenu *file = menuBar()->addMenu(tr("File"));
    file->addAction(tr("Open project folder…"), this, &MainWindow::onFileOpenProject, QKeySequence::Open);
    file->addAction(tr("Refresh app list"), this, &MainWindow::onRefreshAppList, QKeySequence::Refresh);
    file->addSeparator();
    m_launcherLock = new LauncherLock(this, [this] { return canQuitWhileLocked(); });
    auto *lockAction = file->addAction(tr("Lock Dockpipe"));
    lockAction->setObjectName(QStringLiteral("lockLauncher"));
    connect(lockAction, &QAction::triggered, m_launcherLock, &LauncherLock::lock);
    file->addAction(tr("Quit"), this, &MainWindow::quitLauncher, QKeySequence::Quit);

    QMenu *view = menuBar()->addMenu(tr("View"));
    view->setObjectName("workspaceViewMenu");
    auto *modeGroup = new QActionGroup(this);
    m_pageGroup = modeGroup;
    const QStringList pages{tr("Apps"), tr("Workflows"), tr("Environments"), tr("Containers"), tr("System"), tr("Files"), tr("Git"), tr("Browser"), tr("Cockpit · Experimental"), tr("Terminal"), tr("Remote Desktop")};
    for (int page = 0; page < pages.size(); ++page) {
        auto *action = view->addAction(pages[page]);
        action->setCheckable(true);
        modeGroup->addAction(action);
        m_pageActions.append(action);
        connect(action, &QAction::triggered, this, [this, page]() {
            selectPage(page);
        });
    }
    view->removeAction(m_pageActions[cockpitPageIndex]);
    view->addAction(m_pageActions[cockpitPageIndex]);
    m_addDashboardAction = view->addAction(tr("New dashboard…"), this, &MainWindow::createDashboard);
    m_addDashboardAction->setObjectName("newDashboardAction");
    m_fullscreenAction = view->addAction(tr("Full screen"), this, &MainWindow::toggleDashboardFullscreen);
    m_fullscreenAction->setObjectName("dashboardFullscreenAction");
    m_fullscreenAction->setCheckable(true);
    m_fullscreenAction->setShortcut(QKeySequence(Qt::Key_F11));
    addAction(m_fullscreenAction);
    view->addSeparator();
    m_actSidebar = view->addAction(tr("Show sidebar"));
    m_actSidebar->setObjectName("toggleSidebarAction");
    m_actSidebar->setCheckable(true);
    m_actSidebar->setChecked(m_settings.sidebarVisible);
    m_actSidebar->setShortcut(QKeySequence(Qt::CTRL | Qt::Key_B));
    m_actSidebar->setIcon(CanvasIcons::icon(CanvasIcons::Symbol::Sidebar));
    auto *sidebarToggle = new QToolButton;
    sidebarToggle->setObjectName("toggleSidebarButton");
    sidebarToggle->setAutoRaise(true);
    sidebarToggle->setDefaultAction(m_actSidebar);
    sidebarToggle->setToolButtonStyle(Qt::ToolButtonIconOnly);
    sidebarToggle->setIconSize(QSize(20, 20));
    sidebarToggle->setFixedSize(32, 32);
    const auto updateSidebarHint = [this, sidebarToggle]() {
        const QString label = m_actSidebar->isChecked() ? tr("Hide sidebar") : tr("Show sidebar");
        sidebarToggle->setAccessibleName(label);
        sidebarToggle->setToolTip(label + " (" + m_actSidebar->shortcut().toString(QKeySequence::NativeText) + ")");
    };
    updateSidebarHint();
    auto *sidebarControl = new QWidget;
    sidebarControl->setObjectName("sidebarControl");
    auto *sidebarControlLayout = new QHBoxLayout(sidebarControl);
    sidebarControlLayout->setContentsMargins(12, 4, 16, 4);
    sidebarControlLayout->addWidget(sidebarToggle);
    menuBar()->setCornerWidget(sidebarControl, Qt::TopLeftCorner);
    connect(m_actSidebar, &QAction::toggled, this, [this, updateSidebarHint](bool visible) {
        m_settings.sidebarVisible = visible;
        updateDashboardFullscreen();
        m_settings.save();
        updateSidebarHint();
    });

    QMenu *settingsMenu = menuBar()->addMenu(tr("Settings"));
    settingsMenu->addAction(tr("Preferences…"), this, &MainWindow::onOpenSettings);

    QMenu *packagesMenu = menuBar()->addMenu(tr("Packages"));
    packagesMenu->addAction(tr("Manage Packages…"), this, &MainWindow::onManagePackages);
    m_packagePagesMenu = packagesMenu->addMenu(tr("Package pages"));
    m_packagePagesMenu->setObjectName("packagePagesMenu");
    m_packagePagesMenu->setToolTipsVisible(true);
    m_packagePagesMenu->setEnabled(false);

    QMenu *help = menuBar()->addMenu(tr("Help"));
    help->addAction(tr("About Dockpipe…"), this, &MainWindow::onAbout);
    help->addSeparator();
    help->addAction(tr("Show notice in status bar again"), this, &MainWindow::onRestoreThirdPartyDisclaimer);
    help->addAction(tr("Third-party software notice…"), this, [this]() {
        QMessageBox::information(
            this, tr("Third-party software"),
            tr("Dockpipe is the GUI shell for Dockpipe workflows. It does not ship or bundle third-party "
               "applications.\n\n"
               "If a workflow needs external tools, you install them yourself from official sources. Use of "
               "those products is subject to their respective licensors’ terms."));
    });

    view->addSeparator();
    auto *viewGroup = new QActionGroup(this);
    m_actIcons = view->addAction(tr("Icon grid"));
    m_actIcons->setCheckable(true);
    viewGroup->addAction(m_actIcons);
    m_actList = view->addAction(tr("Compact list"));
    m_actList->setCheckable(true);
    viewGroup->addAction(m_actList);
    connect(m_actIcons, &QAction::triggered, this, &MainWindow::onViewIconGrid);
    connect(m_actList, &QAction::triggered, this, &MainWindow::onViewCompactList);
}

void MainWindow::onAbout()
{
    QMessageBox box(this);
    box.setWindowTitle(tr("About Dockpipe"));
    box.setIcon(QMessageBox::Information);
    box.setTextFormat(Qt::RichText);
    box.setTextInteractionFlags(Qt::TextBrowserInteraction);
    box.setText(
        tr("<h3>Dockpipe</h3>"
           "<p>Version: %1</p>"
           "<p>Dockpipe is the desktop shell and local-first workspace surface for Dockpipe workflows.</p>"
           "<p><a href=\"https://dockpipe.com\">dockpipe.com</a></p>")
            .arg(QCoreApplication::applicationVersion().toHtmlEscaped()));
    box.setStandardButtons(QMessageBox::Ok);
    box.exec();
}

void MainWindow::applyUiMode()
{
    m_actIcons->blockSignals(true);
    m_actList->blockSignals(true);

    m_stack->setCurrentIndex(m_settings.isAdvanced() ? 1 : 0);
    selectPage(m_stack->currentIndex());
    m_pageActions[m_stack->currentIndex()]->setChecked(true);
    const bool basic = !m_settings.isAdvanced();
    m_actIcons->setEnabled(basic);
    m_actList->setEnabled(basic);
    m_actIcons->setChecked(basic && m_settings.isBasicIcons());
    m_actList->setChecked(basic && !m_settings.isBasicIcons());
    m_basicWidget->setViewIconMode(m_settings.isBasicIcons());
    m_basicWidget->setRecentProjects(m_settings.recentProjectFolders);
    m_basicWidget->setContinueLastVisible(!m_settings.projectFolder.isEmpty()
                                           || !m_settings.recentProjectFolders.isEmpty());
    if (basic) {
        if (m_settings.projectFolder.isEmpty())
            m_basicWidget->showHomePage();
        else
            m_basicWidget->showWorkspacePage();
    }

    m_actIcons->blockSignals(false);
    m_actList->blockSignals(false);

    rebuildAdvancedContextList();
    updateBasicPage();
    refreshInlineConsole();
}

void MainWindow::onViewBasic()
{
    m_settings.uiMode = QStringLiteral("basic");
    m_settings.save();
    applyUiMode();
}

void MainWindow::onViewAdvanced()
{
    m_settings.uiMode = QStringLiteral("advanced");
    m_settings.save();
    applyUiMode();
}

void MainWindow::onViewIconGrid()
{
    m_settings.basicView = QStringLiteral("icons");
    m_settings.save();
    m_basicWidget->setViewIconMode(true);
    m_actIcons->setChecked(true);
    m_actList->setChecked(false);
}

void MainWindow::onViewCompactList()
{
    m_settings.basicView = QStringLiteral("list");
    m_settings.save();
    m_basicWidget->setViewIconMode(false);
    m_actIcons->setChecked(false);
    m_actList->setChecked(true);
}

void MainWindow::onOpenSettings()
{
    openSettings(false);
}

void MainWindow::openSettings(bool showSecurity)
{
    if (showLockScreenIfLocked())
        return;

    auto *dialog = findChild<SettingsDialog *>(QString(), Qt::FindDirectChildrenOnly);
    if (dialog && dialog->isVisible()) {
        if (showSecurity)
            dialog->showSecurityPage();
        dialog->raise();
        dialog->activateWindow();
        return;
    }

    dialog = new SettingsDialog(m_settings, this);
    dialog->setAttribute(Qt::WA_DeleteOnClose);
    dialog->setWindowModality(Qt::ApplicationModal);
    if (showSecurity)
        dialog->showSecurityPage();

    connect(dialog, &QDialog::finished, this, [this, dialog](int result) {
        m_remoteAccess->refresh();
        m_remoteWidget->refresh();
        if (result == QDialog::Accepted && saveSettings(dialog->updatedSettings()))
            offerLanguageRestart();
    });
    dialog->show();
}

void MainWindow::offerLanguageRestart()
{
    const QString activeLanguage = LauncherTranslations::activeLanguage();
    const QString requestedLanguage = LauncherTranslations::resolveLanguage(
        LauncherTranslations::savedLanguage(), QLocale::system().uiLanguages());
    if (activeLanguage.isEmpty() || requestedLanguage == activeLanguage)
        return;

    QMessageBox prompt(QMessageBox::Information, tr("Restart Dockpipe"),
        tr("Your language is saved. Restart Dockpipe now to apply it? Open terminal sessions will close."),
        QMessageBox::NoButton, this);
    prompt.setObjectName("languageRestartPrompt");
    auto *restart = prompt.addButton(tr("Restart now"), QMessageBox::AcceptRole);
    restart->setObjectName("languageRestartNow");
    auto *later = prompt.addButton(tr("Later"), QMessageBox::RejectRole);
    later->setObjectName("languageRestartLater");
    prompt.setDefaultButton(restart);
    prompt.setEscapeButton(later);
    prompt.exec();
    if (prompt.clickedButton() == restart) {
        confirmQuitAsync([this](bool accepted) {
            if (accepted)
                emit restartRequested();
        });
    }
}

bool MainWindow::canQuitWhileLocked() const
{
    if (m_sessions.hasSessions())
        return false;

    if (property("leaveConfirmationPending").toBool() || property("workspaceChangePending").toBool()
        || (m_projectGit && m_projectGit->busy()) || m_cockpit)
        return false;

    for (const auto *editor : findChildren<ProjectFilesWidget *>()) {
        if (editor->hasUnsavedChanges() || editor->filesOperationPending())
            return false;
    }
    for (const auto *editor : findChildren<WorkflowEditorWidget *>()) {
        // The workflow document includes inspector edits as well as its source.
        if (editor->operationPending() || !editor->workflowPath().isEmpty())
            return false;
    }
    for (const auto *git : findChildren<GitConflictWidget *>()) {
        if (git->hasUnsavedChanges())
            return false;
    }
    return true;
}

void MainWindow::confirmQuitAsync(std::function<void(bool)> completion)
{
    if (property("leaveConfirmationPending").toBool() || property("workspaceChangePending").toBool()) {
        completion(false);
        return;
    }
    if (m_projectGit && m_projectGit->busy()) {
        statusBar()->showMessage(tr("Wait for the Git action to finish, or cancel it in Git before quitting."), 8000);
        completion(false);
        return;
    }
    if (m_cockpit && !m_cockpit->confirmLeave()) {
        completion(false);
        return;
    }
    setProperty("leaveConfirmationPending", true);
    const QPointer<MainWindow> guard(this);
    auto filesFinished = [guard, completion = std::move(completion)](bool accepted) mutable {
        if (!guard)
            return;
        if (!accepted) {
            guard->setProperty("leaveConfirmationPending", false);
            completion(false);
            return;
        }
        guard->confirmDashboardCloseAsync([guard, completion = std::move(completion)](bool accepted) {
            if (!guard)
                return;
            if (!accepted) {
                guard->setProperty("leaveConfirmationPending", false);
                completion(false);
                return;
            }

            // All leave prompts succeeded. Do not accept new edits while
            // sessions drain or the final close event waits in the queue.
            guard->setEnabled(false);
            if (!guard->m_sessions.hasSessions()) {
                guard->setProperty("leaveConfirmationPending", false);
                completion(true);
                return;
            }

            guard->statusBar()->showMessage(tr("Stopping workflows before quitting…"));
            connect(&guard->m_sessions, &SessionManager::shutdownFinished, guard.data(),
                    [guard, completion = std::move(completion)] {
                guard->setProperty("leaveConfirmationPending", false);
                completion(true);
            }, Qt::SingleShotConnection);
            guard->m_sessions.beginShutdown();
        });
    };
    auto workflowFinished = [guard, filesFinished = std::move(filesFinished)](bool accepted) mutable {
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
    auto gitFinished = [guard, workflowFinished = std::move(workflowFinished)](bool accepted) mutable {
        if (!guard)
            return;
        if (!accepted) {
            workflowFinished(false);
            return;
        }
        if (guard->m_workflowEditor)
            guard->m_workflowEditor->confirmDiscardChangesAsync(std::move(workflowFinished));
        else
            workflowFinished(true);
    };
    if (m_projectGit)
        m_projectGit->confirmLeaveAsync(std::move(gitFinished));
    else
        gitFinished(true);
}

void MainWindow::resizeEvent(QResizeEvent *event)
{
    QMainWindow::resizeEvent(event);
    const bool dashboardFullscreen = isFullScreen() && m_stack && qobject_cast<DashboardPage *>(m_stack->currentWidget());
    updateWorkspaceLayout(dashboardFullscreen);
}

void MainWindow::updateWorkspaceLayout(bool dashboardFullscreen)
{
    if (!m_navigationRail || !m_compactNavigation || !m_workspaceBarLayout)
        return;

    const int logicalWidth = centralWidget() ? centralWidget()->width() : width();
    const auto presentation = dockpipe::ui::widthClass(logicalWidth);
    const bool narrow = presentation != dockpipe::ui::WidthClass::Expanded;
    const bool compact = presentation == dockpipe::ui::WidthClass::Compact;
    if (m_splitView)
        m_splitView->setLayoutOrientation(narrow ? Qt::Vertical : Qt::Horizontal);
    const bool showRail = !dashboardFullscreen && !narrow && m_settings.sidebarVisible;
    const bool showCompactNavigation = !dashboardFullscreen && !showRail;
    const auto *focus = QApplication::focusWidget();
    const bool railHadFocus = focus && m_navigationRail->isAncestorOf(focus);
    const bool compactNavigationHadFocus = m_compactNavigation->hasFocus();
    m_navigationRail->setVisible(showRail);
    m_compactNavigation->setVisible(showCompactNavigation);
    if (showCompactNavigation)
        m_navigation->updateCompactButton(*m_compactNavigation, logicalWidth);
    if (showCompactNavigation && railHadFocus)
        m_compactNavigation->setFocus(Qt::OtherFocusReason);
    else if (showRail && compactNavigationHadFocus)
        m_navigation->setFocus(Qt::OtherFocusReason);

    m_workspaceBarLayout->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
    m_workspaceBarLayout->setContentsMargins(compact ? 12 : 28, compact ? 8 : 12, compact ? 12 : 28, compact ? 8 : 12);
    m_workspaceBarLayout->setSpacing(compact ? 6 : 12);
    m_workspaceBarLabel->setVisible(!compact);
    m_workspacePath->setVisible(!compact);
    m_workspaceButton->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
    updateWorkflowLayout(compact);
}

void MainWindow::ensureBrowser()
{
    if (m_browserWidget)
        return;

    m_browserWidget = new RemoteBrowserWidget(QStringLiteral("main-browser"), m_stack);
    const auto updateAccess = [this] {
        m_browserWidget->setMachineCatalog(m_workspaceMachineMenu ? m_workspaceMachineMenu->catalog() : QJsonArray{},
            m_remoteAccess && m_remoteAccess->state() == RemoteAccessMonitor::State::Unlocked);
    };
    updateAccess();
    if (m_remoteAccess) {
        connect(m_remoteAccess, &RemoteAccessMonitor::changed, m_browserWidget, updateAccess);
        connect(m_browserWidget, &RemoteBrowserWidget::unlockRequested, m_remoteAccess, &RemoteAccessMonitor::unlock);
    }
    connect(m_browserWidget, &RemoteBrowserWidget::refreshRequested, this, &MainWindow::refreshWorkspaceMachines);
    connect(m_browserWidget, &RemoteBrowserWidget::activeViewChanged, this, &MainWindow::updateSideFocusActions);
    updateWorkspaceMachineAccess();
    const QSignalBlocker blocker(m_stack);
    QWidget *placeholder = m_stack->widget(browserPageIndex);
    m_stack->removeWidget(placeholder);
    m_stack->insertWidget(browserPageIndex, m_browserWidget);
    if (selectedPage() == browserPageIndex)
        m_stack->setCurrentWidget(m_browserWidget);
    delete placeholder;
}

void MainWindow::setupSideViews(QBoxLayout *workspaceLayout)
{
    auto *button = new QToolButton;
    button->setObjectName(QStringLiteral("workspaceSideView"));
    button->setText(tr("Show beside"));
    button->setAccessibleName(tr("Show a workspace tool beside this page"));
    button->setPopupMode(QToolButton::InstantPopup);
    auto *menu = new QMenu(button);
    button->setMenu(menu);

    const auto addView = [this, menu](const QString &label, int page) {
        auto *action = menu->addAction(label);
        action->setCheckable(true);
        connect(menu, &QMenu::aboutToShow, action, [this, action, page] {
            action->setChecked(m_splitView->sidePageIndex() == page);
        });
        connect(action, &QAction::triggered, this, [this, page] { showSideView(page); });
    };
    addView(tr("Terminal"), terminalPageIndex);
    addView(tr("Git"), gitPageIndex);
    addView(tr("Web Browser"), browserPageIndex);
    addView(tr("Workflows"), workflowsPageIndex);
    addView(tr("Containers"), containersPageIndex);
    addView(tr("Virtual Machines"), environmentsPageIndex);
    addView(tr("Remote Desktop"), desktopPageIndex);
    menu->addSeparator();
    auto *close = menu->addAction(tr("Close side view"));
    connect(menu, &QMenu::aboutToShow, this, [this, close] {
        close->setEnabled(m_splitView->sidePage() != nullptr);
    });
    connect(close, &QAction::triggered, this, [this] { showSideView(-1); });

    m_switchTerminalFocus = menu->addAction(tr("Switch focus between terminal and package"));
    m_switchTerminalFocus->setShortcut(QKeySequence(Qt::CTRL | Qt::SHIFT | Qt::Key_F6));
    m_switchTerminalFocus->setVisible(false);
    button->addAction(m_switchTerminalFocus);
    connect(m_switchTerminalFocus, &QAction::triggered, this, [this] {
        auto *package = qobject_cast<PackageSurfacePage *>(m_stack->currentWidget());
        if (!package || !m_terminalWidget || m_splitView->sidePage() != m_terminalWidget)
            return;
        auto *focus = QApplication::focusWidget();
        if (focus == m_terminalWidget || m_terminalWidget->isAncestorOf(focus))
            package->focusNavigationDisplay();
        else
            m_terminalWidget->focusSessionInput();
    });

    m_focusSideBrowser = menu->addAction(tr("Focus web page"));
    m_focusSideBrowser->setShortcut(QKeySequence(Qt::CTRL | Qt::SHIFT | Qt::Key_F6));
    m_focusSideBrowser->setVisible(false);
    button->addAction(m_focusSideBrowser);
    connect(m_focusSideBrowser, &QAction::triggered, this, [this] {
        if (!m_browserWidget || m_splitView->sidePage() != m_browserWidget)
            return;
        auto *view = m_browserWidget->activeView();
        if (view && view->isVisible() && view->isEnabled())
            view->setFocus(Qt::ShortcutFocusReason);
    });

    button->hide();
    workspaceLayout->addWidget(button);
    m_sideViewButton = button;
}

void MainWindow::updateSideFocusActions()
{
    m_switchTerminalFocus->setVisible(m_terminalWidget && m_splitView->sidePage() == m_terminalWidget);
    m_focusSideBrowser->setVisible(m_browserWidget && m_splitView->sidePage() == m_browserWidget
                                    && m_browserWidget->activeView());
}

void MainWindow::showSideView(int page)
{
    if (!qobject_cast<PackageSurfacePage *>(m_stack->currentWidget()))
        return;

    if (page == terminalPageIndex)
        ensureTerminal();
    else if (page == browserPageIndex)
        ensureBrowser();

    if (page < 0) {
        m_splitView->restorePage();
    } else {
        auto *tool = page == m_splitView->sidePageIndex() ? m_splitView->sidePage() : m_stack->widget(page);
        if (!tool || (page == terminalPageIndex && !m_terminalWidget) || !m_splitView->showBeside(tool))
            return;
        tool->setFocus(Qt::ShortcutFocusReason);
    }

    if (page == environmentsPageIndex) {
        if (m_surfacePages.value(QStringLiteral("dockpipe.vm")))
            m_environmentsPage->showVirtualMachineControls();
        else
            m_environmentsPage->showInventory();
    }
    updateSideFocusActions();
    updateWorkspaceToolActivity(page);
    if (page == workflowsPageIndex)
        startAdvancedContextDiscovery();
}

void MainWindow::updateWorkspaceToolActivity(int page)
{
    m_environmentsPage->setActive(page == environmentsPageIndex);
    m_environmentsPage->setTerminalInventoryActive(page == terminalPageIndex);
    if (page == environmentsPageIndex)
        m_notifications->machinesEntered();
    else
        m_notifications->machinesLeft();

    const bool cockpit = page == cockpitPageIndex && m_cockpit;
    m_dockerWidget->setActive(page == containersPageIndex
        || (cockpit && m_cockpit->resourceSection() == "containers"));
    if (page != workflowsPageIndex && m_workflowRunLogs)
        m_workflowRunLogs->hide();
    m_workflowRuns->setWorkdir(m_settings.projectFolder);
    m_workflowRuns->setActive(m_workflowSections->currentIndex() > 0
        && (page == workflowsPageIndex || (cockpit && m_cockpit->activePanel() == "workflows")));

    if (page == terminalPageIndex)
        refreshTerminalRemoteContainers();
    else if (page == gitPageIndex)
        m_projectGit->refresh();
    else if (page == containersPageIndex)
        refreshWorkspaceResources();
}

void MainWindow::refreshWorkspaceResources()
{
    m_activityWidget->setWorkdir(m_settings.projectFolder);
    m_activityWidget->refreshLocal();
    m_remoteWidget->setWorkdir(m_settings.projectFolder);
    m_remoteWidget->refresh();
}

void MainWindow::ensureTerminal()
{
    if (m_terminalWidget || !m_dashboardFactory)
        return;
    m_terminalWidget = new TerminalWidget(m_dashboardFactory->terminals(), m_settings.projectFolder, m_stack);
    const auto updateContainerTargets = [this] {
        m_terminalWidget->setEnvironmentContainers(m_environmentsPage->runningContainerTargets());
    };
    connect(m_environmentsPage, &EnvironmentsPage::containerTargetsChanged, m_terminalWidget, updateContainerTargets);
    updateContainerTargets();
    if (m_workspaceMachineMenu && !m_workspaceMachineMenu->currentTarget().isEmpty()) {
        QJsonObject selected{{"target", m_workspaceMachineMenu->currentTarget()}};
        for (const auto &value : m_workspaceMachineMenu->catalog()) {
            const auto catalog = value.toObject();
            if (catalog.value("target").toObject() == m_workspaceMachineMenu->currentTarget()) {
                selected = catalog;
                break;
            }
        }
        m_terminalWidget->setWorkspaceTarget(selected, m_workspaceMachineMenu->currentRoot());
    }
    connect(m_dashboardFactory, &DashboardWidgetFactory::workdirChanged, m_terminalWidget, &TerminalWidget::setWorkdir);
    updateWorkspaceMachineAccess();
    const QSignalBlocker blocker(m_stack);
    QWidget *placeholder = m_stack->widget(terminalPageIndex);
    m_stack->removeWidget(placeholder);
    m_stack->insertWidget(terminalPageIndex, m_terminalWidget);
    delete placeholder;
}

void MainWindow::ensureCockpit()
{
    if (m_cockpit || !m_settings.cockpit.enabled)
        return;
    auto &packages = WorkspacePackageManager::instance();
    if (!packages.ready()) {
        if (!packages.busy()) {
            connect(&packages, &WorkspacePackageManager::prepared, this, [this]() {
                ensureCockpit();
                if (m_cockpit && selectedPage() == cockpitPageIndex)
                    m_stack->setCurrentWidget(m_cockpit);
            }, Qt::SingleShotConnection);
            connect(&packages, &WorkspacePackageManager::failed, this, [this](const QString &message) {
                selectPage(0);
                statusBar()->showMessage(message, 15000);
            }, Qt::SingleShotConnection);
            packages.prepare(m_settings, false);
        }
        return;
    }
    m_cockpit = packages.createWorkspace(nullptr);
    if (!m_cockpit)
        return;
    m_cockpit->setWorkspace(m_settings.projectFolder);
    {
        const QSignalBlocker blocker(m_stack);
        QWidget *placeholder = m_stack->widget(cockpitPageIndex);
        m_stack->removeWidget(placeholder);
        m_stack->insertWidget(cockpitPageIndex, m_cockpit);
        delete placeholder;
    }
    m_cockpit->applySettings(m_settings.cockpit);
    m_cockpit->requestSettings = [this]() { onOpenSettings(); };
    m_cockpit->pageProvider = [this](const QString &key) -> QWidget * {
        if (key == "workflows")
            return m_advancedPage;
        if (key == "containers")
            return m_dockerWidget;
        if (key == "executions")
            return m_executionTabs;
        if (key == "machines")
            return m_remoteWidget;
        return nullptr;
    };
    m_cockpit->resourceSnapshot = [this](const QString &key) {
        QWidget *page = m_cockpit->pageProvider(key);
        auto *canvas = page ? page->findChild<ResourceCanvas *>() : nullptr;
        return canvas ? canvas->snapshot() : QJsonObject();
    };
    m_cockpit->resourceSelected = [this](const QString &key, const QString &id) {
        if (key == "executions")
            m_executionTabs->setCurrentIndex(0);
        QWidget *page = m_cockpit->pageProvider(key);
        auto *canvas = page ? page->findChild<ResourceCanvas *>() : nullptr;
        if (canvas && canvas->focusResource(id))
            canvas->showDetails();
    };
    m_cockpit->destinationsProvider = [this](const QString &key) {
        QJsonArray buildings;
        if (key == "workflows") {
            for (const auto &workflow : m_workspaceWorkflows) {
                if (buildings.size() == 149)
                    break;
                if (!workflow.configPath.isEmpty())
                    buildings.append(QJsonObject{{"title", workflow.displayName}, {"height", 95}, {"path", "workflow:" + workflow.configPath}});
            }
            buildings.append(QJsonObject{{"title", tr("Workflow studio")}, {"height", 110}, {"path", "panel:workflows"}});
        }
        return buildings;
    };
    m_cockpit->workflowOpener = [this](const QString &path) { return m_workflowEditor->openWorkflow(path); };
    m_cockpit->requestExit = [this]() {
        if (m_cockpit->confirmLeave())
            selectPage(0);
    };
    m_cockpit->panelActivity = [this](const QString &key, bool active) {
        if (key == "containers")
            m_dockerWidget->setActive(active || m_stack->currentWidget() == m_dockerWidget
                || m_cockpit->resourceSection() == "containers");
        else if (key == "executions") {
            m_executionExplorer->setWorkdir(m_settings.projectFolder);
            m_executionExplorer->setActive(((active || m_stack->currentWidget() == m_executionTabs) && m_executionTabs->currentIndex() == 0)
                || m_cockpit->resourceSection() == "executions");

        } else if (key == "machines" && active) {
            m_remoteWidget->setWorkdir(m_settings.projectFolder);
            m_remoteWidget->refresh();
        } else if (key == "workflows") {
            m_workflowRuns->setActive(m_workflowSections->currentIndex() > 0 && active);
            if (active)
                startAdvancedContextDiscovery();
        }
    };
}

void MainWindow::applyCockpitAvailability()
{
    const bool enabled = m_settings.cockpit.enabled;
    for (auto *files : findChildren<ProjectFilesWidget *>())
        files->applyCockpitSettings(m_settings.cockpit);
    if (!enabled && m_stack->currentIndex() == cockpitPageIndex) {
        if (m_cockpit)
            m_cockpit->closePanel();
        selectPage(0);
    }
    m_pageActions[cockpitPageIndex]->setEnabled(enabled);
    m_pageActions[cockpitPageIndex]->setVisible(enabled);
    for (int row = 0; row < m_navigation->count(); ++row) {
        if (m_navigation->item(row)->data(Qt::UserRole).toInt() == cockpitPageIndex)
            m_navigation->item(row)->setHidden(!enabled);
    }
    if (m_cockpit) {
        m_cockpit->applySettings(m_settings.cockpit);
        m_cockpit->setEnabled(enabled);
        if (!enabled) {
            m_cockpit->closePanel();
            auto *removed = m_cockpit;
            m_cockpit = nullptr;
            const QSignalBlocker blocker(m_stack);
            m_stack->removeWidget(removed);
            auto *placeholder = new QWidget;
            placeholder->setObjectName("cockpitDisabledPlaceholder");
            m_stack->insertWidget(cockpitPageIndex, placeholder);
            removed->deleteLater();
        }
    }
}

bool MainWindow::saveSettings(const LauncherSettings &settings)
{
    if (!settings.cockpit.enabled && m_cockpit && !m_cockpit->confirmLeave())
        return false;
    if (!settings.save()) {
        QMessageBox::warning(this, tr("Settings not saved"), tr("Could not save app settings. Your previous settings remain active."));
        return false;
    }
    m_settings = settings;
    applyTilingAvailability();
    applyDefaultDashboardVisibility();
    applyCockpitAvailability();
    applyGlobalRootDefault(m_settings.globalRootOverride);
    rebuildUi();
    return true;
}

void MainWindow::onManagePackages()
{
    auto *dialog = new PackageManagerDialog(m_settings.projectFolder, this);
    connect(dialog, &QDialog::finished, this, &MainWindow::onRefreshAppList);
    dialog->openFor(QApplication::focusWidget());
}

void MainWindow::onFileOpenProject()
{
    auto *dialog = new QFileDialog(this, tr("Open project folder"), m_settings.projectFolder);
    dialog->setAttribute(Qt::WA_DeleteOnClose);
    dialog->setFileMode(QFileDialog::Directory);
    dialog->setOption(QFileDialog::ShowDirsOnly);
    connect(dialog, &QFileDialog::fileSelected, this, &MainWindow::onBasicOpenRecent);
    dialog->open();
}

void MainWindow::onBasicBackHome()
{
    m_basicWidget->setRecentProjects(m_settings.recentProjectFolders);
    m_basicWidget->setContinueLastVisible(!m_settings.projectFolder.isEmpty()
                                           || !m_settings.recentProjectFolders.isEmpty());
    m_basicWidget->showHomePage();
}

void MainWindow::onBasicOpenRecent(const QString &absPath)
{
    if (absPath.isEmpty())
        return;
    const QString root = QDir::cleanPath(absPath);
    setWorkflowWorkspaceAsync(root, [this, root](bool accepted) {
        if (!accepted)
            return;
        m_settings.projectFolder = root;
        m_settings.addRecentProject(m_settings.projectFolder);
        m_settings.save();
        m_basicWidget->setRecentProjects(m_settings.recentProjectFolders);
        m_basicWidget->setContinueLastVisible(true);
        m_basicWidget->showWorkspacePage();
        rebuildUi();
    });
}

void MainWindow::onBasicContinueLast()
{
    QString folder = m_settings.projectFolder;
    if (folder.isEmpty() && !m_settings.recentProjectFolders.isEmpty())
        folder = m_settings.recentProjectFolders.first();
    if (folder.isEmpty())
        return;
    const QString root = QDir::cleanPath(folder);
    setWorkflowWorkspaceAsync(root, [this, root](bool accepted) {
        if (!accepted)
            return;
        m_settings.projectFolder = root;
        m_settings.addRecentProject(m_settings.projectFolder);
        m_settings.save();
        m_basicWidget->setRecentProjects(m_settings.recentProjectFolders);
        m_basicWidget->setContinueLastVisible(true);
        m_basicWidget->showWorkspacePage();
        rebuildUi();
    });
}

void MainWindow::activateHome()
{
    const QString root = QString();
    setWorkflowWorkspaceAsync(root, [this, root](bool accepted) {
        if (!accepted)
            return;
        m_settings.uiMode = QStringLiteral("basic");
        m_settings.projectFolder.clear();
        m_settings.save();
        m_basicWidget->setRecentProjects(m_settings.recentProjectFolders);
        m_basicWidget->setContinueLastVisible(!m_settings.recentProjectFolders.isEmpty());
        m_basicWidget->showHomePage();
        startWorkflowCatalogDiscovery();
        applyUiMode();
        restoreLauncherWindow();
    });
}

void MainWindow::onRefreshAppList()
{
    startWorkflowCatalogDiscovery();
    refreshInlineConsole();
}

void MainWindow::updateBasicPage()
{
    if (m_environmentsPage)
        m_environmentsPage->setWorkspace(m_settings.projectFolder);
    if (m_dashboardFactory) {
        m_dashboardFactory->setWorkdir(m_settings.projectFolder);
        m_dashboardFactory->setWorkflows(m_workspaceWorkflows);
    }
    const QString folder = QDir::toNativeSeparators(m_settings.projectFolder);
    const QString name = QFileInfo(m_settings.projectFolder).fileName();
    QString workspaceName = name.isEmpty() ? folder : name;
    if (folder.isEmpty())
        workspaceName = tr("Open a project");
    m_workspaceButton->setText(workspaceName);
    m_workflowEditor->setWorkspaceMenu(workspaceName, m_workspaceButton->menu());
    m_workspaceButton->setToolTip(folder);
    m_workspacePath->setText(folder);
    m_workspacePath->setToolTip(folder);
    updateWorkspaceMachineLabels();
    m_remoteWidget->setWorkdir(m_settings.projectFolder);
    m_activityWidget->setWorkdir(m_settings.projectFolder);
    m_executionExplorer->setWorkdir(m_settings.projectFolder);
    m_workflowRuns->setWorkdir(m_settings.projectFolder);
    m_activityWidget->refreshLocal();
    if (m_settings.projectFolder.isEmpty()) {
        m_basicAppsLoading = false;
        m_basicApps.clear();
        m_basicWidget->setApps({});
        m_basicWidget->setAppDiscoveryLoading(false);
        m_basicWidget->setRunningByWorkflow({});
        m_basicWidget->clearLaunchingWorkflow();
        return;
    }
    m_basicWidget->setApps(m_basicApps);
    m_basicWidget->setAppDiscoveryLoading(m_basicAppsLoading);

    QHash<QString, bool> run;
    if (!m_settings.projectFolder.isEmpty()) {
        const QString wd = QDir::cleanPath(m_settings.projectFolder);
        for (const Context &c : m_store.contexts) {
            if (QDir::cleanPath(c.workdir) != wd)
                continue;
            if (m_sessions.isRunning(c.id))
                run.insert(c.workflow, true);
        }
    }
    m_basicWidget->setRunningByWorkflow(run);
    if (!m_basicLaunchingWorkflowId.isEmpty()) {
        if (m_basicLaunchingTimer && !m_basicLaunchingTimer->isActive())
            m_basicLaunchingTimer->start();
        QString label = m_basicLaunchingWorkflowId;
        for (const WorkflowMeta &meta : m_basicApps) {
            QString metaWorkflowId = meta.workflowId;
            if (metaWorkflowId == QStringLiteral("pipeon") || metaWorkflowId == QStringLiteral("Pipeon"))
                metaWorkflowId = QStringLiteral("pipeon-dev-stack");
            if (metaWorkflowId == m_basicLaunchingWorkflowId) {
                label = meta.displayName;
                break;
            }
        }
        m_basicWidget->setLaunchingWorkflow(m_basicLaunchingWorkflowId, label);
    } else {
        if (m_basicLaunchingTimer)
            m_basicLaunchingTimer->stop();
        m_basicWidget->clearLaunchingWorkflow();
    }
}

void MainWindow::refreshSessionUi()
{
    applyAdvancedContextFilter();
    updateBasicPage();
    refreshInlineConsole();
}

void MainWindow::onBasicLaunch(const QString &workflowId)
{
    if (m_settings.projectFolder.isEmpty()) {
        QMessageBox::information(this, tr("Dockpipe"),
                                 tr("Choose a project folder first (File → Open project folder, or Choose folder…)."));
        return;
    }
    m_settings.addRecentProject(m_settings.projectFolder);
    m_settings.save();
    m_basicWidget->setRecentProjects(m_settings.recentProjectFolders);
    QString effectiveWorkflowId = workflowId;
    if (effectiveWorkflowId == QStringLiteral("pipeon") || effectiveWorkflowId == QStringLiteral("Pipeon"))
        effectiveWorkflowId = QStringLiteral("pipeon-dev-stack");
    WorkflowMeta meta;
    for (const WorkflowMeta &candidate : m_basicApps) {
        QString metaWorkflowId = candidate.workflowId;
        if (metaWorkflowId == QStringLiteral("pipeon") || metaWorkflowId == QStringLiteral("Pipeon"))
            metaWorkflowId = QStringLiteral("pipeon-dev-stack");
        if (metaWorkflowId == effectiveWorkflowId) {
            meta = candidate;
            m_basicLaunchingWorkflowId = effectiveWorkflowId;
            break;
        }
    }
    if (!meta.supported) {
        m_basicLaunchingWorkflowId.clear();
        QMessageBox::information(this, tr("Workflow unavailable"), meta.catalogDescription());
        return;
    }
    if (m_basicLaunchingWorkflowId.isEmpty())
        m_basicLaunchingWorkflowId = effectiveWorkflowId;
    updateBasicPage();

    const auto workspace = m_settings.projectFolder;
    QTimer::singleShot(0, this, [this, workspace, effectiveWorkflowId, meta]() {
        if (workspace != m_settings.projectFolder) {
            m_basicLaunchingWorkflowId.clear();
            updateBasicPage();
            return;
        }

        Context *c = ensureBasicWorkflowContext(effectiveWorkflowId);
        if (!c) {
            m_basicLaunchingContextId.clear();
            m_basicLaunchingWorkflowId.clear();
            updateBasicPage();
            return;
        }
        configureContextForWorkflow(*c, meta, false, [this, meta](Context *configured) {
            if (!configured) {
                m_basicLaunchingContextId.clear();
                m_basicLaunchingWorkflowId.clear();
                updateBasicPage();
                return;
            }

            m_basicLaunchingContextId = configured->id;
            if (launchPackageAwareContext(*configured, workflowLaunchOptions(meta))) {
                refreshSessionUi();
            } else if (!m_sessions.isRunning(configured->id)) {
                m_basicLaunchingContextId.clear();
                m_basicLaunchingWorkflowId.clear();
                updateBasicPage();
                QMessageBox::warning(this, tr("Dockpipe"), tr("Could not start dockpipe (see stderr)."));
            }
        });
    });
}

void MainWindow::onBasicConfigure(const QString &workflowId)
{
    if (workflowId.trimmed().isEmpty() || m_settings.projectFolder.trimmed().isEmpty())
        return;
    const WorkflowMeta meta = findWorkflowMeta(m_settings.projectFolder, workflowId, QString());
    Context *c = ensureBasicWorkflowContext(workflowId);
    if (!c)
        return;
    configureContextForWorkflow(*c, meta, true);
}

Context *MainWindow::ensureBasicWorkflowContext(const QString &workflowId)
{
    Context *c = findContext(m_settings.projectFolder, workflowId, QString());
    if (!c) {
        Context nc = Context::createNew();
        nc.workdir = m_settings.projectFolder;
        nc.workflow = workflowId;
        nc.dockpipeBinary = DockpipeChoices::preferredDockpipeBinary(m_settings.projectFolder);
        nc.label = QFileInfo(m_settings.projectFolder).fileName() + QStringLiteral(" — ") + workflowId;
        m_store.contexts.append(nc);
        m_store.save();
        c = &m_store.contexts.last();
    } else if (c->dockpipeBinary.trimmed().isEmpty() || c->dockpipeBinary.trimmed() == QStringLiteral("dockpipe")) {
        c->dockpipeBinary = DockpipeChoices::preferredDockpipeBinary(m_settings.projectFolder);
        m_store.save();
    }
    return c;
}

WorkflowMeta MainWindow::findWorkflowMeta(const QString &workdir, const QString &workflowId, const QString &workflowFile) const
{
    if (QDir::cleanPath(workdir) == QDir::cleanPath(m_settings.projectFolder)) {
        for (const WorkflowMeta &meta : m_workspaceWorkflows) {
            if (!workflowFile.isEmpty() && QDir::cleanPath(meta.configPath) == QDir::cleanPath(workflowFile))
                return meta;
            if (!workflowId.isEmpty() && meta.workflowId == workflowId)
                return meta;
        }
        return WorkflowMeta{};
    }
    if (!workflowId.trimmed().isEmpty()) {
        for (const WorkflowMeta &meta : m_basicApps) {
            QString metaWorkflowId = meta.workflowId;
            if (metaWorkflowId == QStringLiteral("pipeon") || metaWorkflowId == QStringLiteral("Pipeon"))
                metaWorkflowId = QStringLiteral("pipeon-dev-stack");
            if (metaWorkflowId == workflowId)
                return meta;
        }
    }
    return WorkflowMeta{};
}

SessionLaunchOptions MainWindow::workflowLaunchOptions(const WorkflowMeta &meta)
{
    SessionLaunchOptions options;
    std::function<void(const QVector<WorkflowInputMeta> &)> collectNames;
    collectNames = [&](const QVector<WorkflowInputMeta> &inputs) {
        for (const auto &input : inputs) {
            if (!input.envName.isEmpty() && input.attributes.value("password") != "true"
                && input.attributes.value("secret") != "true")
                options.workflowInputOverrideNames.insert(input.envName);
            collectNames(input.children);
        }
    };
    collectNames(meta.inputs);
    return options;
}

void MainWindow::configureContextForWorkflow(Context &ctx, const WorkflowMeta &meta, bool forceDialog,
                                             std::function<void(Context *)> completion)
{
    const auto complete = [completion = std::move(completion)](Context *context) {
        if (completion)
            completion(context);
    };
    ctx.transientLaunchEnv.clear();
    const SessionLaunchOptions options = workflowLaunchOptions(meta);
    if (meta.workflowId.trimmed().isEmpty())
        return complete(nullptr);
    if (meta.inputs.isEmpty()) {
        if (forceDialog && meta.source == "vscode") {
            QMessageBox::information(this, tr("VS Code workflow"),
                tr("No declared inputs. Use Clone to workflows to edit this configuration."));
            return complete(nullptr);
        }
        if (forceDialog)
            return complete(openWorkflowConfig(meta) ? &ctx : nullptr);
        return complete(&ctx);
    }
    QSet<QString> transientNames;
    std::function<void(const QVector<WorkflowInputMeta> &)> collectInputNames;
    collectInputNames = [&](const QVector<WorkflowInputMeta> &inputs) {
        for (const auto &input : inputs) {
            if (!input.envName.isEmpty() && (input.attributes.value("password") == "true"
                || input.attributes.value("secret") == "true"))
                transientNames.insert(input.envName);
            collectInputNames(input.children);
        }
    };
    collectInputNames(meta.inputs);
    const QMap<QString, QString> currentValues = parseEnvAssignments(ctx.extraDockpipeEnv);
    QMap<QString, QString> prunedValues = pruneStaleWorkflowValues(meta, currentValues);
    for (const auto &name : transientNames)
        prunedValues.remove(name);
    if (prunedValues != currentValues) {
        ctx.extraDockpipeEnv = formatEnvAssignments(prunedValues, options.workflowInputOverrideNames);
        m_store.save();
    }
    if (!forceDialog && !workflowNeedsConfigPrompt(meta, prunedValues))
        return complete(&ctx);
    const auto contextId = ctx.id;
    const auto expectedWorkdir = ctx.workdir;
    const auto expectedWorkflow = ctx.workflow;
    const auto expectedFile = ctx.workflowFile;
    const auto expectedValues = ctx.extraDockpipeEnv;
    const auto selectedWorkspace = m_settings.projectFolder;
    auto *dialog = new WorkflowLaunchDialog(meta, prunedValues, this);
    connect(dialog, &QDialog::finished, this,
            [this, dialog, contextId, expectedWorkdir, expectedWorkflow, expectedFile, expectedValues,
             selectedWorkspace, prunedValues, transientNames, options, complete](int result) {
        if (result != QDialog::Accepted || selectedWorkspace != m_settings.projectFolder)
            return complete(nullptr);

        auto *configured = findContext(expectedWorkdir, expectedWorkflow, expectedFile);
        if (!configured || configured->id != contextId || configured->extraDockpipeEnv != expectedValues)
            return complete(nullptr);

        auto merged = prunedValues;
        const auto edited = dialog->values();
        for (auto it = edited.cbegin(); it != edited.cend(); ++it) {
            if (transientNames.contains(it.key())) {
                configured->transientLaunchEnv.insert(it.key(), it.value());
                merged.remove(it.key());
            } else {
                merged.insert(it.key(), it.value());
            }
        }

        configured->extraDockpipeEnv = formatEnvAssignments(merged, options.workflowInputOverrideNames);
        m_store.save();
        complete(configured);
    });
    dialog->openFor(QApplication::focusWidget());
}

bool MainWindow::openWorkflowConfig(const WorkflowMeta &meta)
{
    if (meta.configPath.trimmed().isEmpty()) {
        QMessageBox::information(this, tr("Dockpipe"),
                                 tr("This workflow does not expose app-managed settings."));
        return false;
    }
    const QString configPath = QDir::cleanPath(meta.configPath);
    if (!QFileInfo::exists(configPath)) {
        QMessageBox::warning(this, tr("Dockpipe"),
                             tr("The workflow file could not be found:\n%1").arg(QDir::toNativeSeparators(configPath)));
        return false;
    }
    if (!QDesktopServices::openUrl(QUrl::fromLocalFile(configPath))) {
        QMessageBox::warning(this, tr("Dockpipe"),
                             tr("Could not open the workflow file:\n%1").arg(QDir::toNativeSeparators(configPath)));
        return false;
    }
    return true;
}

void MainWindow::setupTray()
{
    if (!QSystemTrayIcon::isSystemTrayAvailable()) {
        if (m_tray && m_tray->isVisible()) {
            m_tray->hide();
            // A desktop-shell restart must not strand a hidden launcher.
            if (!isVisible())
                restoreLauncherWindow();
        }
        return;
    }
    if (m_tray) {
        if (!m_tray->isVisible())
            m_tray->show();
        return;
    }
    m_tray = new QSystemTrayIcon(QGuiApplication::windowIcon(), this);
    m_tray->setToolTip(tr("Dockpipe"));
    auto *menu = new QMenu(this);
    m_launcherLock->setTrayMenu(menu);
    menu->addAction(tr("Show"), this, &MainWindow::restoreLauncherWindow);
    menu->addSeparator();
    menu->addAction(tr("Quit"), this, &MainWindow::quitLauncher);
    m_tray->setContextMenu(menu);
    connect(m_tray, &QSystemTrayIcon::activated, this, &MainWindow::onTrayActivate);
    m_tray->show();
}

void MainWindow::onTrayActivate(QSystemTrayIcon::ActivationReason reason)
{
    if (reason == QSystemTrayIcon::Trigger || reason == QSystemTrayIcon::DoubleClick) {
        if (isVisible())
            hide();
        else
            restoreLauncherWindow();
    }
}

void MainWindow::closeEvent(QCloseEvent *event)
{
    if (property("closeConfirmed").toBool()) {
        setProperty("closeConfirmed", false);
        QMainWindow::closeEvent(event);
        return;
    }
    if (m_tray && m_tray->isVisible() && QSystemTrayIcon::isSystemTrayAvailable()) {
        persistDashboards();
        releaseDashboardWindows();
        hide();
        event->ignore();
        return;
    }
    event->ignore();
    confirmQuitAsync([this](bool accepted) {
        if (!accepted)
            return;
        releaseDashboardWindows();
        setProperty("closeConfirmed", true);
        // A nested QWidget::close() can be ignored while the originating close
        // event is active. Async approval retries after that event has returned.
        QTimer::singleShot(0, this, [this] {
            if (!property("closeConfirmed").toBool())
                return;
            // A hidden window cannot trigger lastWindowClosed. Quit explicitly
            // if the tray hid the launcher while the sessions were draining.
            if (!isVisible()) {
                setProperty("closeConfirmed", false);
                QCoreApplication::exit(0);
                return;
            }
            close();
        });
    });
    if (property("closeConfirmed").toBool()) {
        setProperty("closeConfirmed", false);
        QMainWindow::closeEvent(event);
    }
}

MainWindow::~MainWindow()
{
    syncPackageSurfaces({});
    releaseDashboardWindows();
}

void MainWindow::clearContextList()
{
    while (m_list->count() > 0) {
        QListWidgetItem *it = m_list->item(0);
        QWidget *w = m_list->itemWidget(it);
        m_list->removeItemWidget(it);
        delete w;
        delete m_list->takeItem(0);
    }
}

void MainWindow::rebuildAdvancedContextList()
{
    const bool hasProject = !m_settings.projectFolder.isEmpty();
    if (!hasProject) {
        m_advancedDiscoveryLoading = false;
        m_advancedSourceContexts.clear();
        applyAdvancedContextFilter();
        return;
    }
    startAdvancedContextDiscovery();
}

void MainWindow::applyAdvancedContextFilter()
{
    QString selectedKey;
    if (Context *current = currentAdvancedDisplayContext())
        selectedKey = contextDisplayKey(*current);

    if (m_list)
        m_list->setUpdatesEnabled(false);
    clearContextList();
    m_advancedContexts.clear();

    const QString filter = m_search ? m_search->text() : QString();
    int visibleCount = 0;
    const bool hasProject = !m_settings.projectFolder.isEmpty();
    const bool noProjectRows = m_advancedSourceContexts.isEmpty();

    if (m_emptyTitle && m_emptyBody) {
        if (!hasProject) {
            m_emptyTitle->setText(tr("No project selected"));
            m_emptyBody->setText(tr("Open a project folder with File → Open project folder."));
        } else if (m_advancedDiscoveryLoading) {
            m_emptyTitle->setText(tr("Loading workflows"));
            m_emptyBody->setText(tr("Dockpipe is discovering workflows for the current project folder."));
        } else if (noProjectRows) {
            m_emptyTitle->setText(tr("No workflows found"));
            m_emptyBody->setText(
                tr("No Dockpipe workflows were discovered for the current project folder."));
        } else {
            m_emptyTitle->setText(tr("No matching workflows"));
            m_emptyBody->setText(tr("Try a different search, or clear the filter to show every workflow."));
        }
    }

    int restoreRow = -1;
    QVector<Context> ordered = m_advancedSourceContexts;
    const auto recentRank = [this](const Context &context) {
        const int index = m_recentWorkflowKeys.indexOf(contextDisplayKey(context));
        return index < 0 ? m_recentWorkflowKeys.size() : index;
    };
    std::stable_sort(ordered.begin(), ordered.end(), [&](const Context &left, const Context &right) {
        return recentRank(left) < recentRank(right);
    });
    for (Context c : ordered) {
        if (Context *stored = findStoredContextForDisplay(c)) {
            c = *stored;
        } else if (c.dockpipeBinary.trimmed().isEmpty()) {
            c.dockpipeBinary = DockpipeChoices::preferredDockpipeBinary(c.workdir);
        }
        const WorkflowMeta meta = findWorkflowMeta(c.workdir, c.workflow, c.workflowFile);
        if (!contextMatchesFilter(c, filter) && !meta.catalogDescription().contains(filter.trimmed(), Qt::CaseInsensitive))
            continue;
        ++visibleCount;
        m_advancedContexts.append(c);

        bool running = false;
        bool failed = false;
        QString st = tr("Ready");
        if (Context *stored = findStoredContextForDisplay(c))
            st = statusLabel(m_sessions, stored->id, &running, &failed);

        auto *item = new QListWidgetItem;
        item->setData(Qt::UserRole, m_advancedContexts.size() - 1);
        m_list->addItem(item);
        if (!selectedKey.isEmpty() && contextDisplayKey(c) == selectedKey)
            restoreRow = m_list->count() - 1;

        Context rowContext = c;
        if (!meta.sourceLabel().isEmpty())
            rowContext.label = meta.catalogTitle();
        auto *row = new ContextRowWidget(rowContext, st, running, failed, m_list);
        const QString description = meta.catalogDescription();
        const QString toolTip = description.isEmpty() ? c.workdir.toHtmlEscaped()
            : description.toHtmlEscaped() + QStringLiteral("<br>") + c.workdir.toHtmlEscaped();
        row->setToolTip(QStringLiteral("<p>%1</p>").arg(toolTip));
        item->setSizeHint(row->sizeHint().expandedTo(QSize(0, row->minimumHeight())));
        item->setData(Qt::AccessibleTextRole, row->accessibleName());
        item->setData(Qt::AccessibleDescriptionRole, row->accessibleDescription());
        m_list->setItemWidget(item, row);
    }

    const bool empty = visibleCount == 0;
    m_emptyState->setVisible(empty);
    m_list->setVisible(!empty);
    if (!empty)
        m_list->setCurrentRow(restoreRow >= 0 ? restoreRow : 0);
    if (m_list)
        m_list->setUpdatesEnabled(true);
    updateWorkflowPreview();
}

void MainWindow::rebuildUi()
{
    startWorkflowCatalogDiscovery();
    updateBasicPage();
    refreshInlineConsole();
}

void MainWindow::onSessionChanged()
{
    if (!m_basicLaunchingContextId.isEmpty()) {
        const bool stillRunning = m_sessions.isRunning(m_basicLaunchingContextId);
        const SessionInfo si = m_sessions.info(m_basicLaunchingContextId);
        if (!stillRunning || si.ready || si.status == SessionStatus::Failed || si.status == SessionStatus::Stopped) {
            m_basicLaunchingContextId.clear();
            m_basicLaunchingWorkflowId.clear();
        }
    }
    refreshSessionUi();
}

void MainWindow::startAdvancedContextDiscovery()
{
    startWorkflowCatalogDiscovery();
}

void MainWindow::startBasicAppDiscovery()
{
    startWorkflowCatalogDiscovery();
}

void MainWindow::startWorkflowCatalogDiscovery()
{
    const QString workdir = QDir::cleanPath(m_settings.projectFolder);
    const bool hasProject = !workdir.isEmpty();

    const QString previousRequested = QDir::cleanPath(m_workflowCatalogRequestedWorkdir);
    const bool projectChanged = previousRequested != workdir;
    if (projectChanged) {
        m_workspaceWorkflows.clear();
        m_advancedSourceContexts.clear();
        m_remoteWidget->setResolvers({});
        m_remoteDesktopWidget->setResolvers({});
        if (m_dashboardFactory)
            m_dashboardFactory->setRemoteDesktopResolvers({});
        syncPackageSurfaces({});
        m_remoteWidget->setWorkdir(workdir);
    }
    m_workflowCatalogRequestedWorkdir = workdir;
    m_advancedDiscoveryRequestedWorkdir = workdir;
    m_basicAppsRequestedWorkdir = workdir;

    if (m_workflowCatalogWatcher && m_workflowCatalogWatcher->isRunning()) {
        m_advancedDiscoveryLoading = hasProject;
        m_basicAppsLoading = hasProject;
        applyAdvancedContextFilter();
        updateBasicPage();
        if (QDir::cleanPath(m_workflowCatalogRunningWorkdir) != workdir)
            m_workflowCatalogRefreshPending = true;
        return;
    }

    m_workflowCatalogRefreshPending = false;
    m_advancedDiscoveryLoading = hasProject;
    m_basicAppsLoading = hasProject;
    m_workflowCatalogRunningWorkdir = workdir;
    m_advancedDiscoveryRunningWorkdir = workdir;
    m_basicAppsRunningWorkdir = workdir;
    if (projectChanged) {
        m_advancedSourceContexts.clear();
        m_workspaceWorkflows.clear();
        m_basicApps.clear();
    }
    applyAdvancedContextFilter();
    updateBasicPage();

    if (m_workflowCatalogWatcher) {
        m_workflowCatalogWatcher->setFuture(QtConcurrent::run([workdir]() {
            AsyncWorkflowCatalogResult result;
            result.workdir = workdir;
            if (!workdir.isEmpty())
                result.repoRoot = DockpipeChoices::findRepoRoot(workdir);
            result.catalog = WorkflowCatalog::discoverCatalog(workdir.isEmpty() ? QDir::homePath() : workdir);
            return result;
        }));
    }
}

void MainWindow::applyWorkflowCatalogResult(const AsyncWorkflowCatalogResult &result)
{
    WorkflowCatalogData catalog = result.catalog;
    if (result.workdir.isEmpty())
        catalog.workflows.clear();
    m_remoteWidget->setResolvers(catalog.resolverDetails);
    m_remoteDesktopWidget->setResolvers(catalog.resolverDetails);
    if (m_dashboardFactory)
        m_dashboardFactory->setRemoteDesktopResolvers(catalog.resolverDetails);
    m_workspaceWorkflows = catalog.workflows;
    syncPackageSurfaces(catalog.resolverDetails);
    for (auto *files : findChildren<ProjectFilesWidget *>())
        FileToolsController::attach(files, catalog.resolverDetails);
    m_advancedSourceContexts = contextsFromCatalog(result.workdir, result.repoRoot, catalog);
    m_basicApps = appWorkflowsFromCatalog(catalog);
    m_advancedDiscoveryLoading = false;
    m_basicAppsLoading = false;
    m_advancedDiscoveryRunningWorkdir.clear();
    m_basicAppsRunningWorkdir.clear();
    applyAdvancedContextFilter();
    updateBasicPage();
}

void MainWindow::onAdvancedSearchChanged(const QString &)
{
    if (m_advancedSearchTimer)
        m_advancedSearchTimer->start();
    else
        applyAdvancedContextFilter();
}

void MainWindow::onSessionOutput(const QString &contextId, const QString &text)
{
    if (contextId != m_consoleContextId)
        return;
    appendInlineConsole(text);
}

void MainWindow::onSessionPrompt(const QString &contextId, const QString &payload, quint64 promptId)
{
    QPointer<QWidget> opener = QApplication::focusWidget();
    const auto bindResponse = [this, contextId, promptId](
        QDialog *dialog, std::function<QString()> response) {
        connect(dialog, &QDialog::finished, this, [this, contextId, promptId, response = std::move(response)]() {
            m_sessions.replyToPrompt(contextId, promptId, response());
        });
        connect(&m_sessions, &SessionManager::sessionPromptInvalidated, dialog, [dialog, promptId](quint64 invalidated) {
            if (promptId == invalidated)
                dialog->reject();
        });
    };

    const auto showPromptError = [this, opener, &bindResponse](const QString &message, const QString &response) {
        auto *dialog = new dockpipe::ui::ContentDialog(this, tr("Dockpipe"));
        auto *description = new QLabel(message);
        description->setWordWrap(true);
        description->setTextFormat(Qt::PlainText);
        auto *actions = new QDialogButtonBox(QDialogButtonBox::Ok);
        connect(actions, &QDialogButtonBox::accepted, dialog, &QDialog::accept);
        dialog->setContent(description, actions, 460);
        bindResponse(dialog, [response]() { return response; });
        dialog->openFor(opener, actions->button(QDialogButtonBox::Ok));
    };

    const QJsonDocument doc = QJsonDocument::fromJson(payload.toUtf8());
    if (!doc.isObject()) {
        showPromptError(tr("Received an invalid Dockpipe prompt payload."), {});
        return;
    }

    const QJsonObject obj = doc.object();
    const QString type = obj.value(QStringLiteral("type")).toString();
    const QString title = obj.value(QStringLiteral("title")).toString(tr("Dockpipe Prompt"));
    const QString message = obj.value(QStringLiteral("message")).toString();
    const QString defaultValue = obj.value(QStringLiteral("default")).toString();
    const QString intent = obj.value(QStringLiteral("intent")).toString();
    const QString automationGroup = obj.value(QStringLiteral("automation_group")).toString();
    const QString pathMode = obj.value(QStringLiteral("path_mode")).toString(QStringLiteral("open-file"));
    const QString fileFilter = obj.value(QStringLiteral("file_filter")).toString();
    const QString baseDir = obj.value(QStringLiteral("base_dir")).toString();
    const QString resourceMode = obj.value(QStringLiteral("resource_mode")).toString(QStringLiteral("select"));
    const QString resourceSelection = obj.value(QStringLiteral("resource_selection")).toString(QStringLiteral("single"));
    const QString resourceKind = obj.value(QStringLiteral("resource_kind")).toString(QStringLiteral("file"));
    const bool sensitive = obj.value(QStringLiteral("sensitive")).toBool(false);
    const bool mustExist = obj.value(QStringLiteral("must_exist")).toBool(false);

    QStringList items;
    const QJsonArray options = obj.value(QStringLiteral("options")).toArray();
    for (const QJsonValue &value : options) {
        const QString option = value.toString();
        if (!option.isEmpty())
            items.append(option);
    }
    QStringList filters;
    const QJsonArray filterValues = obj.value(QStringLiteral("filters")).toArray();
    for (const QJsonValue &value : filterValues) {
        const QString filter = value.toString();
        if (!filter.isEmpty())
            filters.append(filter);
    }
    if (filters.isEmpty() && !fileFilter.isEmpty())
        filters = fileFilter.split(QStringLiteral(";;"), Qt::SkipEmptyParts);

    if (type == QStringLiteral("confirm") || type == QStringLiteral("input") ||
        type == QStringLiteral("choice") || type == QStringLiteral("file") || type == QStringLiteral("resource")) {
        auto *dialog = new PromptDialog({type, title, message, defaultValue, intent, automationGroup, pathMode,
            fileFilter, baseDir, resourceMode, resourceSelection, resourceKind, filters, items, sensitive, mustExist}, this);
        bindResponse(dialog, [dialog]() { return dialog->response(); });
        dialog->openFor(opener);
        return;
    }

    showPromptError(tr("Unsupported prompt type from Dockpipe: %1").arg(type), defaultValue);
}

QListWidgetItem *MainWindow::currentItem()
{
    return m_list->currentItem();
}

Context *MainWindow::findContext(const QString &workdir, const QString &workflow, const QString &workflowFile)
{
    const QString wd = QDir::cleanPath(workdir);
    for (Context &c : m_store.contexts) {
        if (QDir::cleanPath(c.workdir) != wd)
            continue;
        if (c.workflow != workflow)
            continue;
        if (c.workflowFile != workflowFile)
            continue;
        return &c;
    }
    return nullptr;
}

Context *MainWindow::findStoredContextForDisplay(const Context &display)
{
    return findContext(display.workdir, display.workflow, display.workflowFile);
}

Context *MainWindow::ensureStoredContextForDisplay(const Context &display)
{
    if (Context *existing = findStoredContextForDisplay(display))
        return existing;

    Context stored = display;
    if (stored.id.trimmed().isEmpty())
        stored.id = Context::createNew().id;
    if (stored.dockpipeBinary.trimmed().isEmpty())
        stored.dockpipeBinary = DockpipeChoices::preferredDockpipeBinary(stored.workdir);
    m_store.contexts.append(stored);
    m_store.save();
    return &m_store.contexts.last();
}

Context *MainWindow::currentAdvancedDisplayContext()
{
    QListWidgetItem *it = currentItem();
    if (!it)
        return nullptr;
    bool ok = false;
    const int index = it->data(Qt::UserRole).toInt(&ok);
    if (!ok || index < 0 || index >= m_advancedContexts.size())
        return nullptr;
    return &m_advancedContexts[index];
}

Context *MainWindow::currentContext()
{
    Context *display = m_outputContext.id.isEmpty() ? activeWorkflowContext() : &m_outputContext;
    if (!display)
        return nullptr;
    return findStoredContextForDisplay(*display);
}

bool MainWindow::hasContext(const Context &c) const
{
    const QString wd = QDir::cleanPath(c.workdir);
    for (const Context &ex : m_store.contexts) {
        if (QDir::cleanPath(ex.workdir) != wd)
            continue;
        if (ex.workflow == c.workflow && ex.workflowFile == c.workflowFile)
            return true;
    }
    return false;
}

void MainWindow::onLaunch()
{
    Context *display = activeWorkflowContext();
    if (!display)
        return;
    launchWorkflow(*display);
}

void MainWindow::launchWorkflow(const Context &display, WorkflowLaunchCompletion completion)
{
    const auto group = m_workspaceMachineMenu->currentGroup();
    if (!group.isEmpty())
        return launchConnectionGroup(display, group, std::move(completion));

    launchWorkflow(display, m_workspaceMachineMenu->currentTarget(), m_workspaceMachineMenu->currentRoot(),
                   {}, {}, std::move(completion));
}

void MainWindow::launchWorkflow(const Context &display, const QJsonObject &target, const QString &root,
                                const QString &group, const QString &groupMember,
                                WorkflowLaunchCompletion completion)
{
    const auto workspace = m_settings.projectFolder;
    const auto metadata = findWorkflowMeta(display.workdir, display.workflow, display.workflowFile);
    if (QDir::cleanPath(display.workdir) == QDir::cleanPath(workspace) || !metadata.workflowId.isEmpty())
        return launchResolvedWorkflow(display, target, root, group, groupMember, metadata, std::move(completion));

    const auto key = contextDisplayKey(display);
    if (m_pendingWorkflowMetadata.contains(key)) {
        if (completion)
            completion(false);
        return;
    }

    m_pendingWorkflowMetadata.insert(key);
    const int page = m_stack->currentIndex();
    const auto workspaceTarget = m_workspaceMachineMenu->currentTarget();
    const auto workspaceRoot = m_workspaceMachineMenu->currentRoot();
    const auto workspaceGroup = m_workspaceMachineMenu->currentGroup();
    const auto pending = tr("Loading workflows");
    statusBar()->showMessage(pending);
    auto *watcher = new QFutureWatcher<WorkflowMeta>(this);
    connect(watcher, &QFutureWatcher<WorkflowMeta>::finished, this,
            [this, watcher, key, page, workspace, workspaceTarget, workspaceRoot, workspaceGroup, pending,
             display, target, root, group, groupMember, completion = std::move(completion)] {
        const auto meta = watcher->result();
        watcher->deleteLater();
        m_pendingWorkflowMetadata.remove(key);
        if (m_pendingWorkflowMetadata.isEmpty() && statusBar()->currentMessage() == pending)
            statusBar()->clearMessage();

        if (m_settings.projectFolder != workspace || m_stack->currentIndex() != page
            || m_workspaceMachineMenu->currentTarget() != workspaceTarget
            || m_workspaceMachineMenu->currentRoot() != workspaceRoot
            || m_workspaceMachineMenu->currentGroup() != workspaceGroup) {
            if (completion)
                completion(false);
            return;
        }

        launchResolvedWorkflow(display, target, root, group, groupMember, meta, completion);
    });
    watcher->setFuture(QtConcurrent::run([display]() -> WorkflowMeta {
        const auto repository = DockpipeChoices::findRepoRoot(display.workdir);
        const auto workflows = WorkflowCatalog::discoverAll(repository, display.workdir);
        for (const auto &meta : workflows) {
            if (!display.workflowFile.trimmed().isEmpty()
                && QDir::cleanPath(meta.configPath) == QDir::cleanPath(display.workflowFile)) {
                return meta;
            }
            if (!display.workflow.trimmed().isEmpty() && display.workflow == meta.workflowId)
                return meta;
        }

        return {};
    }));
}

void MainWindow::launchResolvedWorkflow(const Context &display, const QJsonObject &target, const QString &root,
                                        const QString &group, const QString &groupMember, const WorkflowMeta &meta,
                                        WorkflowLaunchCompletion completion)
{
    const auto complete = [completion = std::move(completion)](bool started) {
        if (completion)
            completion(started);
    };
    const auto node = target.value("node").toString();
    const auto member = groupMember.isEmpty() ? node : groupMember;
    if (!group.isEmpty()) {
        const auto online = connectionGroup(group).value("online").toArray();
        if (node.isEmpty() || member != node || !online.contains(target)
            || m_remoteAccess->state() != RemoteAccessMonitor::State::Unlocked) {
            QMessageBox::information(this, tr("Run target unavailable"),
                tr("The selected machine is no longer available in this blue/green target. Refresh machines and try again."));
            return complete(false);
        }
    }
    if (!target.isEmpty() && group.isEmpty()) {
        bool available = false;
        for (const auto &value : m_workspaceMachineMenu->catalog()) {
            const auto catalog = value.toObject();
            if (catalog.value("target").toObject() != target)
                continue;
            available = root.isEmpty();
            for (const auto &grant : catalog.value("roots").toArray())
                available = available || grant.toObject().value("id").toString() == root;
        }
        if (!available) {
            QMessageBox::information(this, tr("Run target unavailable"),
                tr("Choose another computer or reconnect this machine before running."));
            return complete(false);
        }
    }
    Context *c = ensureStoredContextForDisplay(display);
    if (!meta.supported) {
        QMessageBox::information(this, tr("Workflow unavailable"), meta.catalogDescription());
        return complete(false);
    }
    if (!target.isEmpty()) {
        if (meta.source == "vscode") {
            QMessageBox::information(this, tr("Clone for remote execution"),
                tr("Clone this VS Code entry to workflows before running it on another computer."));
            return complete(false);
        }
        Context remoteContext = *c;
        if (remoteContext.workflowFile.isEmpty())
            remoteContext.workflowFile = meta.configPath;
        if (remoteContext.workflowFile.isEmpty()) {
            QMessageBox::information(this, tr("Workflow source required"), tr("Remote delivery requires a discovered workflow source file."));
            return complete(false);
        }
        if (!c->envFile.isEmpty() || !c->extraDockpipeEnv.isEmpty() || !c->resolver.isEmpty() || !c->runtime.isEmpty() || !c->strategy.isEmpty()) {
            QMessageBox::information(this, tr("Local launch overrides"),
                tr("This launch has local environment or execution overrides. Remote delivery uses the workflow YAML. "
                   "Clear local overrides and put non-secret execution settings in the workflow before sending it."));
            return complete(false);
        }
        auto *dialog = new RemoteRunDialog(remoteContext, node, this);
        dialog->setCapturedTarget(target, root);
        dialog->setConnectionGroup(group, member);
        connect(dialog, &RemoteRunDialog::remoteJobSubmitted, this,
                [this](const QString &job, const QString &title) {
            if (!m_remoteWorkflows->track(job, title))
                statusBar()->showMessage(tr("Notification limit reached. Follow this run in Logs & remote jobs."), 10000);
            m_remoteAccess->refresh();
        });
        connect(dialog, &QDialog::finished, this,
                [this, remoteContext, target, root, group, member, display, complete](int result) {
            if (result != QDialog::Accepted)
                return complete(false);

            if (group.isEmpty())
                m_groupWorkflowRuns.remove(remoteContext.id);
            else
                m_groupWorkflowRuns.insert(remoteContext.id, {target, root, group, member});
            selectPage(1);
            m_workflowSections->setCurrentIndex(1);
            openWorkflowRunLogs(true);
            rememberWorkflowRun(display);
            complete(true);
        });
        dialog->openFor(QApplication::focusWidget());
        return;
    }

    const auto launch = [this, display, meta, complete](Context *configured) {
        if (!configured)
            return complete(false);
        if (!launchPackageAwareContext(*configured, workflowLaunchOptions(meta))) {
            if (!m_sessions.isRunning(configured->id))
                QMessageBox::warning(this, tr("Dockpipe"), tr("Could not start dockpipe (see stderr)."));
            return complete(false);
        }

        m_groupWorkflowRuns.remove(configured->id);
        m_outputContext = *configured;
        rememberWorkflowRun(display);
        setWorkflowConsoleVisible(true);
        refreshSessionUi();
        complete(true);
    };
    if (meta.workflowId.isEmpty())
        launch(c);
    else
        configureContextForWorkflow(*c, meta, false, launch);
}

void MainWindow::onRelaunch()
{
    Context *display = activeWorkflowContext();
    if (!display)
        return;
    Context *c = ensureStoredContextForDisplay(*display);
    const Context restart = *c;
    const auto previousGroupRun = m_groupWorkflowRuns.constFind(restart.id);
    if (previousGroupRun != m_groupWorkflowRuns.cend()) {
        const auto run = *previousGroupRun;
        const auto online = connectionGroup(run.group).value("online").toArray();
        for (const auto &entry : online) {
            const auto candidate = entry.toObject();
            if (candidate.value("node").toString() == run.member
                && candidate.value("fingerprint") == run.target.value("fingerprint")) {
                launchWorkflow(restart, candidate, run.root, run.group, run.member);
                return;
            }
        }
        QMessageBox::information(this, tr("Run target unavailable"),
            tr("The machine used for this run is no longer available in its blue/green target."));
        return;
    }

    const auto target = m_workspaceMachineMenu->currentTarget();
    const QString root = m_workspaceMachineMenu->currentRoot();
    if (!m_sessions.isRunning(restart.id)) {
        launchWorkflow(restart, target, root);
        return;
    }
    if (m_sessions.info(restart.id).stopRequested)
        return;
    auto *pending = new QObject(this);
    connect(&m_sessions, &SessionManager::sessionStopped, pending,
        [this, pending, restart, target, root](const QString &id, int, QProcess::ExitStatus) {
            if (id != restart.id)
                return;
            pending->disconnect();
            pending->deleteLater();
            QTimer::singleShot(0, this, [this, restart, target, root]() { launchWorkflow(restart, target, root); });
        });
    connect(&m_sessions, &SessionManager::sessionFailed, pending,
        [pending, expected = restart.id](const QString &id, const QString &) {
            if (id == expected)
                delete pending;
        });
    m_sessions.stop(restart.id);
}

void MainWindow::onStop()
{
    Context *c = currentContext();
    if (!c)
        return;
    m_sessions.stop(c->id);
    refreshSessionUi();
}

void MainWindow::onStopAllForRepo()
{
    if (findChild<QObject *>("stopRepositoryDiscovery"))
        return;
    QString path = m_settings.projectFolder;
    if (path.isEmpty()) {
        if (Context *display = currentAdvancedDisplayContext())
            path = display->workdir;
    }
    if (path.isEmpty())
        return;
    QVector<Context> running;
    for (const auto &context : m_store.contexts) {
        if (m_sessions.isRunning(context.id))
            running.append(context);
    }
    if (running.isEmpty())
        return;
    const Context *selected = currentContext();
    const QString fallbackId = selected ? selected->id : QString();
    auto *watcher = new QFutureWatcher<QStringList>(this);
    watcher->setObjectName("stopRepositoryDiscovery");
    statusBar()->showMessage(tr("Finding running workflows in this repository…"));
    connect(watcher, &QFutureWatcher<QStringList>::finished, this, [this, watcher, running]() {
        const QStringList ids = watcher->result();
        const QSet<QString> requested(ids.cbegin(), ids.cend());
        QHash<QString, QString> currentWorkdirs;
        for (const auto &context : m_store.contexts)
            currentWorkdirs.insert(context.id, context.workdir);
        watcher->setObjectName(QString());
        watcher->deleteLater();
        for (const auto &context : running) {
            // A project edit during discovery must not stop a different target.
            if (requested.contains(context.id) && currentWorkdirs.value(context.id) == context.workdir)
                m_sessions.stop(context.id);
        }
        statusBar()->clearMessage();
        refreshSessionUi();
    });
    watcher->setFuture(QtConcurrent::run([path, running, fallbackId]() {
        QStringList ids;
        const QString root = GitHelper::repoRoot(path);
        QHash<QString, QString> roots;
        roots.insert(path, root);
        for (const auto &context : running) {
            if (root.isEmpty()) {
                if (context.id == fallbackId)
                    ids.append(context.id);
                continue;
            }
            if (!roots.contains(context.workdir))
                roots.insert(context.workdir, GitHelper::repoRoot(context.workdir));
            if (roots.value(context.workdir) == root)
                ids.append(context.id);
        }
        return ids;
    }));
}

void MainWindow::onOpenLogs()
{
    Context *c = currentContext();
    if (!c) {
        const QString wd = QDir::cleanPath(m_settings.projectFolder);
        for (int i = m_store.contexts.size() - 1; i >= 0; --i) {
            if (QDir::cleanPath(m_store.contexts[i].workdir) == wd) {
                c = &m_store.contexts[i];
                break;
            }
        }
    }
    if (!c) {
        QMessageBox::information(this, tr("Dockpipe"), tr("No logs yet for this project."));
        return;
    }
    const SessionInfo si = m_sessions.info(c->id);
    QString path = si.logPath;
    if (path.isEmpty()) {
        const QDir logsRoot(ContextStore::logsDir());
        const QStringList matches = logsRoot.entryList({c->id + QStringLiteral("-*.log")}, QDir::Files, QDir::Time);
        if (!matches.isEmpty())
            path = logsRoot.filePath(matches.first());
    }

    LogViewerDialog dialog(c->label.isEmpty() ? tr("Session logs") : tr("%1 logs").arg(c->label),
                           path,
                           currentContextCommandLine(),
                           m_sessions.isRunning(c->id),
                           this);
    dialog.exec();
}

void MainWindow::onOpenFolder()
{
    const QString path = m_settings.projectFolder.isEmpty()
                             ? (currentAdvancedDisplayContext() ? currentAdvancedDisplayContext()->workdir : QString())
                             : m_settings.projectFolder;
    if (path.isEmpty())
        return;
    QDesktopServices::openUrl(QUrl::fromLocalFile(path));
}

void MainWindow::applyContextMenu(QListWidgetItem *, const QPoint &globalPos)
{
    QMenu menu(this);
    menu.addAction(tr("Launch"), this, &MainWindow::onLaunch);
    menu.addAction(tr("Workflow settings…"), this, [this]() {
        Context *display = currentAdvancedDisplayContext();
        if (!display)
            return;
        Context *c = ensureStoredContextForDisplay(*display);
        const WorkflowMeta meta = findWorkflowMeta(c->workdir, c->workflow, c->workflowFile);
        configureContextForWorkflow(*c, meta, true);
    });
    menu.addAction(tr("Relaunch"), this, &MainWindow::onRelaunch);
    menu.addAction(tr("Stop"), this, &MainWindow::onStop);
    menu.addAction(tr("Stop all for repo"), this, &MainWindow::onStopAllForRepo);
    menu.addSeparator();
    menu.addAction(tr("Open logs"), this, &MainWindow::onOpenLogs);
    menu.addAction(tr("Open folder"), this, &MainWindow::onOpenFolder);
    menu.exec(globalPos);
}

void MainWindow::refreshInlineConsole()
{
    if (!m_console || !m_consoleTitle || !m_consoleMeta)
        return;

    Context *display = activeWorkflowContext();
    Context *c = currentContext();
    if (auto *input = m_consolePanel->findChild<QLineEdit *>("workflowRunInput"))
        input->setEnabled(c && m_sessions.isRunning(c->id));
    if (!display && !c) {
        m_consoleContextId.clear();
        m_consoleTitle->setText(tr("Run output"));
        m_consoleMeta->setText(tr("Run a workflow to follow its output here."));
        m_console->setPlainText(QString());
        return;
    }

    const Context *metaContext = c ? c : display;
    m_consoleContextId = c ? c->id : QString();
    m_consoleTitle->setText(metaContext->label.isEmpty() ? tr("Run output") : metaContext->label);
    m_consoleMeta->setText(currentContextCommandLine());
    m_consoleMeta->setToolTip(m_consoleMeta->text());

    const SessionInfo si = c ? m_sessions.info(c->id) : SessionInfo{};
    QString text;
    if (!si.logPath.isEmpty()) {
        QFile f(si.logPath);
        if (f.open(QIODevice::ReadOnly | QIODevice::Text)) {
            constexpr qint64 previewBytes = 1024 * 1024;
            if (f.size() > previewBytes) {
                f.seek(f.size() - previewBytes);
                text = tr("[Showing the last 1 MiB. Open full logs for earlier output.]\n");
            }
            text += QString::fromLocal8Bit(f.read(previewBytes));
        }
    }
    if (text.isEmpty()) {
        text = tr("Ready when you are. Run this workflow to stream its output here.");
    }
    m_console->setPlainText(text);
    auto *bar = m_console->verticalScrollBar();
    if (bar)
        bar->setValue(bar->maximum());
}

void MainWindow::appendInlineConsole(const QString &text)
{
    if (!m_console || text.isEmpty())
        return;
    // A live preview retains at most 1 Mi characters, including long lines.
    // Complete output remains in the session log owned by SessionManager.
    constexpr int previewCharacters = 1024 * 1024;
    auto *bar = m_console->verticalScrollBar();
    const bool follow = bar->value() >= bar->maximum() - 2;
    const int scrollPosition = bar->value();
    QTextCursor cursor(m_console->document());
    cursor.movePosition(QTextCursor::End);
    cursor.insertText(text.right(previewCharacters));
    const int excess = m_console->document()->characterCount() - previewCharacters;
    if (excess > 0) {
        const QString notice = tr("[Earlier output omitted. Open full logs.]\n");
        cursor.movePosition(QTextCursor::Start);
        cursor.movePosition(QTextCursor::Right, QTextCursor::KeepAnchor, excess + notice.size());
        cursor.removeSelectedText();
        cursor.insertText(notice);
    }
    bar->setValue(follow ? bar->maximum() : scrollPosition);
}

QString MainWindow::currentContextCommandLine() const
{
    Context *display = const_cast<MainWindow *>(this)->activeWorkflowContext();
    const Context *c = const_cast<MainWindow *>(this)->currentContext();
    if (!c)
        c = display;
    if (!c)
        return tr("Run a workflow to follow its output here.");

    SessionInfo si = m_sessions.info(c->id);
    QString program = si.program;
    QStringList args = si.arguments;
    if (program.isEmpty()) {
        program = c->dockpipeBinary.trimmed();
        if (program.isEmpty())
            program = DockpipeChoices::preferredDockpipeBinary(c->workdir);
        const WorkflowMeta meta = findWorkflowMeta(c->workdir, c->workflow, c->workflowFile);
        args = SessionManager::dockpipeArguments(*c, workflowLaunchOptions(meta));
    }

    QStringList parts;
    parts.append(shellQuote(program));
    for (const QString &arg : args)
        parts.append(shellQuote(arg));
    return parts.join(QLatin1Char(' '));
}

void MainWindow::rememberWorkflowRun(const Context &context)
{
    const QString key = contextDisplayKey(context);
    m_recentWorkflowKeys.removeAll(key);
    m_recentWorkflowKeys.prepend(key);
    // A compact recent list is a navigation aid, not execution history.
    m_recentWorkflowKeys = m_recentWorkflowKeys.mid(0, 12);
    QSettings().setValue("workflowStudio/recentWorkflows", m_recentWorkflowKeys);
}
