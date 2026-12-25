cmake_minimum_required(VERSION 3.22)
project(DockpipeMobile VERSION 0.1.0 LANGUAGES CXX)
set(DOCKPIPE_MOBILE_BUILD_NUMBER 5 CACHE STRING "Dockpipe mobile bundle build number")
option(DOCKPIPE_MOBILE_PREVIEW_BUILD "Enable test-network pairing in Debug mobile qualification builds" OFF)

set(DOCKPIPE_APNS_ENTITLEMENTS "" CACHE FILEPATH "Private signing entitlements for an APNs-enabled iOS build")
set(DOCKPIPE_FIREBASE_RESOURCES "" CACHE FILEPATH "Private Android Firebase string resources XML")
option(DOCKPIPE_BIOMETRIC_CHECK "Build the offline biometric diagnostic only" OFF)
if(DOCKPIPE_BIOMETRIC_CHECK AND NOT DOCKPIPE_MOBILE_PREVIEW_BUILD)
    message(FATAL_ERROR "The offline biometric check requires a Debug preview transport")
endif()

set(mobile_build_mode "normal")
if(DOCKPIPE_MOBILE_PREVIEW_BUILD)
    set(mobile_build_mode "preview")
    if(DOCKPIPE_BIOMETRIC_CHECK)
        set(mobile_build_mode "biometric-check")
    endif()
endif()
if(DEFINED DOCKPIPE_MOBILE_CONFIGURED_BUILD_MODE)
    if(NOT DOCKPIPE_MOBILE_CONFIGURED_BUILD_MODE STREQUAL mobile_build_mode)
        message(FATAL_ERROR "Use a clean mobile build directory when changing preview mode")
    endif()
elseif(EXISTS "${CMAKE_BINARY_DIR}/CMakeCache.txt" AND
       (DOCKPIPE_MOBILE_GO_ARCHIVE OR DOCKPIPE_MOBILE_GO_SHARED_LIBRARY))
    message(FATAL_ERROR "Use a clean mobile build directory; the existing cache has an unclassified Go transport")
endif()
set(DOCKPIPE_MOBILE_CONFIGURED_BUILD_MODE "${mobile_build_mode}" CACHE INTERNAL
    "Mobile Go transport build mode for this directory")

if(DOCKPIPE_MOBILE_PREVIEW_BUILD)
    get_property(mobile_multi_config GLOBAL PROPERTY GENERATOR_IS_MULTI_CONFIG)
    if(mobile_multi_config AND NOT CMAKE_CONFIGURATION_TYPES STREQUAL "Debug")
        message(FATAL_ERROR "Mobile preview projects require CMAKE_CONFIGURATION_TYPES=Debug")
    elseif(NOT mobile_multi_config AND NOT CMAKE_BUILD_TYPE STREQUAL "Debug")
        message(FATAL_ERROR "Mobile preview projects require CMAKE_BUILD_TYPE=Debug")
    endif()
endif()

set(dockpipe_qt_minimum 6.5)
if(ANDROID)
    set(dockpipe_qt_minimum 6.9)
endif()
find_package(Qt6 ${dockpipe_qt_minimum} REQUIRED COMPONENTS Quick QuickControls2 Concurrent)
qt_standard_project_setup(REQUIRES ${dockpipe_qt_minimum})

set(CMAKE_AUTORCC ON)
add_subdirectory(../dockpipe-app/third_party/ksyntaxhighlighting dockpipe-syntax)
set_target_properties(dockpipe-syntax PROPERTIES POSITION_INDEPENDENT_CODE ON)

set(DOCKPIPE_MOBILE_PREVIEW_TRANSPORT_LIBRARY "" CACHE FILEPATH "Preview-enabled Go transport for a Debug-only project")
set(DOCKPIPE_MOBILE_GO_ARCHIVE "" CACHE FILEPATH "Preview-disabled Go transport c-archive for the target platform")
if(ANDROID)
    set(DOCKPIPE_MOBILE_GO_SHARED_LIBRARY "" CACHE FILEPATH "Preview-disabled Go transport shared library for the Android ABI")
    set(transport_option DOCKPIPE_MOBILE_GO_SHARED_LIBRARY)
else()
    set(transport_option DOCKPIPE_MOBILE_GO_ARCHIVE)
endif()

# A Go transport's preview mode is fixed when it is built. Keep its path
# separate so configuring the project without preview cannot reuse that input.
if(DOCKPIPE_MOBILE_PREVIEW_BUILD)
    set(transport_option DOCKPIPE_MOBILE_PREVIEW_TRANSPORT_LIBRARY)
endif()
set(transport_library "${${transport_option}}")
get_filename_component(transport_directory "${transport_library}" DIRECTORY)
if(NOT EXISTS "${transport_library}" OR
   NOT EXISTS "${transport_directory}/dockpipe_mobile_transport.h")
    message(FATAL_ERROR "Build the target Go transport and pass its path with ${transport_option}")
endif()

qt_add_executable(dockpipe-mobile MANUAL_FINALIZATION main.cpp)
target_compile_definitions(dockpipe-mobile PRIVATE
    "DOCKPIPE_MOBILE_BUILD_LABEL=\"${PROJECT_VERSION} (${DOCKPIPE_MOBILE_BUILD_NUMBER})\""
    $<$<AND:$<BOOL:${DOCKPIPE_MOBILE_PREVIEW_BUILD}>,$<CONFIG:Debug>>:DOCKPIPE_MOBILE_PREVIEW_PAIRING>)
qt_add_qml_module(dockpipe-mobile
    URI Dockpipe.Mobile
    VERSION 1.0
    RESOURCE_PREFIX /qt/qml
    QML_FILES Main.qml RemoteAppsPage.qml RemoteResourcesPage.qml RemoteWorkflowsPage.qml BindingReviewDialog.qml BindingEnrollmentDialog.qml
              RemoteBrowserPage.qml RenderedBrowserPane.qml MobileDesktopPane.qml MobileTerminalPane.qml DockpipeActionButton.qml
              DockpipeTargetPicker.qml RemoteContainersPage.qml RemoteSystemMetrics.qml MobileNavigationGlyph.qml
              DockpipeSectionTab.qml MobileGitDiff.qml MobileGitChanges.qml MobileGitHistory.qml MobileSubnav.qml MobileWorkspaceHeading.qml
    SOURCES NetworkClient.h NetworkClient.cpp ResourceViewClient.h ResourceViewClient.cpp
            MobileBrowserClient.h MobileBrowserClient.cpp MobileDesktopClient.h MobileDesktopClient.cpp
            MobileCodeDocument.h MobileCodeDocument.cpp
)
set(dockpipe_brand_directory "${CMAKE_CURRENT_SOURCE_DIR}/../dockpipe-app/resources/icons/hicolor/128x128/apps")
qt_add_resources(dockpipe-mobile "dockpipe_brand"
    PREFIX "/dockpipe"
    BASE "${dockpipe_brand_directory}"
    FILES "${dockpipe_brand_directory}/dockpipe-launcher.png"
)
qt_add_resources(dockpipe-mobile "dockpipe_mobile_fonts"
    PREFIX "/dockpipe"
    FILES resources/inter/Inter-Regular.otf
          resources/inter/Inter-Medium.otf
          resources/inter/Inter-SemiBold.otf
          resources/inter/LICENSE.txt
)

target_include_directories(dockpipe-mobile PRIVATE "${transport_directory}")
target_link_libraries(dockpipe-mobile PRIVATE Qt6::Quick Qt6::QuickControls2 Qt6::Concurrent
    dockpipe-syntax "${transport_library}" ${CMAKE_DL_LIBS})
target_compile_features(dockpipe-mobile PRIVATE cxx_std_17)

file(GLOB_RECURSE syntax_notices RELATIVE "${CMAKE_BINARY_DIR}/syntax-licenses"
    "${CMAKE_BINARY_DIR}/syntax-licenses/*")
if(APPLE)
    set_source_files_properties("${DOCKPIPE_SYNTAX_RESOURCE}" PROPERTIES
        GENERATED TRUE MACOSX_PACKAGE_LOCATION Resources)
    target_sources(dockpipe-mobile PRIVATE "${DOCKPIPE_SYNTAX_RESOURCE}")
    foreach(notice IN LISTS syntax_notices)
        get_filename_component(notice_directory "${notice}" DIRECTORY)
        set(notice_source "${CMAKE_BINARY_DIR}/syntax-licenses/${notice}")
        set_source_files_properties("${notice_source}" PROPERTIES
            MACOSX_PACKAGE_LOCATION "Resources/syntax-licenses/${notice_directory}")
        target_sources(dockpipe-mobile PRIVATE "${notice_source}")
    endforeach()
elseif(NOT ANDROID)
    add_custom_command(TARGET dockpipe-mobile POST_BUILD
        COMMAND ${CMAKE_COMMAND} -E copy_if_different "${DOCKPIPE_SYNTAX_RESOURCE}"
            "$<TARGET_FILE_DIR:dockpipe-mobile>/dockpipe-syntax.rcc"
        COMMAND ${CMAKE_COMMAND} -E copy_directory "${CMAKE_BINARY_DIR}/syntax-licenses"
            "$<TARGET_FILE_DIR:dockpipe-mobile>/syntax-licenses"
        VERBATIM)
endif()

set_target_properties(dockpipe-mobile PROPERTIES
    MACOSX_BUNDLE TRUE
    MACOSX_BUNDLE_GUI_IDENTIFIER com.dockpipe.mobile
    MACOSX_BUNDLE_BUNDLE_NAME Dockpipe
    MACOSX_BUNDLE_SHORT_VERSION_STRING "${PROJECT_VERSION}"
    MACOSX_BUNDLE_BUNDLE_VERSION ${DOCKPIPE_MOBILE_BUILD_NUMBER}
    QT_ANDROID_PACKAGE_NAME com.dockpipe.mobile
    QT_ANDROID_APP_NAME Dockpipe
    QT_ANDROID_VERSION_NAME "${PROJECT_VERSION}"
    QT_ANDROID_VERSION_CODE ${DOCKPIPE_MOBILE_BUILD_NUMBER}
)
if(DOCKPIPE_BIOMETRIC_CHECK)
    target_compile_definitions(dockpipe-mobile PRIVATE DOCKPIPE_BIOMETRIC_CHECK)
    qt_target_qml_sources(dockpipe-mobile QML_FILES BindingCheck.qml)
    set_target_properties(dockpipe-mobile PROPERTIES
        MACOSX_BUNDLE_GUI_IDENTIFIER com.dockpipe.mobile.bindingcheck
        MACOSX_BUNDLE_BUNDLE_NAME "Dockpipe Check"
        QT_ANDROID_PACKAGE_NAME com.dockpipe.mobile.bindingcheck
        QT_ANDROID_APP_NAME "Dockpipe Check")
endif()
if(CMAKE_SYSTEM_NAME STREQUAL "iOS")
    enable_language(OBJCXX)
    if(NOT DOCKPIPE_BIOMETRIC_CHECK)
        target_sources(dockpipe-mobile PRIVATE ApprovalAlertsIOS.mm)
        set_source_files_properties(ApprovalAlertsIOS.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc")
        target_link_libraries(dockpipe-mobile PRIVATE "-framework UserNotifications")
        if(DOCKPIPE_APNS_ENTITLEMENTS)
            set_target_properties(dockpipe-mobile PROPERTIES XCODE_ATTRIBUTE_CODE_SIGN_ENTITLEMENTS "${DOCKPIPE_APNS_ENTITLEMENTS}")
            target_compile_definitions(dockpipe-mobile PRIVATE DOCKPIPE_APPROVAL_ALERTS)
        endif()
    endif()
    set_target_properties(dockpipe-mobile PROPERTIES OBJCXX_STANDARD 17 OBJCXX_STANDARD_REQUIRED YES)
    target_sources(dockpipe-mobile PRIVATE SavedNetworkStoreIOS.mm HostedReviewIOS.mm
        ../dockpipe-app/resources/hosted-review/hosted-review.qrc)
    set_source_files_properties(HostedReviewIOS.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc")
    target_link_libraries(dockpipe-mobile PRIVATE "-framework WebKit" "-framework SafariServices")
    set_source_files_properties(SavedNetworkStoreIOS.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc")
    target_sources(dockpipe-mobile PRIVATE BindingBiometricsIOS.mm FaceIdApprovalTest.mm PairingScanner.mm)
    set_source_files_properties(BindingBiometricsIOS.mm FaceIdApprovalTest.mm PairingScanner.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc")
    target_link_libraries(dockpipe-mobile PRIVATE "-framework LocalAuthentication" "-framework Security" "-framework AVFoundation" "-framework UIKit")
    target_compile_definitions(dockpipe-mobile PRIVATE $<$<AND:$<BOOL:${DOCKPIPE_MOBILE_PREVIEW_BUILD}>,$<CONFIG:Debug>>:DOCKPIPE_MOBILE_APPROVAL_TEST>)
    option(DOCKPIPE_EXPERIMENTAL_IOS_WEB_BROWSER "Enable the interactive WebKit qualification build" OFF)
    if(DOCKPIPE_EXPERIMENTAL_IOS_WEB_BROWSER)
        target_sources(dockpipe-mobile PRIVATE MobileWebPlatformIOS.mm MobileWebPlatform.h)
        set_source_files_properties(MobileWebPlatformIOS.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc")
        target_link_libraries(dockpipe-mobile PRIVATE "-framework Network" "-framework WebKit")
        target_compile_definitions(dockpipe-mobile PRIVATE $<$<CONFIG:Debug>:DOCKPIPE_EXPERIMENTAL_IOS_WEB_BROWSER>)
    endif()
    set_target_properties(dockpipe-mobile PROPERTIES
        XCODE_ATTRIBUTE_GENERATE_INFOPLIST_FILE YES
        XCODE_ATTRIBUTE_CURRENT_PROJECT_VERSION ${DOCKPIPE_MOBILE_BUILD_NUMBER}
        XCODE_ATTRIBUTE_INFOPLIST_KEY_UISupportedInterfaceOrientations
            "UIInterfaceOrientationPortrait UIInterfaceOrientationLandscapeLeft UIInterfaceOrientationLandscapeRight"
        "XCODE_ATTRIBUTE_INFOPLIST_KEY_UISupportedInterfaceOrientations_iPad"
            "UIInterfaceOrientationPortrait UIInterfaceOrientationPortraitUpsideDown UIInterfaceOrientationLandscapeLeft UIInterfaceOrientationLandscapeRight"
        XCODE_ATTRIBUTE_INFOPLIST_KEY_NSLocalNetworkUsageDescription
            "Dockpipe connects to the test network in your invitation."
        XCODE_ATTRIBUTE_INFOPLIST_KEY_NSCameraUsageDescription
            "Dockpipe uses the camera to scan network pairing QR codes."
        XCODE_ATTRIBUTE_INFOPLIST_KEY_NSFaceIDUsageDescription
            "Dockpipe uses Face ID to unlock saved networks and approve operations you review.")

    if(DOCKPIPE_BIOMETRIC_CHECK)
        set_target_properties(dockpipe-mobile PROPERTIES
            XCODE_ATTRIBUTE_INFOPLIST_KEY_CFBundleDisplayName "Dockpipe Check"
            XCODE_ATTRIBUTE_INFOPLIST_KEY_NSFaceIDUsageDescription
                "Verify a new offline test signature each time you run a check.")
    endif()
else()
    target_sources(dockpipe-mobile PRIVATE SavedNetworkStore.cpp)
endif()
if(ANDROID)
    # Qt otherwise chooses a keyboard pan on short windows, hiding mobile
    # navigation and moving content under the Android status bar.
    set(android_package_source "${CMAKE_CURRENT_BINARY_DIR}/android-package")
    file(READ "${QT6_INSTALL_PREFIX}/src/android/templates/AndroidManifest.xml" android_manifest)
    string(REPLACE "android:name=\"org.qtproject.qt.android.bindings.QtActivity\""
        "android:name=\"org.qtproject.qt.android.bindings.QtActivity\"\n            android:windowSoftInputMode=\"adjustResize\""
        android_manifest "${android_manifest}")
    if(DOCKPIPE_BIOMETRIC_CHECK)
        # The offline diagnostic uses no network, storage or pairing features.
        string(REPLACE "<!-- %%INSERT_PERMISSIONS -->"
            "<uses-permission android:name=\"android.permission.USE_BIOMETRIC\" />"
            android_manifest "${android_manifest}")
    endif()
    if(DOCKPIPE_FIREBASE_RESOURCES AND NOT DOCKPIPE_BIOMETRIC_CHECK)
        target_compile_definitions(dockpipe-mobile PRIVATE DOCKPIPE_APPROVAL_ALERTS)
        target_sources(dockpipe-mobile PRIVATE ApprovalAlertsAndroid.cpp)
        qt_add_android_permission(dockpipe-mobile NAME android.permission.POST_NOTIFICATIONS)
        string(REPLACE "org.qtproject.qt.android.bindings.QtActivity" "com.dockpipe.mobile.ApprovalActivity"
            android_manifest "${android_manifest}")
        string(REPLACE "</application>" "<meta-data android:name=\"firebase_messaging_auto_init_enabled\" android:value=\"false\" /></application>"
            android_manifest "${android_manifest}")
        set(alert_activity "src/com/dockpipe/mobile/ApprovalActivity.java")
        configure_file("android/${alert_activity}" "${android_package_source}/${alert_activity}" COPYONLY)
        configure_file("${DOCKPIPE_FIREBASE_RESOURCES}" "${android_package_source}/res/values/firebase.xml" COPYONLY)
    endif()
    file(CONFIGURE OUTPUT "${android_package_source}/AndroidManifest.xml" CONTENT "${android_manifest}" @ONLY)
    add_custom_target(dockpipe-mobile-syntax-assets
        COMMAND ${CMAKE_COMMAND} -E make_directory "${android_package_source}/assets"
        COMMAND ${CMAKE_COMMAND} -E copy_if_different "${DOCKPIPE_SYNTAX_RESOURCE}"
            "${android_package_source}/assets/dockpipe-syntax.rcc"
        COMMAND ${CMAKE_COMMAND} -E copy_directory "${CMAKE_BINARY_DIR}/syntax-licenses"
            "${android_package_source}/assets/syntax-licenses"
        VERBATIM)
    add_dependencies(dockpipe-mobile-syntax-assets dockpipe-syntax-data)
    add_dependencies(dockpipe-mobile dockpipe-mobile-syntax-assets)
    set_property(TARGET dockpipe-mobile PROPERTY QT_ANDROID_PACKAGE_SOURCE_DIR "${android_package_source}")
    set_property(TARGET dockpipe-mobile APPEND PROPERTY QT_ANDROID_EXTRA_LIBS "${transport_library}")
    target_sources(dockpipe-mobile PRIVATE BindingBiometricsAndroid.cpp)
    set(biometric_java_path "src/com/dockpipe/mobile/BindingBiometrics.java")
    configure_file("android/${biometric_java_path}" "${android_package_source}/${biometric_java_path}" COPYONLY)
    qt_add_android_permission(dockpipe-mobile NAME android.permission.USE_BIOMETRIC)
    if(NOT DOCKPIPE_BIOMETRIC_CHECK)
        qt_add_android_permission(dockpipe-mobile NAME android.permission.INTERNET)
        target_sources(dockpipe-mobile PRIVATE PairingScannerAndroid.cpp)
        target_compile_definitions(dockpipe-mobile PRIVATE DOCKPIPE_ANDROID_SCANNER)
        set(scanner_path "src/com/dockpipe/mobile/PairingScanner.java")
        configure_file("android/${scanner_path}" "${android_package_source}/${scanner_path}" COPYONLY)
        file(READ "${QT6_INSTALL_PREFIX}/src/android/templates/build.gradle" android_gradle)
        string(APPEND android_gradle [=[
dependencies {
    implementation platform('org.jetbrains.kotlin:kotlin-bom:1.8.22')
    implementation 'com.google.android.gms:play-services-code-scanner:16.1.0'
}
]=])
        if(DOCKPIPE_FIREBASE_RESOURCES)
            string(APPEND android_gradle "\ndependencies { implementation 'com.google.firebase:firebase-messaging:24.1.2' }\n")
        endif()
        file(WRITE "${android_package_source}/build.gradle" "${android_gradle}")
    endif()
endif()
qt_finalize_executable(dockpipe-mobile)
