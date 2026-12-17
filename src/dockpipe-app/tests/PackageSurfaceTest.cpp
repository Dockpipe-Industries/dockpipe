#include "PackageSurfacePage.h"
#include "PackageDisplayWidget.h"
#include "Context.h"
#include "SessionManager.h"
#include <QApplication>
#include <QAction>
#include <QComboBox>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QPlainTextEdit>
#include <QPointer>
#include <QPushButton>
#include <QSignalSpy>
#include <QTableWidget>
#include <QTemporaryDir>
#include <QTest>
#include <QTimer>
#include <cstdio>

namespace {
QJsonObject snapshot()
{
    return {{"schema", 1}, {"kind", "snapshot"}, {"resources", QJsonArray{QJsonObject{
        {"id", "resource-one"}, {"title", "Example resource"}, {"state", "ready"},
        {"details", QJsonObject{{"Health", "Available"}}}, {"actions", QJsonArray{"inspect"}}}}}};
}
ResolverMeta provider(const QString &name, const QString &workflow = "snapshot")
{
    ResolverMeta result;
    result.name = name;
    result.title = name;
    result.surface.id = "example.resources";
    result.surface.title = "Example Resources";
    result.surface.snapshot = workflow;
    result.surface.actions = {{"inspect", "Inspect", "resource", "inspect", {}},
        {"create", "Create", "surface", {}, "example-create"}};
    return result;
}
void emitEvent(const QJsonObject &event)
{
    const QByteArray line = "::dockpipe-surface::" + QJsonDocument(event).toJson(QJsonDocument::Compact) + '\n';
    std::fwrite(line.constData(), 1, size_t(line.size()), stdout);
    std::fflush(stdout);
}
}

class PackageSurfaceTest final : public QObject {
    Q_OBJECT
private slots:
    void reflowsResourceControlsWithoutChangingSelection();
    void clearsResourceSelectorWhenOwnershipChanges();
    void pendingResourceBelongsToItsProvider();
    void explicitSelectionSupersedesPendingResource();
    void workspaceChangeClearsOperationFeedback();
    void workflowBindingsDoNotRequireAVisiblePage();
    void navigationWaitsForPreviousWorkspaceSnapshot();
    void navigationSurvivesReturnDuringSnapshotStop();
    void retainsSnapshotOnMalformedOrExhaustedInput();
    void validatesNativeDisplayIdentityAndStaleAttachment();
    void validatesInstalledWidgetProtocol();
    void initialSelectionPrefersDisplayAndPreservesUserChoice();
    void launchRoutingRequiresExactOriginAndNeverSelectsBackgroundResources();
    void refreshesOnlyWhenActiveAndBindsResourceActions();
    void keepsNavigationWindowWhileSelectingAnotherDisplay();
    void readinessRefreshesOnlyThePendingDisplayOnce();
    void closeClearsOnlyTheMatchingPendingDisplay();
    void ordinaryPackageFocusReturnsToResourceSelector();
    void focusRequestsRequireTheCurrentDisplayLaunch();
    void failedSnapshotStartupDrainsQueuedRefresh();
    void interruptedPollRefreshesBeforeDashboardFocus();
    void navigationNeedsOneExplicitGestureAndFreshSnapshot();
    void navigationCancelsOnLeaveAndSnapshotFailure();
    void cancelsOneSnapshotAndRejectsOversizedLines();
    void coalescesInventoryRequestsUntilSnapshotFinishes();
    void publishesManagedInstanceStatesOnlyFromCompletedSnapshots();
    void stopsOnceWhenOutputFailureCancelsSynchronously();
};

void PackageSurfaceTest::reflowsResourceControlsWithoutChangingSelection()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    auto vm = provider("vm");
    vm.title = "QEMU virtual machine integration";
    page.setProviders({provider("local"), vm});
    auto *providers = page.findChild<QComboBox *>("surfaceProvider");
    auto *resources = page.findChild<QComboBox *>("surfaceResourceSelector");
    auto *refresh = page.findChild<QPushButton *>("surfaceRefresh");
    auto *cancel = page.findChild<QPushButton *>("surfaceCancel");
    QVERIFY(providers && resources && refresh && cancel);
    providers->setCurrentIndex(1);
    QSignalSpy changed(providers, &QComboBox::currentIndexChanged);
    page.resize(960, 600);
    page.show();
    QTRY_VERIFY(providers->geometry().right() < resources->x());

    page.resize(380, 600);
    QTRY_VERIFY(providers->geometry().bottom() < resources->y());
    QVERIFY(resources->geometry().bottom() < refresh->y());
    QVERIFY(refresh->geometry().right() < cancel->x());
    QVERIFY(cancel->width() >= cancel->sizeHint().width());
    QVERIFY(providers->width() >= providers->sizeHint().width());
    QVERIFY(page.rect().contains(cancel->geometry()));

    page.resize(960, 600);
    QTRY_VERIFY(resources->geometry().right() < refresh->x());
    QVERIFY(providers->geometry().right() < resources->x());
    QCOMPARE(providers->currentData().toString(), QString("vm"));
    QCOMPARE(changed.count(), 0);

    page.setProviders({provider("Chat")});
    page.resize(580, 600);
    QTRY_VERIFY(resources->geometry().right() < refresh->x());
    QVERIFY(providers->geometry().right() < resources->x());
}

void PackageSurfaceTest::initialSelectionPrefersDisplayAndPreservesUserChoice()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    auto installed = provider("widget");
    installed.surface.nativeDisplay = {1, "/installed/package", {{"linux", "/installed/package/display.so"}}};
    page.setProviders({installed});
    page.setActive(true);

    auto event = snapshot();
    const auto historical = event.value("resources").toArray().first().toObject();
    auto live = historical;
    live["id"] = "live-display";
    live["display"] = QJsonObject{{"kind", "package-native"}, {"options", QJsonObject{}}};
    event["resources"] = QJsonArray{historical, live};
    QString error;
    QVERIFY(page.applyEvent(event, error));
    auto *table = page.findChild<QTableWidget *>("surfaceResources");
    QCOMPARE(table->currentRow(), 1);

    table->selectRow(0);
    QVERIFY(page.applyEvent(event, error));
    QCOMPARE(table->currentRow(), 0);
}

void PackageSurfaceTest::validatesInstalledWidgetProtocol()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    auto installed = provider("widget");
    auto event = snapshot();
    auto row = event.value("resources").toArray().first().toObject();
    row["display"] = QJsonObject{{"kind", "package-native"}, {"options", QJsonObject{{"resource_id", "public-ref"}}}};
    event["resources"] = QJsonArray{row};
    page.setProviders({installed});
    QString error;
    QVERIFY(!page.applyEvent(event, error));
    installed.surface.nativeDisplay = {1, "/installed/package", {{"linux", "/installed/package/display.so"}}};
    page.setProviders({installed});
    QVector<PackageDisplayMeta> offered;
    connect(&page, &PackageSurfacePage::displaysChanged, &page, [&](const QVector<PackageDisplayMeta> &values) { offered = values; });
    QVERIFY(page.applyEvent(event, error));
    QCOMPARE(offered.size(), 1);
    QCOMPARE(offered.first().nativePackage.packageRoot, QString("/installed/package"));
    QCOMPARE(offered.first().leaseId, row.value("id").toString());
    QCOMPARE(offered.first().options.value("resource_id").toString(), QString("public-ref"));
    row["display"] = QJsonObject{{"kind", "package-native"}, {"options", QJsonObject{{"value", QString(4097, 'x')}}}};
    event["resources"] = QJsonArray{row};
    QVERIFY(!page.applyEvent(event, error));
    row["display"] = QJsonObject{{"kind", "package-native"}, {"options", QJsonObject{}}, {"library", "/override.so"}};
    event["resources"] = QJsonArray{row};
    QVERIFY(!page.applyEvent(event, error));
}

void PackageSurfaceTest::clearsResourceSelectorWhenOwnershipChanges()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    auto *selector = page.findChild<QComboBox *>("surfaceResourceSelector");
    QVERIFY(selector);
    const auto first = provider("first");
    page.setProviders({first});
    QString error;
    for (int change = 0; change < 3; ++change) {
        QVERIFY(page.applyEvent(snapshot(), error));
        page.selectResourceById("resource-one");
        QCOMPARE(selector->currentData().toString(), QString("resource-one"));
        QSignalSpy selections(selector, &QComboBox::currentIndexChanged);
        QSignalSpy inventory(&page, &PackageSurfacePage::resourceInventoryChanged);
        if (change == 0)
            page.setWorkspace("new-workspace", "dockpipe");
        else if (change == 1)
            page.setProviders({provider("second")});
        else
            page.setProviders({});
        QCOMPARE(selector->count(), 0);
        QCOMPARE(selector->currentIndex(), -1);
        QVERIFY(selector->currentText().isEmpty());
        QVERIFY(selections.isEmpty());
        QCOMPARE(inventory.size(), 1);
        QVERIFY(inventory.first().first().toJsonArray().isEmpty());
    }
}

void PackageSurfaceTest::pendingResourceBelongsToItsProvider()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    auto *providers = page.findChild<QComboBox *>("surfaceProvider");
    auto *resources = page.findChild<QComboBox *>("surfaceResourceSelector");
    QVERIFY(providers && resources);
    const auto first = provider("first");
    const auto second = provider("second");
    page.setProviders({first, second});
    QString error;
    page.selectResourceById("resource-one");
    page.setProviders({first, second});
    QVERIFY(page.applyEvent(snapshot(), error));
    QCOMPARE(resources->currentData().toString(), QString("resource-one"));

    page.selectResourceById("later");
    providers->setCurrentIndex(1);
    auto next = snapshot();
    auto item = next["resources"].toArray().first().toObject();
    item["id"] = "later";
    next["resources"] = QJsonArray{item};
    QVERIFY(page.applyEvent(next, error));
    QCOMPARE(resources->count(), 1);
    QCOMPARE(resources->currentIndex(), -1);

    page.selectResourceById("resource-one");
    page.setProviders({});
    page.setProviders({second});
    QVERIFY(page.applyEvent(snapshot(), error));
    QCOMPARE(resources->currentIndex(), -1);
}

void PackageSurfaceTest::explicitSelectionSupersedesPendingResource()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    auto *resources = page.findChild<QComboBox *>("surfaceResourceSelector");
    QVERIFY(resources);
    page.setProviders({provider("first")});
    QString error;
    QVERIFY(page.applyEvent(snapshot(), error));
    page.selectResourceById("later");
    resources->setCurrentIndex(0);
    QCOMPARE(resources->currentData().toString(), QString("resource-one"));
    auto next = snapshot();
    auto entries = next["resources"].toArray();
    auto item = entries.first().toObject();
    item["id"] = "later";
    entries.append(item);
    next["resources"] = entries;
    QVERIFY(page.applyEvent(next, error));
    QCOMPARE(resources->currentData().toString(), QString("resource-one"));
}

void PackageSurfaceTest::workspaceChangeClearsOperationFeedback()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir original;
    QTemporaryDir replacement;
    QVERIFY(original.isValid() && replacement.isValid());
    const QString binary = QCoreApplication::applicationFilePath();
    page.setWorkspace(original.path(), binary);
    page.setProviders({provider("first")});
    page.show();
    page.setActive(true);
    auto *inspect = page.findChild<QAction *>("surfaceAction-inspect");
    auto *output = page.findChild<QPlainTextEdit *>("surfaceOutput");
    auto *status = page.findChild<QLabel *>("surfaceStatus");
    auto *cancel = page.findChild<QPushButton *>("surfaceCancel");
    QVERIFY(inspect && output && status && cancel);
    QTRY_VERIFY_WITH_TIMEOUT(inspect->isEnabled() && !cancel->isEnabled(), 10000);
    inspect->trigger();
    QTRY_VERIFY_WITH_TIMEOUT(output->toPlainText().contains("workspace inspection"), 10000);
    QTRY_VERIFY_WITH_TIMEOUT(!cancel->isEnabled(), 10000);
    page.setActive(false);
    QString error;
    QVERIFY(page.applyEvent({{"schema", 1}, {"kind", "progress"}, {"phase", "inspect"},
                             {"message", "previous workspace"}}, error));
    page.setWorkspace(original.path(), binary);
    QVERIFY(output->toPlainText().contains("workspace inspection"));
    QVERIFY(status->text().contains("previous workspace"));

    page.setWorkspace(replacement.path(), binary);
    QVERIFY(output->toPlainText().isEmpty());
    QVERIFY(!status->text().contains("previous workspace"));
    QVERIFY(!inspect->isEnabled());
    QVERIFY(!cancel->isEnabled());
}

void PackageSurfaceTest::navigationSurvivesReturnDuringSnapshotStop()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir temporary;
    QVERIFY(temporary.isValid());
    page.setWorkspace(temporary.path(), QCoreApplication::applicationFilePath());
    auto installed = provider("example", "delayed");
    installed.surface.actions.prepend({"open-on-navigation.notes", "Open notes", "surface", {}, "example-notes"});
    page.setProviders({installed});
    QSignalSpy starts(&sessions, &SessionManager::sessionStarted);
    QSignalSpy launches(&page, &PackageSurfacePage::publicWorkflowRequested);
    page.show();
    page.setActive(true);
    QTRY_COMPARE_WITH_TIMEOUT(starts.size(), 1, 10000);
    page.openFromNavigation();
    page.setActive(false);
    page.setActive(true);
    page.openFromNavigation();
    QCOMPARE(launches.size(), 0);
    QTRY_COMPARE_WITH_TIMEOUT(launches.size(), 1, 10000);
    QCOMPARE(starts.size(), 2);
}

void PackageSurfaceTest::workflowBindingsDoNotRequireAVisiblePage()
{
    auto installed = provider("example");
    auto &action = installed.surface.actions.last();
    action.launchEnvironment[PackageDisplayWidget::platformName()] = {
        {"EXAMPLE_TOOL", {"missing-executable", {}}}
    };
    Context invocation = Context::createNew();
    invocation.workflow = action.workflowId;
    QString surface;
    QString error;
    QVERIFY(!PackageSurfacePage::prepareLaunchContext({installed}, invocation, surface, error));
    QVERIFY(!error.isEmpty());
    QVERIFY(surface.isEmpty());
    action.launchEnvironment.clear();
    QVERIFY(!PackageSurfacePage::prepareLaunchContext({installed, installed}, invocation, surface, error));
    QVERIFY(PackageSurfacePage::prepareLaunchContext({installed}, invocation, surface, error));
    QCOMPARE(surface, installed.surface.id);
    QVERIFY(PackageSurfacePage::prepareLaunchContext({}, invocation, surface, error));
    QVERIFY(surface.isEmpty());
}

void PackageSurfaceTest::navigationWaitsForPreviousWorkspaceSnapshot()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir first;
    QTemporaryDir second;
    QVERIFY(first.isValid() && second.isValid());
    const QString binary = QCoreApplication::applicationFilePath();
    page.setWorkspace(first.path(), binary);
    auto installed = provider("example", "delayed");
    installed.surface.actions.prepend({"open-on-navigation.notes", "Open notes", "surface", {}, "example-notes"});
    page.setProviders({installed});
    QSignalSpy starts(&sessions, &SessionManager::sessionStarted);
    QSignalSpy stops(&sessions, &SessionManager::sessionStopped);
    QSignalSpy launches(&page, &PackageSurfacePage::publicWorkflowRequested);
    page.show();
    page.setActive(true);
    auto *poll = page.findChild<QTimer *>("surfacePoll");
    QVERIFY(poll);
    poll->stop();
    QTRY_COMPARE_WITH_TIMEOUT(starts.size(), 1, 10000);
    QVERIFY(page.inventoryDiagnostic().value("snapshot_running").toBool());

    page.setWorkspace(second.path(), binary);
    page.setActive(true);
    poll->stop();
    page.openFromNavigation();
    page.openFromNavigation();
    QCOMPARE(launches.size(), 0);
    QTRY_COMPARE_WITH_TIMEOUT(launches.size(), 1, 3000);
    QCOMPARE(stops.size(), 2);
    QCOMPARE(starts.size(), 2);
    QCOMPARE(launches.size(), 1);
    QCOMPARE(launches.first().at(0).toString(), QString("example-notes"));
    QVERIFY(page.inventoryDiagnostic().value("state_fresh").toBool());

    page.refresh();
    QTRY_COMPARE_WITH_TIMEOUT(starts.size(), 3, 10000);
    page.setWorkspace(first.path(), binary);
    page.openFromNavigation();
    page.setActive(false);
    QTRY_COMPARE_WITH_TIMEOUT(stops.size(), 3, 10000);
    QCOMPARE(starts.size(), 3);
    QCOMPARE(launches.size(), 1);
}

void PackageSurfaceTest::retainsSnapshotOnMalformedOrExhaustedInput()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    page.setProviders({provider("first"), provider("second")});
    QCOMPARE(page.findChild<QComboBox *>("surfaceProvider")->count(), 2);
    QString error;
    QVERIFY(page.applyEvent(snapshot(), error));
    auto *table = page.findChild<QTableWidget *>("surfaceResources");
    QCOMPARE(table->rowCount(), 1);
    auto invalid = snapshot();
    auto records = invalid["resources"].toArray();
    records.append(records.first());
    invalid["resources"] = records;
    QVERIFY(!page.applyEvent(invalid, error));
    QCOMPARE(table->rowCount(), 1);
    records = {};
    for (int index = 0; index <= PackageSurfacePage::maximumResources; ++index)
        records.append(QJsonObject{});
    invalid["resources"] = records;
    QVERIFY(!page.applyEvent(invalid, error));
    QCOMPARE(table->rowCount(), 1);
    QVERIFY(!page.applyEvent({{"schema", 1}, {"kind", "progress"}, {"phase", "work"}, {"message", "progress"}, {"percent", 101}}, error));
    QVERIFY(page.applyEvent({{"schema", 1}, {"kind", "progress"}, {"phase", "work"}, {"message", "progress"}, {"percent", 50}}, error));
}

void PackageSurfaceTest::validatesNativeDisplayIdentityAndStaleAttachment()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    page.setProviders({provider("first")});
    auto event = snapshot();
    auto records = event["resources"].toArray();
    auto resource = records.first().toObject();
    const QJsonObject display{{"kind", "native-window"}, {"process_id", 42}, {"process_start_token", "boot:100"}};
    const auto withDisplay = [&](const QJsonValue &value) {
        auto changed = event;
        auto row = resource;
        row["display"] = value;
        row["dashboard_widget"] = true;
        changed["resources"] = QJsonArray{row};
        return changed;
    };
    QString error;
    for (const QJsonValue &invalid : {QJsonValue(), QJsonValue("window"), QJsonValue(QJsonObject{})})
        QVERIFY(!page.applyEvent(withDisplay(invalid), error));
    for (const QJsonValue &pid : {QJsonValue(0), QJsonValue(-1), QJsonValue(1.5), QJsonValue(2147483648.0), QJsonValue("42")}) {
        auto invalid = display;
        invalid["process_id"] = pid;
        QVERIFY(!page.applyEvent(withDisplay(invalid), error));
    }
    for (const QString &token : {QString(), QString(257, 'x'), QString("boot:100\n")}) {
        auto invalid = display;
        invalid["process_start_token"] = token;
        QVERIFY(!page.applyEvent(withDisplay(invalid), error));
    }
    QVERIFY(page.applyEvent(withDisplay(display), error));
    auto *table = page.findChild<QTableWidget *>("surfaceResources");
    table->selectRow(0);
    QVERIFY(!page.findChild<QPushButton *>("surfaceAttachDisplay"));
    QVERIFY(page.findChild<QWidget *>("surfaceNativeDisplay"));
    int changes = 0;
    QVector<PackageDisplayMeta> offered;
    connect(&page, &PackageSurfacePage::displaysChanged, &page, [&](const QVector<PackageDisplayMeta> &displays) {
        ++changes;
        offered = displays;
    });
    QVERIFY(page.applyEvent(withDisplay(display), error));
    QCOMPARE(offered.size(), 1);
    QCOMPARE(offered.first().processId, 42);
    QVERIFY(offered.first().dashboardWidget);
    QCOMPARE(offered.first().processStartToken, QString("boot:100"));
    page.show();
    page.setActive(true);
    QVERIFY(page.findChild<QWidget *>("surfaceNativeDisplay")->isVisible());
    page.setProviders({provider("first"), provider("second")});
    QVERIFY(page.applyEvent(withDisplay(display), error));
    QCOMPARE(offered.size(), 1);
    QVERIFY(!offered.first().dashboardWidget);
    page.setWorkspace("/changed-workspace", "unused");
    QVERIFY(offered.isEmpty());
    QVERIFY(changes >= 2);
}

void PackageSurfaceTest::launchRoutingRequiresExactOriginAndNeverSelectsBackgroundResources()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    page.setProviders({provider("first")});
    page.show();
    page.setActive(true);
    QString error;
    auto empty = snapshot();
    empty["resources"] = QJsonArray{};
    QVERIFY(page.applyEvent(empty, error));
    auto event = snapshot();
    auto row = event["resources"].toArray().first().toObject();
    row["display"] = QJsonObject{{"kind", "native-window"}, {"process_id", 42}, {"process_start_token", "boot:100"}};
    row["launch_id"] = "terminal-origin";
    event["resources"] = QJsonArray{row};
    QVERIFY(page.applyEvent(event, error));
    auto *table = page.findChild<QTableWidget *>("surfaceResources");
    QCOMPARE(table->currentRow(), -1);
    QVERIFY(!page.findChild<QWidget *>("surfaceNativeDisplay")->isVisible());
    QVERIFY(page.supportsWorkflow("example-create"));
    QVERIFY(!page.supportsWorkflow("unrelated-create"));
    page.expectLaunch("example-create", "launcher-origin");
    QVERIFY(page.applyEvent(event, error));
    QCOMPARE(table->currentRow(), -1);
    QSignalSpy resolved(&page, &PackageSurfacePage::launchResolved);
    row["launch_id"] = "launcher-origin";
    event["resources"] = QJsonArray{row};
    QVERIFY(page.applyEvent(event, error));
    QCOMPARE(table->currentRow(), 0);
    QCOMPARE(resolved.count(), 1);
    page.expectLaunch("example-create", "expired-launch");
    auto *deadline = page.findChild<QTimer *>("surfaceLaunchDeadline");
    QVERIFY(deadline->isActive());
    QVERIFY(QMetaObject::invokeMethod(deadline, "timeout"));
    QVERIFY(!deadline->isActive());
    row["launch_id"] = "expired-launch";
    event["resources"] = QJsonArray{row};
    QVERIFY(page.applyEvent(event, error));
    QCOMPARE(table->currentRow(), -1);
    row["launch_id"] = "unsafe launch id";
    event["resources"] = QJsonArray{row};
    QVERIFY(!page.applyEvent(event, error));
}

void PackageSurfaceTest::keepsNavigationWindowWhileSelectingAnotherDisplay()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    auto installed = provider("example");
    installed.surface.actions.prepend({"open-on-navigation.notes", "Open notes", "surface", {}, "example-notes"});
    page.setProviders({installed});
    auto event = snapshot();
    auto notes = event["resources"].toArray().first().toObject();
    notes["id"] = "notes";
    notes["display"] = QJsonObject{{"kind", "native-window"}, {"process_id", 42}, {"process_start_token", "boot:100"}};
    auto activity = notes;
    activity["id"] = "activity";
    activity["display"] = QJsonObject{{"kind", "native-window"}, {"process_id", 43}, {"process_start_token", "boot:101"}};
    event["resources"] = QJsonArray{notes, activity};
    QString error;
    QVERIFY(page.applyEvent(event, error));
    page.show();
    page.setActive(true);
    page.selectResourceById("notes");
    QPointer<QWidget> retained = page.findChild<QWidget *>("surfaceNavigationDisplay");
    QVERIFY(retained && retained->isVisible());
    auto *focus = page.findChild<QAction *>("focusPackageWindow");
    QVERIFY(focus && focus->isVisible());
    auto *selector = page.findChild<QComboBox *>("surfaceResourceSelector");
    auto *refresh = page.findChild<QAction *>("refreshPackageWindow");
    QVERIFY(page.findChild<QComboBox *>("surfaceProvider")->isHidden());
    QVERIFY(page.findChild<QPushButton *>("surfaceRefresh")->isHidden());
    QVERIFY(page.findChild<QPushButton *>("surfaceCancel")->isHidden());
    QVERIFY(refresh && refresh->isVisible());
    QVERIFY(selector && selector->isVisible());
    event["resources"] = QJsonArray{notes};
    QVERIFY(page.applyEvent(event, error));
    QVERIFY(selector->isHidden());
    QVERIFY(retained && retained->isVisible());
    event["resources"] = QJsonArray{notes, activity};
    QVERIFY(page.applyEvent(event, error));
    QVERIFY(selector->isVisible());
    QCOMPARE(focus->shortcut(), QKeySequence(Qt::Key_F6));
    QCOMPARE(focus->shortcutContext(), Qt::WidgetWithChildrenShortcut);
    page.selectResourceById("activity");
    QVERIFY(retained && retained->isHidden());
    QVERIFY(!focus->isVisible());
    QVERIFY(page.findChild<QWidget *>("surfaceNativeDisplay")->isVisible());
    QVERIFY(page.applyEvent(event, error));
    page.setActive(false);
    page.setActive(true);
    QVERIFY(!page.findChild<QWidget *>("surfaceNativeDisplay")->isVisible());
    QVERIFY(retained && retained->isVisible());
    page.selectResourceById("activity");

    notes["display"] = QJsonObject{{"kind", "native-window"}, {"process_id", 42}, {"process_start_token", "boot:102"}};
    event["resources"] = QJsonArray{notes, activity};
    QVERIFY(page.applyEvent(event, error));
    QVERIFY(retained.isNull());
    QVERIFY(!page.findChild<QWidget *>("surfaceNavigationDisplay"));
    page.selectResourceById("notes");
    retained = page.findChild<QWidget *>("surfaceNavigationDisplay");
    QVERIFY(retained);
    page.setWorkspace("/another-workspace", "unused");
    QVERIFY(retained.isNull());
}

void PackageSurfaceTest::closeClearsOnlyTheMatchingPendingDisplay()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    auto installed = provider("example");
    installed.surface.actions.prepend({"open-on-navigation.notes", "Open notes", "surface", {}, "example-notes"});
    page.setProviders({installed});
    QSignalSpy resolved(&page, &PackageSurfacePage::launchResolved);
    QSignalSpy requests(&page, &PackageSurfacePage::publicWorkflowRequested);

    page.expectLaunch("example-notes", "first", "session");
    const QString marker = "::dockpipe-display-closed::first\n";
    emit sessions.sessionOutput("other", marker);
    emit sessions.sessionOutput("session", "log " + marker);
    emit sessions.sessionOutput("session", "::dockpipe-display-closed::different\n");
    QCOMPARE(resolved.size(), 0);
    emit sessions.sessionOutput("session", marker);
    emit sessions.sessionOutput("session", marker);
    QCOMPARE(resolved.size(), 1);
    QCOMPARE(resolved.first().first().toString(), QString("first"));

    page.expectLaunch("example-notes", "second", "next");
    emit sessions.sessionOutput("session", marker);
    emit sessions.sessionOutput("session", "::dockpipe-display-closed::second\n");
    emit sessions.sessionOutput("next", marker);
    QCOMPARE(resolved.size(), 1);
    emit sessions.sessionOutput("next", "previous\n::dockpipe-display-closed::second\r\n");
    QCOMPARE(resolved.size(), 2);
    QCOMPARE(resolved.last().first().toString(), QString("second"));
    QCOMPARE(requests.size(), 0);
}

void PackageSurfaceTest::readinessRefreshesOnlyThePendingDisplayOnce()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    auto installed = provider("example");
    installed.surface.actions.prepend({"open-on-navigation.notes", "Open notes", "surface", {}, "example-notes"});
    page.setProviders({installed});
    page.show();
    page.expectLaunch("example-notes", "first", "session");
    QSignalSpy resolved(&page, &PackageSurfacePage::launchResolved);
    const auto requests = [&page]() {
        return page.inventoryDiagnostic()["transitions"].toArray().toVariantList().count("inventory-request");
    };
    const QString marker = "::dockpipe-display-ready::first\n";
    emit sessions.sessionOutput("session", marker);
    page.setActive(true);
    emit sessions.sessionOutput("other", marker);
    emit sessions.sessionOutput("session", "log " + marker);
    emit sessions.sessionOutput("session", "::dockpipe-display-ready::different\n");
    QCOMPARE(requests(), 0);
    emit sessions.sessionOutput("session", "previous\n" + marker);
    emit sessions.sessionOutput("session", marker);
    QCOMPARE(requests(), 1);
    QCOMPARE(resolved.size(), 0);

    page.cancelLaunch("first");
    page.expectLaunch("example-notes", "second", "other");
    emit sessions.sessionOutput("session", marker);
    QCOMPARE(requests(), 1);
    emit sessions.sessionOutput("other", "log ::dockpipe-display-ready::second\r\n");
    QCOMPARE(requests(), 1);
    emit sessions.sessionOutput("other", "::dockpipe-display-ready::second\r\n");
    QCOMPARE(requests(), 2);
    emit sessions.sessionOutput("other", "::dockpipe-display-ready::second\n");
    QCOMPARE(requests(), 2);
}

void PackageSurfaceTest::ordinaryPackageFocusReturnsToResourceSelector()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    page.setProviders({provider("first"), provider("second")});
    QString error;
    QVERIFY(page.applyEvent(snapshot(), error));
    page.show();
    page.setActive(true);
    auto *providers = page.findChild<QComboBox *>("surfaceProvider");
    auto *resources = page.findChild<QComboBox *>("surfaceResourceSelector");
    QVERIFY(providers && resources);
    providers->setFocus();
    QCOMPARE(page.focusWidget(), providers);
    page.focusNavigationDisplay();
    QCOMPARE(page.focusWidget(), resources);
}

void PackageSurfaceTest::failedSnapshotStartupDrainsQueuedRefresh()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir temporary;
    QVERIFY(temporary.isValid());
    page.setWorkspace(temporary.path(), temporary.filePath("missing-dockpipe"));
    page.setProviders({provider("example", "focus-inventory")});
    QSignalSpy failures(&sessions, &SessionManager::sessionFailed);
    page.refreshInventory();
    page.refreshInventory();
    QVERIFY(page.inventoryDiagnostic().value("pending_request").toBool());
    QTRY_COMPARE(failures.size(), 2);
    const auto state = page.inventoryDiagnostic();
    QVERIFY(!state.value("snapshot_busy").toBool());
    QVERIFY(!state.value("snapshot_running").toBool());
    QVERIFY(!state.value("pending_request").toBool());
    QVERIFY(!state.value("state_fresh").toBool());

    page.setWorkspace(temporary.path(), QCoreApplication::applicationFilePath());
    page.refreshInventory();
    QTRY_VERIFY(page.inventoryDiagnostic().value("state_fresh").toBool());
}

void PackageSurfaceTest::interruptedPollRefreshesBeforeDashboardFocus()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir temporary;
    QVERIFY(temporary.isValid());
    page.setWorkspace(temporary.path(), QCoreApplication::applicationFilePath());
    auto installed = provider("example", "focus-inventory");
    installed.surface.actions.prepend({"open-on-navigation.notes", "Open notes", "surface", {}, "example-notes"});
    page.setProviders({installed});
    page.show();
    page.setActive(true);
    QTRY_VERIFY_WITH_TIMEOUT(page.inventoryDiagnostic().value("state_fresh").toBool(), 10000);
    QTRY_VERIFY_WITH_TIMEOUT(!page.inventoryDiagnostic().value("snapshot_busy").toBool(), 10000);
    page.selectResourceById("notes");
    page.expectLaunch("example-create", "widget-launch", "session");
    page.refresh();
    auto *selector = page.findChild<QComboBox *>("surfaceResourceSelector");
    QVERIFY(selector);
    QTRY_COMPARE_WITH_TIMEOUT(selector->currentData().toString(), QString("recent"), 10000);
    QTRY_VERIFY_WITH_TIMEOUT(!page.inventoryDiagnostic().value("snapshot_busy").toBool(), 10000);

    QSignalSpy focus(&page, &PackageSurfacePage::navigationDisplayRequested);
    page.refresh();
    page.setActive(false);
    QVERIFY(!page.inventoryDiagnostic().value("state_fresh").toBool());
    const QString marker = "::dockpipe-focus::widget-launch\r\n";
    emit sessions.sessionOutput("session", marker);
    emit sessions.sessionOutput("session", marker);
    QCOMPARE(focus.size(), 0);
    QTRY_COMPARE_WITH_TIMEOUT(focus.size(), 1, 10000);
    QCOMPARE(focus.first().at(0).toString(), QString("recent"));
    QCOMPARE(focus.first().at(3).toString(), QString("notes"));

    page.setActive(true);
    page.setActive(false);
    emit sessions.sessionOutput("session", marker);
    emit sessions.sessionStopped("session", 0, QProcess::NormalExit);
    QTRY_VERIFY_WITH_TIMEOUT(!page.inventoryDiagnostic().value("snapshot_busy").toBool(), 10000);
    QVERIFY(page.inventoryDiagnostic().value("state_fresh").toBool());
    QCOMPARE(focus.size(), 1);
}

void PackageSurfaceTest::focusRequestsRequireTheCurrentDisplayLaunch()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    auto installed = provider("example");
    installed.surface.actions.prepend({"open-on-navigation.notes", "Open notes", "surface", {}, "example-notes"});
    page.setProviders({installed});
    auto event = snapshot();
    auto notes = event["resources"].toArray().first().toObject();
    notes["id"] = "notes";
    notes["display"] = QJsonObject{{"kind", "native-window"}, {"process_id", 42}, {"process_start_token", "boot:100"}};
    event["resources"] = QJsonArray{notes};
    QString error;
    QVERIFY(page.applyEvent(event, error));
    page.show();
    page.setActive(true);
    page.selectResourceById("notes");
    page.expectLaunch("example-create", "widget-launch", "session");
    auto widget = notes;
    widget["id"] = "recent";
    notes["launch_id"] = "widget-launch";
    widget["launch_id"] = "widget-launch";
    widget["display"] = QJsonObject{{"kind", "native-window"}, {"process_id", 43}, {"process_start_token", "boot:101"}};
    event["resources"] = QJsonArray{notes, widget};
    QVERIFY(page.applyEvent(event, error));
    page.setActive(false);
    QSignalSpy focus(&page, &PackageSurfacePage::navigationDisplayRequested);
    QSignalSpy launch(&page, &PackageSurfacePage::publicWorkflowRequested);
    const QString marker = "::dockpipe-focus::widget-launch\n";
    emit sessions.sessionOutput("other", marker);
    emit sessions.sessionOutput("session", "log " + marker);
    emit sessions.sessionOutput("session", "::dockpipe-focus::different\n");
    QCOMPARE(focus.size(), 0);
    emit sessions.sessionOutput("session", "previous\n" + marker);
    QCOMPARE(focus.size(), 1);
    QCOMPARE(focus.first().at(0).toString(), QString("recent"));
    QCOMPARE(focus.first().at(1).toLongLong(), 43);
    QCOMPARE(focus.first().at(2).toString(), QString("boot:101"));
    QCOMPARE(focus.first().at(3).toString(), QString("notes"));
    emit sessions.sessionStopped("session", 0, QProcess::NormalExit);
    emit sessions.sessionOutput("session", marker);
    QCOMPARE(focus.size(), 1);
    QCOMPARE(launch.size(), 0);
}

void PackageSurfaceTest::navigationNeedsOneExplicitGestureAndFreshSnapshot()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir temporary;
    page.setWorkspace(temporary.path(), QCoreApplication::applicationFilePath());
    auto installed = provider("example");
    installed.surface.actions.prepend({"open-on-navigation.notes", "Open notes", "surface", {}, "example-notes"});
    page.setProviders({installed});
    QSignalSpy launches(&page, &PackageSurfacePage::publicWorkflowRequested);
    page.show();
    page.setActive(true);
    auto *cancel = page.findChild<QPushButton *>("surfaceCancel");
    QTRY_VERIFY_WITH_TIMEOUT(!cancel->isEnabled(), 10000);
    QCOMPARE(launches.count(), 0);

    page.openFromNavigation();
    page.openFromNavigation();
    QTRY_COMPARE_WITH_TIMEOUT(launches.count(), 1, 10000);
    QCOMPARE(launches.first().at(0).toString(), QString("example-notes"));
    QCOMPARE(launches.first().at(2).toString(), QString("open-on-navigation.notes"));
    page.expectLaunch("example-notes", "expected");
    page.openFromNavigation();
    page.refresh();
    QTRY_VERIFY_WITH_TIMEOUT(!cancel->isEnabled(), 10000);
    QCOMPARE(launches.count(), 1);
}

void PackageSurfaceTest::navigationCancelsOnLeaveAndSnapshotFailure()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir temporary;
    page.setWorkspace(temporary.path(), QCoreApplication::applicationFilePath());
    auto installed = provider("example", "delayed");
    installed.surface.actions.prepend({"open-on-navigation.notes", "Open notes", "surface", {}, "example-notes"});
    page.setProviders({installed});
    QSignalSpy launches(&page, &PackageSurfacePage::publicWorkflowRequested);
    page.show();
    page.setActive(true);
    page.openFromNavigation();
    page.setActive(false);
    auto *cancel = page.findChild<QPushButton *>("surfaceCancel");
    QTRY_VERIFY_WITH_TIMEOUT(!cancel->isEnabled(), 10000);
    installed.surface.snapshot = "failed-instance-snapshot";
    page.setProviders({installed});
    page.setActive(true);
    page.openFromNavigation();
    QTRY_VERIFY_WITH_TIMEOUT(!cancel->isEnabled(), 10000);
    QCOMPARE(launches.count(), 0);

    page.setProviders({provider("ordinary")});
    page.openFromNavigation();
    QTRY_VERIFY_WITH_TIMEOUT(!cancel->isEnabled(), 10000);
    QCOMPARE(launches.count(), 0);
}

void PackageSurfaceTest::refreshesOnlyWhenActiveAndBindsResourceActions()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir temporary;
    page.setWorkspace(temporary.path(), QCoreApplication::applicationFilePath());
    page.setProviders({provider("first")});
    page.show();
    QSignalSpy starts(&sessions, &SessionManager::sessionStarted);
    QSignalSpy output(&sessions, &SessionManager::sessionOutput);
    QSignalSpy publicWorkflow(&page, &PackageSurfacePage::publicWorkflowRequested);
    page.refresh();
    QCOMPARE(starts.count(), 0);
    page.setActive(true);
    auto *table = page.findChild<QTableWidget *>("surfaceResources");
    QTRY_COMPARE_WITH_TIMEOUT(table->rowCount(), 1, 10000);
    auto *cancel = page.findChild<QPushButton *>("surfaceCancel");
    QTRY_VERIFY_WITH_TIMEOUT(!cancel->isEnabled(), 10000);
    table->selectRow(0);
    page.findChild<QAction *>("surfaceAction-create")->trigger();
    QCOMPARE(publicWorkflow.count(), 1);
    QCOMPARE(publicWorkflow.first()[0].toString(), QString("example-create"));
    page.findChild<QAction *>("surfaceAction-inspect")->trigger();
    QVERIFY(!page.canDisablePage());
    QTRY_VERIFY_WITH_TIMEOUT(output.count() >= 2, 10000);
    QTRY_VERIFY_WITH_TIMEOUT(!cancel->isEnabled(), 10000);
    QVERIFY(page.canDisablePage());
    bool bound = false;
    for (const auto &record : output)
        bound = bound || record[1].toString().contains("bound resource-one");
    QVERIFY(bound);
    page.setActive(false);
    QVERIFY(!page.findChild<QTimer *>("surfacePoll")->isActive());
}

void PackageSurfaceTest::coalescesInventoryRequestsUntilSnapshotFinishes()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir temporary;
    page.setWorkspace(temporary.path(), QCoreApplication::applicationFilePath());
    page.setProviders({provider("first", "delayed")});
    QSignalSpy starts(&sessions, &SessionManager::sessionStarted);
    QSignalSpy displays(&page, &PackageSurfacePage::displaysChanged);
    page.refreshInventory();
    QTRY_COMPARE_WITH_TIMEOUT(starts.count(), 1, 10000);
    page.refreshInventory();
    page.refreshInventory();
    QVERIFY(page.inventoryDiagnostic().value("pending_request").toBool());
    QTRY_COMPARE_WITH_TIMEOUT(starts.count(), 2, 10000);
    QTRY_VERIFY_WITH_TIMEOUT(!page.inventoryDiagnostic().value("snapshot_busy").toBool(), 10000);
    QCOMPARE(displays.count(), 2);
    QVERIFY(!page.inventoryDiagnostic().value("pending_request").toBool());
    QVERIFY(!page.findChild<QTimer *>("surfacePoll")->isActive());
    QTest::qWait(300);
    QCOMPARE(starts.count(), 2);

    page.refreshInventory();
    page.refreshInventory();
    QVERIFY(page.inventoryDiagnostic().value("pending_request").toBool());
    QTRY_COMPARE_WITH_TIMEOUT(starts.count(), 3, 10000);
    page.setWorkspace(QString(), QString());
    QTest::qWait(300);
    QCOMPARE(starts.count(), 3);
    QVERIFY(!page.inventoryDiagnostic().value("pending_request").toBool());
}

void PackageSurfaceTest::cancelsOneSnapshotAndRejectsOversizedLines()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir temporary;
    page.setWorkspace(temporary.path(), QCoreApplication::applicationFilePath());
    page.setProviders({provider("first", "wait")});
    page.show();
    QSignalSpy starts(&sessions, &SessionManager::sessionStarted);
    page.setActive(true);
    page.refresh();
    page.refresh();
    QTRY_COMPARE_WITH_TIMEOUT(starts.count(), 1, 10000);
    page.findChild<QPushButton *>("surfaceCancel")->click();
    QTRY_VERIFY_WITH_TIMEOUT(!page.findChild<QPushButton *>("surfaceCancel")->isEnabled(), 10000);
    QVERIFY(page.findChild<QLabel *>("surfaceStatus")->text().contains("cancelled"));
    page.setProviders({provider("first", "oversized")});
    QTRY_VERIFY_WITH_TIMEOUT(page.findChild<QLabel *>("surfaceStatus")->text().contains("capacity"), 10000);
    QTRY_VERIFY_WITH_TIMEOUT(!page.findChild<QPushButton *>("surfaceCancel")->isEnabled(), 10000);
}

void PackageSurfaceTest::publishesManagedInstanceStatesOnlyFromCompletedSnapshots()
{
    SessionManager sessions;
    PackageSurfacePage page(sessions);
    QTemporaryDir temporary;
    page.setWorkspace(temporary.path(), QCoreApplication::applicationFilePath());
    page.setProviders({provider("first", "instance-snapshot")});
    const QString instance(32, 'a');
    QHash<QString, QString> states;
    qint64 observedAt = 0;
    connect(&page, &PackageSurfacePage::instanceStatesObserved, this, [&](const auto &values, qint64 time) {
        states = values;
        observedAt = time;
    });
    page.refreshInventory();
    QTRY_COMPARE(states.value(instance), QStringLiteral("running"));
    QVERIFY(observedAt > 0);

    page.setProviders({provider("first", "ambiguous-instances")});
    QVERIFY(states.isEmpty());
    QCOMPARE(observedAt, 0);
    page.refreshInventory();
    QTRY_VERIFY(observedAt > 0);
    QVERIFY(states.contains(instance));
    QVERIFY(states.value(instance).isEmpty());

    page.setProviders({provider("first", "failed-instance-snapshot")});
    page.refreshInventory();
    QTRY_VERIFY(!page.inventoryDiagnostic().value("snapshot_busy").toBool());
    QCOMPARE(observedAt, 0);
    QVERIFY(states.isEmpty());
}

void PackageSurfaceTest::stopsOnceWhenOutputFailureCancelsSynchronously()
{
    SessionManager sessions;
    QTemporaryDir temporary;
    Context context = Context::createNew();
    context.workdir = temporary.path();
    context.workflowFile = "oversized-wait";
    context.dockpipeBinary = QCoreApplication::applicationFilePath();
    context.maximumOutputLineBytes = 1024;
    QSignalSpy failures(&sessions, &SessionManager::sessionFailed);
    QSignalSpy stopped(&sessions, &SessionManager::sessionStopped);
    connect(&sessions, &SessionManager::sessionFailed, &sessions,
            [&sessions](const QString &id, const QString &) { sessions.stop(id); });
    QVERIFY(sessions.launch(context, temporary.path()));
    QTRY_COMPARE_WITH_TIMEOUT(stopped.count(), 1, 10000);
    QCOMPARE(failures.count(), 1);
    QVERIFY(!sessions.isRunning(context.id));
    QCOMPARE(sessions.info(context.id).pid, 0);
    QCOMPARE(sessions.info(context.id).status, SessionStatus::Stopped);
    sessions.stop(context.id);
    QCOMPARE(stopped.count(), 1);
}

int main(int argc, char **argv)
{
    if (argc > 2 && QByteArray(argv[1]) == "--workflow-file") {
        const QByteArray workflow(argv[2]);
        if (workflow == "focus-inventory") {
            auto event = snapshot();
            auto notes = event["resources"].toArray().first().toObject();
            notes["id"] = "notes";
            notes["display"] = QJsonObject{{"kind", "native-window"}, {"process_id", 42}, {"process_start_token", "boot:100"}};
            auto widget = notes;
            widget["id"] = "recent";
            widget["launch_id"] = "widget-launch";
            widget["display"] = QJsonObject{{"kind", "native-window"}, {"process_id", 43}, {"process_start_token", "boot:101"}};
            event["resources"] = QJsonArray{notes, widget};
            emitEvent(event);
            return 0;
        }
        if (workflow == "delayed")
            QThread::msleep(200);
        if (workflow == "wait") {
            QThread::sleep(30);
            return 0;
        }
        if (workflow == "oversized-wait") {
            const QByteArray bytes(2048, 'x');
            std::fwrite(bytes.constData(), 1, size_t(bytes.size()), stdout);
            std::fputc('\n', stdout);
            std::fflush(stdout);
            QThread::sleep(30);
            return 0;
        }
        if (workflow == "oversized") {
            const QByteArray bytes(2 * PackageSurfacePage::maximumEventBytes, 'x');
            std::fwrite(bytes.constData(), 1, size_t(bytes.size()), stdout);
            std::fflush(stdout);
            return 0;
        }
        if (workflow == "instance-snapshot" || workflow == "ambiguous-instances" || workflow == "failed-instance-snapshot") {
            auto event = snapshot();
            auto resource = event.value("resources").toArray().first().toObject();
            resource["instance_id"] = QString(32, 'a');
            resource["state"] = "running";
            QJsonArray resources{resource};
            if (workflow == "ambiguous-instances") {
                resource["id"] = "resource-two";
                resource["state"] = "stopped";
                resources.append(resource);
            }
            event["resources"] = resources;
            emitEvent(event);
            return workflow == "failed-instance-snapshot" ? 2 : 0;
        }
        if (workflow == "inspect") {
            QString resource;
            for (int index = 1; index < argc; ++index) {
                const QString value = QString::fromLocal8Bit(argv[index]);
                if (value.startsWith("DOCKPIPE_SURFACE_RESOURCE_ID="))
                    resource = value.mid(QString("DOCKPIPE_SURFACE_RESOURCE_ID=").size());
            }
            std::puts("workspace inspection");
            emitEvent({{"schema", 1}, {"kind", "progress"}, {"phase", "inspect"}, {"message", "bound " + resource}});
        } else {
            emitEvent(snapshot());
        }
        return 0;
    }
    QTemporaryDir temporary;
    qputenv("XDG_CONFIG_HOME", temporary.path().toUtf8());
    QApplication app(argc, argv);
    PackageSurfaceTest tests;
    return QTest::qExec(&tests, argc, argv);
}

#include "PackageSurfaceTest.moc"
