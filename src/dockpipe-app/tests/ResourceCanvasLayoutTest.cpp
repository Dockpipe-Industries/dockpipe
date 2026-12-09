#include "ResourceCanvas.h"
#include "ResourceLinkItem.h"
#include "WorkflowCanvas.h"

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
    void thresholdFiltersAndRefreshPreserveManualPlacement();
    void environmentsKeepAccessGroupsAndLocalComputer();
    void sparseAndEmptyCanvasesFit();
    void runStagesFollowTheirOrderWhenWrapped();
    void workflowEditorWrapsUnsavedStepsAndPreservesSavedPositions();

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

QTEST_MAIN(ResourceCanvasLayoutTest)
#include "ResourceCanvasLayoutTest.moc"
