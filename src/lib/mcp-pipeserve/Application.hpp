// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#pragma once

#include "BearerCredentials.hpp"
#include "PipeServe.hpp"

#include <functional>
#include <optional>
#include <string>

namespace dockpipe::mcp_http {

using dockpipe_mcp_routes::source::Dockpipe::Mcp::Http::Audience;
using dockpipe_mcp_routes::source::Dockpipe::Mcp::Http::Operation;
using dockpipe_mcp_routes::source::Dockpipe::Mcp::Http::Route;
using dockpipe_mcp_routes::source::Dockpipe::Mcp::Http::Router;
using dockpipe_mcp_routes::source::Dockpipe::Mcp::Http::WorkflowMutation;
using Dispatch = std::function<pipelang::model::Result<pipeserve::HttpResponse>(
    const Route&, BearerRole, const std::optional<WorkflowMutation>&, const pipeserve::HttpRequest&)>;

// PipeServe authenticates the transport peer. DockPipe checks the route's
// credential policy before passing the request to the service dispatcher.
class Application final : public pipeserve::IHttpApplication {
public:
    Application(std::string authority, BearerCredentials credentials, Dispatch dispatch);

    pipelang::model::Result<pipeserve::HttpResponse> Handle(pipeserve::HttpRequest request) override;

private:
    Router router_;
    std::string authority_;
    std::string origin_;
    BearerCredentials credentials_;
    Dispatch dispatch_;
};

} // namespace dockpipe::mcp_http
