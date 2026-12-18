#include "SessionManager.h"
#include "DockpipeChoices.h"

#include <QCoreApplication>
#include <QElapsedTimer>
#include <QEventLoop>
#include <QFile>
#include <QTemporaryDir>
#include <QTimer>
#include <cstdio>
#include <iostream>
#include <cstdlib>
#include <functional>
#ifdef Q_OS_WIN
#include <qt_windows.h>
#else
#include <csignal>
#endif

// Every fixture selects its own executable; discovery must not invoke a CLI.
QString DockpipeChoices::preferredDockpipeBinary(const QString &)
{
    return {};
}

namespace {
bool check(bool condition, const char *message)
{
    if (!condition)
        std::fprintf(stderr, "%s\n", message);
    return condition;
}

bool waitFor(const std::function<bool()> &done)
{
    if (done())
        return true;
    QEventLoop loop;
    QTimer poll;
    poll.setInterval(5);
    QObject::connect(&poll, &QTimer::timeout, &loop, [&]() {
        if (done())
            loop.quit();
    });
    QTimer::singleShot(5000, &loop, &QEventLoop::quit);
    poll.start();
    loop.exec();
    return done();
}
}

int main(int argc, char **argv)
{
    QCoreApplication application(argc, argv);
    const QString startupMarker = QStringLiteral("session-startup-marker");
    if (application.arguments().contains(startupMarker)) {
        QFile marker(startupMarker);
        return marker.open(QIODevice::WriteOnly) ? 0 : 1;
    }

    if (application.arguments().contains(QStringLiteral("session-lifecycle-child"))) {
#ifndef Q_OS_WIN
        // Simulate a workflow which needs time to finish its graceful teardown.
        std::signal(SIGTERM, SIG_IGN);
#endif
        QTimer::singleShot(50, &application, []() {
            std::printf("[dockpipe-ready]\n");
            std::fflush(stdout);
        });
        QTimer::singleShot(650, &application, &QCoreApplication::quit);
        return application.exec();
    }

    if (application.arguments().contains(QStringLiteral("session-crash-child"))) {
        QTimer::singleShot(0, &application, []() {
#ifdef Q_OS_WIN
            // QProcess classifies this exception status as CrashExit. Avoid the
            // variable Windows Error Reporting delay that abort() can trigger.
            ExitProcess(EXCEPTION_ILLEGAL_INSTRUCTION);
#else
            std::abort();
#endif
        });
        return application.exec();
    }

    const bool cancelPrompt = application.arguments().contains(QStringLiteral("session-cancel-prompt-child"));
    if (cancelPrompt || application.arguments().contains(QStringLiteral("session-answer-prompt-child"))) {
        std::printf("::dockpipe-prompt::{\"type\":\"input\",\"message\":\"first\"}\n");
        std::printf("::dockpipe-prompt::{\"type\":\"input\",\"message\":\"second\"}\n");
        std::printf("both prompts were emitted\n");
        std::fflush(stdout);
        if (cancelPrompt) {
            QTimer::singleShot(3000, &application, &QCoreApplication::quit);
            return application.exec();
        }

        std::string firstResponse;
        std::string secondResponse;
        std::getline(std::cin, firstResponse);
        std::getline(std::cin, secondResponse);
        return firstResponse == "first response" && secondResponse == "second response" ? 0 : 2;
    }

    QTemporaryDir directory;
    if (!directory.isValid())
        return 1;
    Context context = Context::createNew();
    context.workdir = directory.path();
    context.dockpipeBinary = QCoreApplication::applicationFilePath();
    context.workflow = QStringLiteral("session-lifecycle-child");
    SessionManager manager;
    int starts = 0;
    int stops = 0;
    int failures = 0;
    QProcess::ExitStatus lastExitStatus = QProcess::NormalExit;
    int heartbeats = 0;
    bool cancellationReturned = false;
    bool inputReturned = false;
    bool cancelOnOutput = true;
    QTimer heartbeat;
    heartbeat.setInterval(10);
    QObject::connect(&heartbeat, &QTimer::timeout, &application, [&]() { ++heartbeats; });
    QObject::connect(&manager, &SessionManager::sessionStarted, &application, [&](const QString &) { ++starts; });
    QObject::connect(&manager, &SessionManager::sessionStopped, &application,
                     [&](const QString &, int, QProcess::ExitStatus status) {
        ++stops;
        lastExitStatus = status;
    });
    QObject::connect(&manager, &SessionManager::sessionFailed, &application,
                     [&](const QString &, const QString &) { ++failures; });
    QObject::connect(&manager, &SessionManager::sessionOutput, &application,
                     [&](const QString &id, const QString &) {
        if (!cancelOnOutput)
            return;
        cancelOnOutput = false;
        QElapsedTimer elapsed;
        elapsed.start();
        // This child never reads stdin; writing must remain asynchronous.
        manager.sendInput(id, QString(1024 * 1024, QLatin1Char('x')));
        inputReturned = elapsed.elapsed() < 100;
        elapsed.restart();
        manager.stop(id);
        manager.stop(id);
        cancellationReturned = elapsed.elapsed() < 100;
    });
    heartbeat.start();
    if (!check(manager.launch(context, directory.path()), "launch request was not admitted"))
        return 1;
    if (!check(manager.info(context.id).status == SessionStatus::Starting
               && manager.isRunning(context.id) && starts == 0,
               "launch synchronously waited for process startup"))
        return 1;
    if (!check(!manager.launch(context, directory.path()), "duplicate launch was admitted"))
        return 1;
    if (!check(waitFor([&]() { return stops == 1; }), "cancelled session did not finish"))
        return 1;
    if (!check(cancellationReturned && inputReturned && heartbeats > 15 && failures == 0
               && starts == 1 && manager.info(context.id).status == SessionStatus::Stopped,
               "interactive cancellation/input blocked, reentered teardown, or lost terminal state"))
        return 1;

    // Cancellation before the queued start must complete without spawning a child.
    context.workflow = startupMarker;
    if (!check(manager.launch(context, directory.path()), "retry after cancellation was rejected"))
        return 1;
    manager.stop(context.id);
    manager.stop(context.id);
    if (!check(stops == 1 && waitFor([&]() { return stops == 2; })
               && starts == 1 && failures == 0 && !manager.isRunning(context.id)
               && manager.info(context.id).status == SessionStatus::Stopped
               && !QFile::exists(directory.filePath(startupMarker)),
               "cancellation before startup spawned a child or lost completion"))
        return 1;

    context.workflow = QStringLiteral("session-crash-child");
    // Reuse the same context to verify each crash publishes its own outcome.
    constexpr int crashAttempts = 3;
    for (int attempt = 1; attempt <= crashAttempts; ++attempt) {
        if (!check(manager.launch(context, directory.path()), "crash fixture was not admitted"))
            return 1;

        const int expectedStops = 2 + attempt;
        if (!check(waitFor([&]() { return stops >= expectedStops; }), "timed out waiting for crash completion"))
            return 1;
        if (!check(stops == expectedStops, "crash published duplicate stop signals"))
            return 1;
        if (!check(lastExitStatus == QProcess::CrashExit, "crash child reported a normal exit"))
            return 1;
        if (!check(failures == attempt, "expected one failure signal per crash"))
            return 1;

        const SessionInfo result = manager.info(context.id);
        if (!check(result.status == SessionStatus::Failed, "crashed session did not retain failed status"))
            return 1;
        if (!check(!result.errorString.isEmpty(), "crashed session lost its final diagnostic"))
            return 1;
    }

    const int stopsAfterCrashes = stops;
    QList<quint64> promptIds;
    QStringList promptPayloads;
    int promptBatches = 0;
    quint64 invalidatedPrompt = 0;
    QObject::connect(&manager, &SessionManager::sessionPrompt, &application,
                     [&](const QString &, const QString &payload, quint64 promptId) {
        promptIds.append(promptId);
        promptPayloads.append(payload);
    });
    QObject::connect(&manager, &SessionManager::sessionOutput, &application,
                     [&](const QString &, const QString &output) {
        if (output.contains(QStringLiteral("both prompts were emitted")))
            ++promptBatches;
    });
    QObject::connect(&manager, &SessionManager::sessionPromptInvalidated, &application,
                     [&](quint64 promptId) { invalidatedPrompt = promptId; });

    context.workflow = QStringLiteral("session-cancel-prompt-child");
    if (!check(manager.launch(context, directory.path()) && waitFor([&]() { return promptBatches == 1; })
               && promptIds.size() == 1 && promptPayloads.last().contains(QStringLiteral("first")),
               "parallel prompts were not presented one at a time"))
        return 1;

    const quint64 cancelledPrompt = promptIds.last();
    manager.stop(context.id);
    if (!check(invalidatedPrompt == cancelledPrompt && waitFor([&]() { return stops == stopsAfterCrashes + 1; })
               && promptIds.size() == 1,
               "cancelled workflow left an open prompt or displayed a queued prompt"))
        return 1;

    context.workflow = QStringLiteral("session-answer-prompt-child");
    if (!check(manager.launch(context, directory.path())
               && waitFor([&]() { return promptBatches == 2; })
               && promptIds.size() == 2 && promptPayloads.last().contains(QStringLiteral("first")),
               "replacement workflow did not start with its own first prompt"))
        return 1;

    const quint64 firstPrompt = promptIds.last();
    if (!check(!manager.replyToPrompt(context.id, cancelledPrompt, QStringLiteral("stale attempt"))
               && manager.replyToPrompt(context.id, firstPrompt, QStringLiteral("first response"))
               && !manager.replyToPrompt(context.id, firstPrompt, QStringLiteral("duplicate response")),
               "cancelled or already answered prompt was allowed to write to the process"))
        return 1;

    if (!check(waitFor([&]() { return promptIds.size() == 3; })
               && promptPayloads.last().contains(QStringLiteral("second"))
               && manager.replyToPrompt(context.id, promptIds.last(), QStringLiteral("second response")),
               "replacement workflow lost the second prompt"))
        return 1;

    if (!check(waitFor([&]() { return stops == stopsAfterCrashes + 2; }) && manager.info(context.id).status == SessionStatus::Stopped,
               "replacement process did not receive both responses in order"))
        return 1;

    context.workflow = QStringLiteral("session-lifecycle-child");
    if (!check(manager.launch(context, directory.path()) && waitFor([&]() { return manager.isReady(context.id); }),
               "shutdown fixture did not start"))
        return 1;

    Context pending = context;
    pending.id = QStringLiteral("queued");
    if (!check(manager.launch(pending, directory.path()), "second session was not queued"))
        return 1;

    int completions = 0;
    int finalStops = 0;
    const int startsBeforeQuit = starts;
    QObject::connect(&manager, &SessionManager::shutdownFinished, &application, [&] {
        ++completions;
        finalStops = stops;
    });
    manager.beginShutdown();
    manager.beginShutdown();
    Context late = context;
    late.id = QStringLiteral("late");
    if (!check(completions == 0 && !manager.launch(late, directory.path()),
               "shutdown finished synchronously or admitted a new session"))
        return 1;
    if (!check(waitFor([&] { return completions == 1; }) && finalStops == stopsAfterCrashes + 4
               && starts == startsBeforeQuit && !manager.hasSessions()
               && !manager.launch(late, directory.path()),
               "shutdown lost final outcomes, spawned a queued start or allowed relaunch"))
        return 1;

    return 0;
}
