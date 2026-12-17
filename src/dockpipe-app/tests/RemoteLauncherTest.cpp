#include "MainWindow.h"
#include "BasicModeWidget.h"
#include "BrowserWidget.h"
#include "TerminalWidget.h"
#include "TerminalHub.h"
#include "TerminalSession.h"
#include "DashboardWidgetFactory.h"
#include "DashboardPage.h"
#include "DashboardWorkspace.h"
#include "DashboardStore.h"
#include "DashboardAppsDialog.h"
#include "ProjectGitWidget.h"
#include "AppCardWidget.h"
#include "WorkflowLaunchDialog.h"
#include "PromptDialog.h"
#include "DockerObservabilityWidget.h"
#include "RemoteWidget.h"
#include "RemoteRunDialog.h"
#include "ResponsiveWidth.h"
#include "WorkspaceMachineMenu.h"
#include "DashboardWidgetFactory.h"
#include "ActivityWidget.h"
#include "PackageManagerDialog.h"
#include "LauncherSettings.h"
#include "PrivateTestSettings.h"
#include "Theme.h"
#include "ResourceLinkItem.h"
#include "ResourceCanvas.h"
#include "WorkflowCanvas.h"
#include "SettingsDialog.h"
#include "NotificationBell.h"
#include "RemoteAccessMonitor.h"
#include "LogViewerDialog.h"
#include <QAction>
#include <QPainter>
#include <algorithm>

#include <QApplication>
#include <QClipboard>
#include <QGraphicsView>
#include <QGraphicsObject>
#include <QPointer>
#include <QGraphicsScene>
#include <QGraphicsPathItem>
#include <QCheckBox>
#include <QComboBox>
#include <QDir>
#include <QElapsedTimer>
#include <QFile>
#include <QLabel>
#include <QInputDialog>
#include <QLineEdit>
#include <QListWidget>
#include <QMessageBox>
#include <QMenu>
#include <QMenuBar>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QStyle>
#include <QTableWidget>
#include <QTabWidget>
#include <QTabBar>
#include <QStackedWidget>
#include <QStatusBar>
#include <QSettings>
#include <QScrollArea>
#include <QScrollBar>
#include <QTemporaryDir>
#include <QThread>
#include <QTimer>
#include <QTcpServer>
#include <QTcpSocket>
#include <QToolButton>
#include <QWebEnginePage>
#include <QWebEngineView>
#include <functional>
#include <cstdio>
#include <memory>

int verifySystemMonitoring(const QString &directory);

static bool waitUntil(const std::function<bool()> &predicate)
{
    QElapsedTimer timer;
    timer.start();
    while (timer.elapsed() < 5000) {
        QApplication::processEvents();
        if (predicate())
            return true;
        QThread::msleep(10);
    }
    return false;
}

static QPushButton *button(QWidget *parent, const QString &text)
{
    for (auto *candidate : parent->findChildren<QPushButton *>()) {
        if (candidate->text() == text)
            return candidate;
    }
    return nullptr;
}

static bool appsFitNarrowWindow()
{
    BasicModeWidget apps;
    apps.setRecentProjects({QStringLiteral("/fixture/recent-project")});
    apps.setContinueLastVisible(true);
    apps.resize(320, 620);
    apps.show();
    QApplication::processEvents();

    auto *recent = apps.findChild<QListWidget *>(QStringLiteral("basicRecentList"));
    auto *openProject = button(&apps, QStringLiteral("Open project…"));
    if (apps.width() != 320 || !recent || recent->sizeHintForRow(0) < 48
        || !openProject || !openProject->isVisible() || openProject->height() < 48) {
        std::fprintf(stderr, "Compact project home width=%d recentRowHeight=%d openProjectHeight=%d visible=%d\n",
            apps.width(), recent ? recent->sizeHintForRow(0) : 0, openProject ? openProject->height() : 0,
            openProject && openProject->isVisible());
        return false;
    }

    WorkflowMeta fixture;
    fixture.workflowId = QStringLiteral("example-app");
    fixture.displayName = QStringLiteral("Example app");
    fixture.cloneable = true;
    apps.setApps({fixture});
    apps.showWorkspacePage();
    QApplication::processEvents();

    auto *list = apps.findChild<QListWidget *>(QStringLiteral("basicAppList"));
    if (!list || list->count() != 1 || !list->isVisible())
        return false;

    auto *item = list->item(0);
    auto *card = list->itemWidget(item);
    auto *launch = card ? button(card, QStringLiteral("Open app")) : nullptr;
    if (!launch || !launch->isVisible() || launch->height() < 48
        || !card->rect().contains(QRect(launch->mapTo(card, QPoint()), launch->size()))
        || !list->viewport()->rect().contains(list->visualItemRect(item).topRight())) {
        std::fprintf(stderr, "Compact Apps viewportWidth=%d cardWidth=%d itemRight=%d launchHeight=%d visible=%d\n",
            list->viewport()->width(), card ? card->width() : 0, list->visualItemRect(item).right(),
            launch ? launch->height() : 0, launch && launch->isVisible());
        return false;
    }

    list->setCurrentItem(item);
    apps.resize(1024, 768);
    QApplication::processEvents();
    return list->currentItem() == item && list->itemWidget(item) == card;
}

static bool blueGreenWorkspacePinsMember()
{
    WorkspaceMachineMenu selector;
    selector.setAccessUnlocked(true);
    const QJsonObject blue{{"node", "blue"}, {"fingerprint", "blue-fingerprint"}, {"generation", "blue-generation"}};
    const QJsonObject green{{"node", "green"}, {"fingerprint", "green-fingerprint"}, {"generation", "green-generation"}};
    const QJsonArray roots{QJsonObject{{"id", "repo"}, {"name", "Repository"}}};
    selector.setCatalog(QJsonArray{
        QJsonObject{{"target", blue}, {"roots", roots}},
        QJsonObject{{"target", green}, {"roots", roots}}
    });
    selector.setConnectionGroups(QJsonArray{QJsonObject{{"name", "prod"}, {"online", QJsonArray{blue}}}});
    QJsonObject selected;
    QString selectedRoot;
    QString selectedGroup;
    QObject::connect(&selector, &WorkspaceMachineMenu::groupContextRequested, &selector,
                     [&](const QJsonObject &target, const QString &root, const QString &group) {
        selected = target;
        selectedRoot = root;
        selectedGroup = group;
        selector.setCurrent(target, root, group);
    });

    QMetaObject::invokeMethod(selector.menu(), "aboutToShow", Qt::DirectConnection);
    for (auto *action : selector.menu()->actions()) {
        if (action->text() == QStringLiteral("prod") && action->menu() && !action->menu()->isEmpty()) {
            action->menu()->actions().first()->trigger();
            break;
        }
    }
    if (selected != blue || selectedRoot != "repo" || selectedGroup != "prod")
        return false;

    selector.setConnectionGroups(QJsonArray{QJsonObject{{"name", "prod"}, {"online", QJsonArray{green}}}});
    return selector.currentTarget() == blue && selector.text().startsWith(QStringLiteral("prod"));
}

// Render fixed phases without sleeping or depending on the event-loop timer.
bool connectionFramesChange()
{
    QGraphicsScene scene;
    auto *link = new ResourceLinkItem;
    QPainterPath path(QPointF(10, 20));
    path.cubicTo(QPointF(100, 20), QPointF(180, 80), QPointF(290, 80));
    link->setPath(path);
    link->setFlowPath(path);
    link->setPen(QPen(QColor("#798ba8"), 1.6, Qt::DashLine));
    link->setFlowColor(QColor("#a4c7f2"));
    scene.addItem(link);
    const auto render = [&](qreal zoom = 1.0) {
        QImage image(320, 110, QImage::Format_ARGB32_Premultiplied);
        image.fill(QColor("#10151c"));
        QPainter painter(&image);
        painter.scale(zoom, zoom);
        scene.render(&painter, QRectF(0, 0, 320, 110), QRectF(0, 0, 320, 110));
        return image;
    };
    link->setMotionEnabled(true);
    link->setPhase(0);
    const QImage first = render();
    link->setPhase(8);
    if (first == render())
        return false;
    const QImage overview = render(0.25);
    link->setPhase(0);
    if (overview != render(0.25))
        return false;
    link->setMotionEnabled(false);
    const QImage paused = render();
    link->setPhase(8);
    return paused == render();
}

static int verifyWorkflowNotifications(MainWindow &window, const QString &directory, const QString &cli)
{
    auto *notifications = window.findChild<NotificationBell *>();
    auto *sessions = window.findChild<SessionManager *>();
    if (!notifications || !sessions || notifications->unreadCount() != 0)
        return 420;

    const QString logs = QDir(directory).filePath("notification-logs");
    if (!QDir().mkpath(logs))
        return 421;

    Context successful = Context::createNew();
    successful.workdir = directory;
    successful.workflow = "notification-success";
    successful.dockpipeBinary = cli;
    if (!sessions->launch(successful, logs)
        || !waitUntil([&]() { return !sessions->isRunning(successful.id); })
        || notifications->unreadCount() != 1
        || sessions->info(successful.id).status != SessionStatus::Stopped)
        return 422;

    Context failed = Context::createNew();
    failed.workdir = directory;
    failed.workflow = "notification-failure";
    failed.dockpipeBinary = cli;
    if (!sessions->launch(failed, logs)
        || !waitUntil([&]() { return !sessions->isRunning(failed.id); })
        || notifications->unreadCount() != 2
        || sessions->info(failed.id).status != SessionStatus::Failed)
        return 423;

    auto *menu = notifications->menu();
    if (!menu || !QMetaObject::invokeMethod(menu, "aboutToShow", Qt::DirectConnection))
        return 424;
    QAction *failedNotice = nullptr;
    int workflowNotices = 0;
    bool hasCompleted = false;
    for (auto *action : menu->actions()) {
        if (action->objectName() != "workflowNotification")
            continue;
        ++workflowNotices;
        hasCompleted = hasCompleted || action->toolTip().endsWith("Completed");
        if (action->toolTip().endsWith("Failed"))
            failedNotice = action;
    }
    if (workflowNotices != 2 || !hasCompleted || !failedNotice)
        return 425;

    bool openedFailureLog = false;
    QTimer::singleShot(0, &window, [&]() {
        if (auto *viewer = qobject_cast<LogViewerDialog *>(QApplication::activeModalWidget())) {
            auto *output = viewer->findChild<QPlainTextEdit *>("detailConsole");
            openedFailureLog = output && output->toPlainText().contains("Notification fixture failed.");
            viewer->reject();
        }
    });
    failedNotice->trigger();
    if (!openedFailureLog || notifications->unreadCount() != 1)
        return 426;
    return 0;
}

static int measureBrowserNavigation(int argc, char **argv, const QTemporaryDir &directory)
{
    QApplication app(argc, argv);
    QApplication::setApplicationName("dockpipe-browser-timing");
    QApplication::setOrganizationName("dockpipe-test");
    QSettings::setDefaultFormat(QSettings::IniFormat);
    QSettings::setPath(QSettings::IniFormat, QSettings::UserScope, directory.path());
    applyDockpipeLauncherTheme(app);

    LauncherSettings settings;
    settings.load();
    settings.projectFolder = directory.path();
    settings.uiMode = "advanced";
    settings.thirdPartyDisclaimerDismissed = true;
    settings.save();
    if (!LauncherSettings::saveDashboardTourState(true, false))
        return 1;

    MainWindow window;
    window.show();
    auto *navigation = window.findChild<QListWidget *>("workspaceNavigation");
    auto *pages = window.findChild<QStackedWidget *>("workspacePages");
    if (!navigation || !pages || !waitUntil([&] { return window.isVisible() && navigation->currentRow() == 2; }))
        return 2;
    if (navigation->count() <= 8 || navigation->item(8)->text() != "Browser"
        || window.findChild<BrowserWidget *>())
        return 3;

    QTcpServer site;
    if (!site.listen(QHostAddress::LocalHost, 0))
        return 4;
    QObject::connect(&site, &QTcpServer::newConnection, &site, [&] {
        while (auto *socket = site.nextPendingConnection()) {
            QObject::connect(socket, &QTcpSocket::readyRead, socket, [socket] {
                socket->readAll();
                const QByteArray body = "<!doctype html><title>Dockpipe timing fixture</title>";
                socket->write("HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nConnection: close\r\nContent-Length: "
                              + QByteArray::number(body.size()) + "\r\n\r\n" + body);
                socket->disconnectFromHost();
            });
            QObject::connect(socket, &QTcpSocket::disconnected, socket, &QObject::deleteLater);
        }
    });
    const QUrl fixtureUrl(QStringLiteral("http://127.0.0.1:%1/").arg(site.serverPort()));

    for (int sample = 0; sample < 8; ++sample) {
        navigation->setCurrentRow(1);
        QElapsedTimer timer;
        timer.start();
        navigation->setCurrentRow(8);
        const qint64 selectionUs = timer.nsecsElapsed() / 1000;

        BrowserWidget *browser = nullptr;
        if (!waitUntil([&] {
                browser = window.findChild<BrowserWidget *>();
                auto *page = pages->currentWidget();
                return browser && page && (page == browser || page->isAncestorOf(browser)) && browser->activeView();
            }))
            return 5;

        auto *view = browser->activeView();
        const qint64 viewReadyUs = timer.nsecsElapsed() / 1000;
        if (sample == 0) {
            bool loaded = false;
            const auto connection = QObject::connect(view, &QWebEngineView::loadFinished, &window,
                                                     [&](bool ok) { loaded = ok; });
            browser->navigate(fixtureUrl);
            const bool ready = waitUntil([&] { return loaded; });
            QObject::disconnect(connection);
            if (!ready)
                return 6;
        }

        auto rendererReady = std::make_shared<bool>(false);
        view->page()->runJavaScript(QStringLiteral("document.title"), [rendererReady](const QVariant &title) {
            *rendererReady = title.toString() == QStringLiteral("Dockpipe timing fixture");
        });
        if (!waitUntil([&] { return *rendererReady; }))
            return 7;

        std::printf("browser sample=%d selection_us=%lld view_ready_us=%lld renderer_ready_us=%lld\n",
                    sample, static_cast<long long>(selectionUs), static_cast<long long>(viewReadyUs),
                    static_cast<long long>(timer.nsecsElapsed() / 1000));
    }
    return 0;
}

struct LauncherScenario {
    QApplication &app;
    MainWindow &window;
    const QTemporaryDir &directory;
    QListWidget *navigation;
    QComboBox *target;
    RemoteWidget *remote;

    const QString cli = directory.filePath("dockpipe");
    const QString terminalArgs = directory.filePath("exec-terminal-args");
    const QJsonObject capturedTarget{{"node", "mac-mini"}, {"fingerprint", QString(64, 'a')},
        {"generation", QString(64, 'b')}};
    const QJsonObject capturedCatalog{{"target", capturedTarget},
        {"roots", QJsonArray{QJsonObject{{"id", "project"}, {"files_read", true}}}}};

    bool refreshBroker();
    int verifyMachines(NotificationBell *startupNotifications);
    int verifyDashboard(QWidget *browserPage, LauncherSettings &settings);

    void capture(const QString &suffix) const
    {
        QApplication::processEvents();
        if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE")) {
            QWidget *surface = QApplication::activeModalWidget();
            if (!surface)
                surface = &window;
            surface->grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + suffix + ".png");
        }
    }
};

static void reportPhase(const char *phase)
{
    std::fprintf(stderr, "Remote launcher phase: %s\n", phase);
    std::fflush(stderr);
}

static int runRemoteLauncherTest(int argc, char **argv)
{
    reportPhase("fixture setup");
    QCoreApplication::setAttribute(Qt::AA_ShareOpenGLContexts);
    QTemporaryDir directory;
    if (!directory.isValid()) {
        std::fprintf(stderr, "Could not create the remote launcher fixture directory\n");
        return 1;
    }
    configurePrivateTestSettings(directory);
    qputenv("DOCKPIPE_GLOBAL_ROOT", directory.filePath("global").toUtf8());
    qputenv("DOCKPIPE_TEST_ROOT", directory.path().toUtf8());
    if (argc == 2 && QByteArray(argv[1]) == "--measure-browser")
        return measureBrowserNavigation(argc, argv, directory);
    if (argc == 2 && QByteArray(argv[1]) == "--apps-responsive") {
        QApplication app(argc, argv);
        applyDockpipeLauncherTheme(app);
        return appsFitNarrowWindow() ? 0 : 1;
    }

    const QString runningContainerId(64, 'a');
    const QString databaseContainerId(64, 'b');
    const QString stoppedContainerId(64, 'c');
    const QString networkId(64, 'd');
    const QString cli = directory.filePath("dockpipe");
    QFile script(cli);
    if (!script.open(QIODevice::WriteOnly))
        return 1;
    script.write(R"SH(#!/bin/sh
case "$1:$2" in
--workflow:editor)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/declared-input-arguments" ;;
--workflow:notification-success)
  echo 'Notification fixture completed.' ;;
--workflow:notification-failure)
  echo 'Notification fixture failed.'
  exit 7 ;;
terminal:--stdio)
  if [ -z "$DOCKPIPE_STUDIO_TEST_CLI" ]; then
    echo 'The managed terminal fixture requires an explicit trusted core CLI.' >&2
    exit 2
  fi
  exec "$DOCKPIPE_STUDIO_TEST_CLI" "$@" ;;
containers:exec)
  if [ -n "$DOCKPIPE_STUDIO_TEST_CLI" ]; then
    exec "$DOCKPIPE_STUDIO_TEST_CLI" "$@"
  fi
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/container-exec-args"
  ;;
containers:--request)
  if [ -n "$DOCKPIPE_STUDIO_TEST_CLI" ]; then
    exec "$DOCKPIPE_STUDIO_TEST_CLI" "$@"
  fi
  request=$(cat)
  case "$request" in
    *'"action":"snapshot"'*)
      cat <<'DOCKER_SNAPSHOT'
{
  "available": true,
  "containers": [
    {
      "ID": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "Names": "pipeon",
      "State": "running",
      "Status": "Up 2 hours",
      "Image": "example/pipeon:test",
      "Ports": "127.0.0.1:8080->8080/tcp"
    },
    {
      "ID": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      "Names": "database",
      "State": "running",
      "Status": "Up 2 hours (unhealthy)",
      "Image": "postgres:test"
    },
    {
      "ID": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
      "Names": "old-worker",
      "State": "exited",
      "Status": "Exited (0) 2 hours ago",
      "Image": "example/worker:test"
    }
  ],
  "networks": [
    {
      "ID": "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
      "Name": "workspace",
      "Driver": "bridge",
      "Scope": "local"
    }
  ],
  "volumes": [
    {
      "Name": "data",
      "Driver": "local"
    }
  ],
  "topology": [
    {
      "Id": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "Name": "/pipeon",
      "Labels": {
        "com.docker.compose.project": "demo",
        "com.docker.compose.service": "web",
        "com.docker.compose.depends_on": "db:service_healthy:false"
      },
      "Networks": {
        "workspace": {}
      },
      "Mounts": [
        {
          "Type": "volume",
          "Name": "data",
          "Destination": "/data"
        }
      ]
    },
    {
      "Id": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      "Name": "/database",
      "Labels": {
        "com.docker.compose.project": "demo",
        "com.docker.compose.service": "db"
      },
      "Networks": {
        "workspace": {}
      },
      "Mounts": []
    },
    {
      "Id": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
      "Name": "/old-worker",
      "Labels": {},
      "Networks": {
        "workspace": {}
      },
      "Mounts": []
    }
  ],
  "notices": []
}
DOCKER_SNAPSHOT
      ;;
    *'"action":"inspect"'*|*'"action":"logs"'*)
      kind=$(printf '%s' "$request" | sed -n 's/.*"kind":"\([a-z]*\)".*/\1/p')
      object=$(printf '%s' "$request" | sed -n 's/.*"object":"\([a-z0-9]*\)".*/\1/p')
      case "$request" in
        *'"action":"logs"'*)
          printf '{"schema":"dockpipe.containers/v1","action":"logs","kind":"container","object":"%s","logs":"Fixture logs ready\\nFixture error stream"}\n' "$object" ;;
        *)
          printf '{"schema":"dockpipe.containers/v1","action":"inspect","kind":"%s","object":"%s","inspect":[{"Id":"%s","Name":"fixture-resource"}]}\n' "$kind" "$object" "$object" ;;
      esac ;;
    *) echo 'Fixture start rejected' >&2; exit 1 ;;
  esac ;;
host:status) cat "$DOCKPIPE_TEST_ROOT/native-status.json" ;;
host:snapshot) cat "$DOCKPIPE_TEST_ROOT/monitor.json" ;;
host:docker-query)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/native-query-args"
  if [ -f "$DOCKPIPE_TEST_ROOT/native-query-hold" ]; then
    trap '
      cat "$DOCKPIPE_TEST_ROOT/native-query.json" || exit 1
      : > "$DOCKPIPE_TEST_ROOT/native-query-cancelled"
      exit 0
    ' TERM
    : > "$DOCKPIPE_TEST_ROOT/native-query-ready"
    while :; do sleep 0.02; done
  fi
  cat "$DOCKPIPE_TEST_ROOT/native-query.json" ;;
host:docker)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/native-docker-args"
  printf '{"schema":"dockpipe.native_host_docker_action.v1","outcome":"Success","action":"%s","id":"%s"}\n' "$3" "$7" ;;
catalog:list)
  printf '{"workflows":[{"workflow_id":"build","display_name":"Build project","description":"Compile and verify the project","config_path":"%s/work/config.yml"},{"workflow_id":"editor","display_name":"Project editor","category":"app","inputs":[{"field_name":"text","env_name":"DOCKPIPE_VSCODE_INPUT_TEXT","type":"string"},{"field_name":"empty","env_name":"DOCKPIPE_VSCODE_INPUT_EMPTY","type":"string"},{"field_name":"Storage","children":[{"field_name":"Mode","env_name":"FIXTURE_MODE","type":"string","default_value":"ephemeral"},{"field_name":"Clear","env_name":"FIXTURE_CLEAR","type":"string","default_value":"declared-default"}]},{"field_name":"password","env_name":"DOCKPIPE_VSCODE_INPUT_SECRET","type":"string","attributes":{"password":"true","secret":"true"}}]},{"workflow_id":"vscode-noinputs","display_name":"No input launch","category":"app","source":"vscode","source_kind":"launch","source_path":".vscode/launch.json","cloneable":true}],"runtimes":["host"],"resolver_details":[{"name":"example.tunnel","title":"Example Tunnel","version":"1.2.0","capability":"remote.edge","remote_setup":"local"},{"name":"example.hosted","title":"Example Hosted","version":"2.0.0","capability":"remote.broker","remote_setup":"hosted"},{"name":"unrelated.tool","capability":"editor"}]}\n' "$DOCKPIPE_TEST_ROOT" ;;
remote:info)
  if [ -f "$DOCKPIPE_TEST_ROOT/worker-only-startup" ]; then
    state=update-required
    if [ -f "$DOCKPIPE_TEST_ROOT/startup-worker-updated" ]; then state=current; fi
    printf '{"worker":{"node":"fixture","endpoint":"https://manager.example.com","service":{"state":"%s","status":"running"}},"services":[]}\n' "$state"
  elif [ -f "$DOCKPIPE_TEST_ROOT/no-remote-connection" ]; then
    echo '{}'
  elif [ "$3" = "--services" ] && [ -f "$DOCKPIPE_TEST_ROOT/partially-removed" ]; then
    echo '{"services":[]}'
  elif [ "$3" = "--services" ] && [ -f "$DOCKPIPE_TEST_ROOT/multiple-registrations" ]; then
    cat <<'INVENTORY'
{
  "worker": {"node":"fixture","service":{"state":"update-required","status":"disabled"}},
  "services": [
    {
      "role":"worker","manager":"launchd","name":"fixture.worker","state_directory":"/fixture/worker data",
      "endpoint":"https://work.example.com","status":"disabled","state":"update-required",
      "can_enable":true,"can_remove":false
    },
    {
      "role":"broker","manager":"launchd","name":"fixture.broker","state_directory":"/fixture/old",
      "endpoint":"https://old.example.com","status":"crash-loop","state":"current",
      "can_enable":false,"can_remove":true,"detail":"Repeated exits"
    }
  ],
  "service_warnings":["One registration could not be read"]
}
INVENTORY
  elif [ -f "$DOCKPIPE_TEST_ROOT/boot-worker-state" ]; then
    state=$(cat "$DOCKPIPE_TEST_ROOT/boot-worker-state")
    printf '{"broker":{"mode":"local","endpoint":"https://remote.example.com","service":{"state":"update-required"}},"worker":{"endpoint":"https://manager.example.com","node":"windows-fixture","service":{"state":"current","manager":"windows-service","status":"%s"}}}\n' "$state"
  elif [ -f "$DOCKPIPE_TEST_ROOT/startup-worker-updated" ]; then
    echo '{"broker":{"mode":"local","endpoint":"https://remote.example.com","service":{"state":"update-required"}},"worker":{"endpoint":"https://manager.example.com","node":"mac-mini","service":{"state":"current"}}}'
  elif [ -f "$DOCKPIPE_TEST_ROOT/broker-removed" ]; then
    echo '{"broker":{"mode":"local","endpoint":"https://remote.example.com","service":{"state":"missing"}},"worker":{"endpoint":"https://manager.example.com","node":"mac-mini","service":{"state":"current"}}}'
  elif [ -f "$DOCKPIPE_TEST_ROOT/worker-removed" ]; then
    echo '{"broker":{"mode":"local","endpoint":"https://remote.example.com","service":{"state":"current"}},"worker":{"endpoint":"https://manager.example.com","node":"mac-mini","service":{"state":"missing"}}}'
  elif [ -f "$DOCKPIPE_TEST_ROOT/dual-service" ]; then
    echo '{"broker":{"mode":"local","endpoint":"https://remote.example.com","service":{"state":"update-required"}},"worker":{"endpoint":"https://manager.example.com","node":"mac-mini","service":{"state":"update-required"}}}'
  elif [ -f "$DOCKPIPE_TEST_ROOT/activation-pending" ]; then
    echo '{"broker":{"mode":"local","endpoint":"https://remote.example.com","service":{"state":"missing","pending":true}}}'
  elif [ -f "$DOCKPIPE_TEST_ROOT/stale-service" ]; then
    echo '{"broker":{"mode":"local","endpoint":"https://remote.example.com","service":{"state":"update-required"}}}'
  elif [ -f "$DOCKPIPE_TEST_ROOT/worker-connection" ]; then
    echo '{"worker":{"endpoint":"https://remote.example.com","node":"mac-mini"}}'
  elif [ -f "$DOCKPIPE_TEST_ROOT/legacy-connection" ]; then
    echo '{"broker":{"mode":"local","endpoint":"https://remote.example.com"}}'
  else
    echo '{"broker":{"mode":"local","endpoint":"https://remote.example.com","resolver":{"name":"example.tunnel","title":"Example Tunnel","version":"1.2.0"}}}'
  fi ;;
remote:jobs)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/jobs-args"
  if [ -f "$DOCKPIPE_TEST_ROOT/jobs-fail" ]; then
    echo 'Could not reach fixture broker' >&2
    exit 1
  fi
  echo called >> "$DOCKPIPE_TEST_ROOT/jobs-calls"
  echo '[{"id":"build-1","node":"mac-mini","status":"completed"}]' ;;
remote:cancel)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/cancel-job-args"
  echo '{}' ;;
remote:nodes)
  if [ -f "$DOCKPIPE_TEST_ROOT/machine-removed" ]; then
    echo '[{"node":"studio-invite","status":"invited"}]'
    exit 0
  fi
  if [ -f "$DOCKPIPE_TEST_ROOT/nodes-fail" ]; then
    echo 'Fixture broker unavailable' >&2
    exit 1
  fi
  if [ -f "$DOCKPIPE_TEST_ROOT/startup-refresh" ] && [ ! -f "$DOCKPIPE_TEST_ROOT/startup-worker-updated" ]; then
    : > "$DOCKPIPE_TEST_ROOT/startup-nodes-active"
    sleep 0.3
  fi
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/nodes-args"
  if [ "$4" = "auto" ]; then
    # The test opens this file as soon as it appears.
    pending="$DOCKPIPE_TEST_ROOT/nodes-auto-args.$$"
    printf '%s\n' "$@" > "$pending" || exit 1
    mv "$pending" "$DOCKPIPE_TEST_ROOT/nodes-auto-args" || exit 1
  fi
  echo '[{"node":"mac-mini","status":"paired"},{"node":"studio-invite","status":"invited"}]' ;;
remote:remove)
  if [ -f "$DOCKPIPE_TEST_ROOT/remove-fails" ]; then
    echo 'Fixture removal failed' >&2
    exit 1
  fi
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/remove-machine-args"
  : > "$DOCKPIPE_TEST_ROOT/machine-removed"
  echo '{"removed":"mac-mini"}' ;;
remote:unlock-app)
  : > "$DOCKPIPE_TEST_ROOT/unlock-app-called"
  echo '{}' ;;
remote:lock)
  : > "$DOCKPIPE_TEST_ROOT/full-remote-lock-called"
  echo '{}' ;;
remote:security-status)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/security-status-args"
  locked=true
  if [ -f "$DOCKPIPE_TEST_ROOT/unlocked-workspace" ]; then locked=false; fi
  printf '{"supported":true,"authority_available":true,"locked":%s,"idle_seconds":300,"lock_on_screen_lock":false,"lock_on_sleep":true,"absolute_seconds":3600,"expires_at":"","capabilities":{"idle":true,"screen_lock":false,"sleep":true},"detail":"Fixture status."}\n' "$locked" ;;
remote:observe)
  if [ "$6" = "auto" ]; then
    printf '%s\n' "$@" >> "$DOCKPIPE_TEST_ROOT/observe-auto-args"
  elif [ "$4" = "monitor-host" ]; then
    printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/observe-args"
  fi
  if [ -f "$DOCKPIPE_TEST_ROOT/monitor-delay" ]; then sleep 0.2; fi
  cat "$DOCKPIPE_TEST_ROOT/monitor.json" ;;
remote:pairings)
  if [ -f "$DOCKPIPE_TEST_ROOT/fail-pairing-poll" ]; then
    echo 'Fixture could not check pairing requests' >&2
    exit 1
  fi
  if [ -f "$DOCKPIPE_TEST_ROOT/startup-refresh" ]; then sleep 0.2; fi
  if [ -f "$DOCKPIPE_TEST_ROOT/notify-pairings" ]; then
    printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/pairing-notice-args"
    echo '[{"node":"first","code":"ABCD-1234-5678","status":"pending","expires_at":"2099-01-01T00:00:00Z"},{"node":"second","code":"BBBB-1234-5678","status":"pending","expires_at":"2099-01-01T00:00:00Z"}]'
  else
    echo '[{"node":"studio","code":"ABCD-1234-5678","status":"pending","expires_at":"2026-10-09T07:00:00Z"}]'
  fi ;;
remote:pairing-open)
  if [ -f "$DOCKPIPE_TEST_ROOT/pairing-open-fails" ]; then
    echo 'Fixture pairing failed' >&2
    exit 1
  fi
  echo '{}' ;;
remote:approve)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/approve-args"
  if [ -f "$DOCKPIPE_TEST_ROOT/pairing-key-missing" ]; then
    echo '{"event":"hardware-key-unavailable"}'
    exit 1
  fi
  echo '{}' ;;
remote:pair)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/pair-args"
  echo called >> "$DOCKPIPE_TEST_ROOT/pair-calls"
  if [ -f "$DOCKPIPE_TEST_ROOT/pair-approved" ]; then
    exit 0
  fi
  echo '{"node":"studio","code":"ABCD-1234-5678","status":"pending"}'
  exec sleep 60 ;;
remote:features-config)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/feature-config-args" ;;
remote:tunnel-health)
  printf '%s\n' "$*" >> "$DOCKPIPE_TEST_ROOT/tunnel-calls"
  if [ -f "$DOCKPIPE_TEST_ROOT/tunnel-recovered" ]; then
    echo '{"connector":"running","public":"verified","last_verified":"2026-03-01T09:00:00Z","live_workers":3,"can_recover":false}'
  else
    echo '{"connector":"running","public":"failed","last_verified":"2026-03-01T08:00:00Z","failure":"Public check timed out","live_workers":2,"can_recover":true}'
  fi ;;
remote:tunnel-recover)
  printf '%s\n' "$*" >> "$DOCKPIPE_TEST_ROOT/tunnel-calls"
  if [ "$5" = "--dry-run" ]; then
    if [ -f "$DOCKPIPE_TEST_ROOT/tunnel-preview" ]; then
      request=second
    else
      request=first
    fi
    : > "$DOCKPIPE_TEST_ROOT/tunnel-preview"
    printf '{"id":"%s","summary":"Reconnect the fixture tunnel"}\n' "$request"
  elif [ "$5" = "--approve" ] && [ "$6" = "second" ]; then
    : > "$DOCKPIPE_TEST_ROOT/tunnel-recovered"
    echo '{}'
  else
    exit 1
  fi ;;
remote:service)
  printf '%s\n' "$@" >> "$DOCKPIPE_TEST_ROOT/service-calls"
  if [ -f "$DOCKPIPE_TEST_ROOT/service-fails" ]; then
    if [ -f "$DOCKPIPE_TEST_ROOT/stale-service" ]; then
      : > "$DOCKPIPE_TEST_ROOT/activation-pending"
    fi
    echo 'Service fixture failed' >&2
    exit 1
  fi
  if [ -f "$DOCKPIPE_TEST_ROOT/fail-removal-cleanup" ] && [ "$5" = "--state" ] && [ "$6" = "/fixture/old" ] && [ "${11}" = "--uninstall" ]; then
    : > "$DOCKPIPE_TEST_ROOT/partially-removed"
    echo 'Fixture cleanup failed after removal' >&2
    exit 1
  fi
  if [ "$5" = "--uninstall" ]; then
    : > "$DOCKPIPE_TEST_ROOT/$4-removed"
  fi
  if [ "$5" = "--replace" ]; then
    rm -f "$DOCKPIPE_TEST_ROOT/stale-service" "$DOCKPIPE_TEST_ROOT/activation-pending"
  fi
  if [ "$5" = "--update" ] && [ -f "$DOCKPIPE_TEST_ROOT/worker-only-startup" ]; then
    : > "$DOCKPIPE_TEST_ROOT/startup-worker-updated"
  fi
  if [ "$5" = "--update" ] && [ -f "$DOCKPIPE_TEST_ROOT/startup-refresh" ]; then
    attempts=0
    while [ ! -f "$DOCKPIPE_TEST_ROOT/startup-nodes-active" ] && [ "$attempts" -lt 250 ]; do
      sleep 0.02
      attempts=$((attempts + 1))
    done
    [ -f "$DOCKPIPE_TEST_ROOT/startup-nodes-active" ] || exit 1
    : > "$DOCKPIPE_TEST_ROOT/startup-worker-updated"
  fi ;;
remote:submit)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/submit-args"
  echo '{"submission":{"bundle_hash":"abc123"},"files":["work/config.yml"],"bytes":100}' ;;
package:list) echo '{"packages":[],"warnings":[],"install_root":"/example/packages"}' ;;
package:catalog) echo '{"manifest":"https://example.com/pinned/store.json","platform":"test-platform","packages":[{"name":"example.tunnel","kind":"resolver","capability":"remote.edge","version":"1.2.0","sha256":"edge-digest"},{"name":"example.hosted","kind":"resolver","capability":"remote.broker","version":"2.0.0","sha256":"provider-digest","size_bytes":1572864}]}' ;;
package:install)
  printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/provider-install-args"
  echo '{"path":"/example/packages/provider.tar.gz"}' ;;
*) echo '{}' ;;
esac
)SH");
    script.close();
    script.setPermissions(QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
    qputenv("DOCKPIPE_BIN", cli.toUtf8());
    QFile docker(directory.filePath("docker"));
    if (!docker.open(QIODevice::WriteOnly))
        return 18;
    docker.write(R"SH(#!/bin/sh
case "$1:$2" in
container:ls)
    echo '{"ID":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Names":"pipeon","State":"running","Status":"Up 2 hours","Image":"example/pipeon:test","Ports":"127.0.0.1:8080->8080/tcp"}'
    echo '{"ID":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","Names":"database","State":"running","Status":"Up 2 hours (unhealthy)","Image":"postgres:test"}'
    echo '{"ID":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","Names":"old-worker","State":"exited","Status":"Exited (0) 2 hours ago","Image":"example/worker:test"}' ;;
container:inspect)
    if [ "$3" != "--format" ]; then
        printf '[{"Id":"%s","Name":"/fixture-resource"}]\n' "$3"
        exit 0
    fi
    echo '{"Id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Name":"/pipeon","Labels":{"com.docker.compose.project":"demo","com.docker.compose.service":"web","com.docker.compose.depends_on":"db:service_healthy:false"},"Networks":{"workspace":{}},"Mounts":[{"Type":"volume","Name":"data","Destination":"/data"}]}'
    echo '{"Id":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","Name":"/database","Labels":{"com.docker.compose.project":"demo","com.docker.compose.service":"db"},"Networks":{"workspace":{}},"Mounts":[]}'
    echo '{"Id":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","Name":"/old-worker","Labels":{},"Networks":{"workspace":{}},"Mounts":[]}' ;;
inspect:*) echo '[{"Id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Name":"/pipeon"}]' ;;
container:start) echo 'Fixture start rejected' >&2; exit 1 ;;
container:logs) echo 'Fixture logs ready'; echo 'Fixture error stream' >&2 ;;
network:inspect) echo '[{"Id":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","Name":"workspace","Driver":"bridge"}]' ;;
network:ls) echo '{"ID":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","Name":"workspace","Driver":"bridge","Scope":"local"}' ;;
volume:ls) echo '{"Name":"data","Driver":"local"}' ;;
volume:inspect) echo '[{"Name":"data","Mountpoint":"/fixture/data"}]' ;;
*) echo 'Unexpected Docker fixture command' >&2; exit 1 ;;
esac
)SH");
    docker.close();
    docker.setPermissions(QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
    QFile terminal(directory.filePath("xdg-terminal-exec"));
    if (!terminal.open(QIODevice::WriteOnly))
        return 58;
    terminal.write("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$DOCKPIPE_TEST_ROOT/exec-terminal-args\"\n");
    terminal.close();
    terminal.setPermissions(QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
    // Exercise Flatpak's host-terminal routing without contacting the real host
    // service. The forwarded command still runs the isolated terminal fixture.
    QFile terminalBridge(directory.filePath("flatpak-spawn"));
    if (!terminalBridge.open(QIODevice::WriteOnly))
        return 70;
    terminalBridge.write(R"SH(#!/bin/sh
if [ "$1" != "--host" ]; then exit 1; fi
printf '%s\n' "$@" > "$DOCKPIPE_TEST_ROOT/terminal-bridge-args"
shift
exec "$@"
)SH");
    terminalBridge.close();
    terminalBridge.setPermissions(QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
    qputenv("PATH", directory.path().toUtf8() + ":" + qgetenv("PATH"));
    QApplication app(argc, argv);
    if (!connectionFramesChange())
        return 55;
    if (!blueGreenWorkspacePinsMember())
        return 452;
    QApplication::setApplicationName("dockpipe-launcher-test");
    QApplication::setOrganizationName("dockpipe-test");
    if (!hasPrivateAppConfig(directory)) {
        std::fprintf(stderr, "Remote launcher settings did not resolve inside the fixture directory\n");
        return 1;
    }
    QSettings::setDefaultFormat(QSettings::IniFormat);
    QSettings::setPath(QSettings::IniFormat, QSettings::UserScope, directory.path());
    applyDockpipeLauncherTheme(app);
    const LauncherThemeMode fixtureTheme = qEnvironmentVariable("DOCKPIPE_TEST_THEME") == "light"
        ? LauncherThemeMode::Light : LauncherThemeMode::Dark;
    if (!saveDockpipeLauncherThemeMode(fixtureTheme))
        return 366;
    applyDockpipeLauncherTheme(app);
    if (!appsFitNarrowWindow()) {
        std::fprintf(stderr, "Apps did not fit a compact window or retain its selected card\n");
        return 1;
    }
    LauncherSettings settings;
    settings.load();
    settings.projectFolder = directory.path();
    settings.uiMode = "advanced";
    settings.thirdPartyDisclaimerDismissed = true;
    settings.save();
    // Tour interaction is covered by DashboardTourDialogTest; keep navigation
    // and lifecycle checks free of an unattended first-run modal.
    if (!LauncherSettings::saveDashboardTourState(true, false))
        return 236;
    QSettings().setValue("workflowStudio/panels/machinesDetails", QRect(1000, 100, 730, 1800));
    const bool workerServiceStartup = argc == 2 && QByteArray(argv[1]) == "--worker-service-startup";
    const bool workerServiceRefresh = argc == 2 && QByteArray(argv[1]) == "--worker-service-startup-refresh";
    const bool workerOnlyStartup = argc == 2 && QByteArray(argv[1]) == "--worker-only-startup";
    if (workerOnlyStartup) {
        QFile workerOnly(directory.filePath("worker-only-startup"));
        if (!workerOnly.open(QIODevice::WriteOnly))
            return 1;
    }
    if (workerServiceStartup || workerServiceRefresh) {
        QFile stale(directory.filePath("dual-service"));
        QFile outcome(directory.filePath(workerServiceStartup ? "service-fails" : "startup-refresh"));
        if (!stale.open(QIODevice::WriteOnly) || !outcome.open(QIODevice::WriteOnly))
            return 1;
    }

    MainWindow window;
    window.show();
    auto *startupNotifications = window.findChild<NotificationBell *>();
    if (!startupNotifications || startupNotifications->unreadCount() != 0)
        return 427;
    if (workerOnlyStartup) {
        auto *remoteWidget = window.findChild<RemoteWidget *>();
        auto *monitor = window.findChild<RemoteAccessMonitor *>();
        auto *hint = remoteWidget ? remoteWidget->findChild<QLabel *>("workerServiceHint") : nullptr;
        if (!monitor || !hint || !waitUntil([&] {
                return QFile::exists(directory.filePath("startup-worker-updated")) && hint->text().isEmpty()
                    && monitor->state() == RemoteAccessMonitor::State::Inactive && !monitor->busy();
            }))
            return 2;

        monitor->refresh();
        if (!waitUntil([&] { return !monitor->busy(); })
            || QFile::exists(directory.filePath("nodes-args"))
            || QFile::exists(directory.filePath("security-status-args"))
            || startupNotifications->property("needsAttention").toBool()) {
            std::fprintf(stderr, "Worker-only startup requested operator data or showed an operator warning.\n");
            return 3;
        }
        return 0;
    }
    if (workerServiceRefresh) {
        auto *remoteWidget = window.findChild<RemoteWidget *>();
        auto *hint = remoteWidget ? remoteWidget->findChild<QLabel *>("workerServiceHint") : nullptr;
        if (!hint || !waitUntil([&] {
            return QFile::exists(directory.filePath("startup-worker-updated")) && hint->text().isEmpty();
        })) {
            return 2;
        }
        return startupNotifications->pendingActionCount() == 0 ? 0 : 3;
    }
    if (workerServiceStartup) {
        if (!waitUntil([&] { return startupNotifications->pendingActionCount() == 1; }))
            return 2;

        QFile calls(directory.filePath("service-calls"));
        if (!calls.open(QIODevice::ReadOnly)
            || calls.readAll() != "remote\nservice\n--role\nworker\n--update\n--auth\nnever\n") {
            return 3;
        }

        auto *menu = startupNotifications->menu();
        if (!QMetaObject::invokeMethod(menu, "aboutToShow", Qt::DirectConnection))
            return 4;

        const auto actions = menu->findChildren<QAction *>("pendingNotificationAction");
        if (actions.size() != 1 || !actions.first()->text().contains("Work service change failed"))
            return 5;

        actions.first()->trigger();
        const auto dialog = startupNotifications->findChild<QDialog *>("operationFailureDetails");
        const auto details = dialog ? dialog->findChild<QPlainTextEdit *>("operationFailureLog") : nullptr;
        if (!details || !details->toPlainText().contains("Service fixture failed"))
            return 6;

        dialog->close();
        const auto producer = QStringLiteral("remote-service");
        const auto worker = QStringLiteral("worker");
        const auto broker = QStringLiteral("broker");
        startupNotifications->setOperationFailure(producer, worker, "Worker", "Details", "Still failing");
        startupNotifications->setOperationFailure(producer, worker, "Worker", "Details", "Still failing");
        startupNotifications->setOperationFailure(producer, broker, "Broker", "Details", "Separate failure");
        if (startupNotifications->pendingActionCount() != 2)
            return 7;

        startupNotifications->setOperationFailure(producer, worker, {}, {}, {});
        if (startupNotifications->pendingActionCount() != 1)
            return 8;

        startupNotifications->setOperationFailure(producer, broker, {}, {}, {});
        if (startupNotifications->pendingActionCount() != 0)
            return 9;

        return 0;
    }

    auto *navigation = window.findChild<QListWidget *>("workspaceNavigation");
    auto *target = window.findChild<QComboBox *>("runTarget");
    auto *remote = window.findChild<RemoteWidget *>();
    if (!navigation || !target || !remote || !waitUntil([&]() { return navigation->currentRow() == 2; }))
        return 2;

    LauncherScenario scenario{app, window, directory, navigation, target, remote};
    const QByteArray option = argc == 2 ? QByteArray(argv[1]) : QByteArray();
    if (argc == 1)
        return scenario.verifyMachines(startupNotifications);

    if (argc != 2 || (option != "--apps" && option != "--dashboard")) {
        std::fprintf(stderr, "Unknown remote launcher scenario\n");
        return 1;
    }

    reportPhase("workspace navigation");
    auto *apps = window.findChild<BasicModeWidget *>();
    if (!apps || !apps->findChildren<QTabWidget *>().isEmpty()
        || window.findChildren<DockerObservabilityWidget *>().size() != 1
        || navigation->count() != 12 || navigation->item(3)->text() != "Environments"
        || navigation->item(3)->data(Qt::UserRole).toInt() != 2
        || navigation->item(4)->text() != "Containers"
        || navigation->item(5)->text() != "System"
        || navigation->item(8)->text() != "Browser"
        || navigation->item(9)->text() != "Terminal"
        || navigation->item(9)->data(Qt::UserRole).toInt() != 9
        || navigation->item(10)->text() != "Remote Desktop"
        || navigation->item(10)->data(Qt::UserRole).toInt() != 10
        || window.findChild<TerminalWidget *>()
        || window.findChild<BrowserWidget *>())
        return 13;
    if (navigation->item(0)->text() != "Dashboard" || navigation->item(1)->text() != "Apps"
        || navigation->item(0)->data(Qt::UserRole + 1).toString() != DashboardStore::defaultDashboardId()
        || window.findChild<DashboardPage *>())
        return 232;
    navigation->setCurrentRow(0);
    auto *defaultDashboard = window.findChild<DashboardPage *>();
    if (!defaultDashboard)
        return 233;
    defaultDashboard->removeRequested();
    defaultDashboard->renameRequested();
    if (window.findChild<QMessageBox *>("dashboardRemoveConfirmation")
        || window.findChild<QInputDialog *>("dashboardRenameDialog"))
        return 234;
    for (bool visible : {false, true}) {
        QTimer::singleShot(0, &window, [visible]() {
            auto *dialog = qobject_cast<SettingsDialog *>(QApplication::activeModalWidget());
            if (!dialog)
                return;
            dialog->findChild<QCheckBox *>("settingsDefaultDashboardVisible")->setChecked(visible);
            dialog->accept();
        });
        QMetaObject::invokeMethod(&window, "onOpenSettings", Qt::DirectConnection);
        if (!waitUntil([&] {
                return navigation->item(0)->isHidden() != visible
                    && LauncherSettings::current().defaultDashboardVisible == visible;
            }) || defaultDashboard->snapshot().id != DashboardStore::defaultDashboardId())
            return 235;
    }
    auto *workspacePages = window.findChild<QStackedWidget *>("workspacePages");
    navigation->setCurrentRow(8);
    if (!workspacePages || workspacePages->currentWidget()->objectName() != "browserPlaceholder"
        || window.findChild<BrowserWidget *>())
        return 450;
    if (!waitUntil([&]() { return window.findChild<BrowserWidget *>() != nullptr; }))
        return 451;
    auto *browser = window.findChild<BrowserWidget *>();
    auto *browserPage = workspacePages ? workspacePages->currentWidget() : nullptr;
    if (!browser || !browserPage || (browserPage != browser && !browserPage->isAncestorOf(browser))
        || navigation->item(8)->isHidden() || !navigation->item(11)->isHidden()
        || LauncherSettings::current().cockpit.enabled)
        return 160;

    if (option == "--dashboard")
        return scenario.verifyDashboard(browserPage, settings);

    reportPhase("terminal and apps");
    navigation->setCurrentRow(9);
    auto *terminalPage = window.findChild<TerminalWidget *>();
    auto *dashboardFactory = window.findChild<DashboardWidgetFactory *>();
    const bool containedHostUnavailable = QFileInfo::exists(QStringLiteral("/.flatpak-info"))
        && qgetenv("DOCKPIPE_TEST_FLATPAK_HOST_NATIVE") == "0";
    if (containedHostUnavailable) {
        if (!terminalPage || !dashboardFactory || workspacePages->currentWidget() != terminalPage)
            return 230;
        const auto &terminals = dashboardFactory->terminals();
        const QString error = terminals.creationError();
        const auto *status = terminalPage->findChild<QLabel *>("terminalStatus");
        if (!terminals.sessionIds().isEmpty() || !status || status->text() != error
            || !error.contains(QStringLiteral("host"), Qt::CaseInsensitive)
            || !error.contains(QStringLiteral("shell"), Qt::CaseInsensitive))
            return 230;
        navigation->setCurrentRow(8);
        navigation->setCurrentRow(9);
        if (window.findChild<TerminalWidget *>() != terminalPage || workspacePages->currentWidget() != terminalPage)
            return 231;
        QElapsedTimer noSessionDeadline;
        noSessionDeadline.start();
        while (noSessionDeadline.elapsed() < 500) {
            QApplication::processEvents();
            if (!terminals.sessionIds().isEmpty())
                return 431;
            QThread::msleep(10);
        }
        qInfo() << "Contained SDK fixture verified actionable host-shell refusal without a phantom session";
    } else {
        if (!terminalPage || !dashboardFactory || workspacePages->currentWidget() != terminalPage
            || !waitUntil([&]() { return dashboardFactory->terminals().sessionIds().size() == 1; })) {
            qCritical() << "Terminal navigation fixture failed"
                        << "page" << bool(terminalPage)
                        << "factory" << bool(dashboardFactory)
                        << "current-page-matches" << (workspacePages->currentWidget() == terminalPage);
            if (dashboardFactory) {
                const auto &terminals = dashboardFactory->terminals();
                qCritical() << "Terminal session count" << terminals.sessionIds().size()
                            << "creation error" << terminals.creationError();
                for (const QString &id : terminals.sessionIds())
                    qCritical() << "Terminal fixture session error" << terminals.error(id);
            }
            if (terminalPage) {
                if (const auto *status = terminalPage->findChild<QLabel *>("terminalStatus"))
                    qCritical() << "Terminal fixture status" << status->text();
            }
            return 230;
        }
        const QString firstTerminalSession = dashboardFactory->terminals().sessionIds().first();
        navigation->setCurrentRow(8);
        navigation->setCurrentRow(9);
        if (window.findChild<TerminalWidget *>() != terminalPage || workspacePages->currentWidget() != terminalPage
            || dashboardFactory->terminals().sessionIds() != QStringList{firstTerminalSession}
            || terminalPage->sessionId() != firstTerminalSession)
            return 231;
        dashboardFactory->terminals().closeSession(firstTerminalSession);
        if (!waitUntil([&]() {
            for (auto *session : dashboardFactory->terminals().findChildren<TerminalSession *>()) {
                if (session->running())
                    return false;
            }
            return dashboardFactory->terminals().sessionIds().isEmpty();
        }))
            return 431;
    }
    navigation->setCurrentRow(1);
    navigation->setCurrentRow(8);
    if (workspacePages->currentWidget() != browserPage
        || window.findChildren<BrowserWidget *>().size() != 1)
        return 161;
    if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE")) {
        QApplication::processEvents();
        window.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-browser.png");
    }
    navigation->setCurrentRow(1);
    if (!waitUntil([&]() { return button(apps, "Open app") != nullptr; }))
        return 14;
    // Cloned workflows lose source provenance but retain imported input names.
    // Configure the native fixture through the real shell and verify its durable state.
    const auto openCloneConfiguration = [&]() {
        QMetaObject::invokeMethod(&window, "onBasicConfigure", Qt::DirectConnection, Q_ARG(QString, "editor"));
        WorkflowLaunchDialog *dialog = nullptr;
        waitUntil([&]() {
            dialog = qobject_cast<WorkflowLaunchDialog *>(QApplication::activeModalWidget());
            return dialog != nullptr;
        });
        return dialog;
    };
    auto *cloneDialog = openCloneConfiguration();
    if (!cloneDialog)
        return 167;

    auto *text = cloneDialog->findChild<QLineEdit *>("workflowInput_DOCKPIPE_VSCODE_INPUT_TEXT");
    auto *empty = cloneDialog->findChild<QLineEdit *>("workflowInput_DOCKPIPE_VSCODE_INPUT_EMPTY");
    auto *secret = cloneDialog->findChild<QLineEdit *>("workflowInput_DOCKPIPE_VSCODE_INPUT_SECRET");
    auto *mode = cloneDialog->findChild<QLineEdit *>("workflowInput_FIXTURE_MODE");
    auto *clear = cloneDialog->findChild<QLineEdit *>("workflowInput_FIXTURE_CLEAR");
    if (!text || !empty || !secret || !mode || !clear) {
        cloneDialog->reject();
        return 167;
    }

    mode->setText("persistent");
    clear->clear();
    text->setText("  exact value  ");
    empty->setText(QString());
    secret->setText("transient fixture secret");
    cloneDialog->accept();
    ContextStore clonedStore;
    if (!clonedStore.load())
        return 167;
    const auto configuredClone = std::find_if(clonedStore.contexts.cbegin(), clonedStore.contexts.cend(),
        [](const Context &context) { return context.workflow == "editor"; });
    if (configuredClone == clonedStore.contexts.cend()
        || !configuredClone->extraDockpipeEnv.contains("DOCKPIPE_VSCODE_INPUT_TEXT=  exact value  ")
        || !configuredClone->extraDockpipeEnv.contains("DOCKPIPE_VSCODE_INPUT_EMPTY=")
        || !configuredClone->extraDockpipeEnv.contains("FIXTURE_MODE=persistent")
        || !configuredClone->extraDockpipeEnv.contains("FIXTURE_CLEAR=")
        || configuredClone->extraDockpipeEnv.join(' ').contains("transient fixture secret")
        || !SessionManager::dockpipeArguments(*configuredClone).contains("DOCKPIPE_VSCODE_INPUT_TEXT=  exact value  ")
        || !SessionManager::dockpipeArguments(*configuredClone).contains("DOCKPIPE_VSCODE_INPUT_EMPTY="))
        return 168;
    auto *reloadedDialog = openCloneConfiguration();
    if (!reloadedDialog)
        return 169;
    const auto *reloadedText = reloadedDialog->findChild<QLineEdit *>("workflowInput_DOCKPIPE_VSCODE_INPUT_TEXT");
    const auto *reloadedSecret = reloadedDialog->findChild<QLineEdit *>("workflowInput_DOCKPIPE_VSCODE_INPUT_SECRET");
    const bool reloadedExactInputs = reloadedText && reloadedText->text() == "  exact value  "
        && reloadedSecret && reloadedSecret->text().isEmpty();
    reloadedDialog->reject();
    if (!reloadedExactInputs)
        return 169;
    bool noInputInformation = false;
    QTimer::singleShot(0, &window, [&]() {
        auto *message = qobject_cast<QMessageBox *>(QApplication::activeModalWidget());
        if (message) {
            noInputInformation = message->text().contains("No declared inputs")
                && message->text().contains("Clone to workflows");
            message->accept();
        }
    });
    QMetaObject::invokeMethod(&window, "onBasicConfigure", Qt::DirectConnection,
        Q_ARG(QString, "vscode-noinputs"));
    if (!noInputInformation)
        return 170;
    // Exercise the library with a representative fixture, without launching programs.
    QVector<WorkflowMeta> library;
    const QStringList names = {"Pipeon", "Project editor", "Linux workspace", "Developer console"};
    for (const QString &name : names) {
        WorkflowMeta meta;
        meta.workflowId = name.toLower().replace(' ', '-');
        meta.displayName = name;
        meta.description = "Your tools and project, together in an isolated workspace.";
        library.append(meta);
    }
    library[1].source = "vscode";
    library[1].sourceKind = "launch";
    library[1].cloneable = true;
    library[1].supported = false;
    library[1].unsupportedReason = "Debugger-only configuration";
    apps->setApps(library);
    apps->setRunningByWorkflow({{"pipeon", true}});
    QString launched;
    QString configured;
    QObject::connect(apps, &BasicModeWidget::launchRequested, [&](const QString &id) { launched = id; });
    QObject::connect(apps, &BasicModeWidget::configureRequested, [&](const QString &id) { configured = id; });
    // Disconnect the shell's execution handlers; these assertions must never start real work.
    QObject::disconnect(apps, &BasicModeWidget::launchRequested, &window, nullptr);
    QObject::disconnect(apps, &BasicModeWidget::configureRequested, &window, nullptr);
    auto *appList = apps->findChild<QListWidget *>("basicAppList");
    auto *firstCard = qobject_cast<AppCardWidget *>(appList->itemWidget(appList->item(0)));
    button(firstCard, "Open app")->click();
    button(firstCard, "Configure")->click();
    if (launched != "pipeon" || configured != "pipeon")
        return 15;
    auto *importedCard = qobject_cast<AppCardWidget *>(appList->itemWidget(appList->item(1)));
    if (!importedCard || button(importedCard, "Open app")->isEnabled())
        return 162;
    QString cloned;
    QObject::disconnect(apps, &BasicModeWidget::cloneRequested, &window, nullptr);
    QObject::connect(apps, &BasicModeWidget::cloneRequested, [&](const QString &id) { cloned = id; });
    auto *cloneControl = importedCard->findChild<QPushButton *>("cloneAppWorkflow");
    if (!cloneControl)
        return 164;
    cloneControl->click();
    if (cloned != library[1].workflowId)
        return 163;
    WorkflowMeta importedApp = library[1];
    importedApp.category = "app";
    DashboardAppsDialog importedAppPicker({importedApp}, nullptr, false);
    auto *pickerList = importedAppPicker.findChild<QListWidget *>("dashboardAppList");
    auto *pickerClone = importedAppPicker.findChild<QPushButton *>("dashboardCloneApp");
    if (!pickerList || pickerList->count() != 1 || !pickerList->item(0)->text().contains("VS Code")
        || !pickerClone || pickerClone->isHidden())
        return 165;
    QString pickerCloned;
    bool pickerLaunched = false;
    QObject::connect(&importedAppPicker, &DashboardAppsDialog::cloneRequested,
        [&](const QString &id) { pickerCloned = id; });
    QObject::connect(&importedAppPicker, &DashboardAppsDialog::workflowRequested,
        [&](const QString &) { pickerLaunched = true; });
    pickerClone->click();
    QMetaObject::invokeMethod(pickerList, "itemDoubleClicked", Qt::DirectConnection,
        Q_ARG(QListWidgetItem *, pickerList->item(0)));
    if (pickerCloned != importedApp.workflowId || pickerLaunched)
        return 166;
    scenario.capture("-apps");
    {
        const QColor headingColor = window.findChild<QLabel *>("appTitle")->palette().color(QPalette::WindowText);
        const auto palette = app.palette();
        const QString stylesheet = app.styleSheet();
        QFile shared(":/theme/dockpipe.qss");
        QFile light(":/theme/dockpipe-light.qss");
        if (!shared.open(QIODevice::ReadOnly) || !light.open(QIODevice::ReadOnly))
            return 19;
        app.setStyleSheet(QString());
        app.setPalette(app.style()->standardPalette());
        app.setStyleSheet(QString::fromUtf8(shared.readAll() + light.readAll()));
        scenario.capture("-apps-light");
        app.setStyleSheet(QString());
        app.setPalette(palette);
        app.setStyleSheet(stylesheet);
        app.setPalette(palette);
        QApplication::processEvents();
        if (window.findChild<QLabel *>("appTitle")->palette().color(QPalette::WindowText) != headingColor)
            return 21;
    }
    window.resize(1920, 1080);
    scenario.capture("-apps-wide");
    window.resize(1180, 780);
    apps->setViewIconMode(false);
    scenario.capture("-apps-compact");
    apps->setViewIconMode(true);
    apps->setApps({});
    apps->setAppDiscoveryLoading(false);
    int packageRequests = 0;
    QObject::disconnect(apps, &BasicModeWidget::packagesRequested, &window, nullptr);
    QObject::connect(apps, &BasicModeWidget::packagesRequested, [&]() { ++packageRequests; });
    auto *findApp = button(apps, "Find an app");
    if (!findApp || !findApp->isVisible() || appList->isVisible())
        return 16;
    findApp->click();
    if (packageRequests != 1)
        return 17;
    scenario.capture("-apps-empty");
    navigation->setCurrentRow(4);
    auto *dockerPage = window.findChild<DockerObservabilityWidget *>();
    if (!waitUntil([&]() {
        for (auto *table : dockerPage->findChildren<QTableWidget *>()) {
            if (table->rowCount() > 0)
                return true;
        }
        return false;
    }))
        return 20;
    scenario.capture("-docker");
    auto *graph = dockerPage->findChild<QGraphicsView *>("dockerGraph");
    int dependencies = 0;
    int attachments = 0;
    QGraphicsItem *containerCard = nullptr;
    for (auto *item : graph->scene()->items()) {
        if (item->toolTip().startsWith("Depends on db"))
            ++dependencies;
        if (item->toolTip().startsWith("Network attachment") || item->toolTip().startsWith("Mounted at"))
            ++attachments;
        if (item->data(0).toString() == "container:" + runningContainerId)
            containerCard = item;
    }
    if (dependencies != 1 || attachments != 4 || !containerCard)
        return 40;
    containerCard->setSelected(true);
    if (!dockerPage->findChild<QWidget *>("dockerDetailsPanel")->isVisible())
        return 41;

    reportPhase("container graph and shell");
    auto *logs = dockerPage->findChild<QPlainTextEdit *>("dockerSelectedLogs");
    if (!waitUntil([&]() { return logs->toPlainText().contains("Fixture logs ready")
        && logs->toPlainText().contains("Fixture error stream"); }))
        return 59;
    for (auto *table : dockerPage->findChildren<QTableWidget *>()) {
        if (table->isVisible())
            return 60;
    }
    scenario.capture("-docker-details");
    dockerPage->findChild<QPushButton *>("dockerDashboardView")->click();
    auto *stateFilter = dockerPage->findChild<QComboBox *>("dockerStateFilter");
    auto *listResults = dockerPage->findChild<QLabel *>("dockerListResults");
    stateFilter->setCurrentIndex(stateFilter->findData("attention"));
    if (listResults->text() != "1 of 3 containers")
        return 246;
    stateFilter->setCurrentIndex(stateFilter->findData("stopped"));
    if (listResults->text() != "1 of 3 containers")
        return 247;
    stateFilter->setCurrentIndex(stateFilter->findData("running"));
    if (listResults->text() != "2 of 3 containers") {
        std::fprintf(stderr, "Docker running filter reported %s.\n", qPrintable(listResults->text()));
        return 248;
    }
    stateFilter->setCurrentIndex(0);
    if (qEnvironmentVariableIsSet("DOCKPIPE_DOCKER_LOCAL_CAPTURE"))
        dockerPage->grab().save(qEnvironmentVariable("DOCKPIPE_DOCKER_LOCAL_CAPTURE"));
    dockerPage->findChild<QPushButton *>("dockerCanvasView")->click();
    auto *related = dockerPage->findChild<QLabel *>("dockerRelatedResources");
    if (!related->text().contains("network%3A" + networkId) || !related->text().contains("volume%3Adata"))
        return 61;
    QMetaObject::invokeMethod(related, "linkActivated", Q_ARG(QString, "network%3A" + networkId));
    auto *resourceTitle = dockerPage->findChild<QLabel *>("dockerResourceTitle");
    if (resourceTitle->text() != "workspace")
        return 62;
    scenario.capture("-docker-network-inspector");
    QMetaObject::invokeMethod(related, "linkActivated", Q_ARG(QString, "container%3A" + runningContainerId));
    if (resourceTitle->text() != "pipeon")
        return 63;
    auto *exec = dockerPage->findChild<QPushButton *>("dockerExec");
    if (!exec->isEnabled())
        return 64;
    exec->menu()->actions().first()->trigger();
    if (!waitUntil([&]() { return QFile::exists(scenario.terminalArgs); })) {
        std::fprintf(stderr, "Container shell did not reach the terminal fixture\n");
        return 65;
    }
    QByteArray terminalCommand = cli.toUtf8() + "\ncontainers\nexec\n--container\n"
        + runningContainerId.toUtf8() + "\n--shell\n/bin/sh\n";
    if (QFile::exists("/.flatpak-info")) {
        QSettings info("/.flatpak-info", QSettings::IniFormat);
        terminalCommand = QByteArray("flatpak\nrun\n--command=dockpipe\n")
            + info.value("Application/name").toString().toUtf8()
            + "\ncontainers\nexec\n--container\n" + runningContainerId.toUtf8() + "\n--shell\n/bin/sh\n";
    }
    QFile arguments(scenario.terminalArgs);
    if (!arguments.open(QIODevice::ReadOnly)
        || !arguments.readAll().endsWith(terminalCommand))
        return 66;
    arguments.close();
    if (QFile::exists("/.flatpak-info")) {
        QFile bridgeArguments(directory.filePath("terminal-bridge-args"));
        if (!bridgeArguments.open(QIODevice::ReadOnly)
            || !bridgeArguments.readAll().startsWith("--host\nsh\n-c\n"))
            return 71;
    }
    auto *networksToggle = dockerPage->findChild<QPushButton *>("dockerFilter_network");
    auto *volumesToggle = dockerPage->findChild<QPushButton *>("dockerFilter_volume");
    auto *stoppedToggle = dockerPage->findChild<QPushButton *>("dockerFilter_inactive");
    auto *dependenciesToggle = dockerPage->findChild<QPushButton *>("dockerFilter_dependencies");
    const auto resource = [&](const QString &id) -> QGraphicsItem * {
        for (auto *item : graph->scene()->items()) {
            if (item->data(0).toString() == id)
                return item;
        }
        return nullptr;
    };
    auto *stoppedCard = resource("container:" + stoppedContainerId);
    if (!stoppedCard || !stoppedCard->data(4).toBool()
        || !(stoppedCard->flags() & QGraphicsItem::ItemIsSelectable)
        || !stoppedCard->toolTip().contains("Stopped")
        || !resource("container:" + runningContainerId)->toolTip().contains("Running")
        || !resource("container:" + databaseContainerId)->toolTip().contains("Unhealthy"))
        return 43;
    QMetaObject::invokeMethod(related, "linkActivated", Q_ARG(QString, "container%3A" + stoppedContainerId));
    if (exec->isEnabled() || resourceTitle->text() != "old-worker")
        return 67;
    auto *start = dockerPage->findChild<QPushButton *>("dockerStart");
    start->click();
    if (start->isEnabled())
        return 68;
    if (!waitUntil([&]() { return dockerPage->findChild<QLabel *>("dockerInspectorStatus")->text()
        .contains("start failed for old-worker") && start->isEnabled(); }))
        return 69;
    QMetaObject::invokeMethod(related, "linkActivated", Q_ARG(QString, "container%3A" + runningContainerId));
    auto *motion = dockerPage->findChild<QPushButton *>("dockerFilter_motion");
    auto *animation = dockerPage->findChild<QTimer *>("dependencyAnimationTimer");
    if (!motion || !animation || !animation->isActive())
        return 48;
    motion->setChecked(false);
    if (animation->isActive())
        return 49;
    motion->setChecked(true);
    if (!animation->isActive())
        return 50;
    int stationaryLinks = 0;
    int movingLinks = 0;
    for (auto *item : graph->scene()->items()) {
        if (auto *link = dynamic_cast<ResourceLinkItem *>(item)) {
            if (link->motionEnabled())
                ++movingLinks;
            else
                ++stationaryLinks;
        }
    }
    if (stationaryLinks != 1 || movingLinks != 4)
        return 57;
    dependenciesToggle->setChecked(false);
    if (!animation->isActive())
        return 56;
    dependenciesToggle->setChecked(true);
    networksToggle->setChecked(false);
    volumesToggle->setChecked(false);
    stoppedToggle->setChecked(false);
    dependenciesToggle->setChecked(false);
    if (animation->isActive())
        return 51;
    for (auto *item : graph->scene()->items()) {
        if (dynamic_cast<QGraphicsPathItem *>(item) && item->isVisible())
            return 44;
    }
    if (stoppedCard->isVisible() || resource("network:" + networkId)->isVisible()
        || resource("volume:data")->isVisible() || !containerCard->isVisible())
        return 45;
    dockerPage->findChild<QWidget *>("dockerDetailsPanel")->hide();
    scenario.capture("-docker-filtered");
    const QPointF movedPosition = containerCard->pos() + QPointF(25, 35);
    containerCard->setPos(movedPosition);
    const QTransform graphTransform = graph->transform();
    QPointer<QGraphicsObject> previousCard = dynamic_cast<QGraphicsObject *>(containerCard);
    dockerPage->refresh();
    if (!waitUntil([&]() {
        if (previousCard)
            return false;
        for (auto *item : graph->scene()->items()) {
            if (item->data(0).toString() == "container:" + runningContainerId)
                return item->pos() == movedPosition && item->isSelected()
                    && graph->transform() == graphTransform;
        }
        return false;
    }))
        return 42;
    if (resource("container:" + stoppedContainerId)->isVisible() || resource("network:" + networkId)->isVisible())
        return 46;
    networksToggle->setChecked(true);
    volumesToggle->setChecked(true);
    stoppedToggle->setChecked(true);
    dependenciesToggle->setChecked(true);
    const auto *movedCard = resource("container:" + runningContainerId);
    if (!resource("container:" + stoppedContainerId)->isVisible()
        || !resource("network:" + networkId)->isVisible()
        || !resource("volume:data")->isVisible()
        || !movedCard->isSelected() || movedCard->pos() != movedPosition)
        return 47;
    // Reopening the filters may repack automatic cards around the authored
    // position. Every restored card must remain clear of that position.
    QList<QRectF> visibleCards;
    for (const auto *item : graph->scene()->items()) {
        if (!item->isVisible() || !(item->flags() & QGraphicsItem::ItemIsSelectable))
            continue;
        const QRectF bounds = item->sceneBoundingRect();
        for (const auto &other : visibleCards) {
            if (bounds.intersects(other))
                return 47;
        }
        visibleCards.append(bounds);
    }
    if (!animation->isActive())
        return 52;
    navigation->setCurrentRow(3);
    if (animation->isActive())
        return 53;
    navigation->setCurrentRow(4);
    if (!animation->isActive())
        return 54;

    reportPhase("workflow notifications and launcher lock");
    navigation->setCurrentRow(2);
    if (const int notificationResult = verifyWorkflowNotifications(window, directory.path(), cli))
        return notificationResult;
    // Launch through the shell again: catalog metadata must rebuild transient override names.
    QTimer acceptLaunchInputs;
    QObject::connect(&acceptLaunchInputs, &QTimer::timeout, &window, [&]() {
        if (auto *dialog = qobject_cast<WorkflowLaunchDialog *>(QApplication::activeModalWidget())) {
            acceptLaunchInputs.stop();
            dialog->accept();
        }
    });
    acceptLaunchInputs.start(10);
    QMetaObject::invokeMethod(&window, "onBasicLaunch", Qt::DirectConnection, Q_ARG(QString, "editor"));
    const QString inputArgumentsPath = directory.filePath("declared-input-arguments");
    if (!waitUntil([&]() { return QFile::exists(inputArgumentsPath); }))
        return 432;
    acceptLaunchInputs.stop();
    QFile inputArguments(inputArgumentsPath);
    if (!inputArguments.open(QIODevice::ReadOnly))
        return 433;
    const QByteArray launchedArguments = inputArguments.readAll();
    if (!launchedArguments.contains("--var\nFIXTURE_MODE=persistent\n")
        || !launchedArguments.contains("--var\nFIXTURE_CLEAR=\n")
        || !launchedArguments.contains("--env\nDOCKPIPE_VSCODE_INPUT_TEXT=  exact value  \n")
        || launchedArguments.contains("DOCKPIPE_VSCODE_INPUT_SECRET="))
        return 434;
    auto *inputSessions = window.findChild<SessionManager *>();
    if (!inputSessions || !waitUntil([&]() { return !inputSessions->isRunning(configuredClone->id); }))
        return 435;

    auto *lockLauncher = window.findChild<QAction *>("lockLauncher");
    if (!lockLauncher)
        return 631;
    const QString remoteLockMarker = directory.filePath("full-remote-lock-called");
    const auto visibleLockScreen = []() -> QWidget * {
        for (auto *widget : QApplication::topLevelWidgets()) {
            if (widget->objectName() == "launcherLockScreen" && widget->isVisible())
                return widget;
        }
        return nullptr;
    };
    QMetaObject::invokeMethod(&window, "onOpenSettings", Qt::DirectConnection);
    const QPointer<SettingsDialog> draft = qobject_cast<SettingsDialog *>(QApplication::activeModalWidget());
    if (!draft)
        return 637;
    auto *dashboardVisible = draft->findChild<QCheckBox *>("settingsDefaultDashboardVisible");
    if (!dashboardVisible)
        return 638;
    const bool savedDashboardVisible = dashboardVisible->isChecked();
    dashboardVisible->setChecked(!savedDashboardVisible);

    lockLauncher->trigger();
    auto *lockScreen = visibleLockScreen();
    if (!lockScreen || window.isVisible() || QFile::exists(remoteLockMarker))
        return 632;
    auto *unlockApp = lockScreen->findChild<QPushButton *>("unlockLauncher");
    if (!unlockApp || !draft || draft->isVisible())
        return 633;
    auto *quit = lockScreen->findChild<QPushButton *>("quitLockedLauncher");
    if (!quit)
        return 639;
    quit->click();
    if (!visibleLockScreen() || !draft)
        return 640;

    unlockApp->click();
    if (!waitUntil([&]() { return window.isVisible() && !visibleLockScreen(); }) ||
        !QFile::exists(directory.filePath("unlock-app-called")) || QFile::exists(remoteLockMarker))
        return 634;
    if (!draft || !draft->isVisible() || dashboardVisible->isChecked() == savedDashboardVisible)
        return 641;
    draft->reject();

    QSettings().setValue("security/lockRemoteWithLauncher", true);
    lockLauncher->trigger();
    if (!waitUntil([&]() { return QFile::exists(remoteLockMarker) && unlockApp->isEnabled(); }))
        return 635;
    unlockApp->click();
    if (!waitUntil([&]() { return window.isVisible() && !visibleLockScreen(); }))
        return 636;
    return 0;
}

bool LauncherScenario::refreshBroker()
{
    remote->refresh();
    return waitUntil([&]() {
        const int nodeIndex = target->findData("mac-mini");
        return nodeIndex >= 0 && !target->itemData(nodeIndex, Qt::UserRole + 1).toBool();
    });
}

int LauncherScenario::verifyMachines(NotificationBell *startupNotifications)
{
    reportPhase("machine discovery and compact layout");

    navigation->setCurrentRow(3);
    if (!waitUntil([&]() { return target->findData("mac-mini") >= 0 && button(remote, "Refresh")->isEnabled(); })) {
        std::fprintf(stderr, "Machine discovery failed\n");
        return 3;
    }
    auto *environments = window.findChild<QWidget *>("environmentsPage");
    auto *addEnvironment = environments ? button(environments, "Add Environment") : nullptr;
    if (!addEnvironment || !addEnvironment->isVisible() || remote->isVisible()
        || window.findChild<QPushButton *>("environmentRemoteAccess"))
        return 22;
    const auto wideSize = window.size();
    window.resize(390, 640);
    auto *compactNavigation = window.findChild<QPushButton *>("compactWorkspaceNavigation");
    auto *compactModeRail = window.findChild<QWidget *>("navigationRail");
    if (!compactNavigation || !compactModeRail
        || !waitUntil([&]() { return compactNavigation->isVisible() && !compactModeRail->isVisible(); })
        || window.width() != 390 || compactNavigation->height() < 48 || !compactNavigation->menu()) {
        std::fprintf(stderr, "Compact shell at width %d. Navigation %d, height %d, rail %d.\n", window.width(),
            compactNavigation && compactNavigation->isVisible(), compactNavigation ? compactNavigation->height() : 0,
            compactModeRail && compactModeRail->isVisible());
        return 61;
    }
    QMetaObject::invokeMethod(compactNavigation->menu(), "aboutToShow", Qt::DirectConnection);
    const auto navigationActions = compactNavigation->menu()->actions();
    if (!std::any_of(navigationActions.cbegin(), navigationActions.cend(), [](const QAction *action) {
            return action->text() == QStringLiteral("Git");
        }))
        return 62;
    const auto workflowNavigation = std::find_if(navigationActions.cbegin(), navigationActions.cend(), [](const QAction *action) {
        return action->text() == QStringLiteral("Workflows");
    });
    if (workflowNavigation == navigationActions.cend())
        return 64;

    (*workflowNavigation)->trigger();
    auto *workflowSectionPicker = window.findChild<QComboBox *>("workflowSectionPicker");
    auto *compactStudio = window.findChild<QWidget *>("workflowStudio");
    auto *documentControls = compactStudio->findChild<QWidget *>("canvasDocumentControls");
    auto *runControls = compactStudio->findChild<QWidget *>("canvasRunControls");
    if (!waitUntil([&]() {
            return workflowSectionPicker->isVisible() && workflowSectionPicker->height() >= 48
                && documentControls->isVisible() && compactStudio->rect().contains(documentControls->geometry())
                && compactStudio->rect().contains(runControls->geometry())
                && documentControls->geometry().bottom() < runControls->geometry().top();
        })) {
        std::fprintf(stderr, "Workflow at width %d. Section selector %d/%d, editor %d×%d, document %d (%d,%d %d×%d), run (%d,%d %d×%d).\n",
            window.width(), workflowSectionPicker->isVisible(), workflowSectionPicker->height(), compactStudio->width(),
            compactStudio->height(), documentControls->isVisible(), documentControls->x(), documentControls->y(),
            documentControls->width(), documentControls->height(), runControls->x(), runControls->y(),
            runControls->width(), runControls->height());
        return 64;
    }
    // The earlier Machines visit can leave its remote access prompt open.
    auto *unlockPrompt = window.findChild<QDialog *>("remoteUnlockDialog");
    if (unlockPrompt && unlockPrompt->isVisible())
        unlockPrompt->reject();

    auto *pickerButton = compactStudio->findChild<QPushButton *>("workflowPickerButton");
    window.activateWindow();
    pickerButton->setFocus();
    if (!waitUntil([&] { return !QApplication::activeModalWidget() && pickerButton->hasFocus(); })) {
        std::fprintf(stderr, "Workflow picker opener did not receive initial focus.\n");
        return 65;
    }
    pickerButton->click();
    auto *picker = window.findChild<QDialog *>("workflowPicker");
    auto *pickerSearch = picker ? picker->findChild<QLineEdit *>("surfaceSearch") : nullptr;
    auto *panes = picker ? picker->findChild<QTabBar *>("workflowPickerPanes") : nullptr;
    auto *runPicked = picker ? picker->findChild<QPushButton *>("runPickedWorkflow") : nullptr;
    auto *pickerScroll = picker ? picker->findChild<QScrollArea *>("dialogContentScroll") : nullptr;
    if (!waitUntil([&] {
            return picker && picker->isVisible() && pickerSearch && pickerSearch->hasFocus()
                && panes && panes->isVisible() && panes->parentWidget()->height() >= 248
                && runPicked && runPicked->height() >= 48
                && pickerScroll && !pickerScroll->isAncestorOf(runPicked)
                && picker->rect().contains(QRect(runPicked->mapTo(picker, QPoint()), runPicked->size()))
                && picker->width() <= 390;
        })) {
        std::fprintf(stderr, "Workflow picker did not fit the compact shell or focus search.\n");
        return 65;
    }
    picker->reject();
    if (!waitUntil([&] { return pickerButton->hasFocus(); })) {
        std::fprintf(stderr, "Workflow picker did not return focus after dismissal.\n");
        return 65;
    }

    PromptDialog::Spec promptSpec;
    promptSpec.message = QStringLiteral("Review the workflow input before continuing. ").repeated(18);
    PromptDialog prompt(promptSpec, &window);
    prompt.setMaximumSize(320, 240);
    prompt.show();
    auto *promptScroll = prompt.findChild<QScrollArea *>();
    auto *acceptPrompt = prompt.findChild<QPushButton *>("primaryButton");
    if (!promptScroll || !acceptPrompt || !waitUntil([&]() { return acceptPrompt->height() >= 48; }))
        return 66;

    const QRect promptAction(acceptPrompt->mapTo(&prompt, QPoint()), acceptPrompt->size());
    if (prompt.width() > 320 || promptScroll->isAncestorOf(acceptPrompt) || !prompt.rect().contains(promptAction))
        return 67;

    prompt.reject();
    navigation->setCurrentRow(3);
    remote->beginEnvironmentPairing();
    auto *compactPairing = remote->findChild<QDialog *>("machineSetupDialog");
    auto *compactStart = remote->findChild<QPushButton *>("machinePairingStart");
    auto *machinePagesAtCompactWidth = remote->findChild<QStackedWidget *>("machinePages");
    const auto containingScroll = [](QWidget *page) -> QScrollArea * {
        for (auto *widget = page; widget; widget = widget->parentWidget()) {
            if (auto *scroll = qobject_cast<QScrollArea *>(widget))
                return scroll;
        }
        return nullptr;
    };
    const auto compactActionFits = [&](QWidget *action) {
        auto *scroll = containingScroll(action);
        auto *surface = scroll ? scroll->viewport() : compactPairing;
        return action->isVisible() && action->height() >= 48
            && surface->rect().contains(QRect(action->mapTo(surface, QPoint()), action->size()));
    };
    if (!compactPairing || !compactStart || !machinePagesAtCompactWidth
        || !waitUntil([&]() { return compactPairing->isVisible() && compactPairing->width() <= window.width()
            && compactActionFits(compactStart); })) {
        std::fprintf(stderr, "Machine pairing did not fit the compact shell.\n");
        return 390;
    }
    auto *connectHere = button(compactPairing, "Connect this computer instead");
    if (!connectHere)
        return 391;
    connectHere->click();
    auto *compactEndpoint = compactPairing->findChild<QLineEdit *>("machinePairingEndpoint");
    auto *compactRequest = button(compactPairing, "Request pairing");
    auto *connectionScroll = containingScroll(machinePagesAtCompactWidth->currentWidget());
    if (!compactEndpoint || !compactRequest || !connectionScroll)
        return 391;
    compactEndpoint->setText("https://compact.example.com");
    if (!waitUntil([&]() {
        return !connectionScroll->isAncestorOf(compactRequest)
            && compactActionFits(compactRequest) && compactRequest->isEnabled();
    })) {
        std::fprintf(stderr, "Connection setup did not keep its request action reachable.\n");
        return 392;
    }
    capture("-connect-network-compact");
    compactPairing->resize(680, 680);
    if (compactEndpoint->text() != "https://compact.example.com" || !compactRequest->isEnabled())
        return 393;
    compactEndpoint->clear();
    compactPairing->reject();
    window.resize(wideSize);
    if (!waitUntil([&]() { return !compactNavigation->isVisible(); }))
        return 63;
    addEnvironment->click();
    auto *environmentPicker = environments->findChild<QDialog *>("environmentTypePicker");
    if (!environmentPicker || !waitUntil([&]() { return environmentPicker->isVisible(); }))
        return 22;
    const auto tiles = environmentPicker->findChildren<QPushButton *>("environmentTypeTile");
    const auto unexpected = std::find_if(tiles.cbegin(), tiles.cend(), [](const auto *tile) {
        const auto kind = tile->property("environmentKind").toString();
        return kind == "machine" || kind == "access-policy";
    });
    const bool environmentPickerFits = tiles.size() == 3 && unexpected == tiles.cend();
    environmentPicker->reject();
    auto *connectNetwork = environments->findChild<QAction *>("connectNetwork");
    auto *createNetwork = environments->findChild<QAction *>("createNetwork");
    auto *allowEnrollment = environments->findChild<QAction *>("allowNetworkEnrollment");
    if (!environmentPickerFits || !connectNetwork || !createNetwork || !allowEnrollment || !allowEnrollment->isEnabled())
        return 22;
    connectNetwork->trigger();
    auto *networkDialog = remote->findChild<QDialog *>("machineSetupDialog");
    auto *networkEndpoint = remote->findChild<QLineEdit *>("machinePairingEndpoint");
    auto *networkScroll = networkDialog ? networkDialog->findChild<QScrollArea *>("dialogContentScroll") : nullptr;
    auto *submitPairing = networkDialog ? button(networkDialog, "Request pairing") : nullptr;
    if (networkEndpoint)
        networkEndpoint->setText("https://review.example.com");
    if (!networkEndpoint || !networkScroll || !submitPairing || !waitUntil([&]() {
            auto *viewport = networkScroll->viewport();
            const QRect field(networkEndpoint->mapTo(viewport, QPoint()), networkEndpoint->size());

            return networkDialog->isVisible() && networkEndpoint->isVisible() && submitPairing->isEnabled()
                && !networkScroll->verticalScrollBar()->isVisible() && viewport->rect().contains(field);
        })) {
        std::fprintf(stderr, "Expanded network setup did not grow to fit the visible form.\n");
        return 22;
    }
    capture("-connect-network-expanded");
    networkEndpoint->clear();
    networkDialog->reject();
    createNetwork->trigger();
    auto *advancedNetwork = remote->findChild<QPushButton *>("advancedBrokerSetup");
    auto *networkProvider = remote->findChild<QComboBox *>("remoteResolver");
    if (!advancedNetwork || !advancedNetwork->isChecked() || !networkProvider || !networkProvider->isVisible())
        return 22;
    networkDialog->reject();
    allowEnrollment->trigger();
    auto *pairingDialog = remote->findChild<QDialog *>("machineSetupDialog");
    if (!pairingDialog || !pairingDialog->isVisible() || remote->isVisible()
        || !remote->findChild<QPushButton *>("machinePairingStart")->isVisible())
        return 22;
    pairingDialog->reject();
    if (!environments->isVisible() || remote->isVisible())
        return 22;

    // Host the standalone management widget for its legacy controls tests.

    reportPhase("machine inventory and pairing");
    auto *inventory = environments->findChild<QStackedWidget *>(QString(), Qt::FindDirectChildrenOnly);
    if (!inventory)
        return 22;
    inventory->addWidget(remote);
    inventory->setCurrentWidget(remote);
    auto *remoteLockStatus = remote->findChild<QLabel *>("remoteLockStatus");
    if (!remoteLockStatus || !waitUntil([&]() { return remoteLockStatus->text().contains("Remote access is locked."); }))
        return 246;
    QFile securityStatusArgs(directory.filePath("security-status-args"));
    if (!securityStatusArgs.open(QIODevice::ReadOnly)
        || securityStatusArgs.readAll() != "remote\nsecurity-status\n--auth\nnever\n")
        return 247;
    auto *refreshNodes = button(remote, "Refresh");
    if (!refreshNodes || !waitUntil([&]() { return refreshNodes->isEnabled(); })) {
        std::fprintf(stderr, "Machine refresh was unavailable after closing pairing.\n");
        return 248;
    }
    refreshNodes->click();
    QFile nodesAutoArgs(directory.filePath("nodes-auto-args"));
    if (!waitUntil([&]() { return nodesAutoArgs.open(QIODevice::ReadOnly); })) {
        std::fprintf(stderr, "Machine refresh did not invoke the expected CLI command.\n");
        return 248;
    }
    if (nodesAutoArgs.readAll() != "remote\nnodes\n--auth\nauto\n")
        return 249;
    if (!waitUntil([&]() { return button(remote, "Refresh")->isEnabled(); }))
        return 250;
    // All screenshots use isolated fixture data, never a live account or broker.
    if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE"))
        window.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-machines.png");
    remote->findChild<QPushButton *>("machinesDetailsButton")->click();
    auto *machinePages = remote->findChild<QStackedWidget *>("machinePages");
    auto *machineDetails = remote->findChild<QPlainTextEdit *>("machineDetails");
    auto *machines = remote->findChild<QTableWidget *>("managedMachines");
    if (!machinePages || machinePages->currentIndex() != 0 || machineDetails->isVisible()
        || machines->item(1, 1)->text() != "Invitation created"
        || !machines->item(1, 2)->text().startsWith("Not connected yet"))
        return 22;
    auto *machinesCanvasView = remote->findChild<QPushButton *>("machinesCanvasView");
    auto *machinesListView = remote->findChild<QPushButton *>("machinesListView");
    auto *machinesViews = remote->findChild<QStackedWidget *>("machinesViews");
    auto *machineSearch = remote->findChild<QLineEdit *>("machinesSearch");
    auto *machineAccessFilter = remote->findChild<QComboBox *>("machinesAccessFilter");
    auto *selectedMachineAccess = remote->findChild<QLabel *>("machinesSelectedAccess");
    auto *machineListResults = remote->findChild<QLabel *>("machinesListResults");
    if (!machinesCanvasView || !machinesListView || !machinesViews || !machineSearch
        || !machineAccessFilter || !selectedMachineAccess || !machineListResults
        || !machinesCanvasView->isChecked() || machinesViews->currentIndex() != 0)
        return 320;
    machinesListView->click();
    auto *connectionSettings = remote->findChild<QPushButton *>("machinesConnectionSettings");
    if (!connectionSettings || connectionSettings->isChecked()
        || remote->findChild<QLabel *>("remoteConnectionSummary")->isVisible()
        || selectedMachineAccess->isVisible() || button(remote, "Remove machine…")->isVisible())
        return 343;
    capture("-machines-list-default");
    machines->selectRow(0);
    if (machinesViews->currentIndex() != 1 || !machinesListView->isChecked()
        || !selectedMachineAccess->text().contains("mac-mini · Paired")
        || machineListResults->text() != "2 machines"
        || QSettings().value("machines/viewMode").toString() != "list")
        return 321;
    auto *rowSettings = qobject_cast<QPushButton *>(machines->cellWidget(0, 3));
    if (!rowSettings || rowSettings->accessibleName() != "Settings for mac-mini")
        return 344;
    rowSettings->click();
    auto *machineSettingsDialog = remote->findChild<QDialog *>("machineSettingsDialog");
    if (!machineSettingsDialog || !machineSettingsDialog->isVisible()
        || !selectedMachineAccess->isVisible()
        || !selectedMachineAccess->text().contains("mac-mini · Paired")
        || machineSettingsDialog->findChild<QTableWidget *>()
        || button(machineSettingsDialog, "Add machine"))
        return 345;
    if (machineSettingsDialog->height() > 400)
        return 349;
    machines->selectRow(1);
    if (!selectedMachineAccess->text().contains("mac-mini · Paired"))
        return 346;
    if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE"))
        machineSettingsDialog->grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-machine-settings.png");
    machineSettingsDialog->reject();
    machines->selectRow(0);
    {
        RemoteWidget restoredMachines;
        if (!restoredMachines.findChild<QPushButton *>("machinesListView")->isChecked()
            || restoredMachines.findChild<QStackedWidget *>("machinesViews")->currentIndex() != 1)
            return 322;
    }
    machineSearch->setText("STUDIO");
    if (!machines->isRowHidden(0) || machines->isRowHidden(1)
        || button(remote, "Remove access…")->isEnabled())
        return 323;
    machineAccessFilter->setCurrentIndex(1);
    if (!machines->isRowHidden(0) || !machines->isRowHidden(1)
        || !machineListResults->text().contains("No machines match"))
        return 324;
    machineSearch->clear();
    machineAccessFilter->setCurrentIndex(0);
    machines->selectRow(1);
    machinesCanvasView->click();
    auto *machineCanvas = remote->findChild<ResourceCanvas *>();
    if (!machineCanvas || !machineCanvas->focusResource("studio-invite"))
        return 347;
    auto *canvasDetails = remote->findChild<QWidget *>("machinesDetailsPanel");
    app.processEvents();
    if (!selectedMachineAccess->text().contains("studio-invite")
        || !canvasDetails || canvasDetails->findChild<QTableWidget *>()
        || button(canvasDetails, "Add machine"))
        return 348;
    if (canvasDetails->width() > 520 || canvasDetails->height() > 420)
        return 350;
    capture("-machine-canvas-settings");
    window.resize(1800, 1800);
    app.processEvents();
    if (canvasDetails->height() > 420)
        return 351;
    capture("-machine-canvas-settings-tall");
    window.resize(1180, 780);
    machinesListView->click();
    if (machines->currentRow() != 1 || !selectedMachineAccess->text().contains("Invitation created")
        || machinePages->currentIndex() != 0)
        return 325;
    capture("-machines-list");
    QFile removalStaleService(directory.filePath("stale-service"));
    QFile removalServiceFailure(directory.filePath("service-fails"));
    if (!removalStaleService.open(QIODevice::WriteOnly) || !removalServiceFailure.open(QIODevice::WriteOnly))
        return 339;
    removalStaleService.close();
    removalServiceFailure.close();
    connectionSettings->setChecked(true);
    remote->refresh();
    if (!waitUntil([&]() { return button(remote, "Refresh")->isEnabled()
            && button(remote, "Update connection service…")->isVisible(); }))
        return 340;
    machines->clearSelection();
    machines->item(0, 0)->setData(Qt::UserRole, "revoked");
    machines->selectRow(0);
    qobject_cast<QPushButton *>(machines->cellWidget(0, 3))->click();
    auto *removeMachine = button(remote, "Remove machine…");
    if (!removeMachine || !removeMachine->isEnabled() || button(remote, "Remove access…")->isEnabled())
        return 332;
    QTimer::singleShot(0, []() {
        if (auto *dialog = qobject_cast<QMessageBox *>(QApplication::activeModalWidget()))
            dialog->button(QMessageBox::No)->click();
    });
    removeMachine->click();
    if (QFile::exists(directory.filePath("remove-machine-args")))
        return 333;
    QFile removalFailure(directory.filePath("remove-fails"));
    if (!removalFailure.open(QIODevice::WriteOnly))
        return 337;
    removalFailure.close();
    QTimer::singleShot(0, []() {
        if (auto *dialog = qobject_cast<QMessageBox *>(QApplication::activeModalWidget()))
            dialog->button(QMessageBox::Yes)->click();
    });
    removeMachine->click();
    if (!waitUntil([&]() { return removeMachine->isEnabled(); }) || machines->rowCount() != 2)
        return 338;
    if (!remote->findChild<QLabel *>("machineSettingsError")->isVisible()
        || !machineDetails->toPlainText().contains("Service fixture failed")
        || QFile::exists(directory.filePath("remove-machine-args")))
        return 341;
    removalServiceFailure.remove();
    QTimer::singleShot(0, []() {
        if (auto *dialog = qobject_cast<QMessageBox *>(QApplication::activeModalWidget()))
            dialog->button(QMessageBox::Yes)->click();
    });
    removeMachine->click();
    if (!waitUntil([&]() { return removeMachine->isEnabled()
            && machineDetails->toPlainText().contains("Fixture removal failed"); }) || machines->rowCount() != 2)
        return 342;
    removalFailure.remove();
    QTimer::singleShot(0, []() {
        if (auto *dialog = qobject_cast<QMessageBox *>(QApplication::activeModalWidget()))
            dialog->button(QMessageBox::Yes)->click();
    });
    removeMachine->click();
    if (!waitUntil([&]() { return button(remote, "Refresh")->isEnabled() && machines->rowCount() == 1; })) {
        std::fprintf(stderr, "Removal failed: rows=%d, enabled=%d, output=%s\n", machines->rowCount(),
            removeMachine->isEnabled(), qPrintable(machineDetails->toPlainText()));
        std::fprintf(stderr, "Removal marker=%d, args=%d, selected=%d\n",
            QFile::exists(directory.filePath("machine-removed")),
            QFile::exists(directory.filePath("remove-machine-args")), machines->currentRow());
        return 334;
    }
    QFile removalArgs(directory.filePath("remove-machine-args"));
    if (!removalArgs.open(QIODevice::ReadOnly)
        || !removalArgs.readAll().startsWith("remote\nremove\n--id\nmac-mini\n"))
        return 335;
    QFile::remove(directory.filePath("machine-removed"));
    button(remote, "Refresh")->click();
    if (!waitUntil([&]() { return button(remote, "Refresh")->isEnabled() && machines->rowCount() == 2; }))
        return 336;
    QFile::remove(directory.filePath("service-calls"));
    if (machineDetails->isVisible())
        button(remote, "Hide details")->click();
    connectionSettings->setChecked(false);
    window.resize(2100, 1800);
    app.processEvents();
    auto *machineOverview = remote->findChild<QWidget *>("machinesOverview");
    if (machineOverview->width() < 1700)
        return 328;
    capture("-machines-list-wide");
    QFile nodesFailure(directory.filePath("nodes-fail"));
    if (!nodesFailure.open(QIODevice::WriteOnly))
        return 329;
    nodesFailure.close();
    button(remote, "Refresh")->click();
    if (!waitUntil([&]() { return button(remote, "Refresh")->isEnabled()
            && machineListResults->text().contains("inventory is unavailable"); })
        || machines->isVisible() || selectedMachineAccess->isVisible()
        || button(remote, "Remove access…")->isVisible())
        return 330;
    capture("-machines-list-unavailable-wide");
    nodesFailure.remove();
    button(remote, "Refresh")->click();
    if (!waitUntil([&]() { return button(remote, "Refresh")->isEnabled() && machines->rowCount() == 2; }))
        return 331;
    machinesCanvasView->click();
    window.resize(1800, 1800);
    capture("-machines-tall");
    if (!remote->findChild<QWidget *>("machinesDetailsPanel")->isVisible())
        return 23;
    window.resize(1180, 780);
    auto *summary = remote->findChild<QLabel *>("remoteConnectionSummary");
    if (!summary || !summary->text().contains("example.tunnel")
        || !summary->text().contains("1.2.0") || !summary->text().contains("https://remote.example.com"))
        return 33;
    remote->findChild<QPushButton *>("remoteSetupNavigation")->click();
    auto *resolver = remote->findChild<QComboBox *>("remoteResolver");
    auto *hostname = remote->findChild<QLineEdit *>("remoteHostname");
    auto *setupHint = remote->findChild<QLabel *>("remoteSetupHint");
    auto *hostedSetup = remote->findChild<QPushButton *>("hostedBrokerSetup");
    auto *advancedSetup = remote->findChild<QPushButton *>("advancedBrokerSetup");
    auto *registerKey = remote->findChild<QPushButton *>("registerPairingKey");
    auto *connectComputer = button(remote, "Connect to a network…");
    const auto setupLabels = machinePages->currentWidget()->findChildren<QLabel *>();
    const bool cloudOptionVisible = std::any_of(setupLabels.cbegin(), setupLabels.cend(), [](const auto *label) {
        return label->isVisible() && label->text() == QStringLiteral("Dockpipe Cloud networks are planned.");
    });
    if (!resolver || !hostname || !setupHint || !hostedSetup || !advancedSetup || !registerKey
        || !connectComputer || !connectComputer->isVisible() || !hostedSetup->isVisible()
        || !advancedSetup->isVisible() || resolver->isVisible() || registerKey->isVisible()
        || !cloudOptionVisible)
        return 615;
    capture("-setup-default");

    connectComputer->click();
    auto *backToSetup = button(remote, "← Network settings");
    if (machinePages->currentIndex() != 2 || !backToSetup || !backToSetup->isVisible())
        return 616;
    backToSetup->click();
    if (machinePages->currentIndex() != 3 || resolver->isVisible())
        return 617;

    const auto opensProviderSetup = [&](QPushButton *action, const QByteArray &expected) {
        if (!action || !action->isEnabled() || !action->isVisible())
            return false;

        auto *scroll = containingScroll(machinePages->currentWidget());
        if (!scroll)
            return false;

        app.processEvents();
        const QRect actionBounds(action->mapTo(scroll->viewport(), QPoint()), action->size());
        if (!scroll->viewport()->rect().contains(actionBounds))
            return false;

        QFile::remove(terminalArgs);
        QTimer::singleShot(0, &window, []() {
            auto *confirmation = qobject_cast<QMessageBox *>(QApplication::activeModalWidget());
            if (confirmation)
                confirmation->button(QMessageBox::Yes)->click();
        });
        action->click();
        return waitUntil([&]() {
            QFile launch(terminalArgs);
            return launch.open(QIODevice::ReadOnly) && launch.readAll().endsWith(expected);
        });
    };
    const QByteArray setupWorkdir = "--workdir\n" + directory.path().toUtf8() + "\n";

    advancedSetup->click();
    if (resolver->count() != 1 || resolver->currentData().toString() != "example.tunnel"
        || !hostname->isVisible() || !registerKey->isVisible()) {
        std::fprintf(stderr, "Provider setup: count=%d, hostnameVisible=%d, page=%d\n",
                     resolver->count(), hostname->isVisible(), machinePages->currentIndex());
        return 34;
    }
    capture("-setup-local");
    if (!opensProviderSetup(button(remote, "Create a network…"),
            "remote\nsetup\n--resolver\nexample.tunnel\n--hostname\nremote.example.com\n" + setupWorkdir))
        return 621;

    const QString savedMachineHostname = hostname->text();
    hostname->setText("draft.example.com");
    machinesListView->click();
    if (machinePages->currentIndex() != 3 || hostname->text() != "draft.example.com"
        || !hostname->isVisible())
        return 326;
    window.resize(760, 680);
    capture("-machines-list-setup-narrow");
    machinesCanvasView->click();
    if (machinePages->currentIndex() != 3 || hostname->text() != "draft.example.com")
        return 327;
    hostname->setText(savedMachineHostname);
    window.resize(1180, 780);
    hostedSetup->click();
    if (resolver->count() != 1 || resolver->currentData().toString() != "example.hosted"
        || hostname->isVisible() || registerKey->isVisible() || advancedSetup->isChecked()
        || !button(remote, "Sign in and connect…")->isEnabled()
        || !setupHint->text().contains("Your provider runs the connection service")
        || !summary->text().contains("example.tunnel"))
        return 35;
    capture("-setup-hosted");
    if (!opensProviderSetup(button(remote, "Sign in and connect…"),
            "remote\nsetup\n--resolver\nexample.hosted\n" + setupWorkdir))
        return 622;

    advancedSetup->click();
    if (!hostname->isVisible() || !setupHint->text().contains("This computer manages connections"))
        return 36;
    if (hostname->text() != QStringLiteral("remote.example.com"))
        return 37;
    QFile legacy(directory.filePath(QStringLiteral("legacy-connection")));
    if (!legacy.open(QIODevice::WriteOnly))
        return 38;
    legacy.close();
    hostname->setText(QStringLiteral("edited.example.com"));
    remote->refresh();
    if (!waitUntil([&]() { return summary->text().contains("https://remote.example.com")
            && !summary->text().contains("example.tunnel"); })
        || hostname->text() != "edited.example.com")
        return 39;
    hostedSetup->click();
    remote->setResolvers({});
    auto *installProvider = remote->findChild<QPushButton *>("installRemoteProvider");
    auto *setupAction = button(remote, "Sign in and connect…");
    if (!installProvider || !setupAction || !waitUntil([&]() { return installProvider->isEnabled(); })
        || installProvider->text() != "Install provider…" || setupAction->isEnabled())
        return 40;
    capture("-setup-missing-provider");
    bool providerInstalled = false;
    QTimer::singleShot(0, &window, [&]() {
        auto *dialog = window.findChild<PackageManagerDialog *>();
        if (!dialog)
            return;
        auto *install = dialog->findChild<QPushButton *>("installPackage");
        if (!install || !waitUntil([&]() { return install->isEnabled(); })) {
            dialog->reject();
            return;
        }
        QObject::connect(dialog, &PackageManagerDialog::packageInstalled, &window, [&](const QString &name) {
            providerInstalled = name == QStringLiteral("example.hosted");
        });
        if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE"))
            dialog->grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-provider-marketplace.png");
        install->click();
    });
    installProvider->click();
    if (!waitUntil([&]() {
            return providerInstalled && resolver->currentData().toString() == "example.hosted"
                && !qobject_cast<PackageManagerDialog *>(QApplication::activeModalWidget());
        }) || hostname->isVisible() || machinePages->currentIndex() != 3)
        return 41;
    legacy.remove();
    for (auto *back : remote->findChildren<QPushButton *>()) {
        if (back->text() == "← Machines" && back->isVisible()) {
            back->click();
            break;
        }
    }
    button(remote, "Add machine")->click();
    auto *requests = remote->findChild<QTableWidget *>("pairingRequests");
    auto *pairingSteps = remote->findChild<QStackedWidget *>("machinePairingSteps");
    auto *pairingStart = remote->findChild<QPushButton *>("machinePairingStart");
    auto *pairingReview = remote->findChild<QPushButton *>("machinePairingReview");
    if (!pairingSteps || pairingSteps->currentIndex() != 0 || requests->isVisible()
        || !pairingStart || pairingStart->text() != "Start pairing")
        return 352;
    if (!waitUntil([&]() { return pairingStart->isEnabled(); }))
        return 358;
    const auto pairingActionVisible = [&](QWidget *action) {
        auto *scroll = containingScroll(machinePages->currentWidget());
        if (!scroll)
            return false;
        const QRect actionBounds(action->mapTo(scroll->viewport(), QPoint()), action->size());
        return scroll->viewport()->rect().contains(actionBounds);
    };
    app.processEvents();
    if (!pairingActionVisible(pairingStart))
        return 363;
    capture("-add-machine-prepare");
    QFile pairingFailure(directory.filePath("pairing-open-fails"));
    if (!pairingFailure.open(QIODevice::WriteOnly))
        return 359;
    pairingFailure.close();
    pairingStart->click();
    if (!waitUntil([&]() { return pairingStart->isEnabled()
            && machineDetails->toPlainText().contains("Fixture pairing failed"); })
        || pairingSteps->currentIndex() != 0)
        return 360;
    pairingFailure.remove();
    pairingStart->click();
    if (!waitUntil([&]() { return pairingSteps->currentIndex() == 1 && pairingReview->isEnabled(); })
        || requests->isVisible()) {
        std::fprintf(stderr, "Pairing stage=%d, review enabled=%d, requests visible=%d, page=%d, output=%s\n",
            pairingSteps->currentIndex(), pairingReview->isEnabled(), requests->isVisible(),
            machinePages->currentIndex(), qPrintable(machineDetails->toPlainText()));
        return 353;
    }
    remote->findChild<QPushButton *>("machinePairingCopyAddress")->click();
    if (QApplication::clipboard()->text() != "https://remote.example.com")
        return 354;
    capture("-add-machine-connect");
    if (!pairingActionVisible(pairingReview))
        return 364;
    pairingReview->click();
    if (pairingSteps->currentIndex() != 2 || !requests->isVisible())
        return 355;
    if (!waitUntil([&]() { return requests->rowCount() == 1 && button(remote, "Check for requests")->isEnabled(); }))
        return 24;
    if (button(remote, "Approve with security key")->isEnabled())
        return 25;
    requests->selectRow(0);
    if (!button(remote, "Approve with security key")->isEnabled())
        return 26;
    capture("-add-machine");
    if (!pairingActionVisible(button(remote, "Approve with security key")))
        return 365;
    const auto approvePairing = [&]() {
        QTimer::singleShot(0, []() {
            if (auto *confirmation = qobject_cast<QMessageBox *>(QApplication::activeModalWidget()))
                confirmation->button(QMessageBox::Yes)->click();
        });
        button(remote, "Approve with security key")->click();
    };
    QFile pairingKeyMissing(directory.filePath("pairing-key-missing"));
    if (!pairingKeyMissing.open(QIODevice::WriteOnly))
        return 612;
    pairingKeyMissing.close();
    auto *pairingKeyError = remote->findChild<QLabel *>("machinePairingKeyError");
    if (!pairingKeyError || !pairingKeyError->isHidden())
        return 613;
    approvePairing();
    if (!waitUntil([&]() { return pairingKeyError->isVisible()
            && button(remote, "Approve with security key")->isEnabled(); })
        || pairingSteps->currentIndex() != 2
        || !pairingKeyError->text().contains("Plug in your registered key"))
        return 614;
    pairingKeyMissing.remove();
    approvePairing();
    if (!waitUntil([&]() { return pairingSteps->currentIndex() == 3 && button(remote, "Check for requests")->isEnabled(); }))
        return 361;
    QFile approveArguments(directory.filePath("approve-args"));
    if (!approveArguments.open(QIODevice::ReadOnly)
        || !approveArguments.readAll().contains("--interaction\ngui\n"))
        return 362;
    capture("-add-machine-complete");
    button(remote, "Done")->click();
    QFile noConnection(directory.filePath("no-remote-connection"));
    if (!noConnection.open(QIODevice::WriteOnly))
        return 618;
    noConnection.close();
    remote->refresh();
    if (!waitUntil([&]() { return summary->text().startsWith("Set up remote access"); }))
        return 619;

    button(remote, "Add machine")->click();
    if (machinePages->currentIndex() != 3 || !connectComputer->isVisible() || resolver->isVisible())
        return 620;
    connectComputer->click();
    noConnection.remove();
    auto *connectionRecovery = remote->findChild<QPushButton *>("machineConnectionRecovery");
    auto *enableTerminal = remote->findChild<QPushButton *>("machineConnectionEnableTerminal");
    if (!connectionRecovery || !enableTerminal || connectionRecovery->isChecked()
        || enableTerminal->isVisible() || button(remote, "Start receiving work")->isVisible())
        return 356;
    connectionRecovery->click();
    if (!enableTerminal->isVisible() || !button(remote, "Start receiving work")->isVisible())
        return 357;
    if (button(remote, "Request pairing")->isEnabled())
        return 27;
    auto *pairingEndpoint = remote->findChild<QLineEdit *>("machinePairingEndpoint");
    auto *pairingEndpointError = remote->findChild<QLabel *>("machinePairingEndpointError");
    if (!pairingEndpoint || !pairingEndpointError || !pairingEndpointError->isHidden())
        return 610;

    if (remote->findChild<QCheckBox *>("machinePairingAllowWorkflows") ||
        remote->findChild<QCheckBox *>("machinePairingAllowTerminal"))
        return 612;

    const QString approvedPath = directory.filePath("pair-approved");
    QFile clientApproved(approvedPath);
    if (!clientApproved.open(QIODevice::WriteOnly))
        return 621;
    clientApproved.close();
    pairingEndpoint->setText("https://broker.example.com");
    auto *pairWithoutSharing = button(remote, "Request pairing");
    if (!waitUntil([&]() { return pairWithoutSharing->isEnabled(); }))
        return 622;
    pairWithoutSharing->click();
    if (!waitUntil([&]() {
            for (const auto *label : remote->findChildren<QLabel *>()) {
                if (label->text().startsWith("Connected to the network."))
                    return true;
            }
            return false;
        }))
        return 623;
    QFile clientArgs(directory.filePath("pair-args"));
    if (!clientArgs.open(QIODevice::ReadOnly) || clientArgs.readAll().contains("--allow-delivery")
        || QFile::exists(directory.filePath("service-calls")) || !clientApproved.remove())
        return 624;

    auto *pair = button(remote, "Request pairing");
    pairingEndpoint->setText("htttps://broker.example.com");
    if (pair->isEnabled() || pairingEndpointError->isHidden()
        || !pairingEndpointError->text().contains("https://")
        || pairingEndpoint->accessibleDescription() != pairingEndpointError->text())
        return 611;

    pairingEndpoint->setText("https://broker.example.com");
    auto *cancel = button(remote, "Cancel current operation");
    if (!waitUntil([&]() { return pair->isEnabled(); }) || !pairingEndpointError->isHidden()
        || !pairingEndpoint->accessibleDescription().isEmpty())
        return 12;
    pair->click();
    auto *code = remote->findChild<QLabel *>("pairingCode");
    if (!waitUntil([&]() { return code->text() == "ABCD-1234-5678" && cancel->isEnabled(); }))
        return 4;
    if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE"))
        window.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-pairing.png");
    cancel->click();
    if (!waitUntil([&]() { return pair->isEnabled() && !cancel->isEnabled(); })) {
        std::fprintf(stderr, "Cancellation left pairing controls busy\n");
        return 5;
    }
    if (QFile::exists(directory.filePath("service-calls")) || QFile::exists(directory.filePath("feature-config-args")))
        return 49;
    const auto hasRemoteStatus = [&](const QString &text) {
        for (auto *label : remote->findChildren<QLabel *>()) {
            if (label->text().startsWith(text))
                return true;
        }
        return false;
    };
    QFile approved(directory.filePath("pair-approved"));
    if (!approved.open(QIODevice::WriteOnly))
        return 50;
    approved.close();
    pair->click();
    if (!waitUntil([&]() { return hasRemoteStatus("Connected to the network."); })
        || QFile::exists(directory.filePath("service-calls")))
        return 51;
    QFile pairCalls(directory.filePath("pair-calls"));
    if (!pairCalls.open(QIODevice::ReadOnly))
        return 55;
    const auto completedPairCalls = pairCalls.readAll();
    pairCalls.close();
    button(remote, "Start receiving work")->click();
    if (!waitUntil([&]() { return hasRemoteStatus("Work service startup requested."); })
        || !pairCalls.open(QIODevice::ReadOnly) || pairCalls.readAll() != completedPairCalls)
        return 56;
    navigation->setCurrentRow(2);
    target->setCurrentIndex(target->findData("mac-mini"));
    QApplication::processEvents();
    if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE"))
        window.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-workflows.png");

    reportPhase("remote run and activity");
    const QByteArray originalDockpipeBin = qgetenv("DOCKPIPE_BIN");
    const QByteArray originalPath = qgetenv("PATH");
    const QString projectBinaryDirectory = directory.filePath("src/bin");
    const QString trustedBinaryDirectory = directory.filePath("trusted-host-bin");
    if (!QDir().mkpath(projectBinaryDirectory) || !QDir().mkpath(trustedBinaryDirectory))
        return 237;
    QFile trustedCli(trustedBinaryDirectory + "/dockpipe");
    QFile sourceCli(cli);
    if (!sourceCli.open(QIODevice::ReadOnly) || !trustedCli.open(QIODevice::WriteOnly)
        || trustedCli.write(sourceCli.readAll()) <= 0)
        return 238;
    trustedCli.close();
    trustedCli.setPermissions(QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
    QFile operatorCli(directory.filePath("operator-dockpipe"));
    if (!sourceCli.seek(0) || !operatorCli.open(QIODevice::WriteOnly)
        || operatorCli.write(sourceCli.readAll()) <= 0)
        return 239;
    operatorCli.close();
    operatorCli.setPermissions(QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
    QFile projectCli(directory.filePath("src/bin/dockpipe"));
    if (!projectCli.open(QIODevice::WriteOnly))
        return 240;
    projectCli.write("#!/bin/sh\nif [ \"$1\" = remote ]; then printf '%s\\n' \"$@\" >> \"$DOCKPIPE_TEST_ROOT/project-cli-invoked\"; fi\n"
                     "exec \"$DOCKPIPE_TEST_ROOT/operator-dockpipe\" \"$@\"\n");
    projectCli.close();
    projectCli.setPermissions(QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
    qputenv("PATH", trustedBinaryDirectory.toUtf8() + ":" + originalPath);
    qunsetenv("DOCKPIPE_BIN");

    Context context = Context::createNew();
    context.label = "Build project";
    context.workdir = directory.path();
    context.workflowFile = directory.filePath("work/config.yml");
    RemoteRunDialog dialog(context, "mac-mini");
    dialog.setCapturedTarget(capturedTarget, "project");
    int confirmedSubmissions = 0;
    QString confirmedJob;
    QString confirmedTitle;
    QObject::connect(&dialog, &RemoteRunDialog::remoteJobSubmitted, &window,
                     [&](const QString &jobId, const QString &title) {
        ++confirmedSubmissions;
        confirmedJob = jobId;
        confirmedTitle = title;
    });
    dialog.show();
    auto *send = button(&dialog, "Run on mac-mini");
    if (!send || send->isEnabled())
        return 6;
    button(&dialog, "Preview files")->click();
    if (!waitUntil([&]() { return send->isEnabled(); }))
        return 7;
    if (confirmedSubmissions != 0)
        return 428;
    auto editors = dialog.findChildren<QPlainTextEdit *>();
    for (auto *editor : editors) {
        if (!editor->isReadOnly()) {
            editor->setPlainText("extra-source");
            break;
        }
    }
    if (send->isEnabled()) {
        std::fprintf(stderr, "Editing source selection did not invalidate preview\n");
        return 8;
    }
    button(&dialog, "Preview files")->click();
    if (!waitUntil([&]() { return send->isEnabled(); }))
        return 9;
    send->click();
    if (!waitUntil([&]() { return dialog.result() == QDialog::Accepted; }))
        return 10;
    if (confirmedSubmissions != 1 || confirmedJob.isEmpty() || confirmedTitle != context.label)
        return 429;
    QFile submitted(directory.filePath("submit-args"));
    if (!submitted.open(QIODevice::ReadOnly))
        return 11;
    const QByteArray submittedArguments = submitted.readAll();
    if (!submittedArguments.contains("--expected-digest\nabc123\n")
        || !submittedArguments.contains("--expected-fingerprint\n" + QByteArray(64, 'a') + "\n")
        || !submittedArguments.contains("--expected-generation\n" + QByteArray(64, 'b') + "\n")
        || !submittedArguments.contains("--expected-root\nproject\n")
        || !submittedArguments.endsWith("--auth\nauto\n"))
        return 11;
    if (QFile::exists(directory.filePath("project-cli-invoked")))
        return 241;
    navigation->setCurrentRow(5);
    auto *executionTabs = window.findChild<QTabWidget *>("executionTabs");
    if (!executionTabs || !executionTabs->isVisible() || executionTabs->count() != 1
        || executionTabs->findChild<ActivityWidget *>()
        || executionTabs->findChild<QComboBox *>("executionMode")->currentIndex() != 1)
        return 42;
    navigation->setCurrentRow(2);
    window.findChild<QPushButton *>("workflowRunLogsButton")->click();
    auto *runLogs = window.findChild<QDialog *>("workflowRunLogs");
    auto *activity = runLogs ? runLogs->findChild<ActivityWidget *>() : nullptr;
    if (!activity || !runLogs->isVisible())
        return 127;
    if (!activity->isVisible() || !button(activity, "Open logs")->isVisible()
        || !button(activity, "Stop selected run")->isVisible())
        return 128;
    auto *emptyRuns = activity->findChild<QWidget *>("localRunsEmpty");
    auto *localRuns = activity->findChild<QTableWidget *>("localActivityRuns");
    if (!emptyRuns || !emptyRuns->isVisible() || localRuns->isVisible()
        || button(activity, "Open logs")->isEnabled() || button(activity, "Stop selected run")->isEnabled())
        return 134;
    capture("-execution-local-runs");
    const QSize normalSize = window.size();
    window.resize(1910, 1040);
    capture("-execution-local-wide");
    window.resize(normalSize);
    button(activity, "Browse workflows")->click();
    if (navigation->currentRow() != 2)
        return 135;
    navigation->setCurrentRow(2);
    window.findChild<QPushButton *>("workflowRunLogsButton")->click();
    activity->showRemoteJobs();
    auto *download = button(activity, "Download results");
    auto *jobTable = activity->findChild<QTableWidget *>("remoteJobs");
    if (!waitUntil([&]() { return jobTable->rowCount() == 1 && button(activity, "Refresh jobs")->isEnabled(); }))
        return 43;
    if (download->isEnabled() || activity->findChild<QPlainTextEdit *>("detailConsole")->isVisible())
        return 136;
    if (!download->isVisible())
        return 129;
    if (!jobTable || jobTable->rowCount() != 1)
        return 130;
    jobTable->selectRow(0);
    if (!download->isEnabled())
        return 137;
    button(activity, "Cancel selected job")->click();
    if (!waitUntil([&]() { return download->isEnabled(); }))
        return 131;
    QFile cancelJobArgs(directory.filePath("cancel-job-args"));
    if (!cancelJobArgs.open(QIODevice::ReadOnly)
        || cancelJobArgs.readAll() != "remote\ncancel\n--id\nbuild-1\n--auth\nauto\n")
        return 132;
    QFile jobsArgs(directory.filePath("jobs-args"));
    if (!jobsArgs.open(QIODevice::ReadOnly) || jobsArgs.readAll() != "remote\njobs\n--auth\nnever\n")
        return 243;
    QFile nodesArgs(directory.filePath("nodes-args"));
    if (!nodesArgs.open(QIODevice::ReadOnly) || nodesArgs.readAll() != "remote\nnodes\n--auth\nnever\n")
        return 244;
    capture("-execution-remote-jobs");
    QFile jobsFailure(directory.filePath("jobs-fail"));
    if (!jobsFailure.open(QIODevice::WriteOnly))
        return 139;
    jobsFailure.close();
    activity->refreshRemote();
    auto *diagnostics = activity->findChild<QPlainTextEdit *>("detailConsole");
    if (!waitUntil([&]() { return diagnostics->isVisible()
        && diagnostics->toPlainText().contains("Could not reach fixture broker"); })
        || download->isEnabled() || button(activity, "Cancel selected job")->isEnabled())
        return 140;
    jobsFailure.remove();
    activity->refreshRemote();
    if (!waitUntil([&]() { return download->isEnabled(); }) || diagnostics->isVisible())
        return 141;
    if (QFile::exists(directory.filePath("project-cli-invoked")))
        return 242;
    navigation->setCurrentRow(5);
    if (activity->isVisible() || !executionTabs->widget(0)->isVisible())
        return 133;
    QFile jobsCalls(directory.filePath("jobs-calls"));
    if (!jobsCalls.open(QIODevice::ReadOnly))
        return 44;
    const QByteArray operatorCalls = jobsCalls.readAll();
    jobsCalls.close();
    reportPhase("service repair");
    QFile workerConnection(directory.filePath("worker-connection"));
    if (!workerConnection.open(QIODevice::WriteOnly))
        return 45;
    workerConnection.close();
    activity->refreshRemote();
    if (!waitUntil([&]() {
        for (auto *label : activity->findChildren<QLabel *>()) {
            if (label->text().contains("paired to receive workflows"))
                return true;
        }
        return false;
    }))
        return 46;
    if (download->isEnabled() || button(activity, "Cancel selected job")->isEnabled()
        || !jobsCalls.open(QIODevice::ReadOnly) || jobsCalls.readAll() != operatorCalls)
        return 47;
    if (QFile::exists(directory.filePath("project-cli-invoked")))
        return 243;
    for (auto *table : activity->findChildren<QTableWidget *>()) {
        if (table->rowCount() != 0)
            return 48;
    }
    if (!originalDockpipeBin.isEmpty())
        qputenv("DOCKPIPE_BIN", originalDockpipeBin);
    qputenv("PATH", originalPath);
    QFile::remove(directory.filePath("src/bin/dockpipe"));
    QFile staleService(directory.filePath("stale-service"));
    if (!staleService.open(QIODevice::WriteOnly))
        return 57;
    staleService.close();
    navigation->setCurrentRow(3);
    machinesListView->click();
    button(remote, "← Machines")->click();
    connectionSettings->setChecked(true);

    // Navigation can leave a machine request in flight. The widget only
    // accepts a refresh once that request releases the Refresh control.
    if (!waitUntil([&]() { return refreshNodes->isEnabled(); })) {
        std::fprintf(stderr, "Machine refresh was unavailable before checking the stale connection service.\n");
        return 58;
    }
    remote->refresh();

    auto *repair = button(remote, "Update connection service…");
    auto *serviceHint = remote->findChild<QLabel *>("brokerServiceHint");
    if (!repair || !serviceHint
        || !waitUntil([&]() { return repair->isVisible() && repair->isEnabled() && serviceHint->isVisible(); })) {
        std::fprintf(stderr, "A stale connection service did not show the repair action and service hint.\n");
        return 58;
    }

    QFile dualService(directory.filePath("dual-service"));
    if (!dualService.open(QIODevice::WriteOnly))
        return 447;
    dualService.close();
    remote->refresh();
    auto *workRepair = button(remote, "Update work service…");
    auto *workHint = remote->findChild<QLabel *>("workerServiceHint");
    if (!waitUntil([&]() {
            return repair->isEnabled() && workRepair && workRepair->isVisible() && workHint && workHint->isVisible();
        })
        || serviceHint->text() == workHint->text()
        || !summary->text().contains("manages connections.")
        || !summary->text().contains("receives work as mac-mini")
        || !summary->text().contains("https://manager.example.com"))
        return 448;
    if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE")) {
        auto *card = remote->findChild<QWidget *>("machinesConnectionCard");
        if (card)
            card->grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-dual-service-update.png");
    }

    const auto answerConfirmation = [](QMessageBox::StandardButton answer) {
        QTimer::singleShot(0, [answer]() {
            for (auto *widget : QApplication::topLevelWidgets()) {
                if (auto *dialog = qobject_cast<QMessageBox *>(widget))
                    dialog->button(answer)->click();
            }
        });
    };

    auto *removeWorker = button(remote, "Remove worker service…");
    auto *removeBroker = button(remote, "Remove broker service…");
    QFile removalCalls(directory.filePath("service-calls"));
    if (!removeWorker || !removeWorker->isVisible() || !removeBroker || !removeBroker->isVisible()
        || !removalCalls.open(QIODevice::ReadOnly))
        return 650;

    const QByteArray beforeRemoval = removalCalls.readAll();
    removalCalls.close();
    answerConfirmation(QMessageBox::No);
    removeWorker->click();
    if (!removalCalls.open(QIODevice::ReadOnly) || removalCalls.readAll() != beforeRemoval)
        return 651;
    removalCalls.close();

    answerConfirmation(QMessageBox::Yes);
    removeWorker->click();
    if (!waitUntil([&] {
            return removeWorker->isHidden() && removeBroker->isVisible() && removeBroker->isEnabled()
                && workRepair->isVisible() && workRepair->text() == "Install worker service…";
        })
        || !workHint->text().contains("settings saved") || summary->text().contains("receives work")
        || !summary->text().contains("manages connections.")
        || !removalCalls.open(QIODevice::ReadOnly)
        || removalCalls.readAll().mid(beforeRemoval.size()) != "remote\nservice\n--role\nworker\n--uninstall\n--auth\nauto\n"
        || !QFile::remove(directory.filePath("worker-removed")))
        return 652;

    removalCalls.close();
    answerConfirmation(QMessageBox::Yes);
    removeBroker->click();
    if (!waitUntil([&] {
            return removeBroker->isHidden() && removeWorker->isVisible() && removeWorker->isEnabled()
                && repair->isVisible() && repair->text() == "Install broker service…";
        })
        || summary->text().contains("manages connections.")
        || summary->text().contains("https://remote.example.com")
        || !summary->text().contains("https://manager.example.com")
        || !removalCalls.open(QIODevice::ReadOnly)
        || !removalCalls.readAll().endsWith("remote\nservice\n--role\nbroker\n--uninstall\n--auth\nauto\n")
        || !QFile::remove(directory.filePath("broker-removed")))
        return 653;
    removalCalls.close();

    QFile registrations(directory.filePath("multiple-registrations"));
    if (!registrations.open(QIODevice::WriteOnly))
        return 654;
    registrations.close();
    remote->refresh();

    const auto registrationButton = [this](const QString &name) -> QPushButton * {
        for (auto *candidate : remote->findChildren<QPushButton *>(name)) {
            if (candidate->isVisible() && candidate->isEnabled())
                return candidate;
        }
        return nullptr;
    };
    if (!waitUntil([&] { return registrationButton("enableRegistration") && registrationButton("removeRegistration"); })
        || !removeWorker->isHidden() || !removeBroker->isHidden() || !workRepair->isHidden()
        || summary->text().contains("receives work"))
        return 655;

    QStringList descriptions;
    for (auto *label : remote->findChildren<QLabel *>("serviceRegistration")) {
        if (label->isVisible())
            descriptions.append(label->text());
    }
    if (descriptions.size() != 2 || !descriptions.first().contains("Worker · disabled · update-required")
        || !descriptions.first().contains("/fixture/worker data") || !descriptions.first().contains("https://work.example.com")
        || !descriptions.last().contains("Broker · crash-loop · current") || !descriptions.last().contains("Repeated exits"))
        return 656;

    if (!waitUntil([&] { return registrationButton("recoverBrokerTunnel") != nullptr; }))
        return 659;

    auto *health = remote->findChild<QLabel *>("brokerTunnelHealth");
    if (!health || !health->text().contains("Tunnel connector: running")
        || !health->text().contains("Signed public check: failed")
        || !health->text().contains("Warning") || !health->text().contains("Public check timed out")
        || !health->text().contains("Live workers: 2") || !health->text().contains("2026-03-01T08:00:00Z"))
        return 660;

    for (const auto answer : {QMessageBox::No, QMessageBox::Yes}) {
        auto *recover = registrationButton("recoverBrokerTunnel");
        if (!recover)
            return 661;
        recover->click();

        QMessageBox *confirmation = nullptr;
        if (!waitUntil([&] {
                for (auto *dialog : remote->findChildren<QMessageBox *>("brokerTunnelRecoveryConfirmation")) {
                    if (dialog->isVisible()) {
                        confirmation = dialog;
                        return true;
                    }
                }
                return false;
            })
            || confirmation->defaultButton() != confirmation->button(QMessageBox::No)
            || !confirmation->text().contains("/fixture/old")
            || !confirmation->text().contains("Reconnect the fixture tunnel")
            || registrationButton("removeRegistration"))
            return 662;

        confirmation->button(answer)->click();
        if (!waitUntil([&] { return registrationButton("removeRegistration") != nullptr; }))
            return 663;
    }

    QFile tunnelCalls(directory.filePath("tunnel-calls"));
    if (!health->text().contains("Signed public check: verified") || !health->text().contains("Live workers: 3")
        || health->text().contains("Warning") || registrationButton("recoverBrokerTunnel")
        || !tunnelCalls.open(QIODevice::ReadOnly)
        || tunnelCalls.readAll() != "remote tunnel-health --state /fixture/old --auth never\n"
                                    "remote tunnel-recover --state /fixture/old --dry-run --auth auto\n"
                                    "remote tunnel-recover --state /fixture/old --dry-run --auth auto\n"
                                    "remote tunnel-recover --state /fixture/old --approve second --auth auto\n"
                                    "remote tunnel-health --state /fixture/old --auth never\n")
        return 664;

    answerConfirmation(QMessageBox::Yes);
    registrationButton("enableRegistration")->click();
    if (!waitUntil([&] { return registrationButton("removeRegistration") != nullptr; })
        || !removalCalls.open(QIODevice::ReadOnly)
        || !removalCalls.readAll().endsWith("remote\nservice\n--role\nworker\n--state\n/fixture/worker data\n"
                                            "--registration\nfixture.worker\n--manager\nlaunchd\n--enable\n--auth\nauto\n"))
        return 657;
    removalCalls.close();

    QFile cleanupFailure(directory.filePath("fail-removal-cleanup"));
    if (!cleanupFailure.open(QIODevice::WriteOnly))
        return 665;
    cleanupFailure.close();
    const int beforeCleanup = startupNotifications->pendingActionCount();
    answerConfirmation(QMessageBox::Yes);
    registrationButton("removeRegistration")->click();
    if (!waitUntil([&] {
            return refreshNodes->isEnabled() && remote->findChildren<QLabel *>("serviceRegistration").isEmpty();
        })
        || startupNotifications->pendingActionCount() != beforeCleanup + 1
        || !cleanupFailure.remove() || !QFile::remove(directory.filePath("partially-removed")))
        return 666;

    // Restore the fixture registration for the successful removal case.
    remote->refresh();
    if (!waitUntil([&] { return registrationButton("removeRegistration") != nullptr; }))
        return 667;
    answerConfirmation(QMessageBox::Yes);
    registrationButton("removeRegistration")->click();
    if (!waitUntil([&] { return registrationButton("enableRegistration") != nullptr; })
        || startupNotifications->pendingActionCount() != beforeCleanup
        || !removalCalls.open(QIODevice::ReadOnly)
        || !removalCalls.readAll().endsWith("remote\nservice\n--role\nbroker\n--state\n/fixture/old\n"
                                            "--registration\nfixture.broker\n--manager\nlaunchd\n--uninstall\n--auth\nauto\n")
        || !registrations.remove())
        return 658;
    removalCalls.close();

    connectionRecovery->setChecked(true);
    QFile bootWorkerState(directory.filePath("boot-worker-state"));
    if (!bootWorkerState.open(QIODevice::WriteOnly) || bootWorkerState.write("stopped") != 7)
        return 640;
    bootWorkerState.close();
    remote->refresh();
    if (!waitUntil([&]() {
            return repair->isEnabled() && connectionRecovery->isHidden() && !connectionRecovery->isChecked() && !workRepair->isVisible() && removeWorker->isHidden()
                && workHint->isVisible() && workHint->text().contains("Windows Services");
        })) {
        std::fprintf(stderr, "Stopped Windows service state did not settle: %s\n", qPrintable(workHint->text()));
        return 641;
    }

    if (!bootWorkerState.open(QIODevice::WriteOnly) || bootWorkerState.write("running") != 7)
        return 642;
    bootWorkerState.close();
    remote->refresh();
    if (!waitUntil([&]() { return repair->isEnabled() && workHint->text() == "The Windows work service is running."; })) {
        std::fprintf(stderr, "Running Windows service state did not settle: %s\n", qPrintable(workHint->text()));
        return 643;
    }
    bootWorkerState.remove();

    dualService.remove();
    remote->refresh();
    if (!waitUntil([&]() { return !connectionRecovery->isHidden() && !workRepair->isVisible() && repair->isEnabled(); }))
        return 449;

    capture("-service-update");
    QFile serviceCalls(directory.filePath("service-calls"));
    QFile serviceFails(directory.filePath("service-fails"));
    if (!serviceCalls.open(QIODevice::ReadOnly))
        return 59;
    const QByteArray beforeRepair = serviceCalls.readAll();
    serviceCalls.close();
    answerConfirmation(QMessageBox::No);
    repair->click();
    if (!serviceCalls.open(QIODevice::ReadOnly) || serviceCalls.readAll() != beforeRepair)
        return 60;
    serviceCalls.close();
    if (!serviceFails.open(QIODevice::WriteOnly))
        return 61;
    serviceFails.close();
    const int noticesBeforeRepair = startupNotifications->pendingActionCount();
    answerConfirmation(QMessageBox::Yes);
    repair->click();
    if (!waitUntil([&]() { return hasRemoteStatus("The connection service change did not finish."); })
        || !repair->isVisible() || repair->text() != "Retry broker activation…"
        || startupNotifications->pendingActionCount() != noticesBeforeRepair + 1) {
        return 62;
    }
    serviceFails.remove();
    answerConfirmation(QMessageBox::Yes);
    repair->click();
    if (!waitUntil([&]() { return !repair->isVisible(); })
        || startupNotifications->pendingActionCount() != noticesBeforeRepair) {
        return 63;
    }
    if (!serviceCalls.open(QIODevice::ReadOnly)
        || serviceCalls.readAll().mid(beforeRepair.size()) != "remote\nservice\n--role\nbroker\n--replace\n--auth\nauto\n"
                                                              "remote\nservice\n--role\nbroker\n--replace\n--auth\nauto\n")
        return 64;
    serviceCalls.close();
    remote->hide();
    inventory->removeWidget(remote);
    remote->setParent(&window);

    // Restore broker operation after the receive-only service checks.
    if (!workerConnection.remove())
        return 202;

    if (!refreshBroker())
        return 202;

    return 0;
}

int LauncherScenario::verifyDashboard(QWidget *browserPage, LauncherSettings &settings)
{
    reportPhase("dashboard navigation");
    auto *viewMenu = window.findChild<QMenu *>("workspaceViewMenu");
    auto *sidebarToggle = window.findChild<QToolButton *>("toggleSidebarButton");
    auto *sidebarAction = window.findChild<QAction *>("toggleSidebarAction");
    auto *rail = window.findChild<QFrame *>("navigationRail");
    auto *pages = window.findChild<QStackedWidget *>("workspacePages");
    if (!viewMenu || !sidebarToggle || !sidebarAction || !rail || !pages)
        return 120;
    for (const QSize size : {QSize(1180, 780), QSize(1910, 1040)}) {
        window.resize(size);
        QApplication::processEvents();
        const QRect toggleRect(sidebarToggle->mapTo(window.menuBar(), QPoint()), sidebarToggle->size());
        const QRect fileRect = window.menuBar()->actionGeometry(window.menuBar()->actions().first());
        if (toggleRect.left() < 10 || fileRect.left() - toggleRect.right() < 12
            || toggleRect.intersects(fileRect))
            return 138;
    }
    window.resize(1180, 780);
    for (int index = 0; index < navigation->count(); ++index) {
        auto *action = viewMenu->actions()[index];
        if (action->text() != navigation->item(index)->text())
            return 121;
        if (navigation->item(index)->isHidden()) {
            if (action->isVisible() || action->isEnabled())
                return 153;
            continue;
        }
        action->trigger();
        if (navigation->currentRow() != index || !action->isChecked())
            return 122;
        navigation->setCurrentRow((index + 1) % navigation->count());
        if (action->isChecked())
            return 123;
    }
    navigation->setCurrentRow(2);
    QApplication::processEvents();
    const int expandedPageWidth = pages->width();
    sidebarToggle->click();
    QApplication::processEvents();
    if (!rail->isHidden() || sidebarAction->isChecked() || !sidebarToggle->isVisible()
        || pages->width() <= expandedPageWidth || LauncherSettings::current().sidebarVisible)
        return 124;
    capture("-sidebar-hidden");
    viewMenu->actions()[5]->trigger();
    if (navigation->currentRow() != 5 || !rail->isHidden())
        return 125;
    sidebarAction->trigger();
    if (rail->isHidden() || !LauncherSettings::current().sidebarVisible)
        return 126;
    navigation->setCurrentRow(2);
    viewMenu->popup(window.menuBar()->mapToGlobal(QPoint(40, window.menuBar()->height())));
    QApplication::processEvents();
    if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE"))
        viewMenu->grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-view-menu.png");
    viewMenu->hide();

    auto *addDashboard = window.findChild<QPushButton *>("addDashboardButton");
    if (!addDashboard || !addDashboard->isEnabled())
        return 170;
    addDashboard->click();
    auto *nameDialog = window.findChild<QInputDialog *>("dashboardNameDialog");
    if (!nameDialog)
        return 171;
    nameDialog->setTextValue("Temporary dashboard");
    nameDialog->accept();
    auto *temporaryDashboard = qobject_cast<DashboardPage *>(pages->currentWidget());
    if (!temporaryDashboard)
        return 179;
    addDashboard->click();
    nameDialog = window.findChild<QInputDialog *>("dashboardNameDialog");
    // The first accepted dialog is deleted on the next event turn.
    QCoreApplication::sendPostedEvents(nullptr, QEvent::DeferredDelete);
    nameDialog = window.findChild<QInputDialog *>("dashboardNameDialog");
    if (!nameDialog)
        return 180;
    nameDialog->setTextValue("Operations dashboard");
    nameDialog->accept();
    if (!waitUntil([&]() { return navigation->count() == 14; })
        || navigation->item(8)->text() != "Browser"
        || navigation->item(12)->text() != "Operations dashboard"
        || navigation->item(13)->text() != "Cockpit · Experimental")
        return 172;
    auto *dashboard = qobject_cast<DashboardPage *>(pages->currentWidget());
    if (!dashboard || !dashboard->addWidgetKind("browser") || !dashboard->addWidgetKind("logs")
        || !dashboard->addWidgetKind("workflows"))
        return 173;
    window.statusBar()->clearMessage();
    if (!waitUntil([&]() { return window.statusBar()->isHidden(); }))
        return 210;
    const QPoint dashboardBottom = dashboard->mapTo(&window, QPoint(0, dashboard->height()));
    if (dashboardBottom.y() != window.height()) {
        std::fprintf(stderr, "Dashboard bottom %d does not reach window bottom %d\n", dashboardBottom.y(), window.height());
        return 211;
    }
    window.statusBar()->showMessage("A real dashboard notice");
    if (!waitUntil([&]() { return window.statusBar()->isVisible(); }))
        return 212;
    window.statusBar()->clearMessage();
    if (!waitUntil([&]() { return window.statusBar()->isHidden(); }))
        return 213;
    auto *dashboardWorkflows = dashboard->findChild<QListWidget *>("dashboardWorkflowList");
    auto *dashboardLaunch = dashboard->findChild<QPushButton *>("dashboardLaunchWorkflow");
    if (!dashboardWorkflows || !dashboardLaunch)
        return 194;
    bool foundBuild = false;
    for (int row = 0; row < dashboardWorkflows->count(); ++row) {
        if (dashboardWorkflows->item(row)->data(Qt::UserRole).toString() == "build") {
            dashboardWorkflows->setCurrentRow(row);
            foundBuild = true;
            break;
        }
    }
    if (!foundBuild)
        return 195;

    if (!refreshBroker())
        return 202;
    auto *sharedMachine = window.findChild<WorkspaceMachineMenu *>("workspaceMachineMenu");
    auto *workflowFactory = dashboard->findChild<DashboardWidgetFactory *>();
    if (!sharedMachine || !workflowFactory)
        return 430;

    auto *workspaceButton = window.findChild<QPushButton *>("workspaceSelector");
    auto *accessMonitor = window.findChild<RemoteAccessMonitor *>();
    if (!workspaceButton || !workspaceButton->isEnabled() || !accessMonitor)
        return 440;

    const QJsonObject folderCatalog{{"target", capturedTarget},
        {"roots", QJsonArray{
            QJsonObject{{"id", "project"}, {"name", "Main project"}, {"files_read", true}},
            QJsonObject{{"id", "another"}, {"name", "Another folder"}, {"files_read", true}},
        }}};
    sharedMachine->setCatalog({folderCatalog});
    sharedMachine->setCurrent(capturedTarget, "project");
    auto *workspaceMenu = workspaceButton->menu();
    if (!QMetaObject::invokeMethod(workspaceMenu, "aboutToShow", Qt::DirectConnection)
        || workspaceMenu->actions().size() != 1
        || workspaceMenu->actions().first()->text() != "Unlock remote access…")
        return 441;

    QFile notifyPairings(directory.filePath("notify-pairings"));
    if (!notifyPairings.open(QIODevice::WriteOnly))
        return 442;
    notifyPairings.close();
    QFile unlockedWorkspace(directory.filePath("unlocked-workspace"));
    if (!unlockedWorkspace.open(QIODevice::WriteOnly))
        return 442;
    unlockedWorkspace.close();
    accessMonitor->refresh();
    if (!waitUntil([&]() { return accessMonitor->state() == RemoteAccessMonitor::State::Unlocked; }))
        return 443;

    sharedMachine->setCatalog({folderCatalog});
    if (!QMetaObject::invokeMethod(workspaceMenu, "aboutToShow", Qt::DirectConnection))
        return 444;
    auto *activeFolder = workspaceMenu->actions().value(0);
    auto *otherFolder = workspaceMenu->actions().value(1);
    if (!activeFolder || activeFolder->text() != "Main project" || !activeFolder->isChecked()
        || !otherFolder || otherFolder->text() != "Another folder" || otherFolder->isChecked())
        return 445;

    reportPhase("dashboard pairing notifications");
    auto *pairingNotifications = window.findChild<NotificationBell *>();
    auto *pairingDialog = remote->findChild<QDialog *>("machineSetupDialog");
    auto *requests = remote->findChild<QTableWidget *>("pairingRequests");
    auto *pairingSteps = remote->findChild<QStackedWidget *>("machinePairingSteps");
    if (!pairingDialog || !requests || !pairingSteps)
        return 451;

    const auto pairingNoticeCount = [&]() {
        auto *menu = pairingNotifications->menu();
        QMetaObject::invokeMethod(menu, "aboutToShow", Qt::DirectConnection);
        const auto actions = menu->findChildren<QAction *>("pendingNotificationAction");
        return std::count_if(actions.cbegin(), actions.cend(), [](const auto *action) {
            return action->toolTip() == "first" || action->toolTip() == "second";
        });
    };
    if (!pairingNotifications || !waitUntil([&]() { return pairingNoticeCount() == 2; }))
        return 447;
    QFile noticeArgs(directory.filePath("pairing-notice-args"));
    if (!noticeArgs.open(QIODevice::ReadOnly)
        || noticeArgs.readAll() != "remote\npairings\n--auth\nnever\n")
        return 448;
    if (!QMetaObject::invokeMethod(pairingNotifications->menu(), "aboutToShow", Qt::DirectConnection))
        return 449;
    const auto actions = pairingNotifications->menu()->findChildren<QAction *>("pendingNotificationAction");
    const auto action = std::find_if(actions.cbegin(), actions.cend(), [](const auto *entry) {
        return entry->text().contains("second");
    });
    if (action == actions.cend())
        return 450;
    (*action)->trigger();
    if (!waitUntil([&]() {
            const int selected = requests->currentRow();
            return pairingDialog->isVisible() && pairingSteps->currentIndex() == 2 && selected >= 0
                && requests->item(selected, 1)->text() == "BBBB-1234-5678";
        }))
        return 451;
    pairingDialog->reject();

    QFile failedPoll(directory.filePath("fail-pairing-poll"));
    if (!failedPoll.open(QIODevice::WriteOnly))
        return 452;
    failedPoll.close();
    remote->setPairingNotificationsEnabled(false);
    remote->setPairingNotificationsEnabled(true);
    const auto hasPollingProblem = [&]() {
        QMetaObject::invokeMethod(pairingNotifications->menu(), "aboutToShow", Qt::DirectConnection);
        const auto actions = pairingNotifications->menu()->findChildren<QAction *>("pendingNotificationAction");
        return std::any_of(actions.cbegin(), actions.cend(), [](const auto *entry) {
            return entry->toolTip().startsWith(QStringLiteral("Couldn't check for requests."));
        });
    };
    if (!waitUntil(hasPollingProblem)) {
        std::fprintf(stderr, "A failed background pairing poll did not reach Notifications.\n");
        return 452;
    }
    failedPoll.remove();
    remote->openPairingReview(QStringLiteral("BBBB-1234-5678"));
    if (!waitUntil([&]() { return pairingDialog->isVisible() && pairingSteps->currentIndex() == 2
            && !hasPollingProblem(); })) {
        std::fprintf(stderr, "A successful foreground pairing retry did not clear Notifications.\n");
        return 453;
    }
    pairingDialog->reject();
    notifyPairings.remove();
    unlockedWorkspace.remove();
    sharedMachine->setCurrent({}, {});
    accessMonitor->refresh();
    if (!waitUntil([&]() { return accessMonitor->state() == RemoteAccessMonitor::State::Locked
            && pairingNoticeCount() == 0; }))
        return 446;

    sharedMachine->setCatalog({capturedCatalog});
    sharedMachine->setCurrent({}, {});
    workflowFactory->setMachineCatalog({capturedCatalog});
    if (!workflowFactory->setWidgetMachineContext(dashboardLaunch,
        {{"mode", "remote"}, {"target", capturedTarget}, {"rootId", "project"}}))
        return 431;
    bool sawDashboardRunReview = false;
    QTimer dismissDashboardRun;
    dismissDashboardRun.setInterval(20);
    QObject::connect(&dismissDashboardRun, &QTimer::timeout, &window, [&]() {
        if (auto *review = qobject_cast<RemoteRunDialog *>(QApplication::activeModalWidget())) {
            sawDashboardRunReview = button(review, "Run on mac-mini") != nullptr
                && review->property("capturedWorkflowTarget").toJsonObject() == capturedTarget
                && review->property("capturedWorkflowRoot").toString() == "project";
            review->reject();
            dismissDashboardRun.stop();
        } else if (auto *unexpected = qobject_cast<QDialog *>(QApplication::activeModalWidget())) {
            std::fprintf(stderr, "Unexpected dashboard launch dialog: %s (%s)\n",
                qPrintable(unexpected->windowTitle()), unexpected->metaObject()->className());
            unexpected->reject();
            dismissDashboardRun.stop();
        }
    });
    dismissDashboardRun.start();
    dashboardLaunch->click();
    waitUntil([&]() { return !dismissDashboardRun.isActive(); });
    dismissDashboardRun.stop();
    if (!sawDashboardRunReview)
        return 196;
    QPointer<BrowserWidget> dashboardBrowser = dashboard->findChild<BrowserWidget *>();
    auto *dashboardLayout = dashboard->findChild<DashboardWorkspace *>();
    if (!dashboardBrowser || !dashboardLayout)
        return 174;
    QTcpServer dashboardSite;
    if (!dashboardSite.listen(QHostAddress::LocalHost, 0))
        return 181;
    QObject::connect(&dashboardSite, &QTcpServer::newConnection, &dashboardSite, [&]() {
        while (auto *socket = dashboardSite.nextPendingConnection()) {
            QObject::connect(socket, &QTcpSocket::readyRead, socket, [socket]() {
                socket->readAll();
                const QByteArray body = "<!doctype html><title>Dashboard fixture</title><input id='note' value='original'>";
                socket->write("HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nConnection: close\r\nContent-Length: "
                    + QByteArray::number(body.size()) + "\r\n\r\n" + body);
                socket->disconnectFromHost();
            });
            QObject::connect(socket, &QTcpSocket::disconnected, socket, &QObject::deleteLater);
        }
    });
    auto *retainedPage = dashboardBrowser->activeView()->page();
    bool dashboardSiteLoaded = false;
    const auto dashboardLoadConnection = QObject::connect(retainedPage, &QWebEnginePage::loadFinished, &window,
        [&](bool ok) { dashboardSiteLoaded = ok; });
    dashboardBrowser->navigate(QUrl(QString("http://127.0.0.1:%1/").arg(dashboardSite.serverPort())));
    if (!waitUntil([&]() { return dashboardSiteLoaded; }))
        return 182;
    QObject::disconnect(dashboardLoadConnection);
    bool noteSet = false;
    retainedPage->runJavaScript("document.getElementById('note').value = 'retained input'", [&](const QVariant &) { noteSet = true; });
    if (!waitUntil([&]() { return noteSet; }))
        return 183;
    dashboardLayout->setMode("tiling");
    if (!dashboardBrowser || dashboard->findChild<BrowserWidget *>() != dashboardBrowser)
        return 175;
    if (!qEnvironmentVariableIsEmpty("DOCKPIPE_DASHBOARD_CAPTURE")) {
        QApplication::processEvents();
        window.grab().save(qEnvironmentVariable("DOCKPIPE_DASHBOARD_CAPTURE") + "-tiling.png");
    }
    dashboardLayout->setMode("canvas");
    bool noteRead = false;
    QString retainedNote;
    retainedPage->runJavaScript("document.getElementById('note').value", [&](const QVariant &value) {
        retainedNote = value.toString();
        noteRead = true;
    });
    if (dashboardBrowser->activeView()->page() != retainedPage
        || !waitUntil([&]() { return noteRead; }) || retainedNote != "retained input")
        return 184;
    if (!qEnvironmentVariableIsEmpty("DOCKPIPE_DASHBOARD_CAPTURE")) {
        QApplication::processEvents();
        window.grab().save(qEnvironmentVariable("DOCKPIPE_DASHBOARD_CAPTURE") + "-canvas.png");
    }
    auto *dockBrowser = dashboard->findChild<QToolButton *>("dashboardDockPinned_browser");
    auto *fullscreen = dashboard->findChild<QPushButton *>("dashboardFullscreenButton");
    auto *fullscreenSidebar = dashboard->findChild<QPushButton *>("dashboardFullscreenSidebar");
    if (!dockBrowser || !fullscreen || !fullscreenSidebar)
        return 197;
    dockBrowser->click();
    if (dashboard->snapshot().panels.size() != 3 || dashboard->findChild<BrowserWidget *>() != dashboardBrowser)
        return 198;
    auto *dockApps = dashboard->findChild<QToolButton *>("dashboardDockApps");
    if (!dockApps)
        return 203;
    dockApps->click();
    auto *appPicker = dashboard->findChild<DashboardAppsDialog *>();
    if (!appPicker)
        return 204;
    auto *appChoices = appPicker->findChild<QListWidget *>("dashboardAppList");
    auto *appSearch = appPicker->findChild<QLineEdit *>("dashboardAppSearch");
    appSearch->setText("Project editor");
    bool hasAppWorkflow = false;
    for (int row = 0; row < appChoices->count(); ++row) {
        const auto *item = appChoices->item(row);
        hasAppWorkflow = hasAppWorkflow || (item->data(Qt::UserRole) == "workflow"
            && item->data(Qt::UserRole + 1) == "editor");
    }
    if (!hasAppWorkflow)
        return 205;
    appPicker->reject();
    fullscreen->click();
    if (!waitUntil([&]() { return window.isFullScreen() && fullscreenSidebar->isVisible(); })
        || navigation->isVisible() || window.menuBar()->isVisible())
        return 199;
    const bool compact = dockpipe::ui::widthClass(dashboard->width()) == dockpipe::ui::WidthClass::Compact;
    auto *clock = dashboard->findChild<QLabel *>("dashboardClock");
    auto *compactActions = dashboard->findChild<QPushButton *>("compactDashboardActions");
    if (!clock || !compactActions || clock->isVisible() != !compact
        || fullscreen->isVisible() != !compact || compactActions->isVisible() != compact)
        return 199;
    fullscreenSidebar->click();
    auto *fullscreenNavigation = dashboard->findChild<QMenu *>("dashboardNavigationMenu");
    if (!fullscreenNavigation || !fullscreenNavigation->isVisible()
        || fullscreenNavigation->actions().size() != navigation->count() || navigation->isVisible())
        return 200;
    fullscreenNavigation->close();
    QApplication::processEvents();
    if (!window.isFullScreen()) {
        std::fprintf(stderr, "Fullscreen lost after layout: size=%dx%d minimum=%dx%d toolbar=%dx%d\n",
            window.width(), window.height(), window.minimumWidth(), window.minimumHeight(),
            dashboard->findChild<QFrame *>("dashboardTopBar")->minimumSizeHint().width(),
            dashboard->findChild<QFrame *>("dashboardTopBar")->minimumSizeHint().height());
        return 206;
    }
    // The fullscreen resize can switch the workspace bar to a vertical layout
    // before its parent has allocated enough height for the controls.
    auto *workspaceBar = window.findChild<QWidget *>("workspaceBar");
    if (!workspaceBar || !waitUntil([&] {
            return !workspaceBar->isVisible()
                || workspaceBar->height() >= workspaceBar->minimumSizeHint().height();
        })) {
        std::fprintf(stderr, "Workspace bar did not fit after entering dashboard fullscreen.\n");
        return 199;
    }
    if (!qEnvironmentVariableIsEmpty("DOCKPIPE_DASHBOARD_CAPTURE")
        && !window.grab().save(qEnvironmentVariable("DOCKPIPE_DASHBOARD_CAPTURE") + "-fullscreen.png")) {
        std::fprintf(stderr, "Failed to save the fullscreen dashboard capture.\n");
        return 199;
    }
    if (compact) {
        auto *menu = compactActions->menu();
        if (!menu || !QMetaObject::invokeMethod(menu, "aboutToShow", Qt::DirectConnection))
            return 201;
        QAction *exitFullscreen = nullptr;
        for (auto *action : menu->actions()) {
            if (action->text() == "Exit fullscreen")
                exitFullscreen = action;
        }
        if (!exitFullscreen || !exitFullscreen->isEnabled())
            return 201;
        exitFullscreen->trigger();
    } else {
        fullscreen->click();
    }
    if (!waitUntil([&]() { return !window.isFullScreen(); }) || !window.menuBar()->isVisible())
        return 201;
    dashboard->renameRequested();
    auto *renameDialog = window.findChild<QInputDialog *>("dashboardRenameDialog");
    if (!renameDialog)
        return 185;
    renameDialog->setTextValue("Daily work");
    renameDialog->accept();
    if (navigation->item(12)->text() != "Daily work")
        return 186;
    temporaryDashboard->removeRequested();
    auto *removeDialog = window.findChild<QMessageBox *>("dashboardRemoveConfirmation");
    if (!removeDialog)
        return 187;
    removeDialog->done(QMessageBox::Yes);
    if (navigation->count() != 13 || navigation->item(11)->text() != "Daily work"
        || navigation->item(12)->text() != "Cockpit · Experimental")
        return 188;
    navigation->setCurrentRow(8);
    if (pages->currentWidget() != browserPage)
        return 176;
    navigation->setCurrentRow(11);
    if (pages->currentWidget() != dashboard || !dashboardBrowser)
        return 177;
    // Closing immediately after rearranging must flush the debounce save.
    // The offscreen platform has no tray. Closing must really close the window,
    // rather than pretending an unavailable tray can reopen it.
    if (QSystemTrayIcon::isSystemTrayAvailable() || window.findChild<QSystemTrayIcon *>())
        return 31;
    auto *studio = window.findChild<QWidget *>("workflowStudio");
    auto *cancelOperation = button(studio, "Cancel operation");
    if (!waitUntil([&]() {
        return !window.findChild<ProjectGitWidget *>()->busy()
            && cancelOperation && cancelOperation->isHidden();
    }))
        return 432;
    window.close();
    if (!waitUntil([&]() { return !window.isVisible(); })) {
        std::fprintf(stderr, "Close refused: %s\n", qPrintable(window.statusBar()->currentMessage()));
        return 32;
    }
    reportPhase("dashboard persistence");
    DashboardStore dashboardStore;
    QVector<DashboardDefinition> restoredDashboards;
    QString dashboardError;
    if (!dashboardStore.load(restoredDashboards, dashboardError) || restoredDashboards.size() != 2
        || restoredDashboards.last().name != "Daily work"
        || restoredDashboards.last().panels.size() != 3 || restoredDashboards.last().layout.value("mode") != "canvas")
        return 178;
    MainWindow reopened;
    reopened.show();
    auto *reopenedNotifications = reopened.findChild<NotificationBell *>();
    if (!reopenedNotifications || reopenedNotifications->unreadCount() != 0)
        return 430;
    auto *reopenedNavigation = reopened.findChild<QListWidget *>("workspaceNavigation");
    if (!reopenedNavigation || !waitUntil([&]() { return reopenedNavigation->count() == 13; }))
        return 189;
    reopenedNavigation->setCurrentRow(11);
    auto *reopenedDashboard = reopened.findChild<DashboardPage *>();
    if (!reopenedDashboard || reopenedDashboard->snapshot().panels.size() != 3
        || reopenedDashboard->snapshot().name != "Daily work")
        return 190;
    auto *reopenedStudio = reopened.findChild<QWidget *>("workflowStudio");
    auto *cancelStudioOperation = button(reopenedStudio, "Cancel operation");
    if (!waitUntil([&]() {
        return !reopened.findChild<ProjectGitWidget *>()->busy()
            && cancelStudioOperation && cancelStudioOperation->isHidden();
    }))
        return 207;
    restoredDashboards.last().name = "Externally saved dashboard";
    if (!dashboardStore.save(restoredDashboards, dashboardError))
        return 191;
    // This close-conflict fixture explicitly opts into the experimental mode.
    reopenedDashboard->setTilingEnabled(true);
    reopenedDashboard->setEnvironment("tiling");
    bool cancelledConflictClose = false;
    QTimer::singleShot(0, &reopened, [&]() {
        if (auto *dialog = reopened.findChild<QMessageBox *>("dashboardUnsavedClose")) {
            cancelledConflictClose = true;
            dialog->done(QMessageBox::Cancel);
        }
    });
    reopened.close();
    if (!reopened.isVisible() || !cancelledConflictClose) {
        std::fprintf(stderr, "Conflict close failed: visible=%d saw_prompt=%d git_busy=%d pending=%d status=%s\n",
            reopened.isVisible(), cancelledConflictClose, reopened.findChild<ProjectGitWidget *>()->busy(),
            reopenedDashboard->hasPendingChanges(), qPrintable(reopened.statusBar()->currentMessage()));
        return 192;
    }
    bool discardedConflictClose = false;
    QTimer::singleShot(0, &reopened, [&]() {
        if (auto *dialog = reopened.findChild<QMessageBox *>("dashboardUnsavedClose")) {
            discardedConflictClose = true;
            dialog->done(QMessageBox::Discard);
        }
    });
    reopened.close();
    if (!waitUntil([&]() { return !reopened.isVisible(); }) || !discardedConflictClose || !dashboardStore.load(restoredDashboards, dashboardError)
        || restoredDashboards.last().name != "Externally saved dashboard")
        return 193;
    if (const int monitoringResult = verifySystemMonitoring(directory.path()))
        return monitoringResult;
    QFile observeArgs(directory.filePath("observe-args"));
    if (!observeArgs.open(QIODevice::ReadOnly)
        || observeArgs.readAll() != "remote\nobserve\n--node\nmonitor-host\n--auth\nnever\n")
        return 245;
    reportPhase("theme preview");
    const LauncherThemeMode originalTheme = dockpipeLauncherThemeMode();
    window.show();
    navigation->setCurrentRow(2);
    window.findChild<QTabBar *>("workflowSections")->setCurrentIndex(0);
    app.processEvents();
    {
        SettingsDialog appearance(settings, &window);
        appearance.show();
        auto *theme = appearance.findChild<QComboBox *>("settingsThemeMode");
        if (!theme || theme->count() != 3)
            return 367;
        theme->setCurrentIndex(theme->findData(int(LauncherThemeMode::Dark)));
        theme->setCurrentIndex(theme->findData(int(LauncherThemeMode::Light)));
        app.processEvents();
        if (app.palette().color(QPalette::Window).lightness() < 128)
            return 368;
        const auto settingsSurfacesMatch = [&](bool dark) {
            auto *scroll = appearance.findChild<QScrollArea *>();
            if (!scroll || (scroll->widget()->palette().color(QPalette::Window).lightness() < 128) != dark)
                return false;
            for (auto *edit : appearance.findChildren<QPlainTextEdit *>()) {
                if ((edit->palette().color(QPalette::Base).lightness() < 128) != dark)
                    return false;
            }
            return true;
        };
        if (!settingsSurfacesMatch(false))
            return 384;
        auto *workflowCanvas = window.findChild<WorkflowCanvas *>("workflowCanvas");
        if (!workflowCanvas)
            return 377;
        if (workflowCanvas->backgroundBrush().color().lightness() < 128)
            return 379;
        const auto canvasImage = workflowCanvas->viewport()->grab().toImage();
        if (canvasImage.pixelColor(11, 13).lightness() < 128) {
            std::fprintf(stderr, "Light canvas mismatch: pixel=%s window=%s base=%s text=%s brush=%s\n",
                qPrintable(canvasImage.pixelColor(11, 13).name()),
                qPrintable(workflowCanvas->palette().color(QPalette::Window).name()),
                qPrintable(workflowCanvas->palette().color(QPalette::Base).name()),
                qPrintable(workflowCanvas->palette().color(QPalette::Text).name()),
                qPrintable(workflowCanvas->backgroundBrush().color().name()));
            return 378;
        }
        WorkflowCanvas emptyCanvas;
        emptyCanvas.resize(720, 480);
        emptyCanvas.show();
        WorkflowCanvas populatedCanvas;
        populatedCanvas.resize(720, 480);
        const QJsonObject themeStep{{"kind", "host"}, {"cmd", "echo theme"}};
        populatedCanvas.setDocument({{"steps", QJsonArray{themeStep, themeStep}}});
        populatedCanvas.show();
        populatedCanvas.fitDocument();
        app.processEvents();
        const auto emptyLight = emptyCanvas.viewport()->grab().toImage();
        if (emptyLight.pixelColor(11, 13).lightness() < 128)
            return 381;
        QGraphicsPathItem *themeConnection = nullptr;
        for (auto *item : populatedCanvas.scene()->items()) {
            if (auto *connection = dynamic_cast<QGraphicsPathItem *>(item)) {
                themeConnection = connection;
                break;
            }
        }
        if (!themeConnection)
            return 382;
        const QColor lightConnection = themeConnection->pen().color();
        if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE")) {
            window.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-full-editor-light.png");
            emptyCanvas.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-switched-empty-light.png");
            populatedCanvas.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-switched-workflow-light.png");
        }
        applyDockpipeLauncherTheme(app);
        if (app.palette().color(QPalette::Window).lightness() < 128)
            return 369;
        if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE"))
            appearance.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-appearance-light.png");
        theme->setCurrentIndex(theme->findData(int(LauncherThemeMode::Dark)));
        app.processEvents();
        if (app.palette().color(QPalette::Window).lightness() >= 128
            || app.palette().color(QPalette::WindowText).lightness() < 128)
            return 370;
        if (workflowCanvas->backgroundBrush().color().lightness() >= 128
            || workflowCanvas->viewport()->grab().toImage().pixelColor(11, 13).lightness() >= 128)
            return 380;
        if (emptyCanvas.viewport()->grab().toImage().pixelColor(11, 13).lightness() >= 128
            || themeConnection->pen().color() == lightConnection)
            return 383;
        if (!settingsSurfacesMatch(true))
            return 385;
        theme->setCurrentIndex(theme->findData(int(LauncherThemeMode::Light)));
        app.processEvents();
        if (!settingsSurfacesMatch(false) || workflowCanvas->backgroundBrush().color().lightness() < 128)
            return 386;
        if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE")) {
            appearance.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-repeated-settings-light.png");
            window.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-repeated-editor-light.png");
        }
        theme->setCurrentIndex(theme->findData(int(LauncherThemeMode::Dark)));
        app.processEvents();
        if (!settingsSurfacesMatch(true))
            return 387;
        if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE"))
            populatedCanvas.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-switched-workflow-dark.png");
        if (!qEnvironmentVariableIsEmpty("DOCKPIPE_UI_CAPTURE"))
            appearance.grab().save(qEnvironmentVariable("DOCKPIPE_UI_CAPTURE") + "-appearance-dark.png");
        appearance.reject();
        if (dockpipeLauncherThemeMode() != originalTheme
            || (app.palette().color(QPalette::Window).lightness() < 128) != (originalTheme == LauncherThemeMode::Dark))
            return 371;
    }
    {
        SettingsDialog appearance(settings, &window);
        auto *theme = appearance.findChild<QComboBox *>("settingsThemeMode");
        theme->setCurrentIndex(theme->findData(int(LauncherThemeMode::Dark)));
        appearance.accept();
        if (dockpipeLauncherThemeMode() != LauncherThemeMode::Dark)
            return 372;
    }
    {
        SettingsDialog restored(settings, &window);
        auto *theme = restored.findChild<QComboBox *>("settingsThemeMode");
        if (theme->currentData().toInt() != int(LauncherThemeMode::Dark))
            return 373;
        app.setPalette(app.style()->standardPalette());
        applyDockpipeLauncherTheme(app);
        if (app.palette().color(QPalette::Window).lightness() >= 128)
            return 374;
        theme->setCurrentIndex(theme->findData(int(LauncherThemeMode::System)));
        restored.accept();
        if (dockpipeLauncherThemeMode() != LauncherThemeMode::System)
            return 375;
    }
    if (!saveDockpipeLauncherThemeMode(originalTheme))
        return 376;
    resetDockpipeLauncherThemePreview(app);

    return 0;
}

int main(int argc, char **argv)
{
    const int result = runRemoteLauncherTest(argc, argv);
    if (result != 0)
        std::fprintf(stderr, "Remote launcher fixture failed at checkpoint %d\n", result);

    return result;
}
