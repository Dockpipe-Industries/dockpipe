#pragma once

#include "LauncherUiExport.h"

#include <QJsonArray>
#include <QJsonObject>
#include <QStringList>
#include <QToolButton>

// The shell commits a selection only after its views accept leaving their drafts.
// A missing catalog entry remains selected and visibly unavailable.
class DOCKPIPE_LAUNCHER_UI_EXPORT WorkspaceMachineMenu final : public QToolButton {
    Q_OBJECT
public:
    explicit WorkspaceMachineMenu(QWidget *parent = nullptr);
    void setNodeOnlyMode(bool enabled);
    void setCatalog(const QJsonArray &catalog);
    void setPairedNodes(const QStringList &nodes);
    void setConnectionGroups(const QJsonArray &groups);
    void setCurrent(const QJsonObject &target, const QString &root, const QString &group = {});
    void setAccessUnlocked(bool unlocked);
    void setWidgetMode(bool enabled, bool followsMain = true);
    QJsonObject currentTarget() const { return m_target; }
    QString currentRoot() const { return m_root; }
    QString currentGroup() const { return m_group; }
    QJsonArray catalog() const { return m_catalog; }
    QSize sizeHint() const override;
    QSize minimumSizeHint() const override;

signals:
    void contextRequested(const QJsonObject &target, const QString &root);
    void groupContextRequested(const QJsonObject &target, const QString &root, const QString &group);
    void refreshRequested();
    void unlockRequested();
    void followMainRequested();

protected:
    void keyPressEvent(QKeyEvent *event) override;
    void paintEvent(QPaintEvent *event) override;

private:
    void rebuildMenu();
    void addConnectionGroupMenus();
    void updateLabel();
    void setMachineLabel(const QString &label, const QString &help);
    void openMachineMenu();
    QJsonArray m_catalog;
    QJsonArray m_connectionGroups;
    QStringList m_pairedNodes;
    QJsonObject m_target;
    QString m_root;
    QString m_group;
    bool m_unlocked = false;
    bool m_nodeOnly = false;
    bool m_widgetMode = false;
    bool m_followsMain = false;
};
