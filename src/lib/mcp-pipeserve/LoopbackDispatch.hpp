// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#pragma once

#include "Application.hpp"

#include <cstdint>
#include <string>

namespace dockpipe::mcp_http {

// Transitional binding to a single local DockPipe runtime. The runtime owns
// the same JSON-RPC, REST, approval, execution, and recovery implementations.
class LoopbackDispatch {
public:
    LoopbackDispatch(std::uint16_t servicePort, std::string callerToken, std::string operatorToken);

    pipelang::model::Result<pipeserve::HttpResponse> operator()(
        const Route& route, BearerRole role, const std::optional<WorkflowMutation>& decoded,
        const pipeserve::HttpRequest& request) const;

private:
    std::string baseUrl_;
    std::string callerAuthorization_;
    std::string operatorAuthorization_;
};

} // namespace dockpipe::mcp_http
