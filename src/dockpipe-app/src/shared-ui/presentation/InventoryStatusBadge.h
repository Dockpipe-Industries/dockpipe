#pragma once

#include <QApplication>
#include <QPainter>
#include <QStyle>
#include <QStyledItemDelegate>

namespace dockpipe::ui {

enum class InventoryStatusTone { Neutral, Positive, Warning, Error };

inline QFont inventoryStatusFont(QFont font)
{
    font.setWeight(QFont::DemiBold);
    return font;
}

inline QColor inventoryStatusColor(InventoryStatusTone tone, bool dark)
{
    switch (tone) {
    case InventoryStatusTone::Positive:
        return QColor(dark ? "#83d4b0" : "#226e4c");
    case InventoryStatusTone::Warning:
        return QColor(dark ? "#e9c078" : "#896115");
    case InventoryStatusTone::Error:
        return QColor(dark ? "#f19ba4" : "#ab3544");
    case InventoryStatusTone::Neutral:
        return QColor(dark ? "#a8b6c8" : "#596b82");
    }

    return {};
}

inline void paintInventoryStatusBadge(QPainter &painter, const QStyleOptionViewItem &option,
                                      const QString &label, InventoryStatusTone tone)
{
    constexpr int cellMargin = 8;
    constexpr int badgePadding = 10;
    if (label.isEmpty() || option.rect.width() <= 2 * (cellMargin + badgePadding))
        return;

    const bool dark = option.palette.color(QPalette::Base).lightness() < 128;
    const QColor textColor = inventoryStatusColor(tone, dark);
    QColor fill = textColor;
    fill.setAlpha(dark ? 32 : 22);

    const QFont font = inventoryStatusFont(option.font);
    const QFontMetrics metrics(font);
    const int width = qMin(metrics.horizontalAdvance(label) + 2 * badgePadding, option.rect.width() - 2 * cellMargin);
    const int height = qMin(metrics.height() + 6, option.rect.height());
    const QRect leadingRect(option.rect.left() + cellMargin, option.rect.center().y() - height / 2, width, height);
    const QRect badge = QStyle::visualRect(option.direction, option.rect, leadingRect);
    const QString elided = metrics.elidedText(label, Qt::ElideRight, width - 2 * badgePadding);

    painter.save();
    painter.setRenderHint(QPainter::Antialiasing);
    painter.setFont(font);
    painter.setBrush(fill);
    painter.setPen(Qt::NoPen);
    painter.drawRoundedRect(badge, 5, 5);
    painter.setPen(textColor);
    painter.drawText(badge, Qt::AlignCenter, elided);
    painter.restore();
}

class InventoryStatusBadge final : public QStyledItemDelegate {
public:
    static constexpr int toneRole = Qt::UserRole + 1;

    explicit InventoryStatusBadge(QObject *parent) : QStyledItemDelegate(parent) {}

    QSize sizeHint(const QStyleOptionViewItem &option, const QModelIndex &index) const override
    {
        const QString label = index.data(Qt::DisplayRole).toString();
        const QFontMetrics metrics(inventoryStatusFont(option.font));
        return QStyledItemDelegate::sizeHint(option, index).expandedTo({metrics.horizontalAdvance(label) + 36,
                                                                      metrics.height() + 12});
    }

    void paint(QPainter *painter, const QStyleOptionViewItem &option, const QModelIndex &index) const override
    {
        QStyleOptionViewItem cell(option);
        initStyleOption(&cell, index);
        const QString label = cell.text;
        cell.text.clear();
        const QStyle *style = cell.widget ? cell.widget->style() : QApplication::style();
        style->drawControl(QStyle::CE_ItemViewItem, &cell, painter, cell.widget);
        const auto tone = static_cast<InventoryStatusTone>(index.data(toneRole).toInt());
        paintInventoryStatusBadge(*painter, cell, label, tone);
    }
};

} // namespace dockpipe::ui
