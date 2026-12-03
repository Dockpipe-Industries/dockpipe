// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#include "McpArguments.hpp"

#include <string_view>

namespace dockpipe::mcp_http {
namespace {

std::size_t quotedEnd(std::string_view bytes, std::size_t begin) {
    for (std::size_t index = begin + 1; index < bytes.size(); ++index) {
        if (bytes[index] == '"')
            return index + 1;
        if (bytes[index] == '\\')
            ++index;
    }
    return std::string_view::npos;
}

std::size_t objectEnd(std::string_view bytes, std::size_t begin) {
    int depth = 0;
    for (std::size_t index = begin; index < bytes.size(); ++index) {
        const char character = bytes[index];
        if (character == '"') {
            const auto end = quotedEnd(bytes, index);
            if (end == std::string_view::npos)
                break;
            index = end - 1;
        } else if (character == '{' || character == '[') {
            ++depth;
        } else if (character == '}' || character == ']') {
            if (--depth == 0)
                return index + 1;
        }
    }
    return std::string_view::npos;
}

} // namespace

std::optional<pipelang::model::ByteBuffer> originalMcpArguments(const pipelang::model::ByteBuffer& envelope) {
    const auto& input = envelope.values();
    const std::string_view bytes(reinterpret_cast<const char*>(input.data()), input.size());
    int depth = 0;
    for (std::size_t index = 0; index < bytes.size(); ++index) {
        const char character = bytes[index];
        if (character == '{' || character == '[') {
            ++depth;
        } else if (character == '}' || character == ']') {
            --depth;
        } else if (character == '"') {
            const auto end = quotedEnd(bytes, index);
            if (end == std::string_view::npos)
                return std::nullopt;
            if (depth == 2 && bytes.substr(index, end - index) == "\"arguments\"") {
                const auto colon = bytes.find_first_not_of(" \t\r\n", end);
                if (colon == std::string_view::npos || bytes[colon] != ':')
                    return std::nullopt;
                const auto start = bytes.find_first_not_of(" \t\r\n", colon + 1);
                if (start == std::string_view::npos || bytes[start] != '{')
                    return std::nullopt;
                const auto finish = objectEnd(bytes, start);
                if (finish == std::string_view::npos)
                    return std::nullopt;
                return envelope.slice(static_cast<std::int64_t>(start), static_cast<std::int64_t>(finish - start));
            }
            index = end - 1;
        }
    }
    return std::nullopt;
}

} // namespace dockpipe::mcp_http
