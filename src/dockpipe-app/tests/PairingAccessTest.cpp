#include "LocalWorkerDialog.h"
#include "Theme.h"
#include "PairingAccessDialog.h"

#include <QCheckBox>
#include <QComboBox>
#include <QFile>
#include <QLabel>
#include <QListWidget>
#include <QPushButton>
#include <QStackedWidget>
#include <QScrollArea>
#include <QScrollBar>
#include <QTemporaryDir>
#include <QTest>

class PairingAccessTest : public QObject {
    Q_OBJECT

private slots:
    void responsiveSelectionAndRetry()
    {
        PairingAccessDialog dialog(nullptr, "phone", "test-code",
                                   {{"first", QString(64, 'a'), true}, {"second", QString(64, 'b')}}, false);
        auto *list = dialog.findChild<QListWidget *>("pairingMachineList");
        auto *selector = dialog.findChild<QComboBox *>("pairingAccessMachine");
        auto *preset = dialog.findChild<QComboBox *>("pairingPreset");
        auto *approve = dialog.findChild<QPushButton *>("approvePairingAccess");
        auto *pages = dialog.findChild<QStackedWidget *>("pairingAccessFeatures");
        QVERIFY(list && selector && preset && approve && pages);

        previewDockpipeLauncherTheme(*qApp, LauncherThemeMode::Dark);
        dialog.resize(1100, 720);
        dialog.show();
        QVERIFY(list->isVisible());
        QVERIFY(!selector->isVisible());
        QVERIFY(!approve->isEnabled());
        QVERIFY(list->item(0)->text().contains("This computer"));

        emit preset->activated(2);
        QVERIFY(!approve->isEnabled());
        QVERIFY(list->item(0)->text().contains("1 to fix"));
        auto *first = pages->currentWidget();
        auto *terminal = first->findChild<QCheckBox *>("permission-terminal.host");
        QVERIFY(terminal && terminal->isChecked());
        terminal->click();
        QVERIFY(approve->isEnabled());

        list->setCurrentRow(1);
        emit preset->activated(1);
        QVERIFY(!pages->currentWidget()->findChild<QCheckBox *>("permission-files.write")->isChecked());
        QVERIFY(pages->currentWidget()->findChild<QCheckBox *>("permission-files.read")->isChecked());

        dialog.resize(490, 640);
        QTRY_VERIFY(selector->isVisible());
        QTRY_COMPARE(dialog.width(), 490);
        auto *scroll = qobject_cast<QScrollArea *>(pages->currentWidget());
        QVERIFY(scroll);
        QTRY_COMPARE(scroll->horizontalScrollBar()->maximum(), 0);
        QVERIFY(!list->isVisible());
        QCOMPARE(selector->currentIndex(), 1);
        selector->setCurrentIndex(0);
        QCOMPARE(pages->currentWidget(), first);
        QVERIFY(!terminal->isChecked());

        QJsonArray submitted;
        dialog.submit = [&](const QJsonArray &grants) { submitted = grants; };
        approve->click();
        QCOMPARE(submitted.size(), 2);
        QVERIFY(!approve->isEnabled());
        const auto previous = submitted;
        dialog.submissionFinished(false, "Retry");
        QVERIFY(dialog.isVisible());
        QVERIFY(approve->isEnabled());
        submitted = {};
        approve->click();
        QCOMPARE(submitted, previous);
        dialog.submissionFinished(true, {});
        QCOMPARE(dialog.result(), int(QDialog::Accepted));
    }

    void validateEveryMachine()
    {
        PairingAccessDialog dialog(nullptr, "phone", "code", {{"one", "a"}, {"two", "b"}}, false);
        auto *selector = dialog.findChild<QComboBox *>("pairingAccessMachine");
        auto *approve = dialog.findChild<QPushButton *>("approvePairingAccess");
        auto *pages = dialog.findChild<QStackedWidget *>("pairingAccessFeatures");
        QVERIFY(selector && pages && approve);

        pages->widget(0)->findChild<QCheckBox *>("permission-desktop.administrator-input")->click();
        pages->widget(1)->findChild<QCheckBox *>("permission-files.read")->click();
        QVERIFY(selector->itemText(0).contains("1 to fix"));
        QVERIFY(selector->itemText(1).contains("1 to fix"));
        QVERIFY(!approve->isEnabled());

        pages->widget(0)->findChild<QCheckBox *>("permission-desktop.view")->click();
        pages->widget(0)->findChild<QCheckBox *>("permission-desktop.control")->click();
        QVERIFY(!approve->isEnabled());
        pages->widget(1)->findChild<QComboBox *>("accessScopeMode")->setCurrentIndex(1);
        QVERIFY(approve->isEnabled());
    }

#ifndef Q_OS_WIN
    void localWorker_data()
    {
        QTest::addColumn<bool>("matching");
        QTest::newRow("match") << true;
        QTest::newRow("wrong-code") << false;
    }

    void localWorker()
    {
        QFETCH(bool, matching);
        QTemporaryDir directory;
        QVERIFY(directory.isValid());
        QFile script(directory.filePath("fixture"));
        QVERIFY(script.open(QIODevice::WriteOnly));
        script.write(QByteArray(R"FIX(#!/bin/sh
cd "$(dirname "$0")" || exit 1
case "$2" in
    pairing-open) exit 0 ;;
    pair)
        echo '{"node":"local","status":"pending","code":"sample"}'
        while [ ! -f approved ]; do
            sleep 0.05
        done
        ;;
    pairings)
        echo '[{"node":"local","status":"pending","code":"CODE"}]'
        ;;
    approve)
        test "$4" = sample || exit 1
        touch approved
        sleep 0.15
        ;;
    enable-local-worker)
        test -f approved || exit 1
        touch enabled
        ;;
    service)
        test -f enabled || exit 1
        touch installed
        ;;
    *) exit 1 ;;
esac
)FIX").replace("CODE", matching ? "sample" : "different"));
        script.close();
        QVERIFY(script.setPermissions(QFileDevice::ReadOwner | QFileDevice::ExeOwner));

        LocalWorkerDialog dialog(nullptr, script.fileName(), "https://example.invalid", "local", false);
        dialog.show();
        auto *action = dialog.findChild<QPushButton *>("localWorkerAction");
        QVERIFY(action);
        action->click();
        QTRY_VERIFY(action->isEnabled());
        QVERIFY(!QFile::exists(directory.filePath("approved")));
        if (!matching) {
            QCOMPARE(action->text(), QString("Check again"));
            return;
        }

        QCOMPARE(action->text(), QString("Approve with security key"));
        action->click();
        QTRY_COMPARE(action->text(), QString("Enable worker"));
        QVERIFY(!QFile::exists(directory.filePath("installed")));
        action->click();
        QTRY_VERIFY(QFile::exists(directory.filePath("installed")));
    }
#endif
};

QTEST_MAIN(PairingAccessTest)
#include "PairingAccessTest.moc"
