package remote

import (
	"strings"
	"time"
)

// GuestGrantRequest defaults to disposable workers. PersistentNode names the
// only guest that may retain its enrollment beyond the preparation window.
type GuestGrantRequest struct {
	Host            string `json:"host"`
	Run             string `json:"run"`
	Guests          int    `json:"guests"`
	LifetimeSeconds int    `json:"lifetime_seconds"`
	PersistentNode  string `json:"persistent_node,omitempty"`
}

func ValidPersistentGuest(run, node string, guests int) bool {
	if node == "" {
		return true
	}

	suffix, matches := strings.CutPrefix(node, run+"-")
	return guests == 1 && ValidID(node) && matches && suffix != ""
}

type GuestGrantReceipt struct {
	ID             string    `json:"id"`
	Host           string    `json:"host"`
	Run            string    `json:"run"`
	Guests         int       `json:"guests"`
	ExpiresAt      time.Time `json:"expires_at"`
	BrokerKey      string    `json:"broker_key"`
	PersistentNode string    `json:"persistent_node,omitempty"`
}

// GuestEnrollment contains only public material. The guest keeps its token and key.
type GuestEnrollment struct {
	Grant      string `json:"grant"`
	Node       string `json:"node"`
	PublicKey  string `json:"public_key"`
	TokenHash  string `json:"token_hash"`
	Persistent bool   `json:"persistent,omitempty"`
}

func (request GuestEnrollment) ProofMessage(brokerKey string) []byte {
	context := "dockpipe.guest-enrollment.v1"
	if request.Persistent {
		context = "dockpipe.persistent-guest-enrollment.v1"
	}

	return []byte(context + "\n" + brokerKey + "\n" + request.Grant +
		"\n" + request.Node + "\n" + request.PublicKey + "\n" + request.TokenHash)
}

type GuestEnrollmentRequest struct {
	GuestEnrollment
	Proof string `json:"proof"`
}

type GuestEnrollmentReceipt struct {
	Persistent bool      `json:"persistent,omitempty"`
	Node       string    `json:"node"`
	Grant      string    `json:"grant"`
	ExpiresAt  time.Time `json:"expires_at"`
}

type GuestReleaseReceipt struct {
	Grant    string   `json:"grant"`
	Removed  []string `json:"removed"`
	Retained []string `json:"retained"`
}

// GuestStatus explains the broker's authorization decision independently of
// worker connectivity. Never include grant IDs or machine credentials here.
type GuestStatus struct {
	Node               string     `json:"node"`
	Host               string     `json:"host,omitempty"`
	Persistent         bool       `json:"persistent"`
	EnrollmentDeadline *time.Time `json:"enrollment_deadline,omitempty"`
	State              string     `json:"state"`
}
