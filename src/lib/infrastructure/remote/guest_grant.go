package remote

import (
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

type guestGrant struct {
	PersistentNode  string    `json:"persistent_node,omitempty"`
	Host            string    `json:"host"`
	HostTokenHash   string    `json:"host_token_hash"`
	HostKey         string    `json:"host_key"`
	Run             string    `json:"run"`
	Limit           int       `json:"limit"`
	LifetimeSeconds int       `json:"lifetime_seconds"`
	Remaining       int       `json:"remaining"`
	ExpiresAt       time.Time `json:"expires_at"`
}

// originalRequest excludes consumption and expiry so retries compare only the
// policy the operator requested.
func (grant guestGrant) originalRequest() contract.GuestGrantRequest {
	return contract.GuestGrantRequest{
		Host:            grant.Host,
		Run:             grant.Run,
		Guests:          grant.Limit,
		LifetimeSeconds: grant.LifetimeSeconds,
		PersistentNode:  grant.PersistentNode,
	}
}
