#!/usr/bin/env bash
# The hosted SDK cache key includes this file, including the module list.
qt_root="${RUNNER_TEMP:?}/Qt/6.10.3/macos"

if [[ -n "${DOCKPIPE_NATIVE_ROOT:-}" && -x "$qt_root/bin/macdeployqt" &&
      -f "$qt_root/lib/cmake/Qt6WebEngineCore/Qt6WebEngineCoreConfig.cmake" &&
      -f "$qt_root/lib/cmake/Qt6WebChannel/Qt6WebChannelConfig.cmake" &&
      -f "$qt_root/lib/cmake/Qt6Positioning/Qt6PositioningConfig.cmake" ]]; then
  echo 'Using cached macOS Qt SDK.'
else
  python3 -m venv "$RUNNER_TEMP/aqt"
  "$RUNNER_TEMP/aqt/bin/python" -m pip install aqtinstall==3.3.0
  "$RUNNER_TEMP/aqt/bin/python" -m aqt install-qt mac desktop 6.10.3 clang_64 \
    --outputdir "$RUNNER_TEMP/Qt" --modules qtwebengine qtwebchannel qtpositioning
fi

export PATH="$qt_root/bin:$PATH"
export CMAKE_PREFIX_PATH="$qt_root"
