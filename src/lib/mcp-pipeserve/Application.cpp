// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#include "Application.hpp"

#include <stdexcept>
#include <utility>

namespace dockpipe::mcp_http {

Application::Application(Dispatch dispatch) : dispatch_(std::move(dispatch)) {
    if (!dispatch_)
        throw std::invalid_argument("DockPipe HTTP dispatch is required");
}

pipelang::model::Result<pipeserve::HttpResponse> Application::Handle(pipeserve::HttpRequest request) {
    const auto route = router_.Match(request.method, request.path);
    return dispatch_(route, request);
}

} // namespace dockpipe::mcp_http
