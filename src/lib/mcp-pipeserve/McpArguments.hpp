// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#pragma once

#include <pipelang/model/byte_buffer.hpp>

#include <optional>

namespace dockpipe::mcp_http {

// Extract the original arguments object from an already validated MCP tool
// envelope so the SDK receives the caller's field spelling and ordering.
std::optional<pipelang::model::ByteBuffer> originalMcpArguments(const pipelang::model::ByteBuffer& envelope);

} // namespace dockpipe::mcp_http
