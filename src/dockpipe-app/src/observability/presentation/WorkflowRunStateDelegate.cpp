#include "WorkflowRunStateDelegate.h"
#include "InventoryStatusBadge.h"

#include <QApplication>
#include <QPainter>
#include <QStyle>

WorkflowRunStateDelegate::WorkflowRunStateDelegate(QObject *parent) : QStyledItemDelegate(parent) {}

QString WorkflowRunStateDelegate::label(const QString &state)
{
    if (state == "running")
        return tr("Running");
    if (state == "succeeded")
        return tr("Succeeded");
    if (state == "failed")
        return tr("Failed");
    if (state == "cancelled")
        return tr("Cancelled");
    if (state == "terminated")
        return tr("Terminated");
    if (state == "unverified")
        return tr("Unverified");
    return state.isEmpty() ? tr("Unavailable") : state;
}

QString WorkflowRunStateDelegate::tone(const QString &state)
{
    if (state == "running" || state == "succeeded")
        return "positive";
    if (state == "failed")
        return "error";
    if (state == "unverified")
        return "warning";
    return "neutral";
}

QSize WorkflowRunStateDelegate::sizeHint(const QStyleOptionViewItem &option, const QModelIndex &index) const
{
    const QFontMetrics metrics(dockpipe::ui::inventoryStatusFont(option.font));
    return {metrics.horizontalAdvance(label(index.data(Qt::UserRole + 1).toString())) + 36,
            qMax(48, metrics.height() + 12)};
}

void WorkflowRunStateDelegate::paint(QPainter *painter, const QStyleOptionViewItem &option, const QModelIndex &index) const
{
    QStyleOptionViewItem background = option;
    initStyleOption(&background, index);
    background.text.clear();
    QStyle *style = option.widget ? option.widget->style() : QApplication::style();
    style->drawControl(QStyle::CE_ItemViewItem, &background, painter, option.widget);

    const QString state = index.data(Qt::UserRole + 1).toString();
    const QString kind = tone(state);
    using dockpipe::ui::InventoryStatusTone;
    auto statusTone = InventoryStatusTone::Neutral;
    if (kind == "positive")
        statusTone = InventoryStatusTone::Positive;
    else if (kind == "error")
        statusTone = InventoryStatusTone::Error;
    else if (kind == "warning")
        statusTone = InventoryStatusTone::Warning;

    dockpipe::ui::paintInventoryStatusBadge(*painter, option, label(state), statusTone);
}
