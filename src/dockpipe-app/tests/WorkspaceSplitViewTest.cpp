#include "WorkspaceSplitView.h"

#include <QApplication>
#include <QLineEdit>
#include <QStackedWidget>

int main(int argc, char **argv)
{
    QApplication app(argc, argv);
    auto *pages = new QStackedWidget;
    auto *terminal = new QLineEdit;
    auto *browser = new QLineEdit;
    auto *package = new QLineEdit;
    for (auto *pane : {terminal, browser, package})
        pane->setSizePolicy(QSizePolicy::Expanding, QSizePolicy::Expanding);
    pages->addWidget(terminal);
    pages->addWidget(browser);
    pages->addWidget(package);
    pages->setCurrentWidget(package);

    WorkspaceSplitView split(pages);
    split.resize(1200, 720);
    split.show();
    terminal->setText("existing session");
    package->setText("unsent draft");
    int changes = 0;
    QObject::connect(pages, &QStackedWidget::currentChanged, [&changes] { ++changes; });

    if (split.showBeside(package) || split.showBeside(nullptr))
        qFatal("Cannot move the current page or an absent page");

    for (int iteration = 0; iteration < 3; ++iteration) {
        if (!split.showBeside(terminal) || !split.showBeside(terminal))
            qFatal("Could not show the existing terminal");
        if (pages->currentWidget() != package || pages->currentIndex() != 2 || pages->count() != 3)
            qFatal("Navigation moved when opening the side view");
        if (split.sidePage() != terminal || !terminal->isVisible() || split.count() != 2)
            qFatal("Terminal is missing or duplicated");
        if (terminal->width() < split.width() / 3 || terminal->width() > split.width() / 2)
            qFatal("The side view did not receive a usable share of the workspace");
        if (!split.showBeside(browser) || pages->widget(0) != terminal || terminal->isVisible())
            qFatal("Switching tools did not restore the terminal");

        split.restorePage();
        split.restorePage();
        if (split.count() != 1 || pages->widget(1) != browser || changes != 0)
            qFatal("Restoring the browser changed navigation");
    }

    split.showBeside(terminal);
    if (split.sidePageIndex() != 0)
        qFatal("The side page lost its navigation slot");

    // Simulate the sizes and notification produced by a divider drag.
    split.setSizes({300, 900});
    split.splitterMoved(split.sizes().first(), 1);
    split.showBeside(browser);
    if (split.sidePageIndex() != 1 || browser->width() < 870)
        qFatal("Switching tools discarded the horizontal split");

    split.setLayoutOrientation(Qt::Vertical);
    if (browser->height() < 270 || browser->height() > 300)
        qFatal("Stacked tools inherited the horizontal split");
    split.setSizes({480, 240});
    split.splitterMoved(split.sizes().first(), 1);
    split.restorePage();
    if (split.sidePageIndex() != -1)
        qFatal("Closed tool still has a navigation slot");
    split.showBeside(terminal);
    if (terminal->height() < 230 || terminal->height() > 250)
        qFatal("Reopening a side tool discarded the vertical split");
    split.setLayoutOrientation(Qt::Horizontal);
    if (terminal->width() < 870)
        qFatal("Changing orientation discarded the horizontal split");

    pages->setCurrentIndex(0);
    split.restorePage();
    if (pages->currentWidget() != terminal || !terminal->isVisible() || changes != 1)
        qFatal("Navigation to the side tool lost the selected page");
    if (terminal->text() != "existing session" || package->text() != "unsent draft")
        qFatal("A view lost its state");
    return 0;
}
