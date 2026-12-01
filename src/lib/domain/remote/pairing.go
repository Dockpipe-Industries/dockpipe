package remote

import (
	"encoding/json"
	"time"
)

// PairingRequest binds approval to a worker-generated secret, never to a name alone.
type PairingRequest struct {
	Nonce        string         `json:"nonce"`
	Node         string         `json:"node"`
	Token        string         `json:"token"`
	MachineKey   string         `json:"machine_key"`
	MachineProof string         `json:"machine_proof"`
	Client       *PairingClient `json:"client,omitempty"`
	ClientProof  string         `json:"client_proof,omitempty"`
}

// PairingClient identifies a separate, scoped client on the requesting device.
type PairingClient struct {
	Key       string `json:"key"`
	TokenHash string `json:"token_hash"`
}

type PairingGrant struct {
	Destination ConnectionMember `json:"destination"`
	Grants      []AccessGrant    `json:"grants"`
}

// PairingStatus is safe to display. The code verifies a request; it is not a credential.
type PairingStatus struct {
	RequestNonce string         `json:"request_nonce,omitempty"`
	Code         string         `json:"code"`
	Node         string         `json:"node"`
	Status       string         `json:"status"`
	ExpiresAt    time.Time      `json:"expires_at"`
	BrokerKey    string         `json:"broker_key,omitempty"`
	BrokerProof  string         `json:"broker_proof,omitempty"`
	Client       *PairingClient `json:"client,omitempty"`
}

type NodeAccess struct {
	DesktopView          bool `json:"desktop_view"`
	Browser              bool `json:"browser"`
	MonitoringSystem     bool `json:"monitoring_system"`
	MonitoringContainers bool `json:"monitoring_containers"`
}

type NodeStatus struct {
	Access      *NodeAccess `json:"access,omitempty"`
	AccessGroup string      `json:"access_group,omitempty"`
	Fingerprint string      `json:"fingerprint,omitempty"`
	Node        string      `json:"node"`
	Status      string      `json:"status"`
}

type PairingChallengeRequest struct {
	Code   string         `json:"code"`
	Nonce  string         `json:"nonce"`
	Grants []PairingGrant `json:"grants,omitempty"`
}

// PairingChallenge binds a hardware-key assertion to one immutable pairing.
type PairingChallenge struct {
	RequestNonce      string          `json:"request_nonce"`
	BrokerKey         string          `json:"broker_key"`
	Signature         string          `json:"signature,omitempty"`
	ID                string          `json:"id"`
	Code              string          `json:"code"`
	Node              string          `json:"node"`
	WorkerFingerprint string          `json:"worker_fingerprint"`
	BrokerFingerprint string          `json:"broker_fingerprint"`
	ExpiresAt         time.Time       `json:"expires_at"`
	Options           json.RawMessage `json:"options"`
	Grants            []PairingGrant  `json:"grants,omitempty"`
}

type PairingApproval struct {
	Code        string          `json:"code"`
	ChallengeID string          `json:"challenge_id"`
	Response    json.RawMessage `json:"response"`
}
