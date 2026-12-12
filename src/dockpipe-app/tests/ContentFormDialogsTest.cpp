#include "EditContextDialog.h"
#include "PrivateTestSettings.h"
#include "RemoteRunDialog.h"
#include "TerminalSettingsDialog.h"

#include <QApplication>
#include <QDialogButtonBox>
#include <QFontComboBox>
#include <QLabel>
#include <QLineEdit>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QScrollArea>
#include <QScrollBar>
#include <QSignalSpy>
#include <QTabWidget>
#include <QTemporaryDir>
#include <QTest>
#include <QVBoxLayout>
#include <cstdio>

namespace {

bool actionFits(const QDialog &dialog, const QWidget *action)
{
    if (!action || !action->isVisible())
        return false;

    return dialog.rect().contains(QRect(action->mapTo(&dialog, QPoint()), action->size()));
}

} // namespace

class ContentFormDialogsTest final : public QObject {
    Q_OBJECT
public:
    explicit ContentFormDialogsTest(const QTemporaryDir &configuration)
        : m_configuration(configuration)
    {
    }

private slots:
    void compactRemoteRunKeepsActionsAndRestoresFocus();
    void editContextKeepsExistingValuesAndReadOnlyWorkspace();
    void terminalSettingsShareOneScrollAndKeepFailedEdits();

private:
    const QTemporaryDir &m_configuration;
};

void ContentFormDialogsTest::compactRemoteRunKeepsActionsAndRestoresFocus()
{
    QWidget owner;
    auto *layout = new QVBoxLayout(&owner);
    auto *opener = new QPushButton(QStringLiteral("Review run"), &owner);
    layout->addWidget(opener);
    owner.resize(390, 410);
    owner.show();
    opener->setFocus();

    Context context;
    context.label = QStringLiteral("Build the workspace from the selected source files");
    RemoteRunDialog dialog(context, QStringLiteral("orchard"), &owner);
    QFont font = dialog.font();
    font.setPointSize(14);
    dialog.setFont(font);
    const auto inputs = dialog.findChildren<QPlainTextEdit *>();
    QCOMPARE(inputs.size(), 4);
    QSignalSpy submitted(&dialog, &RemoteRunDialog::remoteJobSubmitted);
    QSignalSpy finished(&dialog, &QDialog::finished);
    dialog.openFor(opener, inputs.first(), dockpipe::ui::ContentDialog::Lifetime::Reusable);
    QTRY_COMPARE_WITH_TIMEOUT(QApplication::focusWidget(), inputs.first(), 1000);

    QCOMPARE(dialog.findChildren<QScrollArea *>().size(), 1);
    QVERIFY(dialog.width() <= owner.width());
    QVERIFY(dialog.height() <= owner.height());
    const auto buttons = dialog.findChildren<QPushButton *>();
    for (const auto *button : buttons)
        QVERIFY(actionFits(dialog, button));
    QCOMPARE(buttons.size(), 3);
    QVERIFY(!buttons.last()->isEnabled());
    QVERIFY(inputs.last()->isReadOnly());
    inputs.first()->setPlainText(QStringLiteral("src/entry.pipe"));

    owner.resize(1060, 760);
    dialog.resize(720, 640);
    QCOMPARE(inputs.first()->toPlainText(), QStringLiteral("src/entry.pipe"));
    QTest::keyClick(inputs.first(), Qt::Key_Escape);
    QCOMPARE(finished.size(), 1);
    QCOMPARE(dialog.result(), int(QDialog::Rejected));
    QCOMPARE(submitted.size(), 0);
    QTRY_COMPARE_WITH_TIMEOUT(QApplication::focusWidget(), opener, 1000);
}

void ContentFormDialogsTest::editContextKeepsExistingValuesAndReadOnlyWorkspace()
{
    if (!hasPrivateAppConfig(m_configuration))
        QSKIP("A private application configuration directory is unavailable.");

    QWidget owner;
    owner.resize(320, 430);
    owner.show();
    Context context;
    context.label = QStringLiteral("Atlas workspace");
    context.workdir = m_configuration.path();
    context.workflow = QStringLiteral("workflow-outside-catalog");
    context.workflowFile = QStringLiteral("configured-workflow.yml");
    context.extraDockpipeEnv = {QStringLiteral("FIXTURE_MODE=review")};
    EditContextDialog dialog(context, &owner);
    dialog.show();

    QCOMPARE(dialog.findChildren<QScrollArea *>().size(), 1);
    auto *buttons = dialog.findChild<QDialogButtonBox *>();
    QVERIFY(buttons && actionFits(dialog, buttons->button(QDialogButtonBox::Ok)));
    QLineEdit *workdir = nullptr;
    const auto fields = dialog.findChildren<QLineEdit *>();
    for (auto *field : fields) {
        if (field->accessibleName() == QStringLiteral("Workdir")) {
            workdir = field;
            break;
        }
    }
    QVERIFY(workdir && workdir->isReadOnly());
    QCOMPARE(workdir->text(), context.workdir);
    QCOMPARE(dialog.editedContext().workflow, context.workflow);
    QCOMPARE(dialog.editedContext().workflowFile, context.workflowFile);
    QCOMPARE(dialog.editedContext().extraDockpipeEnv, context.extraDockpipeEnv);
}

void ContentFormDialogsTest::terminalSettingsShareOneScrollAndKeepFailedEdits()
{
    if (!hasPrivateAppConfig(m_configuration))
        QSKIP("A private application configuration directory is unavailable.");

    QWidget owner;
    owner.resize(390, 400);
    owner.show();
    const auto defaults = TerminalPreferences::instance()->settings();
    TerminalSettingsDialog dialog(&owner);
    dialog.show();

    QCOMPARE(dialog.findChildren<QScrollArea *>().size(), 1);
    auto *scroll = dialog.findChild<QScrollArea *>(QStringLiteral("dialogContentScroll"));
    QVERIFY(scroll && scroll->verticalScrollBar()->maximum() > 0);
    auto *buttons = dialog.findChild<QDialogButtonBox *>();
    auto *font = dialog.findChild<QFontComboBox *>(QStringLiteral("terminalSettingsFont"));
    auto *tabs = dialog.findChild<QTabWidget *>();
    QVERIFY(buttons && font && tabs);
    auto *save = buttons->button(QDialogButtonBox::Save);
    auto *cancel = buttons->button(QDialogButtonBox::Cancel);
    QVERIFY(actionFits(dialog, save));
    QVERIFY(actionFits(dialog, cancel));

    tabs->setCurrentIndex(1);
    tabs->setCurrentIndex(0);
    font->lineEdit()->clear();
    save->click();
    auto *error = dialog.findChild<QLabel *>(QStringLiteral("terminalSettingsError"));
    QVERIFY(error && error->isVisible());
    QVERIFY(dialog.isVisible());
    QCOMPARE(font->currentText(), QString());
    QVERIFY(actionFits(dialog, save));

    cancel->click();
    QCOMPARE(dialog.result(), int(QDialog::Rejected));
    QCOMPARE(TerminalPreferences::instance()->settings().fontFamily, defaults.fontFamily);
}

int main(int argc, char **argv)
{
    if (argc > 2 && QByteArray(argv[1]) == "catalog" && QByteArray(argv[2]) == "list") {
        std::puts("{\"workflows\":[]}");
        return 0;
    }

    QTemporaryDir configuration;
    if (!configuration.isValid())
        return 1;

    configurePrivateTestSettings(configuration);
    QApplication app(argc, argv);
    app.setOrganizationName(QStringLiteral("DockpipeContentFormTests"));
    app.setApplicationName(QStringLiteral("DockpipeContentFormTests"));
    qputenv("DOCKPIPE_BIN", QCoreApplication::applicationFilePath().toUtf8());
    ContentFormDialogsTest tests(configuration);
    return QTest::qExec(&tests, argc, argv);
}

#include "ContentFormDialogsTest.moc"
