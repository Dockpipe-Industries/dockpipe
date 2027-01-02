#include <QObject>

// Discovery reads Qt metadata without loading or executing the provider.
class DashboardCatalogFixture final : public QObject {
    Q_OBJECT
    Q_PLUGIN_METADATA(IID "com.dockpipe.launcher.DisplayPackage/1.0" FILE "DashboardCatalogFixture.json")
};

#include "DashboardCatalogFixture.moc"
