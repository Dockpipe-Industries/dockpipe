#pragma once

#include "EnvironmentDefinitionsClient.h"
#include "ResourceCanvas.h"

#include <QHash>
#include <QJsonArray>
#include <QMap>
#include <QSet>
#include <QTimer>
#include <QWidget>

#include <functional>

class QLabel;
class QLineEdit;
class QBoxLayout;
class QPushButton;
class QStackedWidget;
class QTabBar;
class QTreeWidget;
class QAction;
class QProcess;
namespace dockpipe::ui { class OperationFeedback; class ResponsivePanes; }

class EnvironmentsPage final : public QWidget {
    Q_OBJECT

public:
    enum class NetworkSignIn { Hidden, Ready, Busy, SignedIn, Unavailable };

    explicit EnvironmentsPage(QWidget *parent = nullptr);
    ~EnvironmentsPage() override;

    void setWorkspace(const QString &workdir);
    void setActive(bool active);
    void setTerminalInventoryActive(bool active);
    QMap<QString, QString> runningContainerTargets() const;
    void setVmObservations(const QHash<QString, QString> &states, qint64 observedAt);
    void setApplying(const QString &path, bool applying);
    void previewAccessPolicy(const EnvironmentDefinition &definition, std::function<bool()> accessUnlocked);
    void showInventory();
    void setMachineCapabilities(const QJsonArray &catalog);
    void setVirtualMachineControls(QWidget *controls);
    void showVirtualMachineControls();
    bool virtualMachineControlsActive() const;
    void setMachineInventory(const QVector<ResourceNode> &nodes, const QVector<ResourceEdge> &edges);
    void setPairedMachines(const QJsonArray &machines);
    void setNetworkContext(const QString &managedEndpoint, const QString &joinedEndpoint, bool known,
                           const QString &scopedEndpoint = {}, bool localBroker = false);
    void setNetworkSignIn(NetworkSignIn state, const QString &account = {});
    void setVirtualMachineInventory(const QJsonArray &resources);

signals:
    void applyRequested(const EnvironmentDefinition &definition);
    void virtualMachineControlsActivityChanged(bool active);
    void resourceControlsRequested(const QString &kind, const QString &id, const QString &workdir);
    void runtimeInventoryRequested();
    void machineRefreshRequested();
    void blueGreenTargetsRequested();
    void connectNetworkRequested();
    void networkSignInRequested();
    void connectHostedNetworkRequested();
    void createNetworkRequested();
    void networkSettingsRequested();
    void networkEnrollmentRequested();
    void brokerBackupRequested();
    void remoteVmHostDesktopRequested();
    void containerTargetsChanged();
    void inventoryProblemChanged(const QString &workdir, const QString &error);

protected:
    void resizeEvent(QResizeEvent *event) override;

private:
    void updateInventoryLayout(bool compact);
    void refresh();
    void loadInventory(bool foreground);
    void resetInventoryFeedback();
    void addEnvironment();
    void createVmDefinition();
    void createContainerDefinition();
    void saveDefinition(EnvironmentDefinition definition, QStringList arguments, bool start);
    QWidget *buildInspector(bool canvas);
    void includeFiles();
    void editDefinition();
    void createAccessMatrix();
    void editActiveAccessMatrix();
    void editAccessMatrix();
    void openAccessMatrix(const QString &path, const QString &digest, const QJsonObject &policy);
    void runOperatorCommand(const QStringList &arguments,
                                std::function<void(const QByteArray &, const QString &)> completed,
                                int timeoutMs = 10000, const QString &command = QStringLiteral("environment"));
    void showDefinitions(const QVector<EnvironmentDefinition> &definitions);
    void renderDefinitions();
    void filterInventoryList();
    void selectDefinition(const QString &path);
    QString definitionStatus(const EnvironmentDefinition &definition) const;
    QString definitionKind(const EnvironmentDefinition &definition) const;
    QString definitionSource(const EnvironmentDefinition &definition) const;
    QString runtimeState(const EnvironmentDefinition &definition) const;
    QString runtimeLabel(const EnvironmentDefinition &definition, const QString &state) const;
    QString resourceKind(const ResourceNode &node) const;
    QString resourceDetails(const ResourceNode &node) const;
    void showControls(QWidget *controls);

    EnvironmentDefinitionsClient m_client;
    QVector<EnvironmentDefinition> m_definitions;
    QSet<QString> m_ambiguousDefinitions;
    QVector<ResourceNode> m_machineNodes;
    QVector<ResourceEdge> m_machineEdges;
    QVector<ResourceNode> m_externalNodes;
    QJsonArray m_virtualMachineInventory;
    QJsonArray m_machineCapabilities;
    QJsonArray m_pairedMachines;
    QSet<QString> m_applying;
    QHash<QString, QString> m_vmStates;
    QTimer m_vmExpiry;
    QTimer m_inventoryRefresh;
    qint64 m_vmObservedAt = 0;
    QString m_selectedPath;
    QString m_savedPolicyPath;
    QString m_workdir;
    QStringList m_files;
    bool m_active = false;
    bool m_terminalInventoryActive = false;
    QStackedWidget *m_sections = nullptr;
    QWidget *m_inventory = nullptr;
    QWidget *m_virtualMachineControls = nullptr;
    QStackedWidget *m_views = nullptr;
    QPushButton *m_toolbarMore = nullptr;
    QTabBar *m_viewTabs = nullptr;
    QPushButton *m_refreshButton = nullptr;
    QPushButton *m_addButton = nullptr;
    QPushButton *m_groupsButton = nullptr;
    QPushButton *m_networkButton = nullptr;
    QAction *m_currentNetwork = nullptr;
    QAction *m_workNetwork = nullptr;
    QAction *m_networkSignIn = nullptr;
    QAction *m_enrollmentAction = nullptr;
    QAction *m_brokerBackup = nullptr;
    dockpipe::ui::ResponsivePanes *m_listPanes = nullptr;
    ResourceCanvas *m_canvas = nullptr;
    QTreeWidget *m_list = nullptr;
    QLineEdit *m_listSearch = nullptr;
    QLabel *m_listCount = nullptr;
    QLabel *m_listEmpty = nullptr;
    QLabel *m_canvasDetails = nullptr;
    QLabel *m_listDetails = nullptr;
    QLabel *m_status = nullptr;
    dockpipe::ui::OperationFeedback *m_inventoryFeedback = nullptr;
    quint64 m_inventoryTicket = 0;
    QVector<QLabel *> m_inspectorTitles;
    QProcess *m_generation = nullptr;
    QProcess *m_operatorCommand = nullptr;
    QVector<QPushButton *> m_edit;
    QVector<QPushButton *> m_editAccessMatrix;
    QVector<QPushButton *> m_apply;
    QPushButton *m_back = nullptr;
    struct ComposeTarget {
        QString path;
        QString container;
        QString worker;
        QString state;
        QString service;
        QString fingerprint;
    };
    void reviewComposeService(const ComposeTarget &target);
    void showComposeReview(const ComposeTarget &target, const QStringList &arguments, const QJsonObject &review);
    QString m_composeFeedback;
    QHash<QString, ComposeTarget> m_composeTargets;
    QVector<QPushButton *> m_resourceControls;
    QBoxLayout *m_canvasActions = nullptr;
    bool m_compact = false;
};
