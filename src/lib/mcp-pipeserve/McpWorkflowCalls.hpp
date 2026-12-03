// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#pragma once

#include "Application.hpp"

namespace dockpipe::mcp_http {

std::optional<pipeserve::HttpResponse> tryMcpWorkflowCall(
    const pipeserve::HttpRequest& request, BearerRole role, const Dispatch& dispatch);

} // namespace dockpipe::mcp_http
