package remote

import "time"

type ScopedAccessState string

const (
	ScopedSetupRequired      ScopedAccessState = "setup_required"
	ScopedConfigurationError ScopedAccessState = "configuration_error"
	ScopedSignInRequired     ScopedAccessState = "sign_in_required"
	ScopedSignOutPending     ScopedAccessState = "sign_out_pending"
	ScopedSessionUnconfirmed ScopedAccessState = "session_unconfirmed"
	ScopedAccessReady        ScopedAccessState = "ready"
)

// SetupReadiness is the public, credential-free projection of scoped access.
type SetupReadiness struct {
	State          ScopedAccessState `json:"state"`
	OperatorAction string            `json:"operator_action,omitempty"`
	ExpiresAt      time.Time         `json:"expires_at,omitzero"`
}
