#include "ProjectFilesWidget.h"
#include "ResponsiveWidth.h"
#include "WorkspaceFilesTestSupport.h"
#include "WorkspaceGraphWidget.h"
#include "WorkspaceGraphPage.h"
#include "WorkspaceGraphTimestamp.h"
#include "WorkspaceGraphReader.h"
#include "WorkspaceGraphNode.h"
#include "WorkspacePackageManager.h"
#include "Theme.h"
#include <QAction>
#include <QApplication>
#include <QDir>
#include <QFile>
#include <QGraphicsItem>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLayout>
#include <QPointer>
#include <QScreen>
#include <QPushButton>
#include <QSignalSpy>
#include <QEventLoop>
#include <QTimer>
#include <QScopeGuard>
#include <QStackedWidget>
#include <QStyle>
#include <QTemporaryDir>
#include <QTest>
#include <QTreeView>
#include <filesystem>

class ProjectFilesGraphTest final : public QObject {
    Q_OBJECT
private slots:
    void builtInGraphDoesNotLoadPackage();
    void compactGraphControlsFit();
    void embeddedGraphSurvivesRendererSwitches();
    void constellationGraph_data();
    void constellationGraph();
    void pendingLayoutDoesNotSurviveNavigationOrDestruction();
    void readerSecurityAndCursor();
    void timestampCountPreservesFullRange();
    void submillisecondTimestampChangeInvalidatesCursor();
    void boundedPagesProjectionAndDrone();
    void cancelledReaderDiscardsStaleReply();
    void admittedPreviewAndRemoteRejection();
    void admittedReaderUsesTrustedCli();
    void graphButtonFitsTextAndLargerFonts_data();
    void graphButtonFitsTextAndLargerFonts();
};

static bool writeFile(const QString &path)
{
    QFile file(path);
    return file.open(QIODevice::WriteOnly) && file.write("example\n") == 8;
}

void ProjectFilesGraphTest::compactGraphControlsFit()
{
    QTemporaryDir root;
    QVERIFY(root.isValid());
    WorkspaceGraphWidget graph(root.path(), root.path());
    graph.resize(390, 680);
    graph.show();
    QTRY_COMPARE(graph.width(), 390);

    for (const auto *name : {"closeWorkspaceGraph", "graph2D", "graph3D", "graphRoot", "graphOptions"}) {
        auto *button = graph.findChild<QPushButton *>(name);
        QVERIFY(button);
        QTRY_VERIFY(graph.rect().contains(QRect(button->mapTo(&graph, QPoint()), button->size())));
        QVERIFY(button->height() >= dockpipe::ui::touchTarget);
    }

    graph.setSpatial(true);
    auto *rotate = graph.findChild<QPushButton *>("graphRotate");
    auto *reset = graph.findChild<QPushButton *>("graphResetCamera");
    QVERIFY(rotate && reset);
    for (auto *button : {rotate, reset}) {
        QTRY_VERIFY(button->isVisible());
        QTRY_VERIFY(graph.rect().contains(QRect(button->mapTo(&graph, QPoint()), button->size())));
        QVERIFY(button->height() >= dockpipe::ui::touchTarget);
    }

    graph.resize(1100, 680);
    auto *graphMode = graph.findChild<QPushButton *>("graph2D");
    auto *explorerMode = graph.findChild<QPushButton *>("graph3D");
    QTRY_COMPARE(graphMode->mapTo(&graph, QPoint()).y(), explorerMode->mapTo(&graph, QPoint()).y());
    QVERIFY(graph.spatial());
}

void ProjectFilesGraphTest::builtInGraphDoesNotLoadPackage()
{
    QTemporaryDir root;
    QTemporaryDir other;
    QVERIFY(root.isValid() && other.isValid());
    ProjectFilesWidget files;
    files.resize(1200, 760);
    QVERIFY(FilesTest::setRoot(files, root.path()));
    files.applyCockpitSettings(CockpitSettings{false});
    files.show();
    auto *button = files.findChild<QPushButton *>("openWorkspaceGraph");
    auto *tree = files.findChild<QTreeView *>("fileTree");
    QVERIFY(button && tree && button->isEnabled());
    QVERIFY(!WorkspacePackageManager::instance().ready());
    QTest::mouseClick(button, Qt::LeftButton);
    QPointer<WorkspaceGraphWidget> graph = files.findChild<WorkspaceGraphWidget *>();
    QVERIFY(graph && graph->isVisible() && !tree->isVisible());
    QTRY_VERIFY(!graph->busy());
    QVERIFY(!WorkspacePackageManager::instance().ready());
    QVERIFY(!WorkspacePackageManager::instance().busy());
    files.applyCockpitSettings(CockpitSettings{false});
    QVERIFY(graph && graph->isVisible());
    files.closeGraph();
    QTRY_VERIFY(graph.isNull());
    QVERIFY(tree->isVisible() && button->isEnabled());
    files.openGraph();
    QVERIFY(FilesTest::setRoot(files, other.path()));
    QTRY_VERIFY(!files.findChild<WorkspaceGraphWidget *>());
    files.openGraph();
    files.hide();
    QTRY_VERIFY(!WorkspaceGraphReader::helperActive());
    QTRY_VERIFY(!files.findChild<WorkspaceGraphWidget *>());
}

void ProjectFilesGraphTest::embeddedGraphSurvivesRendererSwitches()
{
    QTemporaryDir root;
    QVERIFY(root.isValid());
    QFile file(root.filePath("example.json"));
    QVERIFY(file.open(QIODevice::WriteOnly));
    file.write("{\"example\":true}\n");
    file.close();
    QStackedWidget host;
    ProjectFilesWidget files;
    host.addWidget(&files);
    host.addWidget(new QWidget);
    host.resize(1200, 800);
    QVERIFY(FilesTest::setRoot(files, root.path()));
    host.show();
    QVERIFY(QTest::qWaitForWindowExposed(&host));
    files.openGraph();
    QPointer<WorkspaceGraphWidget> graph = files.findChild<WorkspaceGraphWidget *>();
    QVERIFY(graph);
    QTRY_VERIFY(!graph->busy());
    graph->findChild<QPushButton *>("graph3D")->click();
    QTest::qWait(400);
    QVERIFY(graph);
    QVERIFY(graph->isVisible());
    QVERIFY(graph->spatial());
    auto *view = static_cast<WorkspaceGraphView *>(graph->canvas());
    view->setHardwareAcceleration(false);
    QTest::qWait(50);
    QVERIFY(graph && graph->spatial());
    QVERIFY(!view->hardwareAccelerated());
    view->setHardwareAcceleration(true);
    QTest::qWait(300);
    QVERIFY(graph && graph->isVisible());
    qInfo() << "Embedded graph renderer:" << view->rendererDescription();
    graph->findChild<QPushButton *>("graph2D")->click();
    QTest::qWait(100);
    QVERIFY(graph);
    QVERIFY(graph->isVisible());
    QVERIFY(!graph->spatial());
    for (int cycle = 0; cycle < 3; ++cycle) {
        graph->setSpatial(true);
        QTest::qWait(300);
        QVERIFY(graph && graph->isVisible());
        graph->setSpatial(false);
        QTest::qWait(50);
        QVERIFY(graph && graph->isVisible());
    }
    host.setCurrentIndex(1);
    QTRY_VERIFY(graph.isNull());
    QTRY_VERIFY(!WorkspaceGraphReader::helperActive());
}

void ProjectFilesGraphTest::constellationGraph_data()
{
    QTest::addColumn<QString>("theme");
    QTest::newRow("dark") << QString("dark");
    QTest::newRow("light") << QString("light");
}

void ProjectFilesGraphTest::constellationGraph()
{
    QFETCH(QString, theme);
    previewDockpipeLauncherTheme(*qApp, theme == "light" ? LauncherThemeMode::Light : LauncherThemeMode::Dark);
    QTemporaryDir root;
    QVERIFY(root.isValid());
    QDir directory(root.path());
    const QStringList folders{"assets", "docs", "src", "tests"};
    const QStringList names{"overview.md", "settings.json", "index.ts", "app.cpp", "theme.css", "page.html", "build.yml", "layout.tsx"};
    for (const auto &folder : folders) {
        QVERIFY(directory.mkdir(folder));
        for (const auto &name : names)
            QVERIFY(writeFile(directory.filePath(folder + '/' + name)));
    }
    QVERIFY(writeFile(directory.filePath("README.md")));
    QVERIFY(writeFile(directory.filePath("package.json")));
    WorkspaceGraphWidget graph(root.path(), root.path());
    graph.resize(1180, 780);
    graph.show();
    QTRY_VERIFY(!graph.busy());
    for (const auto &folder : folders) {
        graph.expand(directory.filePath(folder));
        QTRY_VERIFY(!graph.busy());
    }
    auto *view = static_cast<WorkspaceGraphView *>(graph.canvas());
    QVERIFY(view->constellation());
    QVERIFY(!graph.spatial());
    QMap<QString, WorkspaceGraphNode *> nodes;
    bool hasDepth = false;
    for (auto *item : view->scene()->items()) {
        if (auto *node = dynamic_cast<WorkspaceGraphNode *>(item)) {
            nodes.insert(node->data(0).toString(), node);
            QVERIFY(node->property("workspaceGraphNode").toBool());
            hasDepth = hasDepth || std::abs(node->property("graphPosition").value<QVector3D>().y()) > 20;
        }
    }
    QCOMPARE(nodes.size(), 39);
    QVERIFY(hasDepth);
    auto *sample = nodes.value(directory.filePath("src/app.cpp"));
    QVERIFY(sample);
    const QVector3D world = sample->property("graphPosition").value<QVector3D>();
    const QPointF beforeOrbit = sample->pos();
    view->orbit(30, 10);
    QVERIFY(QLineF(beforeOrbit, sample->pos()).length() > 1);
    QCOMPARE(sample->property("graphPosition").value<QVector3D>(), world);
    view->scene()->clearSelection();
    view->fitInView(view->scene()->itemsBoundingRect().adjusted(-40, -40, 40, 40), Qt::KeepAspectRatio);
    const QString images = qEnvironmentVariable("DOCKPIPE_GRAPH_TEST_IMAGES");
    if (!images.isEmpty()) {
        QVERIFY(QDir().mkpath(images));
        QVERIFY(graph.grab().save(QDir(images).filePath("workspace-graph-constellation-" + theme + ".png")));
    }
    graph.selectPath(directory.filePath("src/app.cpp"));
    QVERIFY(sample->opacity() > nodes.value(directory.filePath("docs/overview.md"))->opacity());
    const QPointF arranged = sample->pos();
    graph.setSpatial(true);
    QVERIFY(!view->constellation());
    graph.setSpatial(false);
    QVERIFY(view->constellation());
    QVERIFY(QLineF(sample->pos(), arranged).length() < 0.01);
    graph.close();
    resetDockpipeLauncherThemePreview(*qApp);
}

void ProjectFilesGraphTest::pendingLayoutDoesNotSurviveNavigationOrDestruction()
{
    QTemporaryDir root;
    QTemporaryDir other;
    QVERIFY(root.isValid() && other.isValid());
    for (int index = 0; index < 100; ++index)
        QVERIFY(writeFile(QDir(root.path()).filePath(QString("file-%1.txt").arg(index))));
    QVERIFY(writeFile(other.filePath("replacement.txt")));
    QVERIFY(QDir(root.path()).mkdir("branch"));
    const QString branch = root.filePath("branch");
    QVERIFY(writeFile(QDir(branch).filePath("child.txt")));
    auto *graph = new WorkspaceGraphWidget(root.path(), root.path());
    graph->show();
    QTRY_VERIFY(!graph->busy());
    QAction *reset = nullptr;
    for (auto *action : graph->findChildren<QAction *>()) {
        if (action->text() == "Reset layout")
            reset = action;
    }
    QVERIFY(reset);
    // No event processing between requests: one active solve and the latest
    // replacement must remain pending even if the worker finishes immediately.
    reset->trigger();
    QVERIFY(graph->busy());
    reset->trigger();
    reset->trigger();
    graph->navigate(branch);
    QTRY_VERIFY(!graph->busy());
    QCOMPARE(graph->nodeCount(), 2);
    QVERIFY(graph->hasPath(QDir(branch).filePath("child.txt")));
    for (auto *item : graph->canvas()->scene()->items()) {
        if (auto *node = dynamic_cast<WorkspaceGraphNode *>(item))
            QVERIFY(node->property("graphPosition").isValid());
    }
    reset->trigger();
    QVERIFY(graph->busy());
    graph->setSpatial(true);
    graph->collapse(branch);
    QTRY_VERIFY(!graph->busy());
    QCOMPARE(graph->nodeCount(), 1);
    graph->setSpatial(false);
    reset->trigger();
    QVERIFY(graph->busy());
    // Destruction must disconnect completion without waiting for the solver.
    delete graph;
    QTRY_VERIFY(!WorkspaceGraphReader::helperActive());
    WorkspaceGraphWidget replacement(other.path(), other.path());
    replacement.show();
    QTRY_VERIFY(!replacement.busy());
    QVERIFY(replacement.hasPath(other.filePath("replacement.txt")));
    QCOMPARE(replacement.nodeCount(), 2);
}

// Exercise the active UI adapter, including its core admission transport.
static QJsonObject readGraphPage(const QJsonObject &request)
{
    WorkspaceGraphReader reader;
    QEventLoop loop;
    QTimer deadline;
    deadline.setSingleShot(true);
    QJsonObject response{{"error", "Graph fixture timed out."}};
    QObject::connect(&reader, &WorkspaceGraphReader::completed, &loop,
        [&](quint64, const QJsonObject &page) {
            response = page;
            loop.quit();
        });
    QObject::connect(&deadline, &QTimer::timeout, &loop, &QEventLoop::quit);
    deadline.start(5000);
    reader.request(1, request);
    if (reader.busy())
        loop.exec();
    return response;
}

void ProjectFilesGraphTest::readerSecurityAndCursor()
{
    QTemporaryDir root;
    QVERIFY(root.isValid());
    QDir directory(root.path());
    QVERIFY(directory.mkpath("nested/deep"));
    QVERIFY(directory.mkdir(".git"));
    QVERIFY(writeFile(directory.filePath("README.md")));
    QVERIFY(writeFile(directory.filePath(".settings")));
    QVERIFY(writeFile(directory.filePath("nested/deep/hidden.txt")));
    const auto read = [&](const QString &path, int limit, const QString &after = {}, const QString &stamp = {}) {
        return readGraphPage({{"root", root.path()}, {"directory", path},
            {"limit", limit}, {"after", after}, {"stamp", stamp}, {"hidden", true}});
    };
    const auto first = read(root.path(), 2);
    QVERIFY(!first.contains("error"));
    QCOMPARE(first.value("entries").toArray().size(), 2);
    QVERIFY(first.value("more").toBool());
    QVERIFY(!QJsonDocument(first).toJson().contains("hidden.txt"));
    const auto second = read(root.path(), 2, first.value("after").toString(), first.value("stamp").toString());
    QVERIFY(!second.contains("error"));
    QCOMPARE(second.value("entries").toArray().size(), 1);
    QVERIFY(read(directory.filePath(".."), 2).contains("error"));
    QVERIFY(read(directory.filePath(".git"), 2).contains("error"));
    QVERIFY(read(root.path(), 151).contains("error"));
    QVERIFY(read(directory.filePath("missing"), 2).contains("error"));
    const auto nativeDirectory = std::filesystem::u8path(root.path().toUtf8().constData());
    const auto timestamp = std::filesystem::last_write_time(nativeDirectory);
    QVERIFY(QFile::rename(directory.filePath("README.md"), directory.filePath("RENAMED.md")));
    std::filesystem::last_write_time(nativeDirectory, timestamp);
    QVERIFY(read(root.path(), 2, first.value("after").toString(), first.value("stamp").toString()).contains("error"));
#ifdef Q_OS_UNIX
    QVERIFY(QFile::link(root.path(), directory.filePath("cycle")));
    QVERIFY(QFile::link(directory.filePath("missing-target"), directory.filePath("broken")));
    QVERIFY(read(directory.filePath("cycle"), 2).contains("error"));
    int links = 0;
    for (const auto &entry : read(root.path(), 150).value("entries").toArray()) {
        if (entry.toObject().value("kind") == "link")
            ++links;
    }
    QCOMPARE(links, 2);
#endif
    const auto preview = readGraphPage({{"operation", "preview"},
        {"root", root.path()}, {"path", directory.filePath("../outside")}});
    QVERIFY(preview.contains("error"));
}

void ProjectFilesGraphTest::timestampCountPreservesFullRange()
{
    using WorkspaceGraphTimestamp::decimalCount;
    QCOMPARE(decimalCount(qint64(0)), QString("0"));
    QCOMPARE(decimalCount(qint64(-1)), QString("-1"));
    QCOMPARE(decimalCount(std::numeric_limits<qint64>::max()), QString("9223372036854775807"));
    QCOMPARE(decimalCount(std::numeric_limits<qint64>::min()), QString("-9223372036854775808"));
#if defined(__SIZEOF_INT128__)
    using WideCount = __int128;
    const WideCount beyond64 = static_cast<WideCount>(std::numeric_limits<quint64>::max()) + 1;
    QCOMPARE(decimalCount(beyond64), QString("18446744073709551616"));
    QCOMPARE(decimalCount(-beyond64), QString("-18446744073709551616"));
    QCOMPARE(decimalCount(std::numeric_limits<WideCount>::max()),
        QString("170141183460469231731687303715884105727"));
    QCOMPARE(decimalCount(std::numeric_limits<WideCount>::min()),
        QString("-170141183460469231731687303715884105728"));
#endif
}

void ProjectFilesGraphTest::submillisecondTimestampChangeInvalidatesCursor()
{
    QTemporaryDir root;
    QVERIFY(root.isValid());
    QVERIFY(writeFile(QDir(root.path()).filePath("first.txt")));
    QVERIFY(writeFile(QDir(root.path()).filePath("second.txt")));
    const auto directory = std::filesystem::u8path(root.path().toUtf8().constData());
    using Clock = std::filesystem::file_time_type;
    using Duration = Clock::duration;
    const auto original = std::filesystem::last_write_time(directory);
    const auto milliseconds = std::chrono::duration_cast<std::chrono::milliseconds>(original.time_since_epoch());
    const auto aligned = Clock(std::chrono::duration_cast<Duration>(milliseconds))
        + std::chrono::duration_cast<Duration>(std::chrono::microseconds(100));
    std::filesystem::last_write_time(directory, aligned);
    const auto before = std::filesystem::last_write_time(directory);
    const QJsonObject request{{"root", root.path()}, {"directory", root.path()}, {"limit", 1}};
    const auto first = readGraphPage(request);
    QVERIFY(!first.contains("error"));
    QVERIFY(first.value("more").toBool());
    QJsonObject next = request;
    next.insert("after", first.value("after"));
    next.insert("stamp", first.value("stamp"));
    QVERIFY(!readGraphPage(next).contains("error"));
    std::filesystem::last_write_time(directory,
        before + std::chrono::duration_cast<Duration>(std::chrono::microseconds(1)));
    const auto after = std::filesystem::last_write_time(directory);
    QVERIFY2(after != before, "The temporary filesystem must retain a one-microsecond timestamp change.");
    QCOMPARE(std::chrono::duration_cast<std::chrono::milliseconds>(before.time_since_epoch()).count(),
        std::chrono::duration_cast<std::chrono::milliseconds>(after.time_since_epoch()).count());
    QVERIFY(readGraphPage(next).contains("error"));
}

void ProjectFilesGraphTest::cancelledReaderDiscardsStaleReply()
{
    QTemporaryDir root;
    QVERIFY(root.isValid());
    WorkspaceGraphReader reader;
    QSignalSpy replies(&reader, &WorkspaceGraphReader::completed);
    const QJsonObject request{{"root", root.path()}, {"directory", root.path()}, {"limit", 5}};
    reader.request(1, request);
    reader.cancel();
    QTRY_VERIFY(!reader.busy());
    QCOMPARE(replies.size(), 0);
    reader.request(2, request);
    reader.request(3, request);
    QTRY_VERIFY(!reader.busy());
    QCOMPARE(replies.size(), 1);
    QCOMPARE(replies.first().first().toULongLong(), quint64(3));
    QVERIFY(!replies.first().at(1).toJsonObject().contains("error"));
    QTRY_VERIFY(!WorkspaceGraphReader::helperActive());
}

void ProjectFilesGraphTest::admittedPreviewAndRemoteRejection()
{
    QTemporaryDir root;
    QVERIFY(root.isValid());
    QFile file(root.filePath("preview.txt"));
    QVERIFY(file.open(QIODevice::WriteOnly));
    QCOMPARE(file.write(QByteArray(9000, 'a')), qint64(9000));
    file.close();
    const QJsonObject request{{"operation", "preview"}, {"root", root.path()},
        {"path", file.fileName()}};
    const auto preview = readGraphPage(request);
    QVERIFY2(!preview.contains("error"), qPrintable(preview.value("error").toString()));
    QCOMPARE(preview.value("text").toString().size(), 8192);
    QVERIFY(preview.value("truncated").toBool());
    auto remote = request;
    remote.insert("target", QJsonObject{{"node", "missing-worker"}});
    QVERIFY(readGraphPage(remote).contains("error"));
    QVERIFY(file.open(QIODevice::WriteOnly));
    QVERIFY(file.resize(1024 * 1024 + 1));
    file.close();
    QVERIFY(readGraphPage(request).contains("error"));
}

void ProjectFilesGraphTest::admittedReaderUsesTrustedCli()
{
#ifndef Q_OS_UNIX
    QSKIP("The fake CLI executable fixture requires a POSIX shell.");
#else
    QTemporaryDir root;
    QVERIFY(root.isValid());
    const QString program = root.filePath("fake-dockpipe");
    const QString log = root.filePath("request.json");
    QFile executable(program);
    QVERIFY(executable.open(QIODevice::WriteOnly));
    executable.write("#!/bin/sh\n"
        "test \"$1\" = files && test \"$2\" = --request && test \"$3\" = - || exit 9\n"
        "cat > \"$DOCKPIPE_GRAPH_REQUEST_LOG\"\n"
        "printf '%s' '{\"schema\":\"dockpipe.files/v1\",\"path\":\".\",\"revision\":\"captured-revision\",\"entries\":[{\"name\":\"admitted.txt\",\"kind\":\"file\",\"size_bytes\":\"42\"}],\"more\":true,\"after\":\"admitted.txt\"}'\n");
    executable.close();
    QVERIFY(executable.setPermissions(QFile::ReadOwner | QFile::WriteOwner | QFile::ExeOwner));
    const QByteArray previousBinary = qgetenv("DOCKPIPE_BIN");
    const QByteArray previousLog = qgetenv("DOCKPIPE_GRAPH_REQUEST_LOG");
    const auto restore = qScopeGuard([&] {
        if (previousBinary.isNull())
            qunsetenv("DOCKPIPE_BIN");
        else
            qputenv("DOCKPIPE_BIN", previousBinary);
        if (previousLog.isNull())
            qunsetenv("DOCKPIPE_GRAPH_REQUEST_LOG");
        else
            qputenv("DOCKPIPE_GRAPH_REQUEST_LOG", previousLog);
    });
    qputenv("DOCKPIPE_BIN", program.toUtf8());
    qputenv("DOCKPIPE_GRAPH_REQUEST_LOG", log.toUtf8());
    const auto page = readGraphPage({{"root", root.path()}, {"directory", root.path()},
        {"limit", 3}, {"after", "before.txt"}, {"stamp", "reviewed-revision"}, {"hidden", false}});
    QVERIFY2(!page.contains("error"), qPrintable(page.value("error").toString()));
    QCOMPARE(page.value("stamp").toString(), QString("captured-revision"));
    QCOMPARE(page.value("entries").toArray().first().toObject().value("size_bytes").toString(), QString("42"));
    QVERIFY(page.value("more").toBool());
    QFile recorded(log);
    QVERIFY(recorded.open(QIODevice::ReadOnly));
    const auto envelope = QJsonDocument::fromJson(recorded.readAll()).object();
    QCOMPARE(envelope.value("root").toString(), root.path());
    const auto operation = envelope.value("request").toObject();
    QCOMPARE(operation.value("action").toString(), QString("list"));
    QCOMPARE(operation.value("path").toString(), QString("."));
    QCOMPARE(operation.value("revision").toString(), QString("reviewed-revision"));
    QCOMPARE(operation.value("limit").toInt(), 3);
    QCOMPARE(operation.value("after").toString(), QString("before.txt"));
    QVERIFY(!operation.value("hidden").toBool());

    QVERIFY(executable.open(QIODevice::WriteOnly | QIODevice::Truncate));
    executable.write("#!/bin/sh\ncat >/dev/null\nexec sleep 30\n");
    executable.close();
    WorkspaceGraphReader timedReader(nullptr, 30);
    QSignalSpy timedReplies(&timedReader, &WorkspaceGraphReader::completed);
    timedReader.request(7, {{"root", root.path()}, {"directory", root.path()}, {"limit", 3}});
    QTRY_COMPARE(timedReplies.size(), 1);
    QVERIFY(timedReplies.first().at(1).toJsonObject().value("error").toString().contains("timed out"));
    QTRY_VERIFY(!timedReader.busy());
    QTRY_VERIFY(!WorkspaceGraphReader::helperActive());
    QCOMPARE(timedReplies.size(), 1);
#endif
}

void ProjectFilesGraphTest::boundedPagesProjectionAndDrone()
{
    QTemporaryDir root;
    QVERIFY(root.isValid());
    QDir directory(root.path());
    QVERIFY(directory.mkpath("branch/deep"));
    for (int index = 0; index < 25; ++index)
        QVERIFY(writeFile(directory.filePath(QString("file-%1.txt").arg(index, 2, 10, QChar('0')))));
    WorkspaceGraphWidget graph(root.path(), root.path(), nullptr, {5, 12});
    graph.resize(1200, 800);
    graph.show();
    QTRY_VERIFY(!graph.busy());
    QVERIFY(graph.nodeCount() <= 6);
    QVERIFY(graph.hasMore(root.path()));
    graph.expand(directory.filePath("branch"));
    QTRY_VERIFY(!graph.busy());
    QVERIFY(graph.hasPath(directory.filePath("branch/deep")));
    graph.collapse(directory.filePath("branch"));
    QVERIFY(!graph.hasPath(directory.filePath("branch/deep")));
    graph.loadMore(root.path());
    QTRY_VERIFY(!graph.busy());
    QVERIFY(graph.nodeCount() <= 12);
    graph.loadMore(root.path());
    QTRY_VERIFY(!graph.busy());
    QVERIFY(graph.nodeCount() <= 12);
    QVERIFY(!graph.hasPath(directory.filePath("branch/deep")));
    QGraphicsItem *rootItem = nullptr;
    for (auto *item : graph.canvas()->scene()->items()) {
        if (item->data(0).toString() == root.path())
            rootItem = item;
    }
    QVERIFY(rootItem);
    rootItem->setPos(QPointF(35, 57));
    const int loaded = graph.nodeCount();
    graph.setSpatial(true);
    QVERIFY(!graph.findChild<QAction *>("openGraphFlight"));
    QVERIFY(!graph.findChild<QAction *>("enableAppBillboards"));
    QCOMPARE(graph.nodeCount(), loaded);
    QVERIFY(!graph.busy() && !WorkspaceGraphReader::helperActive());
    QVERIFY(!(rootItem->flags() & QGraphicsItem::ItemIsMovable));
    const QPointF projected = rootItem->pos();
    graph.findChild<QPushButton *>("graphRotate")->click();
    QVERIFY(rootItem->pos() != projected);
    graph.selectPath(directory.filePath("branch"));
    QTest::qWait(400);
    QVERIFY(!graph.canvas()->viewport()->grab().isNull());
    const QString images = qEnvironmentVariable("DOCKPIPE_GRAPH_TEST_IMAGES");
    if (!images.isEmpty()) {
        QVERIFY(QDir().mkpath(images));
        QVERIFY(graph.screen()->grabWindow(graph.winId()).save(QDir(images).filePath("workspace-graph-3d-drone.png")));
    }
    qInfo() << "Graph renderer:" << static_cast<WorkspaceGraphView *>(graph.canvas())->rendererDescription();
    QVERIFY(!graph.busy());
    graph.setSpatial(false);
    QVERIFY(QLineF(rootItem->pos(), QPointF(35, 57)).length() < 0.01);
    QVERIFY(rootItem->flags() & QGraphicsItem::ItemIsMovable);
    graph.navigate(directory.filePath("branch"));
    QTRY_VERIFY(!graph.busy());
    QVERIFY(graph.hasPath(directory.filePath("branch/deep")));
    graph.hide();
    QTRY_VERIFY(!WorkspaceGraphReader::helperActive());
}

void ProjectFilesGraphTest::graphButtonFitsTextAndLargerFonts_data()
{
    QTest::addColumn<QString>("theme");
    QTest::newRow("dark") << QString("dark");
    QTest::newRow("light") << QString("light");
}

void ProjectFilesGraphTest::graphButtonFitsTextAndLargerFonts()
{
    QFETCH(QString, theme);
    QFile shared(":/theme/dockpipe.qss");
    QFile companion(":/theme/dockpipe-" + theme + ".qss");
    QVERIFY(shared.open(QIODevice::ReadOnly));
    QVERIFY(companion.open(QIODevice::ReadOnly));
    qApp->setStyleSheet(QString());
    qApp->setPalette(qApp->style()->standardPalette());
    qApp->setStyleSheet(QString::fromUtf8(shared.readAll() + companion.readAll()));
    QTemporaryDir root;
    ProjectFilesWidget files;
    files.resize(1500, 760);
    QVERIFY(FilesTest::setRoot(files, root.path()));
    files.applyCockpitSettings(CockpitSettings{true});
    files.show();
    QCoreApplication::processEvents();
    auto *button = files.findChild<QPushButton *>("openWorkspaceGraph");
    QVERIFY(button);
    QCOMPARE(button->text(), QString("Graph"));
    QVERIFY(button->width() >= button->sizeHint().width());
    const QSize normalSize = button->size();
    const QString images = qEnvironmentVariable("DOCKPIPE_GRAPH_TEST_IMAGES");
    if (!images.isEmpty()) {
        QVERIFY(QDir().mkpath(images));
        QVERIFY(files.grab().save(QDir(images).filePath("files-graph-" + theme + ".png")));
    }
    button->setStyleSheet("font-size: 26px;");
    QTRY_VERIFY(button->width() > normalSize.width());
    QCoreApplication::processEvents();
    const QWidget *controls = button->parentWidget();
    qInfo() << "Large-font Graph geometry:" << "button" << button->size()
        << "minimum" << button->minimumSize() << "maximum" << button->maximumSize()
        << "hint" << button->sizeHint() << "policy" << button->sizePolicy()
        << "controls" << controls->size() << "minimum" << controls->minimumSize()
        << "maximum" << controls->maximumSize() << "hint" << controls->sizeHint()
        << "layout constraint" << controls->layout()->sizeConstraint();
    const auto geometryDiagnostic = [&] {
        const auto *tree = files.findChild<QTreeView *>("fileTree");
        return QString("button=%1x%2 hint=%3x%4 minimumHint=%5x%6 textWidth=%7 iconWidth=%8 explorerWidth=%9")
            .arg(button->width()).arg(button->height())
            .arg(button->sizeHint().width()).arg(button->sizeHint().height())
            .arg(button->minimumSizeHint().width()).arg(button->minimumSizeHint().height())
            .arg(button->fontMetrics().horizontalAdvance(button->text())).arg(button->iconSize().width())
            .arg(tree ? tree->parentWidget()->width() : -1);
    };
    QTRY_VERIFY2(button->width() >= button->sizeHint().width(), qPrintable(geometryDiagnostic()));
    QTRY_VERIFY2(button->height() >= button->sizeHint().height(), qPrintable(geometryDiagnostic()));
    QTRY_VERIFY(button->width() >= button->fontMetrics().horizontalAdvance(button->text()) + button->iconSize().width());
    QTRY_VERIFY(button->parentWidget()->rect().contains(button->geometry()));
    QTRY_VERIFY(button->visibleRegion().boundingRect().contains(button->rect()));
    QTest::qWait(50);
    QVERIFY(button->visibleRegion().boundingRect().contains(button->rect()));
    if (!images.isEmpty())
        QVERIFY(files.grab().save(QDir(images).filePath("files-graph-" + theme + "-large-font.png")));
}

int main(int argc, char **argv)
{
    QCoreApplication::setAttribute(Qt::AA_ShareOpenGLContexts);
    QApplication application(argc, argv);
    QCoreApplication::setApplicationName("DockpipeGraphTest");
    applyDockpipeLauncherTheme(application);
    ProjectFilesGraphTest test;
    return QTest::qExec(&test, argc, argv);
}

#include "ProjectFilesGraphTest.moc"
