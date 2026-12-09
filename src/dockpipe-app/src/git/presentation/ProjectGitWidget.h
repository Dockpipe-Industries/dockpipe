#pragma once

#include "ProjectGitClient.h"
#include "ResponsiveWidth.h"
#include <QJsonObject>
#include <QWidget>

class GitHistoryWidget;
class GitRepositoryWidget;
class GitConflictWidget;
class GitDiffWidget;
class QTabWidget;
class QLabel;
class QListWidget;
class QPlainTextEdit;
class QLineEdit;
class QTemporaryFile;
class QPushButton;
class QScrollArea;
class QTreeWidget;
class QStackedWidget;
class QShowEvent;
class QHideEvent;
class QResizeEvent;
class QBoxLayout;
class QComboBox;
namespace dockpipe::ui {
class OperationFeedback;
class ResponsivePanes;
}

class ProjectGitWidget : public QWidget {
    Q_OBJECT
public:
    explicit ProjectGitWidget(QWidget *parent = nullptr);
    void setWorkdir(const QString &workdir);
    QString workdir() const { return m_workdir; }
    bool busy() const { return m_command.busy(); }
    void refresh();
    bool confirmLeave();
    void confirmLeaveAsync(std::function<void(bool)> completion);
    void setWorkdirAsync(const QString &workdir, std::function<void(bool)> completion = {});

signals:
    void operationProblemChanged(const QString &id, const QString &target, const QString &details);

protected:
    void showEvent(QShowEvent *event) override;
    void hideEvent(QHideEvent *event) override;
    void resizeEvent(QResizeEvent *event) override;

private:
    void refreshVisible();
    void cancelPassiveRefresh();
    void confirmDiscard(const QString &path, const QJsonValue &snapshot, QWidget *opener);
    void showStatus(const QString &message);
    void runAction(const QString &action);
    void runRequest(QJsonObject request);
    void render(const QJsonObject &snapshot);
    void updateCommitState();
    bool hasReviewForSelection() const;
    void updateFileActions();
    void clearFileReview();
    void selectFile(QListWidget *group);
    void stageGroup(bool stage);
    void filterFiles(const QString &query);
    void setFolderView(bool folders);
    void rebuildFolderViews();
    void syncFolderSelection();
    void updateResponsiveLayout(int logicalWidth);
    QTabWidget *m_tabs;
    GitHistoryWidget *m_history;
    GitRepositoryWidget *m_repository;
    GitConflictWidget *m_conflicts;
    QWidget *m_fileActions;
    QString m_workdir;
    QJsonObject m_snapshot;
    ProjectGitClient m_command;
    bool m_comparing = false;
    bool m_reviewPending = false;
    QString m_reviewedPath;
    bool m_reviewedStaged = false;
    QLabel *m_heading;
    dockpipe::ui::OperationFeedback *m_operation;
    quint64 m_passiveGeneration = 0;
    bool m_reading = false;
    bool m_readCancelled = false;
    QListWidget *m_files;
    QListWidget *m_staged;
    QListWidget *m_activeFiles;
    QTreeWidget *m_unstagedTree;
    QTreeWidget *m_stagedTree;
    QStackedWidget *m_unstagedViews;
    QStackedWidget *m_stagedViews;
    GitDiffWidget *m_diff;
    QLineEdit *m_message;
    QWidget *m_controls;
    QWidget *m_commitPanel;
    QLabel *m_count;
    QLabel *m_selection;
    QLabel *m_diffTitle;
    QBoxLayout *m_headerLayout;
    QBoxLayout *m_summaryLayout;
    QLabel *m_subtitle;
    QComboBox *m_sectionPicker;
    QPushButton *m_compactActions;
    QScrollArea *m_pageScroller;
    dockpipe::ui::ResponsivePanes *m_changesPanes;
    dockpipe::ui::WidthClass m_widthClass = dockpipe::ui::WidthClass::Expanded;
};
