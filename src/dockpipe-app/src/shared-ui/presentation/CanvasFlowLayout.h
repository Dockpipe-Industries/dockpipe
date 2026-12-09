#pragma once

#include <QMargins>
#include <QPointF>
#include <QRectF>
#include <QSizeF>
#include <QVector>

#include <algorithm>
#include <optional>

namespace dockpipe::ui {

struct CanvasFlowCard {
    QSizeF size;
    std::optional<QPointF> fixedPosition;
};

struct CanvasFlowGroup {
    QVector<CanvasFlowCard> cards;
    QMarginsF margins;
    qsizetype preferredRows = 7;
};

// Pack ordered groups left-to-right in shelves, preserving the order of cards
// within each group. Inputs and results are in logical units at natural size.
inline QVector<QVector<QPointF>> arrangeCanvasFlow(const QVector<CanvasFlowGroup> &groups,
                                                    qreal width, QSizeF gap)
{
    QVector<QRectF> fixed;
    for (const auto &group : groups) {
        for (const auto &card : group.cards) {
            if (card.fixedPosition)
                fixed.append(QRectF(*card.fixedPosition, card.size));
        }
    }

    QVector<QVector<QPointF>> positions;
    positions.reserve(groups.size());
    qreal left = 0;
    qreal shelfTop = 0;
    qreal shelfBottom = 0;

    for (const auto &group : groups) {
        auto &placed = positions.emplaceBack();
        if (group.cards.isEmpty())
            continue;

        placed.reserve(group.cards.size());
        const bool fullyPinned = std::all_of(group.cards.cbegin(), group.cards.cend(),
            [](const CanvasFlowCard &card) { return card.fixedPosition.has_value(); });
        if (fullyPinned) {
            for (const auto &card : group.cards)
                placed.append(*card.fixedPosition);
            continue;
        }

        qreal cardWidth = 0;
        for (const auto &card : group.cards)
            cardWidth = qMax(cardWidth, card.size.width());
        const qreal columnPitch = cardWidth + gap.width();
        const qreal sideMargins = group.margins.left() + group.margins.right();
        const auto fittingColumns = [&](qreal available) {
            const qreal capacity = (available - sideMargins + gap.width()) / columnPitch;
            return qsizetype(qBound(0.0, capacity, qreal(group.cards.size())));
        };

        const qsizetype rows = qMax(qsizetype(1), group.preferredRows);
        const qsizetype desired = 1 + (group.cards.size() - 1) / rows;
        const qsizetype columnsAtFullWidth = qBound(qsizetype(1), desired,
            qMax(qsizetype(1), fittingColumns(width)));
        qsizetype columns = columnsAtFullWidth;
        if (left > 0) {
            const qsizetype remaining = fittingColumns(width - left);
            // Use a partially filled shelf if the group can keep nearly all
            // of its columns there. Otherwise it gets the full next shelf.
            if (remaining >= columns || (columns >= 4 && remaining + 1 == columns)) {
                columns = qMin(columns, remaining);
            } else {
                left = 0;
                shelfTop = shelfBottom + gap.height();
            }
        }

        qreal rowTop = shelfTop + group.margins.top();
        qreal rowHeight = 0;
        qsizetype column = 0;
        for (const auto &card : group.cards) {
            if (card.fixedPosition) {
                placed.append(*card.fixedPosition);
                continue;
            }

            qreal x = left + group.margins.left() + column * columnPitch;
            QRectF bounds(QPointF(x, rowTop), card.size);
            const auto overlapsFixed = [&fixed, &bounds] {
                return std::any_of(fixed.cbegin(), fixed.cend(), [&bounds](const QRectF &other) {
                    return other.intersects(bounds);
                });
            };
            while (overlapsFixed()) {
                rowHeight = qMax(rowHeight, card.size.height());
                ++column;
                if (column == columns) {
                    column = 0;
                    rowTop += rowHeight + gap.height();
                    rowHeight = 0;
                }
                x = left + group.margins.left() + column * columnPitch;
                bounds.moveTopLeft(QPointF(x, rowTop));
            }

            placed.append(bounds.topLeft());
            shelfBottom = qMax(shelfBottom, bounds.bottom() + group.margins.bottom());
            rowHeight = qMax(rowHeight, card.size.height());
            if (++column == columns) {
                column = 0;
                rowTop += rowHeight + gap.height();
                rowHeight = 0;
            }
        }
        left += columns * columnPitch + sideMargins;
    }
    return positions;
}

}
