#pragma once

#include "ResponsiveDialog.h"

#include <QDialogButtonBox>
#include <QLayout>
#include <QPushButton>
#include <QScrollArea>
#include <QScroller>

class EnvironmentDialog : public dockpipe::ui::ResponsiveDialog {
public:
    using ResponsiveDialog::ResponsiveDialog;

    static QScrollArea *scrollContent(QWidget *content)
    {
        auto *scroll = new QScrollArea;
        scroll->setFrameShape(QFrame::NoFrame);
        scroll->setWidgetResizable(true);
        scroll->setWidget(content);
        scroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
        QScroller::grabGesture(scroll->viewport(), QScroller::TouchGesture);
        return scroll;
    }

    static void arrangeButtons(QDialogButtonBox *buttons, bool compact)
    {
        int horizontalWidth = 0;
        for (auto *button : buttons->buttons()) {
            horizontalWidth += button->sizeHint().width() + buttons->layout()->spacing();
            button->setMinimumHeight(compact ? dockpipe::ui::touchTarget : 0);
        }
        buttons->setOrientation(compact && horizontalWidth > dockpipe::ui::compactWidth / 2
            ? Qt::Vertical : Qt::Horizontal);
    }

};
