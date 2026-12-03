// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#include "LoopbackDispatch.hpp"

#include <curl/curl.h>

#include <array>
#include <cctype>
#include <memory>
#include <stdexcept>
#include <string_view>
#include <utility>
#include <vector>

namespace dockpipe::mcp_http {
namespace {

using pipelang::model::ByteBuffer;
using Response = pipelang::model::Result<pipeserve::HttpResponse>;

constexpr std::size_t responseLimit = 64 * 1024;
constexpr std::size_t responseHeaderLimit = 8 * 1024;

struct Reply {
    std::vector<std::uint8_t> body;
    std::string authenticate;
    std::string allow;
    std::string sessionId;
    std::size_t headerBytes = 0;
    bool oversized = false;
};

Response unavailable(bool oversized) {
    const char* body = oversized ? "{\"error\":\"DockPipe response exceeds PipeServe preview bounds\"}\n"
                                 : "{\"error\":\"the loopback DockPipe service is unavailable\"}\n";
    return Response::Success(pipeserve::HttpResponse{502, "application/json", ByteBuffer::FromUtf8(body)});
}

bool headerIs(std::string_view line, std::string_view key) {
    if (line.size() <= key.size() || line[key.size()] != ':')
        return false;
    for (std::size_t index = 0; index < key.size(); ++index) {
        if (std::tolower(static_cast<unsigned char>(line[index])) != key[index])
            return false;
    }
    return true;
}

std::string fieldValue(std::string_view line, std::size_t offset) {
    line.remove_prefix(offset + 1);
    const auto first = line.find_first_not_of(" \t\r\n");
    if (first == std::string_view::npos)
        return {};
    const auto last = line.find_last_not_of(" \t\r\n");
    return std::string(line.substr(first, last - first + 1));
}

std::size_t receiveHeader(char* data, std::size_t size, std::size_t count, void* state) noexcept {
    auto& reply = *static_cast<Reply*>(state);
    if (size != 1 || count > responseHeaderLimit - reply.headerBytes) {
        reply.oversized = true;
        return 0;
    }
    reply.headerBytes += count;
    try {
        const std::string_view line(data, count);
        if (line.starts_with("HTTP/")) {
            reply.authenticate.clear();
            reply.allow.clear();
            reply.sessionId.clear();
        } else if (headerIs(line, "www-authenticate")) {
            reply.authenticate = fieldValue(line, 16);
        } else if (headerIs(line, "allow")) {
            reply.allow = fieldValue(line, 5);
        } else if (headerIs(line, "mcp-session-id")) {
            reply.sessionId = fieldValue(line, 14);
        }
        return count;
    } catch (...) {
        return 0;
    }
}

std::size_t receiveBody(char* data, std::size_t size, std::size_t count, void* state) noexcept {
    auto& reply = *static_cast<Reply*>(state);
    if (size != 1 || count > responseLimit - reply.body.size()) {
        reply.oversized = true;
        return 0;
    }
    try {
        const auto* first = reinterpret_cast<const std::uint8_t*>(data);
        reply.body.insert(reply.body.end(), first, first + count);
        return count;
    } catch (...) {
        return 0;
    }
}

using Headers = std::unique_ptr<curl_slist, decltype(&curl_slist_free_all)>;

bool appendHeader(Headers& headers, const std::string& field) {
    auto* list = curl_slist_append(headers.get(), field.c_str());
    if (!list)
        return false;
    headers.release();
    headers.reset(list);
    return true;
}

} // namespace

LoopbackDispatch::LoopbackDispatch(std::uint16_t servicePort, std::string callerToken, std::string operatorToken)
    : baseUrl_("http://127.0.0.1:" + std::to_string(servicePort)),
      callerAuthorization_("Authorization: Bearer " + std::move(callerToken)),
      operatorAuthorization_("Authorization: Bearer " + std::move(operatorToken)) {
    if (servicePort == 0)
        throw std::invalid_argument("a loopback DockPipe service port is required");
}

Response LoopbackDispatch::operator()(const Route&, BearerRole role,
                                      const std::optional<WorkflowMutation>&,
                                      const pipeserve::HttpRequest& request) const {
    if (role != BearerRole::Caller && role != BearerRole::Operator)
        return Response::Failure("a verified DockPipe bearer role is required");

    std::unique_ptr<CURL, decltype(&curl_easy_cleanup)> transfer(curl_easy_init(), curl_easy_cleanup);
    if (!transfer)
        return unavailable(false);
    Headers headers(nullptr, curl_slist_free_all);
    if (!appendHeader(headers, role == BearerRole::Operator ? operatorAuthorization_ : callerAuthorization_))
        return unavailable(false);
    constexpr std::array fields{"accept", "content-type", "mcp-protocol-version", "mcp-session-id", "last-event-id"};
    for (const auto* field : fields) {
        const auto value = request.headers.tryGet(field);
        if (value.has_value() && !appendHeader(headers, std::string(field) + ": " + value.value()))
            return unavailable(false);
    }

    Reply reply;
    const auto& bytes = request.body.values();
    auto* handle = transfer.get();
    if (curl_easy_setopt(handle, CURLOPT_URL, baseUrl_.c_str()) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_REQUEST_TARGET, request.path.c_str()) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_CUSTOMREQUEST, request.method.c_str()) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_HTTPHEADER, headers.get()) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_PROXY, "") != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_FOLLOWLOCATION, 0L) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_CONNECTTIMEOUT_MS, 1500L) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_TIMEOUT_MS, 7000L) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_NOSIGNAL, 1L) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_WRITEFUNCTION, receiveBody) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_WRITEDATA, &reply) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_HEADERFUNCTION, receiveHeader) != CURLE_OK ||
        curl_easy_setopt(handle, CURLOPT_HEADERDATA, &reply) != CURLE_OK)
        return unavailable(false);

    if (request.method == "HEAD") {
        if (curl_easy_setopt(handle, CURLOPT_NOBODY, 1L) != CURLE_OK)
            return unavailable(false);
    } else if (request.method == "POST" || !bytes.empty()) {
        const char* content = bytes.empty() ? "" : reinterpret_cast<const char*>(bytes.data());
        if (curl_easy_setopt(handle, CURLOPT_POSTFIELDSIZE_LARGE, static_cast<curl_off_t>(bytes.size())) != CURLE_OK ||
            curl_easy_setopt(handle, CURLOPT_POSTFIELDS, content) != CURLE_OK)
            return unavailable(false);
    }

    long status = 0;
    char* contentType = nullptr;
    if (curl_easy_perform(handle) != CURLE_OK ||
        curl_easy_getinfo(handle, CURLINFO_RESPONSE_CODE, &status) != CURLE_OK ||
        curl_easy_getinfo(handle, CURLINFO_CONTENT_TYPE, &contentType) != CURLE_OK ||
        status < 200 || status > 599)
        return unavailable(reply.oversized);

    pipeserve::HttpResponse response{
        status, contentType ? contentType : "application/octet-stream", ByteBuffer(std::move(reply.body)),
    };
    if (!reply.authenticate.empty())
        response.headers.add("WWW-Authenticate", reply.authenticate);
    if (!reply.allow.empty())
        response.headers.add("Allow", reply.allow);
    if (!reply.sessionId.empty())
        response.headers.add("Mcp-Session-Id", reply.sessionId);
    return Response::Success(std::move(response));
}

} // namespace dockpipe::mcp_http
