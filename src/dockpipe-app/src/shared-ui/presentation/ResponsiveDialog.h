#pragma once

#include "ResponsiveWidth.h"

#include <QDialog>
#include <QResizeEvent>
#include <QScreen>
#include <functional>
#include <utility>

namespace dockpipe::ui {

class ResponsiveDialog : public QDialog {
public:
    explicit ResponsiveDialog(QWidget *parent) : QDialog(parent) {}

    void setResponsiveLayout(const QSize &preferredSize, std::function<void(bool)> relayout)
    {
        QSize available = screen()->availableGeometry().size();
        if (parentWidget() && parentWidget()->isVisible())
            available = available.boundedTo(parentWidget()->window()->size());

        const QSize initialSize = preferredSize.boundedTo((available - QSize(24, 48)).expandedTo(QSize(1, 1)));
        m_relayout = std::move(relayout);
        m_compact = widthClass(initialSize.width()) == WidthClass::Compact;
        m_relayout(m_compact);
        resize(initialSize);
    }

protected:
    void resizeEvent(QResizeEvent *event) override
    {
        QDialog::resizeEvent(event);
        const bool compact = widthClass(event->size().width()) == WidthClass::Compact;
        if (!m_relayout || compact == m_compact)
            return;

        m_compact = compact;
        m_relayout(compact);
    }

private:
    std::function<void(bool)> m_relayout;
    bool m_compact = false;
};

}
