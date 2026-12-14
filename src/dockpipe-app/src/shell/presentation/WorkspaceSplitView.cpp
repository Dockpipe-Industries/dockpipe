#include "WorkspaceSplitView.h"

#include <QSignalBlocker>
#include <QStackedWidget>

WorkspaceSplitView::WorkspaceSplitView(QStackedWidget *pages)
    : QSplitter(Qt::Horizontal), m_pages(pages)
{
    setObjectName(QStringLiteral("workspaceSplitView"));
    setChildrenCollapsible(false);
    addWidget(pages);
    setStretchFactor(0, 1);
}

bool WorkspaceSplitView::showBeside(QWidget *page)
{
    if (!page || page == m_pages->currentWidget() || page == m_placeholder)
        return false;
    if (page == m_sidePage)
        return true;
    if (m_pages->indexOf(page) < 0)
        return false;

    restorePage();

    // Navigation and dashboard actions address pages by index. Keep the slot
    // occupied while the existing view is beside the selected package.
    const QSignalBlocker blocker(m_pages);
    const int index = m_pages->indexOf(page);
    m_placeholder = new QWidget;
    m_pages->removeWidget(page);
    m_pages->insertWidget(index, m_placeholder);

    m_sidePage = page;
    addWidget(page);
    setStretchFactor(1, 1);
    page->show();

    // QSplitter treats sizes as pixels and clamps each to its minimum.
    const int extent = orientation() == Qt::Horizontal ? width() : height();
    const int side = extent * 2 / 5;
    setSizes({extent - side, side});
    return true;
}

void WorkspaceSplitView::restorePage()
{
    if (!m_sidePage)
        return;

    const QSignalBlocker blocker(m_pages);
    const int index = m_pages->indexOf(m_placeholder);
    const bool selected = m_pages->currentWidget() == m_placeholder;
    m_pages->removeWidget(m_placeholder);
    delete m_placeholder;
    m_placeholder = nullptr;

    m_sidePage->hide();
    m_pages->insertWidget(index, m_sidePage);
    if (selected)
        m_pages->setCurrentWidget(m_sidePage);
    m_sidePage = nullptr;
}
