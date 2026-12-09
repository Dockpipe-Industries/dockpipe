#include "WorkspaceMachineMenu.h"
#include "MonitoringMachineSelector.h"
#include "Theme.h"

#include <QAccessible>
#include <QAction>
#include <QMenu>
#include <QSignalSpy>
#include <QTest>
#include <QVBoxLayout>

class WorkspaceMachineMenuTest final : public QObject {
    Q_OBJECT
private slots:
    void unselectedMachinePickerPaintsItsPlaceholder_data()
    {
        QTest::addColumn<bool>("dark");
        QTest::newRow("light") << false;
        QTest::newRow("dark") << true;
    }

    void unselectedMachinePickerPaintsItsPlaceholder()
    {
        QFETCH(bool, dark);
        previewDockpipeLauncherTheme(*qApp, dark ? LauncherThemeMode::Dark : LauncherThemeMode::Light);

        dockpipe::ui::MachineSelectionComboBox picker(QStringLiteral("Machine"));
        picker.resize(250, 48);
        picker.show();
        const QImage empty = picker.grab().toImage();

        picker.setPlaceholderText(QStringLiteral("Choose a paired computer"));
        dockpipe::ui::refreshMachineSelectionLabel(picker);
        QCOMPARE(picker.currentIndex(), -1);
        QCOMPARE(picker.toolTip(), picker.placeholderText());
        const QImage withPlaceholder = picker.grab().toImage();
        const QRect labelArea = empty.rect().adjusted(12, 5, -36, -5);
        QVERIFY(empty.copy(labelArea) != withPlaceholder.copy(labelArea));
    }

    void selectorsKeepLegibleTextAcrossThemes_data()
    {
        QTest::addColumn<bool>("dark");
        QTest::newRow("light") << false;
        QTest::newRow("dark") << true;
    }

    void selectorsKeepLegibleTextAcrossThemes()
    {
        QFETCH(bool, dark);
        previewDockpipeLauncherTheme(*qApp, dark ? LauncherThemeMode::Dark : LauncherThemeMode::Light);

        QWidget window;
        auto *layout = new QVBoxLayout(&window);
        auto *workspace = new WorkspaceMachineMenu;
        auto *monitoring = new MonitoringMachineSelector;
        layout->addWidget(workspace, 0, Qt::AlignLeft);
        layout->addWidget(monitoring, 0, Qt::AlignLeft);
        window.resize(720, 250);
        window.show();
        QApplication::processEvents();

        QVERIFY(workspace->width() >= workspace->fontMetrics().horizontalAdvance(workspace->text()));
        QCOMPARE(workspace->height(), monitoring->height());
        const QImage trigger = workspace->grab().toImage();
        const QColor surface = trigger.pixelColor(18, trigger.height() / 4);
        QCOMPARE(surface.lightness() < 128, dark);

        const QString machine = QStringLiteral("Übersetzter Rechnername für das Kundenprojekt ").repeated(8).trimmed();
        monitoring->setNodes({machine});
        monitoring->setCurrentIndex(monitoring->findData(machine));
        workspace->setCurrent(QJsonObject{{"node", machine}}, {});
        window.resize(320, 250);
        QApplication::processEvents();

        for (QWidget *control : {static_cast<QWidget *>(workspace), static_cast<QWidget *>(monitoring)}) {
            QVERIFY(control->width() <= window.width());
            QVERIFY(control->width() < control->fontMetrics().horizontalAdvance(machine));
            QVERIFY(control->toolTip().contains(machine));
            const auto accessible = QAccessible::queryAccessibleInterface(control);
            QVERIFY(accessible);
            const QString name = accessible->text(QAccessible::Name);
            const QString value = accessible->text(QAccessible::Value);
            QVERIFY(name.contains(machine) || value.contains(machine));
        }

        QVERIFY(QMetaObject::invokeMethod(workspace->menu(), "aboutToShow"));
        bool missingSelectionFound = false;
        for (const auto *action : workspace->menu()->actions()) {
            if (action->isChecked() && !action->isEnabled() && action->text().contains(machine))
                missingSelectionFound = true;
        }
        QVERIFY(missingSelectionFound);

        monitoring->setNodes({});
        QCOMPARE(monitoring->currentData().toString(), machine);
        QVERIFY(monitoring->currentText().contains(QStringLiteral("unavailable")));
    }

    void keyboardOpensAndDismissesWorkspacePopup()
    {
        QWidget window;
        QVBoxLayout layout(&window);
        WorkspaceMachineMenu selector(&window);
        layout.addWidget(&selector);
        window.show();
        selector.setFocus();
        QTRY_VERIFY(selector.hasFocus());
        QTest::keyClick(&selector, Qt::Key_Down);
        QTRY_VERIFY(selector.menu()->isVisible());
        QVERIFY(selector.menu()->actions().first()->isChecked());

        QTest::keyClick(selector.menu(), Qt::Key_Escape);
        QTRY_VERIFY(!selector.menu()->isVisible());
        QTRY_VERIFY(selector.hasFocus());

        QSignalSpy selected(&selector, &WorkspaceMachineMenu::contextRequested);
        QTest::mouseClick(&selector, Qt::LeftButton);
        QTRY_VERIFY(selector.menu()->isVisible());
        QTest::keyClick(selector.menu(), Qt::Key_Down);
        QCOMPARE(selector.menu()->activeAction(), selector.menu()->actions().first());
        QTest::keyClick(selector.menu(), Qt::Key_Return);
        QTRY_COMPARE(selected.size(), 1);
        QTRY_VERIFY(!selector.menu()->isVisible());
    }

    void unavailableSelectionNeverBecomesLocal()
    {
        WorkspaceMachineMenu selector;
        const QJsonObject target{{"node", "worker"}, {"fingerprint", QString(64, 'a')},
                                 {"generation", QString(64, 'b')}};
        const QJsonObject root{{"id", "source"}, {"name", "Project"}, {"files_read", true}};
        selector.setAccessUnlocked(true);
        selector.setCatalog({QJsonObject{{"target", target}, {"roots", QJsonArray{root}}}});
        selector.setCurrent(target, QStringLiteral("source"));
        QVERIFY(selector.text().contains(QStringLiteral("Project")));
        selector.setCatalog({});
        QCOMPARE(selector.currentTarget(), target);
        QCOMPARE(selector.currentRoot(), QStringLiteral("source"));
        QVERIFY(selector.text().contains(QStringLiteral("Unavailable")));
        selector.setAccessUnlocked(false);
        QVERIFY(selector.text().contains(QStringLiteral("Locked")));
        QCOMPARE(selector.currentTarget(), target);
    }
    void requestDoesNotCommitBeforeDraftApproval()
    {
        WorkspaceMachineMenu selector;
        const QJsonObject target{{"node", "worker"}, {"fingerprint", QString(64, 'a')},
                                 {"generation", QString(64, 'b')}};
        selector.setAccessUnlocked(true);
        selector.setCatalog({QJsonObject{{"target", target}, {"roots", QJsonArray{
            QJsonObject{{"id", "source"}, {"name", "Project"}}}}}});
        QSignalSpy requested(&selector, &WorkspaceMachineMenu::contextRequested);
        QVERIFY(QMetaObject::invokeMethod(selector.menu(), "aboutToShow"));
        QMenu *machine = nullptr;
        for (auto *action : selector.menu()->actions()) {
            if (action->menu())
                machine = action->menu();
        }
        QVERIFY(machine);
        QCOMPARE(machine->actions().size(), 1);
        machine->actions().first()->trigger();
        QCOMPARE(requested.size(), 1);
        QCOMPARE(requested.first().at(0).toJsonObject(), target);
        QCOMPARE(requested.first().at(1).toString(), QStringLiteral("source"));
        QVERIFY(selector.currentTarget().isEmpty());
        selector.setCurrent(target, QStringLiteral("source"));
        QCOMPARE(selector.currentTarget(), target);
    }
};

QTEST_MAIN(WorkspaceMachineMenuTest)
#include "WorkspaceMachineMenuTest.moc"
