#pragma once

#include "ContentDialog.h"

#include <QJsonArray>
#include <optional>

class QComboBox;
class QLabel;
class QLineEdit;
class QPushButton;
class QTabWidget;
class QTableWidget;
class QTextBrowser;
class PackageCommand;

class PackageManagerDialog : public dockpipe::ui::ContentDialog {
    Q_OBJECT
public:
    explicit PackageManagerDialog(const QString &hintWorkdir, QWidget *parent = nullptr);
    ~PackageManagerDialog() override;
    void showRemoteProviders(const QString &capability = {});

signals:
    void packageInstalled(const QString &name);

protected:
    void done(int result) override;

private:
    void loadInstalled();
    void loadRemote();
    void installSelected();
    void uninstallSelected();
    bool canUninstall(const QJsonObject &record) const;
    void cancelOperations();
    bool commandsBusy() const;
    void updateCompactLayout(bool compact);
    bool versionInstalled(const QJsonObject &record) const;
    void applyFilter();
    void refreshDetails();
    void updateButtons();
    QJsonObject selection() const;
    void run(PackageCommand *command, const QStringList &arguments);

    QString m_hintWorkdir;
    QString m_manifest;
    QString m_installRoot;
    enum class Operation { Catalog, Install, Uninstall };
    Operation m_operation = Operation::Catalog;
    bool m_cancelling = false;
    std::optional<int> m_pendingResult;
    bool m_inventoryReady = false;
    bool m_remoteProvidersOnly = false;
    int m_tableRowHeight = 0;
    QString m_remoteProviderCapability;
    QString m_installingPackage;
    QJsonArray m_installed;
    QJsonArray m_available;
    PackageCommand *m_localCommand = nullptr;
    PackageCommand *m_remoteCommand = nullptr;
    QComboBox *m_catalogType = nullptr;
    QComboBox *m_remote = nullptr;
    QLineEdit *m_search = nullptr;
    QLabel *m_status = nullptr;
    QLabel *m_actionHint = nullptr;
    QLabel *m_localStatus = nullptr;
    QPushButton *m_refresh = nullptr;
    QPushButton *m_install = nullptr;
    QPushButton *m_openPackage = nullptr;
    QPushButton *m_uninstall = nullptr;
    QPushButton *m_cancel = nullptr;
    QPushButton *m_close = nullptr;
    QTabWidget *m_tabs = nullptr;
    QTableWidget *m_installedTable = nullptr;
    QTableWidget *m_marketplaceTable = nullptr;
    QTextBrowser *m_details = nullptr;
};
