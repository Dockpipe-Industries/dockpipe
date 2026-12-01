#pragma once

#include "LauncherUiExport.h"

#include <QJsonObject>
#include <QWidget>
#include <functional>

class QBoxLayout;
class QLabel;
class QListWidget;
class ProjectFilesWidget;
class QPushButton;

namespace dockpipe::ui {
class ResponsivePanes;
}

class DOCKPIPE_LAUNCHER_UI_EXPORT GitConflictWidget final : public QWidget {
    Q_OBJECT
public:
    explicit GitConflictWidget(QWidget *parent = nullptr);
    void setSnapshot(const QString &workdir, const QJsonObject &snapshot);
    void setBusy(bool busy);
    bool confirmLeave();
    void confirmLeaveAsync(std::function<void(bool)> completion);
    bool hasUnsavedChanges() const;

signals:
    void refreshRequested();
    void actionRequested(const QJsonObject &request);

protected:
    void resizeEvent(QResizeEvent *event) override;

private:
    void openSelected();
    void resolveSelected(const QString &action);
    void requestOperation(const QString &action, const QString &title = {}, const QString &question = {});
    void updateControls();
    bool confirm(const QString &title, const QString &text);

    QString m_workdir;
    QString m_snapshotToken;
    QJsonObject m_operation;
    bool m_busy = false;
    bool m_reloadAfterResolution = false;
    QLabel *m_heading;
    QLabel *m_status;
    QListWidget *m_conflicts;
    ProjectFilesWidget *m_editor;
    dockpipe::ui::ResponsivePanes *m_workspace;
    QWidget *m_resolutionActions;
    QBoxLayout *m_operationActions;
    QBoxLayout *m_operationButtons;
    QPushButton *m_open;
    QPushButton *m_continue;
    QPushButton *m_skip;
    QPushButton *m_abort;
};
