#pragma once

#include "LauncherUiExport.h"
#include "WorkflowCatalogData.h"
#include <QWidget>
#include <memory>

class DesktopWindowWidget;
class LauncherDisplaySurface;
class NativeDisplaySession;
class LauncherNativeLibraryScope;
class QLabel;
class QPluginLoader;
class QVBoxLayout;

// One visible resource lease shared by the package page and dashboard panels.
// Closing a view releases only its UI/transport; resource lifecycle is separate.
class DOCKPIPE_LAUNCHER_UI_EXPORT PackageDisplayWidget final : public QWidget {
    Q_OBJECT
public:
    explicit PackageDisplayWidget(QWidget *parent = nullptr);
    ~PackageDisplayWidget() override;
    void setDisplay(const PackageDisplayMeta &display);
    QString displayId() const { return m_display.id; }
    bool isBoundTo(const QString &id, const QString &root, const QString &library) const
    {
        return m_display.id == id && m_display.options.value("root").toString() == root
            && m_display.nativePackage.libraries.value(platformName()) == library;
    }
    bool matchesProcess(const QString &id, qint64 pid, const QString &startToken) const;
    /// Request focus for the visible attached X11 process, or return it to hostTarget.
    /// Return false if unsupported, detached, stale or the request fails.
    bool focusProcessDisplay(QWidget *hostTarget = nullptr);
    void clearDisplay();
    void requestClose();
    bool updatePresentationOptions(const QJsonObject &options);
    QJsonObject surfaceMetadata(const QByteArray &propertyName) const;
    bool installOptionalCodec(const QString &id);
    bool supportsOptionalCodecSettings() const;
    bool showOptionalCodecSettings();
    void setCloseOnHide(bool enabled) { m_closeOnHide = enabled; }
    void setKeepSessionOnHide(bool enabled) { m_keepSessionOnHide = enabled; }
    void setRetainProcessOnHide(bool enabled);
    bool isClosing() const { return m_closing; }
    static bool validateOptions(const QJsonObject &options, QString &error);
    static QString platformName();
    bool hasPackageSurface() const { return m_surface != nullptr; }

signals:
    void displayFailed(const QString &error);
    void displayCloseCompleted(const QJsonObject &result);

protected:
    void showEvent(QShowEvent *event) override;
    void hideEvent(QHideEvent *event) override;

private:
    void acquire();
    void release();
    QString leaseKey() const;
    PackageDisplayMeta m_display;
    DesktopWindowWidget *m_native;
    LauncherDisplaySurface *m_surface = nullptr;
    QLabel *m_status;
    QVBoxLayout *m_layout;
    std::unique_ptr<LauncherNativeLibraryScope> m_nativeLibrary;
    std::unique_ptr<QPluginLoader> m_loader;
    bool m_acquiring = false;
    bool m_handedOff = false;
    bool m_closing = false;
    bool m_closeOnHide = false;
    bool m_keepSessionOnHide = false;
    quint64 m_closeGeneration = 0;
    NativeDisplaySession *m_closeSession;
};
