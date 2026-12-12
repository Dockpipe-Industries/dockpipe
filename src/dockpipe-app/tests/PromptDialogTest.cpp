#include "PromptDialog.h"

#include <QApplication>
#include <QDir>
#include <QFile>
#include <QLineEdit>
#include <QPushButton>
#include <QScrollArea>
#include <QScrollBar>
#include <QSignalSpy>
#include <QTemporaryDir>
#include <QTest>

class PromptDialogTest final : public QObject {
    Q_OBJECT

private slots:
    void shortConfirmationKeepsItsSafeActionVisible();
    void invalidPathUsesInlineFeedbackAndAllowsRetry();
};

void PromptDialogTest::shortConfirmationKeepsItsSafeActionVisible()
{
    QWidget owner;
    owner.resize(390, 350);
    owner.show();

    PromptDialog::Spec spec;
    spec.type = QStringLiteral("confirm");
    spec.intent = QStringLiteral("destructive");
    spec.title = QStringLiteral("Remove test data?");
    spec.message = QStringLiteral("This confirmation describes a synthetic operation and its affected data. ").repeated(36);
    spec.defaultValue = QStringLiteral("no");
    PromptDialog prompt(spec, &owner);
    prompt.show();

    auto *scroll = prompt.findChild<QScrollArea *>("dialogContentScroll");
    auto *no = prompt.findChild<QPushButton *>("secondaryButton");
    auto *yes = prompt.findChild<QPushButton *>("primaryButton");
    QVERIFY(scroll && no && yes);
    QTRY_VERIFY(scroll->verticalScrollBar()->maximum() > 0);
    QVERIFY(!scroll->isAncestorOf(no));
    QVERIFY(!scroll->isAncestorOf(yes));
    QVERIFY(prompt.rect().contains(QRect(no->mapTo(&prompt, QPoint()), no->size())));
    QVERIFY(prompt.rect().contains(QRect(yes->mapTo(&prompt, QPoint()), yes->size())));
    QCOMPARE(prompt.accessibleName(), spec.title);
    QVERIFY(no->isDefault());
    QVERIFY(!yes->isDefault());

    QSignalSpy finished(&prompt, &QDialog::finished);
    QTest::keyClick(no, Qt::Key_Escape);
    QTRY_COMPARE(finished.size(), 1);
    QCOMPARE(finished.first().at(0).toInt(), int(QDialog::Rejected));
    QCOMPARE(prompt.response(), QStringLiteral("no"));
}

void PromptDialogTest::invalidPathUsesInlineFeedbackAndAllowsRetry()
{
    QTemporaryDir workspace;
    QVERIFY(workspace.isValid());

    PromptDialog::Spec spec;
    spec.type = QStringLiteral("file");
    spec.title = QStringLiteral("Choose a fixture file");
    spec.baseDir = workspace.path();
    spec.defaultValue = QStringLiteral("missing.yaml");
    spec.mustExist = true;
    PromptDialog prompt(spec);
    prompt.show();

    QSignalSpy finished(&prompt, &QDialog::finished);
    auto *input = prompt.findChild<QLineEdit *>("promptInput");
    auto *continueButton = prompt.findChild<QPushButton *>("primaryButton");
    QVERIFY(input && continueButton);
    continueButton->click();
    QVERIFY(!continueButton->isEnabled());
    QTRY_VERIFY(!input->accessibleDescription().isEmpty());
    QCOMPARE(input->text(), spec.defaultValue);
    QCOMPARE(finished.size(), 0);
    QCOMPARE(QApplication::activeModalWidget(), &prompt);

    const QString validName = QStringLiteral("fixture.yaml");
    QFile valid(QDir(workspace.path()).filePath(validName));
    QVERIFY(valid.open(QIODevice::WriteOnly));
    valid.close();
    input->setText(validName);
    QVERIFY(input->accessibleDescription().isEmpty());

    continueButton->click();
    input->setText(QStringLiteral("replacement.yaml"));
    QTRY_VERIFY(continueButton->isEnabled());
    QCOMPARE(finished.size(), 0);
    QCOMPARE(input->text(), QStringLiteral("replacement.yaml"));

    input->setText(validName);
    continueButton->click();
    QTRY_COMPARE(finished.size(), 1);
    QCOMPARE(finished.first().at(0).toInt(), int(QDialog::Accepted));
    QCOMPARE(prompt.response(), validName);
}

QTEST_MAIN(PromptDialogTest)
#include "PromptDialogTest.moc"
