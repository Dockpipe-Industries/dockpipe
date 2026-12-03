// Copyright DockPipe contributors. SPDX-License-Identifier: Apache-2.0
#pragma once

#include "Model.hpp"

#include <array>
#include <cstdint>
#include <string_view>

namespace dockpipe::mcp_http {

using dockpipe_mcp_routes::source::Dockpipe::Mcp::Http::BearerRole;

class BearerCredentials {
public:
    BearerCredentials(std::string_view caller, std::string_view operatorToken);

    BearerRole Authenticate(std::string_view authorization) const;

private:
    using Digest = std::array<std::uint8_t, 32>;
    static Digest Hash(std::string_view value);

    Digest caller_;
    Digest operator_;
};

} // namespace dockpipe::mcp_http
