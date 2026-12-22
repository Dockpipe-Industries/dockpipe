#include "TerminalHub.h"
#include "ManagedTerminalSession.h"
#include "TerminalShellCatalog.h"
#include "TerminalPreferences.h"
#include "TerminalWidget.h"
#include "ResponsiveWidth.h"
#include "TerminalSettingsDialog.h"
#include <QTabWidget>
#include <QTabBar>
#include <QToolButton>
#include "SendInputWidget.h"
#include "DashboardWorkspace.h"
#include "Theme.h"
#include "WindowCompositor.h"
#include "WorkspaceSplitView.h"

#include <QStackedWidget>

#include <QApplication>
#ifdef Q_OS_MACOS
#include "MacInteractionActivity.h"
#endif
#include <QAction>
#include <QComboBox>
#include <QElapsedTimer>
#include <QEvent>
#include <QDialog>
#include <QEventLoop>
#include <QProcess>
#include <QFile>
#include <QFileInfo>
#include <QLabel>
#include <QMenu>
#include <QPlainTextEdit>
#include <QPointer>
#include <QPushButton>
#include <QSignalSpy>
#include <QScreen>
#include <QSocketNotifier>
#include <QPainter>
#include <QVBoxLayout>
#include <QTemporaryDir>
#include <QTest>
#include <QTimer>
#include <QWindow>
#include <QWebEnginePage>
#include <QWebEngineProfile>
#include <QWebEngineView>
#include <ctime>
#include <memory>
#ifdef Q_OS_UNIX
#include <unistd.h>
#endif

#ifdef Q_OS_UNIX
namespace {
constexpr int heartbeatIntervalMs = 10;
constexpr int floodDurationMs = 350;

class TerminalIdleObserver final : public QObject {
public:
    TerminalIdleObserver()
    {
        m_quiet.start();
        qApp->installEventFilter(this);
    }

    ~TerminalIdleObserver() override
    {
        qApp->removeEventFilter(this);
    }

    void activity() { m_quiet.restart(); }
    qint64 quietMilliseconds() const { return m_quiet.elapsed(); }

protected:
    bool eventFilter(QObject *, QEvent *event) override
    {
        if (event->type() == QEvent::Paint || event->type() == QEvent::UpdateRequest)
            activity();
        return false;
    }

private:
    QElapsedTimer m_quiet;
};

int runHeartbeatSource(int argc, char **argv)
{
    QCoreApplication application(argc, argv);
    QTimer heartbeat;
    heartbeat.setSingleShot(true);
    heartbeat.setTimerType(Qt::PreciseTimer);
    QObject::connect(&heartbeat, &QTimer::timeout, &application, [&]() {
        if (::write(STDOUT_FILENO, "H", 1) != 1)
            application.exit(1);
    });

    QSocketNotifier acknowledge(STDIN_FILENO, QSocketNotifier::Read);
    QObject::connect(&acknowledge, &QSocketNotifier::activated, &application, [&]() {
        char request = 0;
        const auto received = ::read(STDIN_FILENO, &request, 1);
        if (received == 0) {
            application.quit();
            return;
        }
        if (received != 1 || request != 'A' || heartbeat.isActive()) {
            application.exit(1);
            return;
        }
        heartbeat.start(heartbeatIntervalMs);
    });
    if (::write(STDOUT_FILENO, "R", 1) != 1)
        return 1;

    return application.exec();
}
}
#endif

// A composited host with an opaque backdrop, like the launcher main window.
class TerminalTestHost final : public QWidget {
protected:
    void paintEvent(QPaintEvent *) override
    {
        QPainter painter(this);
        painter.fillRect(rect(), palette().color(QPalette::Window));
    }
};

class TerminalWidgetTest final : public QObject {
    Q_OBJECT
public:
    bool splitSessionVerified = false;

private slots:
    void firstRendererKeepsHostWindow();
    void managedOpensOnceAndReusesSessions();
    void splitViewKeepsInteractiveSession();
    void terminalAndComposer();
    void compactPanelOwnsOnlyItsSession();
    void canvasTransparencyAndStacking();
    void shellChoicesPreserveExistingSessions();
    void unavailableContainerTargetDoesNotFallBackToHost();
    void pairedTargetsRemainVisibleWithoutTerminalGrants();
};

void TerminalWidgetTest::unavailableContainerTargetDoesNotFallBackToHost()
{
    TerminalHub hub(TerminalLaunchContext::Local);
    TerminalWidget terminal(hub, {});
    const QString container(64, QLatin1Char('a'));
    terminal.setEnvironmentContainers({{container, "codex-cli-test"}});

    auto *targets = terminal.findChild<QComboBox *>("terminalTargets");
    auto *create = terminal.findChild<QPushButton *>("terminalNew");
    QVERIFY(targets && create);
    QCOMPARE(targets->count(), 2);
    QVERIFY(terminal.openEnvironmentContainer(container));
    QCOMPARE(targets->currentData().toString(), QString("local:") + container);

    terminal.setEnvironmentContainers({});
    QCOMPARE(targets->currentData().toString(), QString("local:") + container);
    QVERIFY(!create->isEnabled());
    QVERIFY(!terminal.openEnvironmentContainer(container));
    QVERIFY(hub.sessionIds().isEmpty());
}

void TerminalWidgetTest::pairedTargetsRemainVisibleWithoutTerminalGrants()
{
    TerminalHub hub(TerminalLaunchContext::Local);
    TerminalWidget terminal(hub, {});
    const QJsonObject target{{"node", "m6"}, {"fingerprint", QString(64, QLatin1Char('a'))},
        {"generation", QString(64, QLatin1Char('b'))}};
    const QJsonObject granted{{"target", target}, {"terminal_epoch", QString(64, QLatin1Char('c'))},
        {"roots", QJsonArray{
            QJsonObject{{"id", "project"}, {"name", "Project"}, {"terminal", true}},
            QJsonObject{{"id", "home"}, {"name", "Home"}, {"terminal", true}}}}};
    terminal.setMachineTargets({"m6", "win11", "Synology"}, QJsonArray{granted}, true);

    auto *picker = terminal.findChild<QComboBox *>("terminalTargets");
    QVERIFY(picker);
    QCOMPARE(picker->count(), 5);
    const auto enabled = [picker](const QString &text) {
        const int index = picker->findText(text);
        return index >= 0 && picker->model()->flags(picker->model()->index(index, 0)).testFlag(Qt::ItemIsEnabled);
    };
    QVERIFY(enabled("m6"));
    QVERIFY(picker->itemData(picker->findText("m6")).toString().endsWith(":home"));
    QVERIFY(enabled("m6 · Project"));
    QVERIFY(picker->itemData(picker->findText("m6 · Project")).toString().endsWith(":project"));
    QVERIFY(picker->findText("win11 · Terminal unavailable") >= 0);
    QVERIFY(!enabled("win11 · Terminal unavailable"));
    QVERIFY(picker->findText("Synology · Terminal unavailable") >= 0);
    QVERIFY(!enabled("Synology · Terminal unavailable"));
    const QJsonObject ungranted{{"node", "win11"}, {"fingerprint", QString(64, QLatin1Char('d'))},
        {"generation", QString(64, QLatin1Char('e'))}};
    const QJsonArray groups{QJsonObject{{"name", "prod"}, {"online", QJsonArray{target, ungranted}}}};
    terminal.setMachineTargets({"m6", "win11"}, QJsonArray{granted}, true, groups);
    QVERIFY(enabled("prod · m6"));
    QVERIFY(enabled("prod · m6 · Project"));
    QVERIFY(picker->findText("prod · win11") < 0);
    const int groupIndex = picker->findText("prod · m6");
    picker->setCurrentIndex(groupIndex);
    QVERIFY(QMetaObject::invokeMethod(picker, "activated", Q_ARG(int, groupIndex)));
    auto *create = terminal.findChild<QPushButton *>("terminalNew");
    QVERIFY(create && create->isEnabled());

    terminal.setMachineTargets({"m6", "win11", "Synology"}, QJsonArray{granted}, false, groups);
    QVERIFY(picker->findText("m6 · Remote access locked") >= 0);
    QVERIFY(!enabled("m6 · Remote access locked"));
    QVERIFY(picker->findText("prod · m6") < 0);
    QVERIFY(!create->isEnabled());
}

void TerminalWidgetTest::firstRendererKeepsHostWindow()
{
#ifndef Q_OS_UNIX
    QSKIP("Native renderer startup uses the Unix PTY fixture.");
#else
    QTemporaryDir directory;
    TerminalHub hub(TerminalLaunchContext::Local);
    QWidget host;
    prepareLauncherWindowCompositor(host);
    auto *layout = new QVBoxLayout(&host);
    host.resize(960, 720);
    host.show();
    QVERIFY(QTest::qWaitForWindowExposed(&host));
    QVERIFY(hub.sessionIds().isEmpty());
    QVERIFY(!host.findChild<QWebEngineView *>());
    const WId originalWindow = host.winId();
    QSignalSpy visibility(host.windowHandle(), &QWindow::visibleChanged);
    auto *terminal = new TerminalWidget(hub, directory.path(), &host);
    layout->addWidget(terminal);
    terminal->show();
    QTRY_VERIFY_WITH_TIMEOUT(terminal->property("terminalRendererReady").toBool(), 10000);
    QCOMPARE(host.winId(), originalWindow);
    QCOMPARE(visibility.size(), 0);
    for (const QString &id : hub.sessionIds())
        hub.closeSession(id);
    QTRY_VERIFY_WITH_TIMEOUT(hub.findChildren<ManagedTerminalSession *>().isEmpty(), 10000);
#endif
}

void TerminalWidgetTest::splitViewKeepsInteractiveSession()
{
    QTemporaryDir directory;
    QVERIFY(directory.isValid());
    TerminalHub hub(TerminalLaunchContext::Local);
#ifdef Q_OS_WIN
    const auto profiles = hub.shellProfiles();
    QVERIFY(!profiles.isEmpty());
    const auto shell = QFileInfo(profiles.first().program).fileName().toLower();
    QVERIFY2(shell == "powershell.exe" || shell == "pwsh.exe", "Expected a PowerShell default profile.");
    const QString initialize = QStringLiteral(
        R"($splitNote = 'continued'; Set-Content -LiteralPath pid.txt -Value $PID -Encoding Ascii)");
    const QString report = QStringLiteral(
        R"(Set-Content -LiteralPath %1 -Value "${PID}:$splitNote" -Encoding Ascii -NoNewline)");
#else
    const QString initialize = QStringLiteral(R"(SPLIT_NOTE=continued; echo "$$" > pid.txt)");
    const QString report = QStringLiteral(R"(printf '%s:%s' "$$" "$SPLIT_NOTE" > %1)");
#endif

    QWidget host;
    prepareLauncherWindowCompositor(host);
    auto *layout = new QVBoxLayout(&host);
    auto *pages = new QStackedWidget;
    auto *terminal = new TerminalWidget(hub, directory.path());
    auto *draft = new QPlainTextEdit;
    draft->setPlainText(QStringLiteral("Unsent workspace draft"));
    auto *otherTool = new QWidget;
    pages->addWidget(terminal);
    pages->addWidget(draft);
    pages->addWidget(otherTool);
    pages->setCurrentWidget(draft);
    auto *split = new WorkspaceSplitView(pages);
    layout->addWidget(split);
    host.resize(1300, 760);
    host.show();
    QVERIFY(QTest::qWaitForWindowExposed(&host));
    QVERIFY(!terminal->focusSessionInput());
    QVERIFY(hub.sessionIds().isEmpty());

    QVERIFY(split->showBeside(terminal));
    const QString id = terminal->sessionId();
    QVERIFY(!id.isEmpty());
    QTRY_VERIFY(hub.running(id));
    QTRY_VERIFY_WITH_TIMEOUT(terminal->property("terminalRendererReady").toBool(), 10000);
    draft->setFocus();
    QTRY_COMPARE(host.focusWidget(), draft);
    QVERIFY(terminal->focusSessionInput());
    {
        auto *renderer = terminal->findChild<QWebEngineView *>("terminalDisplay");
        QVERIFY(renderer);
        QTRY_VERIFY(host.focusWidget() == renderer || renderer->isAncestorOf(host.focusWidget()));
    }
    QCOMPARE(hub.sessionIds(), QStringList({id}));
    const auto readOutput = [&](const QString &name) {
        QFile file(directory.filePath(name));
        if (!file.open(QIODevice::ReadOnly))
            return QByteArray();

        return file.readAll();
    };
#ifdef Q_OS_WIN
    // ConPTY and the renderer can be ready while PowerShell is still loading.
    // Confirm that the shell executes commands before timing the PID round trip.
    QVERIFY(hub.send(id, QStringLiteral("Set-Content -LiteralPath shell-ready.txt -Value ready -Encoding Ascii")));
    QTRY_COMPARE_WITH_TIMEOUT(readOutput("shell-ready.txt").trimmed(), QByteArray("ready"), 10000);
#endif
    QVERIFY(hub.send(id, initialize));
    QTRY_VERIFY_WITH_TIMEOUT(readOutput("pid.txt").endsWith('\n'), 5000);
    const QByteArray pid = readOutput("pid.txt").trimmed();
    QVERIFY(pid.toLongLong() > 0);
    const QByteArray expected = pid + ":continued";

    split->setSizes({600, 660});
    split->splitterMoved(split->sizes().first(), 1);
    const auto savedSizes = split->sizes();
    QCOMPARE(savedSizes.size(), 2);
    const double sideShare = double(savedSizes.last()) / (savedSizes.first() + savedSizes.last());
    QVERIFY(split->showBeside(otherTool));
    QCOMPARE(pages->currentWidget(), draft);
    QVERIFY(!terminal->focusSessionInput());
    QVERIFY(split->showBeside(terminal));
    // Reparenting a tool can change the host's minimum width. The splitter
    // remembers the chosen share of the available space across tools.
    const auto restoredSizes = split->sizes();
    QCOMPARE(restoredSizes.size(), 2);
    const int availableWidth = restoredSizes.first() + restoredSizes.last();
    QCOMPARE(terminal->width(), qRound(availableWidth * sideShare));
    QCOMPARE(terminal->sessionId(), id);
    draft->setFocus();
    QTRY_COMPARE(host.focusWidget(), draft);
    QVERIFY(terminal->focusSessionInput());
    {
        auto *renderer = terminal->findChild<QWebEngineView *>("terminalDisplay");
        QVERIFY(renderer);
        QTRY_VERIFY(host.focusWidget() == renderer || renderer->isAncestorOf(host.focusWidget()));
    }
    QVERIFY(hub.send(id, report.arg("returned.txt")));
    QTRY_COMPARE_WITH_TIMEOUT(readOutput("returned.txt"), expected, 5000);

    split->restorePage();
    QVERIFY(!terminal->focusSessionInput());
    pages->setCurrentWidget(terminal);
    QCOMPARE(terminal->sessionId(), id);
    QVERIFY(hub.send(id, report.arg("full.txt")));
    QTRY_COMPARE_WITH_TIMEOUT(readOutput("full.txt"), expected, 5000);

    pages->setCurrentWidget(draft);
    split->setLayoutOrientation(Qt::Vertical);
    QVERIFY(split->showBeside(terminal));
    QCOMPARE(hub.sessionIds(), QStringList({id}));
    QCOMPARE(terminal->sessionId(), id);
    QVERIFY(hub.send(id, report.arg("beside.txt")));
    QTRY_COMPARE_WITH_TIMEOUT(readOutput("beside.txt"), expected, 5000);
    split->restorePage();
    QCOMPARE(pages->currentWidget(), draft);
    QCOMPARE(draft->toPlainText(), QStringLiteral("Unsent workspace draft"));
    hub.closeSession(id);
    QTRY_VERIFY_WITH_TIMEOUT(hub.findChildren<ManagedTerminalSession *>().isEmpty(), 10000);
    splitSessionVerified = true;
}

void TerminalWidgetTest::managedOpensOnceAndReusesSessions()
{
#ifndef Q_OS_UNIX
    QSKIP("Managed auto-start integration uses the Unix PTY fixture.");
#else
    QTemporaryDir directory;
    TerminalHub hub(TerminalLaunchContext::Local);
    TerminalWidget managed(hub, directory.path());
    managed.resize(1180, 720);
    QVERIFY(hub.sessionIds().isEmpty());
    QVERIFY(!managed.findChild<QWebEngineView *>());
    managed.show();
    const QString first = managed.sessionId();
    QVERIFY(!first.isEmpty());
    QCOMPARE(hub.sessionIds().size(), 1);
    QTRY_VERIFY(hub.running(first));
    auto *tabs = managed.findChild<QTabBar *>("terminalTabs");
    QCOMPARE(tabs->count(), 1);
    QCOMPARE(tabs->tabData(tabs->currentIndex()).toString(), first);
    QTRY_VERIFY_WITH_TIMEOUT(managed.property("terminalRendererReady").toBool(), 10000);
    qInfo() << "Managed terminal geometry" << managed.size() << managed.minimumSize() << managed.minimumSizeHint();
    auto *managedStatus = managed.findChild<QLabel *>("terminalStatus");
    QVERIFY2(!managedStatus->isVisible(), qPrintable(managedStatus->text()));
    QVERIFY(!managed.findChild<QComboBox *>("terminalSessions")->isVisible());
    auto *view = managed.findChild<QWebEngineView *>();
    const QPointer<QWebEnginePage> page = view->page();
    managed.resize(390, 656);
    QTRY_COMPARE(managed.width(), 390);
    auto *newTerminal = managed.findChild<QPushButton *>("terminalNew");
    auto *targets = managed.findChild<QComboBox *>("terminalTargets");
    QVERIFY(newTerminal && targets);
    QTRY_VERIFY(tabs->geometry().top() > targets->geometry().bottom());
    for (auto *control : {static_cast<QWidget *>(newTerminal), static_cast<QWidget *>(targets)}) {
        QVERIFY(control->height() >= dockpipe::ui::touchTarget);
        QVERIFY(managed.rect().contains(QRect(control->mapTo(&managed, QPoint()), control->size())));
    }
    auto *compactClose = tabs->findChild<QToolButton *>("terminalTabClose");
    QVERIFY(compactClose);
    QVERIFY(compactClose->width() >= dockpipe::ui::touchTarget);
    QVERIFY(compactClose->height() >= dockpipe::ui::touchTarget);
    QTRY_VERIFY(compactClose->visibleRegion().contains(compactClose->rect()));
    // The window manager can cap the requested height to the available screen.
    constexpr int maximumChromeHeight = 250;
    QTRY_VERIFY2(managed.height() - view->height() < maximumChromeHeight,
        qPrintable(QString("Terminal viewport height %1 in a %2-pixel window")
            .arg(view->height()).arg(managed.height())));
    QCOMPARE(managed.sessionId(), first);
    QCOMPARE(hub.sessionIds().size(), 1);
    QCOMPARE(view->page(), page.data());

    managed.resize(1180, 720);
    QTRY_VERIFY(managed.width() >= dockpipe::ui::compactWidth);
    managed.hide();
    managed.show();
    QCOMPARE(managed.sessionId(), first);
    QCOMPARE(hub.sessionIds().size(), 1);
    QCOMPARE(view->page(), page.data());
    managed.findChild<QPushButton *>("terminalNew")->click();
    const QString second = managed.sessionId();
    QVERIFY(second != first);
    QCOMPARE(tabs->count(), 2);
    QTRY_VERIFY(hub.running(second));
    tabs->setCurrentIndex(0);
    QCOMPARE(managed.sessionId(), first);
    QCOMPARE(view->page(), page.data());
    auto *closeSlot = tabs->tabButton(0, QTabBar::RightSide);
    QVERIFY(closeSlot);
    auto *close = closeSlot->findChild<QToolButton *>("terminalTabClose");
    QVERIFY(close);
    close->click();
    QCOMPARE(hub.sessionIds(), QStringList({second}));
    QCOMPARE(managed.sessionId(), second);
    QVERIFY(hub.send(second, "printf '\\nDockpipe terminal ready\\n'"));
    QTest::qWait(200);
    const QString screenshot = qEnvironmentVariable("DOCKPIPE_TERMINAL_SCREENSHOT");
    if (!screenshot.isEmpty())
        QVERIFY(managed.grab().save(screenshot));
    hub.closeSession(second);
    QCOMPARE(tabs->count(), 0);
    managed.hide();
    managed.show();
    QVERIFY(hub.sessionIds().isEmpty()); // Closing all tabs must not restart a shell.
    QVERIFY(managed.findChild<QWidget *>("terminalEmpty")->isVisible());
    managed.hide();
    const QString shared = hub.createSession(directory.path());
    QTRY_VERIFY(hub.running(shared));
    managed.show();
    QTest::mouseClick(tabs, Qt::LeftButton, {}, tabs->tabRect(0).center());
    QCOMPARE(managed.sessionId(), shared);
    QCOMPARE(hub.sessionIds().size(), 1);
    managed.hide();
    {
        TerminalWidget reuse(hub, directory.path());
        reuse.show();
        QCOMPARE(reuse.sessionId(), shared);
        QCOMPARE(hub.sessionIds().size(), 1);
    }
    QVERIFY(hub.running(shared));
    hub.closeSession(shared);
    {
        TerminalWidget failed(hub, directory.filePath("missing-directory"));
        failed.show();
        QCOMPARE(hub.sessionIds().size(), 1);
        QTRY_VERIFY(!hub.error(failed.sessionId()).isEmpty());
        failed.hide();
        failed.show();
        QCOMPARE(hub.sessionIds().size(), 1); // A failed auto-start cannot loop.
        hub.closeSession(failed.sessionId());
    }
    QVERIFY(hub.sessionIds().isEmpty());
    QTRY_VERIFY_WITH_TIMEOUT(hub.findChildren<ManagedTerminalSession *>().isEmpty(), 10000);
#endif
}

void TerminalWidgetTest::shellChoicesPreserveExistingSessions()
{
#ifndef Q_OS_UNIX
    QSKIP("Shell-selection integration uses the local Unix shell; Windows has its native ConPTY fixture.");
#else
    QTemporaryDir directory;
    TerminalHub hub(TerminalLaunchContext::Local);
    TerminalWidget managed(hub, directory.path());
    auto *shells = managed.findChild<QComboBox *>("terminalShells");
    auto *create = managed.findChild<QPushButton *>("terminalNew");
    QVERIFY(shells && create);
    const auto profiles = hub.shellCatalog().profiles();
    QVERIFY(!profiles.isEmpty());
    const auto profile = profiles.first();
    shells->setCurrentIndex(shells->findData(profile.id));
    create->click();
    const QString first = managed.sessionId();
    QVERIFY(!first.isEmpty());
    QTRY_VERIFY(hub.running(first));
    QVERIFY(hub.title(first).startsWith(profile.label));

    // Selecting a shell controls a new session, never replaces a running one.
    create->click();
    const QString second = managed.sessionId();
    QVERIFY(!second.isEmpty() && second != first);
    QTRY_VERIFY(hub.running(second));
    QVERIFY(hub.running(first));
    QCOMPARE(hub.sessionIds().size(), 2);
    QVERIFY(hub.createSession(directory.path(), "removed-profile").isEmpty());
    QVERIFY(hub.creationError().contains("no longer available"));
    QCOMPARE(hub.sessionIds().size(), 2);

    QString dashboardFirst;
    QString dashboardSecond;
    {
        TerminalWidget dashboard(hub, directory.path(), nullptr, TerminalWidget::Mode::Dashboard);
        auto *menu = dashboard.findChild<QMenu *>("terminalShellMenu");
        QVERIFY(menu);
        const auto launchProfile = [&] {
            for (auto *action : menu->actions()) {
                if (action->data().toString() == profile.id) {
                    action->trigger();
                    return true;
                }
            }
            return false;
        };
        QVERIFY(launchProfile());
        dashboardFirst = dashboard.sessionId();
        QVERIFY(launchProfile());
        dashboardSecond = dashboard.sessionId();
        QVERIFY(dashboardSecond != dashboardFirst);
        QTRY_VERIFY(hub.running(dashboardFirst));
        QTRY_VERIFY(hub.running(dashboardSecond));
        QCOMPARE(hub.sessionIds().size(), 4);
    }
    QVERIFY(!hub.sessionIds().contains(dashboardFirst));
    QVERIFY(!hub.sessionIds().contains(dashboardSecond));
    QVERIFY(hub.running(first) && hub.running(second));
    hub.closeSession(first);
    hub.closeSession(second);
    QTRY_VERIFY_WITH_TIMEOUT(hub.findChildren<ManagedTerminalSession *>().isEmpty(), 10000);
#endif
}

void TerminalWidgetTest::canvasTransparencyAndStacking()
{
    if (QGuiApplication::platformName() != "xcb")
        QSKIP("Compositor pixel checks require the native X11 test session.");
    TerminalSettings settings;
    settings.theme = "amber";
    settings.opacity = 60;
    settings.backgroundTarget = "canvas";
    QVERIFY(TerminalPreferences::instance()->save(settings));
    QTemporaryDir directory;
    TerminalHub hub(TerminalLaunchContext::Local);
    DashboardWorkspace workspace("terminal-stacking-fixture");
    workspace.resize(900, 650);
    auto *underlay = new QWidget(&workspace);
    QPalette underlayPalette = underlay->palette();
    underlayPalette.setColor(QPalette::Window, QColor(200, 60, 120));
    underlay->setPalette(underlayPalette);
    underlay->setAutoFillBackground(true);
    underlay->setGeometry(workspace.rect());
    underlay->show();
    auto *terminal = new TerminalWidget(hub, directory.path(), nullptr, TerminalWidget::Mode::Dashboard);
    QVERIFY(workspace.addPanel("terminal", "Terminal", terminal));
    workspace.show();
    workspace.raise();
    workspace.activateWindow();
    QTRY_VERIFY_WITH_TIMEOUT(terminal->property("terminalRendererReady").toBool(), 10000);
    auto *view = terminal->findChild<QWebEngineView *>("terminalDisplay");
    QVERIFY(view);

    const QPoint sample(40, view->height() - 40);
    const auto screenPixel = [&]() {
        const QPoint global = view->mapToGlobal(sample);
        return workspace.screen()->grabWindow(0, global.x(), global.y(), 1, 1).toImage().pixelColor(0, 0);
    };
    const auto near = [](const QColor &actual, const QColor &expected) {
        return qAbs(actual.red() - expected.red()) <= 4
            && qAbs(actual.green() - expected.green()) <= 4
            && qAbs(actual.blue() - expected.blue()) <= 4;
    };
    view->setFocus();
    QTest::qWait(300);
    qInfo() << "Focused terminal pixel" << screenPixel();
    QVERIFY2(near(screenPixel(), QColor(99, 38, 55)), "Focused terminal must blend with the canvas underlay");
    auto *overlay = new QPushButton("Foreground panel", &workspace);
    overlay->setStyleSheet("background: rgb(40, 180, 220); border: none;");
    overlay->setGeometry(QRect(view->mapTo(&workspace, sample) - QPoint(20, 20), QSize(150, 100)));
    overlay->show();
    overlay->raise();
    overlay->setFocus();
    QTest::qWait(300);
    qInfo() << "Foreground panel pixel" << screenPixel();
    QVERIFY2(near(screenPixel(), QColor(40, 180, 220)), "Foreground widgets must cover the terminal renderer");
    overlay->hide();
    view->setFocus();
    QTest::qWait(300);
    QVERIFY2(near(screenPixel(), QColor(99, 38, 55)), "Returning focus must retain terminal opacity");
    workspace.removePanel("terminal");
    QTRY_VERIFY_WITH_TIMEOUT(hub.findChildren<ManagedTerminalSession *>().isEmpty(), 10000);
    QVERIFY(TerminalPreferences::instance()->save(TerminalSettings()));
}

void TerminalWidgetTest::compactPanelOwnsOnlyItsSession()
{
#ifndef Q_OS_UNIX
    QSKIP("Native terminal fixture requires the Unix PTY backend.");
#else
    QVERIFY(TerminalPreferences::instance()->save(TerminalSettings()));
    QTemporaryDir directory;
    QVERIFY(directory.isValid());
    TerminalHub hub(TerminalLaunchContext::Local);
    const QString separate = hub.createSession(directory.path());
    QTRY_VERIFY(hub.running(separate));
    DashboardWorkspace workspace("compact-terminal-fixture");
    workspace.resize(800, 500);
    auto *terminal = new TerminalWidget(hub, directory.path(), nullptr, TerminalWidget::Mode::Dashboard);
    QVERIFY(workspace.addPanel("compact-terminal", "Terminal", terminal));
    QCOMPARE(hub.sessionIds(), QStringList{separate});
    QVERIFY(!terminal->findChild<QWebEngineView *>());
    workspace.show();
    QTRY_COMPARE(hub.sessionIds().size(), 2);
    const QString owned = terminal->sessionId();
    QVERIFY(!owned.isEmpty() && owned != separate);
    QTRY_VERIFY(hub.running(owned));
    QTRY_VERIFY_WITH_TIMEOUT(terminal->property("terminalRendererReady").toBool(), 10000);
    auto *view = terminal->findChild<QWebEngineView *>("terminalDisplay");
    QVERIFY(view);
    QPointer<QWebEnginePage> page = view->page();
    QPointer<QWebEngineProfile> profile = view->page()->profile();
    QVERIFY(!terminal->findChild<QWidget *>("terminalToolbar")->isVisible());
    auto *terminalStatus = terminal->findChild<QLabel *>("terminalStatus");
    QVERIFY2(!terminalStatus->isVisible(), qPrintable(terminalStatus->text()));
    QVERIFY(!terminal->findChild<QPushButton *>("terminalNew")->isVisible());
    QVERIFY(!terminal->findChild<QPushButton *>("terminalClose")->isVisible());
    QCOMPARE(view->contextMenuPolicy(), Qt::ActionsContextMenu);
    QVERIFY(terminal->findChild<QAction *>("terminalSettingsAction"));
    QSignalSpy open(terminal, &TerminalWidget::openFullViewRequested);
    terminal->findChild<QAction *>("terminalOpenFullViewAction")->trigger();
    QCOMPARE(open.size(), 1);
    for (int iteration = 0; iteration < 5; ++iteration) {
        workspace.hide();
        workspace.setMode("tiling");
        workspace.show();
        workspace.setMode("canvas");
        QApplication::processEvents();
    }
    QCOMPARE(terminal->sessionId(), owned);
    QCOMPARE(view->page(), page.data());
    QCOMPARE(hub.sessionIds().size(), 2);
    {
        TerminalWidget managed(hub, directory.path());
        auto *selector = managed.findChild<QComboBox *>("terminalSessions");
        selector->setCurrentIndex(selector->findData(owned));
        QCOMPARE(managed.sessionId(), owned);
    }
    QVERIFY(hub.running(owned));
    workspace.grab().save("/tmp/dockpipe-terminal-compact.png");
    workspace.removePanel("compact-terminal");
    QCOMPARE(hub.sessionIds(), QStringList{separate});
    QVERIFY(hub.running(separate));
    QTRY_VERIFY(page.isNull());
    QTRY_VERIFY(profile.isNull());

    workspace.hide();
    auto *hidden = new TerminalWidget(hub, directory.path(), nullptr, TerminalWidget::Mode::Dashboard);
    QVERIFY(workspace.addPanel("hidden-terminal", "Terminal", hidden));
    workspace.setMode("tiling");
    QCOMPARE(hub.sessionIds(), QStringList{separate});
    workspace.removePanel("hidden-terminal");
    QCOMPARE(hub.sessionIds(), QStringList{separate});

    auto *closed = new TerminalWidget(hub, directory.path(), nullptr, TerminalWidget::Mode::Dashboard);
    QVERIFY(workspace.addPanel("closed-terminal", "Terminal", closed));
    workspace.show();
    QTRY_COMPARE(hub.sessionIds().size(), 2);
    const QString closedId = closed->sessionId();
    hub.closeSession(closedId);
    workspace.hide();
    workspace.show();
    QCOMPARE(hub.sessionIds(), QStringList{separate});
    QVERIFY(closed->sessionId().isEmpty());
    QVERIFY(closed->findChild<QLabel *>("terminalStatus")->isVisible());
    workspace.removePanel("closed-terminal");
    QVERIFY(hub.running(separate));
    hub.closeSession(separate);
    QTRY_VERIFY_WITH_TIMEOUT(hub.findChildren<ManagedTerminalSession *>().isEmpty(), 10000);
#endif
}

void TerminalWidgetTest::terminalAndComposer()
{
#ifndef Q_OS_UNIX
    QSKIP("Native terminal fixture requires the Unix PTY backend.");
#else
    QTemporaryDir directory;
    QVERIFY(directory.isValid());
    TerminalHub hub(TerminalLaunchContext::Local);
    QWidget desktopUnderlay;
    desktopUnderlay.setWindowFlags(Qt::Tool | Qt::FramelessWindowHint | Qt::BypassWindowManagerHint);
    desktopUnderlay.setAutoFillBackground(true);
    QPalette desktopPalette = desktopUnderlay.palette();
    desktopPalette.setColor(QPalette::Window, QColor(40, 180, 220));
    desktopUnderlay.setPalette(desktopPalette);
    desktopUnderlay.setGeometry(60, 60, 1000, 700);
    desktopUnderlay.show();
    TerminalTestHost host;
    host.setAttribute(Qt::WA_TranslucentBackground);
    host.setWindowFlags(Qt::FramelessWindowHint | Qt::BypassWindowManagerHint);
    host.setGeometry(60, 60, 1000, 700);
    DashboardWorkspace workspace("terminal-fixture", &host);
    auto *hostLayout = new QVBoxLayout(&host);
    hostLayout->setContentsMargins(0, 0, 0, 0);
    hostLayout->addWidget(&workspace);
    auto *terminal = new TerminalWidget(hub, directory.path());
    QVERIFY(workspace.addPanel("terminal-test", "Terminal", terminal));
    host.show();
    QCOMPARE(hub.sessionIds().size(), 1);
    QCOMPARE(hub.sessionIds().size(), 1);
    QVERIFY(!terminal->isWindow());
    QCOMPARE(terminal->window(), &host);
    QVERIFY(!workspace.isFullScreen());
    const QString first = terminal->sessionId();
    QTRY_VERIFY_WITH_TIMEOUT(hub.running(first), 3000);
    QTRY_VERIFY_WITH_TIMEOUT(terminal->property("terminalRendererReady").toBool(), 10000);
    auto *view = terminal->findChild<QWebEngineView *>();
    QVERIFY(view);
    QPointer<QWebEnginePage> retainedPage = view->page();
    QPointer<QWebEngineProfile> retainedProfile = view->page()->profile();
    QVERIFY(retainedProfile->isOffTheRecord());
    QTest::qWait(150);
    // Disable echo before asserting output, so command text cannot satisfy the fixture.
    QVERIFY2(hub.send(first, "stty -echo"), qPrintable(hub.error(first)));
    QVERIFY(hub.send(first, "printf '\\nRENDERED_%s\\n' terminal"));
    QString rendered;
    const auto readScreen = [&]() {
        auto resultState = std::make_shared<QPair<bool, QString>>();
        retainedPage->runJavaScript(
            "Array.from({length:dockpipeTerminal.buffer.active.length},(_,i)=>dockpipeTerminal.buffer.active.getLine(i).translateToString()).join('\\n')",
            [resultState](const QVariant &result) { resultState->second = result.toString(); resultState->first = true; });
        QElapsedTimer deadline;
        deadline.start();
        while (!resultState->first && deadline.elapsed() < 2000)
            QTest::qWait(10);
        rendered = resultState->second;
        return resultState->first;
    };
    QTRY_VERIFY_WITH_TIMEOUT(readScreen() && rendered.contains("RENDERED_terminal"), 5000);

    // Exercise actual key events through xterm and WebChannel, not just the hub.
    view->setFocus();
    QWidget *keyboardTarget = view->focusProxy() ? view->focusProxy() : view;
    QTest::mouseClick(keyboardTarget, Qt::LeftButton, {}, QPoint(12, 12));
    QTest::keyClicks(keyboardTarget, "printf bridge > bridge-input.txt");
    QTest::keyClick(keyboardTarget, Qt::Key_Return);
    QTRY_VERIFY_WITH_TIMEOUT(QFile::exists(directory.filePath("bridge-input.txt")), 3000);

    QCOMPARE(TerminalPreferences::instance()->settings().opacity, 100);
    // Software rendering must allocate the alpha surface before opacity changes.
    // The terminal DOM provides the opaque background at the default setting.
    QCOMPARE(view->page()->backgroundColor().alpha(), 0);
    const auto scriptValue = [&](const QString &script) {
        auto result = std::make_shared<QPair<bool, QVariant>>();
        retainedPage->runJavaScript(script, [result](const QVariant &value) {
            result->first = true;
            result->second = value;
        });
        QElapsedTimer deadline;
        deadline.start();
        while (!result->first && deadline.elapsed() < 2000)
            QTest::qWait(10);
        return result->second;
    };
    TerminalSettings appearance = TerminalPreferences::instance()->settings();
    appearance.theme = "amber";
    appearance.fontSize = 15;
    appearance.cursorStyle = "bar";
    appearance.scanlines = true;
    appearance.glow = true;
    QVERIFY(TerminalPreferences::instance()->save(appearance));
    QTRY_COMPARE_WITH_TIMEOUT(scriptValue("dockpipeTerminal.options.fontSize").toInt(), 15, 3000);
    QCOMPARE(scriptValue("dockpipeTerminal.options.theme.foreground").toString(), QString("#ffbf69"));
    QCOMPARE(scriptValue("dockpipeTerminal.options.cursorStyle").toString(), QString("bar"));
    QVERIFY(scriptValue("document.body.classList.contains('scanlines') && document.body.classList.contains('glow')").toBool());
    QCOMPARE(view->page(), retainedPage.data());
    QCOMPARE(terminal->sessionId(), first);
    QVERIFY(hub.running(first));
    QTRY_VERIFY(readScreen() && rendered.contains("RENDERED_terminal"));
    appearance.opacity = 60;
    appearance.scanlines = false;
    const QPalette originalPalette = terminal->palette();
    QPalette underlay = originalPalette;
    underlay.setColor(QPalette::Window, QColor(40, 180, 220));
    terminal->setPalette(underlay);
    terminal->setAutoFillBackground(true);
    QVERIFY(TerminalPreferences::instance()->save(appearance));
    QCOMPARE(view->page()->backgroundColor().alpha(), 0);
    QTRY_VERIFY(scriptValue("document.getElementById('terminal').style.backgroundColor").toString().contains("0.6"));
    // Reserve the rest of the first row for sampling the background inside the xterm grid.
    QVERIFY(hub.send(first, "printf '\\033[2J\\033[HINK\\n'"));
    QTRY_COMPARE(scriptValue("dockpipeTerminal.buffer.active.getLine(dockpipeTerminal.buffer.active.viewportY)"
                             ".translateToString(true)").toString(), QStringLiteral("INK"));
    const QPoint backgroundSample(view->width() / 2, 12);

    QTest::qWait(200);
    const QImage opacityImage = workspace.grab().toImage();
    const QPoint samplePoint = view->mapTo(&workspace, backgroundSample);
    const QColor translucent = opacityImage.pixelColor(samplePoint * opacityImage.devicePixelRatio());
    qInfo() << "Terminal opacity pixel" << translucent;
    workspace.grab().save("/tmp/dockpipe-terminal-opacity.png");
    QVERIFY2(qAbs(translucent.red() - 35) <= 3 && qAbs(translucent.green() - 86) <= 3
        && qAbs(translucent.blue() - 95) <= 3,
        "60% Amber must blend with the contrasting native underlay, not an opaque browser canvas");
    appearance.backgroundTarget = "desktop";
    QVERIFY(TerminalPreferences::instance()->save(appearance));
    QTest::qWait(200);
    QImage desktopImage(host.size() * host.devicePixelRatioF(), QImage::Format_ARGB32_Premultiplied);
    desktopImage.setDevicePixelRatio(host.devicePixelRatioF());
    desktopImage.fill(Qt::transparent);
    host.render(&desktopImage);
    const QColor desktopPixel = desktopImage.pixelColor(samplePoint * desktopImage.devicePixelRatio());
    qInfo() << "Terminal desktop pixel" << desktopPixel;
    QVERIFY2(qAbs(desktopPixel.alpha() - 153) <= 3,
        "Desktop mode must preserve 60% alpha through the native window rather than blending into its panel");
    bool opaqueText = false;
    const QRect textArea(view->mapTo(&host, QPoint(8, 8)), QSize(view->width() - 24, 80));
    for (int y = textArea.top(); y < textArea.bottom() && !opaqueText; ++y) {
        for (int x = textArea.left(); x < textArea.right(); ++x) {
            const QColor pixel = desktopImage.pixelColor(QPoint(x, y) * desktopImage.devicePixelRatio());
            if (pixel.alpha() == 255 && qGray(pixel.rgb()) > 100) {
                opaqueText = true;
                break;
            }
        }
    }
    QVERIFY2(opaqueText, "Desktop transparency must not fade the terminal glyphs");
    QCOMPARE(desktopImage.pixelColor(QPoint(5, 5) * desktopImage.devicePixelRatio()).alpha(), 255);
    // X11 can read the compositor output directly. Other platforms need their
    // native capture/permission fixture; an ARGB backing image alone is not proof.
    if (QGuiApplication::platformName() == "xcb") {
        const QPoint globalSample = view->mapToGlobal(backgroundSample);
        const QImage composite = workspace.screen()->grabWindow(0, globalSample.x(), globalSample.y(), 1, 1).toImage();
        QVERIFY(!composite.isNull());
        const QColor compositePixel = composite.pixelColor(0, 0);
        qInfo() << "Terminal compositor pixel" << compositePixel;
        QVERIFY2(qAbs(compositePixel.red() - 35) <= 3 && qAbs(compositePixel.green() - 86) <= 3
            && qAbs(compositePixel.blue() - 95) <= 3,
            "Desktop target must visibly composite with the native window behind DockPipe");
    }
    workspace.grab().save("/tmp/dockpipe-terminal-desktop.png");
    terminal->setAutoFillBackground(false);
    terminal->setPalette(originalPalette);
    appearance.backgroundTarget = "canvas";
    QVERIFY(TerminalPreferences::instance()->save(appearance));
    {
        QWidget canvasUnderlay(&workspace);
        QPalette canvasPalette = canvasUnderlay.palette();
        canvasPalette.setColor(QPalette::Window, QColor(200, 60, 120));
        canvasUnderlay.setPalette(canvasPalette);
        canvasUnderlay.setAutoFillBackground(true);
        canvasUnderlay.setGeometry(workspace.rect());
        canvasUnderlay.show();
        canvasUnderlay.lower();
        QTest::qWait(200);
        QVERIFY(terminal->parentWidget()->property("canvasPanelTransparent").toBool());
        const QImage canvasImage = workspace.grab().toImage();
        const QColor canvasPixel = canvasImage.pixelColor(samplePoint * canvasImage.devicePixelRatio());
        qInfo() << "Terminal canvas pixel" << canvasPixel;
        QVERIFY2(qAbs(canvasPixel.red() - 99) <= 3 && qAbs(canvasPixel.green() - 38) <= 3
            && qAbs(canvasPixel.blue() - 55) <= 3,
            "Canvas mode must show a sibling panel behind the terminal instead of its solid frame");
        canvasImage.save("/tmp/dockpipe-terminal-canvas.png");
    }
    appearance.backgroundTarget = "panel";
    appearance.opacity = 100;
    appearance.scanlines = true;
    QVERIFY(TerminalPreferences::instance()->save(appearance));
    QCOMPARE(view->page()->backgroundColor().alpha(), 0);
    QTest::qWait(150);
    QTRY_COMPARE(scriptValue("getComputedStyle(document.querySelector('.xterm-viewport')).backgroundColor").toString(),
        QString("rgba(0, 0, 0, 0)"));
    const QImage opaqueImage = view->grab().toImage();
    const QColor background = opaqueImage.pixelColor(backgroundSample * opaqueImage.devicePixelRatio());
    QVERIFY2(background.red() >= 23 && background.red() <= 35, "Terminal viewport must show the Amber background, not a black fallback");
    workspace.grab().save("/tmp/dockpipe-terminal-amber.png");

    // The controls must alter the rendered halo, not just persist new numbers.
    appearance.glowStrength = 0;
    QVERIFY(TerminalPreferences::instance()->save(appearance));
    QTRY_COMPARE(scriptValue("getComputedStyle(document.querySelector('.xterm-screen')).filter").toString(), QString("none"));
    QTest::qWait(150);
    const QImage withoutGlow = view->grab().toImage();
    appearance.glowStrength = 100;
    appearance.glowSpread = 8;
    QVERIFY(TerminalPreferences::instance()->save(appearance));
    QTRY_VERIFY(scriptValue("getComputedStyle(document.querySelector('.xterm-screen')).filter").toString().contains("8px"));
    QTest::qWait(150);
    const QImage withGlow = view->grab().toImage();
    QCOMPARE(withGlow.size(), withoutGlow.size());
    int brighterPixels = 0;
    for (int y = 0; y < qMin(100, withGlow.height()); ++y) {
        for (int x = 0; x < withGlow.width(); ++x) {
            if (qGray(withGlow.pixel(x, y)) > qGray(withoutGlow.pixel(x, y)) + 5)
                ++brighterPixels;
        }
    }
    QVERIFY2(brighterPixels > 100, "Increasing glow strength and spread must visibly brighten the halo around terminal text");
    workspace.grab().save("/tmp/dockpipe-terminal-glow.png");

    terminal->findChild<QPushButton *>("terminalSettings")->click();
    QTRY_VERIFY(host.findChild<QDialog *>("terminalSettingsDialog"));
    auto *settings = host.findChild<QDialog *>("terminalSettingsDialog");
    QTRY_VERIFY(settings->isVisible());
    QVERIFY(settings->grab().save("/tmp/dockpipe-terminal-settings.png"));
    settings->reject();
    QCOMPARE(terminal->sessionId(), first);
    QCOMPARE(hub.sessionIds().size(), 1);

    SendInputWidget composer(hub);
    composer.show();
    auto *targets = composer.findChild<QComboBox *>("sendInputTarget");
    auto *input = composer.findChild<QPlainTextEdit *>("sendInputText");
    auto *send = composer.findChild<QPushButton *>("sendInputButton");
    QVERIFY(!send->isEnabled());
    targets->setCurrentIndex(targets->findData(first));
    QVERIFY(send->isEnabled());
    input->setPlainText("printf selected > selected-target.txt");
    send->click();
    QTRY_VERIFY_WITH_TIMEOUT(QFile::exists(directory.filePath("selected-target.txt")), 3000);
    QTRY_VERIFY(input->toPlainText().isEmpty());

    QSignalSpy outputFrames(terminal, &TerminalWidget::renderOutput);
    appearance.backgroundTarget = "desktop";
    appearance.opacity = 60;
    QVERIFY(TerminalPreferences::instance()->save(appearance));
    qint64 switchDuration = 0;
    {
#ifdef Q_OS_MACOS
        MacInteractionActivity activity;
#endif
        QElapsedTimer elapsed;
        elapsed.start();
        for (int i = 0; i < 20; ++i) {
            workspace.setMode("tiling");
            QApplication::processEvents();
            workspace.setMode("canvas");
            QApplication::processEvents();
        }
        switchDuration = elapsed.elapsed();
    }

    QCOMPARE(terminal->sessionId(), first);
    QCOMPARE(view->page(), retainedPage.data());
    QCOMPARE(hub.sessionIds().size(), 1);
    QVERIFY(switchDuration < 4000);
    QVERIFY(hub.send(first, "printf '\\nAFTER_%s\\n' layout"));
    QTRY_VERIFY_WITH_TIMEOUT(readScreen() && rendered.contains("AFTER_layout"), 5000);

    // WebChannel input queued against the old view generation must not reach a
    // newly selected shell, including terminal-generated query responses.
    QVERIFY(!outputFrames.isEmpty());
    const int oldGeneration = outputFrames.last().at(2).toInt();
    QVERIFY2(hub.running(first), qPrintable(hub.error(first)));
    QCOMPARE(targets->currentData().toString(), first);
    const QString second = hub.createSession(directory.path());
    QVERIFY2(hub.running(first), qPrintable(hub.error(first)));
    auto *sessions = terminal->findChild<QComboBox *>("terminalSessions");
    sessions->setCurrentIndex(sessions->findData(second));
    terminal->terminalInput("printf wrong > stale-input.txt\r", oldGeneration);
    QTest::qWait(150);
    QVERIFY(!QFile::exists(directory.filePath("stale-input.txt")));
    QCOMPARE(targets->currentData().toString(), first);
    hub.closeSession(first);
    QVERIFY(!send->isEnabled());
    input->setPlainText("preserve me");
    QMetaObject::invokeMethod(send, "clicked");
    QCOMPARE(input->toPlainText(), QString("preserve me"));
    QCOMPARE(targets->currentData().toString(), QString());

    // Hidden views keep a bounded native replay window and do not dispatch JS.
    workspace.hide();
    QTest::qWait(100);
    outputFrames.clear();
    // Use a separate core event loop to supply input independently of Cocoa
    // GUI scheduling. Its single outstanding heartbeat cannot queue a burst.
    QProcess heartbeat;
    heartbeat.start(QCoreApplication::applicationFilePath(), {"--heartbeat-source"});
    QVERIFY2(heartbeat.waitForReadyRead(3000), qPrintable(heartbeat.errorString()));
    QCOMPARE(heartbeat.readAllStandardOutput(), QByteArray("R"));

    bool floodStarted = false;
    bool replayOverflowed = false;
    {
        QEventLoop warmupLoop;
        QTimer warmupDeadline;
        warmupDeadline.setSingleShot(true);
        warmupDeadline.setTimerType(Qt::PreciseTimer);
        connect(&warmupDeadline, &QTimer::timeout, &warmupLoop, &QEventLoop::quit);
        QElapsedTimer warmupElapsed;
        warmupElapsed.start();
        const auto observeReplay = [&]() {
            if (warmupElapsed.elapsed() >= 3000)
                return;
            quint64 warmupCursor = 0;
            bool warmupTruncated = false;
            hub.readOutput(second, warmupCursor, warmupTruncated);
            if (warmupTruncated && warmupElapsed.elapsed() < 3000) {
                replayOverflowed = true;
                warmupLoop.quit();
            }
        };
        const auto warmupOutput = connect(&hub, &TerminalHub::outputAvailable,
            &warmupLoop, [&](const QString &id) {
                if (id == second)
                    observeReplay();
            });
        warmupDeadline.start(3000);
        floodStarted = hub.send(second, "stty -echo; yes bounded-output");
        if (floodStarted) {
            observeReplay();
            if (!replayOverflowed)
                warmupLoop.exec();
        }
        disconnect(warmupOutput);
        warmupDeadline.stop();
        qInfo() << "Hidden terminal flood replay warmup elapsed ms" << warmupElapsed.elapsed()
                << "overflow observed" << replayOverflowed;
    }
    QVERIFY(floodStarted);
    QVERIFY2(replayOverflowed, "The hidden flood must overflow the replay window within three seconds before measuring fairness");
    int timerTicks = 0;
    int measuredOutputBatches = 0;
    bool heartbeatProtocolValid = true;
    {
        QEventLoop floodLoop;
        QElapsedTimer floodElapsed;
        connect(&hub, &TerminalHub::outputAvailable, &floodLoop, [&](const QString &id) {
            if (id == second && floodElapsed.elapsed() < floodDurationMs)
                ++measuredOutputBatches;
        });
        connect(&heartbeat, &QProcess::readyReadStandardOutput, &floodLoop, [&]() {
            if (heartbeat.readAllStandardOutput() != "H") {
                heartbeatProtocolValid = false;
                floodLoop.quit();
                return;
            }
            if (floodElapsed.elapsed() >= floodDurationMs)
                return;

            ++timerTicks;
            if (heartbeat.write("A", 1) != 1) {
                heartbeatProtocolValid = false;
                floodLoop.quit();
            }
        });
        floodElapsed.start();
        QVERIFY(heartbeat.write("A", 1) == 1);
        QTimer::singleShot(floodDurationMs, Qt::PreciseTimer, &floodLoop, &QEventLoop::quit);
        floodLoop.exec();
    }
    heartbeat.closeWriteChannel();
    QVERIFY(heartbeat.waitForFinished(3000));
    QCOMPARE(heartbeat.exitStatus(), QProcess::NormalExit);
    QCOMPARE(heartbeat.exitCode(), 0);
    QVERIFY(heartbeatProtocolValid);
    qInfo() << "Hidden terminal flood heartbeat ticks" << timerTicks
            << "output batches" << measuredOutputBatches;
    QVERIFY(timerTicks >= 10);
    QVERIFY2(measuredOutputBatches > 0, "Terminal output must keep advancing during the fairness measurement");
    QCOMPARE(outputFrames.size(), 0);
    QVERIFY(hub.sendBytes(second, QByteArray(1, '\x03')));
    QTest::qWait(100);
    quint64 cursor = 0;
    bool truncated = false;
    const QByteArray chunk = hub.readOutput(second, cursor, truncated);
    QVERIFY(truncated);
    QVERIFY(chunk.size() <= 32 * 1024);
    workspace.show();
    QTRY_VERIFY_WITH_TIMEOUT(outputFrames.size() > 0, 3000);
    // The prompt can reach the renderer while Qt is still repainting the restored workspace.
    QVERIFY(hub.send(second, "printf '\\nIDLE_%s\\n' settled"));
    QTRY_VERIFY_WITH_TIMEOUT(readScreen() && rendered.contains("IDLE_settled"), 3000);
    {
        TerminalIdleObserver quiet;
        connect(terminal, &TerminalWidget::renderOutput, &quiet, &TerminalIdleObserver::activity);
        connect(&hub, &TerminalHub::outputAvailable, &quiet, [&](const QString &id) {
            if (id == second)
                quiet.activity();
        });
        QTRY_VERIFY2_WITH_TIMEOUT(quiet.quietMilliseconds() >= 250,
            "Terminal output and Qt painting must settle before sampling idle CPU.", 3000);
    }

    outputFrames.clear();
    QEventLoop idle;
    QElapsedTimer sampleDuration;
    QTimer::singleShot(700, Qt::PreciseTimer, &idle, &QEventLoop::quit);
    sampleDuration.start();
    const std::clock_t idleStart = std::clock();
    idle.exec();
    const double cpuSeconds = double(std::clock() - idleStart) / CLOCKS_PER_SEC;
    const double elapsedSeconds = double(sampleDuration.nsecsElapsed()) / 1000000000.0;
    const double idleCpuPercent = 100.0 * cpuSeconds / elapsedSeconds;
    QCOMPARE(outputFrames.size(), 0);
    qInfo("Terminal: 40 layout switches %lld ms; hidden flood heartbeat %d; idle parent CPU %.2f%%",
        static_cast<long long>(switchDuration), timerTicks, idleCpuPercent);
    QVERIFY(idleCpuPercent < 10.0);
    workspace.grab().save("/tmp/dockpipe-terminal-widget.png");

    // Navigation cannot turn the privileged terminal page into a remote browser.
    view->load(QUrl("https://example.invalid/"));
    QTest::qWait(100);
    QCOMPARE(view->url(), QUrl("qrc:/terminal/index.html"));
    hub.closeSession(second);
    QVERIFY(hub.sessionIds().isEmpty());
    workspace.removePanel("terminal-test");
    QTest::qWait(100);
    QImage closedImage(host.size(), QImage::Format_ARGB32_Premultiplied);
    closedImage.fill(Qt::transparent);
    host.render(&closedImage);
    QCOMPARE(closedImage.pixelColor(samplePoint).alpha(), 255);
    QTRY_VERIFY(retainedPage.isNull());
    QTRY_VERIFY(retainedProfile.isNull());
    QTRY_VERIFY_WITH_TIMEOUT(hub.findChildren<ManagedTerminalSession *>().isEmpty(), 10000);
    // Failed sessions count toward the same finite registry until closed.
    for (int index = 0; index < 8; ++index)
        QVERIFY(!hub.createSession(directory.filePath("missing-directory")).isEmpty());
    QVERIFY(hub.createSession(directory.path()).isEmpty());
    QCOMPARE(hub.sessionIds().size(), 8);
    for (const QString &id : hub.sessionIds())
        hub.closeSession(id);
    QVERIFY(hub.sessionIds().isEmpty());
#endif
}

int main(int argc, char **argv)
{
#ifdef Q_OS_UNIX
    if (argc == 2 && QByteArrayView(argv[1]) == "--heartbeat-source")
        return runHeartbeatSource(argc, argv);
#endif
    if (qEnvironmentVariableIsEmpty("QT_QUICK_BACKEND"))
        qputenv("QT_QUICK_BACKEND", "software");
    QCoreApplication::setAttribute(Qt::AA_ShareOpenGLContexts);
    qputenv("SHELL", "/bin/sh");
    QTemporaryDir storage;
    qputenv("XDG_CONFIG_HOME", storage.path().toUtf8());
    qputenv("XDG_CACHE_HOME", storage.path().toUtf8());
    qputenv("XDG_DATA_HOME", storage.path().toUtf8());
    QApplication application(argc, argv);
    application.setStyle("Fusion");
    applyDockpipeLauncherTheme(application);
    previewDockpipeLauncherTheme(application, qEnvironmentVariable("DOCKPIPE_TEST_THEME") == "light"
        ? LauncherThemeMode::Light : LauncherThemeMode::Dark);
    const QString settingsImages = qEnvironmentVariable("DOCKPIPE_TERMINAL_SETTINGS_IMAGES");
    const bool requireSplitSession = qEnvironmentVariableIsSet("DOCKPIPE_TEST_REQUIRE_SPLIT_SESSION");
    if (!settingsImages.isEmpty() && !requireSplitSession) {
        TerminalSettingsDialog dialog;
        dialog.show();
        QTest::qWait(100);
        if (!dialog.grab().save(settingsImages + "-appearance.png"))
            return 1;
        dialog.findChild<QTabWidget *>("settingsTabs")->setCurrentIndex(1);
        QTest::qWait(100);
        if (!dialog.grab().save(settingsImages + "-effects.png"))
            return 1;
        return 0;
    }
    TerminalWidgetTest test;
    const int result = QTest::qExec(&test, argc, argv);
    // QtTest can return success when one slot skipped and another passed.
    if (result == 0 && requireSplitSession && !test.splitSessionVerified) {
        qCritical("Required splitViewKeepsInteractiveSession did not complete.");
        return 1;
    }

    return result;
}
#include "TerminalWidgetTest.moc"
