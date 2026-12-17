#include "MainWindow.h"
#include "PackageSurfacePage.h"

#include <QAction>
#include <QListWidget>
#include <QMenu>
#include <QPushButton>
#include <QtTest/QSignalSpy>
#include <QStackedWidget>
#include <QtTest/QTest>

namespace {
void clickPackage(QMenu *menu)
{
    if (!menu || !QTest::qWaitFor([&] { return menu->isVisible(); }))
        qFatal("Package menu did not open");

    QAction *target = nullptr;
    for (auto *action : menu->actions()) {
        if (action->text() != "Example Notes")
            continue;
        if (target)
            qFatal("Duplicate package menu action");
        target = action;
    }
    if (!target || !target->isEnabled())
        qFatal("Missing enabled package action");
    const QPoint point = menu->actionGeometry(target).center();
    if (menu->actionAt(point) != target)
        qFatal("Package action is not clickable");
    QTest::mouseClick(menu, Qt::LeftButton, Qt::NoModifier, point);
}
}

int testPackageNavigation(MainWindow &window, const QString &route)
{
    auto *navigation = window.findChild<QListWidget *>("workspaceNavigation");
    auto *pages = window.findChild<QStackedWidget *>("workspacePages");
    const auto entries = [&] { return navigation->findItems("Example Notes", Qt::MatchExactly); };
    if (!navigation || !pages || !QTest::qWaitFor([&] { return entries().size() == 1; }))
        qFatal("Expected one installed package entry");

    auto *page = window.findChild<PackageSurfacePage *>();
    if (!page || page->isVisible() || !page->supportsWorkflow("example-notes"))
        qFatal("Expected an idle package page with a public workflow");

    // Observe the request without starting a real workflow or opening a dialog.
    QObject::disconnect(page, &PackageSurfacePage::publicWorkflowRequested, nullptr, nullptr);
    QSignalSpy requests(page, &PackageSurfacePage::publicWorkflowRequested);
    QSignalSpy snapshots(page, &PackageSurfacePage::instanceStatesObserved);
    if (route == "compact") {
        window.resize(670, 740);
        auto *button = window.findChild<QPushButton *>("compactWorkspaceNavigation");
        if (!button || !QTest::qWaitFor([&] { return button->isVisible() && !navigation->isVisible(); }))
            qFatal("Compact navigation unavailable");
        QTest::mouseClick(button, Qt::LeftButton);
        clickPackage(button->menu());
    } else if (route == "view") {
        auto *view = window.findChild<QMenu *>("workspaceViewMenu");
        if (!view)
            qFatal("View menu unavailable");
        view->popup(window.mapToGlobal(QPoint(50, 80)));
        clickPackage(view);
    } else if (route == "keyboard") {
        navigation->setCurrentItem(entries().first());
        if (!QTest::qWaitFor([&] { return !snapshots.isEmpty(); })
            || snapshots.last().at(1).toLongLong() <= 0 || pages->currentWidget() != page
            || !requests.isEmpty())
            qFatal("Passive selection must refresh without launching");
        snapshots.clear();
        QTest::keyClick(navigation, Qt::Key_Return);
    } else if (route == "sidebar") {
        navigation->scrollToItem(entries().first());
        const auto point = navigation->visualItemRect(entries().first()).center();
        if (!navigation->isVisible() || !navigation->viewport()->rect().contains(point))
            qFatal("Package row is not visible");
        QTest::mouseClick(navigation->viewport(), Qt::LeftButton, Qt::NoModifier, point);
    } else {
        qFatal("Unknown package navigation route");
    }

    if (!QTest::qWaitFor([&] { return !snapshots.isEmpty(); })
        || snapshots.last().at(1).toLongLong() <= 0 || pages->currentWidget() != page
        || requests.size() != 1 || requests.first().at(0).toString() != "example-notes"
        || requests.first().at(1).toString() != "example.notes"
        || requests.first().at(2).toString() != "open-on-navigation.notes"
        || !requests.first().at(3).toString().isEmpty())
        qFatal("Expected one notes launch from a fresh snapshot via %s", qPrintable(route));
    return 0;
}
