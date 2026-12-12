#include "SettingsDialog.h"
#include "FormField.h"
#include "WorkspacePackageManager.h"
#include "RemoteSecurityWidget.h"
#include "ResponsiveWidth.h"
#include "Theme.h"
#include "LauncherTranslations.h"
#include <QApplication>
#include <QComboBox>
#include <QMessageBox>
#ifdef Q_OS_MAC
#include "DesktopPermissionsWidget.h"
#endif
#include <QProgressBar>
#include <QSignalBlocker>

#include <QDialogButtonBox>
#include <QFileDialog>
#include <QFormLayout>
#include <QHBoxLayout>
#include <QLabel>
#include <QLineEdit>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QResizeEvent>
#include <QScreen>
#include <QVBoxLayout>
#include <QCheckBox>
#include <QFrame>
#include <QScrollArea>
#include <QTabBar>
#include <QTabWidget>

namespace {

QLabel *settingsLabel(const QString &text, const char *objectName)
{
    auto *label = new QLabel(text);
    label->setObjectName(QString::fromLatin1(objectName));
    label->setWordWrap(true);
    return label;
}

QScrollArea *settingsPage(QVBoxLayout *&layout, const QString &title, const QString &description)
{
    auto *scroll = new QScrollArea;
    scroll->setObjectName("settingsScrollArea");
    scroll->setWidgetResizable(true);
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);
    scroll->viewport()->setObjectName("settingsViewport");
    auto *content = new QWidget;
    content->setObjectName("settingsPage");
    layout = new QVBoxLayout(content);
    layout->setContentsMargins(22, 22, 22, 22);
    layout->setSpacing(16);
    layout->addWidget(settingsLabel(title, "settingsTitle"));
    layout->addWidget(settingsLabel(description, "settingsDescription"));
    scroll->setWidget(content);
    return scroll;
}

QFrame *settingsCard(QVBoxLayout *&layout, const QString &title)
{
    auto *card = new QFrame;
    card->setObjectName("settingsCard");
    card->setProperty("settingsCard", true);
    layout = new QVBoxLayout(card);
    layout->setContentsMargins(18, 16, 18, 16);
    layout->setSpacing(12);
    layout->addWidget(settingsLabel(title, "settingsSectionTitle"));
    return card;
}

} // namespace

SettingsDialog::SettingsDialog(const LauncherSettings &settings, QWidget *parent)
    : QDialog(parent), m_settings(settings)
{
    setWindowTitle(tr("Settings"));
    setObjectName("settingsDialog");
    auto *outer = new QVBoxLayout(this);
    outer->setContentsMargins(20, 20, 20, 16);
    outer->setSpacing(16);
    QVBoxLayout *generalLayout = nullptr;
    auto *generalPage = settingsPage(generalLayout, tr("Appearance & workspace"),
        tr("Choose how your workspace looks and what appears in the sidebar."));
    QVBoxLayout *appearanceLayout = nullptr;
    auto *appearance = settingsCard(appearanceLayout, tr("Appearance"));
    m_themeForm = new QFormLayout;
    m_themeForm->setContentsMargins(0, 0, 0, 0);
    m_themeForm->setHorizontalSpacing(24);
    m_themeMode = new QComboBox;
    m_themeMode->setObjectName("settingsThemeMode");
    m_themeMode->addItem(tr("System"), int(LauncherThemeMode::System));
    m_themeMode->addItem(tr("Light"), int(LauncherThemeMode::Light));
    m_themeMode->addItem(tr("Dark"), int(LauncherThemeMode::Dark));
    m_themeMode->setCurrentIndex(m_themeMode->findData(int(dockpipeLauncherThemeMode())));
    m_themeForm->addRow(tr("Theme"), m_themeMode);
    m_language = new QComboBox;
    m_language->setObjectName("settingsLanguage");
    m_language->addItem(tr("System language"), "system");
    for (const auto &language : LauncherTranslations::languages())
        m_language->addItem(language.nativeName, language.code);
    m_language->setCurrentIndex(m_language->findData(LauncherTranslations::savedLanguage()));
    m_themeForm->addRow(tr("Language"), m_language);
    appearanceLayout->addLayout(m_themeForm);
    appearanceLayout->addWidget(settingsLabel(
        tr("Changes preview immediately. Save keeps your choice; Cancel restores it. System follows your device."), "settingsDescription"));
    auto *languageNotice = settingsLabel(tr("Restart Dockpipe to apply a language change."), "settingsNotice");
    appearanceLayout->addWidget(languageNotice);
    generalLayout->addWidget(appearance);
    connect(m_themeMode, qOverload<int>(&QComboBox::currentIndexChanged), this, [this]() {
        m_themePreviewed = true;
        previewDockpipeLauncherTheme(*qApp, static_cast<LauncherThemeMode>(m_themeMode->currentData().toInt()));
    });

    QVBoxLayout *sidebarLayout = nullptr;
    auto *sidebar = settingsCard(sidebarLayout, tr("Sidebar"));
    m_defaultDashboardVisible = new QCheckBox(tr("Show Dashboard above Apps"));
    m_defaultDashboardVisible->setObjectName("settingsDefaultDashboardVisible");
    m_defaultDashboardVisible->setChecked(settings.defaultDashboardVisible);
    m_defaultDashboardVisible->setToolTip(tr("Hiding the built-in Dashboard keeps its widgets and layout."));
    sidebarLayout->addWidget(m_defaultDashboardVisible);
    sidebarLayout->addWidget(settingsLabel(tr("Your widgets and layout are kept when Dashboard is hidden."), "settingsDescription"));
    generalLayout->addWidget(sidebar);

#ifdef Q_OS_MAC
    QVBoxLayout *permissionsLayout = nullptr;
    auto *permissions = settingsCard(permissionsLayout, tr("macOS permissions"));
    m_desktopPermissions = new DesktopPermissionsWidget;
    // The permission rows reflow to the card width. A wide size hint from
    // the hidden General tab must not set the scroll area's minimum width.
    m_desktopPermissions->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Preferred);
    permissionsLayout->addWidget(m_desktopPermissions);
    generalLayout->addWidget(permissions);
#endif

    generalLayout->addStretch();

    QVBoxLayout *sourcesLayout = nullptr;
    auto *sourcesPage = settingsPage(sourcesLayout, tr("Packages & paths"),
        tr("Manage package catalogs and discovery defaults for this device."));
    QVBoxLayout *pathsLayout = nullptr;
    auto *paths = settingsCard(pathsLayout, tr("Discovery paths"));
    m_pathsForm = new QFormLayout;
    m_pathsForm->setFieldGrowthPolicy(QFormLayout::ExpandingFieldsGrow);
    m_pathsForm->setRowWrapPolicy(QFormLayout::WrapLongRows);
    m_pathsForm->setHorizontalSpacing(20);
    m_pathsForm->setVerticalSpacing(14);

    m_repoRootOverride = new QLineEdit(m_settings.repoRootOverride);
    auto *browseRepo = new QPushButton(tr("Browse…"));
    browseRepo->setAccessibleName(tr("Browse for the fallback repository"));
    connect(browseRepo, &QPushButton::clicked, this, &SettingsDialog::browseRepoRoot);
    m_repoRootField = new dockpipe::ui::FormField(*m_pathsForm, *m_repoRootOverride,
        tr("Repository fallback"), tr("Used when Dockpipe cannot discover a repository."),
        dockpipe::ui::FormField::Requirement::Optional, browseRepo);

    m_globalRootOverride = new QLineEdit(m_settings.globalRootOverride);
    auto *browseGlobal = new QPushButton(tr("Browse…"));
    browseGlobal->setAccessibleName(tr("Browse for the global data root"));
    connect(browseGlobal, &QPushButton::clicked, this, &SettingsDialog::browseGlobalRoot);
    m_globalRootField = new dockpipe::ui::FormField(*m_pathsForm, *m_globalRootOverride,
        tr("Global data root"), {}, dockpipe::ui::FormField::Requirement::Optional, browseGlobal);

    m_extraWorkflowRoots = new QPlainTextEdit(joinLines(m_settings.extraWorkflowRoots));
    m_extraWorkflowRoots->setPlaceholderText(tr("One workflow root per line"));
    m_extraWorkflowRoots->setTabChangesFocus(true);
    m_extraWorkflowRoots->setMaximumHeight(80);
    m_pathsForm->addRow(tr("Extra workflow roots"), m_extraWorkflowRoots);

    pathsLayout->addLayout(m_pathsForm);
    pathsLayout->addWidget(settingsLabel(
        tr("Environment variables take priority, followed by the opened repository, then these defaults."), "settingsDescription"));
    sourcesLayout->addWidget(paths);

    QVBoxLayout *catalogLayout = nullptr;
    auto *catalog = settingsCard(catalogLayout, tr("Package catalogs"));
    m_packageRemotes = new QPlainTextEdit(joinLines(m_settings.packageRemotes));
    m_packageRemotes->setPlaceholderText(tr("One HTTPS catalog URL per line; empty disables Marketplace"));
    m_packageRemotes->setTabChangesFocus(true);
    m_packageRemotes->setMaximumHeight(80);
    catalogLayout->addWidget(m_packageRemotes);
    catalogLayout->addWidget(settingsLabel(tr("One HTTPS catalog URL per line. Leave empty to disable Marketplace."), "settingsDescription"));
    m_remotePresets = new QHBoxLayout;
    auto *production = new QPushButton(tr("Use production"));
    auto *staging = new QPushButton(tr("Use staging"));
    m_remotePresets->addWidget(production);
    m_remotePresets->addWidget(staging);
    m_remotePresets->addStretch();
    connect(production, &QPushButton::clicked, this, [this]() {
        m_packageRemotes->setPlainText(QStringLiteral("https://packages.dockpipe.com"));
    });
    connect(staging, &QPushButton::clicked, this, [this]() {
        m_packageRemotes->setPlainText(QStringLiteral("https://packages.staging.dockpipe.com"));
    });
    catalogLayout->addLayout(m_remotePresets);
    sourcesLayout->addWidget(catalog);
    sourcesLayout->addStretch();

    QVBoxLayout *advancedLayout = nullptr;
    auto *advancedPage = settingsPage(advancedLayout, tr("Advanced"),
        tr("Experimental workspace modes. These features are optional and off by default."));
    QVBoxLayout *tilingLayout = nullptr;
    auto *tiling = settingsCard(tilingLayout, tr("Tiling workspace"));
    tiling->setObjectName("tilingSettingsGroup");
    m_tilingEnabled = new QCheckBox(tr("Enable tiling mode"));
    m_tilingEnabled->setObjectName("settingsTilingEnabled");
    m_tilingEnabled->setChecked(m_settings.tilingEnabled);
    tilingLayout->addWidget(m_tilingEnabled);
    tilingLayout->addWidget(settingsLabel(
        tr("Arrange panels in splits and tabs. Turning this off returns to Canvas and releases desktop apps; saved layouts are kept."), "settingsDescription"));
    advancedLayout->addWidget(tiling);

    QVBoxLayout *cockpitLayout = nullptr;
    auto *cockpit = settingsCard(cockpitLayout, tr("Cockpit workspace"));
    cockpit->setObjectName("cockpitSettingsGroup");
    m_cockpitEnabled = new QCheckBox(tr("Enable Cockpit mode"));
    m_cockpitEnabled->setObjectName("settingsCockpitEnabled");
    m_cockpitEnabled->setChecked(m_settings.cockpit.enabled);
    cockpitLayout->addWidget(m_cockpitEnabled);
    cockpitLayout->addWidget(settingsLabel(
        tr("Explore rooms and the spatial web. Enabling downloads the Cockpit package. Turning this off stops flight, app capture, controller input and voice control."), "settingsDescription"));
    auto *options = new QWidget;
    options->setObjectName("cockpitSettingsOptions");
    auto *optionsLayout = new QVBoxLayout(options);
    optionsLayout->setContentsMargins(0, 4, 0, 4);
    optionsLayout->setSpacing(12);
    const auto option = [&](const QString &label, const QString &name, bool checked, const QString &hint) {
        auto *checkbox = new QCheckBox(label);
        checkbox->setObjectName(name);
        checkbox->setChecked(checked);
        checkbox->setToolTip(hint);
        optionsLayout->addWidget(checkbox);
        return checkbox;
    };
    m_appControl = option(tr("App previews and native control"), "settingsCockpitAppControl", m_settings.cockpit.appControl,
        tr("Allow local app previews and native control on supported X11 desktops. Entering a room can preview up to three uniquely matched assigned apps."));
    m_orbitalMotion = option(tr("Orbital motion"), "settingsCockpitOrbitalMotion", m_settings.cockpit.orbitalMotion,
        tr("Revolve planets around the sun while the orbital view is visible."));
    m_controller = option(tr("Enable controller"), "settingsCockpitController", m_settings.cockpit.controller,
        tr("Use an SDL-compatible controller while the cockpit is visible."));
    m_showShip = option(tr("Show spaceship"), "settingsCockpitShowShip", m_settings.cockpit.showShip,
        tr("Show the cockpit canopy and instrument deck."));
    m_hardwareAcceleration = option(tr("Hardware acceleration"), "settingsCockpitHardware", m_settings.cockpit.hardwareAcceleration,
        tr("Use the GPU when supported. Fall back to software rendering if unavailable."));
    auto *experimental = new QWidget;
    experimental->setObjectName("cockpitExperimentalSettingsGroup");
    auto *experimentalLayout = new QVBoxLayout(experimental);
    experimentalLayout->setContentsMargins(0, 4, 0, 0);
    experimentalLayout->setSpacing(6);
    m_voiceCommands = new QCheckBox(tr("Enable local voice commands"));
    m_voiceCommands->setObjectName("settingsCockpitVoice");
    m_voiceCommands->setChecked(m_settings.cockpit.voiceCommands);
    m_voiceCommands->setToolTip(tr("Experimental and off by default. Opt in to hold-to-talk; disabling this hides voice controls and stops any active microphone session."));
    experimentalLayout->addWidget(m_voiceCommands);
    experimentalLayout->addWidget(settingsLabel(
        tr("Hold to talk. Turning this off stops the microphone and hides voice controls."), "settingsDescription"));
    optionsLayout->addWidget(experimental);
    options->setEnabled(m_cockpitEnabled->isChecked());
    auto *packageStatus = new QLabel;
    packageStatus->setObjectName("cockpitPackageStatus");
    packageStatus->setWordWrap(true);
    auto *packageProgress = new QProgressBar;
    packageProgress->setRange(0, 0);
    packageProgress->setTextVisible(false);
    packageProgress->setAccessibleName(m_cockpitEnabled->text());
    packageProgress->hide();
    auto *retry = new QPushButton(tr("Retry download"));
    retry->setObjectName("cockpitPackageRetry");
    retry->hide();
    cockpitLayout->addWidget(packageStatus);
    cockpitLayout->addWidget(packageProgress);
    cockpitLayout->addWidget(retry);
    cockpitLayout->addWidget(options);
    advancedLayout->addWidget(cockpit);
    advancedLayout->addStretch();

    m_tabs = new QTabWidget;
    m_tabs->setObjectName(QStringLiteral("settingsTabs"));
    m_tabs->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Ignored);
    m_tabs->addTab(generalPage, tr("General"));
    m_tabs->addTab(sourcesPage, tr("Packages && paths"));
    m_remoteSecurity = new RemoteSecurityWidget;
    m_tabs->addTab(m_remoteSecurity, tr("Security"));
    m_tabs->addTab(advancedPage, tr("Advanced"));
    m_sectionPicker = new QComboBox;
    m_sectionPicker->setObjectName(QStringLiteral("settingsSectionPicker"));
    m_sectionPicker->setAccessibleName(tr("Settings section"));
    m_sectionPicker->addItems({tr("General"), tr("Packages & paths"), tr("Security"), tr("Advanced")});
    m_sectionPicker->setStyleSheet(QStringLiteral("QComboBox { min-height: %1px; }").arg(dockpipe::ui::touchTarget));
    m_sectionPicker->hide();
    connect(m_sectionPicker, &QComboBox::currentIndexChanged, m_tabs, &QTabWidget::setCurrentIndex);
    connect(m_tabs, &QTabWidget::currentChanged, this, [this](int index) {
        m_sectionPicker->setCurrentIndex(index);
        if (m_tabs->widget(index) == m_remoteSecurity)
            m_remoteSecurity->refresh();
    });
    outer->addWidget(m_sectionPicker);
    outer->addWidget(m_tabs, 1);

    auto *buttons = new QDialogButtonBox(QDialogButtonBox::Ok | QDialogButtonBox::Cancel);
    buttons->button(QDialogButtonBox::Ok)->setText(tr("Save"));
    connect(buttons, &QDialogButtonBox::accepted, this, &QDialog::accept);
    connect(buttons, &QDialogButtonBox::rejected, this, &QDialog::reject);
    outer->addWidget(buttons);
    const auto available = parent ? parent->size() : screen()->availableGeometry().size();
    resize(QSize(800, 700).boundedTo(available));
    auto &packages = WorkspacePackageManager::instance();
    const auto finishInstall = [this, options, buttons, packageProgress](bool enabled) {
        m_installPending = false;
        const QSignalBlocker blocker(m_cockpitEnabled);
        m_cockpitEnabled->setChecked(enabled);
        m_cockpitEnabled->setEnabled(true);
        options->setEnabled(enabled);
        buttons->button(QDialogButtonBox::Ok)->setEnabled(true);
        packageProgress->hide();
    };
    connect(&packages, &WorkspacePackageManager::prepared, this, [this, finishInstall, packageStatus, retry]() {
        if (!m_installPending)
            return;
        finishInstall(true);
        packageStatus->setText(tr("Cockpit is installed and ready."));
        retry->hide();
    });
    connect(&packages, &WorkspacePackageManager::failed, this, [this, finishInstall, packageStatus, retry](const QString &message) {
        if (!m_installPending)
            return;
        finishInstall(false);
        packageStatus->setText(message);
        retry->show();
    });
    connect(&packages, &WorkspacePackageManager::progress, this, [this, packageStatus](const QString &message) {
        if (m_installPending)
            packageStatus->setText(message);
    });
    connect(m_cockpitEnabled, &QCheckBox::toggled, this,
        [this, options, buttons, packageProgress, packageStatus, retry](bool enabled) {
            options->setEnabled(false);
            retry->hide();
            if (!enabled) {
                packageStatus->clear();
                return;
            }
            m_installPending = true;
            m_cockpitEnabled->setEnabled(false);
            buttons->button(QDialogButtonBox::Ok)->setEnabled(false);
            packageProgress->show();
            auto requested = updatedSettings();
            WorkspacePackageManager::instance().prepare(requested);
        });
    connect(retry, &QPushButton::clicked, this, [this]() { m_cockpitEnabled->setChecked(true); });
    connect(this, &QDialog::finished, this, [this]() {
        if (m_installPending) {
            m_installPending = false;
            WorkspacePackageManager::instance().cancel();
        }
    });
}

void SettingsDialog::resizeEvent(QResizeEvent *event)
{
    QDialog::resizeEvent(event);
    const bool compact = event->size().width() < dockpipe::ui::compactWidth;
    if (event->oldSize().isValid() && compact == (event->oldSize().width() < dockpipe::ui::compactWidth))
        return;

    const int margin = compact ? 8 : 20;
    const int top = property("launcherChrome").toBool() ? layout()->contentsMargins().top() : margin;
    layout()->setContentsMargins(margin, top, margin, compact ? 8 : 16);
    layout()->setSpacing(compact ? 8 : 16);
    m_sectionPicker->setVisible(compact);
    m_tabs->tabBar()->setVisible(!compact);
    m_themeForm->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::DontWrapRows);
    m_pathsForm->setRowWrapPolicy(compact ? QFormLayout::WrapAllRows : QFormLayout::WrapLongRows);
    m_repoRootField->setCompact(compact);
    m_globalRootField->setCompact(compact);
    m_remotePresets->setDirection(compact ? QBoxLayout::TopToBottom : QBoxLayout::LeftToRight);
#ifdef Q_OS_MAC
    m_desktopPermissions->setCompactLayout(compact);
#endif

    for (auto *page : findChildren<QWidget *>(QStringLiteral("settingsPage")))
        page->layout()->setContentsMargins(compact ? 8 : 22, compact ? 8 : 22, compact ? 8 : 22, compact ? 8 : 22);
    for (auto *card : findChildren<QFrame *>()) {
        if (card->property("settingsCard").toBool())
            card->layout()->setContentsMargins(compact ? 12 : 18, compact ? 10 : 16, compact ? 12 : 18, compact ? 10 : 16);
    }

    const int minimum = compact ? dockpipe::ui::touchTarget : 0;
    for (auto *button : findChildren<QPushButton *>()) {
        if (!m_remoteSecurity->isAncestorOf(button))
            button->setMinimumHeight(minimum);
    }
    for (auto *check : findChildren<QCheckBox *>()) {
        if (!m_remoteSecurity->isAncestorOf(check))
            check->setMinimumHeight(minimum);
    }
    const auto fieldStyle = compact
        ? QStringLiteral("QComboBox, QLineEdit { min-height: %1px; }").arg(dockpipe::ui::touchTarget)
        : QString();
    for (auto *field : {m_themeMode, m_language})
        field->setStyleSheet(fieldStyle);
}

void SettingsDialog::showSecurityPage()
{
    m_tabs->setCurrentWidget(m_remoteSecurity);
}

SettingsDialog::~SettingsDialog()
{
    if (m_themePreviewed)
        resetDockpipeLauncherThemePreview(*qApp);
    if (m_installPending)
        WorkspacePackageManager::instance().cancel();
}

void SettingsDialog::accept()
{
    const auto mode = static_cast<LauncherThemeMode>(m_themeMode->currentData().toInt());
    if (!LauncherTranslations::saveAppearance(mode, m_language->currentData().toString())) {
        QMessageBox::warning(this, tr("Could not save appearance"), tr("The appearance preferences could not be saved. Check that your application settings are writable, then try again."));
        return;
    }
    m_themePreviewed = false;
    resetDockpipeLauncherThemePreview(*qApp);
    QDialog::accept();
}

void SettingsDialog::reject()
{
    if (m_themePreviewed) {
        m_themePreviewed = false;
        resetDockpipeLauncherThemePreview(*qApp);
    }
    QDialog::reject();
}

LauncherSettings SettingsDialog::updatedSettings() const
{
    LauncherSettings out = m_settings;
    out.tilingEnabled = m_tilingEnabled->isChecked();
    out.defaultDashboardVisible = m_defaultDashboardVisible->isChecked();
    out.repoRootOverride = m_repoRootOverride->text().trimmed();
    out.globalRootOverride = m_globalRootOverride->text().trimmed();
    out.extraWorkflowRoots = splitLines(m_extraWorkflowRoots->toPlainText());
    out.packageRemotes = splitLines(m_packageRemotes->toPlainText());
    out.cockpit = {m_cockpitEnabled->isChecked() && !m_installPending, m_appControl->isChecked(), m_orbitalMotion->isChecked(),
        m_controller->isChecked(), m_showShip->isChecked(), m_voiceCommands->isChecked(),
        m_hardwareAcceleration->isChecked()};
    return out;
}

void SettingsDialog::browseRepoRoot()
{
    const QString dir = QFileDialog::getExistingDirectory(this, tr("Choose repo root"), m_repoRootOverride->text());
    if (!dir.isEmpty())
        m_repoRootOverride->setText(dir);
}

void SettingsDialog::browseGlobalRoot()
{
    const QString dir = QFileDialog::getExistingDirectory(this, tr("Choose global root"), m_globalRootOverride->text());
    if (!dir.isEmpty())
        m_globalRootOverride->setText(dir);
}

QStringList SettingsDialog::splitLines(const QString &text)
{
    QStringList out;
    for (const QString &line : text.split(QLatin1Char('\n'))) {
        const QString trimmed = line.trimmed();
        if (!trimmed.isEmpty())
            out.append(trimmed);
    }
    return out;
}

QString SettingsDialog::joinLines(const QStringList &values)
{
    return values.join(QLatin1Char('\n'));
}
