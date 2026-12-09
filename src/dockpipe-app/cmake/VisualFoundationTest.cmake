add_executable(visual-foundation-test
    tests/VisualFoundationTest.cpp
    src/shared-ui/presentation/Theme.cpp
    src/shared-ui/presentation/WindowChrome.cpp
    ${DOCKPIPE_LAUNCHER_RESOURCE_OBJECTS})
target_link_libraries(visual-foundation-test PRIVATE Qt6::Widgets Qt6::Test)
add_test(NAME visual-foundation COMMAND visual-foundation-test)
set_tests_properties(visual-foundation PROPERTIES ENVIRONMENT "QT_QPA_PLATFORM=offscreen" TIMEOUT 30)
