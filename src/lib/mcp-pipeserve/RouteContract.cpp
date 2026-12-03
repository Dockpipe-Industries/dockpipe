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
using dockpipe::mcp_http::WorkflowMutation;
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
        {"GET", "/api/v1/capabilities/dockpipe.browser.action", Operation::ReadCapability, Audience::Caller, "dockpipe.browser.action"},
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
    int legacyCalls = 0;
    int cliStarts = 0;
    bool cliEnabled = true;
    auto app = std::make_shared<Application>("fixture", BearerCredentials(callerToken, operatorToken),
        [&](const Route& route, BearerRole role, const std::optional<WorkflowMutation>& decoded,
            const HttpRequest& request) {
            ++calls;
            require(request.peerFingerprint == transport->fingerprint &&
                    !request.headers.containsKey("authorization") &&
                    (request.method == "GET" || request.method == "HEAD" ||
                     route.operation == Operation::CancelRun || request.body.length() > 0),
                    "the dispatcher did not receive a sanitized request");
            switch (route.operation) {
                case Operation::Approve:
                    require(role == BearerRole::Operator, "approval did not reach dispatch as an operator request");
                    if (!decoded.has_value()) {
                        ++legacyCalls;
                    } else {
                        require(decoded->revisionId == "rev" && decoded->digest == "digest",
                                "typed approval did not retain its revision and digest");
                    }
                    return Result<HttpResponse>::Success(HttpResponse{201, "application/json", request.body});
                case Operation::StartRun:
                    require(request.method == "POST" && request.path == "/api/v1/runs" && decoded.has_value(),
                            "start was not routed to the exact REST endpoint");
                    if (decoded->idempotencyKey == "ambiguous") {
                        return Result<HttpResponse>::Failure("lost response after posting");
                    }
                    if (decoded->idempotencyKey == "cli-key") {
                        require(cliEnabled && decoded->revisionId == "command-revision" && decoded->approvalId == "approval",
                                "CLI admission was dispatched without the live listener grant");
                        ++cliStarts;
                        return Result<HttpResponse>::Success(HttpResponse{
                            202, "application/json", ByteBuffer::FromUtf8("{\"id\":\"cli-run\",\"revision_id\":\"command-revision\"}\n"),
                        });
                    }
                    if (decoded->idempotencyKey == "native-key") {
                        require(decoded->revisionId == "rev" && decoded->target == "local" &&
                                decoded->approvalId == "approval" &&
                                request.body.decodeUtf8().find("\"idempotency_key\":\"native-key\"") != std::string::npos,
                                "native MCP start changed its admitted REST payload");
                        return Result<HttpResponse>::Success(HttpResponse{
                            202, "application/json", ByteBuffer::FromUtf8("{\"id\":\"existing-run\",\"revision_id\":\"rev\"}\n"),
                        });
                    }
                    require(decoded.has_value() && decoded->revisionId == "rev" && decoded->target == "local" &&
                            decoded->approvalId == "approval" && decoded->idempotencyKey == "key",
                            "typed start lost exact worker intent or idempotency key");
                    break;
                case Operation::ValidateWorkflow:
                    require(decoded.has_value() && request.method == "POST" && request.path == "/api/v1/workflow-revisions",
                            "typed validation did not use the workflow REST route");
                    if (decoded->yaml.size() == 15 * 1024) {
                        require(decoded->yaml == std::string(15 * 1024, 'x') && decoded->artifacts.count() == 0,
                                "the near-limit workflow source changed during validation");
                    } else {
                        require(decoded->yaml == "name: sample\n" && decoded->artifacts.count() == 1 &&
                                decoded->artifacts.at(0) == "out.txt", "typed validation lost workflow source or artifact selection");
                    }
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"revision_id\":\"fixture-revision\",\"diagnostics\":[]}\n"),
                    });
                case Operation::ReadRun:
                    require(role == BearerRole::Caller && !decoded.has_value() && request.method == "GET" &&
                            request.body.length() == 0 && request.path == "/api/v1/runs/" + route.resource,
                            "MCP run lookup did not use the scoped REST endpoint");
                    if (route.resource == "missing")
                        return Result<HttpResponse>::Success(HttpResponse{
                            404, "application/json", ByteBuffer::FromUtf8("{\"error\":\"run not found\"}\n"),
                        });
                    require(route.resource == "existing-run", "run lookup changed the supplied run ID");
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"id\":\"existing-run\",\"status\":\"succeeded\"}\n"),
                    });
                case Operation::ReadRunEvents:
                    require(route.resource == "existing-run" && route.query == "after=1" &&
                            request.method == "GET" && request.path == "/api/v1/runs/existing-run/events?after=1",
                            "MCP lifecycle read changed its cursor");
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"run_id\":\"existing-run\",\"events\":[],\"next_after\":1}\n"),
                    });
                case Operation::CancelRun:
                    require(route.resource == "existing-run" && request.method == "POST" &&
                            request.path == "/api/v1/runs/existing-run/cancel" && request.body.length() == 0,
                            "MCP cancellation changed the admitted run");
                    return Result<HttpResponse>::Success(HttpResponse{
                        202, "application/json", ByteBuffer::FromUtf8("{\"id\":\"existing-run\",\"cancel_requested\":true}\n"),
                    });
                case Operation::ReadCapability:
                    require(request.method == "GET" && request.path == "/api/v1/capabilities/" + route.resource,
                            "generic MCP dispatch did not read the exact live capability contract");
                    if (route.resource == "dockpipe.browser.action")
                        return Result<HttpResponse>::Success(HttpResponse{
                            200, "application/json", ByteBuffer::FromUtf8(R"({"name":"dockpipe.browser.action","mcp_image_field":"image"})"),
                        });
                    if (route.resource == "dockpipe.disabled")
                        return Result<HttpResponse>::Success(HttpResponse{404, "application/json", {}});
                    require(route.resource == "dockpipe.environment.list" || route.resource == "dockpipe.environment.save",
                            "unexpected capability descriptor");
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"name\":\"" + route.resource + "\"}"),
                    });
                case Operation::InvokeCapability: {
                    require(role == BearerRole::Caller && !decoded.has_value() && request.method == "POST" &&
                            request.path == "/api/v1/capabilities/" + route.resource, "MCP capability changed its REST operation");
                    const auto body = request.body.decodeUtf8();
                    if (route.resource == "dockpipe.environment.list") {
                        require(body == R"({"z": [1, {"label":"brace } and quote \" "}], "a": true})",
                                "generic adapter changed opaque argument bytes");
                        return Result<HttpResponse>::Success(HttpResponse{
                            200, "application/json", ByteBuffer::FromUtf8(R"([{"name":"local"}])"),
                        });
                    }
                    if (route.resource == "dockpipe.browser.action") {
                        require(body == R"({"id":"browser-fixture","command":{"kind":"viewport"}})" ||
                                body == R"({"id":"browser-fixture","command":{"kind":"viewport-resize","width":640,"height":480}})",
                                "unbounded browser command reached the REST adapter");
                        return Result<HttpResponse>::Success(HttpResponse{
                            200, "application/json", ByteBuffer::FromUtf8(R"({"viewport":{"width":640,"height":480},"ready":true})"),
                        });
                    }
                    if (route.resource == "dockpipe.environment.save")
                        return Result<HttpResponse>::Failure("lost capability mutation response");

                    require(body.find("existing-run") != std::string::npos, "MCP capability changed its run scope");
                    if (route.resource == "dockpipe.run.monitor") {
                        require(body.find("\"summary\":true") != std::string::npos, "monitor lost its bounded summary flag");
                        return Result<HttpResponse>::Success(HttpResponse{
                            200, "application/json", ByteBuffer::FromUtf8("{\"id\":\"existing-run\",\"status\":\"success\"}\n"),
                        });
                    }
                    if (route.resource == "dockpipe.run.monitor.log")
                        return Result<HttpResponse>::Success(HttpResponse{
                            200, "application/json", ByteBuffer::FromUtf8("{\"id\":\"existing-run\",\"log\":{\"data\":\"b2s=\"}}\n"),
                        });
                    if (route.resource == "dockpipe.run.monitor.cancel")
                        return Result<HttpResponse>::Success(HttpResponse{
                            200, "application/json", ByteBuffer::FromUtf8("{\"id\":\"existing-run\",\"cancel_requested\":true}\n"),
                        });
                    if (route.resource == "dockpipe.run.artifacts.list")
                        return Result<HttpResponse>::Success(HttpResponse{
                            200, "application/json", ByteBuffer::FromUtf8("[{\"path\":\"result.txt\",\"size\":51}]\n"),
                        });
                    require(route.resource == "dockpipe.run.artifacts.read" &&
                            body.find("\"path\":\"result.txt\"") != std::string::npos &&
                            body.find("\"offset\":32") != std::string::npos && body.find("\"limit\":16") != std::string::npos,
                            "artifact read lost its file identity or byte range");
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"path\":\"result.txt\",\"offset\":32,\"next_offset\":48,\"data\":\"b2s=\"}\n"),
                    });
                }
                case Operation::Mcp:
                    require(role == BearerRole::Caller, "operator reached the caller-only MCP operation");
                    break;
                case Operation::ReadApproval:
                    require(route.resource == "fixture-revision" && request.path == "/api/v1/approval-requests/fixture-revision",
                            "approval request lost its revision");
                    require(role == BearerRole::Caller || role == BearerRole::Operator, "review audience was lost");
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"revision_id\":\"fixture-revision\",\"status\":\"pending\"}\n"),
                    });
                case Operation::ReadRevision:
                    require(request.method == "GET" && request.path == "/api/v1/workflow-revisions/fixture-revision",
                            "revision read did not preserve its scope");
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"id\":\"fixture-revision\",\"digest\":\"digest\"}\n"),
                    });
                case Operation::PlanWorkflow:
                    require(request.method == "GET" && request.path == "/api/v1/workflow-plans/fixture-revision",
                            "plan read did not preserve its scope");
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"revision_id\":\"fixture-revision\",\"steps\":[]}\n"),
                    });
                case Operation::ListCommands:
                    require(request.path == "/api/v1/cli/commands", "CLI guide changed its REST route");
                    if (!cliEnabled)
                        return Result<HttpResponse>::Success(HttpResponse{404, "text/plain", {}});
                    if (request.method == "HEAD")
                        return Result<HttpResponse>::Success(HttpResponse{200, "application/json", {}});
                    require(request.method == "GET", "CLI guide used an unexpected method");
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"sections\":[{\"title\":\"Fixture\"}]}\n"),
                    });
                case Operation::PrepareCommand:
                    require(cliEnabled && request.method == "POST" && request.path == "/api/v1/command-revisions" &&
                            request.body.decodeUtf8() == R"({"arguments":["--help","two words"]})",
                            "CLI preparation changed the exact argument vector");
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"revision_id\":\"command-revision\",\"diagnostics\":[]}\n"),
                    });
                case Operation::ListRuns:
                    require(request.method == "GET" && request.path == "/api/v1/runs", "run listing changed the REST route");
                    return Result<HttpResponse>::Success(HttpResponse{
                        200, "application/json", ByteBuffer::FromUtf8("{\"runs\":[]}\n"),
                    });
                default:
                    throw std::runtime_error("unexpected dispatch");
            }
            return Result<HttpResponse>::Success(HttpResponse{200, "application/json", request.body});
        });
    auto allowed = List<std::string>::Empty();
    allowed.add(transport->fingerprint);
    Server server(transport, app, allowed);
    const auto request = [&](std::string method, const std::string& path, const std::string& header,
                             std::string origin = "", std::string host = "fixture", std::string body = "{}",
                             std::string extraHeaders = "") {
        std::string raw = std::move(method) + " " + path + " HTTP/1.1\r\nHost: " + host + "\r\n";
        if (!header.empty())
            raw += "Authorization: " + header + "\r\n";
        if (!origin.empty())
            raw += "Origin: " + origin + "\r\n";
        raw += extraHeaders + "Content-Length: " + std::to_string(body.size()) + "\r\n\r\n" + body;
        transport->input = ByteBuffer::FromUtf8(raw);
        return send(server);
    };
    const auto caller = "Bearer " + callerToken;
    const auto operatorBearer = "Bearer " + operatorToken;
    require(request("POST", "/api/v1/approvals", operatorBearer, "", "fixture",
                    R"({"Revision_ID":"rev","digest":"digest"})") == 201, "typed approval did not reach the service");
    require(request("POST", "/api/v1/runs", caller, "", "fixture",
                    R"({"revision_id":"rev","target":"local","approval_id":"approval","idempotency_key":"key"})") == 200,
            "typed start did not reach the service");
    require(request("POST", "/api/v1/workflow-revisions", caller, "", "fixture",
                    R"({"yaml":"name: sample\n","artifacts":["out.txt"]})") == 200,
            "typed workflow validation did not reach the service");
    require(request("POST", "/api/v1/approvals", operatorBearer, "", "fixture",
                    R"({"revision_id":"one","revision_id":"two"})") == 201 && legacyCalls == 1,
            "duplicate fields no longer reach the compatibility backend");
    require(request("POST", "/api/v1/approvals", operatorBearer, "", "fixture", R"({"extra":"value"})") == 400 &&
            transport->output.decodeUtf8().ends_with("{\"error\":\"expected one bounded JSON request\"}\n"),
            "unknown approval fields were dispatched or changed the error shape");
    require(request("POST", "/api/v1/runs", caller, "", "fixture", R"({"target":true})") == 400 &&
            request("POST", "/api/v1/workflow-revisions", caller, "", "fixture", R"({"yaml":"text"} {})") == 400,
            "malformed workflow request was dispatched");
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

    const std::string protocolHeaders =
        "Content-Type: application/json\r\nAccept: application/json, text/event-stream\r\n"
        "MCP-Protocol-Version: 2025-11-25\r\n";
    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"dockpipe.run.get","arguments":{"run_id":"existing-run"}}})",
                    protocolHeaders) == 200, "native MCP run lookup did not complete");
    const auto lookupResponse = transport->output.decodeUtf8();
    require(lookupResponse.find("\"id\":7") != std::string::npos &&
            lookupResponse.find("\"structuredContent\":{\"id\":\"existing-run\",\"status\":\"succeeded\"}") != std::string::npos,
            "native MCP run lookup lost its JSON-RPC ID or structured result");

    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":"lookup","method":"tools/call","params":{"name":"dockpipe.run.get","arguments":{"run_id":"missing"}}})",
                    protocolHeaders) == 200, "missing run did not return an MCP tool error");
    const auto missingResponse = transport->output.decodeUtf8();
    require(missingResponse.find("\"id\":\"lookup\"") != std::string::npos &&
            missingResponse.find("\"isError\":true") != std::string::npos &&
            missingResponse.find("run not found") != std::string::npos, "native missing run changed the tool error");

    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"dockpipe.workflow.run","arguments":{"revision_id":"rev","target":"local","approval_id":"approval","idempotency_key":"native-key"}}})",
                    protocolHeaders) == 200 &&
            transport->output.decodeUtf8().find("\"structuredContent\":{\"id\":\"existing-run\"") != std::string::npos,
            "native start lost the stable run ID");
    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"dockpipe.run.events","arguments":{"run_id":"existing-run","after":1}}})",
                    protocolHeaders) == 200 &&
            transport->output.decodeUtf8().find("\"next_after\":1") != std::string::npos, "native event read lost its cursor");
    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"dockpipe.run.cancel","arguments":{"run_id":"existing-run"}}})",
                    protocolHeaders) == 200 &&
            transport->output.decodeUtf8().find("\"cancel_requested\":true") != std::string::npos,
            "native cancellation lost its acknowledgement");

    const int beforeAmbiguousStart = calls;
    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"dockpipe.workflow.run","arguments":{"revision_id":"rev","target":"local","approval_id":"approval","idempotency_key":"ambiguous"}}})",
                    protocolHeaders) == 200 && calls == beforeAmbiguousStart + 1 &&
            transport->output.decodeUtf8().find("\"isError\":true") != std::string::npos,
            "the adapter replayed a mutation after losing the backend reply");

    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"dockpipe.workflow.validate","arguments":{"yaml":"name: sample\n","artifacts":["out.txt"]}}})",
                    protocolHeaders) == 200 &&
            transport->output.decodeUtf8().find("\"structuredContent\":{\"diagnostics\":[]") != std::string::npos,
            "MCP validation did not use the typed REST result");

    const std::string nearLimit = "{\"jsonrpc\":\"2.0\",\"id\":15,\"method\":\"tools/call\",\"params\":{"
        "\"name\":\"dockpipe.workflow.validate\",\"arguments\":{\"yaml\":\"" + std::string(15 * 1024, 'x') + "\"}}}";
    require(request("POST", "/mcp", caller, "", "fixture", nearLimit, protocolHeaders) == 200 &&
            transport->output.decodeUtf8().find("\"structuredContent\":{\"diagnostics\":[]") != std::string::npos,
            "near-limit MCP workflow validation did not use the typed path");

    for (const auto* tool : {"dockpipe.workflow.revision.get", "dockpipe.workflow.plan", "dockpipe.approval.status"}) {
        const std::string input = "{\"jsonrpc\":\"2.0\",\"id\":13,\"method\":\"tools/call\",\"params\":{\"name\":\"" +
            std::string(tool) + "\",\"arguments\":{\"revision_id\":\"fixture-revision\"}}}";
        require(request("POST", "/mcp", caller, "", "fixture", input, protocolHeaders) == 200 &&
                transport->output.decodeUtf8().find("\"structuredContent\":{") != std::string::npos,
                "MCP review did not return a typed REST result");
    }
    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"dockpipe.run.list","arguments":{}}})",
                    protocolHeaders) == 200 &&
            transport->output.decodeUtf8().find("\"structuredContent\":{\"runs\":[]}") != std::string::npos,
            "MCP list lost its run inventory");

    struct CapabilityCase {
        const char* name;
        const char* arguments;
        const char* result;
    };
    const CapabilityCase capabilities[] = {
        {"dockpipe.run.monitor", R"({"run_id":"existing-run","summary":true})", R"("status":"success")"},
        {"dockpipe.run.monitor.log", R"({"run_id":"existing-run"})", R"("data":"b2s=")"},
        {"dockpipe.run.monitor.cancel", R"({"run_id":"existing-run"})", R"("cancel_requested":true)"},
        {"dockpipe.run.artifacts.list", R"({"id":"existing-run"})", R"("result":[{"path":"result.txt","size":51}])"},
        {"dockpipe.run.artifacts.read", R"({"id":"existing-run","path":"result.txt","offset":32,"limit":16})", R"("next_offset":48)"},
    };
    for (const auto& capability : capabilities) {
        const std::string input = "{\"jsonrpc\":\"2.0\",\"id\":16,\"method\":\"tools/call\",\"params\":{\"name\":\"" +
            std::string(capability.name) + "\",\"arguments\":" + capability.arguments + "}}";
        require(request("POST", "/mcp", caller, "", "fixture", input, protocolHeaders) == 200,
                "native monitor or artifact capability did not complete");
        const auto wire = transport->output.decodeUtf8();
        require(wire.find("\"structuredContent\":{\"result\":") != std::string::npos &&
                wire.find(capability.result) != std::string::npos, capability.name);
    }

    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":17,"method":"tools/call","params":{"name":"dockpipe.cli.commands","arguments":{}}})",
                    protocolHeaders) == 200 &&
            transport->output.decodeUtf8().find("\"sections\":[") != std::string::npos, "CLI guide response changed");
    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":18,"method":"tools/call","params":{"name":"dockpipe.cli.prepare","arguments":{"arguments":["--help","two words"]}}})",
                    protocolHeaders) == 200 &&
            transport->output.decodeUtf8().find("\"revision_id\":\"command-revision\"") != std::string::npos, "CLI revision changed");
    const std::string cliStart =
        R"({"jsonrpc":"2.0","id":19,"method":"tools/call","params":{"name":"dockpipe.cli.run","arguments":{"revision_id":"command-revision","target":"local","approval_id":"approval","idempotency_key":"cli-key"}}})";
    require(request("POST", "/mcp", caller, "", "fixture", cliStart, protocolHeaders) == 200 &&
            transport->output.decodeUtf8().find("\"id\":\"cli-run\"") != std::string::npos && cliStarts == 1,
            "the CLI tool did not admit the prepared command exactly once");

    cliEnabled = false;
    require(request("POST", "/mcp", caller, "", "fixture", cliStart, protocolHeaders) == 200 && cliStarts == 1,
            "a disabled CLI tool dispatched a run mutation");

    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"dockpipe.environment.list","arguments":{"z": [1, {"label":"brace } and quote \" "}], "a": true}}})",
                    protocolHeaders) == 200 &&
            transport->output.decodeUtf8().find(R"("structuredContent":{"result":[{"name":"local"}]})") != std::string::npos,
            "generic capability output lost its MCP array wrapper");

    for (const auto* tool : {"dockpipe.browser.action", "dockpipe.disabled"}) {
        const std::string input = "{\"jsonrpc\":\"2.0\",\"id\":21,\"method\":\"tools/call\",\"params\":{\"name\":\"" +
            std::string(tool) + "\",\"arguments\":{}}}";
        const int beforeFallback = calls;
        require(request("POST", "/mcp", caller, "", "fixture", input, protocolHeaders) == 200 && calls == beforeFallback + 2 &&
                transport->output.decodeUtf8().ends_with(input),
                "media or disabled capability did not keep its original MCP handling");
    }

    const int beforeAmbiguousCapability = calls;
    require(request("POST", "/mcp", caller, "", "fixture",
                    R"({"jsonrpc":"2.0","id":22,"method":"tools/call","params":{"name":"dockpipe.environment.save","arguments":{}}})",
                    protocolHeaders) == 200 && calls == beforeAmbiguousCapability + 2 &&
            transport->output.decodeUtf8().find("\"isError\":true") != std::string::npos,
            "generic capability was replayed after dispatch");

    for (const auto* command : {
             R"({"kind":"viewport"})",
             R"({"kind":"viewport-resize","width":640,"height":480})",
             R"({"kind":"viewport","Kind":"capture"})",
         }) {
        const std::string arguments = "{\"id\":\"browser-fixture\",\"command\":" + std::string(command) + "}";
        const std::string input =
            R"({"jsonrpc":"2.0","id":23,"method":"tools/call","params":{"name":"dockpipe.browser.action","arguments":)" +
            arguments + "}}";
        const int beforeViewport = calls;
        require(request("POST", "/mcp", caller, "", "fixture", input, protocolHeaders) == 200 &&
                calls == beforeViewport + 2, "browser action was dispatched more than once");
        const auto output = transport->output.decodeUtf8();
        if (arguments.find("capture") == std::string::npos)
            require(output.find(R"("structuredContent":{"result":)") != std::string::npos &&
                    output.find(R"("viewport":{"height":480,"width":640})") != std::string::npos,
                    "bounded browser viewport did not use the REST capability: " + output);
        else
            require(output.ends_with(input), "alternate command spelling changed the native action classification");
    }

    const int beforeWrongPeer = calls;
    const int closesBeforeWrongPeer = transport->closes;
    transport->fingerprint = std::string(64, 'b');
    require(request("POST", "/mcp", caller) == 403 && calls == beforeWrongPeer && transport->closes == closesBeforeWrongPeer + 1,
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
