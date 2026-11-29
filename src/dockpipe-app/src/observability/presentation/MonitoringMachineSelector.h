#pragma once

#include <QCoreApplication>

#include <QComboBox>
#include <QSignalBlocker>

// Node discovery is owned by the existing Machines connection. Retain a missing
// selection explicitly; never silently route a remote inspection to localhost.
class MonitoringMachineSelector : public QComboBox {
    Q_DECLARE_TR_FUNCTIONS(MonitoringMachineSelector)
public:
    explicit MonitoringMachineSelector(QWidget *parent = nullptr) : QComboBox(parent)
    {
        setObjectName("monitoringMachine");
        addItem(tr("This computer"), QString());
        setMinimumWidth(180);
        setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
    }

    void setNodes(const QStringList &nodes)
    {
        const QSignalBlocker blocker(this);
        const QString selected = currentData().toString();
        clear();
        addItem(tr("This computer"), QString());
        for (const auto &node : nodes)
            addItem(node, node);
        int index = findData(selected);
        if (index < 0) {
            addItem(selected + tr(" — unavailable"), selected);
            index = count() - 1;
        }
        setCurrentIndex(index);
    }
};
