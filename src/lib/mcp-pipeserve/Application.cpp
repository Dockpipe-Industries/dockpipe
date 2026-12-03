// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#include "Application.hpp"

#include <stdexcept>
#include <string>
#include <utility>

namespace dockpipe::mcp_http {
namespace {

using pipelang::model::ByteBuffer;

pipeserve::HttpResponse textResponse(int status, const char* body) {
    return pipeserve::HttpResponse{status, "text/plain; charset=utf-8", ByteBuffer::FromUtf8(body)};
}

pipeserve::HttpResponse unauthorized() {
    pipeserve::HttpResponse response{
        401, "application/json", ByteBuffer::FromUtf8("{\"error\":\"authorization required\"}\n"),
    };
    response.headers.add("WWW-Authenticate", "Bearer");
    return response;
}

std::string allowedMethods(Router& router, const std::string& target) {
    std::string allowed;
    for (const char* method : {"DELETE", "GET", "HEAD", "POST"}) {
        const auto operation = router.Match(method, target).operation;
        if (operation == Operation::Unknown || operation == Operation::MethodNotAllowed)
            continue;
        if (!allowed.empty())
            allowed += ", ";
        allowed += method;
    }
    return allowed;
}

} // namespace

Application::Application(std::string authority, BearerCredentials credentials, Dispatch dispatch)
    : authority_(std::move(authority)), origin_("https://" + authority_),
      credentials_(std::move(credentials)), dispatch_(std::move(dispatch)) {
    if (authority_.empty())
        throw std::invalid_argument("DockPipe HTTPS authority is required");
    if (!dispatch_)
        throw std::invalid_argument("DockPipe HTTP dispatch is required");
}

pipelang::model::Result<pipeserve::HttpResponse> Application::Handle(pipeserve::HttpRequest request) {
    using Response = pipelang::model::Result<pipeserve::HttpResponse>;
    const auto host = request.headers.tryGet("host");
    if (!host.has_value() || host.value() != authority_)
        return Response::Success(textResponse(403, "invalid Host\n"));
    const auto origin = request.headers.tryGet("origin");
    if (origin.has_value() && origin.value() != origin_)
        return Response::Success(textResponse(403, "invalid Origin\n"));

    const auto route = router_.Match(request.method, request.path);
    if (route.operation == Operation::Unknown)
        return Response::Success(textResponse(404, "404 page not found\n"));
    if (route.operation == Operation::MethodNotAllowed) {
        auto response = textResponse(405, "Method Not Allowed\n");
        response.headers.add("Allow", allowedMethods(router_, request.path));
        return Response::Success(std::move(response));
    }

    const auto authorization = request.headers.tryGet("authorization");
    const auto role = authorization.has_value()
        ? credentials_.Authenticate(authorization.value())
        : BearerRole::Invalid;
    if (!router_.Allows(route.audience, role))
        return Response::Success(unauthorized());

    request.headers.remove("authorization");
    return dispatch_(route, role, request);
}

} // namespace dockpipe::mcp_http
