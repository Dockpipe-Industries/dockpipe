#pragma once

namespace dockpipe::ui {

inline constexpr int compactWidth = 600;
inline constexpr int expandedWidth = 840;
inline constexpr int touchTarget = 48;

enum class WidthClass { Compact, Medium, Expanded };

constexpr WidthClass widthClass(int logicalWidth)
{
    if (logicalWidth < compactWidth)
        return WidthClass::Compact;
    if (logicalWidth < expandedWidth)
        return WidthClass::Medium;
    return WidthClass::Expanded;
}

} // namespace dockpipe::ui
