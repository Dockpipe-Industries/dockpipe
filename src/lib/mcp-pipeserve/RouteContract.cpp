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
using dockpipe::mcp_http::BearerCredentials;
using dockpipe::mcp_http::BearerRole;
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
    const std::string callerToken = "fixture-caller-token-000000000000";
    const std::string operatorToken = "fixture-operator-token-0000000000";
    try {
        BearerCredentials invalid(callerToken, callerToken);
        throw std::runtime_error("shared caller and operator credential was accepted");
    } catch (const std::invalid_argument&) {
    }

    auto transport = std::make_shared<FixtureTransport>();
    int calls = 0;
    auto app = std::make_shared<Application>("fixture", BearerCredentials(callerToken, operatorToken),
        [&](const Route& route, BearerRole role, const HttpRequest& request) {
            ++calls;
            require(request.peerFingerprint == transport->fingerprint &&
                    !request.headers.containsKey("authorization") && request.body.decodeUtf8() == "{}",
                    "the dispatcher did not receive a sanitized request");
            switch (route.operation) {
                case Operation::Approve:
                    require(role == BearerRole::Operator, "caller reached the operator operation");
                    return Result<HttpResponse>::Success(HttpResponse{201, "application/json", request.body});
                case Operation::Mcp:
                    require(role == BearerRole::Caller, "operator reached the caller-only MCP operation");
                    break;
                case Operation::ReadApproval:
                    require(route.resource == "fixture-revision", "approval request lost its revision");
                    require(role == BearerRole::Caller || role == BearerRole::Operator, "review audience was lost");
                    break;
                default:
                    throw std::runtime_error("unexpected dispatch");
            }
            return Result<HttpResponse>::Success(HttpResponse{200, "application/json", request.body});
        });
    auto allowed = List<std::string>::Empty();
    allowed.add(transport->fingerprint);
    Server server(transport, app, allowed);
    const auto request = [&](std::string method, const std::string& path, const std::string& header,
                             std::string origin = "", std::string host = "fixture") {
        std::string raw = std::move(method) + " " + path + " HTTP/1.1\r\nHost: " + host + "\r\n";
        if (!header.empty())
            raw += "Authorization: " + header + "\r\n";
        if (!origin.empty())
            raw += "Origin: " + origin + "\r\n";
        raw += "Content-Length: 2\r\n\r\n{}";
        transport->input = ByteBuffer::FromUtf8(raw);
        return send(server);
    };
    const auto caller = "Bearer " + callerToken;
    const auto operatorBearer = "Bearer " + operatorToken;
    require(request("POST", "/api/v1/approvals", operatorBearer) == 201 &&
            transport->output.decodeUtf8().ends_with("\r\n\r\n{}"), "operator approval did not reach the service");
    require(request("POST", "/mcp", caller, "https://fixture") == 200, "caller MCP request did not reach the service");
    require(request("GET", "/api/v1/approval-requests/fixture-revision", caller) == 200 &&
            request("GET", "/api/v1/approval-requests/fixture-revision", operatorBearer) == 200,
            "both roles must be able to read the exact review");

    require(request("POST", "/api/v1/approvals", caller) == 401 &&
            request("POST", "/mcp", operatorBearer) == 401, "a bearer was accepted by a different role");
    const auto unauthenticated = transport->output.decodeUtf8();
    require(unauthenticated.find("WWW-Authenticate: Bearer\r\n") != std::string::npos &&
            unauthenticated.ends_with("{\"error\":\"authorization required\"}\n"), "authorization error shape changed");
    require(request("POST", "/mcp", "") == 401 &&
            request("POST", "/mcp", "bearer " + callerToken) == 401 &&
            request("POST", "/mcp", "Bearer " + std::string(32, 'x')) == 401,
            "missing, malformed, or invalid bearer was accepted");
    require(request("POST", "/mcp", caller + "\r\nAuthorization: " + operatorBearer) == 400,
            "duplicate authorization framing reached the application");
    require(request("POST", "/api/v1/does-not-exist", "") == 404, "unknown route changed status");
    require(request("GET", "/api/v1/approvals", "") == 405 &&
            transport->output.decodeUtf8().find("Allow: POST\r\n") != std::string::npos, "wrong method did not identify allowed methods");

    require(request("POST", "/mcp", caller, "https://other.example") == 403 &&
            transport->output.decodeUtf8().ends_with("invalid Origin\n"), "cross-origin request reached dispatch");
    require(request("POST", "/mcp", caller, "", "other.example") == 403 &&
            transport->output.decodeUtf8().ends_with("invalid Host\n"), "unexpected Host reached dispatch");

    transport->fingerprint = std::string(64, 'b');
    require(request("POST", "/mcp", caller) == 403 && calls == 4 && transport->closes == 15,
            "denied requests did not stop before dispatch or release the connection");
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
