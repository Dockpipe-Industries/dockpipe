#include "WorkspaceNavigationList.h"

#include <QCoreApplication>
#include <QKeyEvent>
#include <QPushButton>
#include <QStyle>
#include <QTimer>

WorkspaceNavigationList::WorkspaceNavigationList(QWidget *parent)
    : QListWidget(parent)
{
}

void WorkspaceNavigationList::ensureCurrentItemVisible()
{
    if (m_visibilityUpdateQueued)
        return;
    m_visibilityUpdateQueued = true;
    // Wait for the viewport and scroll range to reflect the completed layout.
    QTimer::singleShot(0, this, [this]() {
        m_visibilityUpdateQueued = false;
        if (currentItem() && !currentItem()->isHidden())
            scrollToItem(currentItem(), QAbstractItemView::EnsureVisible);
    });
}

void WorkspaceNavigationList::updateCompactButton(QPushButton &button, int availableWidth) const
{
    const auto *selected = currentItem();
    if (!selected || selected->isHidden()) {
        const auto label = QCoreApplication::translate("WorkspaceNavigationList", "Navigate…");
        button.setText(label);
        button.setAccessibleName(label);
        return;
    }

    const QString title = selected->text();
    const int styleMargins = 2 * button.style()->pixelMetric(QStyle::PM_ButtonMargin, nullptr, &button);
    const int indicatorWidth = button.style()->pixelMetric(QStyle::PM_MenuButtonIndicator, nullptr, &button);
    const int textWidth = qMax(0, qMin(availableWidth, button.maximumWidth()) - styleMargins - indicatorWidth);
    QString visible = button.fontMetrics().elidedText(title, Qt::ElideRight, textWidth);
    visible.replace(QLatin1Char('&'), QStringLiteral("&&"));
    button.setText(visible);
    button.setAccessibleName(QCoreApplication::translate("WorkspaceNavigationList", "Navigate workspace. Current page %1")
                                 .arg(title));
}

void WorkspaceNavigationList::keyPressEvent(QKeyEvent *event)
{
    // Item views can treat Return as an edit request on macOS.
    if (event->key() == Qt::Key_Return || event->key() == Qt::Key_Enter) {
        event->accept();
        auto *item = currentItem();
        if (item && item->flags().testFlag(Qt::ItemIsEnabled) && !event->isAutoRepeat())
            emit activated(currentIndex());
        return;
    }
    QListWidget::keyPressEvent(event);
}

void WorkspaceNavigationList::resizeEvent(QResizeEvent *event)
{
    QListWidget::resizeEvent(event);
    ensureCurrentItemVisible();
}

void WorkspaceNavigationList::showEvent(QShowEvent *event)
{
    QListWidget::showEvent(event);
    ensureCurrentItemVisible();
}
