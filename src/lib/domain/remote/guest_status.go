package remote

import "time"

// GuestStatus explains the broker's authorization decision independently of
// worker connectivity. Never include grant IDs or machine credentials here.
type GuestStatus struct {
	Node               string     `json:"node"`
	Host               string     `json:"host,omitempty"`
	Persistent         bool       `json:"persistent"`
	EnrollmentDeadline *time.Time `json:"enrollment_deadline,omitempty"`
	State              string     `json:"state"`
}
