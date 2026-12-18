package remote

import "time"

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
