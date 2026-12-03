// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#include "Application.hpp"

#include <algorithm>
#include <chrono>
#include <iostream>
#include <memory>
#include <stdexcept>
#include <string>
#include <string_view>
#include <utility>

using dockpipe::mcp_http::Application;
using dockpipe::mcp_http::Audience;
using dockpipe::mcp_http::Operation;
using dockpipe::mcp_http::Route;
using dockpipe::mcp_http::Router;
using namespace pipeserve;
using namespace pipelang::model;

namespace {

void require(bool condition, std::string_view detail) {
    if (!condition)
        throw std::runtime_error(std::string(detail));
}

void compareRoutes() {
    Router router;
    struct Case {
        const char* method;
        const char* target;
        Operation operation;
        Audience audience;
        const char* resource = "";
        const char* query = "";
    };
    const Case cases[] = {
        {"POST", "/mcp", Operation::Mcp, Audience::Caller},
        {"GET", "/mcp", Operation::Mcp, Audience::Caller},
        {"GET", "/api/v1/capabilities", Operation::ListCapabilities, Audience::Caller},
        {"POST", "/api/v1/capabilities/dockpipe.browser.action", Operation::InvokeCapability, Audience::Caller, "dockpipe.browser.action"},
        {"POST", "/api/v1/workflow-revisions", Operation::ValidateWorkflow, Audience::Caller},
        {"GET", "/api/v1/workflow-revisions/rev", Operation::ReadRevision, Audience::CallerOrOperator, "rev"},
        {"GET", "/api/v1/workflow-plans/rev", Operation::PlanWorkflow, Audience::CallerOrOperator, "rev"},
        {"POST", "/api/v1/workflow-documents", Operation::EditDocument, Audience::Caller},
        {"POST", "/api/v1/runs", Operation::StartRun, Audience::Caller},
        {"GET", "/api/v1/runs", Operation::ListRuns, Audience::Caller},
        {"HEAD", "/api/v1/runs/run", Operation::ReadRun, Audience::Caller, "run"},
        {"GET", "/api/v1/runs/run/events?after=7", Operation::ReadRunEvents, Audience::Caller, "run", "after=7"},
        {"POST", "/api/v1/runs/run/cancel", Operation::CancelRun, Audience::Caller, "run"},
        {"GET", "/api/v1/approval-requests/rev", Operation::ReadApproval, Audience::CallerOrOperator, "rev"},
        {"POST", "/api/v1/approvals", Operation::Approve, Audience::Operator},
        {"DELETE", "/api/v1/approvals/ticket", Operation::RevokeApproval, Audience::Operator, "ticket"},
        {"GET", "/api/v1/cli/commands", Operation::ListCommands, Audience::Caller},
        {"POST", "/api/v1/command-revisions", Operation::PrepareCommand, Audience::Caller},
        {"POST", "/api/v1/environment-applies", Operation::StartEnvironmentApply, Audience::Caller},
        {"GET", "/api/v1/approvals", Operation::MethodNotAllowed, Audience::None},
        {"GET", "/api/v1/runs/run/cancel", Operation::MethodNotAllowed, Audience::None},
        {"POST", "/api/v1/runs/run/current", Operation::Unknown, Audience::None},
        {"GET", "/api/v1/runs//events", Operation::Unknown, Audience::None},
        {"POST", "/mcp-extra", Operation::Unknown, Audience::None},
    };
    for (const auto& test : cases) {
        const auto route = router.Match(test.method, test.target);
        require(route.operation == test.operation && route.audience == test.audience &&
                route.resource == test.resource && route.query == test.query, test.target);
    }
}

class FixtureTransport final : public ITlsTransport {
public:
    std::string fingerprint = std::string(64, 'a');
    ByteBuffer input;
    ByteBuffer output;
    int closes = 0;

    Result<AcceptedConnection> Accept(CancellationToken) override {
        return Result<AcceptedConnection>::Success(AcceptedConnection{1, fingerprint});
    }

    Result<ByteBuffer> Read(std::int64_t connection, std::int64_t maximum, CancellationToken) override {
        require(connection == 1 && maximum > 0, "invalid transport read");
        const auto size = std::min(maximum, input.length());
        const auto chunk = input.slice(0, size);
        input = input.slice(size, input.length() - size);
        return Result<ByteBuffer>::Success(chunk);
    }

    Result<std::int64_t> Write(std::int64_t connection, ByteBuffer bytes, CancellationToken) override {
        require(connection == 1, "invalid transport write");
        const auto size = bytes.length();
        output = std::move(bytes);
        return Result<std::int64_t>::Success(size);
    }

    Result<void> Close(std::int64_t connection) override {
        require(connection == 1, "invalid transport close");
        ++closes;
        return Result<void>::Success();
    }
};

std::int64_t send(Server& server) {
    auto task = server.ProcessNext({});
    const auto deadline = std::chrono::steady_clock::now() + std::chrono::seconds(2);
    while (!task.completed() && std::chrono::steady_clock::now() < deadline)
        server.poll();
    require(task.completed() && task.result().is_success(), "the PipeServe request did not complete");
    return task.result().value();
}

void serveRoute() {
    auto transport = std::make_shared<FixtureTransport>();
    int calls = 0;
    auto app = std::make_shared<Application>([&](const Route& route, const HttpRequest& request) {
        ++calls;
        require(request.peerFingerprint == transport->fingerprint &&
                request.headers.at("authorization") == "Bearer fixture-credential" &&
                request.body.decodeUtf8() == "{}", "request authority or body did not reach the DockPipe port");
        if (calls == 1) {
            require(route.operation == Operation::Approve && route.audience == Audience::Operator,
                    "PipeServe passed the wrong DockPipe approval operation");
            return Result<HttpResponse>::Success(HttpResponse{201, "application/json", request.body});
        }
        require(route.operation == Operation::Mcp && route.audience == Audience::Caller,
                "PipeServe passed the wrong DockPipe MCP operation");
        return Result<HttpResponse>::Success(HttpResponse{200, "application/json", request.body});
    });
    auto allowed = List<std::string>::Empty();
    allowed.add(transport->fingerprint);
    Server server(transport, app, allowed);
    transport->input = ByteBuffer::FromUtf8(
        "POST /api/v1/approvals HTTP/1.1\r\nHost: fixture\r\n"
        "Authorization: Bearer fixture-credential\r\nContent-Length: 2\r\n\r\n{}");
    require(send(server) == 201 && calls == 1 && transport->closes == 1 &&
            transport->output.decodeUtf8().ends_with("\r\n\r\n{}"), "approval request did not reach the DockPipe port");

    transport->input = ByteBuffer::FromUtf8(
        "POST /mcp HTTP/1.1\r\nHost: fixture\r\n"
        "Authorization: Bearer fixture-credential\r\nContent-Length: 2\r\n\r\n{}");
    require(send(server) == 200 && calls == 2 && transport->closes == 2,
            "MCP request did not reach the DockPipe port");

    transport->fingerprint = std::string(64, 'b');
    require(send(server) == 403 && calls == 2 && transport->closes == 3,
            "the transport passed an ungranted certificate to DockPipe");
}

} // namespace

int main() {
    try {
        compareRoutes();
        serveRoute();
        return 0;
    } catch (const std::exception& error) {
        std::cerr << error.what() << '\n';
        return 1;
    }
}
