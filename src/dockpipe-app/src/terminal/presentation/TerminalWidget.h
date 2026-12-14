#pragma once

#include <QWidget>
#include <QJsonObject>
#include <QJsonArray>
#include <QMap>
#include <QPointer>
#include <QStringList>

class QAction;
class TerminalHub;
class QComboBox;
class QLabel;
class QPushButton;
class QWebEngineView;
class QTimer;
class QMenu;
class QTabBar;

class TerminalWidget final : public QWidget {
    Q_OBJECT
public:
    enum class Mode { Managed, Dashboard };
    TerminalWidget(TerminalHub &hub, const QString &workdir, QWidget *parent = nullptr, Mode mode = Mode::Managed);
    ~TerminalWidget() override;
    void setWorkdir(const QString &workdir);
    bool setMachineContext(const QJsonObject &catalog, const QString &root, QString *error = nullptr);
    bool setContainerContext(const QJsonObject &catalog, const QString &container, const QString &shell, QString *error = nullptr);
    void updateMachineCatalog(const QJsonObject &catalog);
    void setWorkspaceTarget(const QJsonObject &catalog, const QString &root);
    void setMachineTargets(const QStringList &paired, const QJsonArray &catalog, bool unlocked,
        const QJsonArray &groups = {});
    void setEnvironmentContainers(const QMap<QString, QString> &containers);
    void setRemoteContainers(const QJsonObject &catalog, const QMap<QString, QString> &containers);
    bool openEnvironmentContainer(const QString &container);
    QString sessionId() const { return m_sessionId; }
    bool focusSessionInput();

public slots:
    // Only the packaged terminal document receives this WebChannel object.
    void rendererReady();
    void terminalInput(const QString &text, int generation);
    void terminalSize(int columns, int rows, int generation);
    void outputRendered(int generation);

signals:
    void openFullViewRequested();
    void appearanceChanged(const QJsonObject &appearance);
    void renderOutput(const QString &base64, bool reset, int generation);

protected:
    void showEvent(QShowEvent *event) override;
    void hideEvent(QHideEvent *event) override;
    void paintEvent(QPaintEvent *event) override;
    void resizeEvent(QResizeEvent *event) override;

private:
    bool setTerminalContext(const QJsonObject &catalog, const QString &root, const QString &container, const QString &shell, QString *error);
    void refreshSessions();
    void refreshShells();
    void refreshTargets();
    void selectTarget(const QString &target);
    bool explicitTargetAvailable() const;
    void updateNewTargetTerminal();
    void createTerminal(const QString &shellProfileId = {});
    void selectSession(const QString &id);
    void ensureRenderer();
    void applyAppearance();
    void scheduleOutput();
    void flushOutput();
    void startDashboardSession();
    void startManagedSession();
    void showSettings();
    void showStatus(const QString &message, bool issue = true);
    void updateResponsiveToolbar();
    void sizeTabCloseButton(QWidget *slot);

    TerminalHub &m_hub;
    QPointer<TerminalHub> m_hubGuard;
    const Mode m_mode;
    QString m_ownedSessionId;
    QStringList m_ownedSessionIds;
    bool m_dashboardStarted = false;
    bool m_managedStarted = false;
    QAction *m_restart = nullptr;
    QString m_workdir;
    QJsonObject m_machineCatalog;
    QString m_machineRoot;
    QString m_containerId;
    QString m_containerShell;
    QString m_containerName;
    QString m_targetLabel;
    QComboBox *m_targets = nullptr;
    QString m_target;
    QJsonObject m_workspaceCatalog;
    QString m_workspaceRoot;
    QStringList m_pairedMachines;
    QJsonArray m_machineTargetsCatalog;
    QJsonArray m_connectionGroups;
    bool m_machineTargetsUnlocked = false;
    QMap<QString, QPair<QJsonObject, QString>> m_hostTargets;
    QMap<QString, QString> m_environmentContainers;
    QJsonObject m_remoteContainerCatalog;
    QMap<QString, QString> m_remoteContainers;
    QString m_sessionId;
    QComboBox *m_sessions;
    QComboBox *m_shells;
    QTabBar *m_tabs;
    QWidget *m_empty;
    QMenu *m_shellMenu = nullptr;
    QPushButton *m_close;
    QLabel *m_status;
    QLabel *m_transparencyHint;
    QWebEngineView *m_view = nullptr;
    QTimer *m_flushTimer;
    quint64 m_cursor = 0;
    int m_generation = 0;
    bool m_ready = false;
    bool m_inFlight = false;
    bool m_reset = true;
    bool m_desktopBackground = false;
    bool m_compactToolbar = false;
};
