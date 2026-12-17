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
    connect(this, &QSplitter::splitterMoved, this, [this] {
        const auto panes = sizes();
        if (!m_sidePage || panes.size() != 2 || panes[0] <= 0 || panes[1] <= 0)
            return;

        const double share = double(panes[1]) / (panes[0] + panes[1]);
        if (orientation() == Qt::Horizontal)
            m_horizontalShare = share;
        else
            m_verticalShare = share;
    });
}

int WorkspaceSplitView::sidePageIndex() const
{
    return m_placeholder ? m_pages->indexOf(m_placeholder) : -1;
}

void WorkspaceSplitView::setLayoutOrientation(Qt::Orientation direction)
{
    if (orientation() == direction)
        return;

    setOrientation(direction);
    if (m_sidePage)
        applySideSize();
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

    applySideSize();
    return true;
}

void WorkspaceSplitView::applySideSize()
{
    // Only an explicit handle movement should replace the user's preferred
    // share. An individual tool can temporarily require a larger minimum.
    const bool horizontal = orientation() == Qt::Horizontal;
    const int extent = qMax(1, (horizontal ? width() : height()) - handleWidth());
    const double share = horizontal ? m_horizontalShare : m_verticalShare;
    const int side = qRound(extent * share);
    setSizes({extent - side, side});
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
