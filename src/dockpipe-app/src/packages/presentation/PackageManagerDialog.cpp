#include "PackageWidgets.h"
#include "PackageManagerDialog.h"
#include "InventoryListPresentation.h"

#include "DockpipeChoices.h"
#include "LauncherSettings.h"
#include "PackageCommand.h"
#include "ResponsivePanes.h"
#include "Theme.h"

#include <QComboBox>
#include <QDialogButtonBox>
#include <QDir>
#include <QHeaderView>
#include <QJsonObject>
#include <QLabel>
#include <QLocale>
#include <QLineEdit>
#include <QPushButton>
#include <QTabWidget>
#include <QTableWidget>
#include <QTextBrowser>
#include <QTimer>
#include <QUrl>
#include <QVBoxLayout>
#include <cmath>
#include <limits>

namespace {
QTableWidget *packageTable()
{
    auto *table = new QTableWidget;
    dockpipe::ui::styleInventoryList(*table, dockpipe::ui::InventoryListStyle::Embedded);
    table->setColumnCount(6);
    table->setHorizontalHeaderLabels({PackageManagerDialog::tr("Name"), PackageManagerDialog::tr("Version"), PackageManagerDialog::tr("Type"), PackageManagerDialog::tr("Source"), PackageManagerDialog::tr("Size"), PackageManagerDialog::tr("Status")});
    table->setSelectionBehavior(QAbstractItemView::SelectRows);
    table->setSelectionMode(QAbstractItemView::SingleSelection);
    table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    table->setAlternatingRowColors(true);
    table->verticalHeader()->setVisible(false);
    table->horizontalHeader()->setSectionResizeMode(0, QHeaderView::Stretch);
    table->horizontalHeader()->setSectionResizeMode(4, QHeaderView::ResizeToContents);
    table->horizontalHeader()->setStretchLastSection(true);
    return table;
}

QString remoteManifest(QString remote)
{
    QUrl url(remote);
    if (url.path().isEmpty() || url.path() == QStringLiteral("/"))
        url.setPath(QStringLiteral("/packages/latest.json"));
    return url.toString();
}

QString archiveSize(const QJsonObject &record)
{
    const auto value = record.value(QStringLiteral("size_bytes"));
    const double bytes = value.toDouble(-1);
    if (!value.isDouble() || !std::isfinite(bytes) || bytes < 0 || std::floor(bytes) != bytes
        || bytes >= static_cast<double>(std::numeric_limits<qint64>::max()))
        return PackageManagerDialog::tr("Not available");
    return QLocale().formattedDataSize(static_cast<qint64>(bytes), 1, QLocale::DataSizeIecFormat);
}

QString catalogType(const QJsonObject &record)
{
    const QString type = record.value(QStringLiteral("catalog_type")).toString();
    if (type == QStringLiteral("app") || type == QStringLiteral("workflow")
        || type == QStringLiteral("integration") || type == QStringLiteral("core"))
        return type;
    const QString kind = record.value(QStringLiteral("kind")).toString();
    return kind == QStringLiteral("resolver") ? QStringLiteral("integration") : kind;
}

QString catalogTypeLabel(const QString &type)
{
    if (type == QStringLiteral("app"))
        return PackageManagerDialog::tr("App");
    if (type == QStringLiteral("workflow"))
        return PackageManagerDialog::tr("Workflow");
    if (type == QStringLiteral("integration"))
        return PackageManagerDialog::tr("Integration");
    if (type == QStringLiteral("core"))
        return PackageManagerDialog::tr("Core");
    return type;
}

void populate(QTableWidget *table, const QJsonArray &packages, const QString &filter, const QString &status,
              bool remoteProvidersOnly, const QString &remoteProviderCapability, const QString &typeFilter)
{
    const QSignalBlocker blocker(table);
    table->setRowCount(0);
    for (const auto &value : packages) {
        const auto record = value.toObject();
        const QString capability = record.value(QStringLiteral("capability")).toString();
        if (remoteProvidersOnly && (record.value(QStringLiteral("kind")).toString() != QStringLiteral("resolver")
            || (capability != QStringLiteral("remote.edge") && capability != QStringLiteral("remote.broker"))))
            continue;
        if (!remoteProviderCapability.isEmpty() && capability != remoteProviderCapability)
            continue;
        if (!typeFilter.isEmpty() && catalogType(record) != typeFilter)
            continue;
        QStringList searchable;
        searchable.append(catalogType(record));
        for (const auto &category : record.value(QStringLiteral("categories")).toArray())
            searchable.append(category.toString());
        for (const auto &field : {"name", "title", "description", "kind", "provider", "capability", "version", "source"})
            searchable.append(record.value(QLatin1String(field)).toString());
        if (!searchable.join(QLatin1Char(' ')).contains(filter, Qt::CaseInsensitive))
            continue;
        const int row = table->rowCount();
        table->insertRow(row);
        QString title = record.value(QStringLiteral("title")).toString();
        if (title.isEmpty())
            title = record.value(QStringLiteral("name")).toString();
        auto *item = new QTableWidgetItem(title);
        item->setData(Qt::UserRole, record);
        table->setItem(row, 0, item);
        table->setItem(row, 1, new QTableWidgetItem(record.value(QStringLiteral("version")).toString()));
        table->setItem(row, 2, new QTableWidgetItem(catalogTypeLabel(catalogType(record))));
        table->setItem(row, 3, new QTableWidgetItem(record.value(QStringLiteral("source")).toString()));
        auto *size = new QTableWidgetItem(archiveSize(record));
        size->setToolTip(PackageManagerDialog::tr("Compressed package archive size. Does not include extracted files, caches or separately installed dependencies."));
        table->setItem(row, 4, size);
        table->setItem(row, 5, new QTableWidgetItem(record.value(QStringLiteral("status")).toString(status)));
    }
    if (table->rowCount() > 0)
        table->selectRow(0);
}
} // namespace

PackageManagerDialog::PackageManagerDialog(const QString &hintWorkdir, QWidget *parent)
    : ContentDialog(parent, tr("Packages")), m_hintWorkdir(hintWorkdir)
{
    setObjectName(QStringLiteral("packageManagerDialog"));
    if (m_hintWorkdir.isEmpty())
        m_hintWorkdir = QDir::homePath();
    m_localCommand = new PackageCommand(this);
    m_remoteCommand = new PackageCommand(this);
    auto *body = new QWidget;
    auto *layout = new QVBoxLayout(body);
    layout->setContentsMargins(0, 0, 0, 0);
    auto *intro = new QLabel(tr("Install packages from Marketplace. Manage your packages in Installed."));
    intro->setWordWrap(true);
    layout->addWidget(intro);
    auto *remoteRow = new QHBoxLayout;
    remoteRow->addWidget(new QLabel(tr("Remote")));
    m_remote = new QComboBox;
    m_remote->setAccessibleName(tr("Package remote"));
    m_remote->setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
    m_remote->setMinimumContentsLength(9);
    m_remote->addItems(LauncherSettings::current().packageRemotes);
    remoteRow->addWidget(m_remote, 1);
    m_refresh = new QPushButton(tr("Refresh"));
    m_refresh->setObjectName(QStringLiteral("refreshPackages"));
    remoteRow->addWidget(m_refresh);
    layout->addLayout(remoteRow);
    m_search = new QLineEdit;
    m_search->setAccessibleName(tr("Search packages"));
    m_search->setPlaceholderText(tr("Search packages…"));
    auto *filterRow = new QHBoxLayout;
    filterRow->addWidget(m_search, 1);
    m_catalogType = new QComboBox;
    m_catalogType->setObjectName(QStringLiteral("packageTypeFilter"));
    m_catalogType->setAccessibleName(tr("Package type"));
    m_catalogType->addItem(tr("All types"), QString());
    m_catalogType->addItem(tr("Apps"), QStringLiteral("app"));
    m_catalogType->addItem(tr("Workflows"), QStringLiteral("workflow"));
    m_catalogType->addItem(tr("Integrations"), QStringLiteral("integration"));
    m_catalogType->addItem(tr("Core"), QStringLiteral("core"));
    filterRow->addWidget(m_catalogType);
    layout->addLayout(filterRow);
    auto *panes = new dockpipe::ui::ResponsivePanes;
    panes->setMinimumHeight(320);
    panes->tabBar()->setObjectName(QStringLiteral("packagePaneTabs"));
    panes->tabBar()->setAccessibleName(tr("Package panes"));
    m_tabs = new QTabWidget;
    m_tabs->setObjectName(QStringLiteral("packageCatalogTabs"));
    m_installedTable = packageTable();
    m_installedTable->setObjectName(QStringLiteral("installedPackages"));
    m_marketplaceTable = packageTable();
    m_marketplaceTable->setObjectName(QStringLiteral("marketplacePackages"));
    m_tabs->addTab(m_installedTable, tr("Installed"));
    m_tabs->addTab(m_marketplaceTable, tr("Marketplace"));
    m_tableRowHeight = m_installedTable->verticalHeader()->defaultSectionSize();
    panes->addPane(m_tabs, tr("Packages"));
    m_details = new QTextBrowser;
    m_details->setObjectName(QStringLiteral("packageDetails"));
    m_details->setAccessibleName(tr("Selected package details"));
    panes->addPane(m_details, tr("Details"));
    panes->setExpandedSizes({680, 340});
    layout->addWidget(panes, 1);
    m_localStatus = new QLabel;
    m_localStatus->setWordWrap(true);
    m_localStatus->setTextFormat(Qt::PlainText);
    layout->addWidget(m_localStatus);
    m_status = new QLabel;
    m_status->setObjectName(QStringLiteral("packageStatus"));
    m_status->setWordWrap(true);
    m_status->setTextFormat(Qt::PlainText);
    layout->addWidget(m_status);
    m_actionHint = new QLabel;
    m_actionHint->setWordWrap(true);
    layout->addWidget(m_actionHint);
    auto *footer = new QWidget;
    auto *actions = new QHBoxLayout(footer);
    actions->setContentsMargins(0, 0, 0, 0);
    actions->addStretch();
    m_cancel = new QPushButton(tr("Cancel operation"));
    m_cancel->setObjectName(QStringLiteral("cancelPackageOperation"));
    m_install = new QPushButton(tr("Install"));
    m_openPackage = new QPushButton(tr("Open package"));
    m_openPackage->setObjectName(QStringLiteral("openPackage"));
    m_openPackage->setAutoDefault(false);
    connect(&packagewidgets::catalogFor("applications").scan, &QFutureWatcherBase::finished,
            this, &PackageManagerDialog::updateButtons);
    connect(m_openPackage, &QPushButton::clicked, this, [this] {
        if (m_inventoryReady && !commandsBusy() && !m_pendingResult && m_tabs->currentIndex() == 0)
            packagewidgets::openApplication(this, selection(), m_hintWorkdir);
    });
    m_uninstall = new QPushButton(tr("Uninstall"));
    m_uninstall->setObjectName(QStringLiteral("uninstallPackage"));
    m_install->setObjectName(QStringLiteral("installPackage"));
    m_close = new QPushButton(tr("Close"));
    m_close->setObjectName(QStringLiteral("closePackageManager"));
    setDockpipeActionStyle(*m_cancel, LauncherActionStyle::Secondary);
    setDockpipeActionStyle(*m_install, LauncherActionStyle::Primary);
    setDockpipeActionStyle(*m_close, LauncherActionStyle::Secondary);
    m_uninstall->setAutoDefault(false);
    actions->addWidget(m_cancel);
    actions->addWidget(m_install);
    actions->addWidget(m_openPackage);
    actions->addWidget(m_uninstall);
    actions->addWidget(m_close);
    setContent(body, footer, 1060);
    setCompactLayout([this, filterRow, actions](bool compact) {
        const auto direction = compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight;
        filterRow->setDirection(direction);
        actions->setDirection(direction);
        updateCompactLayout(compact);
    });

    connect(m_search, &QLineEdit::textChanged, this, &PackageManagerDialog::applyFilter);
    connect(m_catalogType, &QComboBox::currentIndexChanged, this, &PackageManagerDialog::applyFilter);
    connect(m_tabs, &QTabWidget::currentChanged, this, &PackageManagerDialog::refreshDetails);
    connect(m_installedTable, &QTableWidget::itemSelectionChanged, this, &PackageManagerDialog::refreshDetails);
    connect(m_marketplaceTable, &QTableWidget::itemSelectionChanged, this, &PackageManagerDialog::refreshDetails);
    connect(m_remote, &QComboBox::currentIndexChanged, this, &PackageManagerDialog::loadRemote);
    connect(m_refresh, &QPushButton::clicked, this, [this]() { loadInstalled(); loadRemote(); });
    connect(m_install, &QPushButton::clicked, this, &PackageManagerDialog::installSelected);
    connect(m_uninstall, &QPushButton::clicked, this, &PackageManagerDialog::uninstallSelected);
    connect(m_cancel, &QPushButton::clicked, this, &PackageManagerDialog::cancelOperations);
    connect(m_close, &QPushButton::clicked, this, &QDialog::reject);
    connect(m_localCommand, &PackageCommand::completed, this, [this](const QJsonObject &result) {
        m_inventoryReady = true;
        m_installed = result.value(QStringLiteral("packages")).toArray();
        m_installRoot = result.value(QStringLiteral("install_root")).toString();
        QStringList warnings;
        for (const auto &warning : result.value(QStringLiteral("warnings")).toArray())
            warnings.append(warning.toString());
        m_localStatus->setText(warnings.isEmpty() ? tr("Install location: %1").arg(m_installRoot) : warnings.join(QLatin1Char('\n')).left(2000));
        applyFilter();
    });
    connect(m_localCommand, &PackageCommand::failed, this, [this](const QString &error) {
        m_localStatus->setText(error);
        updateButtons();
    });
    connect(m_remoteCommand, &PackageCommand::completed, this, [this](const QJsonObject &result) {
        if (m_operation != Operation::Catalog) {
            const bool installed = m_operation == Operation::Install;
            m_operation = Operation::Catalog;
            m_status->setText((installed ? tr("Installed: %1") : tr("Uninstalled: %1. Package data and settings were kept."))
                                 .arg(result.value(QStringLiteral("path")).toString()));
            loadInstalled();
            if (installed)
                emit packageInstalled(m_installingPackage);
        } else {
            m_manifest = result.value(QStringLiteral("manifest")).toString();
            m_available = result.value(QStringLiteral("packages")).toArray();
            for (int index = 0; index < m_available.size(); ++index) {
                auto record = m_available[index].toObject();
                record.insert(QStringLiteral("source"), m_remote->currentText());
                m_available[index] = record;
            }
            m_status->setText(tr("%1 packages for %2").arg(m_available.size()).arg(result.value(QStringLiteral("platform")).toString()));
        }
        applyFilter();
    });
    connect(m_remoteCommand, &PackageCommand::failed, this, [this](const QString &error) {
        const bool changedPackages = m_operation != Operation::Catalog;
        m_operation = Operation::Catalog;
        m_status->setText(error);
        if (changedPackages) {
            m_cancelling = false;
            loadInstalled();
        }
        updateButtons();
    });
    loadInstalled();
    loadRemote();
}

void PackageManagerDialog::updateCompactLayout(bool compact)
{
    const int minimum = compact ? dockpipe::ui::touchTarget : 0;
    for (auto *control : QList<QWidget *>{m_refresh, m_cancel, m_install, m_uninstall, m_close, m_remote, m_search, m_catalogType})
        control->setMinimumHeight(minimum);
    m_tabs->tabBar()->setStyleSheet(compact
        ? QStringLiteral("QTabBar::tab { min-height: %1px; }").arg(dockpipe::ui::touchTarget)
        : QString());

    for (auto *table : {m_installedTable, m_marketplaceTable}) {
        for (int column = 2; column < table->columnCount(); ++column)
            table->setColumnHidden(column, compact);

        auto *header = table->horizontalHeader();
        header->setStretchLastSection(!compact);
        header->setSectionResizeMode(1, compact ? QHeaderView::Fixed : QHeaderView::Interactive);
        table->setHorizontalScrollBarPolicy(compact ? Qt::ScrollBarAlwaysOff : Qt::ScrollBarAsNeeded);
        table->verticalHeader()->setMinimumSectionSize(compact ? dockpipe::ui::touchTarget : -1);
        table->verticalHeader()->setDefaultSectionSize(compact ? dockpipe::ui::touchTarget : m_tableRowHeight);
    }
}

bool PackageManagerDialog::commandsBusy() const
{
    return m_remoteCommand->busy() || m_localCommand->busy();
}

void PackageManagerDialog::cancelOperations()
{
    if (!commandsBusy() || m_cancelling)
        return;

    m_cancelling = true;
    m_status->setText(tr("Cancelling…"));
    m_localCommand->cancel();
    m_remoteCommand->cancel();
    updateButtons();
}

void PackageManagerDialog::done(int result)
{
    if (commandsBusy()) {
        if (!m_pendingResult)
            m_pendingResult = result;
        cancelOperations();
        return;
    }

    m_pendingResult.reset();
    updateButtons();
    ContentDialog::done(result);
}

PackageManagerDialog::~PackageManagerDialog()
{
    // Stop children while the dialog state still exists; no callbacks during destruction.
    m_localCommand->disconnect(this);
    m_remoteCommand->disconnect(this);
    delete m_localCommand;
    delete m_remoteCommand;
}

void PackageManagerDialog::showRemoteProviders(const QString &capability)
{
    m_remoteProvidersOnly = true;
    m_remoteProviderCapability = capability;
    setWindowTitle(tr("Install remote-access provider"));
    m_search->setPlaceholderText(tr("Search remote-access providers…"));
    m_tabs->setCurrentIndex(1);
    applyFilter();
}

void PackageManagerDialog::run(PackageCommand *command, const QStringList &arguments)
{
    command->start(DockpipeChoices::preferredDockpipeBinary(m_hintWorkdir), arguments, m_hintWorkdir);
    updateButtons();
}

void PackageManagerDialog::loadInstalled()
{
    if (m_pendingResult || m_localCommand->busy())
        return;
    m_inventoryReady = false;
    run(m_localCommand, {QStringLiteral("package"), QStringLiteral("list"), QStringLiteral("--format"), QStringLiteral("json"), QStringLiteral("--workdir"), m_hintWorkdir});
}

void PackageManagerDialog::loadRemote()
{
    if (m_pendingResult || m_remoteCommand->busy())
        return;
    m_available = {};
    m_manifest.clear();
    applyFilter();
    if (m_remote->currentText().isEmpty()) {
        m_status->setText(tr("Add a package remote in Settings to browse Marketplace."));
        return;
    }
    m_status->setText(tr("Loading remote catalog…"));
    run(m_remoteCommand, {QStringLiteral("package"), QStringLiteral("catalog"), QStringLiteral("--remote"), remoteManifest(m_remote->currentText())});
}

QJsonObject PackageManagerDialog::selection() const
{
    auto *table = m_tabs->currentIndex() == 0 ? m_installedTable : m_marketplaceTable;
    const auto *item = table->item(table->currentRow(), 0);
    return item ? item->data(Qt::UserRole).toJsonObject() : QJsonObject{};
}

void PackageManagerDialog::installSelected()
{
    const auto record = selection();
    if (!m_inventoryReady || record.isEmpty() || m_manifest.isEmpty() || m_pendingResult || commandsBusy()
        || m_tabs->currentIndex() != 1 || versionInstalled(record))
        return;
    m_operation = Operation::Install;
    m_installingPackage = record.value(QStringLiteral("name")).toString();
    m_status->setText(tr("Downloading and verifying %1…").arg(record.value(QStringLiteral("name")).toString()));
    run(m_remoteCommand, {QStringLiteral("package"), QStringLiteral("install"), QStringLiteral("--remote"), m_manifest,
        QStringLiteral("--kind"), record.value(QStringLiteral("kind")).toString(),
        QStringLiteral("--name"), record.value(QStringLiteral("name")).toString(),
        QStringLiteral("--sha256"), record.value(QStringLiteral("sha256")).toString()});
}

void PackageManagerDialog::uninstallSelected()
{
    const auto record = selection();
    if (!canUninstall(record))
        return;

    const QString name = record.value(QStringLiteral("name")).toString();
    const QString version = record.value(QStringLiteral("version")).toString();
    const QString selectionLabel = version.isEmpty() ? name : tr("%1 %2").arg(name, version);
    auto *confirmation = new dockpipe::ui::ContentDialog(this, tr("Uninstall package"));
    auto *message = new QLabel(tr("Uninstall %1? Package data and settings are kept.")
                                  .arg(selectionLabel));
    message->setWordWrap(true);
    message->setTextFormat(Qt::PlainText);
    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Cancel);
    auto *remove = buttons->addButton(tr("Uninstall"), QDialogButtonBox::DestructiveRole);
    remove->setObjectName(QStringLiteral("dangerButton"));
    remove->setAutoDefault(false);
    auto *cancel = buttons->button(QDialogButtonBox::Cancel);
    cancel->setDefault(true);
    connect(remove, &QPushButton::clicked, confirmation, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, confirmation, &QDialog::reject);
    connect(confirmation, &QDialog::accepted, this, [this, record] {
        if (!canUninstall(record) || selection() != record)
            return;

        m_operation = Operation::Uninstall;
        m_status->setText(tr("Uninstalling %1…").arg(record.value(QStringLiteral("name")).toString()));
        run(m_remoteCommand, {QStringLiteral("package"), QStringLiteral("uninstall"),
                             QStringLiteral("--path"), record.value(QStringLiteral("path")).toString()});
    });
    confirmation->setContent(message, buttons, 420);
    confirmation->openFor(m_uninstall, cancel);
}

bool PackageManagerDialog::canUninstall(const QJsonObject &record) const
{
    return m_inventoryReady && m_tabs->currentIndex() == 0 && !m_pendingResult && !commandsBusy()
        && record.value(QStringLiteral("removable")).toBool();
}

bool PackageManagerDialog::versionInstalled(const QJsonObject &record) const
{
    for (const auto &value : m_installed) {
        const auto installed = value.toObject();
        if (installed.value(QStringLiteral("name")) == record.value(QStringLiteral("name"))
            && installed.value(QStringLiteral("kind")) == record.value(QStringLiteral("kind"))
            && installed.value(QStringLiteral("version")) == record.value(QStringLiteral("version")))
            return true;
    }
    return false;
}

void PackageManagerDialog::applyFilter()
{
    populate(m_installedTable, m_installed, m_search->text(), tr("Installed"), m_remoteProvidersOnly,
             m_remoteProviderCapability, m_catalogType->currentData().toString());
    QJsonArray available = m_available;
    for (int index = 0; index < available.size(); ++index) {
        auto remote = available[index].toObject();
        if (versionInstalled(remote))
            remote.insert(QStringLiteral("status"), tr("Installed"));
        available[index] = remote;
    }
    populate(m_marketplaceTable, available, m_search->text(), tr("Available"), m_remoteProvidersOnly,
             m_remoteProviderCapability, m_catalogType->currentData().toString());
    m_tabs->setTabText(0, tr("Installed (%1)").arg(m_installedTable->rowCount()));
    m_tabs->setTabText(1, tr("Marketplace (%1)").arg(m_marketplaceTable->rowCount()));
    refreshDetails();
}

void PackageManagerDialog::refreshDetails()
{
    const auto record = selection();
    QStringList lines;
    if (!record.isEmpty()) {
        const bool marketplace = m_tabs->currentIndex() == 1;
        const QString label = marketplace ? tr("Download size") : tr("Stored archive size");
        lines.append(tr("%1: %2").arg(label, archiveSize(record)));
        const QString status = record.value(QStringLiteral("status")).toString(marketplace ? tr("Available") : tr("Installed"));
        lines.append(tr("Status: %1").arg(status));
    }
    const QList<QPair<QString, QString>> fields{
        {QStringLiteral("name"), tr("Name")},
        {QStringLiteral("title"), tr("Title")},
        {QStringLiteral("version"), tr("Version")},
        {QStringLiteral("catalog_type"), tr("Type")},
        {QStringLiteral("kind"), tr("Kind")},
        {QStringLiteral("description"), tr("Description")},
        {QStringLiteral("provider"), tr("Provider")},
        {QStringLiteral("capability"), tr("Capability")},
        {QStringLiteral("source"), tr("Source")},
        {QStringLiteral("path"), tr("Path")},
        {QStringLiteral("sha256"), tr("SHA-256")}
    };
    for (const auto &field : fields) {
        const QString value = record.value(field.first).toString();
        if (value.isEmpty())
            continue;
        const QString displayedValue = field.first == QStringLiteral("catalog_type")
            ? catalogTypeLabel(value) : value;
        lines.append(tr("%1: %2").arg(field.second, displayedValue));
    }
    if (m_tabs->currentIndex() == 1 && !record.isEmpty() && !versionInstalled(record)) {
        lines.append(tr("Installs this package only. Required resolvers must also be installed. Existing project packages can take precedence."));
        lines.append(tr("A user copy of the same filename will be replaced after verification."));
    }
    m_details->setPlainText(lines.join(QStringLiteral("\n\n")));
    updateButtons();
}

void PackageManagerDialog::updateButtons()
{
    const bool busy = commandsBusy();
    if (!busy && m_pendingResult) {
        QTimer::singleShot(0, this, [this] {
            if (m_pendingResult)
                done(*m_pendingResult);
        });
        return;
    }

    if (!busy)
        m_cancelling = false;
    const bool marketplace = m_tabs->currentIndex() == 1;
    const auto record = selection();
    const bool installed = versionInstalled(record);
    m_remote->setEnabled(!busy);
    m_refresh->setEnabled(!busy);
    m_cancel->setVisible(busy);
    m_cancel->setEnabled(busy && !m_cancelling);
    m_close->setEnabled(!m_pendingResult);
    m_install->setVisible(marketplace);
    m_install->setText(installed ? tr("Installed") : tr("Install"));
    m_install->setEnabled(m_inventoryReady && !busy && marketplace && !m_manifest.isEmpty() && !record.isEmpty() && !installed);
    m_openPackage->setVisible(!marketplace && !packagewidgets::application(record).id.isEmpty());
    m_openPackage->setEnabled(m_inventoryReady && !busy);
    m_uninstall->setVisible(!marketplace && !record.isEmpty());
    m_uninstall->setEnabled(canUninstall(record));
    QString hint;
    if (!marketplace && !record.isEmpty()) {
        if (record.value(QStringLiteral("kind")).toString() == QStringLiteral("core"))
            hint = tr("Core is required by Dockpipe and cannot be uninstalled here.");
        else if (record.value(QStringLiteral("source")).toString() == QStringLiteral("System"))
            hint = tr("This package is managed by your Dockpipe installer and cannot be uninstalled here.");
        else if (!record.value(QStringLiteral("removable")).toBool())
            hint = tr("This package is managed outside the user store and cannot be uninstalled here.");
        else
            hint = tr("Uninstall removes this package. Its data and settings are kept.");
    } else if (marketplace && installed) {
        hint = tr("This version is already installed. Manage it from the Installed tab.");
    }
    m_actionHint->setText(hint);
    m_actionHint->setVisible(!hint.isEmpty());
}
