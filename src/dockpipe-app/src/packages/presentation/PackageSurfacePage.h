#pragma once

#include "WorkflowCatalogData.h"
#include <QHash>
#include <QJsonArray>
#include <QJsonObject>
#include <QMap>
#include <QProcess>
#include <QWidget>

struct Context;
class SessionManager;
class PackageDisplayWidget;
class QBoxLayout;
class QComboBox;
class QLabel;
class QPlainTextEdit;
class QPushButton;
class QTableWidget;
class QTimer;
class QMenu;
class QMenuBar;
class QAction;

// Generic installed-package resource page. All observation and actions execute
// declared workflows through the same session/prompt/cancellation boundary.
class PackageSurfacePage final : public QWidget {
    Q_OBJECT
public:
    explicit PackageSurfacePage(SessionManager &sessions, QWidget *parent = nullptr);
    ~PackageSurfacePage() override;
    void setWorkspace(const QString &workdir, const QString &binary);
    void setProviders(const QVector<ResolverMeta> &providers);
    bool canDisablePage() const;
    void setActive(bool active);
    void openFromNavigation();
    /// Focus the active page's visible X11 process when fresh and attached.
    /// Otherwise use the resource selector. Hidden and inactive pages ignore requests.
    void focusNavigationDisplay();
    void refresh();
    void refreshInventory();
    void refreshProcessInventory();
    QJsonObject inventoryDiagnostic() const;
    bool supportsWorkflow(const QString &workflowId) const;
    static bool prepareLaunchContext(const QVector<ResolverMeta> &providers, Context &invocation,
                                     QString &surfaceId, QString &error);
    void expectLaunch(const QString &workflowId, const QString &launchId, const QString &contextId = {});
    void cancelLaunch(const QString &launchId);
    bool ownsSession(const QString &id) const { return id == m_snapshotId || id == m_actionId; }
    bool applyEvent(const QJsonObject &event, QString &error);
    void selectResourceById(const QString &id);
    static constexpr int maximumResources = 256;
    static constexpr int maximumEventBytes = 1024 * 1024;

protected:
    void resizeEvent(QResizeEvent *event) override;
    void showEvent(QShowEvent *event) override;
    void hideEvent(QHideEvent *event) override;

signals:
    void launchResolved(const QString &launchId);
    void navigationDisplayRequested(const QString &source, qint64 pid, const QString &startToken, const QString &target);
    void displaysChanged(const QVector<PackageDisplayMeta> &displays);
    void instanceStatesObserved(const QHash<QString, QString> &states, qint64 observedAt);
    void resourceInventoryChanged(const QJsonArray &resources);
    void publicWorkflowRequested(const QString &workflowId, const QString &surfaceId,
                                 const QString &actionId, const QString &resourceId);

private:
#ifdef DOCKPIPE_ENABLE_QUALIFICATION
    friend class PackageDisplayQualification;
#endif
    struct Resource {
        QString id;
        QString title;
        QString state;
        QMap<QString, QString> details;
        QStringList actions;
        QString instanceId;
        qint64 displayProcessId = 0;
        QString displayStartToken;
        QString launchId;
        bool packageDisplay = false;
        bool dashboardWidget = false;
        QJsonObject displayOptions;
    };
    void selectProvider();
    QString navigationResourceId() const;
    void resetNavigationDisplay();
    void finishNavigation();
    void recordInventoryTransition(const QString &transition);
    void drainInventoryRequest();
    void updateActions();
    void showResource();
    void runAction(const PackageSurfaceActionMeta &action);
    void runWorkflow(const QString &file, const QString &action, const QString &resource, bool snapshot,
                     bool processOnly = false);
    void requestDisplayFocus(const QString &session, const QString &text);
    void focusCurrentDisplay(const QString &session);
    void receiveOutput(const QString &contextId, const QString &text);
    void finishOperation(const QString &contextId, bool success);
    void failOperation(const QString &contextId, const QString &message);
    void cancelOperations();
    void captureInstanceStates();
    QString selectedResource() const;
    const ResolverMeta *provider() const;
    SessionManager &m_sessions;
    QVector<ResolverMeta> m_providers;
    QVector<Resource> m_resources;
    QString m_workdir;
    QString m_binary;
    QString m_snapshotId;
    QString m_actionId;
    void updateToolbarLayout();
    QBoxLayout *m_toolbar;
    QBoxLayout *m_toolbarButtons;
    QComboBox *m_providerSelector;
    QPushButton *m_refresh;
    QAction *m_refreshAction;
    QAction *m_cancelAction;
    QLabel *m_status;
    bool m_routineStatus = false;
    void setStatus(const QString &text, bool routine = false);
    QTableWidget *m_table;
    QPlainTextEdit *m_details;
    QPlainTextEdit *m_output;
    QAction *m_focusDisplay;
    QMenuBar *m_menuBar;
    QMenu *m_actionsMenu;
    QComboBox *m_resourceSelector;
    QPushButton *m_cancel;
    PackageDisplayWidget *m_display;
    PackageDisplayWidget *m_navigationDisplay = nullptr;
    QTimer *m_poll;
    QTimer *m_snapshotDeadline;
    QTimer *m_actionDeadline;
    QTimer *m_launchDeadline;
    QHash<QString, QString> m_displayLaunches;
    QString m_pendingFocusSession;
    QString m_expectedLaunchId;
    bool m_displayReadyReceived = false;
    QString m_preferredResourceId;
    bool m_selectInitialResource = false;
    QMap<QString, QByteArray> m_pending;
    QMap<QString, int> m_received;
    QMap<QString, QString> m_failures;
    QMap<QAction *, PackageSurfaceActionMeta> m_actions;
    QStringList m_inventoryTransitions;
    bool m_inventoryRefreshPending = false;
    bool m_active = false;
    bool m_navigationPending = false;
    bool m_snapshotBusy = false;
    bool m_actionBusy = false;
    bool m_snapshotReceived = false;
    bool m_processOnlySnapshot = false;
    bool m_stateFresh = false;
    qint64 m_snapshotStartedAt = 0;
    QHash<QString, QString> m_snapshotInstanceStates;
};
