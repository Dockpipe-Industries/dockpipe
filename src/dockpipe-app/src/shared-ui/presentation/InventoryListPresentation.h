#pragma once

#include <QAbstractItemView>

namespace dockpipe::ui {

enum class InventoryListStyle { Inset, Inventory, Embedded };

inline void styleInventoryList(QAbstractItemView &view, InventoryListStyle style)
{
    view.setProperty("dockpipeInventoryList", true);
    view.setProperty("dockpipeInventoryInset", style == InventoryListStyle::Inset);
    view.setProperty("dockpipeInventoryEmbedded", style == InventoryListStyle::Embedded);
    if (style == InventoryListStyle::Inset)
        view.setAlternatingRowColors(true);
}

} // namespace dockpipe::ui
