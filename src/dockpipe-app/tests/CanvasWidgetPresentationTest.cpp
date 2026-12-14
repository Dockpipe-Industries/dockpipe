#include "CanvasPanel.h"
#include "DashboardWidgetFactory.h"
#include "DashboardWorkspace.h"
#include "ContextStore.h"
#include "SendInputWidget.h"
#include "SessionManager.h"
#include "TerminalHub.h"
#include "Theme.h"

#include <QApplication>
#include <QComboBox>
#include <QDir>
#include <QImage>
#include <QJsonArray>
#include <QFrame>
#include <QFile>
#include <QLayout>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QPainter>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QProgressBar>
#include <QScopeGuard>
#include <QStyle>
#include <QStyleOption>
#include <QScrollBar>
#include <QTextDocument>
#include <QTest>
#include <QTimer>

#include <memory>

class CanvasWidgetPresentationTest final : public QObject {
    Q_OBJECT
private slots:
    void initTestCase();
    void retainedTabsRefreshStylesOnce_data();
    void retainedTabsRefreshStylesOnce();
    void composerKeepsDraftAndExecutionBoundary();
    void resourcePresentationKeepsMissingMetricsHonest();
    void canvasRulesFollowPresentationAndTheme_data();
    void canvasRulesFollowPresentationAndTheme();
};

void CanvasWidgetPresentationTest::initTestCase()
{
    QVERIFY(QFile::exists(":/theme/dockpipe.qss"));
    qApp->setStyle("Fusion");
    applyDockpipeLauncherTheme(*qApp);
}

void CanvasWidgetPresentationTest::retainedTabsRefreshStylesOnce_data()
{
    QTest::addColumn<QString>("kind");
    QTest::addColumn<QString>("control");
    QTest::newRow("workflow search") << QString("workflows") << QString("dashboardWorkflowSearch");
    QTest::newRow("system metric card") << QString("system") << QString("systemMetricCard");
}

void CanvasWidgetPresentationTest::retainedTabsRefreshStylesOnce()
{
    QFETCH(QString, kind);
    QFETCH(QString, control);

    SessionManager sessions;
    ContextStore store;
    DashboardWidgetFactory factory(sessions, store);
    DashboardWorkspace workspace("presentation");
    workspace.resize(1000, 700);
    workspace.show();

    auto *first = factory.create(kind);
    auto *second = factory.create(kind);
    QVERIFY(first);
    QVERIFY(second);

    // Keep layout switches independent of live metric collection.
    if (kind == "system") {
        first->removeEventFilter(&factory);
        second->removeEventFilter(&factory);
        for (auto *timer : factory.findChildren<QTimer *>())
            timer->stop();
    }

    QVERIFY(workspace.addPanel("first", "First", first));
    QVERIFY(workspace.addPanel("second", "Second", second));
    workspace.setMode("tiling");
    QVERIFY(workspace.dockPanel("second", "first", "tab"));
    QVERIFY(workspace.activatePanel("first"));

    auto *active = first->findChild<QWidget *>(control);
    auto *inactive = second->findChild<QWidget *>(control);
    QVERIFY(active);
    QVERIFY(inactive);
    const auto border = [](QWidget *field) {
        return field->style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, field);
    };
    const int tiledBorder = border(active);
    QVERIFY(tiledBorder > 0);

    class StyleChanges final : public QObject {
    public:
        int count = 0;

        bool eventFilter(QObject *, QEvent *event) override
        {
            if (event->type() == QEvent::StyleChange)
                ++count;

            return false;
        }
    };

    auto *progress = first->findChild<QProgressBar *>();
    if (kind == "system") {
        QVERIFY(progress);
        progress->setMaximumHeight(13);
    }

    StyleChanges changes;
    active->installEventFilter(&changes);
    for (int cycle = 0; cycle < 2; ++cycle) {
        changes.count = 0;
        workspace.setMode("canvas");
        QCOMPARE(border(active), 0);
        QCOMPARE(border(inactive), 0);
        QCOMPARE(changes.count, 1);

        if (progress)
            QCOMPARE(progress->maximumHeight(), 5);

        changes.count = 0;
        workspace.setMode("tiling");
        QCOMPARE(border(active), tiledBorder);
        QCOMPARE(border(inactive), tiledBorder);
        QCOMPARE(changes.count, 1);

        if (progress)
            QCOMPARE(progress->maximumHeight(), 13);

        QVERIFY(active->isVisible());
        QVERIFY(!inactive->isVisible());
    }

    QVERIFY(workspace.activatePanel("second"));
    QVERIFY(inactive->isVisible());
    QCOMPARE(border(inactive), tiledBorder);
}

void CanvasWidgetPresentationTest::composerKeepsDraftAndExecutionBoundary()
{
    TerminalHub hub;
    SendInputWidget composer(hub);
    auto *input = composer.findChild<QPlainTextEdit *>("sendInputText");
    auto *send = composer.findChild<QPushButton *>("sendInputButton");
    auto *targets = composer.findChild<QComboBox *>("sendInputTarget");
    QVERIFY(input);
    QVERIFY(send);
    QVERIFY(targets);
    QVERIFY(!send->isEnabled());
    QCOMPARE(targets->count(), 1);
    const qreal originalDocumentMargin = input->document()->documentMargin();
    input->setPlainText("echo retained draft");
    composer.setProperty("dashboardCanvasPresentation", true);
    QVERIFY(composer.canvasPresentationEnabled());
    QVERIFY(send->text().isEmpty());
    QVERIFY(!send->accessibleName().isEmpty());
    QCOMPARE(input->toPlainText(), QString("echo retained draft"));
    composer.resize(640, composer.sizeHint().height());
    composer.show();
    QTest::qWait(20);
    QVERIFY2(composer.minimumSizeHint().height() <= 110, qPrintable(QString::number(composer.minimumSizeHint().height())));
    QVERIFY(input->height() <= 50);
    QCOMPARE(input->document()->documentMargin(), 0.0);
    QVERIFY(!input->verticalScrollBar()->isVisible());
    QCOMPARE(send->size(), QSize(36, 36));
    input->setPlainText("first\nsecond\nthird");
    QVERIFY(input->height() > 50);
    const QString screenshotDirectory = qEnvironmentVariable("DASHBOARD_PAGE_SCREENSHOT_DIR");
    if (!screenshotDirectory.isEmpty()) {
        QDir().mkpath(screenshotDirectory);
        QVERIFY(composer.grab().save(screenshotDirectory + "/canvas-send-input.png"));
    }
    input->setPlainText(QString(70000, QChar('x')));
    QVERIFY(input->toPlainText().size() <= 65535);
    QVERIFY(!send->isEnabled());
    composer.setProperty("dashboardCanvasPresentation", false);
    QVERIFY(!composer.canvasPresentationEnabled());
    QCOMPARE(send->text(), QString("Send + Enter"));
    QCOMPARE(input->document()->documentMargin(), originalDocumentMargin);
    QVERIFY(input->toPlainText().size() <= 65535);
    // Changing presentation never creates a terminal or sends the retained text.
    QVERIFY(hub.sessionIds().isEmpty());
}

void CanvasWidgetPresentationTest::resourcePresentationKeepsMissingMetricsHonest()
{
    SessionManager sessions;
    ContextStore store;
    DashboardWidgetFactory factory(sessions, store);
    std::unique_ptr<QWidget> resource(factory.create("system"));
    // This presentation fixture owns the measurements. Prevent showing the
    // widget or a polling timer from starting a real collector that would race
    // the explicit sample (and depend on the host's installed CLI).
    resource->removeEventFilter(&factory);
    for (auto *timer : factory.findChildren<QTimer *>())
        timer->stop();
    auto *presentation = resource->findChild<QWidget *>("canvasDashboardView");
    QVERIFY(presentation);
    auto *metricCard = resource->findChild<QFrame *>("systemMetricCard");
    QVERIFY(metricCard);
    QVERIFY(!resource->findChild<QWidget *>("systemCpuHistoryCard"));
    for (int index = 0; index < 6; ++index) {
        QVERIFY(resource->findChild<QLabel *>("systemMetric" + QString::number(index)));
        QVERIFY(!resource->findChild<QLabel *>("systemMetricCaption" + QString::number(index)));
    }

    const QMargins originalCardMargins = metricCard->layout()->contentsMargins();
    const int originalCardSpacing = metricCard->layout()->spacing();
    const int originalFrameWidth = metricCard->style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, metricCard);
    presentation->setProperty("dashboardCanvasPresentation", true);
    QCOMPARE(metricCard->layout()->contentsMargins(), QMargins(8, 6, 8, 6));
    QCOMPARE(metricCard->style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, metricCard), 0);
    auto *memory = resource->findChild<QLabel *>("systemMetric1");
    auto *swap = resource->findChild<QLabel *>("systemMetric2");
    QVERIFY(memory);
    QVERIFY(swap);
    const QJsonObject system{{"boot_id", "canvas-fixture"}, {"memory_total", 1000},
        {"memory_available", 250}, {"disk_total", 2000}, {"disk_available", 1500}};
    emit factory.snapshotChanged(QJsonObject{{"machine", "local"}, {"system", system},
        {"executions", QJsonArray{}}, {"captured_at", "2026-10-19T12:00:00.000Z"}}, {});
    QVERIFY(memory->text().contains("750"));
    QCOMPARE(swap->text(), QString("Unavailable"));
    const QString original = memory->text();
    resource->resize(480, 380);
    resource->show();
    const QString screenshotDirectory = qEnvironmentVariable("DASHBOARD_PAGE_SCREENSHOT_DIR");
    const QPalette originalPalette = resource->palette();
    for (const bool dark : {true, false}) {
        QPalette palette = originalPalette;
        palette.setColor(QPalette::Window, dark ? QColor("#151f2b") : QColor("#edf2f7"));
        palette.setColor(QPalette::Base, dark ? QColor("#202e3e") : QColor("#ffffff"));
        palette.setColor(QPalette::AlternateBase, dark ? QColor("#293c4c") : QColor("#dce6ef"));
        palette.setColor(QPalette::WindowText, dark ? QColor("#e8eff7") : QColor("#243247"));
        palette.setColor(QPalette::Text, palette.color(QPalette::WindowText));
        palette.setColor(QPalette::Highlight, QColor("#3aa5b8"));
        resource->setPalette(palette);
        QTest::qWait(20);
        QCOMPARE(memory->text(), original);
        QCOMPARE(swap->text(), QString("Unavailable"));
        if (!screenshotDirectory.isEmpty()) {
            QDir().mkpath(screenshotDirectory);
            const QString suffix = dark ? "dark" : "light";
            QVERIFY(resource->grab().save(screenshotDirectory + "/canvas-resources-" + suffix + ".png"));
        }
    }
    presentation->setProperty("dashboardCanvasPresentation", false);
    QCOMPARE(memory->text(), original);
    QCOMPARE(metricCard->style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, metricCard), originalFrameWidth);
    QCOMPARE(metricCard->layout()->contentsMargins(), originalCardMargins);
    QCOMPARE(metricCard->layout()->spacing(), originalCardSpacing);
    emit factory.snapshotChanged({}, "Collector unavailable");
    QCOMPARE(memory->text(), QString("Unavailable"));
}

void CanvasWidgetPresentationTest::canvasRulesFollowPresentationAndTheme_data()
{
    QTest::addColumn<bool>("light");
    QTest::newRow("dark-to-light") << false;
    QTest::newRow("light-to-dark") << true;
}

void CanvasWidgetPresentationTest::canvasRulesFollowPresentationAndTheme()
{
    QFETCH(bool, light);
    const QString originalStyleSheet = qApp->styleSheet();
    const QPalette originalPalette = qApp->palette();
    const auto restoreTheme = qScopeGuard([&]() {
        qApp->setPalette(originalPalette);
        qApp->setStyleSheet(originalStyleSheet);
    });
    auto applyTheme = [](bool useLight) {
        QFile common(":/theme/dockpipe.qss");
        QFile companion(useLight ? ":/theme/dockpipe-light.qss" : ":/theme/dockpipe-dark.qss");
        if (!common.open(QIODevice::ReadOnly) || !companion.open(QIODevice::ReadOnly))
            return false;
        QPalette palette = qApp->palette();
        palette.setColor(QPalette::Window, QColor(useLight ? "#edf2f7" : "#151f2b"));
        palette.setColor(QPalette::Base, QColor(useLight ? "#ffffff" : "#202e3e"));
        palette.setColor(QPalette::AlternateBase, QColor(useLight ? "#dce6ef" : "#293c4c"));
        palette.setColor(QPalette::Highlight, QColor(useLight ? "#1a6172" : "#3aa5b8"));
        qApp->setPalette(palette);
        qApp->setStyleSheet(QString::fromUtf8(common.readAll() + companion.readAll()));
        return true;
    };
    QVERIFY(applyTheme(light));

    auto panelBackground = [](bool transparent) {
        CanvasPanel panel("transparency-fixture", nullptr, false);
        panel.setGraphicsEffect(nullptr);
        panel.resize(64, 64);
        panel.setProperty("dashboardSpatial", true);
        panel.setProperty("canvasPanelTransparent", transparent);
        panel.ensurePolished();

        QImage image(panel.size(), QImage::Format_ARGB32_Premultiplied);
        image.fill(Qt::transparent);
        QStyleOption option;
        option.initFrom(&panel);
        {
            QPainter painter(&image);
            panel.style()->drawPrimitive(QStyle::PE_Widget, &option, &painter, &panel);
        }
        return image.pixelColor(panel.rect().center());
    };
    QCOMPARE(panelBackground(false).alpha(), 255);
    QCOMPARE(panelBackground(true).alpha(), 0);

    SessionManager sessions;
    ContextStore store;
    DashboardWidgetFactory factory(sessions, store);
    // Fixed workflow controls use direct-child selectors so unrelated panels
    // can change parents without walking the entire tile hierarchy.
    std::unique_ptr<QWidget> workflows(factory.create("workflows"));
    auto *form = workflows->findChild<QWidget *>("canvasDashboardView");
    QVERIFY(form);
    auto *search = form->findChild<QLineEdit *>("dashboardWorkflowSearch", Qt::FindDirectChildrenOnly);
    QVERIFY(search);
    QVERIFY(form->findChild<QListWidget *>("dashboardWorkflowList", Qt::FindDirectChildrenOnly));
    QVERIFY(form->findChild<QPushButton *>("dashboardLaunchWorkflow", Qt::FindDirectChildrenOnly));
    QVERIFY(form->findChild<QPushButton *>("dashboardCloneWorkflow", Qt::FindDirectChildrenOnly));

    workflows->ensurePolished();
    const auto searchBorder = [search]() {
        return search->style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, search);
    };
    const int initialBorder = searchBorder();
    QVERIFY(initialBorder > 0);
    form->setProperty("dashboardCanvasPresentation", true);
    QCOMPARE(searchBorder(), 0);

    std::unique_ptr<QWidget> resource(factory.create("system"));
    resource->removeEventFilter(&factory);
    for (auto *timer : factory.findChildren<QTimer *>())
        timer->stop();
    auto *presentation = resource->findChild<QWidget *>("canvasDashboardView");
    auto *metricCard = resource->findChild<QFrame *>("systemMetricCard");
    auto *title = resource->findChild<QLabel *>("systemMetricTitle");
    auto *progress = resource->findChild<QProgressBar *>();
    QVERIFY(presentation);
    QVERIFY(metricCard);
    QVERIFY(title);
    QVERIFY(progress);
    resource->ensurePolished();
    metricCard->ensurePolished();
    progress->ensurePolished();
    progress->setMaximumHeight(13);
    const int originalProgressMaximum = progress->maximumHeight();
    const int originalFrameWidth = metricCard->style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, metricCard);
    QFrame unrelated;
    unrelated.setObjectName("systemMetricCard");
    unrelated.ensurePolished();
    const int unrelatedFrameWidth = unrelated.style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, &unrelated);

    // Direct presentation changes must work without a workspace or reparent.
    presentation->setProperty("dashboardCanvasPresentation", true);
    QCOMPARE(metricCard->style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, metricCard), 0);
    QCOMPARE(progress->maximumHeight(), 5);
    QCOMPARE(title->font().pixelSize(), 11);
    QCOMPARE(title->palette().color(QPalette::WindowText), resource->palette().color(QPalette::Highlight));
    QCOMPARE(unrelated.style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, &unrelated), unrelatedFrameWidth);

    // New descendants and a live theme reload inherit the same selector.
    auto *lateProgress = new QProgressBar(presentation);
    lateProgress->ensurePolished();
    QCOMPARE(lateProgress->maximumHeight(), 5);
    QVERIFY(applyTheme(!light));
    QCOMPARE(searchBorder(), 0);
    form->setProperty("dashboardCanvasPresentation", false);
    QCOMPARE(searchBorder(), initialBorder);

    QCOMPARE(metricCard->style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, metricCard), 0);
    QCOMPARE(progress->maximumHeight(), 5);
    QCOMPARE(title->font().pixelSize(), 11);
    QCOMPARE(title->palette().color(QPalette::WindowText), resource->palette().color(QPalette::Highlight));

    presentation->setProperty("dashboardCanvasPresentation", false);
    QCOMPARE(metricCard->style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, metricCard), originalFrameWidth);
    QCOMPARE(progress->maximumHeight(), originalProgressMaximum);
    QVERIFY(lateProgress->maximumHeight() > 5);

    progress->setMaximumHeight(17);
    presentation->setProperty("dashboardCanvasPresentation", true);
    QCOMPARE(progress->maximumHeight(), 5);
    presentation->setProperty("dashboardCanvasPresentation", false);
    QCOMPARE(progress->maximumHeight(), 17);
    QCOMPARE(unrelated.style()->pixelMetric(QStyle::PM_DefaultFrameWidth, nullptr, &unrelated), unrelatedFrameWidth);
}

QTEST_MAIN(CanvasWidgetPresentationTest)
#include "CanvasWidgetPresentationTest.moc"
