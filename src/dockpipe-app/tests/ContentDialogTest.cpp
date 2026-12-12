#include "ContentDialog.h"

#include <QApplication>
#include <QLabel>
#include <QLineEdit>
#include <QPushButton>
#include <QScrollArea>
#include <QScrollBar>
#include <QSignalSpy>
#include <QTest>
#include <QVBoxLayout>

class ContentDialogTest final : public QObject {
    Q_OBJECT

private slots:
    void growsWithContentAndOnlyScrollsAtTheLimit();
    void opensAsynchronouslyAndRestoresFocusAfterEscape();
};

void ContentDialogTest::growsWithContentAndOnlyScrollsAtTheLimit()
{
    dockpipe::ui::ContentDialog dialog(nullptr, QStringLiteral("Connect to a network"));
    dialog.setMaximumHeight(220);
    dialog.setStyleSheet(QStringLiteral("QDialog { background: #1a222d; }"));

    auto *body = new QWidget;
    auto *fields = new QVBoxLayout(body);
    fields->addWidget(new QLineEdit);
    auto *details = new QLabel(QStringLiteral("Additional connection details"));
    details->setMinimumHeight(300);
    details->hide();
    fields->addWidget(details);
    auto *action = new QPushButton(QStringLiteral("Connect"));

    dialog.setContent(body, action, 420);
    dialog.show();

    auto *scroll = dialog.findChild<QScrollArea *>(QStringLiteral("dialogContentScroll"));
    QVERIFY(scroll);
    QCOMPARE(scroll->verticalScrollBar()->maximum(), 0);
    QCOMPARE(dialog.accessibleName(), dialog.windowTitle());
    const QPoint contentCorner = scroll->viewport()->mapTo(&dialog, QPoint(2, 2));
    QCOMPARE(dialog.grab().toImage().pixelColor(contentCorner), QColor(QStringLiteral("#1a222d")));
    const int originalHeight = dialog.height();

    details->show();
    QTRY_COMPARE(dialog.height(), 220);
    QTRY_VERIFY(scroll->verticalScrollBar()->maximum() > 0);
    QVERIFY(!scroll->isAncestorOf(action));
    QVERIFY(dialog.rect().contains(action->geometry()));

    details->hide();
    QTRY_COMPARE(dialog.height(), originalHeight);
    QTRY_COMPARE(scroll->verticalScrollBar()->maximum(), 0);
}

void ContentDialogTest::opensAsynchronouslyAndRestoresFocusAfterEscape()
{
    QWidget owner;
    auto *layout = new QVBoxLayout(&owner);
    auto *opener = new QPushButton(QStringLiteral("Connect to a network"));
    layout->addWidget(opener);
    owner.show();
    owner.activateWindow();
    opener->setFocus();

    auto *dialog = new dockpipe::ui::ContentDialog(&owner, QStringLiteral("Network"));
    QPointer<dockpipe::ui::ContentDialog> retained(dialog);
    auto *body = new QWidget;
    auto *fields = new QVBoxLayout(body);
    auto *address = new QLineEdit;
    fields->addWidget(address);
    dialog->setContent(body, new QPushButton(QStringLiteral("Cancel")));
    QSignalSpy finished(dialog, &QDialog::finished);

    dialog->openFor(opener, address);
    QCOMPARE(finished.size(), 0);
    QTRY_COMPARE(QApplication::activeModalWidget(), dialog);
    QTRY_COMPARE(QApplication::focusWidget(), address);

    QTest::keyClick(address, Qt::Key_Escape);
    QTRY_COMPARE(finished.size(), 1);
    QCOMPARE(finished.takeFirst().at(0).toInt(), int(QDialog::Rejected));
    QTRY_VERIFY(retained.isNull());
    QTRY_COMPARE(QApplication::focusWidget(), opener);
}

QTEST_MAIN(ContentDialogTest)
#include "ContentDialogTest.moc"
