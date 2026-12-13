# A single target lets the generator schedule the required build as one graph.
if(APPLE AND BUILD_TESTING)
    set_source_files_properties(tests/MacInteractionActivity.mm PROPERTIES COMPILE_OPTIONS "-fobjc-arc")
    foreach(target IN ITEMS dashboard-browser-performance-test terminal-widget-test)
        target_sources(${target} PRIVATE tests/MacInteractionActivity.mm)
        target_link_libraries(${target} PRIVATE "-framework Foundation")
        set_target_properties(${target} PROPERTIES OBJCXX_STANDARD 17 OBJCXX_STANDARD_REQUIRED ON)
    endforeach()

    add_custom_target(dockpipe-native-desktop-qualification)
    add_dependencies(dockpipe-native-desktop-qualification
        dockpipe-launcher
        dockpipe-launcher-ui
        dockpipe-terminal-host
        qualification-workflow-launch-test
        dashboard-workspace-test
        dashboard-browser-performance-test
        launcher-settings-test
        terminal-shell-catalog-test
        terminal-session-test
        terminal-widget-test
        workspace-package-manager-test
        project-files-graph-test
        project-files-markdown-test
        web-mermaid-renderer-test
        dashboard-files-test
        project-files-test
        dashboard-page-test
        launcher-status-bar-test
        git-commit-queue-test
        git-repository-conflict-test
        git-history-widget-test
        project-git-test
        browser-extensions-test
        browser-extension-package-test
        browser-extension-store-test
        browser-extension-crx-test
        browser-extension-compatibility-test
        browser-test
        canvas-widget-presentation-test)
endif()
