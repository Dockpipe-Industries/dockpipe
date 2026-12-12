#pragma once

#include <QAccessible>
#include <QWidget>

namespace dockpipe::ui {

inline bool accessibleAnnouncementsEnabled()
{
#if QT_VERSION >= QT_VERSION_CHECK(6, 8, 0)
    return QAccessible::isActive();
#else
    return false;
#endif
}

inline void announceForAccessibility(QWidget &control, const QString &message)
{
#if QT_VERSION >= QT_VERSION_CHECK(6, 8, 0)
    if (message.isEmpty() || !control.isVisible() || !accessibleAnnouncementsEnabled())
        return;

    QAccessibleAnnouncementEvent announcement(&control, message);
    QAccessible::updateAccessibility(&announcement);
#else
    Q_UNUSED(control);
    Q_UNUSED(message);
#endif
}

} // namespace dockpipe::ui
