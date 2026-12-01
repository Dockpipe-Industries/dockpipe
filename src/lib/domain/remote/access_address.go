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
	ip := net.ParseIP(host)
	for _, pattern := range grant.Addresses {
		suffix, wildcard := strings.CutPrefix(pattern, "*.")
		allowedHost, allowedPort, err := net.SplitHostPort(suffix)
		if err != nil || port != allowedPort {
			continue
		}

		switch {
		case wildcard:
			if ip == nil && strings.HasSuffix(strings.ToLower(host), "."+strings.ToLower(allowedHost)) {
				return true
			}
		case ip != nil:
			if ip.Equal(net.ParseIP(allowedHost)) {
				return true
			}
		default:
			if strings.EqualFold(host, allowedHost) {
				return true
			}
		}
	}

	return false
}
