#pragma once

#include "ContentDialog.h"
#include <QJsonArray>
#include <QJsonObject>

class QPushButton;
class QTreeWidget;
class QLabel;
class QTabWidget;

class AccessMatrixDialog final : public dockpipe::ui::ContentDialog {
    Q_OBJECT

public:
    AccessMatrixDialog(QJsonArray rules, const QJsonArray &machines, QWidget *parent,
                       const QJsonArray &groups = {}, const QJsonArray &links = {});

    QJsonArray rules() const { return m_rules; }
    QJsonObject draft() const;
    void setSaving(bool saving, const QString &error = {});
    void reject() override;

signals:
    void saveRequested(bool chooseFile);

private:
    void refreshRules(int selectedRow);
    void editRule(int row);
    QWidget *buildGroupPage(bool links);
    void refreshGroups();
    void editGroup(int row);
    void editLink(int row);

    QJsonArray m_rules;
    QJsonArray m_machines;
    QJsonArray m_groups;
    QJsonArray m_links;
    QTabWidget *m_tabs = nullptr;
    QTreeWidget *m_groupTree = nullptr;
    QTreeWidget *m_linkTree = nullptr;
    QPushButton *m_addGroup = nullptr;
    QPushButton *m_addLink = nullptr;
    QTreeWidget *m_tree = nullptr;
    QPushButton *m_add = nullptr;
    QPushButton *m_edit = nullptr;
    QPushButton *m_remove = nullptr;
    QPushButton *m_save = nullptr;
    QPushButton *m_saveAs = nullptr;
    QPushButton *m_cancel = nullptr;
    QLabel *m_error = nullptr;
    bool m_saving = false;
};
