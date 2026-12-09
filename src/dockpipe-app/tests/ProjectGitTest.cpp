#include "ProjectGitWidget.h"
#include "GitDiffWidget.h"
#include "Theme.h"
#include "GitCommitQueueModel.h"
#include "GitHistoryWidget.h"
#include <QTabWidget>
#include <QTabBar>
#include <QComboBox>
#include <QScrollArea>
#include <QScrollBar>
#include <QSplitter>
#include <QToolButton>
#include <QTreeWidget>
#include <QTreeWidgetItemIterator>
#include <QDir>
#include <QMessageBox>
#include <QTimer>
#include <QApplication>
#include <QStyle>
#include <QElapsedTimer>
#include <QFile>
#include <QImage>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QPlainTextEdit>
#include <QProcess>
#include <QProgressBar>
#include <QPushButton>
#include <QSettings>
#include <QStackedWidget>
#include <QTemporaryDir>
#include <QThread>
#include <cstdio>

namespace {
bool waitForGit(ProjectGitWidget &widget)
{
    QElapsedTimer timer;
    timer.start();
    while (widget.busy() && timer.elapsed() < 10000) {
        QApplication::processEvents();
        QThread::msleep(10);
    }
    return !widget.busy();
}

bool git(const QString &root, const QStringList &arguments, QByteArray *output = nullptr)
{
    QProcess process;
    process.start("git", QStringList{"-C", root} + arguments);
    if (!process.waitForFinished(5000) || process.exitCode() != 0)
        return false;
    if (output)
        *output = process.readAllStandardOutput();
    return true;
}

bool writeFile(const QString &path, const QByteArray &bytes)
{
    QFile file(path);
    return file.open(QIODevice::WriteOnly | QIODevice::Truncate) && file.write(bytes) == bytes.size();
}

bool verifyPageTheme(QApplication &app)
{
    QStackedWidget workspace;
    workspace.addWidget(new QWidget);
    auto *gitPage = new ProjectGitWidget;
    workspace.addWidget(gitPage);
    workspace.resize(1180, 760);
    workspace.show();

    auto *scroller = gitPage->findChild<QScrollArea *>(QStringLiteral("gitPageScroller"));
    if (!scroller)
        return false;

    for (const bool dark : {true, false, true}) {
        workspace.setCurrentIndex(0);
        previewDockpipeLauncherTheme(app, dark ? LauncherThemeMode::Dark : LauncherThemeMode::Light);
        workspace.setCurrentWidget(gitPage);
        QApplication::processEvents();

        // This viewport margin is empty at desktop width and must show the
        // themed page background through the transparent content widget.
        const QPixmap paint = scroller->viewport()->grab();
        const int inset = qRound(8 * paint.devicePixelRatio());
        const QColor expected(dark ? "#10161e" : "#f3f6fa");
        const QColor actual = paint.toImage().pixelColor(inset, inset);
        if (actual != expected) {
            std::fprintf(stderr, "Git page margin in %s theme was %s, expected %s.\n",
                         dark ? "dark" : "light", qPrintable(actual.name()), qPrintable(expected.name()));
            return false;
        }
    }

    return true;
}

#ifdef Q_OS_UNIX
int verifyAsyncFeedback()
{
    QTemporaryDir fixture;
    const QString executable = fixture.filePath("git-fixture");
    const QString mode = fixture.filePath("mode");
    const QString started = fixture.filePath("started");
    if (!fixture.isValid()
        || !writeFile(executable, R"SH(#!/bin/sh
case "$(cat "$DOCKPIPE_TEST_GIT_MODE")" in
slow)
    touch "$DOCKPIPE_TEST_GIT_STARTED"
    exec sleep 10
    ;;
failure)
    echo "Controlled refresh failure" >&2
    exit 1
    ;;
comparison|comparison-retry)
    request="$(cat "$3")"
    case "$request" in
    *'"action":"status"'*)
        printf '%s\n' '{"root":"/fixture","branch":"fixture","changes":[{"path":"first.txt","status":" M"},{"path":"second.txt","status":" M"}],"snapshot":"compare-fixture"}'
        ;;
    *'"paths":["first.txt"]'*)
        printf '%s\n' '{"review":{"path":"first.txt","patch":"@@ -1 +1 @@\n-first old\n+first new\n","before_label":"disk","after_label":"working"}}'
        ;;
    *'"paths":["second.txt"]'*)
        if [ "$(cat "$DOCKPIPE_TEST_GIT_MODE")" = "comparison" ]; then
            echo "Controlled comparison failure" >&2
            exit 1
        fi
        printf '%s\n' '{"review":{"path":"second.txt","patch":"@@ -1 +1 @@\n-second old\n+second new\n","before_label":"disk","after_label":"working"}}'
        ;;
    esac
    ;;
*)
    printf '%s\n' '{"root":"/fixture","branch":"fixture","changes":[],"snapshot":"fixture"}'
    ;;
esac
)SH")
        || !QFile::setPermissions(executable, QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner)
        || !writeFile(mode, "slow"))
        return 1;

    qputenv("DOCKPIPE_BIN", QFile::encodeName(executable));
    qputenv("DOCKPIPE_TEST_GIT_MODE", QFile::encodeName(mode));
    qputenv("DOCKPIPE_TEST_GIT_STARTED", QFile::encodeName(started));
    const auto waitUntil = [](const auto &ready) {
        QElapsedTimer deadline;
        deadline.start();
        while (!ready() && deadline.elapsed() < 3000) {
            QApplication::processEvents();
            QThread::msleep(10);
        }
        return ready();
    };

    ProjectGitWidget widget;
    widget.resize(1000, 700);
    const QString firstTarget = fixture.filePath("first");
    const QString secondTarget = fixture.filePath("second");
    widget.setWorkdir(firstTarget);
    widget.show();

    auto *passive = widget.findChild<ProjectGitClient *>("projectGitPassiveReader");
    auto *poll = widget.findChild<QTimer *>("projectGitStatusPoll");
    auto *progress = widget.findChild<QProgressBar *>("operationProgress");
    auto *cancel = widget.findChild<QPushButton *>("gitCancelOperation");
    auto *status = widget.findChild<QLabel *>("gitStatus");
    auto *filter = widget.findChild<QLineEdit *>("gitFileFilter");
    if (!passive || !poll || !progress || !cancel || !status || !filter)
        return 2;
    filter->setFocus();
    poll->stop();

    QString problemId;
    QString problemTarget;
    QString problemDetails;
    int failures = 0;
    int resolutions = 0;
    QObject::connect(&widget, &ProjectGitWidget::operationProblemChanged, &widget,
        [&](const QString &id, const QString &target, const QString &details) {
            if (!details.isEmpty()) {
                problemId = id;
                problemTarget = target;
                problemDetails = details;
                ++failures;
            } else if (id == problemId) {
                ++resolutions;
            }
        });

    if (!QMetaObject::invokeMethod(poll, "timeout") || !waitUntil([&] { return QFile::exists(started); })
        || !passive->busy()) {
        std::fprintf(stderr, "The delayed Git refresh did not start. Visible %d, filter focus %d, details %s.\n",
            widget.isVisible(), filter->hasFocus(), qPrintable(problemDetails));
        return 3;
    }
    widget.setWorkdir(secondTarget);
    if (!writeFile(mode, "failure")
        || !waitUntil([&] { return !passive->busy(); }) || failures != 0)
        return 4;

    if (!QMetaObject::invokeMethod(poll, "timeout") || !waitUntil([&] { return failures == 1; })
        || problemTarget != QDir::toNativeSeparators(secondTarget) || problemId.isEmpty()
        || !problemDetails.contains("Controlled refresh failure")
        || status->text().contains("Controlled refresh failure"))
        return 5;
    const QString stableIssueId = problemId;
    if (!QMetaObject::invokeMethod(poll, "timeout") || !waitUntil([&] { return failures == 2; })
        || problemId != stableIssueId)
        return 6;
    if (!writeFile(mode, "success") || !QMetaObject::invokeMethod(poll, "timeout")
        || !waitUntil([&] { return resolutions == 1; }))
        return 7;

    if (!writeFile(mode, "slow"))
        return 8;
    widget.refresh();
    bool inputEventRan = false;
    QTimer::singleShot(0, &widget, [&] { inputEventRan = true; });
    if (!widget.busy() || !status->text().contains("Refreshing")
        || !waitUntil([&] { return inputEventRan && progress->isVisible(); }))
        return 9;
    cancel->click();
    if (!waitUntil([&] { return !widget.busy(); }) || !status->text().contains("cancelled")
        || progress->isVisible() || failures != 2)
        return 10;

    auto *files = widget.findChild<QListWidget *>("gitChangedFiles");
    auto *reviewTitle = widget.findChild<QLabel *>("gitDiffTitle");
    auto *fileActions = widget.findChild<QWidget *>("gitReviewToolbar");
    if (!files || !reviewTitle || !fileActions || !writeFile(mode, "comparison"))
        return 11;

    widget.refresh();
    if (!waitUntil([&] { return files->count() == 2 && fileActions->isEnabled(); })
        || !reviewTitle->text().startsWith("first.txt"))
        return 12;

    files->setCurrentRow(1);
    if (!waitUntil([&] { return !widget.busy() && status->text().contains("Controlled comparison failure"); })
        || files->count() != 2 || fileActions->isEnabled()
        || reviewTitle->text().contains("first.txt") || !reviewTitle->toolTip().isEmpty())
        return 13;

    if (!writeFile(mode, "comparison-retry"))
        return 14;
    files->setCurrentRow(0);
    if (!waitUntil([&] { return !widget.busy() && fileActions->isEnabled(); }))
        return 14;
    files->setCurrentRow(1);
    if (!waitUntil([&] { return !widget.busy() && fileActions->isEnabled(); })
        || !reviewTitle->text().startsWith("second.txt"))
        return 14;

    if (!writeFile(mode, "slow"))
        return 15;
    QFile::remove(started);
    widget.refresh();
    if (!waitUntil([&] { return QFile::exists(started); }))
        return 15;
    cancel->click();
    if (!waitUntil([&] { return !widget.busy() && fileActions->isEnabled(); })
        || !reviewTitle->text().startsWith("second.txt"))
        return 15;

    QFile::remove(started);
    widget.refresh();
    if (!waitUntil([&] { return QFile::exists(started); }))
        return 16;
    files->setCurrentRow(0);
    cancel->click();
    if (!waitUntil([&] { return !widget.busy(); }) || files->count() != 2 || fileActions->isEnabled()
        || reviewTitle->text().contains("second.txt") || !reviewTitle->toolTip().isEmpty())
        return 16;

    std::puts("Git asynchronous feedback passed stale targets, recovery, and review invalidation on failure or cancellation.");
    return 0;
}
#endif

bool verifyResponsiveChanges(ProjectGitWidget &widget, QListWidget *files, QPlainTextEdit *diff, QLineEdit *message)
{
    auto *panes = widget.findChild<QTabBar *>("gitChangesPaneTabs");
    auto *diffWidget = widget.findChild<GitDiffWidget *>("projectGitDiff");
    auto *versions = diffWidget ? diffWidget->findChild<QTabBar *>("gitDiffPaneTabs") : nullptr;
    auto *sections = widget.findChild<QComboBox *>("gitSectionPicker");
    auto *splitter = widget.findChild<QSplitter *>("gitChangesSplitter");
    auto *changes = widget.findChild<QWidget *>("gitChangesPanel");
    auto *review = widget.findChild<QWidget *>("gitReviewPanel");
    if (!panes || !versions || !sections || !splitter || !changes || !review || !files->currentItem())
        return false;

    auto *scroller = widget.findChild<QScrollArea *>("gitPageScroller");
    auto *commit = widget.findChild<QPushButton *>("gitCommitStaged");
    if (!scroller || !commit)
        return false;

    const QString originalDiff = diff->toPlainText();
    message->setText(QStringLiteral("Preserve this draft"));
    for (const int width : {390, 320}) {
        widget.resize(width, 720);
        QApplication::processEvents();
        panes->setCurrentIndex(0);
        QApplication::processEvents();
        if (widget.width() != width || !sections->isVisible() || sections->height() < 48 || !panes->isVisible()
            || !changes->isVisible() || review->isVisible() || panes->height() < 48 || panes->width() > width) {
            std::fprintf(stderr, "Git width %d requested, %d actual. Section %d/%d, panes %d/%d/%d, Files %d, Review %d.\n",
                width, widget.width(), sections->isVisible(), sections->height(), panes->isVisible(), panes->height(),
                panes->width(), changes->isVisible(), review->isVisible());
            return false;
        }

        widget.resize(width, 390);
        QApplication::processEvents();
        if (widget.height() != 390 || scroller->verticalScrollBar()->maximum() <= 0) {
            std::fprintf(stderr, "Git Files at width %d and height %d has scroll range %d.\n",
                width, widget.height(), scroller->verticalScrollBar()->maximum());
            return false;
        }

        // A narrow viewport can reflow its content after the first scroll.
        // Recheck the full button bounds after Qt processes the layout events.
        QElapsedTimer scrollDeadline;
        scrollDeadline.start();
        QRect commitBounds;
        do {
            scroller->ensureWidgetVisible(commit, 0, 0);
            QApplication::processEvents();
            commitBounds = QRect(commit->mapTo(scroller->viewport(), QPoint()), commit->size());
            if (scroller->viewport()->rect().contains(commitBounds))
                break;

            QThread::msleep(10);
        } while (scrollDeadline.elapsed() < 1000);

        if (!scroller->viewport()->rect().contains(commitBounds)
            || message->text() != QStringLiteral("Preserve this draft")) {
            std::fprintf(stderr, "Git commit action at width %d has bounds %d,%d %dx%d in %dx%d viewport.\n",
                width, commitBounds.x(), commitBounds.y(), commitBounds.width(), commitBounds.height(),
                scroller->viewport()->width(), scroller->viewport()->height());
            return false;
        }
        widget.resize(width, 720);
        QApplication::processEvents();

        files->itemActivated(files->currentItem());
        if (!waitForGit(widget))
            return false;
        QApplication::processEvents();
        if (changes->isVisible() || !review->isVisible() || !versions->isVisible() || diff->toPlainText() != originalDiff) {
            std::fprintf(stderr, "Git review at width %d. Files %d, Review %d (%dpx), versions %d, diff %d (%dpx), same text %d.\n",
                width, changes->isVisible(), review->isVisible(), review->width(), versions->isVisible(),
                diffWidget->isVisible(), diffWidget->width(), diff->toPlainText() == originalDiff);
            return false;
        }
    }

    widget.resize(768, 600);
    QApplication::processEvents();
    if (splitter->orientation() != Qt::Vertical || panes->isVisible() || sections->isVisible()
        || !changes->isVisible() || !review->isVisible())
        return false;

    widget.resize(1180, 760);
    QApplication::processEvents();
    return splitter->orientation() == Qt::Horizontal && changes->isVisible() && review->isVisible()
        && diff->toPlainText() == originalDiff && message->text() == QStringLiteral("Preserve this draft");
}

int measureChangePreviews(const QString &root, int count)
{
    for (int index = 0; index < count; ++index) {
        const QString path = QDir(root).filePath(QStringLiteral("change-%1.txt").arg(index, 4, 10, QLatin1Char('0')));
        if (!writeFile(path, QByteArray("fixture change ") + QByteArray::number(index) + '\n'))
            return 1;
    }

    ProjectGitWidget widget;
    widget.resize(1180, 760);
    widget.show();
    widget.setWorkdir(root);
    widget.refresh();

    auto *files = widget.findChild<QListWidget *>("gitChangedFiles");
    auto *preview = widget.findChild<GitDiffWidget *>("projectGitDiff");
    auto *diff = preview ? preview->findChild<QPlainTextEdit *>("gitDiffAfterEditor") : nullptr;
    if (!files || !diff || !waitForGit(widget) || files->count() != count + 2)
        return 2;

    int row = 0;
    for (int sample = 0; sample < 8; ++sample) {
        if (row == files->currentRow())
            ++row;
        auto *item = files->item(row);
        const QString path = item->data(Qt::UserRole).toString();
        if (!path.startsWith(QStringLiteral("change-")))
            return 3;
        const int index = path.sliced(7, 4).toInt();
        const QString expected = QStringLiteral("fixture change %1").arg(index);

        QElapsedTimer timer;
        timer.start();
        files->setCurrentItem(item);
        const qint64 selectionUs = timer.nsecsElapsed() / 1000;
        const bool selectionEnabled = files->isEnabled();
        if (!waitForGit(widget) || diff->toPlainText().trimmed() != expected) {
            std::fprintf(stderr, "Git sample %d did not render the selected preview (%s).\n",
                         sample, qPrintable(path));
            return 4;
        }

        std::printf("git sample=%d changed_files=%d selection_us=%lld diff_ready_us=%lld list_enabled=%d\n",
                    sample, files->count(), static_cast<long long>(selectionUs),
                    static_cast<long long>(timer.nsecsElapsed() / 1000), selectionEnabled);
        row = row == 0 ? 1 : 0;
    }
    return 0;
}
}

int main(int argc, char **argv)
{
    QTemporaryDir configuration;
    qputenv("XDG_CONFIG_HOME", configuration.path().toUtf8());
    QApplication app(argc, argv);
    app.setOrganizationName("DockpipeGitTests");
    app.setApplicationName("ProjectGitTest");
    const auto arguments = app.arguments();
    if (arguments.contains(QStringLiteral("--theme"))) {
        QApplication::setStyle(QStringLiteral("Fusion"));
        return verifyPageTheme(app) ? 0 : 1;
    }

    if (arguments.contains(QStringLiteral("--async-feedback"))) {
#ifdef Q_OS_UNIX
        return verifyAsyncFeedback();
#else
        return 77;
#endif
    }
    const bool measure = arguments.size() == 3 && arguments.at(1) == QStringLiteral("--measure-changes");
    if (measure) {
        QSettings::setDefaultFormat(QSettings::IniFormat);
        QSettings::setPath(QSettings::IniFormat, QSettings::UserScope, configuration.path());
    }

    applyDockpipeLauncherTheme(app);
    previewDockpipeLauncherTheme(app, qEnvironmentVariable("DOCKPIPE_TEST_THEME") == "light"
        ? LauncherThemeMode::Light : LauncherThemeMode::Dark);
    const QString cli = qEnvironmentVariable("DOCKPIPE_GIT_TEST_CLI");
    if (cli.isEmpty()) {
        std::puts("Set DOCKPIPE_GIT_TEST_CLI to run real project Git UI actions in an isolated repository.");
        return 77;
    }
    qputenv("DOCKPIPE_BIN", cli.toUtf8());
    QTemporaryDir root;
    if (!git(root.path(), {"init"}) || !git(root.path(), {"config", "user.name", "Fixture"})
        || !git(root.path(), {"config", "user.email", "fixture@example.invalid"})
        || !git(root.path(), {"config", "commit.gpgsign", "false"})
        || !writeFile(root.filePath("script.py"), "print('hello')\n")
        || !writeFile(root.filePath("notes.txt"), "Keep this file uncommitted.\n"))
        return 1;

    if (measure) {
        bool valid = false;
        const int count = arguments.at(2).toInt(&valid);
        if (!valid || count < 2 || count > 1000)
            return 1;

        return measureChangePreviews(root.path(), count);
    }

    ProjectGitWidget widget;
    widget.resize(1180, 760);
    widget.show();
    widget.setWorkdir(root.path());
    widget.refresh();
    auto *files = widget.findChild<QListWidget *>("gitChangedFiles");
    auto *staged = widget.findChild<QListWidget *>("gitStagedFiles");
    auto *diff = widget.findChild<GitDiffWidget *>("projectGitDiff")->findChild<QPlainTextEdit *>("gitDiffAfterEditor");
    auto *commit = widget.findChild<QPushButton *>("gitCommitStaged");
    auto *message = widget.findChild<QLineEdit *>("gitCommitMessage");
    if (!waitForGit(widget) || files->count() != 2 || !diff->toPlainText().contains("Keep this file"))
        return 2;
    if (arguments.contains(QStringLiteral("--responsive"))) {
        if (!verifyResponsiveChanges(widget, files, diff, message)) {
            std::fprintf(stderr, "Git responsive pane, width, or state check failed.\n");
            return 1;
        }
        return 0;
    }
    commit->click();
    if (widget.busy())
        return 3; // Incomplete selections never start a write.
    const int notesRow = files->currentRow();
    const int scriptRow = notesRow == 0 ? 1 : 0;
    files->setCurrentRow(scriptRow);
    if (!widget.busy() || !files->isEnabled()
        || !widget.findChild<QTreeWidget *>("gitUnstagedTree")->isEnabled()
        || widget.findChild<QPushButton *>("gitFile-stage")->isEnabled())
        return 64;
    files->setCurrentRow(notesRow);
    QElapsedTimer reviewDeadline;
    reviewDeadline.start();
    while ((widget.busy() || !diff->toPlainText().contains("Keep this file")) && reviewDeadline.elapsed() < 10000) {
        QApplication::processEvents();
        QThread::msleep(10);
    }
    if (widget.busy() || !diff->toPlainText().contains("Keep this file")
        || diff->toPlainText().contains("print('hello')"))
        return 65;

    for (int row = 0; row < files->count(); ++row) {
        auto *item = files->item(row);
        if (item->data(Qt::UserRole).toString() == "script.py")
        {
            files->setCurrentItem(item);
            if (!waitForGit(widget) || !diff->toPlainText().contains("print('hello')")
                || diff->toPlainText().contains("Keep this file"))
                return 9;
            auto *filter = widget.findChild<QLineEdit *>("gitFileFilter");
            filter->setText("script");
            auto *stageShown = widget.findChild<QPushButton *>("gitStageAll");
            if (stageShown->text() != "Stage shown")
                return 52;
            stageShown->click();
            if (!waitForGit(widget) || staged->count() != 1 || files->count() != 1
                || files->item(0)->data(Qt::UserRole).toString() != "notes.txt")
                return 41;
            filter->clear();
            break;
        }
    }
    if (!writeFile(root.filePath("script.py"), "print('newer unstaged edit')\n"))
        return 42;
    widget.refresh();
    if (!waitForGit(widget) || files->count() != 2 || staged->count() != 1)
        return 43;
    for (int row = 0; row < files->count(); ++row) {
        if (files->item(row)->data(Qt::UserRole).toString() == "script.py")
            files->setCurrentRow(row);
    }
    if (!waitForGit(widget) || !diff->toPlainText().contains("newer unstaged edit"))
        return 44;
    const QString diffScreenshot = qEnvironmentVariable("DOCKPIPE_GIT_SCREENSHOT");
    if (!diffScreenshot.isEmpty()) {
        QApplication::processEvents();
        widget.grab().save(diffScreenshot + ".modified.png");
    }
    staged->setCurrentRow(0);
    if (!waitForGit(widget) || !diff->toPlainText().contains("print('hello')")
        || diff->toPlainText().contains("newer unstaged edit"))
        return 45;
    message->setText("Add script");
    const QString screenshot = qEnvironmentVariable("DOCKPIPE_GIT_SCREENSHOT");
    if (!screenshot.isEmpty()) {
        QApplication::processEvents();
        widget.grab().save(screenshot);
        widget.resize(1000, 760);
        QApplication::processEvents();
        if (widget.width() > 1000)
            return 39;
        widget.grab().save(screenshot + ".compact.png");
        widget.resize(1180, 760);
    }
    commit->click();
    if (!waitForGit(widget) || files->count() != 2 || staged->count() != 0 || !message->text().isEmpty())
        return 4;
    QByteArray committed;
    if (!git(root.path(), {"ls-tree", "--name-only", "HEAD"}, &committed) || committed.trimmed() != "script.py")
        return 5;
    if (!git(root.path(), {"show", "HEAD:script.py"}, &committed) || committed != "print('hello')\n")
        return 46;
    if (!writeFile(root.filePath("script.py"), "print('hello')\n"))
        return 47;
    widget.refresh();
    if (!waitForGit(widget) || files->count() != 1)
        return 48;
    files->setCurrentRow(0);
    if (!waitForGit(widget))
        return 49;
    widget.findChild<QPushButton *>("gitFile-stage")->click();
    if (!waitForGit(widget) || staged->count() != 1)
        return 50;
    message->setText("Stale draft");
    if (!writeFile(root.filePath("notes.txt"), "Changed after review.\n"))
        return 6;
    commit->click();
    if (!waitForGit(widget) || message->text() != "Stale draft")
        return 7;
    bool rejected = false;
    for (auto *label : widget.findChildren<QLabel *>())
        rejected |= label->text().contains("changed since review");
    if (!rejected || !git(root.path(), {"ls-tree", "--name-only", "HEAD"}, &committed)
        || committed.trimmed() != "script.py")
        return 8;
    widget.refresh();
    if (!waitForGit(widget))
        return 30;
    widget.findChild<QPushButton *>("gitUnstageAll")->click();
    if (!waitForGit(widget) || staged->count() != 0 || files->count() != 1)
        return 31;
    widget.findChild<QPushButton *>("gitStageAll")->click();
    if (!waitForGit(widget) || staged->count() != 1 || files->count() != 0)
        return 51;
    message->setText("Commit staged notes");
    widget.findChild<QPushButton *>("gitCommitStaged")->click();
    if (!waitForGit(widget) || files->count() != 0)
        return 32;
    if (!screenshot.isEmpty()) {
        QApplication::processEvents();
        widget.grab().save(screenshot + ".clean.png");
        auto *tabs = widget.findChild<QTabWidget *>("gitTabs");
        tabs->setCurrentWidget(widget.findChild<QWidget *>("gitRepository"));
        QApplication::processEvents();
        widget.grab().save(screenshot + ".repository.png");
        tabs->setCurrentIndex(0);
    }
    QByteArray targetBranch;
    if (!git(root.path(), {"branch", "--show-current"}, &targetBranch)
        || !git(root.path(), {"switch", "-c", "incoming"})
        || !writeFile(root.filePath("incoming.txt"), "Cherry-picked through the UI.\n")
        || !git(root.path(), {"add", "incoming.txt"})
        || !git(root.path(), {"commit", "-m", "Incoming searchable feature"})
        || !git(root.path(), {"switch", QString::fromUtf8(targetBranch).trimmed()}))
        return 33;
    widget.refresh();
    if (!waitForGit(widget))
        return 34;
    auto *history = widget.findChild<GitHistoryWidget *>();
    widget.findChild<QTabWidget *>("gitTabs")->setCurrentWidget(history);
    history->findChild<QLineEdit *>("gitHistoryQuery")->setText("Incoming searchable");
    history->findChild<QPushButton *>("gitHistorySearch")->click();
    auto *commits = history->findChild<QListWidget *>("gitHistoryCommits");
    QElapsedTimer historyTimer;
    historyTimer.start();
    while ((commits->count() == 0 || !history->findChild<QPushButton *>("gitHistorySearch")->isEnabled())
           && historyTimer.elapsed() < 10000) {
        QApplication::processEvents();
        QThread::msleep(10);
    }
    if (commits->count() != 1)
        return 35;
    commits->setCurrentRow(0);
    historyTimer.restart();
    auto *detail = history->findChild<GitDiffWidget *>("gitHistoryDetail")->findChild<QPlainTextEdit *>("gitDiffAfterEditor");
    while ((!detail->toPlainText().contains("Cherry-picked through the UI")
            || !history->findChild<QPushButton *>("gitHistorySearch")->isEnabled()) && historyTimer.elapsed() < 10000) {
        QApplication::processEvents();
        QThread::msleep(10);
    }
    if (!detail->toPlainText().contains("Cherry-picked through the UI"))
        return 38;
    commits->item(0)->setSelected(true);
    history->findChild<QPushButton *>("gitHistoryAdd")->click();
    if (history->queueModel()->rowCount() != 1)
        return 36;
    if (!screenshot.isEmpty()) {
        QApplication::processEvents();
        if (!history->findChild<QWidget *>("gitCherryPickPanel")->isVisible())
            return 40;
        widget.grab().save(screenshot + ".history.png");
    }
    QTimer::singleShot(0, [] {
        if (auto *dialog = qobject_cast<QMessageBox *>(QApplication::activeModalWidget()))
            dialog->done(QMessageBox::Yes);
    });
    history->findChild<QPushButton *>("gitQueueStart")->click();
    if (!waitForGit(widget) || history->queueModel()->rowCount() != 0
        || !git(root.path(), {"ls-tree", "--name-only", "HEAD"}, &committed)
        || !committed.contains("incoming.txt"))
        return 37;
    if (!git(root.path(), {"switch", "-c", "graph-feature"})
        || !writeFile(root.filePath("feature.txt"), "Feature branch work.\n")
        || !git(root.path(), {"add", "feature.txt"})
        || !git(root.path(), {"commit", "-m", "Add feature branch work"})
        || !git(root.path(), {"switch", QString::fromUtf8(targetBranch).trimmed()})
        || !writeFile(root.filePath("main.txt"), "Parallel main branch work.\n")
        || !git(root.path(), {"add", "main.txt"})
        || !git(root.path(), {"commit", "-m", "Improve main branch"})
        || !git(root.path(), {"merge", "--no-ff", "graph-feature", "-m", "Merge feature branch"}))
        return 53;
    widget.refresh();
    if (!waitForGit(widget))
        return 54;
    history->findChild<QPushButton *>("gitQueueToggle")->setChecked(false);
    history->findChild<QLineEdit *>("gitHistoryQuery")->clear();
    history->findChild<QPushButton *>("gitHistorySearch")->click();
    historyTimer.restart();
    while (!history->findChild<QPushButton *>("gitHistorySearch")->isEnabled()
           && historyTimer.elapsed() < 10000) {
        QApplication::processEvents();
        QThread::msleep(10);
    }
    if (commits->count() < 5 || commits->item(0)->data(Qt::UserRole + 2).toMap().isEmpty()
        || !commits->item(0)->data(Qt::UserRole + 5).toStringList().contains("HEAD")
        || commits->item(0)->data(Qt::UserRole + 4).toString().isEmpty())
        return 55;
    commits->setCurrentRow(0);
    historyTimer.restart();
    while (!history->findChild<QPushButton *>("gitHistorySearch")->isEnabled()
           && historyTimer.elapsed() < 10000) {
        QApplication::processEvents();
        QThread::msleep(10);
    }
    if (!screenshot.isEmpty()) {
        QApplication::processEvents();
        widget.grab().save(screenshot + ".graph.png");
    }
    if (!QDir(root.path()).mkpath("src/core") || !QDir(root.path()).mkpath("src/ui")
        || !writeFile(root.filePath("src/core/shared.cpp"), "int core_value = 1;\n")
        || !writeFile(root.filePath("src/ui/shared.cpp"), "int ui_value = 2;\n"))
        return 56;
    widget.refresh();
    if (!waitForGit(widget) || files->count() != 2)
        return 57;
    widget.findChild<QTabWidget *>("gitTabs")->setCurrentIndex(0);
    widget.findChild<QToolButton *>("gitFoldersView")->click();
    auto *tree = widget.findChild<QTreeWidget *>("gitUnstagedTree");
    QTreeWidgetItem *uiFile = nullptr;
    for (QTreeWidgetItemIterator iterator(tree); *iterator; ++iterator) {
        if ((*iterator)->data(0, Qt::UserRole).toString() == "src/ui/shared.cpp")
            uiFile = *iterator;
    }
    if (!uiFile || !uiFile->parent() || uiFile->parent()->text(0) != "ui")
        return 58;
    tree->setCurrentItem(uiFile);
    if (!waitForGit(widget) || !diff->toPlainText().contains("ui_value"))
        return 59;
    tree->setCurrentItem(uiFile->parent());
    if (widget.busy() || !diff->toPlainText().contains("ui_value"))
        return 60;
    widget.findChild<QToolButton *>("gitFlatView")->click();
    if (widget.busy() || files->currentItem()->data(Qt::UserRole).toString() != "src/ui/shared.cpp")
        return 61;
    widget.findChild<QToolButton *>("gitFoldersView")->click();
    auto *filter = widget.findChild<QLineEdit *>("gitFileFilter");
    filter->setText("src/core");
    if (!uiFile->isHidden() || !uiFile->parent()->isHidden())
        return 62;
    widget.findChild<QPushButton *>("gitStageAll")->click();
    if (!waitForGit(widget) || staged->count() != 1
        || staged->item(0)->data(Qt::UserRole).toString() != "src/core/shared.cpp"
        || files->count() != 1 || files->item(0)->data(Qt::UserRole).toString() != "src/ui/shared.cpp")
        return 63;
    filter->clear();
    if (!screenshot.isEmpty()) {
        QApplication::processEvents();
        widget.grab().save(screenshot + ".folders.png");
    }
    std::puts("Project Git UI passed split staging, index-only commits with newer edits, stage/unstage all, stale review rejection, history search and queued cherry-pick.");
    return 0;
}
