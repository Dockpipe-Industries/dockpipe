#include "OperationFeedback.h"

#include <QAccessible>
#include <QTest>

class OperationFeedbackTest final : public QObject {
    Q_OBJECT

private slots:
    void indicatesSlowWorkAndSupportsMeasuredProgress();
    void leavesFastAndStaleResultsOutOfTheCurrentView();
};

void OperationFeedbackTest::indicatesSlowWorkAndSupportsMeasuredProgress()
{
    using Feedback = dockpipe::ui::OperationFeedback;
    Feedback feedback;
    feedback.show();

    const auto ticket = feedback.begin(QStringLiteral("Refreshing inventory"));
    auto *indicator = feedback.findChild<QProgressBar *>("operationProgress");
    auto *value = feedback.findChild<QLabel *>("operationProgressValue");
    QVERIFY(indicator && value);
    QCOMPARE(feedback.outcome(), Feedback::Outcome::Running);
    QVERIFY(indicator->isHidden());
    QCOMPARE(feedback.messageLabel()->text(), QStringLiteral("Refreshing inventory"));
    const auto *message = QAccessible::queryAccessibleInterface(feedback.messageLabel());
    QVERIFY(message);
    QCOMPARE(message->text(QAccessible::Name), QStringLiteral("Refreshing inventory"));
    QTRY_VERIFY(indicator->isVisible());
    QCOMPARE(indicator->maximum(), 0);
    QVERIFY(value->isHidden());
    QCOMPARE(indicator->accessibleName(), feedback.messageLabel()->text());

    feedback.setProgress(ticket, 3, 5);
    QCOMPARE(indicator->maximum(), 5);
    QCOMPARE(indicator->value(), 3);
    QCOMPARE(value->text(), indicator->text());
    QVERIFY(value->isVisible());
    QVERIFY(!indicator->isTextVisible());

    feedback.finish(ticket, Feedback::Outcome::Cancelled, QStringLiteral("Cancelled"));
    QCOMPARE(feedback.outcome(), Feedback::Outcome::Cancelled);
    QVERIFY(indicator->isHidden());
    QVERIFY(value->isHidden());
    QCOMPARE(feedback.messageLabel()->text(), QStringLiteral("Cancelled"));
    QCOMPARE(message->text(QAccessible::Name), QStringLiteral("Cancelled"));
}

void OperationFeedbackTest::leavesFastAndStaleResultsOutOfTheCurrentView()
{
    using Feedback = dockpipe::ui::OperationFeedback;
    Feedback feedback;
    feedback.show();

    const auto old = feedback.begin(QStringLiteral("Loading first target"));
    feedback.reset();
    const auto current = feedback.begin(QStringLiteral("Loading second target"));
    feedback.finish(old, Feedback::Outcome::Failed, QStringLiteral("Old target failed"));
    QCOMPARE(feedback.messageLabel()->text(), QStringLiteral("Loading second target"));
    QCOMPARE(feedback.messageLabel()->accessibleName(), QStringLiteral("Loading second target"));

    feedback.finish(current, Feedback::Outcome::Succeeded);
    QCOMPARE(feedback.outcome(), Feedback::Outcome::Succeeded);
    QVERIFY(feedback.messageLabel()->isHidden());
    QTest::qWait(200);
    QVERIFY(feedback.findChild<QProgressBar *>("operationProgress")->isHidden());
}

QTEST_MAIN(OperationFeedbackTest)
#include "OperationFeedbackTest.moc"
