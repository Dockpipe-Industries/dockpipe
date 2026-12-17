#include "MainWindow.h"
#include "WorkflowCatalog.h"
#include "PackageSurfacePage.h"
#include "PackageDisplayWidget.h"
#include <QStackedWidget>
#include "ActivityWidget.h"
#include "LogViewerDialog.h"
#include "ResponsiveWidth.h"
#include <QTableWidget>
#include "LauncherSettings.h"
#include "LauncherTranslations.h"
#include "SettingsDialog.h"
#include "WorkflowCanvas.h"
#include "CanvasPanel.h"
#include <QMouseEvent>
#include "WorkflowEditorWidget.h"
#include "WorkflowLaunchDialog.h"
#include <QComboBox>
#include <QLineEdit>
#include <QJsonDocument>
#include "Theme.h"

#include <QApplication>
#include <QDialog>
#include <QDialogButtonBox>
#include <QTabBar>
#include <QDir>
#include <QElapsedTimer>
#include <QFile>
#include <QGraphicsScene>
#include <QKeyEvent>
#include <QLabel>
#include <QListWidget>
#include <QMessageBox>
#include <QMenu>
#include <QMenuBar>
#include <QSplitter>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QProxyStyle>
#include <QStyle>
#include <QSettings>
#include <QPointer>
#include <QTabWidget>
#include <QTemporaryDir>
#include <QThread>
#include <QTimer>
#include <QToolButton>
#include <cstdio>
#include <functional>

namespace {
// Exercise desktops that request stock icons on standard dialog buttons.
class StockDialogIconStyle final : public QProxyStyle {
public:
    StockDialogIconStyle() : QProxyStyle("Fusion") {}

    int styleHint(StyleHint hint, const QStyleOption *option = nullptr,
                  const QWidget *widget = nullptr, QStyleHintReturn *data = nullptr) const override
    {
        if (hint == SH_DialogButtonBox_ButtonsHaveIcons)
            return 1;
        return QProxyStyle::styleHint(hint, option, widget, data);
    }
};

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

QPushButton *button(QWidget *widget, const QString &text)
{
    for (auto *candidate : widget->findChildren<QPushButton *>()) {
        if (candidate->text() == text)
            return candidate;
    }
    return nullptr;
}

bool containsLabel(QWidget *widget, const QString &text)
{
    for (auto *label : widget->findChildren<QLabel *>()) {
        if (label->text().contains(text))
            return true;
    }
    return false;
}

bool writeFile(const QString &path, const QByteArray &bytes)
{
    QFile file(path);
    return file.open(QIODevice::WriteOnly) && file.write(bytes) == bytes.size();
}
}

int main(int argc, char **argv)
{
    QTemporaryDir temporary;
    qputenv("XDG_CONFIG_HOME", temporary.filePath("settings").toUtf8());
    qputenv("DOCKPIPE_GLOBAL_ROOT", temporary.filePath("global").toUtf8());
    qputenv("DOCKPIPE_TEST_ROOT", temporary.path().toUtf8());
    const QString cli = temporary.filePath("dockpipe");
    if (!writeFile(cli, R"SH(#!/bin/sh
operation="$1:$2"
if [ -n "${PACKAGE_TEST_ORIGINAL:-}" ] && [ "${PACKAGE_TEST_INHERITED:-}" = "$PACKAGE_TEST_ORIGINAL" ]; then
    printf 'ok' > "$DOCKPIPE_TEST_ROOT/surface-environment-proof"
fi
for argument in "$@"; do
    if [ -n "${PACKAGE_TEST_ORIGINAL:-}" ] && [ "$argument" = "$PACKAGE_TEST_ORIGINAL" ]; then
        printf 'leaked' > "$DOCKPIPE_TEST_ROOT/surface-environment-proof"
    fi
    case "$argument" in
    DOCKPIPE_SURFACE_LAUNCH_ID=*)
        printf '%s' "${argument#DOCKPIPE_SURFACE_LAUNCH_ID=}" > "$DOCKPIPE_TEST_ROOT/surface-launch-id" ;;
    esac
done
case "$operation" in
catalog:list)
    if [ "$DOCKPIPE_SURFACE_CATALOG_TEST" = "upgrade" ]; then
        printf '{"workflows":[],"resolver_details":[{"name":"example.first","version":"2.0.0","title":"Updated provider","surface":{"schema":1,"id":"example.resources","title":"Updated resources","snapshot":"/unused.yml","actions":[]}}]}'
        exit 0
    fi
    if [ "$DOCKPIPE_SURFACE_CATALOG_TEST" = "1" ]; then
        printf '{"workflows":[{"workflow_id":"demo","display_name":"Development","config_path":"%s/config.yml"}],"resolver_details":[{"name":"example.first","title":"First provider","surface":{"schema":1,"id":"example.resources","title":"Example Resources","snapshot":"/unused.yml","actions":[{"id":"create","title":"Create","scope":"surface","workflow_id":"demo","launch_environment":{"%s":{"PACKAGE_TEST_INHERITED":{"inherit":"PACKAGE_TEST_ORIGINAL"}}}}]}},{"name":"example.second","title":"Second provider","surface":{"schema":1,"id":"example.resources","title":"Example Resources","snapshot":"/unused.yml","actions":[]}}]}' "$DOCKPIPE_TEST_ROOT" "$DOCKPIPE_TEST_SURFACE_PLATFORM"
        exit 0
    fi
    if [ "$DOCKPIPE_VSCODE_CATALOG_TEST" = "1" ]; then
        echo '{"workflows":[{"workflow_id":"vscode-task:build","display_name":"Build","source":"vscode","source_kind":"task","source_path":".vscode/tasks.json","source_name":"Build","cloneable":true,"supported":false,"unsupported_reason":"Unsupported variable","warnings":["Run only"]}]}'
        exit 0
    fi
    printf '{"workflows":[{"workflow_id":"demo","display_name":"Development","config_path":"%s/config.yml"}]}' "$DOCKPIPE_TEST_ROOT" ;;
files:--request)
    if [ -n "$DOCKPIPE_STUDIO_TEST_CLI" ]; then
        exec "$DOCKPIPE_STUDIO_TEST_CLI" "$@"
    fi
    exit 1 ;;
workflow:document|workflow:validate)
    if [ -n "$DOCKPIPE_STUDIO_TEST_CLI" ]; then
        exec "$DOCKPIPE_STUDIO_TEST_CLI" "$@"
    fi
    echo '{"source":"name: my-workflow\ndescription: \"\"\ndocker_preflight: false\nsteps: []\n","document":{"name":"my-workflow","steps":[]}}' ;;
--workflow-file:*|--workflow:*)
    printf 'Preparing workspace\nRunning checks\nApplication ready\n' ;;
*) echo '{}' ;;
esac
)SH"))
        return 1;
    QFile::setPermissions(cli, QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner);
    qputenv("DOCKPIPE_BIN", cli.toUtf8());
    qputenv("PATH", temporary.path().toUtf8() + ":" + qgetenv("PATH"));
    QApplication app(argc, argv);
    app.setStyle(new StockDialogIconStyle);
    app.setOrganizationName("DockpipeWorkspaceTest");
    app.setApplicationName("CanvasWorkspaceTest");
    QSettings::setDefaultFormat(QSettings::IniFormat);
    QSettings::setPath(QSettings::IniFormat, QSettings::UserScope, temporary.filePath("preferences"));
    applyDockpipeLauncherTheme(app);
    qputenv("DOCKPIPE_VSCODE_CATALOG_TEST", "1");
    const auto importedCatalog = WorkflowCatalog::discoverCatalog(temporary.path());
    qunsetenv("DOCKPIPE_VSCODE_CATALOG_TEST");
    if (importedCatalog.workflows.size() != 1)
        return 40;
    const auto &imported = importedCatalog.workflows.first();
    if (imported.source != "vscode" || imported.sourceKind != "task"
        || imported.sourcePath != ".vscode/tasks.json" || imported.sourceName != "Build"
        || !imported.cloneable || imported.supported || imported.unsupportedReason != "Unsupported variable"
        || !imported.catalogTitle().contains("VS Code") || !imported.catalogDescription().contains("Run only"))
        return 41;

    if (qEnvironmentVariable("DOCKPIPE_TEST_THEME") == "light") {
        QFile shared(":/theme/dockpipe.qss");
        QFile light(":/theme/dockpipe-light.qss");
        if (!shared.open(QIODevice::ReadOnly) || !light.open(QIODevice::ReadOnly))
            return 2;
        app.setStyleSheet(QString());
        app.setPalette(app.style()->standardPalette());
        app.setStyleSheet(QString::fromUtf8(shared.readAll() + light.readAll()));
    }
    WorkflowMeta inputWorkflow;
    inputWorkflow.source = "vscode";
    inputWorkflow.displayName = "Imported input controls";
    WorkflowInputMeta passwordInput;
    passwordInput.fieldName = "password";
    passwordInput.envName = "DOCKPIPE_VSCODE_INPUT_SECRET";
    passwordInput.type = "string";
    passwordInput.attributes.insert("password", "true");
    WorkflowInputMeta choiceInput;
    choiceInput.fieldName = "environment";
    choiceInput.envName = "DOCKPIPE_VSCODE_INPUT_ENVIRONMENT";
    choiceInput.type = "string";
    choiceInput.attributes.insert("options", "[\"dev\",\"test\"]");
    inputWorkflow.inputs = {passwordInput, choiceInput};
    WorkflowLaunchDialog inputDialog(inputWorkflow, {}, nullptr);
    const auto passwordEditors = inputDialog.findChildren<QLineEdit *>();
    const auto choices = inputDialog.findChildren<QComboBox *>();
    if (passwordEditors.size() != 1 || passwordEditors.first()->echoMode() != QLineEdit::Password
        || choices.size() != 1 || choices.first()->count() != 2)
        return 42;
    passwordEditors.first()->setText(" fixture secret ");
    choices.first()->setCurrentIndex(1);
    if (inputDialog.values().value(passwordInput.envName) != " fixture secret "
        || inputDialog.values().value(choiceInput.envName) != "test")
        return 43;
    Context secretContext = Context::createNew();
    secretContext.transientLaunchEnv.insert(passwordInput.envName, "fixture secret");
    if (QJsonDocument(secretContext.toJson()).toJson().contains("fixture secret")
        || SessionManager::dockpipeArguments(secretContext).join(' ').contains("fixture secret"))
        return 44;
    LauncherSettings settings;
    settings.projectFolder = temporary.path();
    settings.uiMode = "advanced";
    settings.thirdPartyDisclaimerDismissed = true;
    settings.save();
    const QString path = temporary.filePath("config.yml");
    if (!writeFile(path, R"YAML(name: development
description: Prepare, verify, and start your application.
docker_preflight: false
steps:
  - id: Prepare workspace
    kind: host
    cmd: echo preparing
  - id: Run checks
    kind: host
    cmd: echo checking
  - id: Start application
    kind: host
    cmd: echo ready
)YAML"))
        return 3;

    const bool surfaceTest = QCoreApplication::arguments().contains("--surfaces");
    if (surfaceTest) {
        qputenv("DOCKPIPE_SURFACE_CATALOG_TEST", "1");
        qputenv("DOCKPIPE_TEST_SURFACE_PLATFORM", PackageDisplayWidget::platformName().toUtf8());
        qputenv("PACKAGE_TEST_ORIGINAL", "private-surface-route-fixture");
    }
    MainWindow window;
    window.resize(1380, 900);
    window.show();
    if (QCoreApplication::arguments().contains("--language-restart")) {
        app.setProperty("dockpipeTranslationLanguage", "en");
        auto *workflow = window.findChild<WorkflowEditorWidget *>();
        if (!workflow || !waitUntil([&]() { return containsLabel(workflow, "0 steps"); }))
            return 75;
        int restarts = 0;
        int prompts = 0;
        int cancellations = 0;
        QObject::connect(&window, &MainWindow::restartRequested, &window, [&]() { ++restarts; });
        const auto saveLanguage = [&](const QString &language, bool restartNow, int expectedPrompts,
                                      int expectedCancellations) {
            bool settingsSubmitted = false;
            QTimer automate;
            automate.setInterval(10);
            QObject::connect(&automate, &QTimer::timeout, &window, [&]() {
                auto *modal = QApplication::activeModalWidget();
                if (auto *settingsDialog = qobject_cast<SettingsDialog *>(modal)) {
                    if (settingsSubmitted)
                        return;

                    auto *languages = settingsDialog->findChild<QComboBox *>("settingsLanguage");
                    auto *buttons = settingsDialog->findChild<QDialogButtonBox *>();
                    if (!languages || !buttons || !buttons->button(QDialogButtonBox::Ok))
                        return;

                    languages->setCurrentIndex(languages->findData(language));
                    settingsSubmitted = true;
                    // Saving settings can open another modal dialog. Let this timer keep running inside it.
                    QTimer::singleShot(0, buttons->button(QDialogButtonBox::Ok), &QPushButton::click);
                } else if (auto *message = qobject_cast<QMessageBox *>(modal)) {
                    if (message->objectName() == "languageRestartPrompt") {
                        auto *choice = message->findChild<QPushButton *>(restartNow
                            ? "languageRestartNow" : "languageRestartLater");
                        if (!choice)
                            return;

                        ++prompts;
                        QTimer::singleShot(0, choice, &QPushButton::click);
                    } else if (message->button(QMessageBox::Discard) && message->button(QMessageBox::Cancel)) {
                        ++cancellations;
                        QTimer::singleShot(0, message->button(QMessageBox::Cancel), &QPushButton::click);
                    }
                }
            });
            automate.start();
            const bool opened = QMetaObject::invokeMethod(&window, "onOpenSettings", Qt::DirectConnection);
            return opened && waitUntil([&]() {
                return settingsSubmitted && LauncherTranslations::savedLanguage() == language
                    && prompts >= expectedPrompts && cancellations >= expectedCancellations
                    && !QApplication::activeModalWidget();
            });
        };
        if (!saveLanguage("en", true, 0, 0) || prompts != 0 || restarts != 0)
            return 70;
        if (!saveLanguage("fr", false, 1, 0) || prompts != 1 || restarts != 0)
            return 71;
        auto *source = workflow->findChild<QPlainTextEdit *>("workflowYaml");
        if (!source)
            return 72;
        const QString originalSource = source->toPlainText();
        source->appendPlainText("# unsaved restart fixture");
        if (!saveLanguage("fr", true, 2, 1) || prompts != 2 || cancellations != 1 || restarts != 0
            || !window.isEnabled() || !source->toPlainText().contains("# unsaved restart fixture"))
            return 73;
        source->setPlainText(originalSource);
        // Quit completion includes asynchronous surface shutdown.
        if (!saveLanguage("fr", true, 3, 1) || prompts != 3 || !waitUntil([&]() { return restarts == 1; })
            || window.isEnabled() || source->isEnabled()) {
            std::fprintf(stderr, "Restart completion failed: prompts=%d restarts=%d cancellations=%d pending=%d sourceRestored=%d\n",
                prompts, restarts, cancellations, window.property("leaveConfirmationPending").toBool(),
                source->toPlainText() == originalSource);
            return 74;
        }
        std::puts("Language restart, Later, unchanged language and unsaved-work cancellation passed.");
        return 0;
    }
    if (surfaceTest) {
        auto *navigation = window.findChild<QListWidget *>("workspaceNavigation");
        auto *stack = window.findChild<QStackedWidget *>("workspacePages");
        if (!waitUntil([&]() { return window.findChildren<PackageSurfacePage *>().size() == 1; }))
            return 50;
        auto *surface = window.findChild<PackageSurfacePage *>();
        if (surface->findChild<QComboBox *>("surfaceProvider")->count() != 2)
            return 51;
        int surfaceRow = -1;
        for (int row = 0; row < navigation->count(); ++row) {
            if (navigation->item(row)->text() == "Example Resources")
                surfaceRow = row;
        }
        if (surfaceRow < 0)
            return 52;
        navigation->setCurrentRow(surfaceRow);
        if (stack->currentWidget() != surface || !surface->isVisible())
            return 53;

        auto *side = window.findChild<QToolButton *>("workspaceSideView");
        auto *split = window.findChild<QSplitter *>("workspaceSplitView");
        if (!side || !side->isVisible() || !side->menu() || !split)
            qFatal("Package workspace tools are missing");
        const auto chooseTool = [side](const QString &label) {
            for (auto *action : side->menu()->actions()) {
                if (action->text() == label) {
                    action->trigger();
                    return;
                }
            }
            qFatal("Missing side view: %s", qPrintable(label));
        };
        const auto checkSideMenu = [side](const QString &expected) {
            side->menu()->aboutToShow();
            QStringList checked;
            for (auto *action : side->menu()->actions()) {
                if (action->isChecked())
                    checked.append(action->text());
            }
            const QStringList labels = expected.isEmpty() ? QStringList{} : QStringList{expected};
            if (checked != labels)
                qFatal("Unexpected active side tool: %s", qPrintable(checked.join(", ")));
        };
        checkSideMenu({});
        auto *workflows = stack->widget(1);
        auto *environments = stack->widget(2);
        auto *containers = stack->widget(3);
        chooseTool("Workflows");
        if (split->widget(1) != workflows || stack->currentWidget() != surface)
            qFatal("Workflows must share the workspace page beside the package");
        checkSideMenu("Workflows");
        chooseTool("Workflows");
        checkSideMenu("Workflows");
        if (split->widget(1) != workflows || split->count() != 2)
            qFatal("Reselecting a side tool replaced its view");
        chooseTool("Containers");
        checkSideMenu("Containers");
        if (split->widget(1) != containers || stack->widget(1) != workflows)
            qFatal("Replacing Workflows did not restore its page");
        chooseTool("Virtual Machines");
        if (split->widget(1) != environments || stack->widget(3) != containers)
            qFatal("VM controls must use the existing Environments page");
        checkSideMenu("Virtual Machines");
        chooseTool("Close side view");
        checkSideMenu({});
        if (split->count() != 1 || stack->widget(2) != environments || stack->currentWidget() != surface)
            qFatal("Closing the side view lost workspace state");
        navigation->setCurrentRow(0);
        surface->publicWorkflowRequested("demo", "example.resources", "create", {});
        const QString launchPath = temporary.filePath("surface-launch-id");
        if (!waitUntil([&]() { return QFile::exists(launchPath); }) || stack->currentWidget() != surface)
            return 56;
        QFile launchFile(launchPath);
        if (!launchFile.open(QIODevice::ReadOnly) || launchFile.readAll().size() != 36)
            return 57;
        const QString environmentProofPath = temporary.filePath("surface-environment-proof");
        if (!waitUntil([&]() { return QFile::exists(environmentProofPath); })) {
            std::fputs("Surface action did not deliver its declared inherited environment.\n", stderr);
            return 59;
        }
        QFile environmentProof(environmentProofPath);
        if (!environmentProof.open(QIODevice::ReadOnly) || environmentProof.readAll() != "ok")
            return 60;
        QFile storedContexts(ContextStore::contextsPath());
        if (storedContexts.open(QIODevice::ReadOnly) && storedContexts.readAll().contains("DOCKPIPE_SURFACE_LAUNCH_ID"))
            return 58;
        if (storedContexts.isOpen()) {
            storedContexts.seek(0);
            if (storedContexts.readAll().contains("private-surface-route-fixture"))
                return 61;
        }
        const QString capture = qEnvironmentVariable("DOCKPIPE_UI_CAPTURE");
        if (!capture.isEmpty())
            window.grab().save(capture + "-surfaces.png");
        auto *pages = window.findChild<QMenu *>("packagePagesMenu");
        auto *view = window.findChild<QMenu *>("workspaceViewMenu");
        const auto routeCount = [view](const QString &title) {
            int count = 0;
            for (auto *action : view->actions()) {
                if (action->text() == title)
                    ++count;
            }
            return count;
        };
        if (!pages || !view || pages->actions().size() != 1 || !pages->actions().first()->isChecked())
            qFatal("Expected one enabled page for both installed providers");

        chooseTool("Workflows");
        QPointer<PackageSurfacePage> original = surface;
        pages->actions().first()->trigger();
        if (original || split->count() != 1 || stack->widget(1) != workflows || side->isVisible()
            || routeCount("Example Resources") != 0 || pages->actions().first()->isChecked())
            qFatal("Disabling the selected page left an active route or borrowed tool");
        QPointer<QAction> previousToggle = pages->actions().first();
        QMetaObject::invokeMethod(&window, "rebuildUi", Qt::DirectConnection);
        if (!waitUntil([&] { return previousToggle.isNull(); })
            || window.findChild<PackageSurfacePage *>() || pages->actions().size() != 1
            || pages->actions().first()->isChecked())
            qFatal("Discovery restored a disabled contribution");

        pages->actions().first()->trigger();
        if (!waitUntil([&] { return window.findChild<PackageSurfacePage *>() != nullptr; }))
            qFatal("Could not re-enable the installed page");
        auto *replacement = window.findChild<PackageSurfacePage *>();
        if (replacement->isVisible() || routeCount("Example Resources") != 1
            || replacement->inventoryDiagnostic().value("snapshot_busy").toBool())
            qFatal("Re-enabling a page must not open it or start a snapshot");
        navigation->setCurrentRow(surfaceRow);
        if (stack->currentWidget() != replacement)
            qFatal("Re-enabled page is not reachable");
        qputenv("DOCKPIPE_SURFACE_CATALOG_TEST", "upgrade");
        QMetaObject::invokeMethod(&window, "rebuildUi", Qt::DirectConnection);
        if (!waitUntil([&] { return routeCount("Updated resources") == 1; })
            || navigation->currentItem()->text() != "Updated resources"
            || routeCount("Example Resources") != 0 || stack->currentWidget() != replacement
            || replacement->findChild<QComboBox *>("surfaceProvider")->count() != 1
            || replacement->supportsWorkflow("demo"))
            qFatal("The upgraded page kept stale actions, labels or providers");

        qunsetenv("DOCKPIPE_SURFACE_CATALOG_TEST");
        QMetaObject::invokeMethod(&window, "rebuildUi", Qt::DirectConnection);
        if (!waitUntil([&]() { return window.findChildren<PackageSurfacePage *>().isEmpty(); }))
            return 54;
        if (routeCount("Updated resources") || !pages->actions().isEmpty() || pages->isEnabled())
            qFatal("Uninstall left a package route or preference action");
        if (!stack->widget(2) || !window.findChild<QListWidget *>("workspaceNavigation"))
            return 55;
        std::puts("Package surface grouping, dynamic navigation, provider selection and removal passed.");
        return 0;
    }
#ifndef Q_OS_MACOS
    if (!(window.windowFlags() & Qt::FramelessWindowHint)
        || !window.findChild<QToolButton *>("windowClose")
        || !window.findChild<QToolButton *>("windowClose")->isVisible())
        return 28;
    QToolButton *maximize = nullptr;
    for (auto *control : window.findChildren<QToolButton *>("windowControl")) {
        if (control->accessibleName() == "Maximize or restore")
            maximize = control;
    }
    if (!maximize)
        return 30;
    maximize->click();
    if (!window.isMaximized())
        return 31;
    maximize->click();
    if (window.isMaximized())
        return 32;
    QApplication::processEvents();
    window.activateWindow();
    QApplication::processEvents();
    auto *menu = window.menuBar();
    const QPoint start = window.pos();
    const QPoint local(500, 20);
    const QPoint global = menu->mapToGlobal(local);
    QMouseEvent press(QEvent::MouseButtonPress, local, global,
        Qt::LeftButton, Qt::LeftButton, Qt::NoModifier);
    QApplication::sendEvent(menu, &press);
    QMouseEvent move(QEvent::MouseMove, local + QPoint(20, 20), global + QPoint(20, 20),
        Qt::NoButton, Qt::LeftButton, Qt::NoModifier);
    QApplication::sendEvent(menu, &move);
    QMouseEvent release(QEvent::MouseButtonRelease, local + QPoint(20, 20), global + QPoint(20, 20),
        Qt::LeftButton, Qt::NoButton, Qt::NoModifier);
    QApplication::sendEvent(menu, &release);
    if (window.pos() != start + QPoint(20, 20)) {
        std::fprintf(stderr, "Header drag: (%d,%d) -> (%d,%d)\n",
            start.x(), start.y(), window.x(), window.y());
        return 33;
    }
#endif
    auto *editor = window.findChild<WorkflowEditorWidget *>();
    auto *navigation = window.findChild<QListWidget *>("workspaceNavigation");
    auto *output = window.findChild<QPlainTextEdit *>("inlineConsole");
    auto *toggle = window.findChild<QPushButton *>("workflowConsoleToggle");
    auto *properties = window.findChild<QPushButton *>("workflowPropertiesButton");
    if (!editor || editor->isWindow() || !output || !toggle || !properties)
        return 4;
    if (!waitUntil([&]() { return containsLabel(editor, "0 steps") && navigation->currentRow() == 2; }))
        return 5;
    if (output->isVisible() || properties->isChecked() || !editor->workflowPath().isEmpty())
        return 6;
    const auto capture = [&](const QString &suffix) {
        QApplication::processEvents();
        const QString prefix = qEnvironmentVariable("DOCKPIPE_UI_CAPTURE");
        if (!prefix.isEmpty())
            window.grab().save(prefix + suffix + ".png");
    };
    auto *canvas = editor->findChild<WorkflowCanvas *>();
    if (canvas->width() < editor->width() - 4 || canvas->height() < editor->height() - 4)
        return 17;
    const QSize canvasSize = canvas->size();
    capture("-blank");
    toggle->click();
    if (canvas->size() != canvasSize)
        return 18;
    if (!output->isVisible())
        return 7;
    button(window.findChild<QWidget *>("workflowTerminalPanel"), "Hide")->click();
    if (output->isVisible() || toggle->isChecked())
        return 8;
    window.activateWindow();
    editor->findChild<WorkflowCanvas *>()->setFocus();
    QApplication::processEvents();
    QKeyEvent shortcut(QEvent::KeyPress, Qt::Key_QuoteLeft, Qt::ControlModifier);
    QApplication::sendEvent(editor->findChild<WorkflowCanvas *>(), &shortcut);
    if (!waitUntil([&]() { return output->isVisible(); }))
        return 9;
    toggle->click();

    if (qEnvironmentVariableIsEmpty("DOCKPIPE_STUDIO_TEST_CLI")) {
        std::puts("Embedded blank canvas, hidden panels and output shortcut passed; set DOCKPIPE_STUDIO_TEST_CLI for picker/run integration.");
        return 0;
    }
    auto *pickerButton = window.findChild<QPushButton *>("workflowPickerButton");
    auto *picker = window.findChild<QDialog *>("workflowPicker");
    auto *pickerList = picker->findChild<QListWidget *>("workflowPickerList");
    pickerButton->click();
    auto *pickerPreview = picker->findChild<QLabel *>("workflowPreview");
    if (!waitUntil([&] {
            return picker->isVisible() && pickerList && pickerList->count() == 1
                && pickerList->isVisible() && pickerList->viewport()->height() >= 100
                && pickerPreview && pickerPreview->isVisible() && pickerPreview->height() >= 70;
        })) {
        std::fputs("The workflow picker list or preview did not have a usable height.\n", stderr);
        return 10;
    }

    pickerList->setCurrentRow(0);
    auto *item = pickerList->item(0);
    auto *row = pickerList->itemWidget(item);
    const auto *title = row ? row->findChild<QLabel *>("contextTitle") : nullptr;
    const auto *detail = row ? row->findChild<QLabel *>("contextMeta") : nullptr;
    if (!title || !detail || title->text().isEmpty() || detail->text().isEmpty()) {
        std::fputs("The workflow picker did not show both lines in its result row.\n", stderr);
        return 65;
    }

    const QRect itemBounds = pickerList->visualItemRect(item);
    const int topInset = title->mapTo(pickerList->viewport(), QPoint()).y() - itemBounds.top();
    const int bottomInset = itemBounds.bottom() + 1
        - detail->mapTo(pickerList->viewport(), QPoint(0, detail->height())).y();
    if (topInset < 8 || bottomInset < 8 || qAbs(topInset - bottomInset) > 1
        || title->height() < title->fontMetrics().height() || detail->height() < detail->fontMetrics().height()) {
        std::fprintf(stderr, "Workflow result text was not centered or did not fit (%d px above, %d px below).\n",
                     topInset, bottomInset);
        return 65;
    }

    capture("-picker");
    const QString capturePrefix = qEnvironmentVariable("DOCKPIPE_UI_CAPTURE");
    if (!capturePrefix.isEmpty())
        picker->grab().save(capturePrefix + "-picker-dialog.png");
    picker->findChild<QPushButton *>("openWorkflowOnCanvas")->click();
    if (!waitUntil([&] { return !picker->isVisible() && editor->workflowPath() == path && containsLabel(editor, "3 steps"); }))
        return 10;

    bool safeClose = false;
    QTimer::singleShot(0, &window, [&]() {
        auto *message = qobject_cast<QMessageBox *>(QApplication::activeModalWidget());
        if (!message)
            return;
        auto *close = message->findChild<QToolButton *>("windowClose");
        auto *heading = message->findChild<QLabel *>("dialogHeading");
        const QString prefix = qEnvironmentVariable("DOCKPIPE_UI_CAPTURE");
        if (!prefix.isEmpty())
            message->grab().save(prefix + "-confirmation.png");
        safeClose = close && heading && heading->text() == "Unsaved workflow";
        if (close)
            close->click();
        else
            message->reject();
    });
    const auto answer = QMessageBox::question(&window, "Unsaved workflow",
        "Discard the unsaved changes to this workflow?",
        QMessageBox::Discard | QMessageBox::Cancel, QMessageBox::Cancel);
    if (!safeClose || answer != QMessageBox::Cancel)
        return 29;
    bool aboutButtonIsClean = false;
    QTimer::singleShot(0, &window, [&]() {
        auto *about = qobject_cast<QMessageBox *>(QApplication::activeModalWidget());
        if (!about)
            return;
        auto *ok = about->button(QMessageBox::Ok);
        aboutButtonIsClean = ok && ok->icon().isNull();
        const QString prefix = qEnvironmentVariable("DOCKPIPE_UI_CAPTURE");
        if (!prefix.isEmpty())
            about->grab().save(prefix + "-about.png");
        if (ok)
            ok->click();
        else
            about->reject();
    });
    if (!QMetaObject::invokeMethod(&window, "onAbout", Qt::DirectConnection)
        || !aboutButtonIsClean)
        return 34;
    editor->findChild<WorkflowCanvas *>()->fitDocument();
    capture("-loaded");
    button(editor, "Run")->click();
    if (!waitUntil([&]() { return output->toPlainText().contains("Application ready"); }))
        return 11;
    if (navigation->currentRow() != 2 || !output->isVisible() || editor->workflowPath() != path)
        return 12;
    capture("-output");
    window.resize(1180, 780);
    QApplication::processEvents();
    if (window.width() > 1180 || editor->findChild<WorkflowCanvas *>()->height() < 180) {
        std::fprintf(stderr, "Compact workflow size=%dx%d minimum=%dx%d canvas=%dx%d\n",
            window.width(), window.height(), window.minimumWidth(), window.minimumHeight(),
            canvas->width(), canvas->height());
        for (auto *child : window.findChildren<QWidget *>()) {
            if (child->minimumWidth() > 800 || child->minimumSizeHint().width() > 800)
                std::fprintf(stderr, "Wide widget %s (%s) size=%dx%d minimum=%dx%d hint=%dx%d\n",
                    qPrintable(child->objectName()), child->metaObject()->className(), child->width(), child->height(),
                    child->minimumWidth(), child->minimumHeight(), child->minimumSizeHint().width(), child->minimumSizeHint().height());
        }
        if (auto *conflicts = window.findChild<QWidget *>("gitConflictGuide")) {
            for (auto *child : conflicts->findChildren<QWidget *>()) {
                if (child->minimumWidth() > 150 || child->minimumSizeHint().width() > 150)
                    std::fprintf(stderr, "Conflict child %s (%s) minimum=%d hint=%d policy=%d\n",
                        qPrintable(child->objectName()), child->metaObject()->className(), child->minimumWidth(),
                        child->minimumSizeHint().width(), int(child->sizePolicy().horizontalPolicy()));
            }
        }
        capture("-compact-failure");
        return 13;
    }
    capture("-compact");
    properties->click();
    QApplication::processEvents();
    auto *inspector = editor->findChild<QWidget *>("studioSidebar");
    auto *terminal = editor->findChild<QWidget *>("workflowTerminalPanel");
    if (!inspector->isVisible() || !editor->rect().contains(inspector->geometry())
        || terminal->geometry().intersects(inspector->geometry()))
        return 19;
    capture("-properties");
    auto *panel = static_cast<CanvasPanel *>(inspector);
    auto *handle = panel->findChild<QWidget *>("canvasPropertiesTitleBar");
    const auto drag = [](QWidget *target, const QPoint &local, const QPoint &delta) {
        const QPoint global = target->mapToGlobal(local);
        QMouseEvent press(QEvent::MouseButtonPress, local, global, Qt::LeftButton, Qt::LeftButton, Qt::NoModifier);
        QApplication::sendEvent(target, &press);
        QMouseEvent move(QEvent::MouseMove, local + delta, global + delta, Qt::NoButton, Qt::LeftButton, Qt::NoModifier);
        QApplication::sendEvent(target, &move);
        QMouseEvent release(QEvent::MouseButtonRelease, local + delta, global + delta, Qt::LeftButton, Qt::NoButton, Qt::NoModifier);
        QApplication::sendEvent(target, &release);
    };
    const QRect original = panel->geometry();
    drag(handle, QPoint(15, 15), QPoint(-140, -20));
    if (panel->pos() == original.topLeft() || !editor->rect().contains(panel->geometry()))
        return 20;
    const QRect moved = panel->geometry();
    properties->click();
    properties->click();
    if (panel->geometry() != moved)
        return 21;
    drag(panel, QPoint(panel->width() - 3, panel->height() - 3), QPoint(100, -40));
    if (panel->size() == moved.size() || !editor->rect().contains(panel->geometry()))
        return 22;
    capture("-moved");
    const QRect resized = panel->geometry();
    {
        CanvasPanel restored("properties", editor);
        restored.placeDefault(QRect(16, 16, 300, 300));
        if (restored.geometry() != resized)
            return 24;
    }
    drag(panel, QPoint(2, 2), QPoint(2000, 2000));
    if (panel->geometry().bottomRight() != resized.bottomRight()
        || panel->width() < 280 || panel->height() < 180)
        return 25;
    auto *outputPanel = static_cast<CanvasPanel *>(terminal);
    const QRect outputOriginal = outputPanel->geometry();
    drag(outputPanel->findChild<QWidget *>("canvasOutputTitleBar"), QPoint(15, 15), QPoint(70, -90));
    if (outputPanel->pos() == outputOriginal.topLeft())
        return 26;
    const QRect outputMoved = outputPanel->geometry();
    toggle->click();
    toggle->click();
    if (outputPanel->geometry() != outputMoved)
        return 27;
    window.resize(980, 700);
    QApplication::processEvents();
    if (!editor->rect().contains(panel->geometry()))
        return 23;
    panel->resetPlacement();
    outputPanel->resetPlacement();
    properties->click();
    navigation->setCurrentRow(1);
    navigation->setCurrentRow(2);
    if (editor->workflowPath() != path)
        return 14;

    // Cancelled switches must preserve both the file and unapplied YAML draft.
    editor->findChild<QTabWidget *>()->setCurrentIndex(1);
    auto *yaml = editor->findChild<QPlainTextEdit *>("workflowYaml");
    const QString draft = yaml->toPlainText() + "# draft retained\n";
    yaml->setPlainText(draft);
    pickerButton->click();
    auto *runPicked = picker->findChild<QPushButton *>("runPickedWorkflow");
    if (!waitUntil([&] { return picker->isVisible() && pickerList->count() == 1; }))
        return 35;

    pickerList->setCurrentRow(0);
    if (!waitUntil([&] { return runPicked && runPicked->isEnabled(); }))
        return 35;

    runPicked->click();
    if (yaml->toPlainText() != draft || editor->workflowPath() != path
        || !waitUntil([&] { return !picker->isVisible() && output->toPlainText().contains("Application ready"); }))
        return 35;
    auto *sections = window.findChild<QTabBar *>("workflowSections");
    if (!sections || sections->count() != 3)
        return 36;
    sections->setCurrentIndex(1);
    if (editor->isVisible())
        return 39;
    capture("-workflow-running");
    sections->setCurrentIndex(2);
    capture("-workflow-history");
    sections->setCurrentIndex(0);
    if (!editor->isVisible() || yaml->toPlainText() != draft || editor->workflowPath() != path)
        return 40;
    window.findChild<QPushButton *>("workflowActivityButton")->click();
    auto *activityPanel = window.findChild<QDialog *>("workflowRunLogs");
    if (!activityPanel || !activityPanel->isVisible())
        return 36;
    auto *activity = activityPanel->findChild<ActivityWidget *>();
    auto *localRuns = activity->findChild<QTableWidget *>("localActivityRuns");
    if (!localRuns || localRuns->rowCount() < 1)
        return 37;
    activity->setWorkdir(temporary.filePath("other"));
    activity->refreshLocal();
    if (localRuns->rowCount() != 0)
        return 38;
    activity->setWorkdir(temporary.path());
    activity->refreshLocal();
    capture("-activity");
    activityPanel->resize(390, 680);
    auto *runLocation = activity->findChild<QComboBox *>("runLocation");
    auto *openLogs = activity->findChild<QPushButton *>("openActivityRunLogs");
    if (!runLocation || !openLogs || !waitUntil([&]() {
        return activityPanel->width() == 390 && localRuns->isColumnHidden(1);
    }))
        return 60;
    const auto fitsActivity = [activity](QWidget *widget) {
        return widget && widget->isVisible() && widget->height() >= dockpipe::ui::touchTarget
            && activity->rect().contains(QRect(widget->mapTo(activity, QPoint()), widget->size()));
    };
    localRuns->selectRow(0);
    if (!waitUntil([&]() { return fitsActivity(runLocation) && fitsActivity(openLogs) && openLogs->isEnabled(); }))
        return 61;
    openLogs->click();
    auto *logs = activity->findChild<LogViewerDialog *>();
    if (!logs || !waitUntil([&]() { return logs->isVisible() && logs->width() <= activityPanel->width(); }))
        return 62;
    logs->close();
    runLocation->setCurrentIndex(1);
    auto *refreshJobs = activity->findChild<QPushButton *>("refreshActivityJobs");
    auto *cancelJob = activity->findChild<QPushButton *>("cancelActivityJob");
    auto *downloadResult = activity->findChild<QPushButton *>("downloadActivityResult");
    if (!waitUntil([&]() {
        return fitsActivity(refreshJobs) && fitsActivity(cancelJob) && fitsActivity(downloadResult)
            && refreshJobs->y() < cancelJob->y();
    }))
        return 63;
    activityPanel->resize(1050, 700);
    if (!waitUntil([&]() { return refreshJobs->y() == cancelJob->y() && !localRuns->isColumnHidden(1); }))
        return 64;
    runLocation->setCurrentIndex(0);
    activityPanel->hide();
    const auto cancelDiscard = [&]() {
        QTimer::singleShot(0, &window, [&]() {
            if (auto *message = qobject_cast<QMessageBox *>(QApplication::activeModalWidget()))
                message->done(QMessageBox::Cancel);
        });
    };
    QTimer cancelOpen;
    QObject::connect(&cancelOpen, &QTimer::timeout, &window, [&]() {
        if (auto *message = qobject_cast<QMessageBox *>(QApplication::activeModalWidget()))
            message->done(QMessageBox::Cancel);
    });
    cancelOpen.start(10);
    bool openCompleted = false;
    bool openSucceeded = true;
    editor->openWorkflowAsync(path, [&](bool success) {
        openCompleted = true;
        openSucceeded = success;
    });
    if (!waitUntil([&]() { return openCompleted; }) || openSucceeded || yaml->toPlainText() != draft)
        return 15;
    cancelOpen.stop();
    cancelDiscard();
    if (editor->setWorkspace(temporary.filePath("other"), cli) || editor->workdir() != temporary.path())
        return 16;
    std::puts("Workspace picker, canvas run/output, responsive layout and cancelled draft switches passed.");
    return 0;
}
