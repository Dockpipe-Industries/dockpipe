#include "RemoteAccessMonitor.h"
#include "HardwareKeyDialog.h"
#include "NotificationBell.h"
#include <QLabel>
#include <QLineEdit>
#include "Theme.h"
#include <QDialog>
#include <QDialogButtonBox>
#include <QMenu>
#include <QAction>
#include <QMainWindow>
#include <QMenuBar>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QScrollBar>
#include <QVBoxLayout>

#include <QApplication>
#include <QCoreApplication>
#include <QDesktopServices>
#include <QDir>
#include <QElapsedTimer>
#include <QFile>
#include <QJsonDocument>
#include <QJsonObject>
#include <QPointer>
#include <QProcess>
#include <QTemporaryDir>
#include <QThread>
#include <QUrl>
#include <cstdio>
#include <cstring>
#include <functional>

#define CHECK(value) do { if (!(value)) { std::fprintf(stderr, "Remote access monitor assertion at %d: %s\n", __LINE__, #value); return 1; } } while (false)

static bool waitUntil(const std::function<bool()> &predicate)
{
    QElapsedTimer timer;
    timer.start();
    while (timer.elapsed() < 5000) {
        QApplication::processEvents();
        QCoreApplication::sendPostedEvents(nullptr, QEvent::DeferredDelete);
        if (predicate())
            return true;
        QThread::msleep(10);
    }
    return false;
}

static QByteArray readFile(const QString &path)
{
    QFile file(path);
    if (!file.open(QIODevice::ReadOnly))
        return {};
    return file.readAll();
}

static bool writeFile(const QString &path, const QByteArray &contents)
{
    QFile file(path);
    return file.open(QIODevice::WriteOnly) && file.write(contents) == contents.size();
}

class BrowserFixture : public QObject {
    Q_OBJECT
public:
    QUrl opened;

public slots:
    void open(const QUrl &url) { opened = url; }
};

static bool completeFixtureKey(const QStringList &arguments)
{
    const int interaction = arguments.indexOf("--interaction");
    if (interaction < 0 || arguments.value(interaction + 1) != "gui")
        return false;

    std::puts(R"({"event":"hardware-key-prompt","id":"0123456789abcdef0123456789abcdef","title":"Sign in to the Dockpipe network","details":"Account: test-admin","pin_required":true,"devices":[{"id":"fixture","name":"Test security key"}]})");
    std::fflush(stdout);
    QFile input;
    if (!input.open(stdin, QIODevice::ReadOnly))
        return false;

    const auto response = QJsonDocument::fromJson(input.readLine(8192)).object();
    return response.value("device").toString() == "fixture" && response.value("pin").toString() == "1234";
}

static int runFixture()
{
    const QDir directory(qEnvironmentVariable("DOCKPIPE_TEST_ROOT"));
    const QStringList arguments = QCoreApplication::arguments().mid(1);
    QFile calls(directory.filePath(QStringLiteral("calls")));
    if (!calls.open(QIODevice::WriteOnly | QIODevice::Append))
        return 2;
    calls.write(arguments.join(QLatin1Char(' ')).toUtf8() + '\n');
    calls.close();

    const QString command = arguments.value(1);
    if (command == QStringLiteral("info")) {
        const auto path = directory.filePath("role-info");
        if (!QFile::exists(path)) {
            std::puts(R"({"broker":{"mode":"local","service":{"state":"current"}}})");
            return 0;
        }

        const auto data = readFile(path);
        std::puts(data.constData());
        return 0;
    }
    if (command == QStringLiteral("unlock")) {
        if (!writeFile(directory.filePath(QStringLiteral("unlock-started")), "yes"))
            return 2;
        if (QFile::exists(directory.filePath(QStringLiteral("hold-unlock"))))
            QThread::sleep(30);
        if (QFile::exists(directory.filePath(QStringLiteral("fail-unlock")))) {
            std::fputs("Fixture authentication was cancelled.\n", stderr);
            return 1;
        }
        const auto browserMode = readFile(directory.filePath("browser-mode"));
        if (!browserMode.isEmpty()) {
            const int interaction = arguments.indexOf("--interaction");
            if (interaction < 0 || arguments.value(interaction + 1) != "gui")
                return 2;
            if ((browserMode == "built-in" || browserMode == "built-in-modal") && !completeFixtureKey(arguments))
                return 2;

            const QByteArray scheme = browserMode == "insecure" ? "http" : "https";
            const QString fixtureOrigin = qEnvironmentVariable("DOCKPIPE_TEST_BUILTIN_CALLBACK_ORIGIN",
                QStringLiteral("https://127.0.0.1:1"));
            const QString url = browserMode == "built-in-modal"
                ? fixtureOrigin + QStringLiteral("/oidc/authorize?state=test-state&redirect_uri=")
                    + QString::fromLatin1(QUrl::toPercentEncoding(fixtureOrigin + QStringLiteral("/v1/scoped-oidc-builtin-callback")))
                : QString::fromLatin1(scheme + "://identity.example.invalid/authorize?state=test-state");
            const auto frame = QJsonDocument(QJsonObject{
                {"event", "oidc-browser-sign-in"},
                {"url", url}
            }).toJson(QJsonDocument::Compact) + '\n';
            std::fputs(frame.constData(), stdout);
            std::fflush(stdout);

            QElapsedTimer timer;
            timer.start();
            const QString completionFile = browserMode == "built-in-modal"
                ? qEnvironmentVariable("DOCKPIPE_TEST_BUILTIN_CALLBACK_RECEIPT", directory.filePath("browser-complete"))
                : directory.filePath("browser-complete");
            while (!QFile::exists(completionFile)) {
                if (timer.elapsed() > 5000)
                    return 2;
                QThread::msleep(10);
            }
            return writeFile(directory.filePath("status"),
                R"({"supported":true,"authority_available":true,"locked":false,"scoped_client":true,"network_user":{"subject":"browser-user"},"detail":"Signed in as browser-user (member)."})") ? 0 : 2;
        }
        if (QFile::exists(directory.filePath(QStringLiteral("named-challenge")))) {
            if (!completeFixtureKey(arguments))
                return 2;

            return writeFile(directory.filePath(QStringLiteral("status")),
                R"({"supported":true,"authority_available":true,"locked":false,"scoped_client":true,"detail":"Signed in as test-admin (admin)."})") ? 0 : 2;
        }

        return writeFile(directory.filePath(QStringLiteral("status")),
                         R"({"supported":true,"authority_available":true,"locked":false})") ? 0 : 2;
    }

    if (command != QStringLiteral("security-status"))
        return 2;
    if (QFile::exists(directory.filePath(QStringLiteral("slow-status"))))
        QThread::msleep(150);
    if (QFile::exists(directory.filePath(QStringLiteral("fail-status")))) {
        std::fputs("Fixture authority cannot be reached.\n", stderr);
        return 1;
    }
    QFile output;
    if (!output.open(stdout, QIODevice::WriteOnly))
        return 2;
    const QByteArray status = readFile(directory.filePath(QStringLiteral("status")));
    return output.write(status) == status.size() && output.flush() ? 0 : 2;
}

int main(int argc, char **argv)
{
    if (argc > 1 && std::strcmp(argv[1], "remote") == 0) {
        QCoreApplication application(argc, argv);
        return runFixture();
    }

    QApplication application(argc, argv);
    QTemporaryDir directory;
    CHECK(directory.isValid());
    qputenv("DOCKPIPE_TEST_ROOT", directory.path().toUtf8());
#ifdef Q_OS_WIN
    const QString cliName = QStringLiteral("dockpipe.exe");
#else
    const QString cliName = QStringLiteral("dockpipe");
#endif
    const QString cliPath = directory.filePath(cliName);
    CHECK(QFile::copy(QCoreApplication::applicationFilePath(), cliPath));
    CHECK(QFile::setPermissions(cliPath, QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner));
    qputenv("DOCKPIPE_BIN", cliPath.toUtf8());
    const QString statusPath = directory.filePath(QStringLiteral("status"));
    const QByteArray lockedStatus = R"({"supported":true,"authority_available":true,"locked":true,"detail":"Fixture access is locked."})";
    CHECK(writeFile(statusPath, lockedStatus));
    CHECK(writeFile(directory.filePath(QStringLiteral("slow-status")), {}));

    RemoteAccessMonitor monitor;
    CHECK(monitor.state() == RemoteAccessMonitor::State::Checking);
    int unlockCompletions = 0;
    bool unlockSucceeded = false;
    QObject::connect(&monitor, &RemoteAccessMonitor::unlockFinished, &application, [&](bool succeeded) {
        ++unlockCompletions;
        unlockSucceeded = succeeded;
    });
    monitor.refresh();
    CHECK(monitor.busy());
    monitor.refresh();
    monitor.unlock();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(monitor.state() == RemoteAccessMonitor::State::Locked);
    CHECK(monitor.detail().startsWith(QStringLiteral("Remote access is locked. Authenticate to continue.")));
    CHECK(monitor.detail().contains(QStringLiteral("Fixture access is locked.")));
    const QString callsPath = directory.filePath(QStringLiteral("calls"));
    CHECK(readFile(callsPath) == "remote info --auth never\nremote security-status --auth never\n");
    CHECK(unlockCompletions == 0);
    CHECK(QFile::remove(directory.filePath(QStringLiteral("slow-status"))));

    monitor.unlock();
    CHECK(waitUntil([&]() { return unlockCompletions == 1; }));
    CHECK(unlockSucceeded && !monitor.busy());
    CHECK(monitor.state() == RemoteAccessMonitor::State::Unlocked);
    CHECK(monitor.detail() == QStringLiteral("Remote access is unlocked."));
    CHECK(readFile(callsPath).endsWith("remote unlock --auth auto\nremote security-status --auth never\n"));

    CHECK(writeFile(statusPath, lockedStatus));
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(monitor.state() == RemoteAccessMonitor::State::Locked);
    CHECK(writeFile(directory.filePath(QStringLiteral("fail-unlock")), {}));
    monitor.unlock();
    CHECK(waitUntil([&]() { return unlockCompletions == 2; }));
    CHECK(!unlockSucceeded && monitor.state() == RemoteAccessMonitor::State::Locked);
    CHECK(monitor.detail().contains(QStringLiteral("Fixture authentication was cancelled.")));
    const int failedUnlockCount = readFile(callsPath).count("remote unlock");
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(readFile(callsPath).count("remote unlock") == failedUnlockCount);
    CHECK(QFile::remove(directory.filePath(QStringLiteral("fail-unlock"))));

    CHECK(writeFile(directory.filePath(QStringLiteral("hold-unlock")), {}));
    CHECK(QFile::remove(directory.filePath(QStringLiteral("unlock-started"))));
    monitor.unlock();
    CHECK(waitUntil([&]() { return QFile::exists(directory.filePath(QStringLiteral("unlock-started"))); }));
    monitor.cancelUnlock();
    CHECK(waitUntil([&]() { return unlockCompletions == 3; }));
    CHECK(!unlockSucceeded && monitor.state() == RemoteAccessMonitor::State::Locked);
    CHECK(QFile::remove(directory.filePath(QStringLiteral("hold-unlock"))));

    CHECK(writeFile(statusPath, R"({"supported":false,"authority_available":true,"locked":true})"));
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(monitor.state() == RemoteAccessMonitor::State::Locked);
    CHECK(monitor.detail().contains(QStringLiteral("native lock capabilities are unavailable")));

    const QByteArray unavailableStatuses[]{
        R"({"supported":false,"authority_available":false,"locked":true,"detail":"Fixture authority unavailable."})",
        R"({"supported":true,"authority_available":true})",
        R"({"supported":true,"authority_available":true,"locked":"false"})",
        "not JSON"
    };
    for (const QByteArray &status : unavailableStatuses) {
        CHECK(writeFile(statusPath, status));
        monitor.refresh();
        CHECK(waitUntil([&]() { return !monitor.busy(); }));
        CHECK(monitor.state() == RemoteAccessMonitor::State::Unavailable);
        CHECK(!monitor.detail().isEmpty());
    }

    CHECK(writeFile(statusPath,
        R"({"supported":false,"authority_available":false,"locked":true,"detail":"OS-owned remote security storage is unavailable on this platform"})"));
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(monitor.state() == RemoteAccessMonitor::State::Unavailable);
    CHECK(monitor.detail().contains("A paired computer can still receive work."));
    CHECK(!monitor.detail().contains("OS-owned remote security storage"));

    CHECK(writeFile(directory.filePath(QStringLiteral("fail-status")), {}));
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(monitor.state() == RemoteAccessMonitor::State::Unavailable);
    CHECK(monitor.detail().contains(QStringLiteral("Fixture authority cannot be reached.")));
    CHECK(QFile::remove(directory.filePath(QStringLiteral("fail-status"))));

    // Destruction owns and terminates an in-flight CLI without invoking callbacks.
    CHECK(writeFile(directory.filePath(QStringLiteral("hold-unlock")), {}));
    CHECK(QFile::remove(directory.filePath(QStringLiteral("unlock-started"))));
    auto *transientMonitor = new RemoteAccessMonitor;
    transientMonitor->unlock();
    CHECK(waitUntil([&]() { return QFile::exists(directory.filePath(QStringLiteral("unlock-started"))); }));
    QPointer<QProcess> unlockProcess = transientMonitor->findChild<QProcess *>(QStringLiteral("remoteCommandProcess"));
    CHECK(unlockProcess && unlockProcess->state() == QProcess::Running);

    QElapsedTimer shutdownTimer;
    shutdownTimer.start();
    delete transientMonitor;
    CHECK(shutdownTimer.elapsed() < 3000);
    // Destruction returns before the detached process finishes. Keep the test's
    // event loop servicing its cleanup and prove it released the fixture binary.
    CHECK(waitUntil([&]() { return unlockProcess.isNull(); }));

    qputenv("DOCKPIPE_BIN", directory.filePath(QStringLiteral("missing-cli")).toUtf8());
    monitor.refresh();
    CHECK(!monitor.busy() && monitor.state() == RemoteAccessMonitor::State::Unavailable);
    monitor.unlock();
    CHECK(unlockCompletions == 4 && !unlockSucceeded);

    // Visiting Machines prompts once. Dismissing it never starts authentication;
    // successful explicit authentication clears both the notice and the bell.
    CHECK(QFile::remove(directory.filePath(QStringLiteral("hold-unlock"))));
    qputenv("DOCKPIPE_BIN", cliPath.toUtf8());
    CHECK(writeFile(statusPath, lockedStatus));
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    applyDockpipeLauncherTheme(application);
    previewDockpipeLauncherTheme(application, qEnvironmentVariable("DOCKPIPE_TEST_THEME") == "light"
        ? LauncherThemeMode::Light : LauncherThemeMode::Dark);
    QMainWindow host;
    host.resize(880, 440);
    host.menuBar()->setNativeMenuBar(false);
    host.menuBar()->addMenu("Settings");
    auto *indicator = new NotificationBell(monitor, host.menuBar());
    host.menuBar()->setCornerWidget(indicator, Qt::TopRightCorner);
    auto *machines = new QWidget;
    auto *layout = new QVBoxLayout(machines);
    auto *notice = indicator->createMachinesNotice(machines);
    layout->addWidget(notice);
    layout->addStretch();
    host.setCentralWidget(machines);
    host.show();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(indicator->isVisible());
    CHECK(host.menuBar()->cornerWidget(Qt::TopRightCorner)->isAncestorOf(indicator)
        || host.menuBar()->cornerWidget(Qt::TopRightCorner) == indicator);
    CHECK(indicator->property("needsAttention").toBool());
    CHECK(notice->isVisible());
    const QString images = qEnvironmentVariable("DOCKPIPE_REMOTE_ACCESS_IMAGES");
    if (!images.isEmpty())
        CHECK(host.grab().save(images + "-locked.png"));
    const int unlocksBeforeVisit = readFile(callsPath).count("remote unlock");
    indicator->machinesEntered();
    CHECK(waitUntil([&]() { return host.findChild<QDialog *>("remoteUnlockDialog"); }));
    QPointer<QDialog> prompt = host.findChild<QDialog *>("remoteUnlockDialog");
    CHECK(prompt && prompt->isVisible());
    if (!images.isEmpty())
        CHECK(prompt->grab().save(images + "-prompt.png"));

    auto *detail = prompt->findChild<QPlainTextEdit *>("remoteUnlockDetail");
    auto *actions = prompt->findChild<QDialogButtonBox *>();
    const QString longDetail = QStringLiteral("Remote access needs your approval before you can continue.\n")
        .repeated(40) + QStringLiteral("End of the explanation.");
    auto status = QJsonDocument::fromJson(lockedStatus).object();
    status.insert("detail", longDetail);
    CHECK(writeFile(statusPath, QJsonDocument(status).toJson(QJsonDocument::Compact)));
    monitor.refresh();
    CHECK(waitUntil([&]() { return detail && detail->toPlainText().endsWith(longDetail); }));
    CHECK(detail->verticalScrollBar()->maximum() > 0);
    detail->verticalScrollBar()->setValue(detail->verticalScrollBar()->maximum());
    CHECK(actions && actions->buttons().size() == 2);
    for (const auto *button : actions->buttons()) {
        CHECK(button->isVisible());
        CHECK(prompt->rect().contains(QRect(button->mapTo(prompt, QPoint()), button->size())));
    }

    prompt->reject();
    CHECK(waitUntil([&]() { return prompt.isNull(); }));
    CHECK(writeFile(statusPath, lockedStatus));
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(!host.findChild<QDialog *>("remoteUnlockDialog"));
    CHECK(readFile(callsPath).count("remote unlock") == unlocksBeforeVisit);
    indicator->machinesEntered();
    CHECK(waitUntil([&]() { return host.findChild<QDialog *>("remoteUnlockDialog"); }));
    auto *confirm = host.findChild<QPushButton *>("remoteUnlockConfirm");
    CHECK(confirm && confirm->isEnabled());
    confirm->click();
    CHECK(waitUntil([&]() { return !monitor.busy() && monitor.state() == RemoteAccessMonitor::State::Unlocked; }));
    CHECK(waitUntil([&]() { return !host.findChild<QDialog *>("remoteUnlockDialog"); }));
    CHECK(!indicator->property("needsAttention").toBool());
    CHECK(!notice->isVisible());
    indicator->machinesEntered();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(!host.findChild<QDialog *>("remoteUnlockDialog"));
    CHECK(readFile(callsPath).count("remote unlock") == unlocksBeforeVisit + 1);
    CHECK(writeFile(statusPath, R"({"supported":false,"authority_available":false,"locked":true})"));
    indicator->machinesEntered();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(notice->isVisible());
    CHECK(!host.findChild<QDialog *>("remoteUnlockDialog"));
    CHECK(indicator->text() == "Remote unavailable");

    const auto rolePath = directory.filePath("role-info");
    CHECK(writeFile(rolePath, R"({"broker":{"mode":"local","broker_active":true,"service":{"state":"missing"}}})"));
    monitor.rolesChanged();
    CHECK(waitUntil([&] { return !monitor.busy(); }));
    CHECK(monitor.state() == RemoteAccessMonitor::State::Unavailable);

    const auto checksBeforeRemoval = readFile(callsPath).count("remote security-status");
    for (const auto *role : {
             R"({"worker":{"service":{"state":"current"}}})",
             R"({"broker":{"mode":"local","service":{"state":"missing"}},"worker":{"service":{"state":"current"}}})",
             R"({})"}) {
        CHECK(writeFile(rolePath, role));
        monitor.rolesChanged();
        CHECK(waitUntil([&] { return !monitor.busy(); }));
        CHECK(monitor.state() == RemoteAccessMonitor::State::Inactive);
        CHECK(!notice->isVisible() && !indicator->property("needsAttention").toBool());
        monitor.refresh();
        CHECK(waitUntil([&] { return !monitor.busy(); }));
        CHECK(readFile(callsPath).count("remote security-status") == checksBeforeRemoval);
    }

    CHECK(writeFile(rolePath, R"({"worker":{"service":{"state":"current"}}})"));
    {
        RemoteAccessMonitor workerMonitor;
        CHECK(waitUntil([&] { return workerMonitor.state() == RemoteAccessMonitor::State::Inactive; }));
        CHECK(readFile(callsPath).count("remote security-status") == checksBeforeRemoval);
    }
    for (const auto *role : {R"({"scoped_endpoint":"https://remote.example.com"})", R"({"broker":{"mode":"hosted"}})"}) {
        CHECK(writeFile(rolePath, role));
        monitor.rolesChanged();
        CHECK(waitUntil([&] { return !monitor.busy(); }));
        CHECK(monitor.state() == RemoteAccessMonitor::State::Unavailable);
        CHECK(notice->isVisible());
    }
    CHECK(QFile::remove(rolePath));
    indicator->machinesLeft();
    int openedLogs = 0;
    QObject::connect(indicator, &NotificationBell::workflowLogsRequested, &host,
        [&](const QString &title, const QString &path) {
            if (title == "Release build" && path == "/tmp/release-build.log")
                ++openedLogs;
        });
    indicator->notifyWorkflow("Release build", "/tmp/release-build.log", NotificationBell::WorkflowOutcome::Completed);
    CHECK(indicator->unreadCount() == 1);
    CHECK(indicator->text().endsWith(" · 1"));
    CHECK(QMetaObject::invokeMethod(indicator->menu(), "aboutToShow", Qt::DirectConnection));
    auto *completion = indicator->menu()->findChild<QAction *>("workflowNotification");
    CHECK(completion && completion->text().contains("Completed"));
    completion->trigger();
    CHECK(openedLogs == 1 && indicator->unreadCount() == 0);
    for (int index = 0; index < 55; ++index)
        indicator->notifyWorkflow(QString("Build %1").arg(index), QString(), NotificationBell::WorkflowOutcome::Failed);
    CHECK(indicator->unreadCount() == 50);
    CHECK(QMetaObject::invokeMethod(indicator->menu(), "aboutToShow", Qt::DirectConnection));
    CHECK(indicator->menu()->findChildren<QAction *>("workflowNotification").size() == 8);
    bool markedRead = false;
    for (auto *action : indicator->menu()->actions()) {
        if (action->text() == "Mark all as read") {
            action->trigger();
            markedRead = true;
        }
    }
    CHECK(markedRead && indicator->unreadCount() == 0);
    QString selectedRemoteJob;
    QObject::connect(indicator, &NotificationBell::remoteJobRequested, &host,
        [&](const QString &job) { selectedRemoteJob = job; });
    indicator->notifyRemoteWorkflow("Remote build", "job-fixture", NotificationBell::WorkflowOutcome::Failed);
    CHECK(QMetaObject::invokeMethod(indicator->menu(), "aboutToShow", Qt::DirectConnection));
    indicator->menu()->findChild<QAction *>("workflowNotification")->trigger();
    CHECK(selectedRemoteJob == "job-fixture" && indicator->unreadCount() == 0);
    indicator->setPipeLangProblem("PipeLang server exited unexpectedly.");
    indicator->setPipeLangProblem("PipeLang server exited unexpectedly.");
    CHECK(indicator->unreadCount() == 1);
    CHECK(QMetaObject::invokeMethod(indicator->menu(), "aboutToShow", Qt::DirectConnection));
    auto *pipeLangDetail = indicator->menu()->findChild<QLabel *>("pipeLangNotificationDetail");
    CHECK(pipeLangDetail && pipeLangDetail->text() == "PipeLang server exited unexpectedly.");
    indicator->setPipeLangProblem({});
    CHECK(indicator->unreadCount() == 0);
    if (!images.isEmpty()) {
        indicator->menu()->popup(host.mapToGlobal(QPoint(420, 40)));
        QApplication::processEvents();
        CHECK(indicator->menu()->grab().save(images + "-inbox.png"));
        indicator->menu()->hide();
    }


    CHECK(writeFile(statusPath, R"({"supported":true,"authority_available":true,"locked":true,"scoped_client":true})"));
    CHECK(writeFile(directory.filePath("named-challenge"), {}));
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy() && monitor.scopedClient(); }));
    monitor.unlock();

    QPointer<HardwareKeyDialog> keyDialog;
    CHECK(waitUntil([&]() {
        for (QWidget *widget : QApplication::topLevelWidgets()) {
            auto *candidate = qobject_cast<HardwareKeyDialog *>(widget);
            if (candidate && candidate->isVisible()) {
                keyDialog = candidate;
                return true;
            }
        }
        return false;
    }));
    auto *pin = keyDialog->findChild<QLineEdit *>("hardwareKeyPin");
    auto *confirmKey = keyDialog->findChild<QPushButton *>("hardwareKeyConfirm");
    CHECK(pin && confirmKey);
    pin->setText("1234");
    CHECK(confirmKey->isEnabled());
    confirmKey->click();
    CHECK(waitUntil([&]() { return !monitor.busy() && monitor.state() == RemoteAccessMonitor::State::Unlocked; }));
    CHECK(monitor.detail().contains("Signed in as test-admin"));
    CHECK(readFile(callsPath).endsWith("remote unlock --auth auto --interaction gui\nremote security-status --auth never\n"));

    CHECK(writeFile(statusPath, R"({"supported":true,"authority_available":true,"locked":true,"scoped_client":true})"));
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy() && monitor.state() == RemoteAccessMonitor::State::Locked; }));

    CHECK(QFile::remove(directory.filePath("named-challenge")));
    const auto visibleBrowserPrompt = []() -> QDialog * {
        for (auto *widget : QApplication::topLevelWidgets()) {
            if (widget->objectName() == "remoteBrowserSignInDialog" && widget->isVisible())
                return qobject_cast<QDialog *>(widget);
        }
        return nullptr;
    };
    BrowserFixture browser;
    QDesktopServices::setUrlHandler("file", &browser, "open");
    CHECK(writeFile(directory.filePath("browser-mode"), "valid"));
    monitor.unlock();
    CHECK(waitUntil([&]() { return visibleBrowserPrompt(); }));
    QPointer<QDialog> browserPrompt = visibleBrowserPrompt();
    CHECK(browser.opened.isEmpty() && !monitor.detail().contains("test-state"));
    auto *instructions = browserPrompt->findChild<QLabel *>("remoteBrowserSignInInstructions");
    auto *continueInBrowser = browserPrompt->findChild<QPushButton *>("remoteBrowserSignInContinue");
    CHECK(instructions && instructions->text().contains("identity.example.invalid") && continueInBrowser);
    continueInBrowser->click();
    CHECK(browser.opened.isLocalFile() && !continueInBrowser->isEnabled());
    const auto redirect = browser.opened.toLocalFile();
    CHECK(readFile(redirect).contains("https://identity.example.invalid/authorize?state=test-state"));
    CHECK(writeFile(directory.filePath("browser-complete"), {}));
    CHECK(waitUntil([&]() {
        return browserPrompt.isNull() && !monitor.busy() && monitor.state() == RemoteAccessMonitor::State::Unlocked;
    }));
    CHECK(!QFile::exists(redirect) && monitor.detail().contains("Signed in as browser-user"));
    CHECK(monitor.networkAccount() == "browser-user");

    CHECK(QFile::remove(directory.filePath("browser-complete")));
    CHECK(writeFile(statusPath, R"({"supported":true,"authority_available":true,"locked":true,"scoped_client":true})"));
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy() && monitor.state() == RemoteAccessMonitor::State::Locked; }));
    browser.opened.clear();
    monitor.unlock();
    CHECK(waitUntil([&]() { return visibleBrowserPrompt(); }));
    visibleBrowserPrompt()->reject();
    CHECK(waitUntil([&]() { return !monitor.busy() && !visibleBrowserPrompt(); }));
    CHECK(browser.opened.isEmpty() && monitor.state() == RemoteAccessMonitor::State::Locked);

    CHECK(writeFile(directory.filePath("browser-mode"), "built-in"));
    monitor.unlock();
    CHECK(waitUntil([&]() {
        for (auto *widget : QApplication::topLevelWidgets()) {
            auto *candidate = qobject_cast<HardwareKeyDialog *>(widget);
            if (candidate && candidate->isVisible()) {
                keyDialog = candidate;
                return true;
            }
        }
        return false;
    }));
    CHECK(!visibleBrowserPrompt());
    keyDialog->findChild<QLineEdit *>("hardwareKeyPin")->setText("1234");
    keyDialog->findChild<QPushButton *>("hardwareKeyConfirm")->click();
    CHECK(waitUntil([&]() { return keyDialog.isNull() && visibleBrowserPrompt(); }));
    auto *continueBuiltin = visibleBrowserPrompt()->findChild<QPushButton *>("remoteBrowserSignInContinue");
    CHECK(continueBuiltin);
    continueBuiltin->click();
    CHECK(browser.opened.isLocalFile());
    CHECK(writeFile(directory.filePath("browser-complete"), {}));
    CHECK(waitUntil([&]() {
        return !monitor.busy() && !visibleBrowserPrompt() && monitor.state() == RemoteAccessMonitor::State::Unlocked;
    }));
    CHECK(monitor.networkAccount() == "browser-user");
    CHECK(QFile::remove(directory.filePath("browser-complete")));
    CHECK(writeFile(statusPath, R"({"supported":true,"authority_available":true,"locked":true,"scoped_client":true})"));
    monitor.refresh();
    CHECK(waitUntil([&]() { return !monitor.busy() && monitor.state() == RemoteAccessMonitor::State::Locked; }));
    CHECK(monitor.networkAccount().isEmpty());
    browser.opened.clear();

    CHECK(writeFile(directory.filePath("browser-mode"), "built-in-modal"));
    monitor.unlock();
    CHECK(waitUntil([&]() {
        for (auto *widget : QApplication::topLevelWidgets()) {
            auto *candidate = qobject_cast<HardwareKeyDialog *>(widget);
            if (candidate && candidate->isVisible()) {
                keyDialog = candidate;
                return true;
            }
        }
        return false;
    }));
    keyDialog->findChild<QLineEdit *>("hardwareKeyPin")->setText("1234");
    keyDialog->findChild<QPushButton *>("hardwareKeyConfirm")->click();
    QPointer<QDialog> builtinModal;
    CHECK(waitUntil([&]() {
        for (auto *widget : QApplication::topLevelWidgets()) {
            if (widget->objectName() == "remoteBuiltinSignInDialog" && widget->isVisible()) {
                builtinModal = qobject_cast<QDialog *>(widget);
                return !keyDialog && builtinModal;
            }
        }
        return false;
    }));
    CHECK(builtinModal->findChild<QWidget *>("remoteBuiltinCallbackView"));
    CHECK(browser.opened.isEmpty() && !visibleBrowserPrompt());
    if (qEnvironmentVariableIsEmpty("DOCKPIPE_TEST_BUILTIN_CALLBACK_RECEIPT")) {
        builtinModal->reject();
        CHECK(waitUntil([&]() { return builtinModal.isNull() && !monitor.busy(); }));
        CHECK(monitor.state() == RemoteAccessMonitor::State::Locked);
    } else {
        CHECK(waitUntil([&]() {
            return builtinModal.isNull() && !monitor.busy() && monitor.state() == RemoteAccessMonitor::State::Unlocked;
        }));
        CHECK(browser.opened.isEmpty());
        CHECK(writeFile(statusPath, R"({"supported":true,"authority_available":true,"locked":true,"scoped_client":true})"));
        monitor.refresh();
        CHECK(waitUntil([&]() { return !monitor.busy() && monitor.state() == RemoteAccessMonitor::State::Locked; }));
    }

    CHECK(writeFile(directory.filePath("browser-mode"), "insecure"));
    monitor.unlock();
    CHECK(waitUntil([&]() { return !monitor.busy(); }));
    CHECK(!visibleBrowserPrompt() && browser.opened.isEmpty() && monitor.state() == RemoteAccessMonitor::State::Locked);
    QDesktopServices::unsetUrlHandler("file");

    std::puts("Remote access status, unlock, named sign-in, browser sign-in and revocation passed.");
    return 0;
}

#include "RemoteAccessMonitorTest.moc"
