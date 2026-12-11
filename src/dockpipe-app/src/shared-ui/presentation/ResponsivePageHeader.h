#pragma once

#include "ResponsiveWidth.h"

#include <QBoxLayout>
#include <QResizeEvent>
#include <QWidget>
#include <optional>

namespace dockpipe::ui {

class ResponsivePageHeader final : public QWidget {
public:
    ResponsivePageHeader(QWidget *context, QWidget *views, QWidget *actions = nullptr, QWidget *parent = nullptr)
        : QWidget(parent), m_layout(new QHBoxLayout(this)), m_context(context)
    {
        setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
        m_layout->addWidget(context, 1);
        m_layout->addWidget(views);
        if (actions)
            m_layout->addWidget(actions);

        applyWidthClass(widthClass(width()));
    }

protected:
    void resizeEvent(QResizeEvent *event) override
    {
        QWidget::resizeEvent(event);
        applyWidthClass(widthClass(event->size().width()));
    }

private:
    void applyWidthClass(WidthClass presentation)
    {
        const bool compact = presentation == WidthClass::Compact;
        const bool expanded = presentation == WidthClass::Expanded;
        if (m_widthClass == presentation)
            return;

        m_widthClass = presentation;
        m_layout->setDirection(expanded ? QBoxLayout::LeftToRight : QBoxLayout::TopToBottom);
        const int inset = compact ? 12 : 20;
        m_layout->setContentsMargins(inset, 12, inset, 4);
        m_layout->setSpacing(expanded ? 12 : 6);
        m_layout->setStretch(0, expanded ? 1 : 0);
        m_layout->setAlignment(m_context, expanded ? Qt::AlignLeading : Qt::Alignment{});
    }

    QBoxLayout *m_layout;
    QWidget *m_context;
    std::optional<WidthClass> m_widthClass;
};

} // namespace dockpipe::ui
