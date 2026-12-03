// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#include "McpWorkflowCalls.hpp"
#include "McpArguments.hpp"

#include <pipelang/json/DocumentWriter.hpp>
#include <pipelang/json/ReaderAdapter.hpp>

#include <memory>
#include <string_view>
#include <utility>

namespace dockpipe::mcp_http {
namespace {

namespace generated = dockpipe_mcp_routes::source;
namespace json = pipelang::json;
namespace json_api = generated::PipeLang::Json;
using Reader = json::ReaderAdapter<json_api::JsonReader, json_api::JsonReadLimits, json_api::JsonNode, json_api::JsonKind>;
using generated::Dockpipe::Mcp::Http::McpWorkflowCall;
using generated::Dockpipe::Mcp::Http::McpWorkflowCallDecoder;
using pipelang::model::ByteBuffer;

constexpr std::int64_t responseLimit = 64 << 10;

bool standardStreamablePost(const pipeserve::HttpRequest& request) {
    const auto content = request.headers.tryGet("content-type");
    const auto accept = request.headers.tryGet("accept");
    const auto version = request.headers.tryGet("mcp-protocol-version");
    return request.method == "POST" && content.has_value() && content.value() == "application/json" &&
           accept.has_value() && accept.value() == "application/json, text/event-stream" &&
           version.has_value() && version.value() == "2025-11-25" &&
           !request.headers.containsKey("mcp-session-id");
}

bool mutation(const McpWorkflowCall& call) {
    return call.operation == Operation::StartRun || call.operation == Operation::CancelRun ||
           call.operation == Operation::ValidateWorkflow || call.operation == Operation::PrepareCommand ||
           call.capability == "dockpipe.run.monitor.cancel" || call.registryCapability;
}

std::string scalarString(json::Reader& reader, json::NodeHandle value) {
    const auto bytes = reader.scalarSlice(value, 0, reader.scalarLength(value));
    return std::string(bytes.begin(), bytes.end());
}

pipeserve::HttpResponse writeEnvelope(json::Reader& reader, const McpWorkflowCall& call,
                                     std::string_view text, std::optional<json::NodeHandle> result) {
    json::DocumentValueWriter output(reader, responseLimit);
    auto& writer = output.writer();
    writer.beginObject();
    writer.name("jsonrpc");
    writer.text("2.0");
    writer.name("id");
    if (call.integerId)
        writer.integer(call.numberId);
    else
        writer.text(call.textId);
    writer.name("result");
    writer.beginObject();
    writer.name("content");
    writer.beginArray();
    writer.beginObject();
    writer.name("type");
    writer.text("text");
    writer.name("text");
    writer.text(text);
    writer.endObject();
    writer.endArray();
    if (result) {
        writer.name("structuredContent");
        if (call.operation == Operation::InvokeCapability) {
            writer.beginObject();
            writer.name("result");
            writer.borrowed(*result);
            writer.endObject();
        } else {
            writer.borrowed(*result);
        }
    } else {
        writer.name("isError");
        writer.boolean(true);
    }
    writer.endObject();
    writer.endObject();
    return pipeserve::HttpResponse{200, "application/json", ByteBuffer(output.finish())};
}

std::optional<pipeserve::HttpResponse> writeReply(const McpWorkflowCall& call, const pipeserve::HttpResponse& reply) {
    if (reply.contentType != "application/json" || reply.body.length() > responseLimit)
        return std::nullopt;
    try {
        json::Reader reader;
        json::ReadLimits limits{responseLimit, 2048, 16, responseLimit, 4096, 1 << 20};
        const auto document = reader.begin(limits);
        reader.append(document, reply.body.values());
        const auto result = reader.complete(document);
        const int successStatus = call.operation == Operation::StartRun || call.operation == Operation::CancelRun ? 202 : 200;
        if (reply.status != successStatus) {
            if (reader.kind(result) != json::Kind::Object || reply.status < 400 || reply.status >= 600)
                return std::nullopt;
            const auto failure = reader.find(result, "error");
            if (reader.count(result) != 1 || !failure || reader.kind(*failure) != json::Kind::String)
                return std::nullopt;
            return writeEnvelope(reader, call, scalarString(reader, *failure), std::nullopt);
        }

        const bool artifactList = call.capability == "dockpipe.run.artifacts.list";
        if (!call.registryCapability && reader.kind(result) != (artifactList ? json::Kind::Array : json::Kind::Object))
            return std::nullopt;

        const char* listField = nullptr;
        if (call.operation == Operation::ValidateWorkflow || call.operation == Operation::PrepareCommand)
            listField = "diagnostics";
        else if (call.operation == Operation::ListRuns)
            listField = "runs";
        else if (call.operation == Operation::ListCommands)
            listField = "sections";
        if (listField) {
            const auto entries = reader.find(result, listField);
            if (!entries || reader.kind(*entries) != json::Kind::Array)
                return std::nullopt;
        } else if (!artifactList && !call.registryCapability) {
            const char* identityField = "id";
            std::string_view identity = call.resource;
            if (call.operation == Operation::StartRun) {
                identityField = "revision_id";
                identity = call.payload.revisionId;
            } else if (call.operation == Operation::ReadRunEvents) {
                identityField = "run_id";
            } else if (call.operation == Operation::PlanWorkflow || call.operation == Operation::ReadApproval) {
                identityField = "revision_id";
            } else if (call.capability == "dockpipe.run.artifacts.read") {
                identityField = "path";
                identity = call.artifactPath;
                const auto offset = reader.find(result, "offset");
                if (!offset || reader.kind(*offset) != json::Kind::Number || reader.integer(*offset) != call.offset)
                    return std::nullopt;
            }
            const auto returned = reader.find(result, identityField);
            if (!returned || reader.kind(*returned) != json::Kind::String || scalarString(reader, *returned) != identity)
                return std::nullopt;
        }
        if (call.browserViewport && (reader.kind(result) != json::Kind::Object || reader.find(result, "image")))
            return std::nullopt;
        std::string text = reply.body.decodeUtf8();
        if (!text.empty() && text.back() == '\n')
            text.pop_back();
        return writeEnvelope(reader, call, text, result);
    } catch (const json::ReadFailure&) {
        return std::nullopt;
    }
}

ByteBuffer startBody(const WorkflowMutation& start) {
    json::Reader reader;
    json::DocumentValueWriter output(reader, 4096);
    auto& writer = output.writer();
    writer.beginObject();
    writer.name("revision_id");
    writer.text(start.revisionId);
    writer.name("target");
    writer.text(start.target);
    writer.name("approval_id");
    writer.text(start.approvalId);
    writer.name("idempotency_key");
    writer.text(start.idempotencyKey);
    writer.endObject();
    return ByteBuffer(output.finish());
}

ByteBuffer validationBody(const WorkflowMutation& input) {
    json::Reader reader;
    json::DocumentValueWriter output(reader, 16384);
    auto& writer = output.writer();
    writer.beginObject();
    writer.name("yaml");
    writer.text(input.yaml);
    if (input.artifacts.count() != 0) {
        writer.name("artifacts");
        writer.beginArray();
        for (std::int64_t index = 0; index < input.artifacts.count(); ++index)
            writer.text(input.artifacts.at(index));
        writer.endArray();
    }
    writer.endObject();
    return ByteBuffer(output.finish());
}

ByteBuffer commandBody(const McpWorkflowCall& call) {
    json::Reader reader;
    json::DocumentValueWriter output(reader, 16384);
    auto& writer = output.writer();
    writer.beginObject();
    writer.name("arguments");
    writer.beginArray();
    for (std::int64_t index = 0; index < call.arguments.count(); ++index)
        writer.text(call.arguments.at(index));
    writer.endArray();
    writer.endObject();
    return ByteBuffer(output.finish());
}

bool commandToolsEnabled(const pipeserve::HttpRequest& incoming, BearerRole role, const Dispatch& dispatch) {
    pipeserve::HttpRequest support;
    support.method = "HEAD";
    support.path = "/api/v1/cli/commands";
    support.peerFingerprint = incoming.peerFingerprint;
    const Route route{Operation::ListCommands, Audience::Caller, "", ""};
    const auto enabled = dispatch(route, role, std::nullopt, support);
    return enabled.is_success() && enabled.value().status == 200;
}

bool usesStructuredCapability(const McpWorkflowCall& call, const pipeserve::HttpRequest& incoming,
                              BearerRole role, const Dispatch& dispatch) {
    pipeserve::HttpRequest metadata;
    metadata.method = "GET";
    metadata.path = "/api/v1/capabilities/" + call.capability;
    metadata.peerFingerprint = incoming.peerFingerprint;
    metadata.headers.add("accept", "application/json");
    const Route route{Operation::ReadCapability, Audience::Caller, call.capability, ""};
    const auto found = dispatch(route, role, std::nullopt, metadata);
    if (!found.is_success() || found.value().status != 200 || found.value().contentType != "application/json")
        return false;
    try {
        json::Reader reader;
        json::ReadLimits limits{responseLimit, 4096, 64, responseLimit, responseLimit, 1 << 20};
        const auto document = reader.begin(limits);
        reader.append(document, found.value().body.values());
        const auto descriptor = reader.complete(document);
        if (reader.kind(descriptor) != json::Kind::Object)
            return false;
        const auto imageField = reader.find(descriptor, "mcp_image_field");
        if (imageField && (!call.browserViewport || reader.kind(*imageField) != json::Kind::String ||
                           scalarString(reader, *imageField) != "image"))
            return false;
        const auto name = reader.find(descriptor, "name");
        return name && reader.kind(*name) == json::Kind::String && scalarString(reader, *name) == call.capability;
    } catch (const json::ReadFailure&) {
        return false;
    }
}

ByteBuffer capabilityBody(const McpWorkflowCall& call) {
    json::Reader reader;
    json::DocumentValueWriter output(reader, 16384);
    auto& writer = output.writer();
    writer.beginObject();
    const bool artifact = call.capability == "dockpipe.run.artifacts.list" ||
                          call.capability == "dockpipe.run.artifacts.read";
    writer.name(artifact ? "id" : "run_id");
    writer.text(call.resource);
    if (call.summary) {
        writer.name("summary");
        writer.boolean(true);
    }
    if (call.capability == "dockpipe.run.artifacts.read") {
        writer.name("path");
        writer.text(call.artifactPath);
        if (call.offset != 0) {
            writer.name("offset");
            writer.integer(call.offset);
        }
        if (call.limit != 0) {
            writer.name("limit");
            writer.integer(call.limit);
        }
    }
    writer.endObject();
    return ByteBuffer(output.finish());
}

pipeserve::HttpRequest restRequest(const McpWorkflowCall& call, const pipeserve::HttpRequest& incoming,
                                  const Route& route, const std::optional<ByteBuffer>& original) {
    pipeserve::HttpRequest rest;
    rest.method = mutation(call) || !call.capability.empty() ? "POST" : "GET";
    rest.path = "/api/v1/runs";
    rest.peerFingerprint = incoming.peerFingerprint;
    rest.headers.add("accept", "application/json");

    switch (call.operation) {
        case Operation::InvokeCapability:
            rest.path = "/api/v1/capabilities/" + call.capability;
            rest.body = original ? *original : capabilityBody(call);
            rest.headers.add("content-type", "application/json");
            break;
        case Operation::StartRun:
            rest.body = startBody(call.payload);
            rest.headers.add("content-type", "application/json");
            break;
        case Operation::ValidateWorkflow:
            rest.path = "/api/v1/workflow-revisions";
            rest.body = validationBody(call.payload);
            rest.headers.add("content-type", "application/json");
            break;
        case Operation::ListCommands:
            rest.path = "/api/v1/cli/commands";
            break;
        case Operation::PrepareCommand:
            rest.path = "/api/v1/command-revisions";
            rest.body = commandBody(call);
            rest.headers.add("content-type", "application/json");
            break;
        case Operation::ReadRevision:
            rest.path = "/api/v1/workflow-revisions/" + call.resource;
            break;
        case Operation::PlanWorkflow:
            rest.path = "/api/v1/workflow-plans/" + call.resource;
            break;
        case Operation::ReadApproval:
            rest.path = "/api/v1/approval-requests/" + call.resource;
            break;
        case Operation::ReadRun:
            rest.path += "/" + call.resource;
            break;
        case Operation::ReadRunEvents:
            rest.path += "/" + call.resource + "/events?" + route.query;
            break;
        case Operation::CancelRun:
            rest.path += "/" + call.resource + "/cancel";
            break;
        default:
            break;
    }
    return rest;
}

} // namespace

std::optional<pipeserve::HttpResponse> tryMcpWorkflowCall(
    const pipeserve::HttpRequest& request, BearerRole role, const Dispatch& dispatch) {
    if (!standardStreamablePost(request))
        return std::nullopt;
    McpWorkflowCallDecoder decoder(std::make_shared<Reader>());
    const auto decoded = decoder.Decode(request.body, {});
    if (!decoded.is_success())
        return std::nullopt;

    const auto& call = decoded.value();
    if (call.requiresCommandTools && !commandToolsEnabled(request, role, dispatch))
        return std::nullopt;
    std::optional<ByteBuffer> original;
    if (call.registryCapability) {
        original = originalMcpArguments(request.body);
        if (!original || !usesStructuredCapability(call, request, role, dispatch))
            return std::nullopt;
    }

    const auto query = call.operation == Operation::ReadRunEvents ? "after=" + std::to_string(call.after) : "";
    const Route route{call.operation, Audience::Caller, call.capability.empty() ? call.resource : call.capability, query};
    pipeserve::HttpRequest rest;
    try {
        rest = restRequest(call, request, route, original);
    } catch (const json::ReadFailure&) {
        return std::nullopt;
    }
    const auto payload = call.operation == Operation::StartRun || call.operation == Operation::ValidateWorkflow
        ? std::optional<WorkflowMutation>(call.payload) : std::nullopt;
    const auto result = dispatch(route, role, payload, rest);
    if (result.is_success()) {
        auto reply = writeReply(call, result.value());
        if (reply)
            return reply;
    }
    if (!mutation(call))
        return std::nullopt;

    // The backend might have committed a mutation before the
    // reply became unavailable. Give the caller an error without replaying it.
    json::Reader reader;
    return writeEnvelope(reader, call, "workflow REST service is unavailable", std::nullopt);
}

} // namespace dockpipe::mcp_http
