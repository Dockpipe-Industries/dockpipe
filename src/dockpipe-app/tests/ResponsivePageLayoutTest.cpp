#include "ResponsivePageHeader.h"
#include "ResponsivePanes.h"

#include <QApplication>
#include <QFont>
#include <QLineEdit>
#include <QListWidget>
#include <QPushButton>
#include <QTest>
#include <QVBoxLayout>

using dockpipe::ui::ResponsivePageHeader;
using dockpipe::ui::ResponsivePanes;

class ResponsivePageLayoutTest final : public QObject {
    Q_OBJECT

private slots:
    void headerKeepsControlsReachable_data();
    void headerKeepsControlsReachable();
    void panesKeepSelectionDraftAndFocus();
};

void ResponsivePageLayoutTest::headerKeepsControlsReachable_data()
{
    QTest::addColumn<int>("width");
    QTest::addColumn<bool>("stacked");

    QTest::newRow("compact") << 320 << true;
    QTest::newRow("phone") << 390 << true;
    QTest::newRow("before-medium") << 599 << true;
    QTest::newRow("medium") << 600 << true;
    QTest::newRow("before-expanded") << 839 << true;
    QTest::newRow("expanded") << 840 << false;
    QTest::newRow("desktop") << 1060 << false;
}

void ResponsivePageLayoutTest::headerKeepsControlsReachable()
{
    QFETCH(int, width);
    QFETCH(bool, stacked);
    auto *context = new QLineEdit(QStringLiteral("Orchard workstation"));
    auto *views = new QPushButton(QStringLiteral("Canvas"));
    auto *action = new QPushButton(QStringLiteral("Add environment"));
    for (auto *widget : QList<QWidget *>{context, views, action})
        widget->setMinimumHeight(dockpipe::ui::touchTarget);

    ResponsivePageHeader header(context, views, action);
    auto font = qApp->font();
    font.setPointSize(14);
    header.setFont(font);
    header.resize(width, 184);
    header.show();
    QTRY_VERIFY_WITH_TIMEOUT(header.isActiveWindow(), 1000);

    QCOMPARE(header.width(), width);
    for (const auto *widget : QList<QWidget *>{context, views, action}) {
        QVERIFY2(header.rect().contains(widget->geometry()), "The header clipped a visible control.");
        QVERIFY(widget->height() >= dockpipe::ui::touchTarget);
    }
    if (stacked) {
        QVERIFY(context->geometry().bottom() < views->geometry().top());
        QVERIFY(views->geometry().bottom() < action->geometry().top());
    } else {
        QVERIFY(context->geometry().right() < views->geometry().left());
        QVERIFY(views->geometry().right() < action->geometry().left());
    }

    context->setFocus(Qt::TabFocusReason);
    QTest::keyClick(context, Qt::Key_Tab);
    QCOMPARE(QApplication::focusWidget(), views);
    QTest::keyClick(views, Qt::Key_Tab);
    QCOMPARE(QApplication::focusWidget(), action);
    QCOMPARE(context->text(), QStringLiteral("Orchard workstation"));
}

void ResponsivePageLayoutTest::panesKeepSelectionDraftAndFocus()
{
    ResponsivePanes panes;
    auto *inventory = new QListWidget;
    inventory->addItems({QStringLiteral("Atlas workspace"), QStringLiteral("Orchard workstation")});
    inventory->setCurrentRow(1);
    auto *detail = new QWidget;
    auto *detailLayout = new QVBoxLayout(detail);
    auto *draft = new QLineEdit(QStringLiteral("Keep this review draft"), detail);
    detailLayout->addWidget(draft);
    panes.addPane(inventory, QStringLiteral("Available workspace inventory"));
    panes.addPane(detail, QStringLiteral("Selected workspace details"));
    panes.setExpandedSizes({400, 580});
    panes.resize(1060, 420);
    panes.show();
    QTRY_VERIFY_WITH_TIMEOUT(panes.isActiveWindow(), 1000);
    inventory->setFocus(Qt::TabFocusReason);
    draft->setFocus(Qt::TabFocusReason);
    QCOMPARE(QApplication::focusWidget(), draft);

    panes.resize(320, 220);
    QTRY_COMPARE_WITH_TIMEOUT(panes.tabBar()->currentIndex(), 1, 1000);
    QVERIFY(panes.tabBar()->isVisible());
    QVERIFY(panes.tabBar()->height() >= dockpipe::ui::touchTarget);
    QVERIFY(!inventory->isVisible());
    QCOMPARE(QApplication::focusWidget(), draft);

    panes.showPane(0);
    QVERIFY(inventory->isVisible());
    QCOMPARE(QApplication::focusWidget(), inventory);
    QCOMPARE(inventory->currentRow(), 1);
    panes.showPane(1);
    QCOMPARE(QApplication::focusWidget(), draft);
    QCOMPARE(draft->text(), QStringLiteral("Keep this review draft"));

    auto *tabs = panes.tabBar();
    tabs->setFocus(Qt::TabFocusReason);
    QTest::keyClick(tabs, Qt::Key_Left);
    QCOMPARE(tabs->currentIndex(), 0);
    QCOMPARE(QApplication::focusWidget(), tabs);
    QTest::keyClick(tabs, Qt::Key_Right);
    QCOMPARE(tabs->currentIndex(), 1);
    QCOMPARE(QApplication::focusWidget(), tabs);

    panes.resize(600, 300);
    QCOMPARE(panes.splitter()->orientation(), Qt::Vertical);
    QVERIFY(!tabs->isVisible());
    QVERIFY(inventory->isVisible());
    QVERIFY(detail->isVisible());
    QCOMPARE(QApplication::focusWidget(), draft);

    panes.resize(839, 300);
    QCOMPARE(panes.splitter()->orientation(), Qt::Vertical);
    panes.resize(840, 420);
    QCOMPARE(panes.splitter()->orientation(), Qt::Horizontal);
    QCOMPARE(inventory->currentItem()->text(), QStringLiteral("Orchard workstation"));
    QCOMPARE(draft->text(), QStringLiteral("Keep this review draft"));
}

QTEST_MAIN(ResponsivePageLayoutTest)
#include "ResponsivePageLayoutTest.moc"
