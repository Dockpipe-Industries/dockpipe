#pragma once

#include "ResponsiveWidth.h"

#include <QApplication>
#include <QResizeEvent>
#include <QSignalBlocker>
#include <QSplitter>
#include <QTabBar>
#include <QVBoxLayout>

namespace dockpipe::ui {

class ResponsivePanes final : public QWidget {
public:
    explicit ResponsivePanes(QWidget *parent = nullptr)
        : QWidget(parent), m_tabs(new QTabBar(this)), m_splitter(new QSplitter(this))
    {
        auto *layout = new QVBoxLayout(this);
        layout->setContentsMargins(0, 0, 0, 0);

        m_tabs->setExpanding(true);
        m_tabs->setUsesScrollButtons(false);
        m_tabs->setElideMode(Qt::ElideRight);
        m_tabs->setMinimumHeight(touchTarget);
        m_tabs->setStyleSheet(QStringLiteral("QTabBar::tab { min-width: %1px; min-height: %1px; }").arg(touchTarget));
        m_tabs->hide();
        layout->addWidget(m_tabs);

        m_splitter->setChildrenCollapsible(false);
        m_splitter->setHandleWidth(12);
        m_splitter->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Ignored);
        layout->addWidget(m_splitter, 1);

        connect(m_tabs, &QTabBar::currentChanged, this, [this] {
            if (m_widthClass == WidthClass::Compact)
                updatePaneVisibility();
        });
        connect(m_splitter, &QSplitter::splitterMoved, this, [this] {
            if (m_widthClass == WidthClass::Expanded)
                saveExpandedSizes();
        });
    }

    void addPane(QWidget *pane, const QString &title)
    {
        m_expandedVisibility.append(true);
        m_splitter->addWidget(pane);
        m_tabs->addTab(title);
        m_tabs->setTabToolTip(m_tabs->count() - 1, title);
        updatePaneVisibility();
    }

    void showPane(int index)
    {
        m_tabs->setCurrentIndex(index);
    }

    void setPaneTitle(int index, const QString &title)
    {
        m_tabs->setTabText(index, title);
        m_tabs->setTabToolTip(index, title);
    }

    void setPaneExpandedVisible(int index, bool visible)
    {
        m_expandedVisibility[index] = visible;
        if (m_widthClass != WidthClass::Compact)
            updatePaneVisibility();
    }

    void setExpandedSizes(const QList<int> &sizes)
    {
        m_expandedSizes = sizes;
        if (m_widthClass != WidthClass::Compact)
            m_splitter->setSizes(sizes);
    }

    QSplitter *splitter() const { return m_splitter; }
    QTabBar *tabBar() const { return m_tabs; }

protected:
    void resizeEvent(QResizeEvent *event) override
    {
        QWidget::resizeEvent(event);
        const auto nextClass = widthClass(event->size().width());
        if (nextClass == m_widthClass)
            return;

        m_widthClass = nextClass;
        if (m_widthClass == WidthClass::Compact)
            selectFocusedPane();

        m_tabs->setVisible(m_widthClass == WidthClass::Compact);
        m_splitter->setOrientation(m_widthClass == WidthClass::Expanded ? Qt::Horizontal : Qt::Vertical);
        updatePaneVisibility();

        if (m_widthClass != WidthClass::Compact && !m_expandedSizes.isEmpty())
            m_splitter->setSizes(m_expandedSizes);
    }

private:
    void updatePaneVisibility()
    {
        for (int index = 0; index < m_splitter->count(); ++index) {
            const bool visible = m_widthClass == WidthClass::Compact
                ? index == m_tabs->currentIndex() : m_expandedVisibility.at(index);
            m_splitter->widget(index)->setVisible(visible);
        }
    }

    void saveExpandedSizes()
    {
        const auto sizes = m_splitter->sizes();
        m_expandedSizes.resize(sizes.size());
        for (qsizetype index = 0; index < sizes.size(); ++index) {
            if (sizes.at(index) > 0)
                m_expandedSizes[index] = sizes.at(index);
        }
    }

    void selectFocusedPane()
    {
        auto *focus = QApplication::focusWidget();
        if (!focus)
            return;

        const QSignalBlocker blocker(m_tabs);
        for (int index = 0; index < m_splitter->count(); ++index) {
            auto *pane = m_splitter->widget(index);
            if (pane == focus || pane->isAncestorOf(focus)) {
                m_tabs->setCurrentIndex(index);
                return;
            }
        }
    }

    QTabBar *m_tabs;
    QSplitter *m_splitter;
    WidthClass m_widthClass = WidthClass::Expanded;
    QList<bool> m_expandedVisibility;
    QList<int> m_expandedSizes;
};

} // namespace dockpipe::ui
