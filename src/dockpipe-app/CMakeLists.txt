cmake_minimum_required(VERSION 3.21.1)
project(dockpipe-app VERSION 0.1.0 LANGUAGES CXX)
# Interactive rendering needs optimization even in a plain local CMake build.
# Preserve explicitly selected Debug builds and multi-configuration generators.
if(NOT CMAKE_CONFIGURATION_TYPES AND NOT CMAKE_BUILD_TYPE)
    set(CMAKE_BUILD_TYPE Release CACHE STRING "Build type" FORCE)
endif()
option(DOCKPIPE_ENABLE_QUALIFICATION "Build explicit installed desktop qualification entrypoint" OFF)
set(DOCKPIPE_RELEASE_VERSION "" CACHE STRING "Explicit release version; empty stamps a development build")

set(DOCKPIPE_NATIVE_RELEASE_API "" CACHE STRING "Trusted HTTPS API for this exact distribution tag")
set(DOCKPIPE_NATIVE_RELEASE_SOURCE "" CACHE STRING "Published source revision")
set(DOCKPIPE_NATIVE_RELEASE_PLATFORM "" CACHE STRING "Release catalog platform")
if(DOCKPIPE_NATIVE_RELEASE_API)
    string(LENGTH "${DOCKPIPE_NATIVE_RELEASE_SOURCE}" source_length)
    string(SUBSTRING "${DOCKPIPE_NATIVE_RELEASE_SOURCE}" 0 12 source_prefix)
    string(REPLACE "." "[.]" release_pattern "${DOCKPIPE_RELEASE_VERSION}")
    if(NOT DOCKPIPE_RELEASE_VERSION MATCHES "^[0-9]+[.][0-9]+[.][0-9]+$"
        OR NOT source_length EQUAL 40
        OR NOT DOCKPIPE_NATIVE_RELEASE_API MATCHES "/releases/tags/v${release_pattern}(-staging[.][0-9]+[.][0-9]+[.]${source_prefix})?$"
        OR NOT DOCKPIPE_NATIVE_RELEASE_API MATCHES "^https://[A-Za-z0-9./_:+-]+/releases/tags/v[0-9a-z.-]+$"
        OR NOT DOCKPIPE_NATIVE_RELEASE_SOURCE MATCHES "^[a-f0-9]+$"
        OR NOT DOCKPIPE_NATIVE_RELEASE_PLATFORM MATCHES "^darwin-(arm64|amd64)$")
        message(FATAL_ERROR "Invalid native release provenance")
    endif()
endif()
set_property(SOURCE src/packages/infrastructure/NativeRelease.cpp PROPERTY COMPILE_DEFINITIONS
    "DOCKPIPE_NATIVE_RELEASE_API=\"${DOCKPIPE_NATIVE_RELEASE_API}\""
    "DOCKPIPE_NATIVE_RELEASE_SOURCE=\"${DOCKPIPE_NATIVE_RELEASE_SOURCE}\""
    "DOCKPIPE_NATIVE_RELEASE_PLATFORM=\"${DOCKPIPE_NATIVE_RELEASE_PLATFORM}\""
    "DOCKPIPE_NATIVE_RELEASE_VERSION=\"${DOCKPIPE_RELEASE_VERSION}\"")

# Generate at build time so an incremental build sees commit and dirty-state changes.
set(DOCKPIPE_VERSION_HEADER "${CMAKE_CURRENT_BINARY_DIR}/generated/BuildVersion.h")
add_custom_target(dockpipe-build-version
    COMMAND "${CMAKE_COMMAND}"
        "-DSOURCE_DIR=${CMAKE_CURRENT_SOURCE_DIR}"
        "-DOUTPUT_FILE=${DOCKPIPE_VERSION_HEADER}"
        "-DRELEASE_VERSION=${DOCKPIPE_RELEASE_VERSION}"
        -P "${CMAKE_CURRENT_SOURCE_DIR}/cmake/BuildVersion.cmake"
    BYPRODUCTS "${DOCKPIPE_VERSION_HEADER}"
    VERBATIM)

set(DOCKPIPE_BUNDLE_VERSION "${DOCKPIPE_RELEASE_VERSION}")
if(NOT DOCKPIPE_BUNDLE_VERSION)
    set(DOCKPIPE_BUNDLE_VERSION "${PROJECT_VERSION}")
endif()

set(CMAKE_POSITION_INDEPENDENT_CODE ON)
set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_AUTOMOC ON)
set(CMAKE_AUTORCC ON)
set(CMAKE_AUTOUIC ON)

include(cmake/AppSourceLayout.cmake)
include_directories(${DOCKPIPE_APP_INCLUDE_DIRECTORIES})

set(DOCKPIPE_NATIVE_HOST_SOURCES
    src/remote/domain/NativeHostStatus.cpp
    src/remote/infrastructure/NativeHostConnection.cpp)

# Qt6Gui depends on WrapOpenGL; without Mesa dev packages, find_package(Qt6) fails obscurely on Linux.
if(CMAKE_SYSTEM_NAME STREQUAL "Linux")
    find_package(OpenGL REQUIRED)
endif()

option(DOCKPIPE_STYLESHEET_TEST_ONLY "Build the visual foundation fixture without the application SDKs" OFF)
if(DOCKPIPE_STYLESHEET_TEST_ONLY)
    find_package(Qt6 6.10.3 EXACT REQUIRED COMPONENTS Widgets Test)
else()
    find_package(Qt6 REQUIRED COMPONENTS Widgets Network Concurrent WebEngineWidgets PrintSupport WebChannel OpenGLWidgets QuickWidgets)
endif()

# The launcher and tests each embed these resources. Compile the object once
# and link it directly so Qt's resource initializer runs in every consumer.
add_library(dockpipe-launcher-resources OBJECT dockpipe-launcher.qrc)
set_target_properties(dockpipe-launcher-resources PROPERTIES AUTOMOC OFF AUTOUIC OFF)
target_link_libraries(dockpipe-launcher-resources PRIVATE Qt6::Core)
set(DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS $<TARGET_OBJECTS:dockpipe-launcher-resources>)

if(DOCKPIPE_STYLESHEET_TEST_ONLY)
    enable_testing()
    include(cmake/VisualFoundationTest.cmake)
    return()
endif()

add_subdirectory(third_party/ksyntaxhighlighting)

if(APPLE)
    enable_language(OBJCXX)
    set_source_files_properties(src/native-desktop/infrastructure/DesktopPermissionAccessMac.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc")
    set_source_files_properties(src/packages/infrastructure/NativeWorkerHostMac.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc")
endif()

# Compile each platform implementation once for the launcher and its tests.
add_library(dockpipe-desktop-permissions OBJECT
    src/native-desktop/presentation/DesktopPermissionsWidget.cpp
    src/native-desktop/presentation/DesktopPermissionsWidget.h
    src/native-desktop/infrastructure/DesktopPermissionAccess.cpp)
target_link_libraries(dockpipe-desktop-permissions PRIVATE Qt6::Widgets)

add_library(dockpipe-native-worker-host OBJECT src/packages/infrastructure/NativeWorkerHost.cpp)
set_target_properties(dockpipe-native-worker-host PROPERTIES AUTOMOC OFF AUTOUIC OFF)
target_link_libraries(dockpipe-native-worker-host PRIVATE Qt6::Core)

if(APPLE)
    target_sources(dockpipe-desktop-permissions PRIVATE src/native-desktop/infrastructure/DesktopPermissionAccessMac.mm)
    target_link_libraries(dockpipe-desktop-permissions PRIVATE "-framework ApplicationServices" "-framework CoreGraphics")
    target_sources(dockpipe-native-worker-host PRIVATE src/packages/infrastructure/NativeWorkerHostMac.mm)
    target_link_libraries(dockpipe-native-worker-host PRIVATE "-framework Foundation" "-framework Security")
    set_target_properties(dockpipe-desktop-permissions dockpipe-native-worker-host PROPERTIES
        OBJCXX_STANDARD 17 OBJCXX_STANDARD_REQUIRED ON)
endif()

set(DOCKPIPE_APP_SOURCES
    src/bootstrap/composition/main.cpp
    src/shell/infrastructure/LauncherEnvironment.cpp
    src/shell/infrastructure/LauncherDiagnostics.cpp
    src/shell/infrastructure/FlatpakTerminal.cpp
    src/shell/infrastructure/SingleInstanceGuard.cpp
    src/shared-ui/presentation/Theme.cpp
    src/shared-ui/presentation/WindowChrome.cpp
    src/execution/domain/Context.cpp
    src/execution/infrastructure/ContextStore.cpp
    src/git/infrastructure/GitHelper.cpp
    src/execution/infrastructure/SessionManager.cpp
    src/catalog/infrastructure/DockpipeChoices.cpp src/catalog/infrastructure/OperatorDockpipeBinary.cpp
    src/execution/application/ContextDiscovery.cpp
    src/catalog/infrastructure/WorkflowCatalog.cpp src/catalog/domain/WorkflowCatalogData.cpp
    src/shell/infrastructure/LauncherSettings.cpp
    src/catalog/presentation/AppCardWidget.cpp
    src/catalog/presentation/BasicModeWidget.cpp
    src/packages/infrastructure/PackageCommand.cpp
    src/packages/presentation/PackageManagerDialog.cpp
    src/shell/presentation/SettingsDialog.cpp
    src/shell/presentation/LogViewerDialog.cpp
    src/shell/presentation/PromptDialog.cpp
    src/catalog/presentation/WorkflowLaunchDialog.cpp
    src/shared-ui/presentation/CanvasIcons.cpp
    src/shared-ui/presentation/CanvasPanel.cpp
    src/workflows/presentation/WorkflowCanvas.cpp
    src/workflows/presentation/WorkflowEditorWidget.cpp
    src/workflows/application/WorkflowScriptPath.cpp
    src/files/presentation/ProjectFilesWidget.cpp src/files/presentation/FileExplorerView.cpp src/files/presentation/FileExplorerIcons.cpp src/files/presentation/MarkdownPreview.cpp src/files/presentation/MermaidRenderer.cpp
    src/files/infrastructure/WorkspaceFilesClient.cpp src/files/presentation/WorkspaceFileModel.cpp src/files/presentation/WorkspaceFilesController.cpp
    src/git/infrastructure/ProjectGitClient.cpp
    src/files/presentation/SourceEditor.cpp
    src/files/presentation/SourceHighlighter.cpp
    src/observability/presentation/DockerObservabilityWidget.cpp
    src/observability/presentation/DockerRemoteMonitoring.cpp
    src/observability/presentation/DockerResourceInspector.cpp
    src/environments/infrastructure/EnvironmentDefinitionsClient.cpp
    src/environments/presentation/EnvironmentsPage.cpp
    src/environments/presentation/AccessMatrixDialog.cpp
    src/execution/presentation/ContextRowWidget.cpp
    src/execution/presentation/EditContextDialog.cpp
    src/shell/infrastructure/SetupTerminal.cpp
    src/remote/infrastructure/RemoteCommand.cpp
    src/packages/presentation/DependencyChangeDialog.cpp
    src/remote/presentation/WorkspaceMachineMenu.cpp
    src/remote/presentation/RemoteWidget.cpp
    src/remote/presentation/PairingAccessDialog.cpp
    src/remote/presentation/LocalWorkerDialog.cpp
    src/remote/presentation/BrokerTunnelPanel.h
    src/native-desktop/infrastructure/DesktopRegistration.cpp
    src/packages/infrastructure/NativeRegistration.cpp
    src/packages/infrastructure/NativeRelease.cpp
    src/native-desktop/presentation/DesktopRegistrationWidget.cpp
    src/remote/presentation/RemoteDesktopWidget.cpp
    src/remote/presentation/RemoteDesktopSettingsDialog.cpp
    src/remote/presentation/RemoteDesktopRecoveryDialog.cpp
    src/remote/presentation/RemoteSecurityWidget.cpp
    src/execution/presentation/RemoteRunDialog.cpp
    src/execution/presentation/ActivityWidget.cpp
    src/dashboards/presentation/DashboardWorkflowView.cpp
    src/shell/presentation/ApprovalInbox.cpp
    src/shell/presentation/NotificationBell.cpp
    src/shell/presentation/WorkspaceNavigationList.cpp
    src/shell/presentation/WorkspaceSplitView.cpp
    src/shell/presentation/MainWindow.cpp
    src/shell/presentation/MainWindowRemote.cpp
    src/shell/presentation/MainWindowWorkflows.cpp
    src/shell/presentation/MainWindowDashboards.cpp
    src/shell/presentation/MainWindowSurfaces.cpp
    src/packages/presentation/PackageSurfacePage.cpp
    ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS}
)

# CTest uses this fallback only for cases without their own TIMEOUT.
set(DART_TESTING_TIMEOUT 120 CACHE STRING "Default desktop CTest timeout in seconds")
include(CTest)
set(launcher_sources ${DOCKPIPE_APP_SOURCES})
if(BUILD_TESTING AND UNIX AND NOT DOCKPIPE_ENABLE_QUALIFICATION)
    # Ordinary launchers and the UI tests compile the same launcher sources.
    # The entrypoint, resource initializer and real macOS terminal stay with
    # the launcher, while qualification builds retain their own definitions.
    set(launcher_sources src/bootstrap/composition/main.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    if(APPLE)
        list(APPEND launcher_sources src/shell/infrastructure/SetupTerminal.cpp)
    endif()
endif()

if(WIN32)
    list(APPEND launcher_sources resources/windows/dockpipe-launcher.rc)
    qt_add_executable(dockpipe-launcher WIN32 ${launcher_sources})
else()
    qt_add_executable(dockpipe-launcher ${launcher_sources})
endif()

target_link_libraries(dockpipe-launcher PRIVATE dockpipe-desktop-permissions dockpipe-native-worker-host)

if(APPLE)
    set_target_properties(dockpipe-launcher PROPERTIES
        MACOSX_BUNDLE TRUE
        OUTPUT_NAME DockPipe
        MACOSX_BUNDLE_GUI_IDENTIFIER com.dockpipe.launcher
        MACOSX_BUNDLE_INFO_PLIST "${CMAKE_CURRENT_SOURCE_DIR}/resources/macos/Info.plist.in"
        MACOSX_BUNDLE_BUNDLE_NAME Dockpipe
        MACOSX_BUNDLE_BUNDLE_VERSION "${DOCKPIPE_BUNDLE_VERSION}"
        MACOSX_BUNDLE_SHORT_VERSION_STRING "${DOCKPIPE_BUNDLE_VERSION}"
        MACOSX_BUNDLE_ICON_FILE DockPipe.icns
    )
endif()

if(DOCKPIPE_ENABLE_QUALIFICATION)
    target_sources(dockpipe-launcher PRIVATE src/qualification/application/PackageDisplayQualification.cpp src/qualification/application/QualificationWorkflowLaunch.cpp)
    target_compile_definitions(dockpipe-launcher PRIVATE DOCKPIPE_ENABLE_QUALIFICATION)
endif()

target_include_directories(dockpipe-launcher PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
add_dependencies(dockpipe-launcher dockpipe-build-version)
target_include_directories(dockpipe-launcher PRIVATE "${CMAKE_CURRENT_BINARY_DIR}/generated")
target_link_libraries(dockpipe-launcher PRIVATE Qt6::Widgets Qt6::Network Qt6::Concurrent)

if(MSVC)
    target_compile_definitions(dockpipe-launcher PRIVATE _CRT_SECURE_NO_WARNINGS)
endif()

if(BUILD_TESTING)
    add_executable(workspace-split-view-test
        tests/WorkspaceSplitViewTest.cpp
        src/shell/presentation/WorkspaceSplitView.cpp)
    target_link_libraries(workspace-split-view-test PRIVATE Qt6::Widgets)
    add_test(NAME workspace-split-view COMMAND workspace-split-view-test)
    set_tests_properties(workspace-split-view PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen")

    add_test(NAME launcher-version COMMAND dockpipe-launcher --version)
    if(DOCKPIPE_RELEASE_VERSION)
        set_tests_properties(launcher-version PROPERTIES PASS_REGULAR_EXPRESSION "${DOCKPIPE_RELEASE_VERSION}")
    else()
        set_tests_properties(launcher-version PROPERTIES PASS_REGULAR_EXPRESSION "^dev[+]")
    endif()
    add_test(NAME launcher-version-generation COMMAND "${CMAKE_COMMAND}"
        "-DVERSION_SCRIPT=${CMAKE_CURRENT_SOURCE_DIR}/cmake/BuildVersion.cmake"
        "-DTEST_OUTPUT=${CMAKE_CURRENT_BINARY_DIR}/version-test"
        -P "${CMAKE_CURRENT_SOURCE_DIR}/tests/BuildVersionTest.cmake")
endif()
if(BUILD_TESTING AND UNIX)
    add_executable(launcher-environment-test
        tests/LauncherEnvironmentTest.cpp
        src/shell/infrastructure/LauncherEnvironment.cpp
    )
    target_include_directories(launcher-environment-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(launcher-environment-test PRIVATE Qt6::Core)
    add_test(NAME launcher-environment COMMAND launcher-environment-test)
    add_executable(package-command-test tests/PackageCommandTest.cpp src/packages/infrastructure/PackageCommand.cpp)
    target_include_directories(package-command-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(package-command-test PRIVATE Qt6::Core)
    add_test(NAME package-command COMMAND package-command-test)
    add_executable(global-root-test tests/GlobalRootTest.cpp src/shell/infrastructure/LauncherEnvironment.cpp)
    target_include_directories(global-root-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(global-root-test PRIVATE Qt6::Core)
    add_test(NAME global-root-default COMMAND global-root-test)
    add_test(NAME global-root-inherited COMMAND global-root-test --inherited)
    add_executable(package-manager-test
        tests/PackageManagerTest.cpp src/packages/presentation/PackageManagerDialog.cpp src/packages/infrastructure/PackageCommand.cpp
        src/catalog/infrastructure/DockpipeChoices.cpp src/catalog/infrastructure/OperatorDockpipeBinary.cpp src/catalog/infrastructure/WorkflowCatalog.cpp src/catalog/domain/WorkflowCatalogData.cpp src/shell/infrastructure/LauncherSettings.cpp src/execution/infrastructure/ContextStore.cpp src/execution/domain/Context.cpp
        src/execution/infrastructure/ContextStore.cpp src/execution/domain/Context.cpp)
    target_include_directories(package-manager-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(package-manager-test PRIVATE Qt6::Widgets)
    add_test(NAME package-manager COMMAND package-manager-test)
    set_tests_properties(package-manager PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen")
    if(CMAKE_SYSTEM_NAME STREQUAL "Linux")
        add_executable(flatpak-terminal-test
            tests/FlatpakTerminalTest.cpp src/shell/infrastructure/FlatpakTerminal.cpp)
        target_include_directories(flatpak-terminal-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
        target_link_libraries(flatpak-terminal-test PRIVATE Qt6::Core)
        add_dependencies(flatpak-terminal-test dockpipe-launcher)
        add_test(NAME flatpak-terminal COMMAND flatpak-terminal-test $<TARGET_FILE:dockpipe-launcher>)
        set_tests_properties(flatpak-terminal PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen")
    endif()
    add_executable(launcher-diagnostics-test tests/LauncherDiagnosticsTest.cpp src/shell/infrastructure/LauncherDiagnostics.cpp)
    target_include_directories(launcher-diagnostics-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(launcher-diagnostics-test PRIVATE Qt6::Core)
    add_test(NAME launcher-diagnostics COMMAND launcher-diagnostics-test)
    add_test(NAME launcher-diagnostics-opt-in COMMAND launcher-diagnostics-test --diagnostics)
    add_test(NAME launcher-diagnostics-native COMMAND launcher-diagnostics-test --native)
endif()


if(BUILD_TESTING AND UNIX)
    set(LAUNCHER_TEST_SUPPORT_SOURCES ${DOCKPIPE_APP_SOURCES})
    list(REMOVE_ITEM LAUNCHER_TEST_SUPPORT_SOURCES
        src/bootstrap/composition/main.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    set(launcher_ui_test_terminal)
    set(workflow_workspace_test_terminal)
    if(APPLE)
        # macOS uses an absolute osascript path, so a PATH fixture cannot isolate
        # Terminal.app. Keep UI command assertions without opening a real app.
        list(REMOVE_ITEM LAUNCHER_TEST_SUPPORT_SOURCES src/shell/infrastructure/SetupTerminal.cpp)
        set(launcher_ui_test_terminal tests/SetupTerminalFixture.cpp)
        set(workflow_workspace_test_terminal src/shell/infrastructure/SetupTerminal.cpp)
    endif()
    add_library(dockpipe-launcher-objects OBJECT ${LAUNCHER_TEST_SUPPORT_SOURCES})
    target_link_libraries(dockpipe-launcher-objects PRIVATE
        dockpipe-observability-views dockpipe-git-views dockpipe-dashboard-widgets
        dockpipe-dashboard-tour Qt6::Widgets Qt6::Network Qt6::Concurrent dockpipe-syntax)
    if(NOT DOCKPIPE_ENABLE_QUALIFICATION)
        target_link_libraries(dockpipe-launcher PRIVATE dockpipe-launcher-objects)
    endif()

    add_executable(pairing-access-test tests/PairingAccessTest.cpp
        ${launcher_ui_test_terminal} ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_include_directories(pairing-access-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(pairing-access-test PRIVATE
        dockpipe-launcher-objects dockpipe-dashboard-pages dockpipe-desktop-permissions dockpipe-native-worker-host
        Qt6::Widgets Qt6::Network Qt6::Concurrent Qt6::Test)
    add_test(NAME pairing-access COMMAND pairing-access-test)
    set_tests_properties(pairing-access PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_executable(remote-launcher-test tests/RemoteLauncherTest.cpp tests/SystemMonitoringTest.cpp
        ${launcher_ui_test_terminal} ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_include_directories(remote-launcher-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(remote-launcher-test PRIVATE
        dockpipe-launcher-objects dockpipe-dashboard-pages Qt6::Widgets Qt6::Network Qt6::Concurrent)
    target_link_libraries(remote-launcher-test PRIVATE dockpipe-desktop-permissions dockpipe-native-worker-host)
    add_executable(workflow-workspace-test tests/WorkflowWorkspaceTest.cpp
        ${workflow_workspace_test_terminal} ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_include_directories(workflow-workspace-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(workflow-workspace-test PRIVATE
        dockpipe-launcher-objects dockpipe-dashboard-pages Qt6::Widgets Qt6::Network Qt6::Concurrent)
    target_link_libraries(workflow-workspace-test PRIVATE dockpipe-desktop-permissions dockpipe-native-worker-host)
    add_test(NAME workflow-workspace COMMAND workflow-workspace-test)
    add_test(NAME workflow-surface-navigation COMMAND workflow-workspace-test --surfaces)
    add_test(NAME language-restart COMMAND workflow-workspace-test --language-restart)
    set_tests_properties(language-restart PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45)
    set_tests_properties(workflow-surface-navigation PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45)
    set_tests_properties(workflow-workspace PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 60)
    add_test(NAME remote-launcher COMMAND remote-launcher-test)
    add_test(NAME remote-launcher-apps COMMAND remote-launcher-test --apps)
    add_test(NAME remote-launcher-dashboard COMMAND remote-launcher-test --dashboard)
    add_test(NAME worker-only-startup COMMAND remote-launcher-test --worker-only-startup)
    add_test(NAME worker-service-startup COMMAND remote-launcher-test --worker-service-startup)
    add_test(NAME worker-service-startup-refresh COMMAND remote-launcher-test --worker-service-startup-refresh)
    set_tests_properties(remote-launcher remote-launcher-apps remote-launcher-dashboard
        worker-only-startup worker-service-startup worker-service-startup-refresh
        PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 60)

    add_executable(session-notification-test tests/SessionNotificationTest.cpp
        ${launcher_ui_test_terminal} ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_include_directories(session-notification-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(session-notification-test PRIVATE
        dockpipe-launcher-objects dockpipe-dashboard-pages Qt6::Widgets Qt6::Network Qt6::Concurrent Qt6::Test)
    target_link_libraries(session-notification-test PRIVATE dockpipe-desktop-permissions dockpipe-native-worker-host)
    add_test(NAME session-notification COMMAND session-notification-test)
    set_tests_properties(session-notification PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45)
endif()

if(BUILD_TESTING)
    add_executable(workflow-studio-test
        tests/WorkflowStudioTest.cpp
        src/shared-ui/presentation/CanvasIcons.cpp
        src/shared-ui/presentation/CanvasPanel.cpp
        src/files/presentation/ProjectFilesWidget.cpp
        src/files/presentation/FileExplorerView.cpp
        src/files/presentation/FileExplorerIcons.cpp
        src/files/presentation/MarkdownPreview.cpp
        src/files/presentation/MermaidRenderer.cpp
        src/files/presentation/SourceEditor.cpp
        src/files/presentation/SourceHighlighter.cpp
        src/shared-ui/presentation/Theme.cpp
        src/shared-ui/presentation/WindowChrome.cpp
        ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_include_directories(workflow-studio-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(workflow-studio-test PRIVATE Qt6::Widgets)
    add_test(NAME workflow-studio COMMAND workflow-studio-test)
    set_tests_properties(workflow-studio PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 60)
    add_executable(workflow-script-path-test tests/WorkflowScriptPathTest.cpp src/workflows/application/WorkflowScriptPath.cpp)
    target_include_directories(workflow-script-path-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(workflow-script-path-test PRIVATE Qt6::Core)
    add_test(NAME workflow-script-path COMMAND workflow-script-path-test)
    add_executable(project-files-test tests/ProjectFilesTest.cpp src/files/presentation/ProjectFilesWidget.cpp src/files/presentation/FileExplorerView.cpp src/files/presentation/FileExplorerIcons.cpp src/files/presentation/MarkdownPreview.cpp src/files/presentation/MermaidRenderer.cpp src/shared-ui/presentation/CanvasIcons.cpp src/files/presentation/SourceEditor.cpp src/files/presentation/SourceHighlighter.cpp
        src/shared-ui/presentation/Theme.cpp src/shared-ui/presentation/WindowChrome.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_include_directories(project-files-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(project-files-test PRIVATE Qt6::Widgets Qt6::Test)
    add_test(NAME project-files COMMAND project-files-test)
    set_tests_properties(project-files PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(project-git-test tests/ProjectGitTest.cpp src/git/infrastructure/ProjectGitClient.cpp src/files/presentation/SourceEditor.cpp src/files/presentation/SourceHighlighter.cpp
        src/remote/infrastructure/RemoteCommand.cpp src/catalog/infrastructure/DockpipeChoices.cpp src/catalog/infrastructure/OperatorDockpipeBinary.cpp src/catalog/infrastructure/WorkflowCatalog.cpp src/catalog/domain/WorkflowCatalogData.cpp src/shell/infrastructure/LauncherSettings.cpp src/execution/infrastructure/ContextStore.cpp src/execution/domain/Context.cpp
        src/shared-ui/presentation/CanvasIcons.cpp src/shared-ui/presentation/Theme.cpp src/shared-ui/presentation/WindowChrome.cpp src/shared-ui/presentation/WindowControlButton.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_include_directories(project-git-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(project-git-test PRIVATE dockpipe-git-views Qt6::Widgets)
    add_test(NAME project-git COMMAND project-git-test)
    set_tests_properties(project-git PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45 SKIP_RETURN_CODE 77)
    add_test(NAME project-git-responsive COMMAND project-git-test --responsive)
    set_tests_properties(project-git-responsive PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45 SKIP_RETURN_CODE 77)
    add_test(NAME project-git-theme COMMAND project-git-test --theme)
    set_tests_properties(project-git-theme PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_test(NAME project-git-async-feedback COMMAND project-git-test --async-feedback)
    set_tests_properties(project-git-async-feedback PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 20 SKIP_RETURN_CODE 77)
endif()

if(BUILD_TESTING)
    add_executable(execution-explorer-test
        tests/ExecutionExplorerTest.cpp
        src/remote/infrastructure/RemoteCommand.cpp src/catalog/infrastructure/DockpipeChoices.cpp src/catalog/infrastructure/OperatorDockpipeBinary.cpp src/catalog/infrastructure/WorkflowCatalog.cpp src/catalog/domain/WorkflowCatalogData.cpp src/shell/infrastructure/LauncherSettings.cpp src/execution/infrastructure/ContextStore.cpp src/execution/domain/Context.cpp
        src/shared-ui/presentation/CanvasPanel.cpp src/shared-ui/presentation/CanvasIcons.cpp
        src/shared-ui/presentation/Theme.cpp src/shared-ui/presentation/WindowChrome.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_include_directories(execution-explorer-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(execution-explorer-test PRIVATE dockpipe-observability-views Qt6::Widgets)
    add_test(NAME execution-explorer COMMAND execution-explorer-test)
    set_tests_properties(execution-explorer PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

if(BUILD_TESTING)
    add_executable(source-editor-test tests/SourceEditorTest.cpp src/files/presentation/SourceEditor.cpp src/files/presentation/SourceHighlighter.cpp
        src/shared-ui/presentation/Theme.cpp src/shared-ui/presentation/WindowChrome.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_include_directories(source-editor-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(source-editor-test PRIVATE Qt6::Widgets dockpipe-syntax)
    add_test(NAME source-editor COMMAND source-editor-test)
    set_tests_properties(source-editor PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

# Native editor dependency; no web runtime or language servers.
foreach(editor_target dockpipe-launcher pairing-access-test remote-launcher-test workflow-workspace-test workflow-studio-test project-files-test project-git-test)
    if(TARGET ${editor_target})
        target_link_libraries(${editor_target} PRIVATE dockpipe-syntax)
        if(APPLE AND editor_target STREQUAL "dockpipe-launcher")
            add_custom_command(TARGET ${editor_target} POST_BUILD
                COMMAND ${CMAKE_COMMAND} -E copy_if_different "${DOCKPIPE_SYNTAX_RESOURCE}" "$<TARGET_FILE_DIR:${editor_target}>/dockpipe-syntax.rcc"
                COMMAND ${CMAKE_COMMAND} -E copy_directory "${CMAKE_BINARY_DIR}/syntax-licenses" "$<TARGET_FILE_DIR:${editor_target}>/syntax-licenses")
        endif()
    endif()
endforeach()


# Shared host UI SDK. Optional packages reuse file editors, layout primitives,
# app context and native desktop capture without a spatial or browser dependency.
set(DOCKPIPE_BROWSER_ABI_PROFILE "native" CACHE STRING "Qualified Browser SDK ABI profile")
set_property(CACHE DOCKPIPE_BROWSER_ABI_PROFILE PROPERTY STRINGS native flatpak-kde-6.10)
if(DOCKPIPE_BROWSER_ABI_PROFILE STREQUAL "flatpak-kde-6.10")
    set(browser_package SpatialWebFlatpakBrowser)
    set(browser_lock "workflows/build/flatpak/assets/spatialweb-flatpak-browser.lock.json")
elseif(DOCKPIPE_BROWSER_ABI_PROFILE STREQUAL "native")
    set(browser_package SpatialWebBrowser)
    set(browser_lock "workflows/dependencies/browser-sdk/assets/spatialweb-browser.lock.json")
    if(DOCKPIPE_INSTALL_LAUNCHER_SDK AND DEFINED DOCKPIPE_LAUNCHER_SDK_BROWSER_LOCK)
        set(browser_lock "${DOCKPIPE_LAUNCHER_SDK_BROWSER_LOCK}")
    endif()
else()
    message(FATAL_ERROR "Unsupported Browser SDK ABI profile: ${DOCKPIPE_BROWSER_ABI_PROFILE}")
endif()

option(DOCKPIPE_USE_PIPEBROWSER "Use an installed PipeBrowser SDK for local development without release pins" OFF)
if(DOCKPIPE_USE_PIPEBROWSER)
    if(DOCKPIPE_INSTALL_LAUNCHER_SDK OR DOCKPIPE_RELEASE_VERSION OR DOCKPIPE_NATIVE_RELEASE_SOURCE)
        message(FATAL_ERROR "Release and Launcher builds require a committed Browser SDK lock")
    endif()
    set(browser_sdk_version 0.2.0)
    set(use_pipebrowser TRUE)
else()
    get_filename_component(browser_lock "${browser_lock}" ABSOLUTE BASE_DIR "${CMAKE_CURRENT_SOURCE_DIR}/../..")
    set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS "${browser_lock}")
    file(READ "${browser_lock}" browser_lock_json)
    string(JSON browser_sdk_version GET "${browser_lock_json}" version)
    string(JSON browser_product GET "${browser_lock_json}" product)
    string(JSON browser_repository GET "${browser_lock_json}" source_repository)

    set(use_pipebrowser FALSE)
    if(browser_repository STREQUAL "Dockpipe-Industries/dockpipe-packages")
        set(use_pipebrowser TRUE)
        set(expected_product PipeBrowserSDK)
        if(DOCKPIPE_BROWSER_ABI_PROFILE STREQUAL "flatpak-kde-6.10")
            set(expected_product PipeBrowserFlatpakSDK)
        endif()
        if(NOT browser_sdk_version STREQUAL "0.2.0" OR NOT browser_product STREQUAL expected_product)
            message(FATAL_ERROR "PipeBrowser lock does not match the selected SDK profile")
        endif()
    elseif(NOT browser_repository STREQUAL "Dockpipe-Industries/Spatial-Web" OR
           NOT browser_product STREQUAL "${browser_package}SDK" OR
           NOT browser_sdk_version MATCHES "^0[.][12][.]0$")
        message(FATAL_ERROR "Unexpected Browser SDK publisher, product or version")
    endif()
endif()

set(browser_target SpatialWeb::Browser)
if(use_pipebrowser)
    set(browser_target PipeBrowser::Browser)
    if(DOCKPIPE_BROWSER_ABI_PROFILE STREQUAL "native")
        set(browser_package PipeBrowser)
    else()
        set(browser_package PipeBrowserFlatpak)
    endif()
endif()
find_package(${browser_package} ${browser_sdk_version} EXACT CONFIG REQUIRED)

if(CMAKE_SYSTEM_NAME STREQUAL "Linux")
    include(CheckCXXSourceCompiles)
    include(CMakePushCheckState)
    cmake_push_check_state(RESET)
    set(CMAKE_REQUIRED_LIBRARIES ${browser_target})
    # The public and private SDKs can share an ABI version. Recheck the selected SDK on reconfigure.
    unset(DOCKPIPE_BROWSER_SDK_HAS_ISOLATED_SESSIONS CACHE)
    check_cxx_source_compiles([[
        #include <SpatialWeb/Browser/BrowserWidget.h>

        int main()
        {
            BrowserSessionOptions options;
            options.contextId = QStringLiteral("probe");
            options.persistentStoragePath = QStringLiteral("/probe");
            options.additionalTrustedCertificates = QList<QSslCertificate>();
            options.allowExtensionInstallation = false;
            options.configurePage = [](QWebEnginePage *) {};

            BrowserWidget browser(options);
            return browser.saveSession() ? 0 : 1;
        }
    ]] DOCKPIPE_BROWSER_SDK_HAS_ISOLATED_SESSIONS)
    cmake_pop_check_state()
    option(DOCKPIPE_REQUIRE_REMOTE_BROWSER "Require isolated sessions for the Linux Remote Browser" OFF)
    if(NOT DOCKPIPE_BROWSER_SDK_HAS_ISOLATED_SESSIONS)
        if(DOCKPIPE_REQUIRE_REMOTE_BROWSER)
            message(FATAL_ERROR "This Linux desktop release requires a Browser SDK with isolated session support")
        endif()
        message(STATUS "Remote browser embedding disabled: Browser SDK lacks isolated session support")
    endif()
endif()

set(launcher_editor_sources
    src/files/infrastructure/PipeLangLanguageClient.cpp
    src/files/presentation/PipeLangEditorSession.cpp
    src/files/presentation/FileEditorWorkspace.cpp
    src/files/presentation/FileExplorerIcons.cpp
    src/files/presentation/SourceEditor.cpp
    src/files/presentation/SourceHighlighter.cpp
    src/shared-ui/presentation/CanvasIcons.cpp)

set(DOCKPIPE_UI_SOURCES
    src/remote/presentation/HardwareKeyDialog.cpp
    src/remote/presentation/RemoteSignInDialogs.cpp
    src/remote/presentation/RemoteDesktopWidget.cpp
    src/remote/presentation/RemoteDesktopSettingsDialog.cpp
    src/remote/presentation/RemoteDesktopRecoveryDialog.cpp
    src/remote/presentation/RemoteFeatureRecoveryDialog.cpp
    src/remote/presentation/WorkspaceMachineMenu.cpp
    src/files/infrastructure/WorkspaceFilesClient.cpp src/files/presentation/WorkspaceFileModel.cpp src/files/presentation/WorkspaceFilesController.cpp
    src/dashboards/presentation/DashboardFilesController.cpp
    src/dashboards/presentation/DashboardFilePreview.cpp
    src/dashboards/presentation/DashboardGitPreview.cpp
    src/remote/infrastructure/RemoteFeatureClient.cpp
    src/remote/infrastructure/RemoteWorkspaceFilesDispatch.cpp
    src/remote/application/RemoteAccessMonitor.cpp
    src/remote/application/RemoteWorkflowMonitor.cpp
    src/shared-ui/presentation/WindowCompositor.cpp
    src/files/presentation/FileToolsController.cpp src/files/presentation/FileToolDialog.cpp
    src/execution/infrastructure/SessionManager.cpp
    ${DOCKPIPE_NATIVE_HOST_SOURCES}
    src/workspace-graph/infrastructure/WorkspaceGraphPage.cpp src/workspace-graph/infrastructure/WorkspaceGraphReader.cpp src/workspace-graph/presentation/WorkspaceGraphNode.cpp
    src/workspace-graph/presentation/WorkspaceGraphView.cpp src/workspace-graph/presentation/WorkspaceGraphWidget.cpp src/workspace-graph/presentation/WorkspaceGraphLayout.cpp
    src/git/presentation/GitCommitQueueModel.cpp src/git/presentation/GitCommitGraphDelegate.cpp src/git/presentation/GitDiffWidget.cpp src/git/presentation/GitCommitPreviewDialog.cpp src/git/presentation/GitHistoryWidget.cpp src/git/presentation/GitRepositoryWidget.cpp src/git/presentation/HostedReviewDialog.cpp src/git/presentation/GitConflictWidget.cpp
    resources/hosted-review/hosted-review.qrc
    src/shared-ui/presentation/LauncherStatusBar.cpp
    src/shared-ui/presentation/ContentDialog.cpp
    src/git/infrastructure/RemoteGitContext.cpp
    src/git/infrastructure/ProjectGitClient.cpp src/remote/infrastructure/RemoteCommand.cpp
    src/files/presentation/ProjectFilesWidget.cpp src/files/presentation/FileExplorerView.cpp src/files/presentation/MarkdownPreview.cpp src/files/presentation/MermaidRenderer.cpp
    src/shared-ui/presentation/Theme.cpp src/shared-ui/presentation/WindowChrome.cpp src/shared-ui/presentation/WindowControlButton.cpp src/execution/domain/Context.cpp
    src/execution/infrastructure/ContextStore.cpp src/catalog/infrastructure/DockpipeChoices.cpp src/catalog/infrastructure/OperatorDockpipeBinary.cpp src/catalog/infrastructure/WorkflowCatalog.cpp src/catalog/domain/WorkflowCatalogData.cpp
    src/shell/infrastructure/LauncherSettings.cpp src/shell/infrastructure/LauncherTranslations.cpp src/browser/integration/LauncherBrowserServices.cpp
    src/shared-ui/presentation/CanvasPanel.cpp src/dashboards/presentation/DashboardWorkspace.cpp src/dashboards/infrastructure/DashboardStore.cpp src/dashboards/presentation/DashboardDock.cpp src/dashboards/presentation/DashboardFilesWidget.cpp
    src/native-desktop/presentation/DesktopWindowWidget.cpp src/packages/presentation/PackageDisplayWidget.cpp src/packages/infrastructure/NativeDisplaySession.cpp src/native-desktop/infrastructure/DesktopApplicationCatalog.cpp src/native-desktop/infrastructure/DesktopBackground.cpp
    src/packages/infrastructure/PackageCommand.cpp src/packages/infrastructure/WorkspacePackageManager.cpp src/packages/application/SurfaceLaunchEnvironment.cpp)
if(WIN32)
    list(APPEND DOCKPIPE_UI_SOURCES src/native-desktop/infrastructure/DesktopAppWindowWin.cpp)
else()
    list(APPEND DOCKPIPE_UI_SOURCES src/native-desktop/infrastructure/DesktopAppWindow.cpp)
endif()
add_executable(dockpipe-workspace-reader src/bootstrap/composition/WorkspaceReaderMain.cpp src/workspace-graph/infrastructure/WorkspaceGraphPage.cpp)
target_link_libraries(dockpipe-workspace-reader PRIVATE Qt6::Core)
add_library(dockpipe-launcher-ui SHARED ${DOCKPIPE_UI_SOURCES})
target_compile_definitions(dockpipe-launcher-ui
    PRIVATE DOCKPIPE_LAUNCHER_UI_BUILD
        DOCKPIPE_DISPLAY_COMPILER_ID="${CMAKE_CXX_COMPILER_ID}"
        DOCKPIPE_DISPLAY_COMPILER_VERSION="${CMAKE_CXX_COMPILER_VERSION}"
    INTERFACE DOCKPIPE_LAUNCHER_UI_USE)
set_target_properties(dockpipe-launcher-ui PROPERTIES WINDOWS_EXPORT_ALL_SYMBOLS ON VERSION 1.0 SOVERSION 1
    BUILD_RPATH_USE_ORIGIN TRUE)
target_include_directories(dockpipe-launcher-ui PUBLIC
    "$<BUILD_INTERFACE:${DOCKPIPE_APP_INCLUDE_DIRECTORIES}>"
    "$<BUILD_INTERFACE:$<TARGET_PROPERTY:dockpipe-syntax,INTERFACE_INCLUDE_DIRECTORIES>>"
    "$<INSTALL_INTERFACE:include/dockpipe-launcher>"
    "$<INSTALL_INTERFACE:include>"
    "$<INSTALL_INTERFACE:include/dockpipe-launcher/syntax>")
target_link_libraries(dockpipe-launcher-ui PUBLIC Qt6::Widgets Qt6::Network ${browser_target} PRIVATE dockpipe-syntax Qt6::Concurrent Qt6::OpenGLWidgets Qt6::QuickWidgets Qt6::WebEngineWidgets)
if(WIN32)
    target_link_libraries(dockpipe-launcher-ui PRIVATE user32 gdi32 advapi32 shell32 ole32)
elseif(APPLE)
    enable_language(OBJCXX)
    target_sources(dockpipe-launcher-ui PRIVATE src/native-desktop/infrastructure/DesktopBackgroundMac.mm)
    set_target_properties(dockpipe-launcher-ui PROPERTIES OBJCXX_STANDARD 17 OBJCXX_STANDARD_REQUIRED ON)
    set_source_files_properties(src/native-desktop/infrastructure/DesktopBackgroundMac.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc")
    target_link_libraries(dockpipe-launcher-ui PRIVATE "-framework AppKit")
    find_library(DOCKPIPE_SCREEN_CAPTURE_KIT ScreenCaptureKit)
    if(DOCKPIPE_SCREEN_CAPTURE_KIT)
        enable_language(OBJCXX)
        target_sources(dockpipe-launcher-ui PRIVATE src/native-desktop/infrastructure/MacWindowCapture.h src/native-desktop/infrastructure/MacWindowCapture.mm)
        set_target_properties(dockpipe-launcher-ui PROPERTIES OBJCXX_STANDARD 17 OBJCXX_STANDARD_REQUIRED ON)
        set_source_files_properties(src/native-desktop/infrastructure/MacWindowCapture.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc")
        target_compile_definitions(dockpipe-launcher-ui PRIVATE DOCKPIPE_MAC_WINDOW_CAPTURE)
        target_link_libraries(dockpipe-launcher-ui PRIVATE "-framework AppKit" "-framework CoreMedia"
            "-framework CoreVideo")
        # Older supported desktop builds must reach the runtime availability
        # message even on an OS that does not ship ScreenCaptureKit at all.
        target_link_options(dockpipe-launcher-ui PRIVATE "SHELL:-weak_framework ScreenCaptureKit")
    endif()
elseif(CMAKE_SYSTEM_NAME STREQUAL "Linux")
    find_package(X11 QUIET)
    find_library(DOCKPIPE_DESKTOP_XCB_LIBRARY xcb)
    if(X11_Xcomposite_FOUND AND X11_Xrender_FOUND AND X11_Xext_FOUND AND DOCKPIPE_DESKTOP_XCB_LIBRARY)
        target_compile_definitions(dockpipe-launcher-ui PUBLIC DOCKPIPE_X11_BILLBOARDS)
        target_link_libraries(dockpipe-launcher-ui PRIVATE X11::X11 X11::Xcomposite X11::Xrender X11::Xext ${DOCKPIPE_DESKTOP_XCB_LIBRARY})
        if(X11_XRes_FOUND)
            target_compile_definitions(dockpipe-launcher-ui PUBLIC DOCKPIPE_X11_RESOURCE_IDENTITIES)
            target_link_libraries(dockpipe-launcher-ui PRIVATE X11::XRes)
        endif()
    endif()
endif()
option(DOCKPIPE_WAYLAND_CAPTURE "Enable consent-based Wayland window sharing through the desktop portal" ON)
if(DOCKPIPE_WAYLAND_CAPTURE AND CMAKE_SYSTEM_NAME STREQUAL "Linux")
    find_package(Qt6 QUIET COMPONENTS DBus)
    if(TARGET Qt6::DBus)
        target_sources(dockpipe-launcher-ui PRIVATE src/native-desktop/infrastructure/PortalWindowCapture.cpp src/native-desktop/infrastructure/DesktopCaptureFrameBuffer.cpp)
        target_compile_definitions(dockpipe-launcher-ui PRIVATE DOCKPIPE_PORTAL_WINDOW_CAPTURE)
        target_link_libraries(dockpipe-launcher-ui PRIVATE Qt6::DBus)
    else()
        message(STATUS "Qt DBus unavailable: Wayland window sharing will report its missing dependency")
    endif()
endif()
if(CMAKE_SYSTEM_NAME STREQUAL "Linux" AND Qt6_VERSION VERSION_LESS "6.4")
    # Qt 6.2 attaches its GL compositor only when a window's backing store is
    # created. QtOpenGLWidgets registers that factory at library load. Loading it
    # later through an optional UI plugin leaves that
    # existing window unable to composite any GL widgets. Retain this small Qt
    # support library at process startup, even without direct symbol references.
    # All workspace implementation remains optional.
    find_package(Qt6 REQUIRED COMPONENTS OpenGLWidgets)
    target_link_libraries(dockpipe-launcher-ui PRIVATE
        "-Wl,--push-state,--no-as-needed" Qt6::OpenGLWidgets "-Wl,--pop-state")
endif()
if(CMAKE_SYSTEM_NAME STREQUAL "Linux" AND CMAKE_CXX_COMPILER_ID STREQUAL "GNU")
    # Compile the common Qt headers once for each target's own definitions.
    set(launcher_precompiled_headers
        <QtCore/QObject>
        <QtCore/QString>
        <QtCore/QJsonObject>
        <QtCore/QTimer>
        <QtWidgets/QWidget>
        <QtWidgets/QApplication>)
    target_precompile_headers(dockpipe-launcher-ui PRIVATE ${launcher_precompiled_headers})
    if(TARGET dockpipe-launcher-objects)
        target_precompile_headers(dockpipe-launcher-objects PRIVATE ${launcher_precompiled_headers})
    endif()
endif()
get_property(launcher_targets DIRECTORY PROPERTY BUILDSYSTEM_TARGETS)
foreach(ui_target IN LISTS launcher_targets)
    if(ui_target STREQUAL "dockpipe-launcher-ui" OR ui_target STREQUAL "dockpipe-build-version"
            OR ui_target STREQUAL "dockpipe-workspace-reader")
        continue()
    endif()
    get_target_property(ui_sources ${ui_target} SOURCES)
    if(ui_sources)
        list(REMOVE_ITEM ui_sources ${DOCKPIPE_UI_SOURCES} ${launcher_editor_sources})
        set_property(TARGET ${ui_target} PROPERTY SOURCES "${ui_sources}")
        target_link_libraries(${ui_target} PRIVATE dockpipe-launcher-ui)
    endif()
endforeach()

# Share the editor implementation with the standalone protocol fixture. Keep
# launcher exports on the objects while leaving the fixture's imports local.
add_library(dockpipe-launcher-editor-objects OBJECT ${launcher_editor_sources})
set_target_properties(dockpipe-launcher-editor-objects PROPERTIES POSITION_INDEPENDENT_CODE ON)
target_include_directories(dockpipe-launcher-editor-objects PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
target_compile_definitions(dockpipe-launcher-editor-objects PRIVATE DOCKPIPE_LAUNCHER_UI_BUILD)
target_link_libraries(dockpipe-launcher-editor-objects PRIVATE Qt6::Widgets dockpipe-syntax)
target_sources(dockpipe-launcher-ui PRIVATE $<TARGET_OBJECTS:dockpipe-launcher-editor-objects>)

# Keep the launcher and test views on one set of objects without exporting
# these implementation types from the installed launcher UI library.
add_library(dockpipe-observability-views STATIC
    src/observability/presentation/ExecutionExplorer.cpp
    src/observability/presentation/WorkflowRunInspector.cpp
    src/observability/presentation/WorkflowRunStateDelegate.cpp
    src/observability/presentation/SystemProcessInspector.cpp
    src/observability/presentation/ExecutionMetricChart.cpp
    src/observability/presentation/SystemResourceOverview.cpp
    src/observability/presentation/ResourceCanvas.cpp
    src/observability/presentation/ResourceLinkItem.cpp)
target_link_libraries(dockpipe-observability-views PRIVATE dockpipe-launcher-ui Qt6::Widgets)
add_library(dockpipe-git-views STATIC
    src/git/presentation/ProjectGitWidget.cpp
    src/git/infrastructure/RemoteGitContextWidget.cpp)
target_link_libraries(dockpipe-git-views PRIVATE dockpipe-launcher-ui Qt6::Widgets)

add_library(dockpipe-dashboard-tour STATIC src/dashboards/presentation/DashboardTourDialog.cpp)
target_link_libraries(dockpipe-dashboard-tour PRIVATE dockpipe-launcher-ui Qt6::Widgets)

target_link_libraries(dockpipe-launcher PRIVATE
    dockpipe-observability-views dockpipe-git-views dockpipe-dashboard-widgets
    dockpipe-dashboard-tour dockpipe-dashboard-pages)

# Compile the Qt Core terminal transport once. HostBrowser embeds these objects
# so the installed launcher SDK keeps its existing static library boundary.
add_library(dockpipe-terminal-launch-objects OBJECT
    src/terminal/infrastructure/TerminalHostLaunch.cpp
    src/terminal/infrastructure/NativeTerminalLaunch.cpp)
set_target_properties(dockpipe-terminal-launch-objects PROPERTIES AUTOMOC OFF AUTOUIC OFF)
target_link_libraries(dockpipe-terminal-launch-objects PRIVATE Qt6::Core)

add_library(dockpipe-terminal-session-objects OBJECT src/terminal/infrastructure/TerminalSession.cpp)
set_target_properties(dockpipe-terminal-session-objects PROPERTIES AUTOMOC OFF AUTOUIC OFF)
target_link_libraries(dockpipe-terminal-session-objects PRIVATE Qt6::Core)
# Use a named moc object so HostBrowser keeps unique archive member names.
qt_wrap_cpp(terminal_session_moc src/terminal/infrastructure/TerminalSession.h
    TARGET dockpipe-terminal-session-objects)
target_sources(dockpipe-terminal-session-objects PRIVATE ${terminal_session_moc})
if(WIN32)
    target_sources(dockpipe-terminal-session-objects PRIVATE src/terminal/infrastructure/TerminalSessionWin.cpp)
endif()

find_package(Threads REQUIRED)
add_executable(dockpipe-terminal-host
    src/bootstrap/composition/TerminalHostMain.cpp
    src/terminal/infrastructure/NativeTerminalProvider.cpp)
target_link_libraries(dockpipe-terminal-host PRIVATE
    dockpipe-terminal-session-objects dockpipe-terminal-launch-objects Qt6::Core Threads::Threads)
if(APPLE)
    target_link_libraries(dockpipe-terminal-host PRIVATE proc)
endif()

# Ordinary desktop browsing has no dependency on any optional workspace package.
add_library(dockpipe-browser STATIC
    src/browser/infrastructure/BrowserNetworkTrust.cpp
    src/browser/infrastructure/BrowserNetworkHost.cpp
    src/browser/infrastructure/BrowserNetworkContext.cpp
    src/browser/presentation/RemoteBrowserWidget.cpp
    src/browser/integration/WebMermaidRenderer.cpp src/browser/integration/WebMermaidRenderer.h mermaid.qrc
    $<TARGET_OBJECTS:dockpipe-terminal-launch-objects>
    $<TARGET_OBJECTS:dockpipe-terminal-session-objects>
    src/terminal/infrastructure/ManagedTerminalSession.cpp src/terminal/infrastructure/RemoteTerminalSession.cpp src/terminal/infrastructure/TerminalShellCatalog.cpp src/terminal/application/TerminalHub.cpp src/terminal/presentation/TerminalWidget.cpp src/terminal/presentation/TerminalBridge.h src/terminal/infrastructure/TerminalPreferences.cpp src/terminal/presentation/TerminalSettingsDialog.cpp
    src/terminal/presentation/SendInputWidget.cpp terminal.qrc)
target_include_directories(dockpipe-browser PUBLIC
    "$<BUILD_INTERFACE:${DOCKPIPE_APP_INCLUDE_DIRECTORIES}>"
    "$<INSTALL_INTERFACE:include/dockpipe-launcher>"
    "$<INSTALL_INTERFACE:include>")
target_link_libraries(dockpipe-browser PUBLIC Qt6::WebEngineWidgets Qt6::PrintSupport Qt6::WebChannel dockpipe-launcher-ui)
if(CMAKE_SYSTEM_NAME STREQUAL "Linux")
    if(DOCKPIPE_BROWSER_SDK_HAS_ISOLATED_SESSIONS)
        target_compile_definitions(dockpipe-browser PRIVATE DOCKPIPE_BROWSER_SDK_HAS_ISOLATED_SESSIONS)
    endif()
    find_package(X11 REQUIRED)
    target_link_libraries(dockpipe-browser PRIVATE X11::X11)
endif()
include(cmake/LauncherSDK.cmake)
if(APPLE)
    target_link_libraries(dockpipe-browser PRIVATE proc)
endif()

add_library(dockpipe-dashboard-widgets STATIC
    src/dashboards/presentation/DashboardWidgetFactory.cpp
    src/dashboards/presentation/DashboardWidgetSurface.h
    src/dashboards/presentation/DashboardMachineContext.cpp
    src/dashboards/presentation/DashboardWidgetViews.cpp
    src/dashboards/presentation/DashboardLogWidget.cpp)
target_link_libraries(dockpipe-dashboard-widgets PRIVATE
    dockpipe-git-views dockpipe-observability-views dockpipe-browser dockpipe-launcher-ui Qt6::Widgets)

# The launcher and dashboard fixtures use the same page implementations.
add_library(dockpipe-dashboard-pages OBJECT
    src/dashboards/presentation/DashboardPage.cpp
    src/dashboards/presentation/DashboardPageMachineContext.cpp
    src/dashboards/presentation/DashboardSettingsDialog.cpp
    src/dashboards/presentation/DashboardAppsDialog.cpp
    src/dashboards/presentation/DashboardRepositoryPanel.cpp)
target_link_libraries(dockpipe-dashboard-pages PRIVATE
    dockpipe-dashboard-widgets dockpipe-browser dockpipe-launcher-ui Qt6::Widgets Qt6::Concurrent)

foreach(browser_host dockpipe-launcher dockpipe-launcher-objects pairing-access-test remote-launcher-test workflow-workspace-test session-notification-test)
    if(TARGET ${browser_host})
        target_link_libraries(${browser_host} PRIVATE dockpipe-browser)
    endif()
endforeach()

if(BUILD_TESTING)
    find_package(Qt6 REQUIRED COMPONENTS Test)

    # Share the standalone command adapter and its Qt metadata across test executables.
    # The launcher UI compiles its own copy with the Windows DLL export definitions.
    add_library(dockpipe-remote-command-test-objects OBJECT
        src/remote/infrastructure/RemoteCommand.cpp)
    target_link_libraries(dockpipe-remote-command-test-objects PRIVATE Qt6::Core)

    add_executable(environments-page-test tests/EnvironmentsPageTest.cpp
        src/environments/infrastructure/EnvironmentDefinitionsClient.cpp
        src/environments/presentation/EnvironmentsPage.cpp
        src/environments/presentation/AccessMatrixDialog.cpp)
    target_link_libraries(environments-page-test PRIVATE
        Qt6::Concurrent
        dockpipe-observability-views dockpipe-launcher-ui Qt6::Widgets Qt6::Test)
    add_test(NAME environments-page COMMAND environments-page-test)
    set_tests_properties(environments-page PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_executable(native-host-connection-test tests/NativeHostConnectionTest.cpp)
    target_link_libraries(native-host-connection-test PRIVATE dockpipe-browser Qt6::Test)
    add_test(NAME native-host-connection COMMAND native-host-connection-test)
    set_tests_properties(native-host-connection PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 20)

    add_executable(remote-command-budget-test tests/RemoteCommandBudgetTest.cpp)
    target_include_directories(remote-command-budget-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(remote-command-budget-test PRIVATE
        dockpipe-remote-command-test-objects Qt6::Core Qt6::Test)
    add_test(NAME remote-command-budget COMMAND remote-command-budget-test)
    set_tests_properties(remote-command-budget PROPERTIES TIMEOUT 15)

    qt_add_executable(desktop-permissions-widget-test tests/DesktopPermissionsWidgetTest.cpp)
    target_include_directories(desktop-permissions-widget-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(desktop-permissions-widget-test PRIVATE dockpipe-desktop-permissions Qt6::Widgets Qt6::Test)
    add_test(NAME desktop-permissions-widget COMMAND desktop-permissions-widget-test)
    set_tests_properties(desktop-permissions-widget PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 15)

    add_executable(qualification-workflow-launch-test tests/QualificationWorkflowLaunchTest.cpp
        src/qualification/application/QualificationWorkflowLaunch.cpp src/catalog/presentation/WorkflowLaunchDialog.cpp)
    target_include_directories(qualification-workflow-launch-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(qualification-workflow-launch-test PRIVATE dockpipe-launcher-ui Qt6::Widgets Qt6::Test)
    add_test(NAME qualification-workflow-launch COMMAND qualification-workflow-launch-test)
    set_tests_properties(qualification-workflow-launch PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_executable(package-native-display-harness tests/PackageDisplayHarness.cpp)
    target_link_libraries(package-native-display-harness PRIVATE dockpipe-launcher-ui Qt6::Widgets)

    add_executable(native-display-session-test tests/NativeDisplaySessionTest.cpp src/packages/infrastructure/NativeDisplaySession.cpp)
    target_include_directories(native-display-session-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(native-display-session-test PRIVATE Qt6::Widgets Qt6::Test)
    add_test(NAME native-display-session COMMAND native-display-session-test)
    set_tests_properties(native-display-session PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 15)

    add_executable(package-native-display-test tests/PackageDisplayTest.cpp)
    target_link_libraries(package-native-display-test PRIVATE dockpipe-launcher-ui Qt6::Widgets Qt6::Test)
    add_test(NAME package-native-display COMMAND package-native-display-test)
    set_tests_properties(package-native-display PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    # Run the main-window gestures without a shell or a provider installation.
    add_executable(package-navigation-test tests/NavigationMain.cpp tests/PackageNavigationTest.cpp)
    target_include_directories(package-navigation-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    if(TARGET dockpipe-launcher-objects)
        target_sources(package-navigation-test PRIVATE
            ${workflow_workspace_test_terminal} ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
        target_link_libraries(package-navigation-test PRIVATE dockpipe-launcher-objects)
        add_dependencies(workflow-workspace-test package-navigation-test)
    else()
        set(navigation_sources ${DOCKPIPE_APP_SOURCES})
        # This target is created after the shared UI source split. Compiling
        # those classes again would generate definitions for DLL imports.
        list(REMOVE_ITEM navigation_sources
            src/bootstrap/composition/main.cpp ${DOCKPIPE_UI_SOURCES} ${launcher_editor_sources})
        target_sources(package-navigation-test PRIVATE ${navigation_sources})
        target_link_libraries(package-navigation-test PRIVATE
            dockpipe-launcher-ui dockpipe-observability-views dockpipe-git-views
            dockpipe-dashboard-widgets dockpipe-dashboard-tour)
    endif()
    target_link_libraries(package-navigation-test PRIVATE
        dockpipe-dashboard-pages dockpipe-desktop-permissions dockpipe-native-worker-host
        dockpipe-syntax dockpipe-browser Qt6::Widgets Qt6::Network Qt6::Concurrent Qt6::Test)
    foreach(route sidebar keyboard compact view)
        add_test(NAME package-navigation-${route} COMMAND package-navigation-test --package-route=${route})
        set_tests_properties(package-navigation-${route} PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45)
        if(WIN32)
            # Each route starts the same GUI executable as both launcher and
            # catalog responder. Keep other CTest targets parallel.
            set_property(TEST package-navigation-${route} PROPERTY RESOURCE_LOCK package_navigation_launcher)
            set_property(TEST package-navigation-${route} APPEND PROPERTY ENVIRONMENT "QT_FORCE_STDERR_LOGGING=1")
        endif()
    endforeach()

    add_executable(package-surface-test tests/PackageSurfaceTest.cpp src/packages/presentation/PackageSurfacePage.cpp)
    target_include_directories(package-surface-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(package-surface-test PRIVATE dockpipe-launcher-ui Qt6::Widgets Qt6::Test)
    if(WIN32)
        add_test(NAME package-surface COMMAND package-surface-test
            -o "${CMAKE_CURRENT_BINARY_DIR}/native-package-surface-results.txt,txt")
    else()
        add_test(NAME package-surface COMMAND package-surface-test)
    endif()
    set_tests_properties(package-surface PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45)

    add_executable(terminal-preferences-test tests/TerminalPreferencesTest.cpp)
    target_link_libraries(terminal-preferences-test PRIVATE dockpipe-browser Qt6::Test)
    add_test(NAME terminal-preferences COMMAND terminal-preferences-test)
    set_tests_properties(terminal-preferences PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(terminal-shell-catalog-test tests/TerminalShellCatalogTest.cpp src/terminal/infrastructure/TerminalShellCatalog.cpp)
    target_include_directories(terminal-shell-catalog-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(terminal-shell-catalog-test PRIVATE Qt6::Test Qt6::Core)
    add_test(NAME terminal-shell-catalog COMMAND terminal-shell-catalog-test)
    set_tests_properties(terminal-shell-catalog PROPERTIES TIMEOUT 30)
    add_executable(terminal-host-launch-test tests/TerminalHostLaunchTest.cpp)
    target_include_directories(terminal-host-launch-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(terminal-host-launch-test PRIVATE dockpipe-terminal-launch-objects Qt6::Test Qt6::Core)
    add_test(NAME terminal-host-launch COMMAND terminal-host-launch-test)
    set_tests_properties(terminal-host-launch PROPERTIES TIMEOUT 45)
    add_executable(terminal-session-test tests/TerminalSessionTest.cpp)
    target_include_directories(terminal-session-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(terminal-session-test PRIVATE
        dockpipe-terminal-session-objects dockpipe-terminal-launch-objects Qt6::Test Qt6::Core)
    if(APPLE)
        target_link_libraries(terminal-session-test PRIVATE proc)
    endif()
    add_test(NAME terminal-session COMMAND terminal-session-test)
    set_tests_properties(terminal-session PROPERTIES TIMEOUT 60)
    if(WIN32)
        add_executable(terminal-session-win-test tests/TerminalSessionWinTest.cpp)
        target_include_directories(terminal-session-win-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
        target_link_libraries(terminal-session-win-test PRIVATE
            dockpipe-terminal-session-objects dockpipe-terminal-launch-objects Qt6::Test Qt6::Core)
        add_test(NAME terminal-session-win COMMAND terminal-session-win-test
            -o "${CMAKE_CURRENT_BINARY_DIR}/native-terminal-session-results.txt,txt")
        set_tests_properties(terminal-session-win PROPERTIES TIMEOUT 60)
    endif()
    add_executable(terminal-widget-test tests/TerminalWidgetTest.cpp
        src/shell/presentation/WorkspaceSplitView.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(terminal-widget-test PRIVATE dockpipe-browser Qt6::Test)
    if(WIN32)
        # The qualification workflow captures Qt output from GUI processes
        # through native-*-results.txt even when CTest stops on a failure.
        add_test(NAME terminal-widget COMMAND terminal-widget-test
            -o "${CMAKE_CURRENT_BINARY_DIR}/native-terminal-widget-results.txt,txt")
    else()
        add_test(NAME terminal-widget COMMAND terminal-widget-test)
    endif()
    # This test measures UI heartbeat and idle CPU during controlled terminal output.
    set_tests_properties(terminal-widget PROPERTIES TIMEOUT 45 RUN_SERIAL TRUE)
    if(APPLE)
        set_tests_properties(terminal-widget PROPERTIES ENVIRONMENT "QTWEBENGINE_CHROMIUM_FLAGS=--disable-gpu")
        if(CMAKE_OSX_ARCHITECTURES STREQUAL "x86_64" AND "$ENV{GITHUB_ACTIONS}" STREQUAL "true")
            # On Intel macOS CI, promoting the test executable to a foreground app
            # blocks Cocoa on the first Dock icon lookup. Keep native windows.
            set_property(TEST terminal-widget APPEND PROPERTY ENVIRONMENT
                "QT_MAC_DISABLE_FOREGROUND_APPLICATION_TRANSFORM=1")
        endif()
    endif()
    set_property(TEST terminal-widget APPEND PROPERTY ENVIRONMENT "DOCKPIPE_TEST_REQUIRE_SPLIT_SESSION=1")
    add_executable(window-controls-test tests/WindowControlsTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(window-controls-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME window-controls COMMAND window-controls-test)
    set_tests_properties(window-controls PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_executable(dashboard-workspace-test tests/DashboardWorkspaceTest.cpp)
    target_link_libraries(dashboard-workspace-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME dashboard-workspace COMMAND dashboard-workspace-test)
    set_tests_properties(dashboard-workspace PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(dashboard-dock-test tests/DashboardDockTest.cpp)
    target_link_libraries(dashboard-dock-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME dashboard-dock COMMAND dashboard-dock-test)
    set_tests_properties(dashboard-dock PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(dashboard-performance-test tests/DashboardPerformanceTest.cpp)
    target_link_libraries(dashboard-performance-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME dashboard-performance COMMAND dashboard-performance-test)
    # The event-loop latency budget requires the test process to run alone.
    set_tests_properties(dashboard-performance PROPERTIES
        ENVIRONMENT "QT_QPA_PLATFORM=offscreen"
        TIMEOUT 45
        RUN_SERIAL TRUE)
    add_executable(desktop-application-catalog-test tests/DesktopApplicationCatalogTest.cpp)
    target_link_libraries(desktop-application-catalog-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME desktop-application-catalog COMMAND desktop-application-catalog-test)
    set_tests_properties(desktop-application-catalog PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(dashboard-store-test tests/DashboardStoreTest.cpp)
    target_link_libraries(dashboard-store-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME dashboard-store COMMAND dashboard-store-test)
    set_tests_properties(dashboard-store PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30 SKIP_RETURN_CODE 77)
    add_executable(dashboard-widgets-test tests/DashboardWidgetFactoryTest.cpp)
    target_link_libraries(dashboard-widgets-test PRIVATE
        dockpipe-dashboard-widgets dockpipe-browser dockpipe-launcher-ui Qt6::Test)
    add_test(NAME dashboard-widgets COMMAND dashboard-widgets-test)
    set_tests_properties(dashboard-widgets PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(launcher-status-bar-test tests/LauncherStatusBarTest.cpp)
    target_link_libraries(launcher-status-bar-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME launcher-status-bar COMMAND launcher-status-bar-test)
    set_tests_properties(launcher-status-bar PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 15)
    add_executable(dashboard-files-test tests/DashboardFilesWidgetTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(dashboard-files-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME dashboard-files COMMAND dashboard-files-test)
    set_tests_properties(dashboard-files PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_executable(desktop-background-test tests/DesktopBackgroundTest.cpp)
    target_link_libraries(desktop-background-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME desktop-background COMMAND desktop-background-test)
    set_tests_properties(desktop-background PROPERTIES TIMEOUT 15)

    add_executable(dashboard-tour-test tests/DashboardTourDialogTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(dashboard-tour-test PRIVATE dockpipe-dashboard-tour dockpipe-launcher-ui Qt6::Test)
    add_test(NAME dashboard-tour COMMAND dashboard-tour-test)
    set_tests_properties(dashboard-tour PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_library(workflow-editor-test-support STATIC
        src/workflows/presentation/WorkflowEditorWidget.cpp
        src/workflows/presentation/WorkflowCanvas.cpp
        src/workflows/application/WorkflowScriptPath.cpp)
    target_include_directories(workflow-editor-test-support PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(workflow-editor-test-support PRIVATE dockpipe-launcher-ui Qt6::Widgets)
    target_link_libraries(workflow-studio-test PRIVATE workflow-editor-test-support)

    add_executable(resource-canvas-layout-test tests/ResourceCanvasLayoutTest.cpp)
    target_link_libraries(resource-canvas-layout-test PRIVATE
        dockpipe-observability-views workflow-editor-test-support dockpipe-launcher-ui Qt6::Widgets Qt6::Test)
    add_test(NAME resource-canvas-layout COMMAND resource-canvas-layout-test)
    set_tests_properties(resource-canvas-layout PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_library(dashboard-workflow-test-objects OBJECT
        src/dashboards/presentation/DashboardWorkflowView.cpp)
    target_link_libraries(dashboard-workflow-test-objects
        PUBLIC workflow-editor-test-support
        PRIVATE dockpipe-observability-views dockpipe-browser Qt6::Test Qt6::Concurrent)

    add_executable(dashboard-page-test tests/DashboardPageTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(dashboard-page-test PRIVATE
        dockpipe-dashboard-pages dashboard-workflow-test-objects dockpipe-dashboard-widgets dockpipe-dashboard-tour
        dockpipe-browser dockpipe-launcher-ui Qt6::Test Qt6::Concurrent)
    if(CMAKE_SYSTEM_NAME STREQUAL "Linux" AND X11_Xcomposite_FOUND AND X11_Xrender_FOUND AND DOCKPIPE_DESKTOP_XCB_LIBRARY)
        target_link_libraries(dashboard-page-test PRIVATE X11::X11)
    endif()
    add_test(NAME dashboard-file-views COMMAND dashboard-page-test fileScopesAndCanvasProjectPicker)
    set_tests_properties(dashboard-file-views PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_test(NAME dashboard-package-widget COMMAND dashboard-page-test restoresPackageWidgetWithoutStartingWork)
    set_tests_properties(dashboard-package-widget PROPERTIES
        ENVIRONMENT "QT_QPA_PLATFORM=offscreen;DOCKPIPE_TEST_REQUIRE_PACKAGE_WIDGET=1" TIMEOUT 30)
    add_test(NAME dashboard-page COMMAND dashboard-page-test)
    set_tests_properties(dashboard-page PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45)
    if(WIN32)
        # The offscreen Browser tear-out fixture does not own a D3D surface.
        set_property(TEST dashboard-page APPEND PROPERTY ENVIRONMENT
            "QTWEBENGINE_CHROMIUM_FLAGS=--disable-gpu")
    endif()
    add_executable(content-dialog-test tests/ContentDialogTest.cpp)
    target_link_libraries(content-dialog-test PRIVATE dockpipe-launcher-ui Qt6::Widgets Qt6::Test)
    add_test(NAME content-dialog COMMAND content-dialog-test)
    set_tests_properties(content-dialog PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(prompt-dialog-test tests/PromptDialogTest.cpp src/shell/presentation/PromptDialog.cpp)
    target_link_libraries(prompt-dialog-test PRIVATE dockpipe-launcher-ui Qt6::Concurrent Qt6::Widgets Qt6::Test)
    add_test(NAME prompt-dialog COMMAND prompt-dialog-test)
    set_tests_properties(prompt-dialog PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(content-form-dialogs-test tests/ContentFormDialogsTest.cpp
        src/execution/presentation/EditContextDialog.cpp src/execution/presentation/RemoteRunDialog.cpp)
    target_link_libraries(content-form-dialogs-test PRIVATE
        dockpipe-browser dockpipe-launcher-ui Qt6::Widgets Qt6::Test)
    add_test(NAME content-form-dialogs COMMAND content-form-dialogs-test)
    set_tests_properties(content-form-dialogs PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(operation-feedback-test tests/OperationFeedbackTest.cpp)
    target_link_libraries(operation-feedback-test PRIVATE Qt6::Widgets Qt6::Test)
    add_test(NAME operation-feedback COMMAND operation-feedback-test)
    set_tests_properties(operation-feedback PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(dashboard-browser-performance-test tests/DashboardBrowserPerformanceTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(dashboard-browser-performance-test PRIVATE
        dockpipe-dashboard-widgets dockpipe-browser dockpipe-launcher-ui Qt6::Test)
    add_test(NAME dashboard-browser-performance COMMAND dashboard-browser-performance-test)
    set_tests_properties(dashboard-browser-performance PROPERTIES
        ENVIRONMENT "QT_QPA_PLATFORM=offscreen"
        TIMEOUT 45
        RUN_SERIAL TRUE)
    add_executable(desktop-window-widget-test tests/DesktopWindowWidgetTest.cpp)
    target_link_libraries(desktop-window-widget-test PRIVATE dockpipe-launcher-ui)
    add_test(NAME desktop-window-widget COMMAND desktop-window-widget-test)
    set_tests_properties(desktop-window-widget PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    if(CMAKE_SYSTEM_NAME STREQUAL "Linux" AND X11_Xcomposite_FOUND AND X11_Xrender_FOUND
            AND X11_Xext_FOUND AND DOCKPIPE_DESKTOP_XCB_LIBRARY)
        # A host-owned window fixture; optional package test implementations stay external.
        add_executable(desktop-window-fixture tests/DesktopWindowFixture.cpp)
        target_link_libraries(desktop-window-fixture PRIVATE Qt6::Widgets)
        add_dependencies(desktop-window-widget-test desktop-window-fixture)
        add_dependencies(dashboard-page-test desktop-window-fixture)
    endif()
    if(WIN32)
        # Hosted Windows runners are administrators. Exercise embedding with the
        # same unelevated identity required of real target applications.
        add_executable(windows-test-launcher tests/WindowsTestLauncher.cpp)
        set_target_properties(windows-test-launcher PROPERTIES AUTOMOC OFF AUTORCC OFF AUTOUIC OFF)
        target_link_libraries(windows-test-launcher PRIVATE advapi32 user32)
        add_test(NAME windows-test-launcher COMMAND windows-test-launcher --self-test)
        set_tests_properties(windows-test-launcher PROPERTIES TIMEOUT 45)
        add_executable(desktop-app-window-win-test tests/DesktopAppWindowWinTest.cpp)
        add_dependencies(desktop-app-window-win-test windows-test-launcher)
        target_link_libraries(desktop-app-window-win-test PRIVATE dockpipe-launcher-ui user32 advapi32)
        add_test(NAME desktop-app-window-win
            COMMAND windows-test-launcher $<TARGET_FILE:desktop-app-window-win-test>)
        # Preserve the test's 45-second execution budget and allow bounded cleanup.
        set_tests_properties(desktop-app-window-win PROPERTIES TIMEOUT 50 SKIP_RETURN_CODE 77)
    elseif(DOCKPIPE_WAYLAND_CAPTURE AND CMAKE_SYSTEM_NAME STREQUAL "Linux" AND TARGET Qt6::DBus)
        add_executable(desktop-capture-frame-buffer-test tests/DesktopCaptureFrameBufferTest.cpp)
        target_link_libraries(desktop-capture-frame-buffer-test PRIVATE dockpipe-launcher-ui Qt6::Test)
        add_test(NAME desktop-capture-frame-buffer COMMAND desktop-capture-frame-buffer-test)
        set_tests_properties(desktop-capture-frame-buffer PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
        add_executable(portal-window-capture-test tests/PortalWindowCaptureTest.cpp)
        target_link_libraries(portal-window-capture-test PRIVATE dockpipe-launcher-ui Qt6::DBus Qt6::Test)
        add_test(NAME portal-window-capture COMMAND portal-window-capture-test)
        set_tests_properties(portal-window-capture PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45 SKIP_RETURN_CODE 77)
    endif()
    add_executable(browser-preferences-test tests/BrowserPreferencesTest.cpp)
    target_link_libraries(browser-preferences-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME browser-preferences COMMAND browser-preferences-test)
    set_tests_properties(browser-preferences PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(browser-link-router-test tests/BrowserLinkRouterTest.cpp)
    target_link_libraries(browser-link-router-test PRIVATE dockpipe-launcher-ui)
    add_test(NAME browser-link-router COMMAND browser-link-router-test)
    set_tests_properties(browser-link-router PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30 SKIP_RETURN_CODE 77)
    add_executable(browser-settings-dialog-test tests/BrowserSettingsDialogTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(browser-settings-dialog-test PRIVATE dockpipe-browser Qt6::Test)
    add_test(NAME browser-settings-dialog COMMAND browser-settings-dialog-test)
    set_tests_properties(browser-settings-dialog PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(browser-test tests/BrowserTest.cpp)
    target_link_libraries(browser-test PRIVATE dockpipe-browser Qt6::Network Qt6::Test)
    add_executable(browser-annotations-test tests/BrowserAnnotationDialogTest.cpp)
    target_link_libraries(browser-annotations-test PRIVATE dockpipe-browser Qt6::Test)
    add_test(NAME browser-annotations COMMAND browser-annotations-test)
    set_tests_properties(browser-annotations PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(browser-extensions-test tests/BrowserExtensionsTest.cpp)
    target_link_libraries(browser-extensions-test PRIVATE dockpipe-browser)
    add_test(NAME browser-extensions COMMAND browser-extensions-test)
    set_tests_properties(browser-extensions PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 60)
    add_test(NAME browser COMMAND browser-test)
    # The offscreen platform has no native GL context. Keep these lifecycle
    # tests on the software renderer without changing the product renderer.
    set_tests_properties(browser PROPERTIES ENVIRONMENT
        "QT_QPA_PLATFORM=offscreen;QT_QUICK_BACKEND=software;QTWEBENGINE_CHROMIUM_FLAGS=--disable-gpu" TIMEOUT 60)
endif()

set_target_properties(dockpipe-launcher PROPERTIES BUILD_RPATH_USE_ORIGIN TRUE INSTALL_RPATH "$ORIGIN;$ORIGIN/../lib/dockpipe")
if(DOCKPIPE_BROWSER_ABI_PROFILE STREQUAL "flatpak-kde-6.10")
    # Flatpak stages the CMake build outputs directly in /app/libexec/dockpipe.
    # Link to the deployed layout so builds from different SDK paths can be compared.
    set_target_properties(dockpipe-launcher dockpipe-launcher-ui PROPERTIES
        BUILD_WITH_INSTALL_RPATH TRUE
        INSTALL_RPATH "$ORIGIN;/app/lib;/app/lib/${CMAKE_LIBRARY_ARCHITECTURE}")
elseif(UNIX AND NOT APPLE)
    set_property(TARGET dockpipe-launcher APPEND PROPERTY BUILD_RPATH "$ORIGIN/../lib/dockpipe")
endif()

if(BUILD_TESTING)
    add_library(workspace-package-fixture MODULE tests/WorkspacePackageFixture.cpp)
    target_link_libraries(workspace-package-fixture PRIVATE dockpipe-launcher-ui)
    set_target_properties(workspace-package-fixture PROPERTIES OUTPUT_NAME dockpipe-cockpit
        SUFFIX "${CMAKE_SHARED_LIBRARY_SUFFIX}"
        LIBRARY_OUTPUT_DIRECTORY "${CMAKE_CURRENT_BINARY_DIR}/workspace-fixture/ui"
        RUNTIME_OUTPUT_DIRECTORY "${CMAKE_CURRENT_BINARY_DIR}/workspace-fixture/ui")
    add_library(launcher-settings-test-objects OBJECT src/shell/presentation/SettingsDialog.cpp)
    target_link_libraries(launcher-settings-test-objects PRIVATE dockpipe-launcher-ui)

    add_library(remote-security-test-objects OBJECT src/remote/presentation/RemoteSecurityWidget.cpp)
    target_link_libraries(remote-security-test-objects PRIVATE dockpipe-launcher-ui)

    add_executable(workspace-package-test tests/WorkspacePackageTest.cpp)
    target_link_libraries(workspace-package-test PRIVATE
        launcher-settings-test-objects remote-security-test-objects dockpipe-launcher-ui)
    if(APPLE)
        target_link_libraries(workspace-package-test PRIVATE dockpipe-desktop-permissions)
    endif()
    add_dependencies(workspace-package-test workspace-package-fixture)
    add_test(NAME workspace-package COMMAND workspace-package-test)
    set_tests_properties(workspace-package PROPERTIES ENVIRONMENT
        "QT_QPA_PLATFORM=offscreen;DOCKPIPE_WORKSPACE_PACKAGE=${CMAKE_CURRENT_BINARY_DIR}/workspace-fixture"
        TIMEOUT 30 SKIP_RETURN_CODE 77)
    add_executable(workspace-package-manager-test tests/WorkspacePackageManagerTest.cpp)
    target_link_libraries(workspace-package-manager-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_dependencies(workspace-package-manager-test workspace-package-fixture)
    add_test(NAME workspace-package-manager COMMAND workspace-package-manager-test)
    set_tests_properties(workspace-package-manager PROPERTIES ENVIRONMENT
        "QT_QPA_PLATFORM=offscreen;DOCKPIPE_WORKSPACE_PACKAGE=${CMAKE_CURRENT_BINARY_DIR}/workspace-fixture"
        TIMEOUT 30)
    add_executable(web-mermaid-renderer-test tests/WebMermaidRendererTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(web-mermaid-renderer-test PRIVATE dockpipe-browser Qt6::Test)
    add_test(NAME web-mermaid-renderer COMMAND web-mermaid-renderer-test)
    set_tests_properties(web-mermaid-renderer PROPERTIES ENVIRONMENT
        "QT_QPA_PLATFORM=offscreen;QTWEBENGINE_CHROMIUM_FLAGS=--disable-gpu" TIMEOUT 120)
    add_executable(file-tools-test tests/FileToolsTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(file-tools-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME file-tools COMMAND file-tools-test)
    set_tests_properties(file-tools PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(pipelang-editor-test tests/PipeLangEditorTest.cpp
        src/shared-ui/presentation/ContentDialog.cpp
        $<TARGET_OBJECTS:dockpipe-launcher-editor-objects>)
    target_include_directories(pipelang-editor-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_compile_definitions(pipelang-editor-test PRIVATE DOCKPIPE_LAUNCHER_UI_LIBRARY
        DOCKPIPE_LSP_FIXTURE="${CMAKE_CURRENT_SOURCE_DIR}/tests/fixtures/pipelang-protocol-server.js")
    target_link_libraries(pipelang-editor-test PRIVATE Qt6::Widgets Qt6::Test dockpipe-syntax)
    add_test(NAME pipelang-editor COMMAND pipelang-editor-test)
    set_tests_properties(pipelang-editor PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 90)
    add_executable(file-editor-workspace-test tests/FileEditorWorkspaceTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(file-editor-workspace-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME file-editor-workspace COMMAND file-editor-workspace-test)
    set_tests_properties(file-editor-workspace PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(project-files-tabs-test tests/ProjectFilesTabsTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(project-files-tabs-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_test(NAME project-files-tabs COMMAND project-files-tabs-test)
    set_tests_properties(project-files-tabs PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(project-files-markdown-test tests/ProjectFilesMarkdownTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(project-files-markdown-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    if(WIN32)
        add_test(NAME project-files-markdown COMMAND project-files-markdown-test
            -o "${CMAKE_CURRENT_BINARY_DIR}/native-project-files-markdown-results.txt,txt")
    else()
        add_test(NAME project-files-markdown COMMAND project-files-markdown-test)
    endif()
    set_tests_properties(project-files-markdown PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(workspace-graph-layout-test tests/WorkspaceGraphLayoutTest.cpp src/workspace-graph/presentation/WorkspaceGraphLayout.cpp)
    target_include_directories(workspace-graph-layout-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(workspace-graph-layout-test PRIVATE Qt6::Core Qt6::Gui)
    add_test(NAME workspace-graph-layout COMMAND workspace-graph-layout-test)
    set_tests_properties(workspace-graph-layout PROPERTIES TIMEOUT 10)
    add_executable(project-files-graph-test tests/ProjectFilesGraphTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(project-files-graph-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    add_dependencies(project-files-graph-test dockpipe-workspace-reader)
    add_test(NAME project-files-graph COMMAND project-files-graph-test)
    set_tests_properties(project-files-graph PROPERTIES ENVIRONMENT
        "QT_QPA_PLATFORM=offscreen;DOCKPIPE_WORKSPACE_READER=$<TARGET_FILE:dockpipe-workspace-reader>"
        TIMEOUT 45)
    add_executable(dashboard-preview-test tests/DashboardPreviewTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(dashboard-preview-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    if(WIN32)
        add_test(NAME dashboard-previews COMMAND dashboard-preview-test
            -o "${CMAKE_CURRENT_BINARY_DIR}/native-dashboard-previews-results.txt,txt")
    else()
        add_test(NAME dashboard-previews COMMAND dashboard-preview-test)
    endif()
    set_tests_properties(dashboard-previews PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_executable(dashboard-workflow-view-test tests/DashboardWorkflowViewTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(dashboard-workflow-view-test PRIVATE
        dashboard-workflow-test-objects dockpipe-browser Qt6::Test Qt6::Concurrent)
    add_test(NAME dashboard-workflow-view COMMAND dashboard-workflow-view-test)
    set_tests_properties(dashboard-workflow-view PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_executable(dashboard-canvas-tools-test tests/DashboardCanvasToolsTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(dashboard-canvas-tools-test PRIVATE
        dockpipe-dashboard-pages dashboard-workflow-test-objects dockpipe-dashboard-widgets dockpipe-dashboard-tour
        dockpipe-browser Qt6::Test Qt6::Concurrent)
    if(APPLE)
        target_link_libraries(dashboard-canvas-tools-test PRIVATE dockpipe-desktop-permissions)
    endif()
    add_test(NAME dashboard-canvas-tools COMMAND dashboard-canvas-tools-test)
    set_tests_properties(dashboard-canvas-tools PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45)

    add_executable(remote-workflow-monitor-test tests/RemoteWorkflowMonitorTest.cpp)
    target_link_libraries(remote-workflow-monitor-test PRIVATE dockpipe-launcher-ui)
    add_test(NAME remote-workflow-monitor COMMAND remote-workflow-monitor-test)
    set_tests_properties(remote-workflow-monitor PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_executable(remote-access-monitor-test tests/RemoteAccessMonitorTest.cpp
        src/shell/presentation/NotificationBell.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(remote-access-monitor-test PRIVATE dockpipe-launcher-ui)
    add_test(NAME remote-access-monitor COMMAND remote-access-monitor-test)
    set_tests_properties(remote-access-monitor PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)

    add_executable(launcher-settings-test tests/LauncherSettingsTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_include_directories(launcher-settings-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(launcher-settings-test PRIVATE
        launcher-settings-test-objects remote-security-test-objects dockpipe-launcher-ui)
    if(APPLE)
        target_link_libraries(launcher-settings-test PRIVATE dockpipe-desktop-permissions)
    endif()
    add_test(NAME launcher-settings COMMAND launcher-settings-test)
    add_dependencies(launcher-settings-test workspace-package-fixture)
    set_tests_properties(launcher-settings PROPERTIES ENVIRONMENT
        "QT_QPA_PLATFORM=offscreen;DOCKPIPE_WORKSPACE_PACKAGE=${CMAKE_CURRENT_BINARY_DIR}/workspace-fixture" TIMEOUT 30)
endif()

# Optional package source belongs to SpatialPipe. Host qualification uses only
# already-built assets through the same loader used by installed applications.
if(DOCKPIPE_COCKPIT_SOURCE)
    message(FATAL_ERROR "DOCKPIPE_COCKPIT_SOURCE was removed; use DOCKPIPE_COCKPIT_ASSETS")
endif()
set(DOCKPIPE_COCKPIT_ASSETS "" CACHE PATH "Installed Cockpit assets for host loader/rendering qualification")
if(DOCKPIPE_COCKPIT_ASSETS)
    if(NOT BUILD_TESTING)
        message(FATAL_ERROR "DOCKPIPE_COCKPIT_ASSETS requires BUILD_TESTING=ON")
    endif()
    include(cmake/InstalledCockpitTest.cmake)
endif()

if(BUILD_TESTING)
    add_executable(git-commit-queue-test tests/GitCommitQueueModelTest.cpp)
    target_link_libraries(git-commit-queue-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    target_include_directories(git-commit-queue-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    add_test(NAME git-commit-queue COMMAND git-commit-queue-test)
    set_tests_properties(git-commit-queue PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(git-repository-conflict-test tests/GitRepositoryConflictTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(git-repository-conflict-test PRIVATE dockpipe-git-views dockpipe-launcher-ui Qt6::Test)
    target_include_directories(git-repository-conflict-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    if(WIN32)
        add_test(NAME git-repository-conflict COMMAND git-repository-conflict-test
            -o "${CMAKE_CURRENT_BINARY_DIR}/native-git-repository-conflict-results.txt,txt")
    else()
        add_test(NAME git-repository-conflict COMMAND git-repository-conflict-test)
    endif()
    set_tests_properties(git-repository-conflict PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45)
endif()

if(BUILD_TESTING)
    add_executable(git-history-widget-test tests/GitHistoryWidgetTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(git-history-widget-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    target_include_directories(git-history-widget-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    add_test(NAME git-history-widget COMMAND git-history-widget-test)
    set_tests_properties(git-history-widget PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45)
    add_executable(git-commit-graph-test tests/GitCommitGraphDelegateTest.cpp src/git/presentation/GitCommitGraphDelegate.cpp)
    target_link_libraries(git-commit-graph-test PRIVATE Qt6::Widgets Qt6::Test)
    target_include_directories(git-commit-graph-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    add_test(NAME git-commit-graph COMMAND git-commit-graph-test)
    set_tests_properties(git-commit-graph PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(git-diff-widget-test tests/GitDiffWidgetTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(git-diff-widget-test PRIVATE dockpipe-launcher-ui Qt6::Test)
    target_include_directories(git-diff-widget-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    add_test(NAME git-diff-widget COMMAND git-diff-widget-test)
    set_tests_properties(git-diff-widget PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

if(BUILD_TESTING)
    add_executable(browser-extension-package-test tests/BrowserExtensionPackageTest.cpp)
    target_link_libraries(browser-extension-package-test PRIVATE dockpipe-browser Qt6::Test)
    add_test(NAME browser-extension-package COMMAND browser-extension-package-test)
    set_tests_properties(browser-extension-package PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
    add_executable(browser-extension-store-test tests/BrowserExtensionStoreTest.cpp)
    target_link_libraries(browser-extension-store-test PRIVATE dockpipe-browser Qt6::Test)
    add_test(NAME browser-extension-store COMMAND browser-extension-store-test)
    set_tests_properties(browser-extension-store PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 60)
endif()

if(BUILD_TESTING)
    add_executable(browser-extension-crx-test tests/BrowserExtensionCrxTest.cpp)
    target_link_libraries(browser-extension-crx-test PRIVATE dockpipe-browser Qt6::Test)
    add_test(NAME browser-extension-crx COMMAND browser-extension-crx-test)
    set_tests_properties(browser-extension-crx PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

if(BUILD_TESTING)
    add_executable(browser-extension-compatibility-test tests/BrowserExtensionCompatibilityTest.cpp)
    target_link_libraries(browser-extension-compatibility-test PRIVATE dockpipe-browser)
    add_test(NAME browser-extension-compatibility COMMAND browser-extension-compatibility-test)
    set_tests_properties(browser-extension-compatibility PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 100 SKIP_RETURN_CODE 77)
endif()

if(BUILD_TESTING)
    add_executable(canvas-widget-presentation-test tests/CanvasWidgetPresentationTest.cpp ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
    target_link_libraries(canvas-widget-presentation-test PRIVATE
        dockpipe-dashboard-widgets dockpipe-browser dockpipe-launcher-ui Qt6::Test)
    add_test(NAME canvas-widget-presentation COMMAND canvas-widget-presentation-test)
    set_tests_properties(canvas-widget-presentation PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

if(BUILD_TESTING)
    add_test(NAME browser-canvas-mode COMMAND browser-test canvasViewportIsContextScoped
        browserHostStopsForwardingViewChangesDuringTeardown
        tearOutRetainsLivePageAndSessionAfterSourceCloses tabTearOutGestureIsCanvasOnly)
    set_tests_properties(browser-canvas-mode PROPERTIES ENVIRONMENT
        "QT_QPA_PLATFORM=offscreen;QT_QUICK_BACKEND=software;QTWEBENGINE_CHROMIUM_FLAGS=--disable-gpu" TIMEOUT 45)
    add_test(NAME dashboard-canvas-widgets COMMAND dashboard-page-test canvasGadgetsAndBrowserTearOut)
    set_tests_properties(dashboard-canvas-widgets PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 45)
endif()

include(cmake/AppRegressionTests.cmake)

if(BUILD_TESTING)
    find_package(Python3 COMPONENTS Interpreter QUIET)
    if(Python3_Interpreter_FOUND)
        add_test(NAME app-source-layout
            COMMAND "${Python3_EXECUTABLE}" "${CMAKE_CURRENT_SOURCE_DIR}/tests/test_source_layout.py")
    endif()
endif()

if(BUILD_TESTING)
    add_executable(hardware-key-transport-test tests/HardwareKeyTransportTest.cpp)
    target_include_directories(hardware-key-transport-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(hardware-key-transport-test PRIVATE dockpipe-remote-command-test-objects Qt6::Core)
    add_test(NAME hardware-key-transport COMMAND hardware-key-transport-test)
    set_tests_properties(hardware-key-transport PROPERTIES TIMEOUT 30)
endif()

if(BUILD_TESTING)
    add_executable(hardware-key-dialog-test tests/HardwareKeyDialogTest.cpp
        src/remote/presentation/HardwareKeyDialog.cpp)
    target_include_directories(hardware-key-dialog-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(hardware-key-dialog-test PRIVATE Qt6::Widgets)
    add_test(NAME hardware-key-dialog COMMAND hardware-key-dialog-test)
    set_tests_properties(hardware-key-dialog PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

if(BUILD_TESTING)
    add_executable(remote-desktop-widget-test tests/RemoteDesktopWidgetTest.cpp
        src/shell/presentation/WorkspaceSplitView.cpp)
    target_link_libraries(remote-desktop-widget-test PRIVATE dockpipe-launcher-ui Qt6::Widgets Qt6::Test)
    add_test(NAME remote-desktop-widget COMMAND remote-desktop-widget-test)
    set_tests_properties(remote-desktop-widget PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

if(BUILD_TESTING)
    add_executable(remote-security-widget-test tests/RemoteSecurityWidgetTest.cpp)
    target_link_libraries(remote-security-widget-test PRIVATE
        remote-security-test-objects dockpipe-launcher-ui Qt6::Widgets)
    add_test(NAME remote-security-widget COMMAND remote-security-widget-test)
    set_tests_properties(remote-security-widget PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

if(BUILD_TESTING)
    add_executable(operator-dockpipe-binary-test tests/OperatorDockpipeBinaryTest.cpp
        src/catalog/infrastructure/OperatorDockpipeBinary.cpp)
    target_include_directories(operator-dockpipe-binary-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(operator-dockpipe-binary-test PRIVATE Qt6::Core)
    add_test(NAME operator-dockpipe-binary COMMAND operator-dockpipe-binary-test)
endif()

if(BUILD_TESTING AND UNIX)
    add_executable(dependency-change-dialog-test tests/DependencyChangeDialogTest.cpp
        src/packages/presentation/DependencyChangeDialog.cpp)
    target_include_directories(dependency-change-dialog-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(dependency-change-dialog-test PRIVATE dockpipe-launcher-ui Qt6::Widgets)
    add_test(NAME dependency-change-dialog COMMAND dependency-change-dialog-test)
    set_tests_properties(dependency-change-dialog PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

if(BUILD_TESTING AND UNIX)
    find_package(Qt6 REQUIRED COMPONENTS Test)
    enable_language(C)
    add_executable(native-worker-package-contract-test tests/NativeWorkerPackageContractTest.c)
    target_include_directories(native-worker-package-contract-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_compile_features(native-worker-package-contract-test PRIVATE c_std_11)
    set_target_properties(native-worker-package-contract-test PROPERTIES AUTOMOC OFF AUTOUIC OFF AUTORCC OFF)
    add_test(NAME native-worker-package-contract COMMAND native-worker-package-contract-test)
    add_executable(native-worker-host-test tests/NativeWorkerHostTest.cpp
        src/native-desktop/infrastructure/DesktopRegistration.cpp src/packages/infrastructure/NativeRegistration.cpp
        src/packages/infrastructure/NativeRelease.cpp)
    target_include_directories(native-worker-host-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    target_link_libraries(native-worker-host-test PRIVATE dockpipe-native-worker-host dockpipe-desktop-permissions Qt6::Core Qt6::Network Qt6::Test)
    add_test(NAME native-worker-host COMMAND native-worker-host-test)
    set_tests_properties(native-worker-host native-worker-package-contract PROPERTIES TIMEOUT 15)
endif()

include(cmake/LauncherTranslations.cmake)

if(BUILD_TESTING)
    add_executable(browser-network-host-test tests/BrowserNetworkHostTest.cpp)
    target_link_libraries(browser-network-host-test PRIVATE dockpipe-browser Qt6::Test)
    add_test(NAME browser-network-host COMMAND browser-network-host-test)
    set_tests_properties(browser-network-host PROPERTIES
        WORKING_DIRECTORY "${CMAKE_CURRENT_SOURCE_DIR}/tests"
        ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

if(BUILD_TESTING)
    add_executable(workspace-navigation-test tests/WorkspaceNavigationListTest.cpp src/shell/presentation/WorkspaceNavigationList.cpp)
    target_link_libraries(workspace-navigation-test PRIVATE Qt6::Widgets Qt6::Test)
    target_include_directories(workspace-navigation-test PRIVATE ${DOCKPIPE_APP_INCLUDE_DIRECTORIES})
    add_test(NAME workspace-navigation COMMAND workspace-navigation-test)
    set_tests_properties(workspace-navigation PROPERTIES
        WORKING_DIRECTORY "${CMAKE_CURRENT_SOURCE_DIR}/tests"
        ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
endif()

include(cmake/MacOSQualification.cmake)

# Configure the native Windows font fixture after every offscreen test is registered.
include("${CMAKE_CURRENT_LIST_DIR}/cmake/WindowsOffscreenTestFonts.cmake")
dockpipe_configure_windows_offscreen_test_fonts("$ENV{SystemRoot}/Fonts")
