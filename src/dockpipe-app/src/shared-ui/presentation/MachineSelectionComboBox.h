#pragma once

#include "MachineSelectorPresentation.h"

#include <QComboBox>
#include <QStyleOptionComboBox>
#include <QStylePainter>

namespace dockpipe::ui {

inline QString machineSelectionLabel(const QComboBox &control)
{
    return control.currentIndex() < 0 ? control.placeholderText() : control.currentText();
}

inline void refreshMachineSelectionLabel(QComboBox &control)
{
    QString tooltip = machineSelectionLabel(control);
    const QString help = control.accessibleDescription();
    if (!help.isEmpty())
        tooltip += QLatin1Char('\n') + help;

    control.setToolTip(tooltip);
    control.updateGeometry();
}

class MachineSelectionComboBox : public QComboBox {
public:
    explicit MachineSelectionComboBox(const QString &name, QWidget *parent = nullptr)
        : QComboBox(parent)
    {
        styleMachineSelector(*this);
        setAccessibleName(name);
        connect(this, &QComboBox::currentTextChanged, this, [this] { refreshMachineSelectionLabel(*this); });
    }

    QSize sizeHint() const override
    {
        QStyleOptionComboBox option;
        initStyleOption(&option);
        const QSize textHeight(0, fontMetrics().height());
        const QSize styled = style()->sizeFromContents(QStyle::CT_ComboBox, &option, textHeight, this);
        return {machineSelectorWidth(fontMetrics(), machineSelectionLabel(*this), styled.width()),
                machineSelectorHeight(styled.height())};
    }

    QSize minimumSizeHint() const override
    {
        return {touchTarget, sizeHint().height()};
    }

protected:
    void paintEvent(QPaintEvent *) override
    {
        QStyleOptionComboBox option;
        initStyleOption(&option);
        const bool showPlaceholder = currentIndex() < 0 && !placeholderText().isEmpty();
        if (showPlaceholder)
            option.currentText = placeholderText();

        const QRect label = style()->subControlRect(QStyle::CC_ComboBox, &option, QStyle::SC_ComboBoxEditField, this);
        option.currentText = option.fontMetrics.elidedText(option.currentText, Qt::ElideRight, qMax(0, label.width()));

        QStylePainter painter(this);
        painter.drawComplexControl(QStyle::CC_ComboBox, option);
        if (showPlaceholder)
            option.palette.setBrush(QPalette::ButtonText, option.palette.placeholderText());
        painter.drawControl(QStyle::CE_ComboBoxLabel, option);
    }
};

} // namespace dockpipe::ui
