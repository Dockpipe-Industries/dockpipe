# A single target lets the generator schedule the required build as one graph.
if(APPLE AND BUILD_TESTING)
    # Schedule the serial latency benchmark before other WebEngine fixtures
    # can leave helper processes shutting down. COST is a scheduling estimate.
    set_tests_properties(dashboard-browser-performance PROPERTIES COST 25)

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
