// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#include "McpRunLookup.hpp"

#include <pipelang/json/DocumentWriter.hpp>
#include <pipelang/json/ReaderAdapter.hpp>

#include <memory>
#include <string_view>

namespace dockpipe::mcp_http {
namespace {

namespace generated = dockpipe_mcp_routes::source;
namespace json = pipelang::json;
namespace json_api = generated::PipeLang::Json;
using Reader = json::ReaderAdapter<json_api::JsonReader, json_api::JsonReadLimits, json_api::JsonNode, json_api::JsonKind>;
using generated::Dockpipe::Mcp::Http::McpRunLookup;
using generated::Dockpipe::Mcp::Http::McpRunLookupDecoder;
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

std::optional<pipeserve::HttpResponse> writeReply(const McpRunLookup& lookup, const pipeserve::HttpResponse& reply) {
    if ((reply.status != 200 && reply.status != 404) || reply.contentType != "application/json" ||
        reply.body.length() > responseLimit)
        return std::nullopt;
    try {
        json::Reader reader;
        json::NodeHandle run;
        std::string text = "run not found";
        const bool missing = reply.status == 404;
        if (missing && reply.body.decodeUtf8() != "{\"error\":\"run not found\"}\n")
            return std::nullopt;
        if (!missing) {
            json::ReadLimits limits{responseLimit, 128, 16, responseLimit, 4096, 1 << 20};
            const auto document = reader.begin(limits);
            reader.append(document, reply.body.values());
            run = reader.complete(document);
            if (reader.kind(run) != json::Kind::Object)
                return std::nullopt;

            const auto id = reader.find(run, "id");
            if (!id || reader.kind(*id) != json::Kind::String || reader.scalarLength(*id) !=
                static_cast<std::int64_t>(lookup.runId.size()))
                return std::nullopt;
            const auto rawId = reader.scalarSlice(*id, 0, reader.scalarLength(*id));
            if (std::string_view(reinterpret_cast<const char*>(rawId.data()), rawId.size()) != lookup.runId)
                return std::nullopt;
            text = reply.body.decodeUtf8();
            if (!text.empty() && text.back() == '\n')
                text.pop_back();
        }

        json::DocumentValueWriter output(reader, responseLimit);
        auto& writer = output.writer();
        writer.beginObject();
        writer.name("jsonrpc");
        writer.text("2.0");
        writer.name("id");
        if (lookup.integerId)
            writer.integer(lookup.numberId);
        else
            writer.text(lookup.textId);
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
        if (missing) {
            writer.name("isError");
            writer.boolean(true);
        } else {
            writer.name("structuredContent");
            writer.borrowed(run);
        }
        writer.endObject();
        writer.endObject();
        return pipeserve::HttpResponse{200, "application/json", ByteBuffer(output.finish())};
    } catch (const json::ReadFailure&) {
        return std::nullopt;
    }
}

} // namespace

std::optional<pipeserve::HttpResponse> tryMcpRunLookup(
    const pipeserve::HttpRequest& request, BearerRole role, const Dispatch& dispatch) {
    if (!standardStreamablePost(request))
        return std::nullopt;
    McpRunLookupDecoder decoder(std::make_shared<Reader>());
    const auto decoded = decoder.Decode(request.body, {});
    if (!decoded.is_success())
        return std::nullopt;

    const auto& lookup = decoded.value();
    const Route route{Operation::ReadRun, Audience::Caller, lookup.runId, ""};
    pipeserve::HttpRequest rest;
    rest.method = "GET";
    rest.path = "/api/v1/runs/" + lookup.runId;
    rest.peerFingerprint = request.peerFingerprint;
    rest.headers.add("accept", "application/json");
    const auto result = dispatch(route, role, std::nullopt, rest);
    if (!result.is_success())
        return std::nullopt;
    return writeReply(lookup, result.value());
}

} // namespace dockpipe::mcp_http
