cmake_minimum_required(VERSION 3.21)
project(PipeViewDisplay LANGUAGES CXX)

find_package(DockPipeDisplaySDK 1.0.0 EXACT REQUIRED CONFIG)
find_package(Qt6 REQUIRED COMPONENTS Widgets Concurrent)
set(PIPEVIEW_EXPORT "" CACHE PATH "Locally built PipeView project export")
add_subdirectory("${PIPEVIEW_EXPORT}" generated EXCLUDE_FROM_ALL)
file(READ "${PIPEVIEW_EXPORT}/plan.json" plan)
string(JSON application GET "${plan}" command)
if(NOT application MATCHES "^[A-Za-z][A-Za-z0-9_-]*$")
    message(FATAL_ERROR "Invalid application name")
endif()

try_run(status compiled "${CMAKE_CURRENT_BINARY_DIR}/abi"
    "${CMAKE_CURRENT_SOURCE_DIR}/BuildAbi.cpp"
    LINK_LIBRARIES Qt6::Core RUN_OUTPUT_VARIABLE PIPEVIEW_BUILD_ABI)
if(NOT compiled OR NOT status EQUAL 0)
    message(FATAL_ERROR "Unable to determine the native Qt ABI")
endif()
configure_file("${PIPEVIEW_EXPORT}/display.json.in" plugin.json @ONLY)

add_library(pipeview-display MODULE PipeViewDisplay.cpp SurfaceHost.cpp PipeViewAdapter.cpp "${PIPEVIEW_EXPORT}/export/Provider.cpp" "${PIPEVIEW_EXPORT}/export/Workspace.cpp")
set_target_properties(pipeview-display PROPERTIES AUTOMOC ON OUTPUT_NAME "${application}-widgets")
target_include_directories(pipeview-display PRIVATE
    "${CMAKE_CURRENT_BINARY_DIR}" "${CMAKE_CURRENT_SOURCE_DIR}"
    "${PIPEVIEW_EXPORT}/export" "${PIPEVIEW_EXPORT}/production"
    "${PIPEVIEW_EXPORT}/include" "${PIPEVIEW_EXPORT}/collections" "${PIPEVIEW_EXPORT}/application")
target_compile_features(pipeview-display PRIVATE cxx_std_17)
set_source_files_properties("${PIPEVIEW_EXPORT}/export/Provider.cpp" "${PIPEVIEW_EXPORT}/export/Workspace.cpp" PROPERTIES
    COMPILE_OPTIONS "$<IF:$<CXX_COMPILER_ID:MSVC>,/std:c++20,-std=c++20>")
target_compile_definitions(pipeview-display PRIVATE PIPELANG_C_INTEROP_ULONG_OWNER NOMINMAX)
if(MSVC)
    target_compile_options(pipeview-display PRIVATE /utf-8 /Zc:__cplusplus /permissive- /bigobj)
elseif(APPLE AND CMAKE_SYSTEM_PROCESSOR MATCHES "^(arm64|aarch64)$")
    target_compile_options(pipeview-display PRIVATE -include arm_acle.h)
endif()

target_link_libraries(pipeview-display PRIVATE DockPipe::DisplayHeaders Qt6::Widgets Qt6::Concurrent pipeview-runtime pipeview-renderer)
install(TARGETS pipeview-display LIBRARY DESTINATION lib/dockpipe/widgets)
