package remote

import "time"

type GuestEnrollmentReceipt struct {
	Persistent bool      `json:"persistent,omitempty"`
	Node       string    `json:"node"`
	Grant      string    `json:"grant"`
	ExpiresAt  time.Time `json:"expires_at"`
}
