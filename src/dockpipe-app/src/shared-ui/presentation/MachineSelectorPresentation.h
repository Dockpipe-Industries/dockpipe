#pragma once

#include "ResponsiveWidth.h"

#include <QFontMetrics>
#include <QString>
#include <QWidget>

namespace dockpipe::ui {

inline void styleMachineSelector(QWidget &control)
{
    control.setProperty("machineSelector", true);
    control.setFocusPolicy(Qt::StrongFocus);
    control.setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Fixed);
}

inline int machineSelectorWidth(const QFontMetrics &font, const QString &label, int chromeWidth)
{
    const int preferredTextWidth = 28 * font.horizontalAdvance(QLatin1Char('0'));
    const int labelWidth = qMin(font.horizontalAdvance(label), preferredTextWidth);
    return qMax(touchTarget, labelWidth + chromeWidth);
}

inline int machineSelectorHeight(int styledHeight)
{
    return qMax(touchTarget, styledHeight);
}

} // namespace dockpipe::ui
