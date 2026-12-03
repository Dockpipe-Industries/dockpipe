// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#pragma once

#include "Model.hpp"
#include "PipeServe.hpp"

#include <functional>

namespace dockpipe::mcp_http {

using dockpipe_mcp_routes::source::Dockpipe::Mcp::Http::Audience;
using dockpipe_mcp_routes::source::Dockpipe::Mcp::Http::Operation;
using dockpipe_mcp_routes::source::Dockpipe::Mcp::Http::Route;
using dockpipe_mcp_routes::source::Dockpipe::Mcp::Http::Router;
using Dispatch = std::function<pipelang::model::Result<pipeserve::HttpResponse>(
    const Route&, const pipeserve::HttpRequest&)>;

// The DockPipe dispatcher owns credential checks, request decoding, and
// service outcomes. PipeServe supplies a parsed request and authenticated peer.
class Application final : public pipeserve::IHttpApplication {
public:
    explicit Application(Dispatch dispatch);

    pipelang::model::Result<pipeserve::HttpResponse> Handle(pipeserve::HttpRequest request) override;

private:
    Router router_;
    Dispatch dispatch_;
};

} // namespace dockpipe::mcp_http
