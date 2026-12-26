#include "EnvironmentsPage.h"
#include "AccessMatrixDialog.h"
#include "AccessScopePicker.h"
#include "OperationFeedback.h"
#include <algorithm>
#include "ResourceCanvas.h"
#include "ResponsiveWidth.h"

#include <QApplication>
#include <QClipboard>
#include <QComboBox>
#include <QDateTime>
#include <QDesktopServices>
#include <QDialogButtonBox>
#include <QDir>
#include <QFile>
#include <QFileDialog>
#include <QFileInfo>
#include <QGraphicsItem>
#include <QGraphicsScene>
#include <QGraphicsView>
#include <QGroupBox>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QMenu>
#include <QProcess>
#include <QPointer>
#include <QPushButton>
#include <QScrollArea>
#include <QScrollBar>
#include <QSignalSpy>
#include <QTabBar>
#include <QTabWidget>
#include <QTemporaryDir>
#include <QTest>
#include <QThread>
#include <QTimer>
#include <QTreeWidget>
#include <QUrl>
#include <cstdio>

namespace {

const QString demoInstanceId(32, QLatin1Char('a'));
const QString demoContainerId(64, QLatin1Char('b'));

int policyReviewFixture(const QStringList &arguments)
{
    if (arguments.size() < 5 || arguments.at(3) != "--file")
        return 2;

    const QString digest(64, QLatin1Char('a'));
    if (arguments.size() == 7 && arguments.at(5) == "--approve" && arguments.at(6) == digest) {
        QFile approval(arguments.at(4) + ".applied");
        return approval.open(QIODevice::WriteOnly) && approval.write("confirmed") == 9 ? 0 : 3;
    }
    if (arguments.size() != 5)
        return 2;

    const auto output = QJsonDocument(QJsonObject{
        {"digest", digest}, {"previous", QJsonValue::Null},
        {"policy", QJsonObject{{"name", "network"}, {"access_groups", QJsonArray{"build"}}}},
    }).toJson(QJsonDocument::Compact);
    return std::fwrite(output.constData(), 1, output.size(), stdout) == size_t(output.size()) ? 0 : 3;
}

int definitionsFixture(const QStringList &arguments)
{
    if (arguments.size() < 4 || arguments.at(1) != "environment" || arguments.at(2) != "definitions"
        || arguments.at(3) != "--observe")
        return 2;

    const auto directory = QDir::current();
    if (directory.exists(QStringLiteral("delay-inventory")))
        QThread::msleep(450);
    if (directory.exists(QStringLiteral("fail-inventory")))
        return 3;

    QJsonArray entries{QJsonObject{
        {"scope", "personal"},
        {"path", directory.absoluteFilePath("demo-vm.yaml")},
        {"instance_id", demoInstanceId},
        {"definition", QJsonObject{{"schema", "dockpipe.environment/v1"}, {"name", "demo-vm"}, {"kind", "vm"},
            {"provision", QJsonObject{{"workflow", "linux-vm"}, {"package", "qemu"}}},
            {"storage", QJsonObject{{"profile", "private-cache"}}}}},
    }, QJsonObject{
        {"scope", "personal"},
        {"path", directory.absoluteFilePath("bad.yaml")},
        {"error", "invalid"},
    }, QJsonObject{
        {"scope", "personal"},
        {"path", directory.absoluteFilePath("dev-pod.yaml")},
        {"error", "invalid"},
        {"reason", "unsupported-kind"},
    }};
    if (directory.dirName() == "compose-observed") {
        const QJsonObject project{{"project", "demo"}, {"files", QJsonArray{"/srv/compose.yaml"}}};
        const QJsonObject database{{"service", "db"}, {"id", QString(64, 'c')}, {"state", "running"}};
        const QJsonObject service{{"service", "web"}, {"id", demoContainerId}, {"state", "running"}, {"health", "healthy"}};
        entries = {QJsonObject{
            {"scope", "personal"}, {"path", directory.absoluteFilePath("demo.yaml")},
            {"definition", QJsonObject{{"schema", "dockpipe.environment/v1"}, {"name", "Demo"},
                {"kind", "compose"}, {"compose", project}}},
            {"runtime", QJsonObject{{"schema", "dockpipe.environment.runtime/v1"},
                {"state", "running"}, {"services", QJsonArray{service, database}}}},
        }};
    }
    if (directory.dirName() == "duplicate") {
        auto duplicate = entries.first().toObject();
        duplicate["scope"] = "explicit";
        duplicate["path"] = directory.absoluteFilePath("other-vm.yaml");
        entries.append(duplicate);
    }
    if (directory.dirName() == "blue-green") {
        const QJsonArray members{
            QJsonObject{{"node", "blue"}, {"fingerprint", QString(64, 'a')}},
            QJsonObject{{"node", "green"}, {"fingerprint", QString(64, 'b')}},
        };
        entries = {QJsonObject{
            {"scope", "explicit"}, {"path", directory.absoluteFilePath("prod.yaml")},
            {"definition", QJsonObject{{"schema", "dockpipe.environment/v1"}, {"name", "prod"},
                {"kind", "blue-green"}, {"members", members}}},
        }};
    }
    if (directory.dirName() == "access-policy") {
        entries = {QJsonObject{
            {"scope", "explicit"}, {"path", directory.absoluteFilePath("fleet.yaml")},
            {"definition", QJsonObject{{"schema", "dockpipe.environment/v1"}, {"name", "fleet"},
                {"kind", "access-policy"}, {"access", QJsonArray{}}}},
        }};
    }
    if (directory.dirName() == "vm-observed" || directory.dirName() == "container-observed"
        || directory.dirName() == "container-running") {
        auto vm = entries.first().toObject();
        vm["runtime"] = QJsonObject{{"schema", "dockpipe.environment.runtime/v1"},
            {"instance_id", demoInstanceId}, {"state", "stopped"}};
        if (directory.dirName() != "vm-observed") {
            auto definition = vm.value("definition").toObject();
            definition["kind"] = QStringLiteral("container");
            definition.remove("storage");
            definition.remove("provision");
            definition["container"] = QJsonObject{{"image", "ubuntu:24.04"}, {"network", "none"}, {"security", "restricted"}};
            vm["definition"] = definition;
            if (directory.dirName() == "container-running") {
                vm["runtime"] = QJsonObject{{"schema", "dockpipe.environment.runtime/v1"},
                    {"instance_id", demoInstanceId}, {"state", "running"}, {"container_id", demoContainerId}};
            }
        } else {
            auto definition = vm.value("definition").toObject();
            definition.remove("storage");
            definition.remove("provision");
            definition["vm"] = QJsonObject{{"os", "ubuntu"}, {"cpus", 3}, {"memory_gib", 2}, {"disk_gib", 9}};
            vm["definition"] = definition;
        }
        entries[0] = vm;
    }
    for (qsizetype option = 4; option < arguments.size(); option += 2) {
        if (arguments.at(option) != "--file" || option + 1 >= arguments.size())
            return 2;

        entries.append(QJsonObject{{"scope", "explicit"}, {"path", arguments.at(option + 1)}, {"error", "missing"}});
    }
    const QJsonDocument result(QJsonObject{
        {"schema", "dockpipe.environment.definitions/v1"},
        {"definitions", entries},
    });
    const auto payload = result.toJson(QJsonDocument::Compact);
    std::fwrite(payload.constData(), 1, size_t(payload.size()), stdout);
    return 0;
}

}

class EnvironmentsPageTest final : public QObject {
    Q_OBJECT

private slots:
    void inventoryFeedbackFollowsTheCurrentWorkspace()
    {
        QTemporaryDir slow;
        QTemporaryDir replacement;
        QVERIFY(slow.isValid() && replacement.isValid());
        for (const QString &name : {QStringLiteral("delay-inventory"), QStringLiteral("fail-inventory")}) {
            QFile marker(QDir(slow.path()).filePath(name));
            QVERIFY(marker.open(QIODevice::WriteOnly));
        }

        EnvironmentsPage page;
        page.show();
        page.setWorkspace(slow.path());
        QSignalSpy problems(&page, &EnvironmentsPage::inventoryProblemChanged);
        page.setActive(true);

        using dockpipe::ui::OperationFeedback;
        auto *feedback = dynamic_cast<OperationFeedback *>(page.findChild<QWidget *>("environmentInventoryFeedback"));
        QVERIFY(feedback);
        QCOMPARE(feedback->outcome(), OperationFeedback::Outcome::Running);
        auto *progress = feedback->findChild<QProgressBar *>("operationProgress");
        QVERIFY(progress);
        QTRY_VERIFY(progress->isVisible());

        page.setWorkspace(replacement.path());
        QTRY_VERIFY(!feedback->isVisible());
        QTRY_COMPARE(problems.size(), 2);
        QCOMPARE(problems.first().at(0).toString(), slow.path());
        QVERIFY(problems.first().at(1).toString().isEmpty());
        QCOMPARE(problems.last().at(0).toString(), replacement.path());
        QVERIFY(problems.last().at(1).toString().isEmpty());

        page.setActive(false);
        page.setWorkspace(slow.path());
        problems.clear();
        page.setTerminalInventoryActive(true);
        QTRY_COMPARE(problems.size(), 1);
        QCOMPARE(problems.last().at(0).toString(), slow.path());
        QVERIFY(!problems.last().at(1).toString().isEmpty());
        QVERIFY(!feedback->isVisible());

        page.setTerminalInventoryActive(false);
        page.setActive(true);
        QTRY_COMPARE(feedback->outcome(), OperationFeedback::Outcome::Failed);
        QVERIFY(feedback->isVisible());
        page.setWorkspace(slow.path());
        QCOMPARE(problems.size(), 1);

        page.setWorkspace(replacement.path());
        QCOMPARE(problems.size(), 2);
        QCOMPARE(problems.last().at(0).toString(), slow.path());
        QVERIFY(problems.last().at(1).toString().isEmpty());
        QTRY_COMPARE(problems.size(), 3);
        QCOMPARE(problems.last().at(0).toString(), replacement.path());
        QVERIFY(problems.last().at(1).toString().isEmpty());
    }

    void listSearchRetainsSelectionAndFilterThroughRefresh()
    {
        EnvironmentsPage page;
        page.resize(980, 650);
        page.show();

        auto *views = page.findChild<QTabBar *>("environmentViewTabs");
        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        auto *search = page.findChild<QLineEdit *>("environmentInventorySearch");
        auto *count = page.findChild<QLabel *>("environmentInventoryCount");
        auto *empty = page.findChild<QLabel *>("environmentInventoryEmpty");
        QVERIFY(views && list && search && count && empty);
        views->setCurrentIndex(1);
        QVERIFY(empty->isVisible());

        const ResourceNode build{"build", "machine", "Build agent", {}, "Paired", 1};
        const ResourceNode test{"test", "machine", "Test agent", {}, "Paired", 1};
        page.setMachineInventory({build, test}, {});
        auto *selected = list->findItems("Build agent", Qt::MatchExactly).value(0);
        QVERIFY(selected);
        list->setCurrentItem(selected);

        search->setText("no matching name");
        QVERIFY(empty->isVisible());
        QVERIFY(empty->text().contains(QStringLiteral("search")));
        QVERIFY(count->text().contains(QStringLiteral("0")));

        page.resize(320, 480);
        page.setMachineInventory({test, build, {"build2", "machine", "Build backup", {}, "Paired", 1}}, {});
        QCOMPARE(search->text(), QStringLiteral("no matching name"));
        QVERIFY(empty->isVisible());
        QVERIFY(count->text().contains(QStringLiteral("3")));

        search->setText("BUILD");
        QVERIFY(list->isVisible());
        QVERIFY(!empty->isVisible());
        QVERIFY(list->findItems("Test agent", Qt::MatchExactly).value(0)->isHidden());
        QVERIFY(list->currentItem());
        QCOMPARE(list->currentItem()->text(0), QStringLiteral("Build agent"));
        views->setCurrentIndex(0);
        views->setCurrentIndex(1);
        QCOMPARE(search->text(), QStringLiteral("BUILD"));
        QCOMPARE(list->currentItem()->text(0), QStringLiteral("Build agent"));
    }

    void policyReviewRequiresExplicitApprovalAndRefreshesInventory()
    {
        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        EnvironmentDefinition definition;
        definition.path = QDir(workspace.path()).filePath("access.yaml");
        definition.scope = QStringLiteral("explicit");
        EnvironmentsPage page;
        page.show();
        QSignalSpy refreshed(&page, &EnvironmentsPage::machineRefreshRequested);
        const auto receipt = definition.path + ".applied";
        page.previewAccessPolicy(definition, [] { return true; });
        QTRY_VERIFY(page.findChild<QPushButton *>("applyReviewedAccessPolicy"));
        QVERIFY(!QFileInfo::exists(receipt));
        page.findChild<QPushButton *>("applyReviewedAccessPolicy")->click();
        QTRY_COMPARE(refreshed.count(), 1);
        QVERIFY(QFileInfo::exists(receipt));
    }

    void accessGroupsOpenFromCompactInventoryAndCanvas()
    {
        EnvironmentsPage page;
        page.resize(1100, 690);
        page.show();
        auto *canvas = page.findChild<ResourceCanvas *>();
        QVERIFY(canvas);

        ResourceNode member{"agent", "machine", "Build agent", {}, "Paired", 1};
        member.accessGroup = QStringLiteral("engineering");
        page.setMachineInventory({member, {"other", "machine", "Other computer", {}, "Paired", 1}}, {});
        const auto snapshot = canvas->snapshot().value("nodes").toArray();
        QCOMPARE(snapshot.size(), 2);
        QCOMPARE(snapshot.at(0).toObject().value("access_group").toString(), QStringLiteral("engineering"));
        QVERIFY(!snapshot.at(1).toObject().contains("access_group"));

        auto *view = canvas->findChild<QGraphicsView *>();
        QVERIFY(view && view->scene());
        for (auto *item : view->scene()->items()) {
            if (item->data(0).toString() != "engineering")
                continue;

            QVERIFY(item->isVisible());
            view->centerOn(item);
            const auto header = item->boundingRect().topLeft() + QPointF(40, 18);
            const auto click = view->mapFromScene(item->mapToScene(header));
            QVERIFY(view->viewport()->rect().contains(click));
            QTest::mouseClick(view->viewport(), Qt::LeftButton, Qt::NoModifier, click);
            auto *details = page.findChild<QLabel *>("environmentCanvasDefinition");
            QVERIFY(details && details->text().contains("Build agent"));
            QVERIFY(!details->text().contains("Other computer"));

            page.resize(390, 500);
            auto *views = page.findChild<QTabBar *>("environmentViewTabs");
            auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
            QVERIFY(views && list);
            views->setCurrentIndex(1);
            QTRY_VERIFY(list->currentItem());
            QCOMPARE(list->currentItem()->text(0), QStringLiteral("engineering"));
            list->setCurrentItem(list->topLevelItem(0));
            auto *group = list->findItems(QStringLiteral("engineering"), Qt::MatchExactly).value(0);
            QVERIFY(group);
            QCOMPARE(group->text(3), tr("Access group"));
            list->setCurrentItem(group);
            list->itemActivated(group, 0);
            auto *listDetails = page.findChild<QLabel *>("environmentListDefinition");
            QVERIFY(listDetails && listDetails->isVisible());
            QCOMPARE(listDetails->text(), details->text());
            return;
        }
        QFAIL("The canvas did not render the access-group boundary.");
    }

    void networkMenuShowsCurrentContextAndKeepsCreationAdvanced()
    {
        EnvironmentsPage page;
        page.resize(390, 680);
        page.show();
        auto *network = page.findChild<QPushButton *>("environmentsNetwork");
        QVERIFY(network && network->menu());
        QVERIFY(network->height() >= dockpipe::ui::touchTarget);
        auto *connectNetwork = network->findChild<QAction *>("connectNetwork");
        auto *createNetwork = network->findChild<QAction *>("createNetwork");
        auto *allowEnrollment = network->findChild<QAction *>("allowNetworkEnrollment");
        auto *signIn = network->findChild<QAction *>("signInToNetwork");
        auto *backup = network->findChild<QAction *>("backupNetworkBroker");
        QVERIFY(connectNetwork && createNetwork && allowEnrollment && signIn && backup);
        QVERIFY(!signIn->isVisible());
        QVERIFY(!backup->isVisible());
        QVERIFY(network->menu()->actions().contains(connectNetwork));
        QVERIFY(!network->menu()->actions().contains(createNetwork));
        QVERIFY(!allowEnrollment->isEnabled());

        page.setNetworkContext({}, QStringLiteral("https://joined.example"), true,
                               QStringLiteral("https://accounts.example"));
        QVERIFY(network->text().contains("accounts.example"));
        QVERIFY(network->menu()->actions().at(1)->text().contains("joined.example"));
        QSignalSpy signingIn(&page, &EnvironmentsPage::networkSignInRequested);
        page.setNetworkSignIn(EnvironmentsPage::NetworkSignIn::Ready);
        QVERIFY(signIn->isVisible() && signIn->isEnabled());
        signIn->trigger();
        QCOMPARE(signingIn.count(), 1);
        page.setNetworkSignIn(EnvironmentsPage::NetworkSignIn::Busy);
        QVERIFY(!signIn->isEnabled());
        page.setNetworkSignIn(EnvironmentsPage::NetworkSignIn::SignedIn, QStringLiteral("QA & support"));
        QVERIFY(!signIn->isEnabled());
        QVERIFY(signIn->text().contains("QA && support"));

        page.setNetworkContext(QStringLiteral("https://office.example"), QStringLiteral("https://work.example"),
                               true, {}, true);
        QCOMPARE(network->toolTip(), QStringLiteral("Current network: https://office.example"));
        QVERIFY(network->text().contains("office.example"));
        QVERIFY(network->menu()->actions().at(1)->text().contains("work.example"));
        QVERIFY(allowEnrollment->isEnabled());
        QVERIFY(backup->isVisible());
        QSignalSpy backingUp(&page, &EnvironmentsPage::brokerBackupRequested);
        backup->trigger();
        QCOMPARE(backingUp.count(), 1);

        page.setNetworkContext({}, QStringLiteral("https://joined.example"), true);
        QVERIFY(network->text().contains("joined.example"));
        QVERIFY(!network->menu()->actions().at(1)->isVisible());
        QVERIFY(!allowEnrollment->isEnabled());
        QVERIFY(!backup->isVisible());

        QSignalSpy joining(&page, &EnvironmentsPage::connectNetworkRequested);
        QSignalSpy creating(&page, &EnvironmentsPage::createNetworkRequested);
        connectNetwork->trigger();
        createNetwork->trigger();
        QCOMPARE(joining.count(), 1);
        QCOMPARE(creating.count(), 1);
    }

    void virtualMachineFormCanOpenAnotherComputersDesktop()
    {
        EnvironmentsPage page;
        page.show();
        auto *add = page.findChild<QPushButton *>("primaryButton");
        QVERIFY(add);
        QSignalSpy openDesktop(&page, &EnvironmentsPage::remoteVmHostDesktopRequested);
        QSignalSpy apply(&page, &EnvironmentsPage::applyRequested);

        QTimer::singleShot(0, &page, [&page] {
            auto *picker = qobject_cast<QDialog *>(QApplication::activeModalWidget());
            if (!picker)
                return;
            for (auto *tile : picker->findChildren<QPushButton *>("environmentTypeTile")) {
                if (tile->property("environmentKind").toString() != QStringLiteral("vm"))
                    continue;
                QTimer::singleShot(0, &page, [] {
                    auto *form = qobject_cast<QDialog *>(QApplication::activeModalWidget());
                    if (!form)
                        return;
                    if (auto *remoteDesktop = form->findChild<QPushButton *>("environmentRemoteVmHostDesktop"))
                        remoteDesktop->click();
                    else
                        form->reject();
                });
                tile->click();
                return;
            }
            picker->reject();
        });
        add->click();
        QTRY_COMPARE(openDesktop.count(), 1);
        QCOMPARE(apply.count(), 0);
    }

    void compactInventoryAndDetailsStayReachable()
    {
        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        EnvironmentsPage page;
        page.resize(390, 680);
        page.setWorkspace(workspace.path());
        page.setActive(true);
        page.show();

        auto *views = page.findChild<QTabBar *>("environmentViewTabs");
        auto *panes = page.findChild<QTabBar *>("environmentListPanes");
        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        auto *inspector = page.findChild<QWidget *>("environmentInspector");
        auto *canvas = page.findChild<ResourceCanvas *>();
        QVERIFY(canvas);
        auto *canvasDetails = canvas->findChild<QPushButton *>("environmentsDetailsButton");
        auto *add = page.findChild<QPushButton *>("primaryButton");
        auto *groups = page.findChild<QPushButton *>("environmentBlueGreenTargets");
        QPushButton *more = nullptr;
        for (auto *button : page.findChildren<QPushButton *>()) {
            if (button->accessibleName() == QStringLiteral("More environment actions")) {
                more = button;
                break;
            }
        }
        QVERIFY(views && panes && list && inspector && canvasDetails && add && groups && more);
        QTRY_VERIFY(list->topLevelItemCount() > 0);
        QCOMPARE(page.width(), 390);

        const auto fitsPage = [&page](QWidget *widget) {
            QVERIFY(widget->isVisible());
            const auto bounds = [&page, widget] { return QRect(widget->mapTo(&page, QPoint()), widget->size()); };
            const auto diagnostic = [&page, widget, &bounds] {
                const auto geometry = bounds();
                return QStringLiteral("%1 at %2,%3 (%4×%5) exceeds Environments width %6 and height %7")
                    .arg(widget->objectName()).arg(geometry.x()).arg(geometry.y()).arg(geometry.width())
                    .arg(geometry.height()).arg(page.width()).arg(page.height());
            };
            QTRY_VERIFY2(page.rect().contains(bounds()), qPrintable(diagnostic()));
        };
        for (auto *action : {add, more, canvasDetails}) {
            fitsPage(action);
            QVERIFY(action->height() >= dockpipe::ui::touchTarget);
        }
        QVERIFY(!groups->isVisible());
        auto *actions = more->menu();
        QVERIFY(actions);
        QAction *blueGreen = nullptr;
        QAction *refresh = nullptr;
        for (auto *action : actions->actions()) {
            if (action->text() == groups->text())
                blueGreen = action;
            if (action->text() == QStringLiteral("Refresh"))
                refresh = action;
        }
        QVERIFY(blueGreen && refresh);
        QSignalSpy openingTargets(&page, &EnvironmentsPage::blueGreenTargetsRequested);
        QSignalSpy refreshing(&page, &EnvironmentsPage::runtimeInventoryRequested);
        actions->popup(more->mapToGlobal(more->rect().bottomLeft()));
        QTRY_VERIFY(actions->isVisible());
        QTest::mouseClick(actions, Qt::LeftButton, Qt::NoModifier, actions->actionGeometry(blueGreen).center());
        QCOMPARE(openingTargets.count(), 1);
        actions->popup(more->mapToGlobal(more->rect().bottomLeft()));
        QTRY_VERIFY(actions->isVisible());
        QTest::mouseClick(actions, Qt::LeftButton, Qt::NoModifier, actions->actionGeometry(refresh).center());
        QCOMPARE(refreshing.count(), 1);

        canvasDetails->click();
        auto *canvasInspector = canvas->findChild<QWidget *>("environmentsDetailsPanel");
        QVERIFY(canvasInspector);
        fitsPage(canvasInspector);

        QTest::mouseClick(views, Qt::LeftButton, Qt::NoModifier, views->tabRect(1).center());
        QVERIFY(panes->isVisible());
        fitsPage(list);
        QVERIFY(list->isColumnHidden(1) && list->isColumnHidden(2));
        QCOMPARE(list->horizontalScrollBar()->maximum(), 0);
        auto *selected = list->topLevelItem(0);
        const QRect row = list->visualItemRect(selected);
        QVERIFY(row.height() >= dockpipe::ui::touchTarget);
        QTest::mouseClick(list->viewport(), Qt::LeftButton, Qt::NoModifier, row.center());
        QTest::mouseClick(panes, Qt::LeftButton, Qt::NoModifier, panes->tabRect(1).center());
        QVERIFY(!list->isVisible());
        QVERIFY(inspector->isVisible());
        auto *definition = inspector->findChild<QLabel *>("environmentListDefinition");
        QVERIFY(definition && definition->text().contains("demo-vm.yaml"));
        auto *apply = inspector->findChild<QPushButton *>("applyEnvironmentDefinition");
        QVERIFY(apply);
        fitsPage(apply);
        QVERIFY(apply->height() >= dockpipe::ui::touchTarget);

        page.resize(1100, 680);
        QTRY_VERIFY(list->isVisible() && inspector->isVisible());
        fitsPage(groups);
        QVERIFY(!more->isVisible());
        QVERIFY(!panes->isVisible());
        QVERIFY(!list->isColumnHidden(1) && !list->isColumnHidden(2));
        QCOMPARE(list->currentItem(), selected);
        QVERIFY(inspector->mapTo(&page, QPoint()).x() > list->mapTo(&page, QPoint()).x());
    }

    void compactEnvironmentPickerAndAccessRuleReflow()
    {
        EnvironmentsPage page;
        page.resize(390, 680);
        page.show();
        auto *add = page.findChild<QPushButton *>("primaryButton");
        QVERIFY(add);
        add->click();
        auto *picker = page.findChild<QDialog *>("environmentTypePicker");
        QVERIFY(picker);
        QTRY_VERIFY(picker->isVisible());
        const auto compactTiles = picker->findChildren<QPushButton *>("environmentTypeTile");
        QCOMPARE(compactTiles.size(), 3);
        QVERIFY(picker->width() <= page.width());
        QCOMPARE(compactTiles.at(0)->x(), compactTiles.at(1)->x());
        QVERIFY(compactTiles.at(1)->y() >= compactTiles.at(0)->geometry().bottom());
        picker->reject();
        QTRY_VERIFY(!page.findChild<QDialog *>("environmentTypePicker"));

        page.resize(1100, 680);
        add->click();
        picker = page.findChild<QDialog *>("environmentTypePicker");
        QVERIFY(picker);
        QTRY_VERIFY(picker->isVisible());
        const auto wideTiles = picker->findChildren<QPushButton *>("environmentTypeTile");
        QCOMPARE(wideTiles.size(), 3);
        QVERIFY(wideTiles.at(0)->x() != wideTiles.at(1)->x());
        QCOMPARE(wideTiles.at(0)->y(), wideTiles.at(1)->y());
        picker->reject();
        QTRY_VERIFY(!page.findChild<QDialog *>("environmentTypePicker"));
        page.resize(390, 680);

        AccessMatrixDialog matrix({}, {}, &page);
        matrix.openFor(add, nullptr, dockpipe::ui::ContentDialog::Lifetime::Reusable);
        QVERIFY(matrix.width() <= page.width());
        auto *addRule = matrix.findChild<QPushButton *>("accessMatrixAddRule");
        QVERIFY(addRule && addRule->height() >= dockpipe::ui::touchTarget);
        addRule->setFocus();
        addRule->click();

        QPointer<QDialog> rule = matrix.findChild<QDialog *>("accessRuleDialog");
        QVERIFY(rule && rule->isVisible());
        auto *category = rule->findChild<QComboBox *>("accessRuleCategory");
        auto *tabs = rule->findChild<QTabWidget *>();
        auto *source = rule->findChild<QLineEdit *>("accessRuleSource");
        auto *body = rule->findChild<QScrollArea *>("dialogContentScroll");
        auto *actions = rule->findChild<QDialogButtonBox *>();
        QVERIFY(category && category->isVisible() && tabs && source && body && actions);
        QVERIFY(!body->isAncestorOf(actions));
        QVERIFY(rule->width() <= matrix.width());
        source->setText("workstation");
        category->setCurrentIndex(3);
        page.resize(1100, 680);
        matrix.resize(780, 490);
        rule->resize(700, 550);
        QTRY_VERIFY(!category->isVisible() && tabs->tabBar()->isVisible());
        QCOMPARE(tabs->currentIndex(), 3);
        QCOMPARE(source->text(), QStringLiteral("workstation"));
        rule->reject();
        QTRY_VERIFY(rule.isNull());
        QVERIFY(matrix.rules().isEmpty());

        matrix.activateWindow();
        QTRY_COMPARE(QApplication::activeWindow(), static_cast<QWidget *>(&matrix));
        addRule->setFocus();
        QTRY_VERIFY(addRule->hasFocus());
        addRule->click();
        rule = matrix.findChild<QDialog *>("accessRuleDialog");
        QVERIFY(rule && rule->isVisible());
        auto *cancel = matrix.findChild<QDialogButtonBox *>("accessMatrixButtons")->button(QDialogButtonBox::Cancel);
        // Track the remembered focus separately because the offscreen platform
        // does not always reactivate the parent window after modal dismissal.
        cancel->setFocus();
        QCOMPARE(matrix.focusWidget(), static_cast<QWidget *>(cancel));
        rule->reject();
        QTRY_VERIFY(rule.isNull());
        QTRY_COMPARE(matrix.focusWidget(), static_cast<QWidget *>(addRule));
        matrix.activateWindow();
        QTRY_VERIFY(addRule->hasFocus());
    }

    void nestedAccessFormsChangeOnlyAcceptedValidDrafts()
    {
        QWidget owner;
        owner.resize(390, 400);
        owner.show();
        const QJsonObject machine{{"node", "builder"}, {"fingerprint", QString(64, 'a')}};
        AccessMatrixDialog matrix({}, {machine}, &owner);
        matrix.openFor(nullptr, nullptr, dockpipe::ui::ContentDialog::Lifetime::Reusable);
        auto *tabs = matrix.findChild<QTabWidget *>("accessPolicyTabs");
        auto *matrixActions = matrix.findChild<QDialogButtonBox *>("accessMatrixButtons");
        auto *matrixScroll = matrix.findChild<QScrollArea *>("dialogContentScroll");
        QVERIFY(tabs && matrixActions && matrixScroll && !matrixScroll->isAncestorOf(matrixActions));
        QSignalSpy saves(&matrix, &AccessMatrixDialog::saveRequested);
        const auto initial = matrix.draft();

        tabs->setCurrentIndex(1);
        auto *addGroup = matrix.findChild<QPushButton *>("accessGroupAdd");
        QVERIFY(addGroup && addGroup->isEnabled());
        addGroup->click();
        QPointer<QDialog> group = matrix.findChild<QDialog *>("accessGroupDialog");
        QVERIFY(group && group->isVisible());
        auto *name = group->findChild<QLineEdit *>("accessGroupName");
        auto *members = group->findChild<QTreeWidget *>("accessGroupMembers");
        auto *buttons = group->findChild<QDialogButtonBox *>();
        QVERIFY(name && members && members->topLevelItemCount() == 1 && buttons);
        auto *scroll = group->findChild<QScrollArea *>("dialogContentScroll");
        QVERIFY(scroll && !scroll->isAncestorOf(buttons));
        QVERIFY(group->rect().contains(buttons->geometry()));
        name->setText("builders");
        buttons->button(QDialogButtonBox::Ok)->click();
        QVERIFY(group->isVisible());
        QCOMPARE(matrix.draft(), initial);
        members->topLevelItem(0)->setCheckState(0, Qt::Checked);
        buttons->button(QDialogButtonBox::Ok)->click();
        QTRY_VERIFY(group.isNull());
        const QJsonObject builders{{"name", "builders"}, {"members", QJsonArray{machine}}};
        QCOMPARE(matrix.draft().value("access_groups").toArray(), QJsonArray{builders});

        tabs->setCurrentIndex(2);
        auto *addLink = matrix.findChild<QPushButton *>("accessGroupAddLink");
        QVERIFY(addLink && addLink->isEnabled());
        addLink->click();
        QPointer<QDialog> link = matrix.findChild<QDialog *>("accessGroupLinkDialog");
        QVERIFY(link && link->isVisible());
        auto *from = link->findChild<QComboBox *>("accessGroupLinkFrom");
        auto *to = link->findChild<QComboBox *>("accessGroupLinkTo");
        buttons = link->findChild<QDialogButtonBox *>();
        QVERIFY(from && to && buttons);
        to->setCurrentIndex(from->currentIndex());
        buttons->button(QDialogButtonBox::Ok)->click();
        QVERIFY(link->isVisible());
        QVERIFY(matrix.draft().value("access_group_links").toArray().isEmpty());
        to->setCurrentIndex(to->findData(QStringLiteral("builders")));
        buttons->button(QDialogButtonBox::Cancel)->click();
        QTRY_VERIFY(link.isNull());
        QVERIFY(matrix.draft().value("access_group_links").toArray().isEmpty());

        addLink->click();
        link = matrix.findChild<QDialog *>("accessGroupLinkDialog");
        QVERIFY(link && link->isVisible());
        buttons = link->findChild<QDialogButtonBox *>();
        QVERIFY(buttons);
        buttons->button(QDialogButtonBox::Ok)->click();
        QTRY_VERIFY(link.isNull());
        const QJsonObject direction{{"from", "ungrouped"}, {"to", "builders"}};
        QCOMPARE(matrix.draft().value("access_group_links").toArray(), QJsonArray{direction});
        QVERIFY(saves.isEmpty());
    }

    void compactContainerFormKeepsActionsOutsideItsScrollRegion()
    {
        EnvironmentsPage page;
        page.resize(390, 380);
        page.show();
        auto *add = page.findChild<QPushButton *>("primaryButton");
        QVERIFY(add);
        page.activateWindow();
        QTRY_COMPARE(QApplication::activeWindow(), static_cast<QWidget *>(&page));
        add->setFocus();
        QTRY_VERIFY(add->hasFocus());
        add->click();

        auto *picker = page.findChild<QDialog *>("environmentTypePicker");
        QVERIFY(picker);
        const auto tiles = picker->findChildren<QPushButton *>("environmentTypeTile");
        const auto container = std::find_if(tiles.cbegin(), tiles.cend(), [](const auto *tile) {
            return tile->property("environmentKind").toString() == QStringLiteral("container");
        });
        QVERIFY(container != tiles.cend());
        (*container)->click();

        auto *form = page.findChild<QDialog *>("environmentContainerForm");
        QVERIFY(form);
        QTRY_VERIFY(form->isVisible());
        auto *scroll = form->findChild<QScrollArea *>("dialogContentScroll");
        auto *actions = form->findChild<QDialogButtonBox *>();
        auto *tabs = form->findChild<QTabWidget *>();
        QVERIFY(scroll && actions && tabs);
        QCOMPARE(form->findChildren<QScrollArea *>().size(), 1);
        QVERIFY(!scroll->isAncestorOf(actions));
        tabs->setCurrentIndex(1);
        QTRY_VERIFY(scroll->verticalScrollBar()->maximum() > 0);
        QVERIFY(form->rect().contains(actions->geometry()));

        auto *viewTabs = page.findChild<QTabBar *>("environmentViewTabs");
        QVERIFY(viewTabs && viewTabs->isVisible());
        viewTabs->setFocus();
        QCOMPARE(page.focusWidget(), static_cast<QWidget *>(viewTabs));

        QTest::keyClick(form, Qt::Key_Escape);
        QTRY_VERIFY(!page.findChild<QDialog *>("environmentContainerForm"));
        // Offscreen dismissal can leave the owner inactive. Verify its remembered
        // focus before reactivating the window to check keyboard focus.
        QTRY_COMPARE(page.focusWidget(), static_cast<QWidget *>(add));
        page.activateWindow();
        QTRY_VERIFY(add->hasFocus());
    }

    void hostsAndExistingVmsShareTheInventory()
    {
        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        EnvironmentsPage page;
        page.setWorkspace(workspace.path());
        page.setActive(true);
        page.setVirtualMachineControls(new QWidget);
        page.setMachineInventory({
            {"@local", "computer", "This computer", {}, {}, 0},
            {"remote-host", "machine", "Remote host", {}, "Paired", 1},
        }, {{"@local", "remote-host", "Paired"}});
        page.setVirtualMachineInventory({
            QJsonObject{{"id", "1234abcd"}, {"title", "Existing VM"}, {"state", "running"}},
            QJsonObject{{"id", "2345abcd"}, {"title", "Saved VM duplicate"},
                {"state", "running"}, {"instance_id", demoInstanceId}},
        });

        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        auto *canvas = page.findChild<ResourceCanvas *>();
        QVERIFY(list && canvas);
        QTRY_COMPARE(list->topLevelItemCount(), 5);
        QCOMPARE(canvas->snapshot().value("nodes").toArray().size(), 5);
        QCOMPARE(canvas->snapshot().value("edges").toArray().size(), 2);
        QVERIFY(canvas->focusResource("vm:1234abcd"));
        QCOMPARE(list->currentItem()->text(0), QString("Existing VM"));
        auto *controls = page.findChild<QPushButton *>("environmentResourceControls");
        QVERIFY(controls);
        QCOMPARE(controls->text(), QString("Open VM console"));
        QString requested;
        connect(&page, &EnvironmentsPage::resourceControlsRequested, this,
            [&](const QString &kind, const QString &id, const QString &) { requested = kind + ":" + id; });
        controls->click();
        QCOMPARE(requested, QString("vm:1234abcd"));
    }

    void composeObservationIsShared()
    {
        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        QDir directory(workspace.path());
        QVERIFY(directory.mkdir("compose-observed"));
        EnvironmentsPage page;
        page.resize(1280, 720);
        page.show();
        page.setWorkspace(directory.absoluteFilePath("compose-observed"));
        page.setActive(true);

        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        auto *canvas = page.findChild<ResourceCanvas *>();
        QVERIFY(list && canvas);
        QTRY_COMPARE(list->topLevelItemCount(), 4);
        QCOMPARE(canvas->snapshot().value("edges").toArray().size(), 3);
        auto *service = list->topLevelItem(1);
        QVERIFY(service->text(0).contains("web"));
        QVERIFY(service->text(3).contains("healthy"));
        QVERIFY(canvas->focusResource(service->data(0, Qt::UserRole).toString()));
        QCOMPARE(list->currentItem(), service);

        auto *views = page.findChild<QTabBar *>("environmentViewTabs");
        QVERIFY(views);
        views->setCurrentIndex(1);
        QCOMPARE(list->currentItem(), service);

        auto *controls = page.findChild<QPushButton *>("environmentResourceControls");
        QVERIFY(controls && controls->isEnabled());
        controls->click();
        auto *menu = controls->findChild<QMenu *>();
        QVERIFY(menu && !menu->actions().isEmpty());
        menu->actions().last()->trigger();
        menu->close();

        const auto receipt = directory.absoluteFilePath("compose-observed/demo.yaml.applied");
        QTRY_VERIFY(page.findChild<QPushButton *>("applyReviewedComposeService"));
        QVERIFY(!QFileInfo::exists(receipt));
        page.findChild<QPushButton *>("applyReviewedComposeService")->click();
        QTRY_VERIFY(QFileInfo::exists(receipt));

        auto *status = page.findChild<QLabel *>("environmentDefinitionsStatus");
        QVERIFY(status);
        QTRY_COMPARE(status->text(), QString("Service update completed."));
    }

    void exactOwnerObservationIsShared_data()
    {
        QTest::addColumn<QString>("fixture");
        QTest::newRow("vm") << QString("vm-observed");
        QTest::newRow("container") << QString("container-observed");
    }

    void exactOwnerObservationIsShared()
    {
        QFETCH(QString, fixture);
        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        QDir directory(workspace.path());
        QVERIFY(directory.mkdir(fixture));
        EnvironmentsPage page;
        page.setWorkspace(directory.absoluteFilePath(fixture));
        page.setActive(true);

        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        auto *canvas = page.findChild<ResourceCanvas *>();
        QVERIFY(list && canvas);
        QTRY_COMPARE(list->topLevelItemCount(), 3);
        QCOMPARE(list->topLevelItem(0)->text(3), QString("Observed stopped"));
        const auto graph = canvas->snapshot();
        QCOMPARE(graph.value("nodes").toArray().first().toObject().value("state").toString(),
            QString("Observed stopped"));
        QCOMPARE(graph.value("edges").toArray().size(), 1);

        page.setVmObservations({{demoInstanceId, "running"}}, QDateTime::currentMSecsSinceEpoch());
        QCOMPARE(list->topLevelItem(0)->text(3), QString("Observed stopped"));
    }

    void canvasAndListShareSelection()
    {
        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        EnvironmentsPage page;
        page.setWorkspace(workspace.path());
        page.setActive(true);

        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        auto *canvas = page.findChild<ResourceCanvas *>();
        auto *tabs = page.findChild<QTabBar *>("environmentViewTabs");
        auto *details = page.findChild<QLabel *>("environmentListDefinition");
        auto *apply = page.findChild<QPushButton *>("applyEnvironmentDefinition");
        QVERIFY(list && canvas && tabs && details && apply);

        QTRY_COMPARE(list->topLevelItemCount(), 2);
        QCOMPARE(canvas->snapshot().value("nodes").toArray().size(), 2);
        QCOMPARE(list->topLevelItem(0)->text(3), QStringLiteral("Runtime unavailable"));
        QCOMPARE(list->topLevelItem(1)->text(3), QStringLiteral("Invalid definition"));
        QVERIFY(canvas->focusResource(QDir(workspace.path()).absoluteFilePath("demo-vm.yaml")));
        QCOMPARE(list->currentItem(), list->topLevelItem(0));
        QVERIFY(details->text().contains("linux-vm"));
        QVERIFY(details->text().contains("private-cache"));
        const auto path = QDir(workspace.path()).absoluteFilePath("demo-vm.yaml");
        QString requested;
        connect(&page, &EnvironmentsPage::applyRequested, this, [&](const EnvironmentDefinition &definition) {
            requested = definition.path;
        });
        QVERIFY(apply->isEnabled());
        apply->click();
        QCOMPARE(requested, path);
        page.setApplying(path, true);
        QVERIFY(!apply->isEnabled());
        page.setApplying(path, false);
        QVERIFY(apply->isEnabled());

        tabs->setCurrentIndex(1);
        list->setCurrentItem(list->topLevelItem(1));
        QVERIFY(!apply->isEnabled());
        QVERIFY(details->text().contains("Invalid definition"));
        QVERIFY(!details->text().contains("private-cache"));
        tabs->setCurrentIndex(0);
        auto *graph = canvas->findChild<QGraphicsView *>("environmentsGraph");
        QVERIFY(graph);
        QCOMPARE(graph->scene()->selectedItems().size(), 1);
        QCOMPARE(graph->scene()->selectedItems().first()->data(0).toString(),
            QDir(workspace.path()).absoluteFilePath("bad.yaml"));
    }

    void runningContainerTerminalUsesExactRuntimeIdentity()
    {
        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        QDir directory(workspace.path());
        QVERIFY(directory.mkdir("container-running"));
        EnvironmentsPage page;
        page.setWorkspace(directory.absoluteFilePath("container-running"));
        page.setActive(true);

        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        QVERIFY(list);
        QTRY_COMPARE(list->topLevelItem(0) ? list->topLevelItem(0)->text(3) : QString(), QString("Observed running"));
        list->setCurrentItem(list->topLevelItem(0));
        auto *terminal = page.findChild<QPushButton *>("environmentResourceControls");
        QVERIFY(terminal && terminal->isEnabled());
        QCOMPARE(terminal->text(), QString("Open terminal"));
        QString requested;
        connect(&page, &EnvironmentsPage::resourceControlsRequested, this,
            [&](const QString &kind, const QString &id, const QString &) { requested = kind + ":" + id; });
        terminal->click();
        QCOMPARE(requested, QString("container:") + demoContainerId);
    }

    void explicitPathsArePassedAsOneArgument()
    {
        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        const auto definitionPath = QDir(workspace.path()).absoluteFilePath("definition with spaces.yml");
        EnvironmentDefinitionsClient client;
        QVector<EnvironmentDefinition> definitions;
        connect(&client, &EnvironmentDefinitionsClient::loaded, this, [&](const auto &loaded) {
            definitions = loaded;
        });
        client.load(workspace.path(), {definitionPath});
        QTRY_COMPARE(definitions.size(), 3);
        QCOMPARE(definitions.last().path, definitionPath);
        QCOMPARE(definitions.last().scope, QStringLiteral("explicit"));
        QCOMPARE(definitions.last().error, QStringLiteral("missing"));
    }

    void remoteDefinitionAction_data()
    {
        QTest::addColumn<QString>("kind");
        QTest::addColumn<QString>("name");
        QTest::addColumn<QString>("action");
        QTest::newRow("blue-green") << QString("blue-green") << QString("prod") << QString("Apply");
        QTest::newRow("access-policy") << QString("access-policy") << QString("fleet") << QString("Preview access policy");
    }

    void remoteDefinitionAction()
    {
        QFETCH(QString, kind);
        QFETCH(QString, name);
        QFETCH(QString, action);

        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        QDir directory(workspace.path());
        QVERIFY(directory.mkdir(kind));
        EnvironmentsPage page;
        page.setWorkspace(directory.absoluteFilePath(kind));
        page.setActive(true);

        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        QVERIFY(list);
        QTRY_COMPARE(list->topLevelItemCount(), 1);
        list->setCurrentItem(list->topLevelItem(0));
        auto *apply = page.findChild<QPushButton *>("applyEnvironmentDefinition");
        QVERIFY(apply && apply->isEnabled());
        QCOMPARE(apply->text(), action);
        EnvironmentDefinition selected;
        connect(&page, &EnvironmentsPage::applyRequested, this,
            [&](const EnvironmentDefinition &definition) { selected = definition; });
        apply->click();
        QCOMPARE(selected.name, name);
        QCOMPARE(selected.kind, kind);
        QVERIFY(selected.instanceId.isEmpty());
    }

    void fullTerminalRequiresExplicitStartingFolders()
    {
        const auto destination = [] { return qMakePair(QStringLiteral("worker"), QString(64, 'a')); };
        AccessScopePicker empty("terminal.host", "roots", {}, nullptr, destination);
        QJsonObject grant{{"feature", "terminal.host"}};
        QVERIFY(!empty.write(grant));
        QVERIFY(empty.findChild<QComboBox *>("accessScopeMode")->isHidden());

        AccessScopePicker selected("terminal.host", "roots",
            {{"roots", QJsonArray{"home"}}}, nullptr, destination);
        QVERIFY(selected.write(grant));
        QCOMPARE(grant.value("roots").toArray(), QJsonArray{"home"});
        QVERIFY(!grant.contains("scope"));
    }

    void accessMatrixSavesDirectionalGrantsThroughCli()
    {
        const auto cli = qEnvironmentVariable("DOCKPIPE_TEST_ACCESS_MATRIX_CLI");
        if (cli.isEmpty())
            QSKIP("Requires the current Dockpipe CLI for the YAML round trip.");

        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        const auto directory = QDir(workspace.path());
        QVERIFY(directory.mkdir("access-policy"));
        const auto workdir = directory.absoluteFilePath("access-policy");
        const auto path = QDir(workdir).absoluteFilePath("fleet.yaml");
        QFile source(path);
        QVERIFY(source.open(QIODevice::WriteOnly));
        QVERIFY(source.write("# Preserve this note\nschema: dockpipe.environment/v1\nname: fleet\nkind: access-policy\naccess: []\n") > 0);
        source.close();

        EnvironmentsPage page;
        page.setWorkspace(workdir);
        page.setPairedMachines({QJsonObject{{"node", "build-worker"}, {"fingerprint", QString(64, 'b')}}});
        page.show();
        page.setActive(true);
        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        QTRY_COMPARE(list->topLevelItemCount(), 1);
        list->setCurrentItem(list->topLevelItem(0));
        auto *edit = page.findChild<QPushButton *>("editEnvironmentAccessMatrix");
        QVERIFY(edit && edit->isEnabled());
        int applies = 0;
        connect(&page, &EnvironmentsPage::applyRequested, this, [&applies] { ++applies; });

        const auto previous = qgetenv("DOCKPIPE_BIN");
        qputenv("DOCKPIPE_BIN", QFile::encodeName(cli));
        struct RestoreBinary {
            QByteArray value;
            ~RestoreBinary() { qputenv("DOCKPIPE_BIN", value); }
        } restore{previous};

        edit->click();
        QTRY_VERIFY(page.findChild<AccessMatrixDialog *>());
        QPointer<AccessMatrixDialog> matrix = page.findChild<AccessMatrixDialog *>();
        auto *add = matrix->findChild<QPushButton *>("accessMatrixAddRule");
        QVERIFY(add);
        bool filled = false;
        QTimer::singleShot(0, &page, [&filled] {
            auto *dialog = qobject_cast<QDialog *>(QApplication::activeModalWidget());
            if (!dialog)
                return;

            auto *paste = dialog->findChild<QPushButton *>("accessRulePasteRegistration");
            auto *destination = dialog->findChild<QComboBox *>("accessRulePairedDestination");
            auto *buttons = dialog->findChild<QDialogButtonBox *>();
            if (!paste || !destination || destination->count() != 2 || !buttons) {
                dialog->reject();
                return;
            }
            QApplication::clipboard()->setText(QString::fromUtf8(QJsonDocument(QJsonObject{
                {"source", QJsonObject{{"node", "workstation"}, {"fingerprint", QString(64, 'a')}}},
                {"client_key", QString(43, 'A')}, {"client_token_hash", QString(64, 'c')},
            }).toJson(QJsonDocument::Compact)));
            paste->click();
            destination->setCurrentIndex(1);
            QMetaObject::invokeMethod(destination, "activated", Qt::DirectConnection, Q_ARG(int, 1));

            const auto setGrant = [dialog](const QString &name, const QMap<QString, QString> &scopes) {
                auto *grant = dialog->findChild<QGroupBox *>(QStringLiteral("accessGrant-") + name);
                if (!grant)
                    return false;
                grant->setChecked(true);
                if (auto *mode = grant->findChild<QComboBox *>("accessScopeMode")) {
                    const auto scope = scopes.isEmpty() ? QStringLiteral("all") : QStringLiteral("limit");
                    mode->setCurrentIndex(mode->findData(scope));
                }
                for (auto iterator = scopes.cbegin(); iterator != scopes.cend(); ++iterator) {
                    auto *field = grant->findChild<QLineEdit *>(iterator.key());
                    if (!field)
                        return false;
                    field->setText(iterator.value());
                }
                return true;
            };
            filled = setGrant("files.read", {})
                && setGrant("files.write", {})
                && setGrant("git.read", {})
                && setGrant("git.write", {})
                && setGrant("git.publish", {})
                && setGrant("desktop.view", {}) && setGrant("desktop.control", {})
                && setGrant("desktop.administrator-input", {})
                && setGrant("containers.read", {}) && setGrant("containers.control", {})
                && setGrant("terminal.host", {{"roots", "project"}})
                && setGrant("terminal.restricted", {})
                && setGrant("terminal.container", {})
                && setGrant("workflows.run", {{"bundles", QString(64, 'd')}, {"roots", "project"}})
                && setGrant("browser.connect", {})
                && setGrant("monitoring.system", {}) && setGrant("monitoring.containers", {});
            if (filled)
                buttons->button(QDialogButtonBox::Ok)->click();
            if (dialog->isVisible())
                dialog->reject();
        });
        add->click();
        QTRY_VERIFY(filled);
        QTRY_COMPARE(matrix->rules().size(), 1);
        matrix->findChild<QDialogButtonBox *>("accessMatrixButtons")->button(QDialogButtonBox::Save)->click();
        QTRY_VERIFY(matrix.isNull());
        QCOMPARE(applies, 0);

        QVERIFY(source.open(QIODevice::ReadOnly));
        const auto yaml = source.readAll();
        QVERIFY(yaml.contains("# Preserve this note"));
        source.close();
        QProcess inspect;
        inspect.start(cli, {"environment", "access-matrix", "--file", path});
        QVERIFY(inspect.waitForFinished(5000));
        QCOMPARE(inspect.exitCode(), 0);
        const auto readback = QJsonDocument::fromJson(inspect.readAllStandardOutput()).object().value("rules").toArray();
        QCOMPARE(readback.size(), 1);
        const auto rule = readback.first().toObject();
        QCOMPARE(rule.value("source").toObject().value("node").toString(), QStringLiteral("workstation"));
        QCOMPARE(rule.value("destination").toObject().value("fingerprint").toString(), QString(64, 'b'));
        QCOMPARE(rule.value("grants").toArray().size(), 17);
        const auto grants = rule.value("grants").toArray();
        const auto files = std::find_if(grants.cbegin(), grants.cend(), [](const QJsonValue &entry) {
            return entry.toObject().value("feature").toString() == "files.read";
        });
        QVERIFY(files != grants.cend());
        QCOMPARE((*files).toObject().value("scope").toString(), QStringLiteral("all"));
        QVERIFY(!(*files).toObject().contains("roots"));
        const auto workflows = std::find_if(grants.cbegin(), grants.cend(), [](const QJsonValue &entry) {
            return entry.toObject().value("feature").toString() == "workflows.run";
        });
        QVERIFY(workflows != grants.cend());
        const auto workflow = (*workflows).toObject();
        QCOMPARE(workflow.value("scope").toString(), QStringLiteral("limit"));
        QCOMPARE(workflow.value("bundles").toArray(), QJsonArray{QString(64, 'd')});
        QCOMPARE(workflow.value("roots").toArray(), QJsonArray{"project"});
        const auto restricted = std::find_if(grants.cbegin(), grants.cend(), [](const QJsonValue &entry) {
            return entry.toObject().value("feature").toString() == "terminal.restricted";
        });
        QVERIFY(restricted != grants.cend());
        QCOMPARE((*restricted).toObject().value("scope").toString(), QStringLiteral("all"));

    }

    void savesNewAccessPolicyToUserProfile()
    {
        const auto cli = qEnvironmentVariable("DOCKPIPE_TEST_ACCESS_MATRIX_CLI");
        if (cli.isEmpty())
            QSKIP("Requires the current Dockpipe CLI for creating policy YAML.");

        QTemporaryDir workspace;
        QTemporaryDir profile;
        QVERIFY(workspace.isValid() && profile.isValid());
        struct RestoreEnvironment {
            QByteArray binary = qgetenv("DOCKPIPE_BIN");
            QByteArray root = qgetenv("DOCKPIPE_GLOBAL_ROOT");
            ~RestoreEnvironment()
            {
                qputenv("DOCKPIPE_BIN", binary);
                qputenv("DOCKPIPE_GLOBAL_ROOT", root);
            }
        } restore;
        qputenv("DOCKPIPE_BIN", QFile::encodeName(cli));
        qputenv("DOCKPIPE_GLOBAL_ROOT", QFile::encodeName(profile.path()));

        EnvironmentsPage page;
        page.setWorkspace(workspace.path());
        page.show();
        auto *createPolicy = page.findChild<QAction *>("createNetworkAccessPolicy");
        QVERIFY(createPolicy);
        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        QVERIFY(list);
        auto *canvas = page.findChild<ResourceCanvas *>();
        QVERIFY(canvas && canvas->isVisible());
        auto *graph = canvas->findChild<QGraphicsView *>();
        QVERIFY(graph && graph->scene());

        for (const auto &name : {QStringLiteral("access-policy"), QStringLiteral("access-policy-2")}) {
            createPolicy->trigger();
            QPointer<AccessMatrixDialog> matrix = page.findChild<AccessMatrixDialog *>();
            QVERIFY(matrix && matrix->isVisible());
            auto *buttons = matrix->findChild<QDialogButtonBox *>("accessMatrixButtons");
            QVERIFY(buttons);

            QTimer::singleShot(0, &page, [] {
                if (auto *chooser = qobject_cast<QFileDialog *>(QApplication::activeModalWidget()))
                    chooser->reject();
            });
            buttons->button(QDialogButtonBox::Save)->click();
            QTRY_VERIFY(matrix.isNull());

            const auto path = QDir(profile.path()).filePath("environments/" + name + ".yaml");
            QFile policy(path);
            QVERIFY(policy.open(QIODevice::ReadOnly));
            const auto yaml = policy.readAll();
            QVERIFY(yaml.contains("name: " + name.toUtf8() + "\n"));
            QVERIFY(yaml.contains("kind: access-policy"));
            QTRY_COMPARE(list->currentItem() ? list->currentItem()->data(0, Qt::UserRole).toString() : QString(), path);
            const auto selected = graph->scene()->selectedItems();
            QCOMPARE(selected.size(), 1);
            QCOMPARE(selected.first()->data(0).toString(), path);
        }
        QVERIFY(QDir(workspace.path()).entryList({"*.yaml"}, QDir::Files).isEmpty());
    }

    void createsNewAccessPolicyInGui()
    {
        const auto cli = qEnvironmentVariable("DOCKPIPE_TEST_ACCESS_MATRIX_CLI");
        if (cli.isEmpty())
            QSKIP("Requires the current Dockpipe CLI for creating policy YAML.");

        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        const auto path = QDir(workspace.path()).absoluteFilePath("new-fleet.yaml");
        EnvironmentsPage page;
        page.setPairedMachines({QJsonObject{{"node", "builder"}, {"fingerprint", QString(64, 'a')}}});
        page.setWorkspace(workspace.path());
        page.show();
        auto *createPolicy = page.findChild<QAction *>("createNetworkAccessPolicy");
        QVERIFY(createPolicy);

        const auto previous = qgetenv("DOCKPIPE_BIN");
        qputenv("DOCKPIPE_BIN", QFile::encodeName(cli));
        struct RestoreBinary {
            QByteArray value;
            ~RestoreBinary() { qputenv("DOCKPIPE_BIN", value); }
        } restore{previous};

        createPolicy->trigger();
        QPointer<AccessMatrixDialog> matrix = page.findChild<AccessMatrixDialog *>();
        QVERIFY(matrix && matrix->isVisible());
        QVERIFY(!QFileInfo::exists(path));
        auto *tabs = matrix->findChild<QTabWidget *>("accessPolicyTabs");
        QVERIFY(tabs);
        tabs->setCurrentIndex(1);
        auto *addGroup = matrix->findChild<QPushButton *>("accessGroupAdd");
        QVERIFY(addGroup && addGroup->isEnabled());
        QTimer::singleShot(0, &page, [] {
            auto *dialog = qobject_cast<QDialog *>(QApplication::activeModalWidget());
            if (!dialog)
                return;
            auto *name = dialog->findChild<QLineEdit *>("accessGroupName");
            auto *members = dialog->findChild<QTreeWidget *>("accessGroupMembers");
            auto *buttons = dialog->findChild<QDialogButtonBox *>();
            if (name && members && members->topLevelItemCount() == 1 && buttons) {
                name->setText("build");
                members->topLevelItem(0)->setCheckState(0, Qt::Checked);
                buttons->button(QDialogButtonBox::Ok)->click();
            }
            if (dialog->isVisible())
                dialog->reject();
        });
        addGroup->click();
        QTRY_COMPARE(matrix->draft().value("access_groups").toArray().size(), 1);

        tabs->setCurrentIndex(2);
        auto *addLink = matrix->findChild<QPushButton *>("accessGroupAddLink");
        QVERIFY(addLink && addLink->isEnabled());
        QTimer::singleShot(0, &page, [] {
            auto *dialog = qobject_cast<QDialog *>(QApplication::activeModalWidget());
            if (!dialog)
                return;
            if (auto *buttons = dialog->findChild<QDialogButtonBox *>())
                buttons->button(QDialogButtonBox::Ok)->click();
            if (dialog->isVisible())
                dialog->reject();
        });
        addLink->click();
        QTRY_COMPARE(matrix->draft().value("access_group_links").toArray().size(), 1);

        bool choseFile = false;
        QTimer prompts;
        prompts.setInterval(15);
        connect(&prompts, &QTimer::timeout, &page, [&] {
            auto *dialog = qobject_cast<QDialog *>(QApplication::activeModalWidget());
            if (!dialog)
                return;
            if (auto *file = qobject_cast<QFileDialog *>(dialog)) {
                prompts.stop();
                auto *filename = file->findChild<QLineEdit *>("fileNameEdit");
                if (filename) {
                    filename->setText(QFileInfo(path).fileName());
                    choseFile = file->selectedFiles() == QStringList{path};
                    QMetaObject::invokeMethod(file, "accept", Qt::DirectConnection);
                }
                if (file->isVisible())
                    file->reject();
                return;
            }
        });
        prompts.start();
        auto *saveAs = matrix->findChild<QPushButton *>("accessMatrixSaveAs");
        QVERIFY(saveAs);
        saveAs->click();
        QVERIFY(choseFile);
        QTRY_VERIFY(matrix.isNull());
        QFile yaml(path);
        QVERIFY2(yaml.open(QIODevice::ReadOnly), qPrintable(QDir(workspace.path()).entryList(QDir::Files).join(", ")));
        const auto data = yaml.readAll();
        QVERIFY(data.contains("name: new-fleet"));
        QVERIFY(data.contains("kind: access-policy"));
        QVERIFY(data.contains("access: []"));
        QVERIFY(data.contains("access_groups:") && data.contains("name: build"));
        QVERIFY(data.contains("access_group_links:") && data.contains("from: ungrouped") && data.contains("to: build"));
    }

    void editorOpensOnlyTheSelectedYaml()
    {
        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        QFile source(QDir(workspace.path()).absoluteFilePath("bad.yaml"));
        QVERIFY(source.open(QIODevice::WriteOnly));
        QVERIFY(source.write("invalid saved definition\n") > 0);
        source.close();

        EnvironmentsPage page;
        page.setWorkspace(workspace.path());
        page.setActive(true);
        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        auto *edit = page.findChild<QPushButton *>("editEnvironmentDefinition");
        QVERIFY(list && edit);
        QTRY_COMPARE(list->topLevelItemCount(), 2);
        QVERIFY(!edit->isEnabled());
        list->setCurrentItem(list->topLevelItem(1));
        QVERIFY(edit->isEnabled());

        QDesktopServices::setUrlHandler("file", this, "captureOpen");
        edit->click();
        QDesktopServices::unsetUrlHandler("file");
        QCOMPARE(m_opened, QUrl::fromLocalFile(QFileInfo(source).canonicalFilePath()));
    }

    void savedIdentityRequiresFreshUnambiguousProviderObservation()
    {
        QTemporaryDir workspace;
        QVERIFY(workspace.isValid());
        EnvironmentsPage page;
        page.setWorkspace(workspace.path());
        page.setActive(true);
        auto *list = page.findChild<QTreeWidget *>("environmentDefinitionsList");
        auto *canvas = page.findChild<ResourceCanvas *>();
        QVERIFY(list && canvas);
        QTRY_COMPARE(list->topLevelItemCount(), 2);

        const auto verifyVmState = [&](const QString &expected) {
            QCOMPARE(list->topLevelItem(0)->text(3), expected);
            QCOMPARE(canvas->snapshot().value("nodes").toArray().first().toObject().value("state").toString(), expected);
        };
        verifyVmState("Runtime unavailable");
        page.setVmObservations({{QString(32, 'b'), "running"}}, QDateTime::currentMSecsSinceEpoch());
        verifyVmState("Runtime unavailable");
        page.setVmObservations({{demoInstanceId, "running"}}, QDateTime::currentMSecsSinceEpoch());
        verifyVmState("Observed running");
        page.setVmObservations({{demoInstanceId, "starting"}}, QDateTime::currentMSecsSinceEpoch());
        verifyVmState("Runtime unavailable");
        page.setVmObservations({{demoInstanceId, "stopped"}}, QDateTime::currentMSecsSinceEpoch() - 14000);
        verifyVmState("Observed stopped");
        QTRY_COMPARE_WITH_TIMEOUT(list->topLevelItem(0)->text(3), QStringLiteral("Runtime unavailable"), 2500);
        verifyVmState("Runtime unavailable");

        const auto duplicate = QDir(workspace.path()).absoluteFilePath("duplicate");
        QVERIFY(QDir().mkpath(duplicate));
        page.setWorkspace(duplicate);
        page.setVmObservations({{demoInstanceId, "running"}}, QDateTime::currentMSecsSinceEpoch());
        QTRY_COMPARE(list->topLevelItemCount(), 3);
        verifyVmState("Runtime unavailable");
        QCOMPARE(list->topLevelItem(2)->text(3), QStringLiteral("Runtime unavailable"));
    }

    void captureOpen(const QUrl &url)
    {
        m_opened = url;
    }

private:
    QUrl m_opened;
};

int main(int argc, char **argv)
{
    if (argc > 1 && QByteArray(argv[1]) == "environment") {
        QCoreApplication application(argc, argv);
        if (argc > 2 && QByteArray(argv[2]) == "reconcile") {
            const auto arguments = application.arguments();
            const auto path = arguments.value(4);
            const QStringList expected{"environment", "reconcile", "--file", path,
                "--service", "web", "--container-id", demoContainerId};
            if (arguments.mid(1, expected.size()) != expected)
                return 2;
            const QString digest(64, 'a');
            if (argc == 11 && arguments.mid(9) == QStringList{"--approve", digest}) {
                QFile receipt(path + ".applied");
                return receipt.open(QIODevice::NewOnly | QIODevice::WriteOnly) ? 0 : 3;
            }
            if (argc != 9)
                return 2;
            const QJsonObject review{{"current_id", demoContainerId}, {"service", "web"}, {"approve", digest}};
            const auto output = QJsonDocument(review).toJson();
            return std::fwrite(output.constData(), 1, output.size(), stdout) == size_t(output.size()) ? 0 : 3;
        }
        if (argc > 2 && QByteArray(argv[2]) == "apply")
            return policyReviewFixture(application.arguments());
        return definitionsFixture(application.arguments());
    }

    QApplication application(argc, argv);
    qputenv("DOCKPIPE_BIN", QFile::encodeName(QCoreApplication::applicationFilePath()));
    EnvironmentsPageTest test;
    return QTest::qExec(&test, argc, argv);
}

#include "EnvironmentsPageTest.moc"
