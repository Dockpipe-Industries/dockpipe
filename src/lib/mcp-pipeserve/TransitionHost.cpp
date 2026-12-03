// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#include "LoopbackDispatch.hpp"
#include "TlsTransport.hpp"

#include <curl/curl.h>

#include <algorithm>
#include <charconv>
#include <chrono>
#include <csignal>
#include <cstdlib>
#include <iostream>
#include <memory>
#include <stdexcept>
#include <string_view>
#include <thread>

namespace {

volatile std::sig_atomic_t stopping = 0;

void stop(int) {
    stopping = 1;
}

std::uint16_t parsePort(std::string_view input) {
    std::uint16_t port = 0;
    const auto parsed = std::from_chars(input.data(), input.data() + input.size(), port);
    if (port == 0 || parsed.ec != std::errc{} || parsed.ptr != input.data() + input.size())
        throw std::invalid_argument("the DockPipe backend requires a local TCP port");
    return port;
}

std::string credential(const char* name) {
    const auto* value = std::getenv(name);
    if (!value)
        throw std::invalid_argument(std::string("missing ") + name);
    return value;
}

class CurlRuntime {
public:
    CurlRuntime() {
        if (curl_global_init(CURL_GLOBAL_DEFAULT) != CURLE_OK)
            throw std::runtime_error("could not initialize the loopback HTTP client");
    }

    ~CurlRuntime() {
        curl_global_cleanup();
    }

    CurlRuntime(const CurlRuntime&) = delete;
    CurlRuntime& operator=(const CurlRuntime&) = delete;
};

} // namespace

int main(int argc, char** argv) {
    if (argc != 6) {
        std::cerr << "usage: dockpipe_mcp_transition_host SERVER_CERT SERVER_KEY CLIENT_CA CLIENT_FINGERPRINT DOCKPIPE_PORT\n";
        return 2;
    }

    try {
        const std::string fingerprint = argv[4];
        if (fingerprint.size() != 64 || !std::all_of(fingerprint.begin(), fingerprint.end(), [](char character) {
                return (character >= '0' && character <= '9') || (character >= 'a' && character <= 'f');
            }))
            throw std::invalid_argument("the allowed peer requires a lowercase SHA-256 certificate fingerprint");

        const CurlRuntime curl;
        const auto caller = credential("DOCKPIPE_MCP_TOKEN");
        const auto operatorToken = credential("DOCKPIPE_MCP_OPERATOR_TOKEN");
        auto credentials = dockpipe::mcp_http::BearerCredentials(caller, operatorToken);
        const auto port = parsePort(argv[5]);

        pipeserve::TlsConfiguration configuration;
        configuration.port = 0;
        configuration.certificateFile = argv[1];
        configuration.privateKeyFile = argv[2];
        configuration.clientAuthorityFile = argv[3];
        const auto transport = std::make_shared<pipeserve::TlsTransport>(configuration);
        const auto authority = configuration.address + ":" + std::to_string(transport->port());

        const auto application = std::make_shared<dockpipe::mcp_http::Application>(
            authority, std::move(credentials), dockpipe::mcp_http::LoopbackDispatch(port, caller, operatorToken));
        auto allowed = pipelang::model::List<std::string>::Empty();
        allowed.add(fingerprint);
        pipeserve::Server server(transport, application, allowed);
        std::signal(SIGINT, stop);
        std::signal(SIGTERM, stop);
        std::cout << "https://" << authority << std::endl;

        while (!stopping) {
            pipelang::model::CancellationSource cancellation;
            auto task = server.ProcessNext(cancellation.token());
            while (!task.completed()) {
                if (stopping)
                    cancellation.cancel();
                server.poll();
                if (!task.completed())
                    std::this_thread::sleep_for(std::chrono::milliseconds(1));
            }
        }
        return 0;
    } catch (const std::exception& error) {
        std::cerr << error.what() << '\n';
        return 1;
    }
}
