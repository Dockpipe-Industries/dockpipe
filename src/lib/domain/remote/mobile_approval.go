package remote

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"
)

const MobileApprovalSchema = "dockpipe.mobile.approval/v1"
const MobileApprovalBeginPath = "/v1/mobile-approval-begin"
const MobileApprovalCompletePath = "/v1/mobile-approval-complete"
const mobileApprovalLifetime = 2 * time.Minute

// MobileApprovalRequest binds one decision to a host operation. The operation
// digest covers the host adapter's complete operation parameters.
type MobileApprovalRequest struct {
	BrokerFingerprint string    `json:"broker_fingerprint"`
	HostFingerprint   string    `json:"host_fingerprint"`
	HostPlatform      string    `json:"host_platform"`
	DeviceFingerprint string    `json:"device_fingerprint"`
	Operation         string    `json:"operation"`
	OperationDigest   string    `json:"operation_digest"`
	PolicyRevision    string    `json:"policy_revision"`
	Nonce             string    `json:"nonce"`
	IssuedAt          time.Time `json:"issued_at"`
	ExpiresAt         time.Time `json:"expires_at"`
}

func (request MobileApprovalRequest) validate() error {
	switch request.HostPlatform {
	case "linux", "darwin", "windows":
	default:
		return errors.New("unsupported mobile approval host")
	}
	if !featureDigest(request.BrokerFingerprint) || !featureDigest(request.HostFingerprint) ||
		!featureDigest(request.DeviceFingerprint) || !featureDigest(request.OperationDigest) ||
		!featureDigest(request.PolicyRevision) || !featureDigest(request.Nonce) || !ValidID(request.Operation) {
		return errors.New("invalid mobile approval request binding")
	}
	if request.IssuedAt.IsZero() || !request.ExpiresAt.After(request.IssuedAt) ||
		request.ExpiresAt.Sub(request.IssuedAt) > mobileApprovalLifetime {
		return errors.New("invalid mobile approval request lifetime")
	}

	return nil
}

// SigningBytes is the exact payload for an enrolled P-256 signing key. The
// phone should sign bytes supplied by the broker for the reviewed decision.
func (request MobileApprovalRequest) SigningBytes(approved bool) ([]byte, error) {
	if err := request.validate(); err != nil {
		return nil, err
	}
	request.IssuedAt = request.IssuedAt.UTC()
	request.ExpiresAt = request.ExpiresAt.UTC()

	return json.Marshal(struct {
		Schema   string                `json:"schema"`
		Request  MobileApprovalRequest `json:"request"`
		Approved bool                  `json:"approved"`
	}{Schema: MobileApprovalSchema, Request: request, Approved: approved})
}

// PendingMobileApproval owns a single live request. Its caller must look up
// the expected device key from trusted enrollment and recheck the current
// host policy and grants before executing an approved operation.
type PendingMobileApproval struct {
	request  MobileApprovalRequest
	consumed atomic.Bool
}

func NewPendingMobileApproval(request MobileApprovalRequest) (*PendingMobileApproval, error) {
	if err := request.validate(); err != nil {
		return nil, err
	}

	return &PendingMobileApproval{request: request}, nil
}

// MobileApprovalDeviceFingerprint hashes the uncompressed SEC 1 P-256 public
// key encoding so iOS and Android can identify the same enrolled key format.
func MobileApprovalDeviceFingerprint(publicKey *ecdsa.PublicKey) (string, error) {
	//lint:ignore SA1019 PublicKey.Bytes panics when a manually constructed key is missing a coordinate.
	if publicKey == nil || publicKey.Curve != elliptic.P256() || publicKey.X == nil || publicKey.Y == nil {
		return "", errors.New("mobile approval requires a valid P-256 signing key")
	}

	encodedKey, err := publicKey.Bytes()
	if err != nil {
		return "", errors.New("mobile approval requires a valid P-256 signing key")
	}

	digest := sha256.Sum256(encodedKey)
	return hex.EncodeToString(digest[:]), nil
}

func (pending *PendingMobileApproval) Consume(now time.Time, approved bool, publicKey *ecdsa.PublicKey, signature []byte) (bool, error) {
	if now.Before(pending.request.IssuedAt) || !now.Before(pending.request.ExpiresAt) {
		return false, errors.New("mobile approval request is outside its validity window")
	}
	if pending.consumed.Load() {
		return false, errors.New("mobile approval request was already consumed")
	}
	fingerprint, err := MobileApprovalDeviceFingerprint(publicKey)
	if err != nil {
		return false, err
	}
	if fingerprint != pending.request.DeviceFingerprint || len(signature) == 0 || len(signature) > 72 {
		return false, errors.New("invalid mobile approval device or signature")
	}

	payload, err := pending.request.SigningBytes(approved)
	if err != nil {
		return false, err
	}
	digest := sha256.Sum256(payload)
	if !ecdsa.VerifyASN1(publicKey, digest[:], signature) {
		return false, errors.New("mobile approval signature does not match the request")
	}
	if !pending.consumed.CompareAndSwap(false, true) {
		return false, errors.New("mobile approval request was already consumed")
	}

	return approved, nil
}
