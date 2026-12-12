#pragma once

#include "LauncherSettings.h"

#include <QDialog>

class QLineEdit;
class QPlainTextEdit;
class QCheckBox;
class QTabWidget;
class RemoteSecurityWidget;
class QComboBox;
class QBoxLayout;
class QFormLayout;
class DesktopPermissionsWidget;

namespace dockpipe::ui { class FormField; }

class SettingsDialog : public QDialog {
    Q_OBJECT
public:
    explicit SettingsDialog(const LauncherSettings &settings, QWidget *parent = nullptr);

    ~SettingsDialog() override;
    LauncherSettings updatedSettings() const;
    void showSecurityPage();
    void accept() override;
    void reject() override;

protected:
    void resizeEvent(QResizeEvent *event) override;

private slots:
    void browseRepoRoot();
    void browseGlobalRoot();

private:
    static QStringList splitLines(const QString &text);
    static QString joinLines(const QStringList &values);

    QLineEdit *m_repoRootOverride = nullptr;
    QLineEdit *m_globalRootOverride = nullptr;
    QPlainTextEdit *m_extraWorkflowRoots = nullptr;
    QPlainTextEdit *m_packageRemotes = nullptr;
    LauncherSettings m_settings;
    bool m_installPending = false;
    QCheckBox *m_defaultDashboardVisible = nullptr;
    QCheckBox *m_tilingEnabled = nullptr;
    QCheckBox *m_cockpitEnabled = nullptr;
    QCheckBox *m_appControl = nullptr;
    QCheckBox *m_orbitalMotion = nullptr;
    QCheckBox *m_controller = nullptr;
    QCheckBox *m_showShip = nullptr;
    QCheckBox *m_voiceCommands = nullptr;
    QCheckBox *m_hardwareAcceleration = nullptr;
    QTabWidget *m_tabs = nullptr;
    QComboBox *m_sectionPicker = nullptr;
    QFormLayout *m_themeForm = nullptr;
    QFormLayout *m_pathsForm = nullptr;
    dockpipe::ui::FormField *m_repoRootField = nullptr;
    dockpipe::ui::FormField *m_globalRootField = nullptr;
    QBoxLayout *m_remotePresets = nullptr;
    RemoteSecurityWidget *m_remoteSecurity = nullptr;
    DesktopPermissionsWidget *m_desktopPermissions = nullptr;
    QComboBox *m_themeMode = nullptr;
    QComboBox *m_language = nullptr;
    bool m_themePreviewed = false;
};
