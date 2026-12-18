package remote

import "time"

type Enrollment struct {
	SecretHash string    `json:"secret_hash"`
	ExpiresAt  time.Time `json:"expires_at"`
	TokenHash  string    `json:"token_hash,omitempty"`
	Revoked    bool      `json:"revoked"`
	MachineKey string    `json:"machine_key,omitempty"`
	GuestGrant string    `json:"guest_grant,omitempty"`

	// Reporting only. A retained job never extends guest authority.
	ReleasedPersistentGuest bool `json:"released_persistent_guest,omitempty"`
}
