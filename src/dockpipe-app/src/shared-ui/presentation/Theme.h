#pragma once

class QApplication;
class QPushButton;

enum class LauncherThemeMode { System, Light, Dark };
enum class LauncherActionStyle { Primary, Secondary };

/// Assigns the shared action style before the button is first shown.
void setDockpipeActionStyle(QPushButton &button, LauncherActionStyle style);

LauncherThemeMode dockpipeLauncherThemeMode();
bool saveDockpipeLauncherThemeMode(LauncherThemeMode mode);
void previewDockpipeLauncherTheme(QApplication &app, LauncherThemeMode mode);
void resetDockpipeLauncherThemePreview(QApplication &app);

/// Applies the saved appearance preference, or the active Settings preview.
void applyDockpipeLauncherTheme(QApplication &app);

/// Re-applies when the platform color scheme changes (Qt 6.5+).
void connectDockpipeLauncherThemeUpdates(QApplication &app);
