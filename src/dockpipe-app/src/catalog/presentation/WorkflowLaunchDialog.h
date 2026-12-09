#pragma once

#include "WorkflowCatalogData.h"
#include "ContentDialog.h"

#include <QMap>

class QComboBox;
class QFormLayout;
class QVBoxLayout;

namespace dockpipe::ui { class FormField; }

class WorkflowLaunchDialog : public dockpipe::ui::ContentDialog {
    Q_OBJECT
public:
    explicit WorkflowLaunchDialog(const WorkflowMeta &workflow, const QMap<QString, QString> &currentValues,
                                  QWidget *parent = nullptr);

    QMap<QString, QString> values() const;

public slots:
    void accept() override;

private:
    const WorkflowInputMeta *findInputByPath(const QString &path) const;
    void rebuildRoutedPages();
    QVector<WorkflowViewPageMeta> routedPagesForSelection(const QString &selectedValue) const;
    void addViewPagesToLayout(QVBoxLayout *layout, const QMap<QString, QString> &currentValues);
    void addViewSectionToLayout(QVBoxLayout *layout, const WorkflowViewSectionMeta &section,
                                const QMap<QString, QString> &currentValues);
    void addInputsToLayout(QVBoxLayout *layout, const QVector<WorkflowInputMeta> &inputs,
                           const QMap<QString, QString> &currentValues, bool topLevel);
    void addLeafInputRow(QFormLayout *form, const WorkflowInputMeta &input, const QString &value, QWidget *groupWidget);
    QString helpTextForInput(const WorkflowInputMeta &input) const;
    void revealField(dockpipe::ui::FormField &field);

    WorkflowMeta m_workflow;
    QMap<QString, QString> m_routedValues;
    QMap<QString, QString> m_visitedValues;
    QMap<QString, QWidget *> m_editors;
    QList<dockpipe::ui::FormField *> m_fields;
    QVBoxLayout *m_routedPagesHost = nullptr;
    QWidget *m_routedPagesContainer = nullptr;
    QComboBox *m_entryChoice = nullptr;
    bool m_compact = false;
};
