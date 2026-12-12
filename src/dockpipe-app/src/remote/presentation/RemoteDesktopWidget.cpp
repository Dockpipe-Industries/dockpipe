#include "RemoteDesktopWidget.h"

#include "DockpipeChoices.h"
#include "MachineSelectionComboBox.h"
#include "PackageDisplayWidget.h"
#include "RemoteAccessMonitor.h"
#include "RemoteDesktopRecoveryDialog.h"
#include "RemoteDesktopSettingsDialog.h"
#include "ResponsiveWidth.h"

#include <QComboBox>
#include <QCheckBox>
#include <QDir>
#include <QDialog>
#include <QFileInfo>
#include <QGridLayout>
#include <QHideEvent>
#include <QHBoxLayout>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QMenu>
#include <QMessageBox>
#include <QPushButton>
#include <QRegularExpression>
#include <QResizeEvent>
#include <QShowEvent>
#include <QSettings>
#include <QSignalBlocker>
#include <QStandardItemModel>
#include <algorithm>
#include <QTimer>
#include <QUuid>
#include <QVBoxLayout>

namespace {
bool digest(const QJsonValue &value)
{
    static const QRegularExpression expression(QStringLiteral("^[0-9a-f]{64}$"));
    return value.isString() && expression.match(value.toString()).hasMatch();
}

bool validCodecId(const QString &id)
{
    static const QRegularExpression expression(QStringLiteral("\\A[a-z][a-z0-9-]{0,31}\\z"));
    return id != QStringLiteral("auto") && expression.match(id).hasMatch();
}

QString codecTipPreference(const QString &id)
{
    return QStringLiteral("remote/desktopHiddenCodecTips/") + id;
}

QJsonObject validatedCodecOptions(const QJsonObject &report)
{
    const auto codecs = report.value("available").toArray();
    if (report.value("schema") != QJsonValue("dockpipe.desktop.codecs/v1")
        || !report.value("available").isArray() || codecs.size() > 16)
        return {};

    QStringList ids;
    for (const auto &entry : codecs) {
        const auto option = entry.toObject();
        const auto id = option.value("id").toString();
        const auto title = option.value("title").toString();
        if (!validCodecId(id) || title.trimmed().isEmpty() || title.size() > 64 || ids.contains(id))
            return {};
        ids.append(id);
    }

    QJsonObject result{{"available", codecs}};
    if (report.value("native_codec_settings") == QJsonValue(true))
        result.insert("native_codec_settings", true);
    const auto recommendation = report.value("recommended_install").toObject();
    const auto id = recommendation.value("id").toString();
    const auto title = recommendation.value("title").toString();
    const auto reason = recommendation.value("reason").toString();
    if (validCodecId(id) && !ids.contains(id) && !title.trimmed().isEmpty() && title.size() <= 64
        && !reason.trimmed().isEmpty() && reason.size() <= 240)
        result.insert("recommended_install", recommendation);
    return result;
}

bool validCatalog(const QJsonObject &catalog)
{
    const auto target = catalog.value("target").toObject();
    const auto provider = catalog.value("provider").toObject();
    static const QRegularExpression node(QStringLiteral("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$"));
    return catalog.value("schema") == QJsonValue("dockpipe.remote.desktop/v1")
        && node.match(target.value("node").toString()).hasMatch()
        && digest(target.value("fingerprint")) && digest(target.value("generation"))
        && digest(catalog.value("epoch")) && digest(provider.value("artifact"))
        && !provider.value("id").toString().isEmpty() && provider.value("id").toString().size() <= 128
        && !provider.value("version").toString().isEmpty() && provider.value("version").toString().size() <= 32
        && catalog.value("view").isBool() && catalog.value("input").isBool()
        && (!catalog.value("input").toBool() || catalog.value("view").toBool());
}

QJsonObject identityOf(const QJsonObject &catalog)
{
    const auto target = catalog.value("target").toObject();
    return {{"node", target.value("node")}, {"fingerprint", target.value("fingerprint")}};
}

QString displayPreferenceKey(const QJsonObject &catalog)
{
    return QStringLiteral("remote/physicalDesktop/%1").arg(identityOf(catalog).value("fingerprint").toString());
}

struct ProviderRestrictions {
    bool clipboardUnavailable = false;
    bool clipboardImagesUnavailable = false;
    bool clipboardFilesUnavailable = false;
    bool virtualDesktopUnavailable = false;
    bool showLocalCursor = false;
    QString dropPasteModifier;

    void apply(QJsonObject &capture, QJsonObject &presentation) const
    {
        if (clipboardUnavailable)
            capture.remove("clipboard_text");
        if (clipboardImagesUnavailable)
            capture.remove("clipboard_images");
        if (clipboardFilesUnavailable)
            capture.remove("clipboard_files");
        if (virtualDesktopUnavailable && capture.value("display_source") == QJsonValue("virtual"))
            capture.remove("display_source");
        if (showLocalCursor)
            presentation.insert("hide_cursor", false);
        if (!dropPasteModifier.isEmpty() && capture.value("clipboard_files").toBool())
            presentation.insert("drop_paste_modifier", dropPasteModifier);
    }
};

ProviderRestrictions restrictionsFor(const QJsonObject &catalog)
{
    const auto artifact = catalog.value("provider").toObject().value("artifact");
    if (!digest(artifact))
        return {};

    // Preview capabilities are local and bound to the exact sender image.
    QSettings preferences;
    preferences.beginGroup(QStringLiteral("remote/desktopProviderRestrictions/") + artifact.toString());
    const bool clipboardUnavailable = preferences.value(QStringLiteral("clipboardUnavailable")).toBool();
    const bool richUnavailable = clipboardUnavailable
        || preferences.value(QStringLiteral("richClipboardUnavailable")).toBool();
    const auto pasteModifier = preferences.value(QStringLiteral("dropPasteModifier")).toString();
    return {
        clipboardUnavailable,
        richUnavailable || preferences.value(QStringLiteral("clipboardImagesUnavailable")).toBool(),
        richUnavailable || preferences.value(QStringLiteral("clipboardFilesUnavailable")).toBool(),
        preferences.value(QStringLiteral("virtualDesktopUnavailable")).toBool(),
        preferences.value(QStringLiteral("showLocalCursor")).toBool(),
        pasteModifier == "control" || pasteModifier == "command" ? pasteModifier : QString{}
    };
}
}

RemoteDesktopWidget::RemoteDesktopWidget(QWidget *parent)
    : QWidget(parent), m_command(this)
{
    setObjectName(QStringLiteral("remoteDesktopPage"));
    const QSettings preferences;
    QString quality = preferences.value(QStringLiteral("remote/desktopQuality"), QStringLiteral("high")).toString();
    if (quality != "low" && quality != "balanced" && quality != "high" && quality != "ultra")
        quality = QStringLiteral("high");
    int frameRate = preferences.value(QStringLiteral("remote/desktopFrameRate"), 30).toInt();
    if (frameRate != 10 && frameRate != 15 && frameRate != 24 && frameRate != 30 && frameRate != 60)
        frameRate = 30;
    const QString scale = preferences.value(QStringLiteral("remote/desktopScale"), QStringLiteral("fit")).toString();
    m_captureOptions = {{"quality", quality}, {"frame_rate", frameRate}};
    if (preferences.value(QStringLiteral("remote/desktopShareClipboard"), true).toBool())
        m_captureOptions.insert("clipboard_text", true);
    if (preferences.value(QStringLiteral("remote/desktopShareImages"), false).toBool())
        m_captureOptions.insert("clipboard_images", true);
    if (preferences.value(QStringLiteral("remote/desktopShareFiles"), false).toBool())
        m_captureOptions.insert("clipboard_files", true);
    if (preferences.value(QStringLiteral("remote/desktopDisplaySource")).toString() == "virtual")
        m_captureOptions.insert("display_source", "virtual");
    m_presentationOptions = {{"scale", scale == "actual" ? "actual" : "fit"},
        {"hide_cursor", preferences.value(QStringLiteral("remote/desktopHideCursor"), true).toBool()}};
    if (preferences.value(QStringLiteral("remote/desktopSwapControlCommand"), false).toBool())
        m_presentationOptions.insert("swap_control_command", true);
    m_decoderMode = preferences.value(QStringLiteral("remote/desktopDecoder"), QStringLiteral("software")).toString();
    if (m_decoderMode != "auto" && m_decoderMode != "hardware" && m_decoderMode != "software")
        m_decoderMode = QStringLiteral("software");
    auto *layout = new QVBoxLayout(this);
    layout->setSizeConstraint(QLayout::SetNoConstraint);
    setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Expanding);
    layout->setContentsMargins(24, 20, 24, 20);
    auto *title = new QLabel(tr("Remote Desktop"));
    title->setObjectName(QStringLiteral("pageTitle"));
    layout->addWidget(title);
    m_connectionControls = new QGridLayout;
    m_machine = new dockpipe::ui::MachineSelectionComboBox(tr("Machine"));
    m_machine->setObjectName(QStringLiteral("desktopMachine"));
    m_machine->setMaximumWidth(320);
    m_machine->setPlaceholderText(tr("Choose a paired computer"));
    dockpipe::ui::refreshMachineSelectionLabel(*m_machine);
    m_mode = new QComboBox;
    m_mode->setObjectName(QStringLiteral("desktopMode"));
    m_mode->addItem(tr("View"), QStringLiteral("view"));
    m_mode->addItem(tr("Control"), QStringLiteral("control"));
    m_mode->addItem(tr("Request administrator control"), QStringLiteral("administrator"));
    m_mode->setToolTip(tr("View or control an existing desktop through its authorized native provider."));
    m_connect = new QPushButton(tr("Connect"));
    m_connect->setObjectName(QStringLiteral("desktopConnect"));
    m_disconnect = new QPushButton(tr("Disconnect"));
    m_disconnect->setObjectName(QStringLiteral("desktopDisconnect"));
    m_refresh = new QPushButton(tr("Refresh"));
    m_refresh->setObjectName(QStringLiteral("desktopRefresh"));
    m_unlock = new QPushButton(tr("Unlock remote access"));
    m_unlock->setObjectName(QStringLiteral("desktopUnlock"));
    m_packages = new QPushButton(tr("Set up provider…"));
    m_packages->setObjectName(QStringLiteral("desktopSetup"));
    m_connectionControls->addWidget(m_machine, 0, 0);
    m_connectionControls->addWidget(m_mode, 0, 1);
    m_connectionControls->addWidget(m_connect, 0, 2);
    m_connectionControls->addWidget(m_disconnect, 0, 2);
    m_keepConnected = new QCheckBox(tr("Keep connected across tabs"));
    m_keepConnected->setObjectName(QStringLiteral("desktopKeepConnected"));
    m_keepConnected->setChecked(QSettings().value(QStringLiteral("remote/keepDesktopConnectedAcrossTabs"), false).toBool());
    m_settings = new QPushButton(tr("Settings…"));
    m_settings->setObjectName(QStringLiteral("desktopSettings"));
    m_fullscreen = new QPushButton(tr("Fullscreen"));
    m_fullscreen->setObjectName(QStringLiteral("desktopFullscreen"));
    m_connectionControls->addWidget(m_refresh, 0, 4);
    m_connectionControls->addWidget(m_unlock, 0, 5);
    m_connectionControls->setColumnStretch(3, 1);
    m_retained = RemoteDesktopRecoveryDialog::createButton(this);
    layout->addLayout(m_connectionControls);
    auto *preferenceRow = new QWidget;
    preferenceRow->setObjectName(QStringLiteral("desktopCompactControls"));
    m_preferenceControls = new QGridLayout(preferenceRow);
    m_preferenceControls->setContentsMargins(0, 0, 0, 0);
    m_preferenceControls->addWidget(m_keepConnected, 0, 0);
    m_preferenceControls->addWidget(m_settings, 0, 2);
    m_preferenceControls->addWidget(m_fullscreen, 0, 3);
    m_preferenceControls->setColumnStretch(1, 1);
    layout->addWidget(preferenceRow);
    m_providerControls = new QGridLayout;
    m_providerControls->addWidget(m_packages, 0, 0);
    m_providerControls->addWidget(m_retained, 0, 1);
    m_providerControls->setColumnStretch(2, 1);
    layout->addLayout(m_providerControls);
    setTabOrder(m_unlock, m_keepConnected);
    setTabOrder(m_fullscreen, m_packages);
    setTabOrder(m_packages, m_retained);
    m_status = new QLabel(tr("Choose a paired computer and refresh its desktop readiness."));
    m_status->setObjectName(QStringLiteral("desktopStatus"));
    m_status->setTextFormat(Qt::PlainText);
    m_status->setWordWrap(true);
    m_status->setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Maximum);
    layout->addWidget(m_status);
    m_preferencesNotice = new QLabel;
    m_preferencesNotice->setObjectName(QStringLiteral("desktopPreferencesNotice"));
    m_preferencesNotice->setTextFormat(Qt::PlainText);
    m_preferencesNotice->setWordWrap(true);
    m_preferencesNotice->hide();
    layout->addWidget(m_preferencesNotice);
    m_decoderStatus = new QLabel;
    m_decoderStatus->setObjectName(QStringLiteral("desktopDecoderStatus"));
    m_decoderStatus->setTextFormat(Qt::PlainText);
    m_decoderStatus->setSizePolicy(QSizePolicy::Preferred, QSizePolicy::Maximum);
    m_decoderStatus->setWordWrap(true);
    m_decoderStatus->hide();
    layout->addWidget(m_decoderStatus);
    m_display = new PackageDisplayWidget;
    m_display->setObjectName(QStringLiteral("remoteDesktopDisplay"));
    m_display->setCloseOnHide(true);
    m_display->setKeepSessionOnHide(m_keepConnected->isChecked());
    m_display->setSizePolicy(QSizePolicy::Ignored, QSizePolicy::Expanding);
    layout->addWidget(m_display, 1);
    m_timer = new QTimer(this);
    m_timer->setInterval(15000);
    m_decoderTimer = new QTimer(this);
    m_decoderTimer->setInterval(500);
    connect(m_decoderTimer, &QTimer::timeout, this, &RemoteDesktopWidget::refreshDecoderStatus);
    connect(m_keepConnected, &QCheckBox::toggled, this, [this](bool checked) {
        QSettings().setValue(QStringLiteral("remote/keepDesktopConnectedAcrossTabs"), checked);
        m_display->setKeepSessionOnHide(checked || !m_fullscreenWindow.isNull());
        if (!checked && !isVisible())
            disconnectDesktop();
    });
    connect(m_timer, &QTimer::timeout, this, &RemoteDesktopWidget::refresh);
    connect(m_settings, &QPushButton::clicked, this, &RemoteDesktopWidget::showDesktopSettings);
    connect(m_fullscreen, &QPushButton::clicked, this, &RemoteDesktopWidget::enterFullscreen);
    connect(&m_command, &RemoteCommand::busyChanged, this, [this](bool busy) {
        updateActions();
        if (!busy && !m_busy && isVisible())
            QTimer::singleShot(0, this, &RemoteDesktopWidget::refresh);
    });
    connect(m_machine, &QComboBox::currentIndexChanged, this, [this] {
        m_automaticMode = true;
        applySelection();
    });
    connect(m_mode, &QComboBox::activated, this, [this] { m_automaticMode = false; });
    connect(m_mode, &QComboBox::currentIndexChanged, this, &RemoteDesktopWidget::updateActions);
    connect(m_refresh, &QPushButton::clicked, this, &RemoteDesktopWidget::refresh);
    connect(m_connect, &QPushButton::clicked, this, [this] { connectDesktop(selectedIdentity(), m_mode->currentData().toString()); });
    connect(m_disconnect, &QPushButton::clicked, this, &RemoteDesktopWidget::disconnectDesktop);
    connect(m_packages, &QPushButton::clicked, this, &RemoteDesktopWidget::showProviderSetup);
    connect(m_unlock, &QPushButton::clicked, this, [this] { if (m_access) m_access->unlock(); });
    connect(m_display, &PackageDisplayWidget::displayFailed, this, [this](const QString &error) {
        if (m_closing)
            return;
        m_connected = false;
        updateCodecTip();
        const auto decoderFailure = m_display->surfaceMetadata(QByteArrayLiteral("decoderFailure"));
        const auto code = decoderFailure.value("code").toString();
        if (code == "hardware-unavailable" || code == "hardware-failed")
            m_status->setText(tr("Hardware decoding failed. Choose Automatic or Software and reconnect."));
        else
            m_status->setText(error.left(4096));
        updateActions();
        if (m_display->surfaceMetadata(QByteArrayLiteral("codecManagement")).value("available") != QJsonValue(true)) {
            QTimer::singleShot(0, this, [this] {
                if (!m_connected && !m_closing) {
                    m_display->clearDisplay();
                    updateActions();
                }
            });
        }
    });
    connect(m_display, &PackageDisplayWidget::displayCloseCompleted, this, [this](const QJsonObject &result) {
        if (!m_closing)
            return;
        const auto reference = result.value("reference").toObject();
        const bool closed = result.size() == 3 && result.value("schema") == QJsonValue("dockpipe.desktop.close/v1")
            && result.value("outcome") == QJsonValue("closed") && reference.size() == 4
            && reference.value("schema") == QJsonValue("dockpipe.remote.desktop/v1") && digest(reference.value("id"))
            && reference.value("target") == m_displayCatalog.value("target")
            && reference.value("epoch") == m_displayCatalog.value("epoch");
        m_closing = false;
        m_displayCatalog = {};
        m_status->setText(closed ? tr("Disconnected. Remote cleanup was verified.")
                                : tr("Disconnected locally. The native provider reports any unconfirmed remote cleanup."));
        updateActions();
    });
    updateResponsiveLayout();
    updateActions();
}

RemoteDesktopWidget::~RemoteDesktopWidget()
{
    m_connected = false;
    m_closing = true;
    m_timer->stop();
    m_decoderTimer->stop();
    disconnect(&m_command, nullptr, this, nullptr);
    cancelRefresh();
    disconnect(m_display, nullptr, this, nullptr);
    exitFullscreen();
}

void RemoteDesktopWidget::setCompactPresentation(bool enabled)
{
    if (m_compactPresentation == enabled)
        return;
    m_compactPresentation = enabled;
    updateResponsiveLayout();
    updateActions();
}

void RemoteDesktopWidget::resizeEvent(QResizeEvent *event)
{
    QWidget::resizeEvent(event);
    updateResponsiveLayout();
}

void RemoteDesktopWidget::updateResponsiveLayout()
{
    const auto widthClass = dockpipe::ui::widthClass(width());
    const bool narrow = widthClass != dockpipe::ui::WidthClass::Expanded;
    const bool touch = widthClass == dockpipe::ui::WidthClass::Compact;
    const bool condensed = m_compactPresentation || narrow;
    m_keepConnected->setText(condensed ? tr("Keep connected") : tr("Keep connected across tabs"));
    m_keepConnected->setToolTip(tr("Keep connected across tabs"));
    m_keepConnected->setAccessibleName(m_keepConnected->toolTip());
    m_mode->setMinimumContentsLength(condensed ? 10 : 0);
    m_mode->setSizeAdjustPolicy(condensed ? QComboBox::AdjustToMinimumContentsLengthWithIcon
                                         : QComboBox::AdjustToContentsOnFirstShow);
    m_machine->setMaximumWidth(narrow ? QWIDGETSIZE_MAX : (m_compactPresentation ? 180 : 320));
    findChild<QLabel *>(QStringLiteral("pageTitle"))->setVisible(!m_compactPresentation && !touch);
    const int margin = m_compactPresentation ? 8 : (narrow ? 12 : 24);
    const int verticalMargin = condensed ? 8 : 20;
    layout()->setContentsMargins(margin, verticalMargin, margin, verticalMargin);

    const QString touchStyle = touch
        ? QStringLiteral("min-height: %1px; padding-top: 0; padding-bottom: 0;").arg(dockpipe::ui::touchTarget)
        : QString();
    const auto updateTouchStyle = [&touchStyle](QWidget *widget) {
        if (widget->styleSheet() != touchStyle)
            widget->setStyleSheet(touchStyle);
    };
    for (auto *button : {m_connect, m_disconnect, m_refresh, m_unlock, m_settings, m_fullscreen, m_packages, m_retained})
        updateTouchStyle(button);
    updateTouchStyle(m_mode);
    m_keepConnected->setMinimumHeight(touch ? dockpipe::ui::touchTarget : 0);

    if (m_narrowLayout == narrow)
        return;

    m_narrowLayout = narrow;
    for (auto *field : {m_machine, m_mode})
        m_connectionControls->removeWidget(field);
    for (auto *button : {m_connect, m_disconnect, m_refresh, m_unlock})
        m_connectionControls->removeWidget(button);
    m_connectionControls->setColumnStretch(0, narrow ? 1 : 0);
    m_connectionControls->setColumnStretch(1, narrow ? 1 : 0);
    m_connectionControls->setColumnStretch(3, narrow ? 0 : 1);
    m_connectionControls->addWidget(m_machine, 0, 0);
    m_connectionControls->addWidget(m_mode, 0, 1);
    m_connectionControls->addWidget(m_connect, narrow ? 1 : 0, narrow ? 0 : 2);
    m_connectionControls->addWidget(m_disconnect, narrow ? 1 : 0, narrow ? 0 : 2);
    m_connectionControls->addWidget(m_refresh, narrow ? 1 : 0, narrow ? 1 : 4);
    if (narrow)
        m_connectionControls->addWidget(m_unlock, 2, 0, 1, 2, Qt::AlignLeft);
    else
        m_connectionControls->addWidget(m_unlock, 0, 5);

    m_preferenceControls->removeWidget(m_keepConnected);
    m_preferenceControls->removeWidget(m_fullscreen);
    m_preferenceControls->removeWidget(m_settings);
    if (narrow) {
        m_preferenceControls->addWidget(m_settings, 0, 0);
        m_preferenceControls->addWidget(m_fullscreen, 0, 1, Qt::AlignLeft);
        m_preferenceControls->addWidget(m_keepConnected, 1, 0, 1, 2);
    } else {
        m_preferenceControls->addWidget(m_keepConnected, 0, 0);
        m_preferenceControls->addWidget(m_settings, 0, 2);
        m_preferenceControls->addWidget(m_fullscreen, 0, 3);
    }

    m_providerControls->removeWidget(m_retained);
    m_providerControls->addWidget(m_retained, narrow ? 1 : 0, narrow ? 0 : 1, Qt::AlignLeft);
    const bool showSelection = !narrow || (!hasOpenDisplay() && !m_closing);
    m_machine->setVisible(showSelection);
    m_mode->setVisible(showSelection);
}

void RemoteDesktopWidget::showDesktopSettings()
{
    if (findChild<RemoteDesktopSettingsDialog *>(QString(), Qt::FindDirectChildrenOnly))
        return;

    const auto catalog = m_connected ? m_displayCatalog : selectedCatalog();
    const auto sameTarget = [this, target = catalog.value("target"), provider = catalog.value("provider"),
                             connected = m_connected] {
        if (connected != m_connected)
            return false;

        const auto current = m_connected ? m_displayCatalog : selectedCatalog();
        return current.value("target") == target && current.value("provider") == provider;
    };
    const auto displays = catalog.value("displays").toArray();
    const auto restrictions = restrictionsFor(catalog);
    QSettings preferences;
    const auto physicalDisplayKey = displayPreferenceKey(catalog);
    const auto previousDisplay = preferences.value(physicalDisplayKey).toString();
    auto *dialog = new RemoteDesktopSettingsDialog(m_captureOptions, m_presentationOptions, m_decoderMode, this);
    dialog->setProviderRestrictions(restrictions.clipboardUnavailable, restrictions.virtualDesktopUnavailable,
        restrictions.showLocalCursor, restrictions.clipboardImagesUnavailable, restrictions.clipboardFilesUnavailable);
    dialog->setPhysicalDisplays(displays, previousDisplay);
    const auto codecs = codecOptionsFor(catalog);
    const auto recommendation = codecs.value("recommended_install").toObject();
    const auto recommendedId = recommendation.value("id").toString();
    const auto codecPreference = QStringLiteral("remote/desktopCodec");
    const auto previousCodec = preferences.value(codecPreference, QStringLiteral("auto")).toString();
    const bool installable = (m_connected && recommendation.value("native_install") == QJsonValue(true))
        || !codecInstallWorkflow(catalog, recommendedId).isEmpty();
    dialog->setCodecOptions(codecs.value("available").toArray(), previousCodec,
        installable ? recommendation.value("title").toString() : QString(),
        !preferences.value(codecTipPreference(recommendedId)).toBool());
    connect(dialog, &RemoteDesktopSettingsDialog::installCodecRequested, this,
        [this, sameTarget, recommendedId] {
            if (sameTarget())
                installRecommendedCodec(recommendedId);
        });
    const bool nativeControls = (m_connected && codecs.value("native_codec_settings") == QJsonValue(true))
        || (!m_connected && catalog.value("target") == m_displayCatalog.value("target")
            && m_display->surfaceMetadata(QByteArrayLiteral("codecManagement")).value("available") == QJsonValue(true));
    if (nativeControls && m_display->supportsOptionalCodecSettings()) {
        auto *controls = new QPushButton(tr("Optional codecs and licenses…"));
        dialog->addOptionalCodecSettingsControl(controls);
        connect(controls, &QPushButton::clicked, this, [this, dialog, controls, sameTarget] {
            if (sameTarget() && m_display->showOptionalCodecSettings()) {
                dialog->reject();
                return;
            }
            controls->setText(tr("Codec settings are unavailable"));
            controls->setEnabled(false);
        });
    }
    connect(dialog, &RemoteDesktopSettingsDialog::codecTipVisibilityChanged, this,
        [this, recommendedId](bool enabled) {
            QSettings().setValue(codecTipPreference(recommendedId), !enabled);
            updateCodecTip();
        });
    connect(dialog, &QDialog::accepted, this, [this, dialog, sameTarget, restrictions, displays,
                                                physicalDisplayKey, previousDisplay, codecPreference, previousCodec] {
        QSettings preferences;
        const bool codecChanged = dialog->codecSelection() != previousCodec;
        if (codecChanged) {
            preferences.setValue(codecPreference, dialog->codecSelection());
            updateCodecTip();
        }
        auto capture = dialog->captureOptions();
        auto presentation = dialog->presentationOptions();
        if (restrictions.clipboardUnavailable && m_captureOptions.contains("clipboard_text"))
            capture.insert("clipboard_text", m_captureOptions.value("clipboard_text"));
        if (restrictions.clipboardImagesUnavailable && m_captureOptions.contains("clipboard_images"))
            capture.insert("clipboard_images", m_captureOptions.value("clipboard_images"));
        if (restrictions.clipboardFilesUnavailable && m_captureOptions.contains("clipboard_files"))
            capture.insert("clipboard_files", m_captureOptions.value("clipboard_files"));
        bool physicalDisplayChanged = false;
        if (!displays.isEmpty()) {
            const auto physicalDisplay = capture.take("display_source").toString();
            physicalDisplayChanged = physicalDisplay != previousDisplay;
            if (physicalDisplay.isEmpty())
                preferences.remove(physicalDisplayKey);
            else
                preferences.setValue(physicalDisplayKey, physicalDisplay);
        }
        if ((!displays.isEmpty() || restrictions.virtualDesktopUnavailable) && m_captureOptions.contains("display_source"))
            capture.insert("display_source", m_captureOptions.value("display_source"));
        if (restrictions.showLocalCursor)
            presentation.insert("hide_cursor", m_presentationOptions.value("hide_cursor").toBool(true));
        const bool captureChanged = capture != m_captureOptions;
        const bool presentationChanged = presentation != m_presentationOptions;
        const bool decoderChanged = dialog->decoderMode() != m_decoderMode;
        m_captureOptions = capture;
        m_presentationOptions = presentation;
        m_decoderMode = dialog->decoderMode();
        preferences.setValue(QStringLiteral("remote/desktopQuality"), capture.value("quality").toString());
        preferences.setValue(QStringLiteral("remote/desktopFrameRate"), capture.value("frame_rate").toInt());
        preferences.setValue(QStringLiteral("remote/desktopShareClipboard"), capture.value("clipboard_text").toBool());
        preferences.setValue(QStringLiteral("remote/desktopShareImages"), capture.value("clipboard_images").toBool());
        preferences.setValue(QStringLiteral("remote/desktopShareFiles"), capture.value("clipboard_files").toBool());
        preferences.setValue(QStringLiteral("remote/desktopDisplaySource"),
            capture.value("display_source").toString(QStringLiteral("existing")));
        preferences.setValue(QStringLiteral("remote/desktopScale"), presentation.value("scale").toString());
        preferences.setValue(QStringLiteral("remote/desktopHideCursor"), presentation.value("hide_cursor").toBool());
        preferences.setValue(QStringLiteral("remote/desktopSwapControlCommand"), presentation.value("swap_control_command").toBool());
        preferences.setValue(QStringLiteral("remote/desktopDecoder"), m_decoderMode);

        restrictions.apply(capture, presentation);
        const bool presentationDeferred = m_connected && presentationChanged
            && (!sameTarget() || !m_display->updatePresentationOptions(presentation));
        if (m_connected && (captureChanged || decoderChanged || codecChanged || presentationDeferred || physicalDisplayChanged)) {
            m_preferencesNotice->setText(tr("Some settings will apply on the next connection."));
            m_preferencesNotice->show();
        }
    });
    dialog->openFor(m_settings);
}

void RemoteDesktopWidget::enterFullscreen()
{
    if (!m_connected || m_closing || m_fullscreenWindow || !m_display->hasPackageSurface())
        return;
    auto *dialog = new QDialog(this, Qt::Window);
    dialog->setObjectName(QStringLiteral("desktopFullscreenWindow"));
    dialog->setWindowTitle(tr("Remote Desktop"));
    auto *layout = new QVBoxLayout(dialog);
    layout->setContentsMargins(0, 0, 0, 0);
    auto *exit = new QPushButton(tr("Exit fullscreen"));
    exit->setObjectName(QStringLiteral("desktopExitFullscreen"));
    exit->setAutoDefault(false);
    layout->addWidget(exit, 0, Qt::AlignRight);
    m_fullscreenWindow = dialog;
    m_display->setKeepSessionOnHide(true);
    this->layout()->removeWidget(m_display);
    m_display->setParent(dialog);
    layout->addWidget(m_display, 1);
    connect(exit, &QPushButton::clicked, this, &RemoteDesktopWidget::exitFullscreen);
    connect(dialog, &QDialog::finished, this, [this, dialog] {
        if (m_fullscreenWindow == dialog)
            exitFullscreen();
    });
    dialog->showFullScreen();
    m_display->show();
}

void RemoteDesktopWidget::exitFullscreen()
{
    auto *dialog = m_fullscreenWindow.data();
    if (!dialog)
        return;
    m_fullscreenWindow = nullptr;
    disconnect(dialog, &QDialog::finished, this, nullptr);
    dialog->layout()->removeWidget(m_display);
    m_display->setParent(this);
    qobject_cast<QVBoxLayout *>(layout())->addWidget(m_display, 1);
    m_display->show();
    m_display->setKeepSessionOnHide(m_keepConnected->isChecked());
    dialog->close();
    dialog->deleteLater();
}

void RemoteDesktopWidget::refreshDecoderStatus()
{
    if (m_connected) {
        const auto report = validatedCodecOptions(m_display->surfaceMetadata(QByteArrayLiteral("codecOptions")));
        if (m_codecCatalog != m_displayCatalog || m_codecPackageRoot != m_displayPackageRoot || m_codecOptions != report) {
            m_codecCatalog = m_displayCatalog;
            m_codecPackageRoot = m_displayPackageRoot;
            m_codecOptions = report;
            updateCodecTip();
        }
    }
    const auto metadata = m_display->surfaceMetadata(QByteArrayLiteral("decoderStatus"));
    const auto backend = metadata.value("backend").toString();
    QString description;
    if (backend == "cuda") {
        description = tr("Hardware (CUDA/NVDEC)");
    } else if (backend == "vaapi") {
        description = tr("Hardware (VAAPI)");
    } else if (backend == "software") {
        const bool fallback = metadata.value("requested") == QJsonValue("auto")
            && !metadata.value("fallback_reason").toString().isEmpty();
        description = fallback ? tr("Software (automatic fallback)") : tr("Software");
    }
    m_decoderStatus->setVisible(m_connected && !description.isEmpty());
    if (!description.isEmpty())
        m_decoderStatus->setText(tr("Decoder: %1").arg(description));
}

QJsonObject RemoteDesktopWidget::codecOptionsFor(const QJsonObject &catalog) const
{
    const auto *provider = providerFor(catalog);
    if (!provider || provider->surface.nativeDisplay.packageRoot != m_codecPackageRoot
        || catalog.value("target") != m_codecCatalog.value("target")
        || catalog.value("provider") != m_codecCatalog.value("provider"))
        return {};
    return m_codecOptions;
}

QString RemoteDesktopWidget::codecInstallWorkflow(const QJsonObject &catalog, const QString &codecId) const
{
    const auto *provider = providerFor(catalog);
    if (!provider || !validCodecId(codecId))
        return {};

    const auto actionId = QStringLiteral("install-codec-") + codecId;
    for (const auto &action : provider->surface.actions) {
        if (action.id == actionId && action.scope == QStringLiteral("surface"))
            return action.workflowId;
    }
    return {};
}

void RemoteDesktopWidget::installRecommendedCodec(const QString &codecId)
{
    const auto catalog = m_connected ? m_displayCatalog : selectedCatalog();
    const auto recommendation = codecOptionsFor(catalog).value("recommended_install").toObject();
    if (codecId != recommendation.value("id").toString())
        return;

    if (m_connected && recommendation.value("native_install") == QJsonValue(true)
        && m_display->installOptionalCodec(codecId)) {
        refreshDecoderStatus();
        return;
    }

    const auto workflow = codecInstallWorkflow(catalog, codecId);
    if (!workflow.isEmpty())
        emit providerSetupRequested(workflow, providerFor(catalog)->surface.id, QStringLiteral("install-codec-") + codecId);
}

void RemoteDesktopWidget::dismissCodecTip(const QString &codecId)
{
    if (!validCodecId(codecId))
        return;
    QSettings().setValue(codecTipPreference(codecId), true);
    updateCodecTip();
}

void RemoteDesktopWidget::updateCodecTip()
{
    const auto recommendation = codecOptionsFor(m_displayCatalog).value("recommended_install").toObject();
    const auto id = recommendation.value("id").toString();
    const QSettings preferences;
    const bool installable = recommendation.value("native_install") == QJsonValue(true)
        || !codecInstallWorkflow(m_displayCatalog, id).isEmpty();
    if (m_connected && preferences.value(QStringLiteral("remote/desktopCodec"), QStringLiteral("auto")) == QStringLiteral("auto")
        && installable && !preferences.value(codecTipPreference(id)).toBool()) {
        emit codecTipChanged(id, recommendation.value("title").toString(), recommendation.value("reason").toString());
        return;
    }
    emit codecTipChanged({}, {}, {});
}

void RemoteDesktopWidget::setResolvers(const QVector<ResolverMeta> &resolvers)
{
    m_resolvers = resolvers;
    updateCodecTip();
    updateActions();
}

void RemoteDesktopWidget::setAccessMonitor(RemoteAccessMonitor *monitor)
{
    if (m_access)
        disconnect(m_access, nullptr, this, nullptr);
    m_access = monitor;
    if (monitor) {
        connect(monitor, &RemoteAccessMonitor::changed, this, [this] {
            if (!accessUnlocked()) {
                cancelRefresh();
                disconnectDesktop();
                m_status->setText(m_access->detail());
            }
            updateActions();
        });
        connect(monitor, &RemoteAccessMonitor::unlockFinished, this, [this](bool success) { if (success && isVisible()) refresh(); });
    }
    if (!accessUnlocked()) {
        cancelRefresh();
        disconnectDesktop();
    }
    updateActions();
}

bool RemoteDesktopWidget::accessUnlocked() const
{
    return m_access && m_access->state() == RemoteAccessMonitor::State::Unlocked;
}

void RemoteDesktopWidget::setPairedMachines(const QJsonArray &machines)
{
    const auto selected = selectedIdentity();
    const auto selectedGroup = m_machine->currentData(Qt::UserRole + 1).toString();
    m_paired = machines;
    const QSignalBlocker blocker(m_machine);
    m_machine->clear();
    int selectedIndex = -1;
    for (const auto &value : m_connectionGroups) {
        const auto group = value.toObject();
        const auto name = group.value("name").toString();
        const auto online = group.value("online").toArray();
        for (const auto &entry : online) {
            const auto member = entry.toObject();
            const auto node = member.value("node").toString();
            const QJsonObject identity{{"node", node}, {"fingerprint", member.value("fingerprint")}};
            const bool paired = std::any_of(machines.cbegin(), machines.cend(), [&identity](const auto &entry) {
                const auto machine = entry.toObject();
                return machine.value("status") == QJsonValue("paired")
                    && (!machine.contains("access") || machine.value("access").toObject().value("desktop_view").toBool())
                    && machine.value("node") == identity.value("node")
                    && machine.value("fingerprint") == identity.value("fingerprint");
            });
            if (!paired)
                continue;

            const auto label = online.size() == 1 ? name : tr("%1 · %2").arg(name, node);
            m_machine->addItem(label, identity);
            const int index = m_machine->count() - 1;
            m_machine->setItemData(index, name, Qt::UserRole + 1);
            if (identity == selected && name == selectedGroup)
                selectedIndex = index;
        }
    }
    for (const auto &value : machines) {
        const auto machine = value.toObject();
        if (machine.value("status") != QJsonValue("paired") || machine.value("node").toString().isEmpty()
            || (machine.contains("access") && !machine.value("access").toObject().value("desktop_view").toBool()))
            continue;
        const QJsonObject identity{{"node", machine.value("node")}, {"fingerprint", machine.value("fingerprint")}};
        m_machine->addItem(digest(machine.value("fingerprint")) ? machine.value("node").toString()
            : tr("%1 (pairing update required)").arg(machine.value("node").toString()), identity);
        if (selectedIndex < 0 && identity == selected)
            selectedIndex = m_machine->count() - 1;
    }
    m_machine->setCurrentIndex(selectedIndex);
    dockpipe::ui::refreshMachineSelectionLabel(*m_machine);
    if (m_connected && selectedIndex < 0)
        disconnectDesktop();
    applySelection();
}

void RemoteDesktopWidget::setConnectionGroups(const QJsonArray &groups)
{
    if (groups == m_connectionGroups)
        return;

    m_connectionGroups = groups;
    setPairedMachines(m_paired);
}

QJsonObject RemoteDesktopWidget::selectedIdentity() const
{
    return m_machine->currentData().toJsonObject();
}

QJsonObject RemoteDesktopWidget::selectedCatalog() const
{
    const auto selected = selectedIdentity();
    if (selected.isEmpty())
        return {};
    QJsonObject matched;
    for (const auto &value : m_catalogs) {
        const auto catalog = value.toObject();
        if (identityOf(catalog) == selected) {
            if (!matched.isEmpty())
                return {};
            matched = catalog;
        }
    }
    return matched;
}

const ResolverMeta *RemoteDesktopWidget::providerFor(const QJsonObject &catalog) const
{
    const auto provider = catalog.value("provider").toObject();
    const ResolverMeta *matched = nullptr;
    for (const auto &resolver : m_resolvers) {
        if (resolver.capability == "remote.desktop" && resolver.name == provider.value("id").toString()
            && resolver.version == provider.value("version").toString() && resolver.surface.nativeDisplay.interfaceVersion == 1
            && !resolver.surface.nativeDisplay.libraries.value(PackageDisplayWidget::platformName()).isEmpty()) {
            if (matched)
                return nullptr;
            matched = &resolver;
        }
    }
    return matched;
}

void RemoteDesktopWidget::applySelection()
{
    if (hasOpenDisplay() || m_closing) {
        updateActions();
        return;
    }

    const auto catalog = selectedCatalog();
    const bool control = catalog.value("input").toBool();
    const bool administrator = control && catalog.value("administrator_input").toBool();
    if (auto *model = qobject_cast<QStandardItemModel *>(m_mode->model())) {
        model->item(1)->setEnabled(control);
        model->item(2)->setEnabled(administrator);
    }
    if (m_automaticMode)
        m_mode->setCurrentIndex(catalog.isEmpty() || control ? 1 : 0);
    else if (!control && m_mode->currentData() == QVariant(QStringLiteral("control")))
        m_mode->setCurrentIndex(0);
    else if (!administrator && m_mode->currentData() == QVariant(QStringLiteral("administrator")))
        m_mode->setCurrentIndex(control ? 1 : 0);
    if (!m_busy && accessUnlocked()) {
        if (selectedIdentity().isEmpty())
            m_status->setText(m_machine->count() == 0 ? tr("No paired computers are available. Add a computer in Environments.") : tr("Choose a paired computer."));
        else if (!digest(selectedIdentity().value("fingerprint")))
            m_status->setText(tr("Pair this computer again to enable verified desktop access."));
        else if (catalog.isEmpty() || !catalog.value("view").toBool())
            m_status->setText(tr("This computer is offline or its native desktop provider is not ready. Enable desktop access on that computer, then refresh."));
        else if (!providerFor(catalog))
            m_status->setText(tr("Install a compatible native desktop provider for this viewer in Packages."));
        else
            m_status->setText(tr("Ready. Connect opens the selected computer and access mode."));
    }
    updateActions();
}

void RemoteDesktopWidget::updateActions()
{
    if ((!m_connected || m_closing) && m_fullscreenWindow)
        exitFullscreen();
    const auto catalog = selectedCatalog();
    const bool ready = !catalog.isEmpty() && catalog.value("view").toBool() && providerFor(catalog);
    const bool open = hasOpenDisplay();
    m_connect->setEnabled(accessUnlocked() && ready && !m_busy && !m_command.busy() && !open && !m_closing);
    m_disconnect->setEnabled(open && !m_closing);
    m_connect->setVisible(!open && !m_closing);
    m_disconnect->setVisible(open || m_closing);
    m_disconnect->setText(!m_connected && open && !m_closing ? tr("Close failed session") : tr("Disconnect"));
    m_status->setVisible(!m_connected);
    m_refresh->setEnabled(accessUnlocked() && !m_busy && !m_command.busy() && !m_closing);
    m_machine->setEnabled(!m_busy && !open && !m_closing);
    m_mode->setEnabled(ready && !m_busy && !open && !m_closing);
    m_machine->setVisible(!m_narrowLayout || (!open && !m_closing));
    m_mode->setVisible(!m_narrowLayout || (!open && !m_closing));
    m_unlock->setVisible(!accessUnlocked());
    m_unlock->setEnabled(m_access && !m_access->busy());
    m_packages->setEnabled(!m_busy && !m_connected && !m_closing);
    m_packages->setVisible(!m_connected && !m_closing && !m_compactPresentation);
    m_retained->setVisible(!m_connected && !m_closing && !m_compactPresentation);
    m_refresh->setVisible(!m_connected && !m_closing);
    m_settings->setEnabled(!m_closing);
    m_fullscreen->setEnabled(m_connected && !m_closing);
    m_fullscreen->setVisible(m_connected && !m_closing);
    if (m_connected && !m_closing && isVisible()) {
        m_decoderTimer->start();
    } else {
        m_decoderTimer->stop();
        m_decoderStatus->hide();
    }
}

void RemoteDesktopWidget::query(const QString &command, quint64 generation, std::function<void(const QJsonDocument &)> completion)
{
    m_command.run(m_cli, {"remote", command, "--auth", "never"}, [this, generation, completion](bool success, const QByteArray &data) {
        if (generation != m_generation || !isVisible())
            return;
        const auto failed = [this] {
            m_busy = false;
            m_catalogs = {};
            m_status->setText(tr("Desktop discovery failed. Check remote access and refresh."));
            updateActions();
        };
        if (!success || data.size() > 1024 * 1024) {
            failed();
            return;
        }
        QJsonParseError error;
        const auto document = QJsonDocument::fromJson(data, &error);
        if (error.error != QJsonParseError::NoError) {
            failed();
            return;
        }
        completion(document);
    }, 10000);
}

void RemoteDesktopWidget::refresh()
{
    refreshMetadata();
}

void RemoteDesktopWidget::refreshMetadata(const QJsonObject &identity, const QString &mode)
{
    if (!isVisible() || m_busy || m_closing || m_command.busy() || !accessUnlocked())
        return;
    QString error;
    m_cli = DockpipeChoices::operatorDockpipeBinary(&error);
    if (m_cli.isEmpty()) {
        m_status->setText(error);
        return;
    }
    m_busy = true;
    const auto generation = ++m_generation;
    updateActions();
    query("info", generation, [this, generation, identity, mode](const QJsonDocument &info) {
        m_stateDirectory = info.object().value("state_directory").toString();
        if (m_stateDirectory.isEmpty() || !QFileInfo(m_stateDirectory).isAbsolute()) {
            m_busy = false;
            m_status->setText(tr("The operator CLI does not provide a valid remote state directory. Update the CLI and refresh."));
            updateActions();
            return;
        }
        query("nodes", generation, [this, generation, identity, mode](const QJsonDocument &nodes) {
            if (!nodes.isArray() || nodes.array().size() > 64) {
                m_busy = false;
                m_status->setText(tr("Invalid paired computer catalog."));
                updateActions();
                return;
            }
            setPairedMachines(nodes.array());
            query("desktop-catalog", generation, [this, identity, mode](const QJsonDocument &result) {
                m_busy = false;
                m_catalogs = {};
                if (!result.isArray() || result.array().size() > 64) {
                    m_status->setText(tr("Invalid desktop readiness catalog."));
                    updateActions();
                    return;
                }
                for (const auto &value : result.array()) {
                    if (!value.isObject() || !validCatalog(value.toObject())) {
                        m_status->setText(tr("Invalid desktop readiness catalog."));
                        updateActions();
                        return;
                    }
                }
                m_catalogs = result.array();
                applySelection();
                if (!identity.isEmpty())
                    openDisplay(identity, mode);
            });
        });
    });
}

void RemoteDesktopWidget::connectDesktop(const QJsonObject &identity, const QString &mode)
{
    if (identity.isEmpty() || mode.isEmpty() || hasOpenDisplay() || m_closing)
        return;
    if (mode == QStringLiteral("administrator") &&
        QMessageBox::question(this, tr("Request administrator control?"),
            tr("The person at the Windows computer must approve administrator input for this session."),
            QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
        return;
    refreshMetadata(identity, mode);
}

void RemoteDesktopWidget::openDisplay(const QJsonObject &identity, const QString &mode)
{
    const auto catalog = selectedCatalog();
    const auto *provider = providerFor(catalog);
    const bool administrator = mode == QStringLiteral("administrator");
    const QString desktopMode = administrator ? QStringLiteral("control") : mode;
    if (!isVisible() || !accessUnlocked() || identity != selectedIdentity() || catalog.isEmpty() || !provider
        || !catalog.value("view").toBool() || (desktopMode != "view" && desktopMode != "control")
        || (desktopMode == "control" && !catalog.value("input").toBool())
        || (administrator && !catalog.value("administrator_input").toBool())) {
        m_status->setText(tr("The selected desktop identity or permission changed. Refresh and connect again."));
        updateActions();
        return;
    }
    PackageDisplayMeta display;
    display.id = QStringLiteral("remote-desktop");
    display.title = tr("Remote Desktop");
    display.nativePackage = provider->surface.nativeDisplay;
    display.leaseId = QUuid::createUuid().toString(QUuid::WithoutBraces);
    auto capture = m_captureOptions;
    auto presentation = m_presentationOptions;
    restrictionsFor(catalog).apply(capture, presentation);
    const auto displays = catalog.value("displays").toArray();
    if (!displays.isEmpty()) {
        capture.remove("display_source");
        const auto source = QSettings().value(displayPreferenceKey(catalog)).toString();
        bool found = source.isEmpty();
        for (const auto &value : displays) {
            if (!source.isEmpty() && value.toObject().value("source") == QJsonValue(source)) {
                capture.insert("display_source", source);
                found = true;
                break;
            }
        }
        if (!found) {
            m_status->setText(tr("The saved display is no longer available. Choose a display in Settings."));
            updateActions();
            return;
        }
    }
    if (desktopMode != "control" || administrator) {
        capture.remove("clipboard_text");
        capture.remove("clipboard_images");
        capture.remove("clipboard_files");
        presentation.remove("drop_paste_modifier");
    }
    display.options = {{"schema", "dockpipe.remote.desktop-display/v1"}, {"cli", m_cli}, {"state_directory", m_stateDirectory},
        {"catalog", catalog}, {"mode", desktopMode}, {"capture", capture}, {"display", presentation},
        {"decoder", m_decoderMode}};
    const auto codecs = codecOptionsFor(catalog);
    if (!codecs.isEmpty()) {
        auto preferred = QSettings().value(QStringLiteral("remote/desktopCodec"), QStringLiteral("auto")).toString();
        const auto available = codecs.value("available").toArray();
        const auto matches = [&preferred](const QJsonValue &entry) { return entry.toObject().value("id") == QJsonValue(preferred); };
        if (std::none_of(available.begin(), available.end(), matches))
            preferred = QStringLiteral("auto");
        display.options.insert("codec", preferred);
    }
    if (administrator)
        display.options.insert("schema", QStringLiteral("dockpipe.remote.desktop-administrator-display/v1"));
    m_preferencesNotice->hide();
    m_displayCatalog = catalog;
    m_displayPackageRoot = display.nativePackage.packageRoot;
    m_connected = true;
    m_status->setText(administrator
        ? tr("Opening the selected desktop with administrator control…")
        : tr("Opening the selected desktop…"));
    updateActions();
    m_display->setDisplay(display);
}

bool RemoteDesktopWidget::hasOpenDisplay() const
{
    return m_connected || m_display->hasPackageSurface();
}

void RemoteDesktopWidget::disconnectDesktop()
{
    if (!hasOpenDisplay() || m_closing)
        return;

    cancelRefresh();
    m_connected = false;
    m_closing = true;
    updateCodecTip();
    m_status->setText(tr("Closing the selected desktop…"));
    updateActions();
    m_display->requestClose();
}

void RemoteDesktopWidget::cancelRefresh()
{
    ++m_generation;
    m_busy = false;
    m_command.cancel();
}

void RemoteDesktopWidget::showEvent(QShowEvent *event)
{
    QWidget::showEvent(event);
    m_timer->start();
    if (m_connected)
        m_decoderTimer->start();
    refresh();
}

void RemoteDesktopWidget::hideEvent(QHideEvent *event)
{
    exitFullscreen();
    m_timer->stop();
    m_decoderTimer->stop();
    cancelRefresh();
    if (!m_keepConnected->isChecked())
        disconnectDesktop();
    QWidget::hideEvent(event);
}

void RemoteDesktopWidget::showProviderSetup()
{
    QMenu menu(this);
    for (const auto &resolver : m_resolvers) {
        if (resolver.capability != "remote.desktop")
            continue;
        for (const auto &action : resolver.surface.actions) {
            if (action.id != "setup" || action.scope != "surface" || action.workflowId.isEmpty())
                continue;
            auto *entry = menu.addAction(resolver.title.isEmpty() ? resolver.name : resolver.title);
            connect(entry, &QAction::triggered, this, [this, workflow = action.workflowId, surface = resolver.surface.id, id = action.id] {
                emit providerSetupRequested(workflow, surface, id);
            });
        }
    }
    if (menu.isEmpty()) {
        emit installProviderRequested();
        return;
    }
    menu.addSeparator();
    menu.addAction(tr("Install provider…"), this, &RemoteDesktopWidget::installProviderRequested);
    menu.exec(m_packages->mapToGlobal(QPoint(0, m_packages->height())));
}
