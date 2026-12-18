#pragma once

#include "RemoteCommand.h"
#include "ResourceCanvas.h"
#include "WorkflowCatalogData.h"
#include <QWidget>
#include <QPointer>
#include <QJsonArray>
#include <QJsonObject>

class ResourceCanvas;
class HardwareKeyDialog;
class QLabel;
class QComboBox;
class QLineEdit;
class QCheckBox;
class QPlainTextEdit;
class QPushButton;
class QTableWidget;
class QStackedWidget;
class QTimer;
class QShowEvent;
class QDialog;
class QVBoxLayout;
class MachinePageStack;

namespace dockpipe::ui {
class ContentDialog;
class OperationFeedback;
}

class RemoteWidget : public QWidget {
    Q_OBJECT
public:
    explicit RemoteWidget(QWidget *parent = nullptr);
    void setWorkdir(const QString &workdir);
    void refresh(bool allowAuthentication = false);
    void refreshScopedMachines();
    void setResolvers(const QVector<ResolverMeta> &resolvers);
    void selectResolver(const QString &name);
    void openMachineSettings(const QString &node);
    void beginEnvironmentPairing();
    void setPairingNotificationsEnabled(bool enabled);
    void openPairingReview(const QString &code);
    void beginEnvironmentConnectionSetup();
    void beginEnvironmentNetworkJoin();
    void beginEnvironmentHostedNetworkJoin();
    void beginEnvironmentNetworkCreation();
    void openBrokerBackup();
protected:
    void showEvent(QShowEvent *event) override;
signals:
    void operatorRoleChanged();
    void nodesChanged(const QStringList &nodes);
    void pairedMachinesChanged(const QJsonArray &machines);
    void machineInventoryChanged(const QVector<ResourceNode> &nodes, const QVector<ResourceEdge> &edges);
    void networkContextChanged(const QString &managedEndpoint, const QString &joinedEndpoint, bool known,
                               const QString &scopedEndpoint, bool localBroker);
    void pendingPairingsChanged(const QJsonArray &requests);
    void pairingPollProblemChanged(const QString &details);
    void serviceProblemChanged(const QString &role, const QString &details);
    void environmentFlowFinished();
    void installProviderRequested(const QString &capability);
private:
    void updateWorkerServiceOnStartup(const QJsonObject &service);
    enum class ProviderSetupMode { Choices, Hosted, Local };

    QWidget *buildOverview();
    QWidget *buildPairing();
    QWidget *buildConnection();
    void setPairingStep(int step);
    void updatePairingStepHeight();
    void mountManagementDialog();
    void mountManagementList();
    void updateManagementPresentation();
    void beginEnvironmentFlow(int page);
    void leaveManagementPage();
    void finishEnvironmentFlow();
    void openPairingOrConnectionSetup();
    QPushButton *m_pairingBack = nullptr;
    QPushButton *m_setupBack = nullptr;
    QPushButton *m_connectionBack = nullptr;
    QLabel *m_connectionTitle = nullptr;
    QWidget *m_connectionActionHost = nullptr;
    QWidget *m_connectionActions = nullptr;
    QPushButton *m_connectionDone = nullptr;
    bool m_connectionFromSetup = false;
    QLabel *m_pairingTitle = nullptr;
    QStackedWidget *m_pairingSteps = nullptr;
    QLabel *m_pairingProgress = nullptr;
    QLabel *m_pairingSuccess = nullptr;
    QLabel *m_pairingWaiting = nullptr;
    QLabel *m_pairingKeyError = nullptr;
    QPushButton *m_startPairing = nullptr;
    QPushButton *m_reviewPairing = nullptr;
    QString m_pairingEndpoint;
    QString m_localWorkerName;
    QPushButton *m_enableLocalWorker = nullptr;
    void setupLocalWorker();
    QWidget *buildSetup();
    void showPage(int index);
    void updateActions();
    void refreshPairings(bool allowAuthentication = false);
    void updatePairingNotificationPolling();
    void pollPairingNotifications();
    void refreshNodes(bool allowAuthentication = false, bool scoped = false);
    void refreshSecurityStatus();
    void startWorkerService(bool terminalSetupFailed = false);
    void enableHomeTerminal(bool pairingCompleted);
    void changeService(const QString &role, bool enable, const QJsonObject &registration = {});
    bool showServiceRegistrations(const QJsonObject &info);
    QString secondRoleWarning(bool addingBroker) const;
    void replaceService(const QString &role);
    void updateServiceNotices(const QJsonObject &info);
    void setSetupProviderMode(ProviderSetupMode mode);
    void populateSetupProviders();
    void updateSetup();
    void run(const QStringList &arguments, RemoteCommand::Completion completion = {}, int timeoutMs = 150000,
             bool allowAuthentication = true);
    void decidePairing(bool approve);
    ResourceCanvas *m_canvas = nullptr;
    QString m_localConnectionRole;
    QString m_graphRemoteEndpoint;
    QString m_graphRemoteManager;
    void updateMachineGraph();
    void setListView(bool list);
    void updateMachineList();
    void removeMachine(const QString &node);
    void updateMachineSettings();
    QWidget *m_machineSettingsPanel = nullptr;
    QDialog *m_machineSettingsDialog = nullptr;
    dockpipe::ui::ContentDialog *m_managementDialog = nullptr;
    bool m_environmentFlow = false;
    bool m_interactiveCommand = false;
    bool m_interactiveCancelRequested = false;
    dockpipe::ui::OperationFeedback *m_operationFeedback = nullptr;
    QPushButton *m_canvasAdd = nullptr;
    QPushButton *m_localSettings = nullptr;
    QLabel *m_machineSettingsError = nullptr;
    QString m_settingsNode;
    QWidget *m_management = nullptr;
    QWidget *m_managementFooter = nullptr;
    QWidget *m_canvasManagementHost = nullptr;
    QWidget *m_listManagementHost = nullptr;
    QStackedWidget *m_views = nullptr;
    QPushButton *m_canvasView = nullptr;
    QPushButton *m_listView = nullptr;
    QLineEdit *m_machineSearch = nullptr;
    QComboBox *m_accessFilter = nullptr;
    QPushButton *m_connectionSettings = nullptr;
    QWidget *m_connectionCard = nullptr;
    QVBoxLayout *m_overviewLayout = nullptr;
    QVBoxLayout *m_setupConnectionLayout = nullptr;
    QPushButton *m_openProviderSetup = nullptr;
    QLabel *m_listResults = nullptr;
    QLabel *m_selectedMachine = nullptr;
    bool m_machineInventoryLoaded = false;
    bool m_brokerInstalled = false;
    bool m_workerInstalled = false;
    bool m_brokerServiceNeedsUpdate = false;
    QPushButton *m_detailsToggle = nullptr;
    QString m_workdir;
    QVector<ResolverMeta> m_resolvers;
    ProviderSetupMode m_setupProviderMode = ProviderSetupMode::Choices;
    QPushButton *m_hostedSetupToggle = nullptr;
    QPushButton *m_advancedSetupToggle = nullptr;
    QWidget *m_providerSetup = nullptr;
    QWidget *m_advancedSetup = nullptr;
    QVBoxLayout *m_hostedSetupLayout = nullptr;
    QVBoxLayout *m_advancedSetupLayout = nullptr;
    QComboBox *m_resolver = nullptr;
    QLineEdit *m_hostname = nullptr;
    QLabel *m_hostnameLabel = nullptr;
    QLabel *m_setupHint = nullptr;
    QPushButton *m_installProvider = nullptr;
    QLabel *m_connectionSummary = nullptr;
    QVBoxLayout *m_serviceRegistrations = nullptr;
    bool m_hasBrokerRegistration = false;
    bool m_hasWorkerRegistration = false;
    QLabel *m_brokerServiceHint = nullptr;
    QLabel *m_workerServiceHint = nullptr;
    QPushButton *m_removeBrokerService = nullptr;
    QPushButton *m_removeWorkerService = nullptr;
    QPushButton *m_updateBrokerService = nullptr;
    QPushButton *m_updateWorkerService = nullptr;
    QPushButton *m_workerServiceRecovery = nullptr;
#ifdef Q_OS_WIN
    QPushButton *m_windowsAdministratorInput = nullptr;
#endif
    QLabel *m_pairingAddress = nullptr;
    QPushButton *m_setup = nullptr;
    RemoteCommand m_command;
    RemoteCommand m_securityStatusCommand;
    RemoteCommand m_pairingNoticeCommand;
    RemoteCommand m_workerUpdateCommand;
    QString m_workerUpdateOutput;
    bool m_checkedWorkerUpdate = false;
    bool m_workerServiceRefreshPending = false;
    QTimer *m_pairingNoticeTimer = nullptr;
    QString m_requestedPairingCode;
    bool m_pairingNotificationsEnabled = false;
    bool m_localPairingOwner = false;
    bool m_operatorConfigured = false;
    void refreshInfo(bool allowAuthentication, bool requestInventory);
    QString m_serviceDiagnostic;
    QByteArray m_securityScope;
    bool m_brokerPending = false;
    bool m_workerPending = false;
    bool m_roleKnown = false;
    quint64 m_pairingNoticeGeneration = 0;
    QPointer<HardwareKeyDialog> m_hardwareKeyDialog;
    QLabel *m_status = nullptr;
    QLabel *m_pairingCode = nullptr;
    QLabel *m_overviewHint = nullptr;
    QLabel *m_securityStatus = nullptr;
    QLabel *m_pairingHint = nullptr;
    QLabel *m_windowHint = nullptr;
    QString m_pendingOutput;
    QString m_requestOutcome;
    QTableWidget *m_nodes = nullptr;
    QTableWidget *m_pairings = nullptr;
    QLineEdit *m_endpoint = nullptr;
    QLabel *m_endpointError = nullptr;
    QLineEdit *m_name = nullptr;
    QPlainTextEdit *m_output = nullptr;
    MachinePageStack *m_pages = nullptr;
    QTimer *m_pairingTimer = nullptr;
    QTimer *m_securityStatusTimer = nullptr;
    QPushButton *m_approve = nullptr;
    QPushButton *m_deny = nullptr;
    QPushButton *m_revoke = nullptr;
    QPushButton *m_removeMachine = nullptr;
    QPushButton *m_request = nullptr;
    QPushButton *m_review = nullptr;
    QPushButton *m_cancel = nullptr;
    QList<QPushButton *> m_actions;
    bool m_brokerAvailable = false;
    QString m_preferredResolver;
    QString m_savedResolver;
};
