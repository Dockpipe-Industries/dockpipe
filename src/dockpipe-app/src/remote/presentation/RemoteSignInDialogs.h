#pragma once

#include "LauncherUiExport.h"

class RemoteCommand;
class QWidget;

// If a dialog parent is omitted, use the active window when sign-in starts.
void bindRemoteBrowserSignIn(RemoteCommand &command, QWidget *parent = nullptr);
DOCKPIPE_LAUNCHER_UI_EXPORT void bindRemoteSignInDialogs(RemoteCommand &command, QWidget *parent);
