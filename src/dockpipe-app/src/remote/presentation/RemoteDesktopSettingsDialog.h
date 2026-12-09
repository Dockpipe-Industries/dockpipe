#pragma once

#include "ContentDialog.h"
#include "LauncherUiExport.h"

#include <QJsonObject>

class QCheckBox;
class QComboBox;
class QFormLayout;
class QJsonArray;
class QPushButton;
class QVBoxLayout;

class DOCKPIPE_LAUNCHER_UI_EXPORT RemoteDesktopSettingsDialog final : public dockpipe::ui::ContentDialog {
    Q_OBJECT
public:
    explicit RemoteDesktopSettingsDialog(const QJsonObject &capture,
        const QJsonObject &display, const QString &decoder, QWidget *parent = nullptr);
    void setProviderRestrictions(bool clipboardUnavailable, bool virtualDesktopUnavailable, bool showLocalCursor);
    void setProviderRestrictions(bool clipboardUnavailable, bool virtualDesktopUnavailable, bool showLocalCursor,
        bool richClipboardUnavailable);
    void setProviderRestrictions(bool clipboardUnavailable, bool virtualDesktopUnavailable, bool showLocalCursor,
        bool clipboardImagesUnavailable, bool clipboardFilesUnavailable);
    void setPhysicalDisplays(const QJsonArray &displays, const QString &selectedSource);
    void setCodecOptions(const QJsonArray &codecs, const QString &selection,
        const QString &recommendedCodec, bool showTip);
    void addOptionalCodecSettingsControl(QPushButton *button);
    QString codecSelection() const;
    QJsonObject captureOptions() const;
    QJsonObject presentationOptions() const;
    QString decoderMode() const;

signals:
    void installCodecRequested();
    void codecTipVisibilityChanged(bool enabled);

private:
    QVBoxLayout *m_bodyLayout;
    QFormLayout *m_form;
    QComboBox *m_displaySource;
    QComboBox *m_quality;
    QComboBox *m_frameRate;
    QComboBox *m_scale;
    QComboBox *m_decoder;
    QComboBox *m_codec;
    QString m_savedCodec;
    bool m_codecEdited = false;
    QCheckBox *m_hideCursor;
    QCheckBox *m_swapControlCommand;
    QCheckBox *m_shareClipboard;
    QCheckBox *m_shareImages;
    QCheckBox *m_shareFiles;
};
