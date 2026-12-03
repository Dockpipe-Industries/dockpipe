cmake_minimum_required(VERSION 3.21.1)
project(DockpipeMcpPipeServe LANGUAGES CXX)

foreach(input PIPELANG_SDK_PREFIX PIPELANG_SDK_MANIFEST_SHA256 PIPESERVE_PREFIX)
    if("${${input}}" STREQUAL "")
        message(FATAL_ERROR "${input} is required")
    endif()
endforeach()
if(NOT IS_ABSOLUTE "${PIPELANG_SDK_PREFIX}" OR NOT IS_ABSOLUTE "${PIPESERVE_PREFIX}")
    message(FATAL_ERROR "PipeLang and PipeServe require explicit installed prefixes")
endif()
set(sdk_manifest "${PIPELANG_SDK_PREFIX}/share/pipelang-model/sdk-manifest.json")
file(SHA256 "${sdk_manifest}" actual_sdk_sha256)
if(NOT actual_sdk_sha256 STREQUAL PIPELANG_SDK_MANIFEST_SHA256)
    message(FATAL_ERROR "Selected PipeLang SDK manifest differs from the supplied identity")
endif()
execute_process(
    COMMAND "${PIPELANG_SDK_PREFIX}/bin/pipelang-sdk-tool${CMAKE_EXECUTABLE_SUFFIX}" verify
        --prefix "${PIPELANG_SDK_PREFIX}" --manifest "${sdk_manifest}" --sha256 "${PIPELANG_SDK_MANIFEST_SHA256}"
    RESULT_VARIABLE sdk_verify_status)
if(NOT sdk_verify_status EQUAL 0)
    message(FATAL_ERROR "Selected installed SDK failed manifest verification")
endif()

find_package(PipeLangModel 0.1.0 EXACT CONFIG REQUIRED PATHS "${PIPELANG_SDK_PREFIX}" NO_DEFAULT_PATH)
find_package(PipeServe 0.1.0 EXACT CONFIG REQUIRED PATHS "${PIPESERVE_PREFIX}" NO_DEFAULT_PATH)
find_package(OpenSSL REQUIRED COMPONENTS Crypto)
set(json_library "${PipeLangModel_SOURCE_LIBRARY_DIRECTORY}/json")
file(SHA256 "${json_library}/library.json" json_library_hash)
string(REPLACE "\\" "\\\\" json_library_path "${json_library}")
string(REPLACE [=["]=] [=[\"]=] json_library_path "${json_library_path}")
set(source_references "${CMAKE_CURRENT_BINARY_DIR}/source-libraries.json")
file(WRITE "${source_references}"
    "{\"protocol\":\"pipelang.source-library-references.v1\",\"libraries\":[{\"root\":\"${json_library_path}\",\"descriptor\":\"library.json\",\"sha256\":\"${json_library_hash}\"}]}")
pipelang_add_model(dockpipe_mcp_routes
    PROJECT_ROOT "${CMAKE_CURRENT_SOURCE_DIR}"
    SOURCE_ROOT src
    ENTRY Router.pipe
    NAMESPACE dockpipe_mcp_routes
    SOURCE_LIBRARIES "${source_references}"
    OUTPUT_DIRECTORY "${CMAKE_CURRENT_BINARY_DIR}/generated")

add_library(dockpipe_mcp_pipeserve STATIC Application.cpp BearerCredentials.cpp McpArguments.cpp McpWorkflowCalls.cpp)
target_link_libraries(dockpipe_mcp_pipeserve PUBLIC dockpipe_mcp_routes PipeServe::PipeServe PRIVATE OpenSSL::Crypto PipeLang::JsonReader)
target_include_directories(dockpipe_mcp_pipeserve PUBLIC "${CMAKE_CURRENT_SOURCE_DIR}")
target_compile_features(dockpipe_mcp_pipeserve PUBLIC cxx_std_20)

include(CTest)
if(BUILD_TESTING)
    add_executable(dockpipe_mcp_route_contract RouteContract.cpp)
    target_link_libraries(dockpipe_mcp_route_contract PRIVATE dockpipe_mcp_pipeserve)
    add_test(NAME dockpipe_mcp_pipeserve_routes COMMAND dockpipe_mcp_route_contract)
    set_tests_properties(dockpipe_mcp_pipeserve_routes PROPERTIES TIMEOUT 10)
endif()

option(DOCKPIPE_MCP_BUILD_TRANSITION_HOST "Build the loopback PipeServe compatibility host" OFF)
if(DOCKPIPE_MCP_BUILD_TRANSITION_HOST)
    find_package(CURL REQUIRED)
    add_executable(dockpipe_mcp_transition_host TransitionHost.cpp LoopbackDispatch.cpp)
    target_link_libraries(dockpipe_mcp_transition_host PRIVATE dockpipe_mcp_pipeserve CURL::libcurl)
endif()
