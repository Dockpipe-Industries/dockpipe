package remote

import (
	"net"
	"strings"
)

func validAccessAddress(pattern string) bool {
	if !strings.HasPrefix(pattern, "*.") {
		return ValidateNetworkAddress(pattern) == nil
	}

	suffix := strings.TrimPrefix(pattern, "*.")
	host, _, err := net.SplitHostPort(suffix)
	return err == nil && strings.Contains(host, ".") && net.ParseIP(host) == nil && ValidateNetworkAddress(suffix) == nil
}

// AllowsAddress matches an exact TCP destination against the grant. A wildcard
// covers subdomains of its DNS suffix on the specified port.
func (grant AccessGrant) AllowsAddress(address string) bool {
	if grant.Feature != "browser.connect" || ValidateNetworkAddress(address) != nil {
		return false
	}
	if grant.Scope == "all" {
		return true
	}

	host, port, _ := net.SplitHostPort(address)
	for _, pattern := range grant.Addresses {
		if strings.EqualFold(pattern, address) {
			return true
		}
		if !strings.HasPrefix(pattern, "*.") || net.ParseIP(host) != nil {
			continue
		}

		suffix, allowedPort, err := net.SplitHostPort(strings.TrimPrefix(pattern, "*."))
		if err == nil && port == allowedPort && strings.HasSuffix(strings.ToLower(host), "."+strings.ToLower(suffix)) {
			return true
		}
	}

	return false
}
