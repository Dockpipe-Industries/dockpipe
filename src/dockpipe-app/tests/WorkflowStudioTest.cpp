#include "WorkflowCanvas.h"
#include "WorkflowEditorWidget.h"
#include "ProjectFilesWidget.h"
#include "WorkspaceFilesTestSupport.h"
#include "FileEditorWorkspace.h"
#include "SourceEditor.h"
#include "Theme.h"

#include <QApplication>
#include <QAction>
#include <QAbstractButton>
#include <QElapsedTimer>
#include <QFile>
#include <QFileDialog>
#include <QGraphicsItem>
#include <QGraphicsScene>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QMenu>
#include <QPlainTextEdit>
#include <QPointer>
#include <QProcess>
#include <QPushButton>
#include <QTabWidget>
#include <QStyle>
#include <QTemporaryDir>
#include <QThread>
#include <QTimer>
#include <cstdio>
#include <functional>
#include <memory>

namespace {
bool waitUntil(const std::function<bool()> &predicate)
{
    QElapsedTimer timer;
    timer.start();
    while (timer.elapsed() < 10000) {
        QApplication::processEvents();
        if (predicate())
            return true;
        QThread::msleep(10);
    }
    return false;
}

bool containsLabel(QWidget *widget, const QString &text)
{
    for (auto *label : widget->findChildren<QLabel *>()) {
        if (label->text().contains(text))
            return true;
    }
    return false;
}

QPushButton *button(QWidget *widget, const QString &text)
{
    if (text == "Save") {
        if (auto *save = widget->findChild<QPushButton *>("canvasSaveButton"))
            return save;
    }
    for (auto *candidate : widget->findChildren<QPushButton *>()) {
        if (candidate->text() == text)
            return candidate;
    }
    return nullptr;
}

#ifdef Q_OS_UNIX
bool validateAndCloseWithoutWaiting(const QTemporaryDir &fixture)
{
    QFile cli(fixture.filePath("validator-cli"));
    if (!cli.open(QIODevice::WriteOnly))
        return false;
    cli.write(R"SH(#!/bin/sh
case "$2" in
document)
    cat >/dev/null
    printf '%s\n' '{"document":{"name":"my-workflow","description":"","steps":[]},"source":"name: my-workflow\ndescription: \"\"\ndocker_preflight: false\nsteps: []\n"}'
    ;;
validate)
    # The editor test treats the path file's existence as a readiness signal.
    printf '%s' "$3" > validation-request-path.tmp || exit 1
    mv validation-request-path.tmp validation-request-path || exit 1
    exec sleep 15
    ;;
esac
)SH");
    cli.close();
    if (!cli.setPermissions(QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner))
        return false;

    auto editor = std::make_unique<WorkflowEditorWidget>(fixture.path(), cli.fileName());
    editor->show();
    auto *more = editor->findChild<QPushButton *>("canvasMoreButton");
    QPointer<QProcess> process(editor->findChild<QProcess *>("workflowEditorProcess"));
    if (!more || !more->menu() || !process || !waitUntil([&] { return process->arguments().size() == 2
        && process->state() == QProcess::NotRunning && !editor->operationPending(); }))
        return false;

    QAction *validate = nullptr;
    for (auto *action : more->menu()->actions()) {
        if (action->text() == "Validate workflow")
            validate = action;
    }
    if (!validate)
        return false;
    validate->trigger();
    QFile request(fixture.filePath("validation-request-path"));
    if (!waitUntil([&] { return request.exists() && process->state() == QProcess::Running; })
        || !request.open(QIODevice::ReadOnly))
        return false;
    const QString validationFile = QFile::decodeName(request.readAll());
    if (!QFile::exists(validationFile))
        return false;

    auto independentEvent = std::make_shared<bool>(false);
    QTimer::singleShot(0, qApp, [independentEvent] { *independentEvent = true; });
    QElapsedTimer close;
    close.start();
    editor.reset();
    if (close.elapsed() >= 300 || !process || !QFile::exists(validationFile))
        return false;
    return waitUntil([&] { return *independentEvent && process.isNull() && !QFile::exists(validationFile); });
}
#endif

bool selectCard(WorkflowCanvas *canvas, const QJsonArray &path)
{
    canvas->scene()->clearSelection();
    for (auto *item : canvas->scene()->items()) {
        if ((item->flags() & QGraphicsItem::ItemIsSelectable) && item->data(0).toJsonArray() == path) {
            item->setSelected(true);
            return true;
        }
    }
    return false;
}
}

int main(int argc, char **argv)
{
    QTemporaryDir temporary;
    qputenv("XDG_CONFIG_HOME", temporary.path().toUtf8());
    QApplication app(argc, argv);
    app.setOrganizationName("DockpipeStudioTest");
    app.setApplicationName("WorkflowStudioTest");
    applyDockpipeLauncherTheme(app);
    if (qEnvironmentVariable("DOCKPIPE_TEST_THEME") == "light") {
        QFile shared(":/theme/dockpipe.qss");
        QFile light(":/theme/dockpipe-light.qss");
        if (!shared.open(QIODevice::ReadOnly) || !light.open(QIODevice::ReadOnly))
            return 28;
        app.setStyleSheet(QString());
        app.setPalette(app.style()->standardPalette());
        app.setStyleSheet(QString::fromUtf8(shared.readAll() + light.readAll()));
    }
    WorkflowCanvas canvas;
    const QJsonObject command{{"id", "prepare"}, {"kind", "host"}, {"cmd", "echo ready"}};
    const QJsonObject parallel{{"group", QJsonObject{{"mode", "async"}, {"tasks", QJsonArray{command, command}}}}};
    canvas.setDocument({{"steps", QJsonArray{command, parallel, command}}});
    const QJsonObject before = canvas.positions();
    canvas.restorePositions({{"0", QJsonArray{120, 80}}});
    if (canvas.positions() == before || canvas.positions().value("0").toArray()[0] != 120)
        return 1;
    int selected = 0;
    QObject::connect(&canvas, &WorkflowCanvas::nodeSelected, [&selected](const QJsonArray &path) {
        if (path == QJsonArray{"steps", "1", "group", "tasks", "0"}) ++selected;
    });
    if (!selectCard(&canvas, {"steps", "1", "group", "tasks", "0"}) || selected != 1)
        return 2;

    // Failure must preserve the draft and return control to the editor.
    WorkflowEditorWidget unavailable(temporary.path(), temporary.filePath("missing-cli"));
    unavailable.show();
    if (!waitUntil([&]() { return containsLabel(&unavailable, "Cannot start Dockpipe"); }))
        return 3;
    if (!unavailable.findChild<QPlainTextEdit *>("workflowYaml")->toPlainText().contains("my-workflow"))
        return 4;
    unavailable.hide();

#ifdef Q_OS_UNIX
    QFile stalled(temporary.filePath("stalled-cli"));
    if (!stalled.open(QIODevice::WriteOnly))
        return 20;
    stalled.write("#!/bin/sh\nexec sleep 30\n");
    stalled.close();
    stalled.setPermissions(QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
    WorkflowEditorWidget cancellable(temporary.path(), stalled.fileName());
    cancellable.show();
    if (!waitUntil([&]() { return button(&cancellable, "Cancel operation")->isVisible(); }))
        return 21;
    button(&cancellable, "Cancel operation")->click();
    if (!waitUntil([&]() { return containsLabel(&cancellable, "Operation cancelled"); }))
        return 22;
    cancellable.hide();
    if (!validateAndCloseWithoutWaiting(temporary)) {
        std::fputs("Closing active validation did not reap the CLI or release its temporary source asynchronously.\n", stderr);
        return 29;
    }
#endif

    const QString cli = qEnvironmentVariable("DOCKPIPE_STUDIO_TEST_CLI");
    if (cli.isEmpty()) {
        std::puts("Canvas and CLI failure checks passed; set DOCKPIPE_STUDIO_TEST_CLI for real CLI round-trip/save checks.");
        return 0;
    }
    const QString path = temporary.filePath("config.yml");
    QFile file(path);
    if (!file.open(QIODevice::WriteOnly))
        return 5;
    const QByteArray originalSource = QByteArray("\xef\xbb\xbf") + QByteArray(R"YAML(# Keep this workflow note.
name: development
description: Build, verify, and launch your project.
docker_preflight: false
steps:
  - id: Prepare workspace
    kind: host
    cmd: echo Preparing workspace
    cwd: repo
  - group:
      mode: async
      tasks:
        - id: Unit tests
          kind: host
          cmd: echo Run unit tests here
        - id: Check formatting
          kind: host
          cmd: echo Check formatting here
  - kind: host
    cmd: echo Start your application here
    vars:
      APP_ENV: development
)YAML").replace("\n", "\r\n");
    file.write(originalSource);
    file.close();
    WorkflowEditorWidget editor(temporary.path(), cli);
    editor.resize(1320, 840);
    bool opened = false;
    editor.openWorkflowAsync(path, [&](bool success) { opened = success; });
    if (opened || !editor.workflowPath().isEmpty())
        return 47;
    editor.show();
    auto *yaml = editor.findChild<QPlainTextEdit *>("workflowYaml");
    auto *view = editor.findChild<WorkflowCanvas *>("workflowCanvas");
    if (!waitUntil([&]() { return opened && containsLabel(&editor, "3 steps"); }))
        return 6;
    view->fitDocument();
    if (!selectCard(view, {"steps", "0"}))
        return 7;
    const QString screenshot = qEnvironmentVariable("DOCKPIPE_STUDIO_SCREENSHOT");
    if (!screenshot.isEmpty())
        editor.grab().save(screenshot);
    auto *workflowFiles = editor.findChild<ProjectFilesWidget *>();
    auto *filesToggle = editor.findChild<QPushButton *>("workflowFilesToggle");
    filesToggle->click();
    if (!workflowFiles->isVisible() || !workflowFiles->openFile(path))
        return 36;
    const QString filesScreenshot = qEnvironmentVariable("DOCKPIPE_WORKFLOW_FILES_SCREENSHOT");
    if (!filesScreenshot.isEmpty()) {
        QApplication::processEvents();
        editor.grab().save(filesScreenshot);
    }
    int fileRouteRuns = 0;
    QObject::connect(&editor, &WorkflowEditorWidget::runRequested, &editor,
        [&](const QString &) { ++fileRouteRuns; });
    auto *openWorkflow = workflowFiles->findChild<QPushButton *>("fileOpenWorkflow");
    if (!openWorkflow || !openWorkflow->isVisible())
        return 43;
    openWorkflow->click();
    if (fileRouteRuns != 0 || !view->isVisible() || editor.workflowPath() != path)
        return 44;
    if (!waitUntil([&]() { return button(&editor, "Save")->isEnabled(); }) || !selectCard(view, {"steps", "0"}))
        return 37;
    editor.resize(1000, 700);
    QApplication::processEvents();
    if (editor.width() > 1020 || !editor.findChild<QPushButton *>("applyStep")->isVisible())
        return 29;
    editor.resize(1320, 840);
    const QJsonArray unnamedRootPath{"steps", "2"};
    if (!selectCard(view, unnamedRootPath) || !editor.findChild<QLineEdit *>("stepId")->text().isEmpty())
        return 60;
    const QPointF unnamedPin(735, 305);
    view->scene()->selectedItems().first()->setPos(unnamedPin);
    editor.findChild<QPlainTextEdit *>("stepCommand")->setPlainText("echo Edited unnamed step");
    editor.findChild<QPushButton *>("applyStep")->click();
    if (!waitUntil([&]() { return yaml->toPlainText().contains("echo Edited unnamed step")
            && button(&editor, "Save")->isEnabled(); }))
        return 61;
    if (view->selectedPath() != unnamedRootPath
        || view->savedPositions().value("2").toArray() != QJsonArray{unnamedPin.x(), unnamedPin.y()})
        return 62;

    if (!selectCard(view, {"steps", "1"}))
        return 23;
    button(&editor, "Move later")->click();
    if (!waitUntil([&]() { return view->selectedPath() == QJsonArray{"steps", "2"}
            && button(&editor, "Save")->isEnabled(); }))
        return 53;
    if (view->savedPositions().contains("2"))
        return 63;
    button(&editor, "Move earlier")->click();
    if (!waitUntil([&]() { return view->selectedPath() == QJsonArray{"steps", "1"}
            && button(&editor, "Save")->isEnabled(); }))
        return 54;
    const QPointF pinnedGroup(390, 330);
    view->scene()->selectedItems().first()->setPos(pinnedGroup);
    const QJsonArray taskPath{"steps", "1", "group", "tasks", "0"};
    if (!selectCard(view, taskPath))
        return 56;
    editor.findChild<QPlainTextEdit *>("stepCommand")->setPlainText("echo Edited unit tests");
    editor.findChild<QPushButton *>("applyStep")->click();
    if (!waitUntil([&]() { return yaml->toPlainText().contains("echo Edited unit tests")
            && button(&editor, "Save")->isEnabled(); }))
        return 57;
    if (view->selectedPath() != taskPath
        || view->savedPositions().value("1").toArray() != QJsonArray{pinnedGroup.x(), pinnedGroup.y()})
        return 58;
    if (!selectCard(view, {"steps", "1"}))
        return 59;
    editor.findChild<QAction *>("addCommand")->trigger();
    if (!waitUntil([&]() { return yaml->toPlainText().contains("echo ready") && button(&editor, "Save")->isEnabled(); }))
        return 24;
    if (view->savedPositions().contains("1"))
        return 64;
    if (!selectCard(view, {"steps", "1", "group", "tasks", "2"}))
        return 25;
    button(&editor, "Remove step")->click();
    if (!waitUntil([&]() { return !yaml->toPlainText().contains("echo ready") && button(&editor, "Save")->isEnabled(); }))
        return 26;
    if (!selectCard(view, {"steps", "0"}))
        return 27;
    const QPointF pinned(73, 316);
    view->scene()->selectedItems().first()->setPos(pinned);
    editor.findChild<QLineEdit *>("stepId")->setText("Prepare updated workspace");
    auto *commandEdit = editor.findChild<QPlainTextEdit *>("stepCommand");
    commandEdit->setPlainText("echo changed");
    button(&editor, "Save")->click();
    if (!containsLabel(&editor, "Apply your inspector changes"))
        return 8;
    editor.findChild<QPushButton *>("applyStep")->click();
    if (!waitUntil([&]() { return yaml->toPlainText().contains("echo changed") && button(&editor, "Save")->isEnabled(); }))
        return 9;
    if (!yaml->toPlainText().contains("# Keep this workflow note."))
        return 10;
    if (!yaml->toPlainText().contains("Prepare updated workspace")
        || view->selectedPath() != QJsonArray{"steps", "0"}
        || view->savedPositions().value("0").toArray() != QJsonArray{pinned.x(), pinned.y()})
        return 55;
    int saves = 0;
    int runs = 0;
    QObject::connect(&editor, &WorkflowEditorWidget::workflowSaved, [&saves](const QString &) { ++saves; });
    QObject::connect(&editor, &WorkflowEditorWidget::runRequested, [&runs](const QString &) { ++runs; });
    button(&editor, "Save")->click();
    if (!waitUntil([&]() { return saves == 1; }))
        return 11;
    if (!file.open(QIODevice::ReadOnly))
        return 12;
    const QByteArray saved = file.readAll();
    file.close();
    if (!saved.contains("echo changed") || !saved.startsWith("\xef\xbb\xbf")
        || !saved.contains("\r\n") || runs != 0)
        return 13;
    // Run saves supporting-file drafts once, then continues without another click.
    if (!FilesTest::create(*workflowFiles, "support.txt"))
        return 45;
    workflowFiles->findChild<FileEditorWorkspace *>("fileEditorWorkspace")->activeEditor()->insertPlainText("supporting draft\n");
    button(&editor, "Run")->click();
    button(&editor, "Run")->click();
    if (!waitUntil([&]() { return runs == 1; }))
        return 14;
    QFile supporting(temporary.filePath("support.txt"));
    if (!supporting.open(QIODevice::ReadOnly) || supporting.readAll() != "supporting draft\n"
        || workflowFiles->hasUnsavedChanges() || saves != 2)
        return 46;

    // Invalid YAML never replaces the existing file or emits a run request.
    editor.findChild<QTabWidget *>()->setCurrentIndex(1);
    yaml->setPlainText("name: invalid\nsteps: [{kind: impossible}]\n");
    button(&editor, "Run")->click();
    if (!waitUntil([&]() { return button(&editor, "Save")->isEnabled(); }))
        return 15;
    if (!file.open(QIODevice::ReadOnly) || file.readAll() != saved || runs != 1)
        return 16;
    file.close();
    yaml->setPlainText(QString::fromUtf8(saved.mid(3)));
    // External changes must not be overwritten.
    if (!file.open(QIODevice::WriteOnly | QIODevice::Truncate))
        return 17;
    file.write("name: external\nsteps: []\n");
    file.close();
    button(&editor, "Save")->click();
    if (!waitUntil([&]() { return containsLabel(&editor, "changed on disk"); }) || saves != 2)
        return 18;

#ifdef Q_OS_UNIX
    // A pending admitted read is cancellable and never replaces a draft.
    const QByteArray previousBinary = qgetenv("DOCKPIPE_BIN");
    WorkflowEditorWidget reading(temporary.path(), cli);
    if (!waitUntil([&]() { return button(&reading, "Save")->isEnabled(); }))
        return 51;
    qputenv("DOCKPIPE_BIN", stalled.fileName().toUtf8());
    auto *readingYaml = reading.findChild<QPlainTextEdit *>("workflowYaml");
    const QString readingDraft = readingYaml->toPlainText();
    bool readFinished = false;
    bool readSucceeded = true;
    reading.openWorkflowAsync(path, [&](bool success) {
        readFinished = true;
        readSucceeded = success;
    });
    if (readFinished || !reading.workflowPath().isEmpty())
        return 52;
    if (!reading.operationPending() || !reading.property("workspaceOperationPending").toBool()
        || reading.confirmDiscardChanges())
        return 50;
    button(&reading, "Cancel operation")->click();
    if (!waitUntil([&]() { return readFinished; }) || readSucceeded || reading.operationPending()
        || reading.property("workspaceOperationPending").toBool() || readingYaml->toPlainText() != readingDraft || !reading.workflowPath().isEmpty())
        return 49;
    if (previousBinary.isNull())
        qunsetenv("DOCKPIPE_BIN");
    else
        qputenv("DOCKPIPE_BIN", previousBinary);
#endif

    // Flatpak authoring browses the workspace instead of creating a separate
    // document grant for the script. Exercise the actual picker and YAML edit.
    QFile script(temporary.filePath("convert obs.sh"));
    if (!script.open(QIODevice::WriteOnly))
        return 30;
    script.write("echo ready\n");
    script.close();
    WorkflowEditorWidget scriptEditor(temporary.path(), cli);
    scriptEditor.show();
    if (!waitUntil([&]() { return button(&scriptEditor, "Save")->isEnabled(); }))
        return 31;
    const QByteArray previousFlatpak = qgetenv("FLATPAK_ID");
    qputenv("FLATPAK_ID", "com.dockpipe.PathTest");
    bool workspacePicker = false;
    QTimer::singleShot(0, &scriptEditor, [&]() {
        auto *dialog = scriptEditor.findChild<QFileDialog *>();
        if (!dialog)
            return;
        workspacePicker = dialog->testOption(QFileDialog::DontUseNativeDialog);
        dialog->selectFile(script.fileName());
        QMetaObject::invokeMethod(dialog, "accept", Qt::DirectConnection);
    });
    QTimer::singleShot(2000, &scriptEditor, [&]() {
        if (auto *dialog = scriptEditor.findChild<QFileDialog *>())
            dialog->reject();
    });
    scriptEditor.findChild<QAction *>("addScript")->trigger();
    if (previousFlatpak.isNull())
        qunsetenv("FLATPAK_ID");
    else
        qputenv("FLATPAK_ID", previousFlatpak);
    auto *scriptYaml = scriptEditor.findChild<QPlainTextEdit *>("workflowYaml");
    if (!workspacePicker || !waitUntil([&]() { return scriptYaml->toPlainText().contains("convert obs.sh"); }))
        return 32;
    if (scriptYaml->toPlainText().contains(temporary.path()))
        return 33;
    // Both workflow and supporting drafts can be discarded in one continuation.
    // The Files approval must not expire inside the workflow confirmation dialog.
    yaml->appendPlainText("# unsaved workflow draft");
    if (!FilesTest::open(*workflowFiles, temporary.filePath("support.txt")))
        return 47;
    workflowFiles->findChild<FileEditorWorkspace *>("fileEditorWorkspace")->activeEditor()->insertPlainText("unsaved supporting draft\n");
    QTemporaryDir nextWorkspace;
    QTimer discard;
    int discardPrompts = 0;
    QObject::connect(&discard, &QTimer::timeout, &editor, [&]() {
        auto *dialog = qobject_cast<QMessageBox *>(QApplication::activeModalWidget());
        if (dialog && dialog->button(QMessageBox::Discard)) {
            ++discardPrompts;
            dialog->button(QMessageBox::Discard)->click();
        }
    });
    discard.start(10);
    bool switched = false;
    editor.setWorkspaceAsync(nextWorkspace.path(), cli, [&](bool success) { switched = success; });
    if (!waitUntil([&]() { return switched; }) || discardPrompts != 2
        || !workflowFiles->rootPath().isEmpty() || workflowFiles->hasUnsavedChanges()
        || editor.workdir() != nextWorkspace.path() || !editor.workflowPath().isEmpty()) {
        std::fprintf(stderr, "switch=%d prompts=%d root=%s dirty=%d workdir=%s path=%s\n", switched,
            discardPrompts, qPrintable(workflowFiles->rootPath()), workflowFiles->hasUnsavedChanges(),
            qPrintable(editor.workdir()), qPrintable(editor.workflowPath()));
        return 48;
    }
    discard.stop();
    std::puts("Workflow studio real-CLI editing, comment preservation, save, validation, conflict and run routing passed.");
    return 0;
}
