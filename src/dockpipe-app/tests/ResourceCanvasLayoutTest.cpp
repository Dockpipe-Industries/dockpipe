#include "CanvasFlowLayout.h"
#include "ContainerLayout.h"
#include "ResourceCanvas.h"
#include "ResourceLinkItem.h"
#include "WorkflowCanvas.h"

#include <QAccessible>
#include <QGraphicsItem>
#include <QGraphicsScene>
#include <QGraphicsView>
#include <QPushButton>
#include <QSet>
#include <QSettings>
#include <QTemporaryDir>
#include <QTest>

#include <algorithm>

namespace {
QVector<ResourceNode> resourceGroup(const QString &kind, int column, int count)
{
    QVector<ResourceNode> nodes;
    for (int i = 0; i < count; ++i) {
        const QString id = kind + ":" + QString::number(i).rightJustified(2, '0');
        nodes.append({id, kind, id, {}, QStringLiteral("Ready"), column});
    }
    return nodes;
}

QMap<QString, QGraphicsItem *> visibleGroup(const QGraphicsView &view, const QString &kind)
{
    QMap<QString, QGraphicsItem *> group;
    for (auto *item : view.scene()->items()) {
        if (item->isVisible() && (item->flags() & QGraphicsItem::ItemIsSelectable)
            && (kind.isEmpty() || item->data(3).toString() == kind)) {
            group.insert(item->data(0).toString(), item);
        }
    }
    return group;
}

QMap<QString, QPointF> positions(const QMap<QString, QGraphicsItem *> &group)
{
    QMap<QString, QPointF> result;
    for (auto it = group.cbegin(); it != group.cend(); ++it)
        result.insert(it.key(), it.value()->pos());
    return result;
}

qsizetype columnCount(const QMap<QString, QGraphicsItem *> &group)
{
    QSet<qreal> columns;
    for (const auto *node : group)
        columns.insert(node->pos().x());
    return columns.size();
}

QRectF groupBounds(const QMap<QString, QGraphicsItem *> &group)
{
    QRectF result;
    for (const auto *node : group)
        result = result.united(node->sceneBoundingRect());
    return result;
}

const ResourceLinkItem *resourceLink(const QGraphicsView &view)
{
    for (const auto *item : view.scene()->items()) {
        if (const auto *link = dynamic_cast<const ResourceLinkItem *>(item))
            return link;
    }
    return nullptr;
}

bool cardsDoNotOverlap(const QMap<QString, QGraphicsItem *> &group)
{
    const auto cards = group.values();
    for (qsizetype first = 0; first < cards.size(); ++first) {
        for (qsizetype second = first + 1; second < cards.size(); ++second) {
            if (cards.at(first)->sceneBoundingRect().intersects(cards.at(second)->sceneBoundingRect()))
                return false;
        }
    }
    return true;
}
}

class ResourceCanvasLayoutTest final : public QObject {
    Q_OBJECT

private slots:
    void initTestCase();
    void denseContainersUseWidthAndKeepTypes();
    void containerStacksKeepPrivateResourcesTogether();
    void clusterLinkAvoidsAutomaticShelf();
    void clusterLinkAvoidsManuallyPlacedCard();
    void thresholdFiltersAndRefreshPreserveManualPlacement();
    void keyboardCanOpenAndCloseAnnouncedResourceDetails();
    void environmentsKeepAccessGroupsAndLocalComputer();
    void machineSelectionKeepsViewportStableUntilRelease();
    void sparseAndEmptyCanvasesFit();
    void fullFitCanShowDenseCompactInventory();
    void resetLayoutUpdatesRelations();
    void fullyPinnedGroupsKeepSpaceAvailable();
    void runStagesFollowTheirOrderWhenWrapped();
    void workflowEditorWrapsUnsavedStepsAndPreservesSavedPositions();
    void workflowEditorDoesNotReuseAnAmbiguousSlot();
    void workflowEditorMigratesLegacyLayoutPositions();

private:
    QTemporaryDir m_settings;
};

void ResourceCanvasLayoutTest::initTestCase()
{
    QVERIFY(m_settings.isValid());
    QCoreApplication::setOrganizationName(QStringLiteral("DockpipeLayoutTest"));
    QCoreApplication::setApplicationName(QStringLiteral("DockpipeLayoutTest"));
    QSettings::setDefaultFormat(QSettings::IniFormat);
    QSettings::setPath(QSettings::IniFormat, QSettings::UserScope, m_settings.path());
}

void ResourceCanvasLayoutTest::denseContainersUseWidthAndKeepTypes()
{
    ResourceCanvas canvas("denseContainers", "Containers", "Docker inventory", new QWidget);
    auto nodes = resourceGroup("network", 0, 5);
    nodes += resourceGroup("container", 1, 27);
    nodes += resourceGroup("volume", 2, 10);
    canvas.resize(1570, 800);
    canvas.show();
    canvas.setGraph(nodes, {{"network:00", "container:00", "attachment"}, {"container:00", "volume:00", "mount"}});
    const auto *view = canvas.findChild<QGraphicsView *>();
    QVERIFY(view);

    const auto networks = visibleGroup(*view, "network");
    const auto containers = visibleGroup(*view, "container");
    const auto volumes = visibleGroup(*view, "volume");
    QCOMPARE(columnCount(networks), 1);
    QCOMPARE(columnCount(containers), 4);
    QCOMPARE(columnCount(volumes), 2);
    QVERIFY(!groupBounds(networks).intersects(groupBounds(containers)));
    QVERIFY(!groupBounds(containers).intersects(groupBounds(volumes)));
    QVERIFY(cardsDoNotOverlap(visibleGroup(*view, {})));
    QVERIFY(view->transform().m11() >= 0.9);
    const auto widePositions = positions(visibleGroup(*view, {}));

    canvas.resize(1260, 800);
    QCOMPARE(columnCount(visibleGroup(*view, "container")), 3);
    canvas.resize(390, 640);
    QCOMPARE(columnCount(visibleGroup(*view, "container")), 1);
    QCOMPARE(columnCount(visibleGroup(*view, "volume")), 1);
    QVERIFY(cardsDoNotOverlap(visibleGroup(*view, {})));
    QVERIFY(view->transform().m11() >= 0.9);

    canvas.resize(1570, 800);
    std::reverse(nodes.begin(), nodes.end());
    canvas.setGraph(nodes, {});
    QCOMPARE(positions(visibleGroup(*view, {})), widePositions);
}

void ResourceCanvasLayoutTest::containerStacksKeepPrivateResourcesTogether()
{
    ResourceCanvas canvas("stacks", "Containers", "Docker inventory", new QWidget);
    auto nodes = resourceGroup("network", 0, 3);
    nodes += resourceGroup("container", 1, 4);
    nodes += resourceGroup("volume", 2, 3);
    const QMap<QString, QString> projects{
        {"container:00", "alpha"}, {"container:02", "alpha"},
        {"container:01", "beta"}, {"container:03", "beta"}
    };
    QVector<ResourceEdge> edges{
        {"network:00", "container:00", "private"}, {"network:00", "container:02", "private"},
        {"network:01", "container:01", "private"}, {"network:01", "container:03", "private"},
        {"network:02", "container:00", "bridge"}, {"network:02", "container:01", "bridge"},
        {"container:00", "container:02", "depends", true},
        {"container:02", "volume:00", "mount"}, {"container:03", "volume:01", "mount"}
    };
    dockpipe::ui::groupContainerResources(nodes, edges, projects);
    canvas.resize(1500, 900);
    canvas.show();
    canvas.setGraph(nodes, edges);

    const auto *view = canvas.findChild<QGraphicsView *>();
    QVERIFY(view);
    const auto cards = visibleGroup(*view, {});
    QCOMPARE(cards.size(), nodes.size());
    QVERIFY(cardsDoNotOverlap(cards));
    const auto initial = positions(cards);
    const qreal alpha = initial["container:00"].x();
    const qreal beta = initial["container:01"].x();
    QVERIFY(alpha != beta);
    QCOMPARE(initial["network:00"].x(), alpha);
    QCOMPARE(initial["container:02"].x(), alpha);
    QCOMPARE(initial["volume:00"].x(), alpha);
    QCOMPARE(initial["network:01"].x(), beta);
    QCOMPARE(initial["container:03"].x(), beta);
    QCOMPARE(initial["volume:01"].x(), beta);
    QVERIFY(initial["network:02"].x() != alpha && initial["network:02"].x() != beta);
    QVERIFY(cards.contains("volume:02"));

    int links = 0;
    for (auto *item : view->scene()->items()) {
        const auto *link = dynamic_cast<ResourceLinkItem *>(item);
        if (!link)
            continue;

        ++links;
        QPainterPathStroker stroker;
        stroker.setWidth(link->pen().widthF());
        const auto stroke = stroker.createStroke(link->path());
        for (const auto *card : cards)
            QVERIFY(!stroke.intersects(card->sceneBoundingRect().adjusted(5, 5, -5, -5)));
    }
    QCOMPARE(links, edges.size());

    std::reverse(nodes.begin(), nodes.end());
    std::reverse(edges.begin(), edges.end());
    dockpipe::ui::groupContainerResources(nodes, edges, projects);
    canvas.setGraph(nodes, edges);
    QCOMPARE(positions(visibleGroup(*view, {})), initial);

    const QPointF pinned(80, 90);
    visibleGroup(*view, {})["container:02"]->setPos(pinned);
    canvas.resize(390, 640);
    canvas.setGraph(nodes, edges);
    const auto compact = visibleGroup(*view, {});
    QCOMPARE(compact["container:02"]->pos(), pinned);
    QVERIFY(cardsDoNotOverlap(compact));

    // A standalone container keeps its own mount when project labels disappear.
    dockpipe::ui::groupContainerResources(nodes, {{"container:02", "volume:00", "mount"}}, {});
    for (const auto &node : nodes) {
        if (node.id == "container:02" || node.id == "volume:00")
            QCOMPARE(node.layoutGroup, QStringLiteral("container:02"));
        else
            QVERIFY(node.layoutGroup.isEmpty());
    }
}

void ResourceCanvasLayoutTest::clusterLinkAvoidsAutomaticShelf()
{
    ResourceCanvas canvas("automaticRoute", "Containers", "Docker inventory", new QWidget);
    auto nodes = resourceGroup("container", 1, 17);
    nodes[0].layoutGroup = "project:a";
    nodes[1].layoutGroup = "project:b";

    // The three-column inventory wraps below the projects. Its columns lack
    // the project margins, so the source's left lane runs through column two.
    canvas.resize(1100, 640);
    canvas.show();
    canvas.setGraph(nodes, {{"container:01", "container:12", "depends", true}});

    const auto *view = canvas.findChild<QGraphicsView *>();
    QVERIFY(view);
    const auto cards = visibleGroup(*view, {});
    QCOMPARE(cards.size(), nodes.size());
    QVERIFY(cards["container:03"]->y() > cards["container:01"]->y());
    QCOMPARE(cards["container:03"]->x(), cards["container:12"]->x());

    const auto *link = resourceLink(*view);
    QVERIFY(link);
    QVERIFY(!link->path().isEmpty());
    QPainterPathStroker stroker;
    stroker.setWidth(2.5);
    const auto stroke = stroker.createStroke(link->path());
    for (auto it = cards.cbegin(); it != cards.cend(); ++it) {
        if (it.key() != "container:01" && it.key() != "container:12")
            QVERIFY2(!stroke.intersects(it.value()->sceneBoundingRect()), qPrintable(it.key()));
    }
}

void ResourceCanvasLayoutTest::clusterLinkAvoidsManuallyPlacedCard()
{
    ResourceCanvas canvas("manualRoute", "Containers", "Docker inventory", new QWidget);
    auto nodes = resourceGroup("container", 1, 5);
    nodes[0].layoutGroup = "project:demo";
    nodes[1].layoutGroup = "project:demo";
    canvas.resize(1100, 640);
    canvas.show();
    canvas.setGraph(nodes, {{"container:00", "container:01", "depends", true}});

    const auto *view = canvas.findChild<QGraphicsView *>();
    QVERIFY(view);
    const auto cards = visibleGroup(*view, {});
    QCOMPARE(cards.size(), 5);
    cards["container:04"]->setPos(950, 400);
    cards["container:00"]->setPos(0, 100);
    cards["container:01"]->setPos(608, 100);
    cards["container:03"]->setPos(304, 400);
    auto *obstacle = cards["container:02"];

    const auto *link = resourceLink(*view);
    QVERIFY(link);

    QPainterPathStroker stroker;
    stroker.setWidth(2.5);
    // At y = 60 the card blocks both the upper gap and the direct curve.
    for (int y : {0, 100, 60, 0}) {
        obstacle->setPos(304, y);
        QVERIFY(cardsDoNotOverlap(cards));
        QVERIFY(!link->path().isEmpty());
        const auto stroke = stroker.createStroke(link->path());
        QVERIFY(!stroke.intersects(obstacle->sceneBoundingRect()));
    }

    // Both nearby lanes and the direct curve cross cards. Check the
    // wider route in each orientation, including its approach to the target.
    auto *secondObstacle = cards["container:03"];
    const auto verifyClearRoute = [&] {
        QVERIFY(cardsDoNotOverlap(cards));
        const auto path = link->path();
        QVERIFY(!path.isEmpty());
        const auto stroke = stroker.createStroke(path);
        QVERIFY(!stroke.intersects(obstacle->sceneBoundingRect()));
        QVERIFY(!stroke.intersects(secondObstacle->sceneBoundingRect()));
    };

    obstacle->setPos(304, 60);
    secondObstacle->setPos(304, 210);
    verifyClearRoute();

    cards["container:00"]->setPos(100, 0);
    cards["container:01"]->setPos(100, 400);
    obstacle->setPos(40, 180);
    secondObstacle->setPos(320, 180);
    verifyClearRoute();

    // Block both exits from the source as well as the direct curve.
    cards["container:00"]->setPos(0, 100);
    cards["container:01"]->setPos(608, 100);
    obstacle->setPos(304, 60);
    secondObstacle->setPos(0, 240);
    cards["container:04"]->setPos(0, -40);
    QVERIFY(cardsDoNotOverlap(cards));

    const auto fallback = link->path();
    QVERIFY(fallback.elementCount() >= 7);
    QVERIFY(fallback.elementAt(1).isCurveTo());
    const QPointF arrowTip = fallback.elementAt(fallback.elementCount() - 2);
    QCOMPARE(arrowTip, QPointF(608, cards["container:01"]->sceneBoundingRect().center().y()));
}

void ResourceCanvasLayoutTest::thresholdFiltersAndRefreshPreserveManualPlacement()
{
    ResourceCanvas canvas("filterContainers", "Containers", "Docker inventory", new QWidget);
    canvas.addKindFilter("container", "Containers");
    const auto nodes = resourceGroup("container", 1, 9);
    canvas.resize(613, 700);
    canvas.show();
    canvas.setGraph(nodes, {});

    auto *view = canvas.findChild<QGraphicsView *>();
    auto *details = canvas.findChild<QWidget *>("filterContainersDetailsPanel");
    auto *reset = canvas.findChild<QPushButton *>("filterContainersResetLayout");
    auto *kind = canvas.findChild<QPushButton *>("filterContainersFilter_container");
    QVERIFY(view && details && reset && kind);
    QCOMPARE(columnCount(visibleGroup(*view, {})), 1);
    canvas.resize(614, 700);
    QCOMPARE(columnCount(visibleGroup(*view, {})), 2);

    QVERIFY(canvas.focusResource("container:00"));
    QTest::keyClick(view, Qt::Key_Right);
    QCOMPARE(view->scene()->selectedItems().size(), 1);
    QCOMPARE(view->scene()->selectedItems().first()->data(0).toString(), QString("container:01"));
    details->hide();

    canvas.setFilter("container:00");
    QCOMPARE(visibleGroup(*view, {}).size(), 1);
    QVERIFY(view->scene()->selectedItems().isEmpty());
    canvas.setFilter({});
    QCOMPARE(view->scene()->selectedItems().size(), 1);
    QCOMPARE(view->scene()->selectedItems().first()->data(0).toString(), QString("container:01"));

    kind->setChecked(false);
    QVERIFY(visibleGroup(*view, {}).isEmpty());
    kind->setChecked(true);
    QCOMPARE(view->scene()->selectedItems().size(), 1);

    const auto moved = QPointF(45, 230);
    visibleGroup(*view, {}).value("container:01")->setPos(moved);
    const auto zoom = view->transform();
    canvas.resize(1000, 700);
    auto update = nodes;
    update.removeLast();
    update.append({"container:25", "container", "New container", {}, "Ready", 1});
    canvas.setGraph(update, {});

    const auto refreshed = visibleGroup(*view, {});
    QCOMPARE(refreshed.size(), nodes.size());
    QVERIFY(refreshed.contains("container:25"));
    QVERIFY(!refreshed.contains("container:08"));
    QCOMPARE(refreshed.value("container:01")->pos(), moved);
    QVERIFY(refreshed.value("container:01")->isSelected());
    QCOMPARE(view->transform(), zoom);
    QVERIFY(cardsDoNotOverlap(refreshed));

    reset->click();
    QVERIFY(visibleGroup(*view, {}).value("container:01")->pos() != moved);
    QVERIFY(view->scene()->selectedItems().first()->isSelected());
}

void ResourceCanvasLayoutTest::keyboardCanOpenAndCloseAnnouncedResourceDetails()
{
    ResourceCanvas canvas("accessibleResources", "Resources", "Sample inventory", new QWidget);
    canvas.setResponsiveControls(true);
    canvas.resize(390, 640);
    canvas.show();
    canvas.setGraph({{"worker", "machine", "Build computer", {}, "Ready", 0}}, {});

    auto *view = canvas.findChild<QGraphicsView *>("accessibleResourcesGraph");
    auto *close = canvas.findChild<QPushButton *>("accessibleResourcesCloseDetails");
    QVERIFY(view && close);
    view->setFocus();
    QTRY_VERIFY(view->hasFocus());

    QTest::keyClick(view, Qt::Key_Down);
    const auto *accessible = QAccessible::queryAccessibleInterface(view);
    QVERIFY(accessible);
    QCOMPARE(accessible->text(QAccessible::Name), QStringLiteral("Resources"));
    const QString selection = accessible->text(QAccessible::Description);
    QVERIFY(selection.contains(QStringLiteral("Build computer")));
    QVERIFY(selection.contains(QStringLiteral("Ready")));
    QVERIFY(view->hasFocus());

    QTest::keyClick(view, Qt::Key_Return);
    QTRY_VERIFY(close->hasFocus());
    QTest::keyClick(close, Qt::Key_Space);
    QTRY_VERIFY(view->hasFocus());

    canvas.setFilter("Unknown resource");
    QVERIFY(!accessible->text(QAccessible::Description).contains(QStringLiteral("Build computer")));
    canvas.setFilter({});
    QVERIFY(accessible->text(QAccessible::Description).contains(QStringLiteral("Build computer")));
}

void ResourceCanvasLayoutTest::environmentsKeepAccessGroupsAndLocalComputer()
{
    ResourceCanvas canvas("environmentLayout", "Environments", "Environment inventory", new QWidget);
    canvas.setResponsiveControls(true);
    QVector<ResourceNode> nodes{{"@local", "computer", "This computer", {}, "Ready", 0}};
    auto machines = resourceGroup("machine", 1, 16);
    for (auto &machine : machines)
        machine.accessGroup = QStringLiteral("Build agents");
    nodes += machines;

    canvas.resize(1300, 790);
    canvas.show();
    canvas.setGraph(nodes, {{"@local", "machine:00", "Access"}});
    auto *view = canvas.findChild<QGraphicsView *>();
    QVERIFY(view);
    QCOMPARE(columnCount(visibleGroup(*view, "machine")), 3);
    const auto checkGroup = [view] {
        const auto local = visibleGroup(*view, "computer");
        const auto machines = visibleGroup(*view, "machine");
        for (const auto *item : view->scene()->items()) {
            if (item->data(0).toString() != "Build agents")
                continue;

            return item->isVisible() && item->sceneBoundingRect().contains(groupBounds(machines))
                && !item->sceneBoundingRect().intersects(groupBounds(local));
        }
        return false;
    };
    QVERIFY(checkGroup());

    canvas.resize(390, 680);
    QCOMPARE(columnCount(visibleGroup(*view, "machine")), 1);
    QVERIFY(checkGroup());
    QVERIFY(canvas.focusResource("@local"));
    auto *details = canvas.findChild<QWidget *>("environmentLayoutDetailsPanel");
    QVERIFY(details && details->isVisible());
    canvas.resize(1300, 790);
    QCOMPARE(columnCount(visibleGroup(*view, "machine")), 1);
    details->hide();
    QTRY_COMPARE(columnCount(visibleGroup(*view, "machine")), 3);
    QVERIFY(checkGroup());
}

void ResourceCanvasLayoutTest::machineSelectionKeepsViewportStableUntilRelease()
{
    ResourceCanvas canvas("machineSelection", "Environments", "Inventory", new QWidget);
    canvas.setCompactDetails(true, 300);
    canvas.resize(1680, 1180);
    canvas.show();

    QVector<ResourceNode> nodes{{"@local", "computer", "This computer", {}, "Ready", 0},
        {"policy", "access-policy", "Access policy", {}, "Saved", 1},
        {"container", "container", "Container", {}, "Stopped", 2}};
    nodes += resourceGroup("machine", 3, 8);
    canvas.setGraph(nodes, {{"@local", "machine:06", "Paired"}});

    auto *view = canvas.findChild<QGraphicsView *>();
    auto *details = canvas.findChild<QWidget *>("machineSelectionDetailsPanel");
    QVERIFY(view && details);
    QVERIFY(QTest::qWaitForWindowExposed(&canvas));

    auto *machine = visibleGroup(*view, "machine").value("machine:06");
    QVERIFY(machine);
    const QPoint click = view->mapFromScene(machine->sceneBoundingRect().center());
    QVERIFY(view->viewport()->rect().contains(click));
    const auto transform = view->viewportTransform();
    const QPoint movement(2, 1);

    QTest::mouseMove(view->viewport(), click);
    QTest::mousePress(view->viewport(), Qt::LeftButton, Qt::NoModifier, click);
    QTest::mouseMove(view->viewport(), click + movement);

    QVERIFY(machine->isSelected());
    QCOMPARE(view->viewportTransform(), transform);
    QCOMPARE(view->mapFromScene(machine->sceneBoundingRect().center()), click + movement);

    QTest::mouseRelease(view->viewport(), Qt::LeftButton, Qt::NoModifier, click + movement);

    QTRY_VERIFY(details->isVisible());
    QTRY_VERIFY(view->mapFromScene(machine->sceneBoundingRect()).boundingRect().right() < details->x());
    QVERIFY(view->viewport()->rect().contains(view->mapFromScene(machine->sceneBoundingRect().center())));
    QVERIFY(machine->isSelected());
}

void ResourceCanvasLayoutTest::sparseAndEmptyCanvasesFit()
{
    ResourceCanvas canvas("sparseResources", "Resources", "Available resources", new QWidget);
    canvas.resize(1100, 670);
    canvas.show();
    auto *fit = canvas.findChild<QPushButton *>("sparseResourcesFitGraph");
    const auto *view = canvas.findChild<QGraphicsView *>();
    QVERIFY(fit && view);
    canvas.setGraph({}, {});
    fit->click();
    QCOMPARE(view->transform(), QTransform());
    QVERIFY(!canvas.snapshot().value("notice").toString().isEmpty());

    canvas.setGraph(resourceGroup("computer", 0, 1), {});
    fit->click();
    QCOMPARE(columnCount(visibleGroup(*view, {})), 1);
    const QRect card = view->mapFromScene(visibleGroup(*view, {}).first()->sceneBoundingRect()).boundingRect();
    QVERIFY(view->viewport()->rect().contains(card));
    QCOMPARE(view->transform().m11(), 1.0);
}

void ResourceCanvasLayoutTest::fullFitCanShowDenseCompactInventory()
{
    ResourceCanvas canvas("denseFit", "Resources", "Available resources", new QWidget);
    canvas.resize(390, 550);
    canvas.show();
    canvas.setGraph(resourceGroup("container", 0, 400), {});
    auto *fit = canvas.findChild<QPushButton *>("denseFitFitGraph");
    auto *view = canvas.findChild<QGraphicsView *>();
    QVERIFY(fit && view);
    QVERIFY(view->transform().m11() >= 0.9);
    fit->click();
    QVERIFY(view->transform().m11() > 0);
    QVERIFY(view->transform().m11() < 0.01);
    const auto bounds = groupBounds(visibleGroup(*view, {}));
    QVERIFY(view->viewport()->rect().contains(view->mapFromScene(bounds).boundingRect()));
}

void ResourceCanvasLayoutTest::resetLayoutUpdatesRelations()
{
    ResourceCanvas canvas("resetRelations", "Resources", "Related resources", new QWidget);
    canvas.resize(1100, 670);
    canvas.show();
    canvas.setGraph({{"network", "network", "Network", {}, "Ready", 0},
        {"container", "container", "Container", {}, "Ready", 1}},
        {{"network", "container", "Attachment", true}});

    auto *view = canvas.findChild<QGraphicsView *>();
    auto *reset = canvas.findChild<QPushButton *>("resetRelationsResetLayout");
    QVERIFY(view && reset);
    const ResourceLinkItem *link = nullptr;
    for (const auto *item : view->scene()->items()) {
        if (auto *candidate = dynamic_cast<const ResourceLinkItem *>(item))
            link = candidate;
    }
    QVERIFY(link);
    const auto original = link->path();
    auto *container = visibleGroup(*view, "container").first();
    container->moveBy(45, 80);
    QVERIFY(link->path() != original);
    reset->click();
    QCOMPARE(link->path(), original);
}

void ResourceCanvasLayoutTest::fullyPinnedGroupsKeepSpaceAvailable()
{
    using namespace dockpipe::ui;
    const QSizeF cardSize(266, 132);
    CanvasFlowGroup first;
    first.cards = QVector<CanvasFlowCard>(7, CanvasFlowCard{cardSize, std::nullopt});
    CanvasFlowGroup pinned;
    for (int i = 0; i < 15; ++i)
        pinned.cards.append({cardSize, QPointF(1300, i * 150)});
    CanvasFlowGroup last;
    last.cards.append({cardSize, std::nullopt});

    const auto positions = arrangeCanvasFlow({first, pinned, last}, 900, QSizeF(42, 46));
    QCOMPARE(positions.at(1).first(), QPointF(1300, 0));
    QCOMPARE(positions.at(2).first(), QPointF(308, 0));
}

void ResourceCanvasLayoutTest::runStagesFollowTheirOrderWhenWrapped()
{
    ResourceCanvas canvas("runLayout", "Workflow Runs", "Workflow, task, and process", new QWidget);
    QVector<ResourceNode> nodes{{"workflow", "workflow", "Build", {}, "Running", 0},
        {"task", "task", "Build task", {}, "Running", 1},
        {"process", "process", "Process 42", {}, "Running", 2}};
    const QVector<ResourceEdge> edges{{"workflow", "task", "Task"}, {"task", "process", "Process", true}};

    canvas.resize(1100, 670);
    canvas.show();
    canvas.setGraph(nodes, edges);
    const auto *view = canvas.findChild<QGraphicsView *>();
    QVERIFY(view);
    const auto wide = positions(visibleGroup(*view, {}));
    QVERIFY(wide.value("workflow").x() < wide.value("task").x());
    QVERIFY(wide.value("task").x() < wide.value("process").x());

    canvas.resize(390, 670);
    const auto compact = positions(visibleGroup(*view, {}));
    QVERIFY(compact.value("workflow").y() < compact.value("task").y());
    QVERIFY(compact.value("task").y() < compact.value("process").y());

    for (const auto *item : view->scene()->items()) {
        const auto *edge = dynamic_cast<const ResourceLinkItem *>(item);
        if (!edge || edge->toolTip() != "Process")
            continue;

        QVERIFY(edge->isVisible());
        const auto start = edge->path().elementAt(0);
        const auto end = edge->path().elementAt(3);
        QCOMPARE(start.x, end.x);
        QVERIFY(start.y < end.y);
        return;
    }
    QFAIL("Missing process relationship.");
}

void ResourceCanvasLayoutTest::workflowEditorWrapsUnsavedStepsAndPreservesSavedPositions()
{
    const QJsonObject step{{"id", "setup"}, {"kind", "host"}, {"cmd", "echo setup"}};
    const QJsonObject task{{"id", "task"}, {"kind", "host"}, {"cmd", "echo task"}};
    const QJsonObject parallel{{"group", QJsonObject{{"mode", "async"}, {"tasks", QJsonArray{task}}}}};
    const QJsonObject final{{"id", "final"}, {"kind", "host"}, {"cmd", "echo final"}};
    const QJsonObject document{{"steps", QJsonArray{step, parallel, final}}};
    WorkflowCanvas canvas;
    canvas.resize(1100, 670);
    canvas.show();
    canvas.setDocument(document);

    const auto wide = canvas.positions();
    QCOMPARE(wide.value("0").toArray().at(1), wide.value("2").toArray().at(1));
    canvas.setLayoutWidth(760);
    QVERIFY(canvas.positions().value("2").toArray().at(1).toDouble() > wide.value("2").toArray().at(1).toDouble());
    canvas.setLayoutWidth(-1);
    QCOMPARE(canvas.positions(), wide);
    canvas.resize(390, 670);
    const auto compact = canvas.positions();
    QCOMPARE(compact.value("0").toArray().at(0), compact.value("2").toArray().at(0));
    QVERIFY(compact.value("2").toArray().at(1).toDouble() > compact.value("1").toArray().at(1).toDouble());
    const QJsonArray selected{"steps", "1", "group", "tasks", "0"};
    canvas.selectPath(selected);
    for (const auto *item : canvas.scene()->selectedItems()) {
        QVERIFY(item->parentItem());
        QVERIFY(item->parentItem()->sceneBoundingRect().contains(item->sceneBoundingRect()));
    }

    const QJsonArray manual{470, 350};
    canvas.restorePositions({{"2", manual}});
    canvas.resize(1100, 670);
    canvas.setDocument(document);
    QCOMPARE(canvas.positions().value("2").toArray(), manual);
    QCOMPARE(canvas.selectedPath(), selected);
    QCOMPARE(canvas.savedPositions().size(), 1);

    canvas.resetLayout();
    QCOMPARE(canvas.positions(), wide);
    QVERIFY(canvas.savedPositions().isEmpty());
    QCOMPARE(canvas.selectedPath(), selected);
}

void ResourceCanvasLayoutTest::workflowEditorDoesNotReuseAnAmbiguousSlot()
{
    const QJsonObject firstTask{{"id", "first"}};
    const QJsonObject secondTask{{"id", "second"}};
    const QJsonObject first{{"group", QJsonObject{{"tasks", QJsonArray{firstTask}}}}};
    const QJsonObject second{{"group", QJsonObject{{"tasks", QJsonArray{secondTask}}}}};
    WorkflowCanvas canvas;
    canvas.setDocument({{"steps", QJsonArray{first, second}}});
    canvas.selectPath({"steps", "0"});
    canvas.restorePositions({{"0", QJsonArray{720, 180}}});
    canvas.setDocument({{"steps", QJsonArray{second, first}}});

    QVERIFY(canvas.selectedPath().isEmpty());
    QVERIFY(canvas.savedPositions().isEmpty());
}

void ResourceCanvasLayoutTest::workflowEditorMigratesLegacyLayoutPositions()
{
    WorkflowCanvas canvas;
    canvas.resize(390, 670);
    canvas.show();
    canvas.setDocument({{"steps", QJsonArray{QJsonObject{{"id", "one"}}, QJsonObject{{"id", "two"}},
        QJsonObject{{"id", "three"}}}}});
    const QJsonArray manuallyMoved{458, 219};
    const QJsonArray oldDefault{372, 90};
    const QJsonObject legacy{{"0", manuallyMoved}, {"1", oldDefault}, {"2", QJsonArray{704, 90}}};
    canvas.restorePositions(legacy, WorkflowCanvas::PositionFormat::LegacySnapshot);
    QCOMPARE(canvas.savedPositions(), (QJsonObject{{"0", manuallyMoved}}));
    const auto current = canvas.positions();
    const auto second = current.value("1").toArray();
    const auto third = current.value("2").toArray();
    QVERIFY(second != oldDefault);
    QCOMPARE(second.at(0), third.at(0));
    QVERIFY(second.at(1).toDouble() < third.at(1).toDouble());
    canvas.restorePositions({{"1", oldDefault}});
    QCOMPARE(canvas.savedPositions().value("1").toArray(), oldDefault);
}

QTEST_MAIN(ResourceCanvasLayoutTest)
#include "ResourceCanvasLayoutTest.moc"
