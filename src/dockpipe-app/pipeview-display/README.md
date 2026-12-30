# PipeView display adapter

Build this optional module separately for each trusted project export and
desktop ABI. Use the desktop compiler and Qt version, SDL2 development
files and an absolute path to a portable PipeView export containing
Provider.cpp, Workspace.cpp, display.json.in and the SDK CMake targets.
The export contains executable build logic. Review it before configuration.

From src/dockpipe-app run the following with QT_PREFIX and EXPORT set.

```sh
cmake -S display-sdk -B out/sdk -DCMAKE_PREFIX_PATH="$QT_PREFIX" -DCMAKE_INSTALL_PREFIX="$PWD/out/prefix"
cmake --install out/sdk
cmake -S pipeview-display -B out/module -DCMAKE_PREFIX_PATH="$QT_PREFIX;$PWD/out/prefix" \
    -DPIPEVIEW_EXPORT="$EXPORT" -DCMAKE_BUILD_TYPE=Release
cmake --build out/module --config Release
cmake --install out/module --config Release --prefix "$PWD/out/prefix"
export DOCKPIPE_WIDGET_DIRECTORY="$PWD/out/prefix/lib/dockpipe/widgets"
```

Set SDL_ROOT on non-system installations. Keep the matching runtime libraries
available. Point DOCKPIPE_BIN at an absolute trusted CLI. Use Packages →
Installed → Open package after installing the corresponding workflow archive.
The application provider registers supported entry actions. The host confirms
permissions on launch and when an action requests a new process. Streaming
sessions keep stdin for the package protocol until the view closes.
