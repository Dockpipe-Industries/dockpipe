#pragma once

#include "WorkflowCatalogData.h"
#include <QFrame>

class QIcon;
class QBoxLayout;

class AppCardWidget : public QFrame {
    Q_OBJECT
public:
    AppCardWidget(const WorkflowMeta &app, const QIcon &icon, bool compact,
                  bool running, bool launching, QWidget *parent = nullptr);
    void setTouchLayout(bool enabled);
signals:
    void launchRequested();
    void configureRequested();
    void cloneRequested();

private:
    QBoxLayout *m_root;
    QBoxLayout *m_heading;
    QBoxLayout *m_actions;
    QWidget *m_actionGroup;
    bool m_inlineActions = false;
    bool m_touchLayout = false;
};
