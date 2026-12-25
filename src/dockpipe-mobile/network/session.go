// Package network connects the mobile client to Dockpipe's scoped broker API.
package network

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

const InvitationSchema = "dockpipe.mobile.test/v1"

const MaxInvitationBytes = 4096

const MaxPairingRecoveryBytes = 2 * MaxInvitationBytes

const pairingRevocationSchema = "dockpipe.mobile.pairing-revocation/v1"

type pairingRevocation struct {
	Schema                string `json:"schema"`
	Origin                string `json:"origin"`
	EnrollmentFingerprint string `json:"enrollment_fingerprint"`
	SessionHash           string `json:"session_hash"`
	Enrollment            []byte `json:"enrollment"`
}

type Invitation struct {
	Schema               string                  `json:"schema"`
	Endpoint             string                  `json:"endpoint"`
	Token                string                  `json:"token"`
	BrokerKey            string                  `json:"broker_key"`
	Identity             remoteidentity.Identity `json:"identity"`
	TestCertificate      []byte                  `json:"test_certificate,omitempty"`
	HostApprovalPlatform string                  `json:"host_approval_platform,omitempty"`
	HostApprovalTest     bool                    `json:"host_approval_test,omitempty"`
}

type Environment struct {
	Name        string               `json:"name"`
	Fingerprint string               `json:"fingerprint,omitempty"`
	Kind        string               `json:"kind"`
	Status      string               `json:"status"`
	Online      bool                 `json:"online"`
	Members     []EnvironmentMember  `json:"members,omitempty"`
	Access      *contract.NodeAccess `json:"access,omitempty"`
}

type EnvironmentMember struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Online      bool   `json:"online"`
}

type UnconfirmedRevocationError struct {
	Origin                string
	EnrollmentFingerprint string
	SessionHash           string
	cause                 error
}

func (err *UnconfirmedRevocationError) Error() string { return err.cause.Error() }
func (err *UnconfirmedRevocationError) Unwrap() error { return err.cause }

type Session struct {
	alertsEnabled         atomic.Bool
	client                *remote.Client
	origin                string
	enrollmentFingerprint string
	expiresAt             time.Time
	hostApprovalPlatform  string
	github                mobileGitHubConnection
}

// RevocationIdentity identifies a session without retaining its bearer credential.
type RevocationIdentity struct {
	Origin                string
	EnrollmentFingerprint string
	SessionHash           string
}

func (session *Session) RevocationIdentity() RevocationIdentity {
	return RevocationIdentity{
		Origin:                session.origin,
		EnrollmentFingerprint: session.enrollmentFingerprint,
		SessionHash:           remote.Hash(session.client.Token),
	}
}

func (session *Session) Origin() string {
	return session.origin
}

func (session *Session) CanTestHostApproval() bool {
	return session.hostApprovalPlatform != ""
}

func (session *Session) HostApprovalPlatform() string {
	return session.hostApprovalPlatform
}

func Connect(ctx context.Context, pairingLink []byte) (*Session, []Environment, error) {
	session, environments, enrollment, err := Pair(ctx, pairingLink)
	clear(enrollment)
	return session, environments, err
}

// Pair redeems a single-use link and returns the validated enrollment for
// storage by the platform credential store. The caller must clear it after use.
func Pair(ctx context.Context, pairingLink []byte) (*Session, []Environment, []byte, error) {
	session, environments, enrollment, recovery, err := PairWithRecovery(ctx, pairingLink)
	clear(recovery)
	return session, environments, enrollment, err
}

// PairWithRecovery also returns an owned revocation capsule when no session or
// enrollment could be installed after pairing and rollback was unconfirmed.
// The caller must clear both returned byte buffers after use.
func PairWithRecovery(ctx context.Context, pairingLink []byte) (*Session, []Environment, []byte, []byte, error) {
	enrollment, origin, err := redeemPairing(ctx, pairingLink)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	session, environments, err := signIn(ctx, origin, enrollment, remote.NewWorkerClient)
	if err == nil {
		return session, environments, enrollment, nil, nil
	}

	defer clear(enrollment)
	err = fmt.Errorf("%w. %s", err, errFreshPairingCode)
	recovery, err := pairingRecoveryFromError(enrollment, err)
	return nil, nil, nil, recovery, err
}

func pairingRecoveryFromError(enrollment []byte, err error) ([]byte, error) {
	var pending *UnconfirmedRevocationError
	if !errors.As(err, &pending) {
		return nil, err
	}

	recovery, encodeErr := encodePairingRevocation(enrollment, pending)
	return recovery, errors.Join(err, encodeErr)
}

func encodePairingRevocation(enrollment []byte, pending *UnconfirmedRevocationError) ([]byte, error) {
	recovery, err := json.Marshal(pairingRevocation{
		Schema: pairingRevocationSchema, Origin: pending.Origin,
		EnrollmentFingerprint: pending.EnrollmentFingerprint, SessionHash: pending.SessionHash,
		Enrollment: enrollment,
	})
	if err != nil || len(recovery) > MaxPairingRecoveryBytes {
		clear(recovery)
		return nil, errors.New("could not prepare the session revocation for protected storage")
	}

	return recovery, nil
}

// Unlock requests a new scoped session using an enrollment read from the
// platform credential store. It validates the broker and the current grants.
func Unlock(ctx context.Context, origin string, enrollment []byte) (*Session, []Environment, error) {
	return unlock(ctx, origin, enrollment, true)
}

// UnlockProduction accepts an owner-enrolled device credential only.
func UnlockProduction(ctx context.Context, origin string, enrollment []byte) (*Session, []Environment, error) {
	return unlock(ctx, origin, enrollment, false)
}

func unlock(ctx context.Context, origin string, enrollment []byte, allowPreview bool) (*Session, []Environment, error) {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return nil, nil, errors.New("the saved network has no broker address")
	}

	session, environments, err := signInWithPolicy(ctx, origin, enrollment, remote.NewWorkerClient, allowPreview)
	if errors.Is(err, errSignInUnconfirmed) {
		err = fmt.Errorf("%w. Sign in again to replace any earlier session", err)
	}
	return session, environments, err
}

func enrollmentClient(origin string, data []byte,
	newClient func(contract.WorkerConfig) (*remote.Client, error), allowPreview bool,
) (*remote.Client, Invitation, error) {
	var invitation Invitation
	if len(data) > MaxInvitationBytes || remote.Decode(data, &invitation) != nil ||
		!secret(invitation.Token) {
		return nil, Invitation{}, errors.New("this is not a valid Dockpipe network enrollment")
	}
	switch invitation.Schema {
	case InvitationSchema:
		if !allowPreview {
			return nil, Invitation{}, errors.New("test-network enrollment requires a mobile preview build")
		}
	case deviceEnrollmentSchema:
		if len(invitation.TestCertificate) != 0 || invitation.HostApprovalTest || invitation.HostApprovalPlatform != "" {
			return nil, Invitation{}, errors.New("a paired network enrollment cannot enable test authorization")
		}
	default:
		return nil, Invitation{}, errors.New("this is not a valid Dockpipe network enrollment")
	}
	if contract.Endpoint(invitation.Endpoint) != nil || !strings.HasPrefix(invitation.Endpoint, "https://") {
		return nil, Invitation{}, errors.New("the network must use an HTTPS origin")
	}
	if origin = strings.TrimSpace(origin); origin != "" &&
		strings.TrimSuffix(origin, "/") != strings.TrimSuffix(invitation.Endpoint, "/") {
		return nil, Invitation{}, errors.New("the network address does not match the invitation")
	}
	var certificate *x509.Certificate
	if len(invitation.TestCertificate) > 0 {
		endpoint, _ := url.Parse(invitation.Endpoint)
		var err error
		certificate, err = x509.ParseCertificate(invitation.TestCertificate)
		if err != nil || certificate.VerifyHostname(endpoint.Hostname()) != nil {
			return nil, Invitation{}, errors.New("the test certificate does not match the invitation address")
		}
	}

	client, err := newClient(contract.WorkerConfig{
		Endpoint:          invitation.Endpoint,
		Token:             invitation.Token,
		BrokerKey:         invitation.BrokerKey,
		MachineKey:        invitation.Identity.PublicKey,
		MachinePrivateKey: invitation.Identity.PrivateKey,
	})
	if err != nil {
		return nil, Invitation{}, errors.New("the invitation does not contain valid client and broker identities")
	}
	if certificate != nil {
		config := client.HTTP.Transport.(*http.Transport).TLSClientConfig
		config.RootCAs = x509.NewCertPool()
		config.RootCAs.AddCert(certificate)
		config.VerifyConnection = func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 || !bytes.Equal(state.PeerCertificates[0].Raw, certificate.Raw) {
				return errors.New("the server did not present the invitation's test certificate")
			}
			return nil
		}
	}

	return client, invitation, nil
}

func fingerprintEnrollment(enrollment []byte) string {
	digest := sha256.Sum256(enrollment)
	return hex.EncodeToString(digest[:])
}

func RetryRevocation(ctx context.Context, origin string, enrollment []byte, enrollmentFingerprint, sessionHash string) error {
	return RetryRevocationWithPolicy(ctx, origin, enrollment, enrollmentFingerprint, sessionHash, true)
}

// RetryRevocationWithPolicy applies the same enrollment trust policy as unlock.
func RetryRevocationWithPolicy(ctx context.Context, origin string, enrollment []byte, enrollmentFingerprint, sessionHash string, allowPreview bool) error {
	if strings.TrimSpace(origin) == "" || len(enrollment) == 0 || len(enrollment) > MaxInvitationBytes ||
		!secret(enrollmentFingerprint) || !secret(sessionHash) {
		return errors.New("the pending revocation is invalid")
	}
	if fingerprintEnrollment(enrollment) != enrollmentFingerprint {
		return errors.New("the saved enrollment does not match this revocation")
	}

	client, _, err := enrollmentClient(origin, enrollment, remote.NewWorkerClient, allowPreview)
	if err != nil {
		return err
	}

	defer client.HTTP.CloseIdleConnections()
	return revokeEnrollmentSession(ctx, client, sessionHash)
}

// RetryPairingRevocation accepts only the recovery capsule for this exact
// warning. It cannot create a session and never accepts a scoped bearer.
func RetryPairingRevocation(ctx context.Context, origin string, data []byte, enrollmentFingerprint, sessionHash string) error {
	return RetryPairingRevocationWithPolicy(ctx, origin, data, enrollmentFingerprint, sessionHash, true)
}

// RetryPairingRevocationWithPolicy verifies the exact capsule and applies the
// permitted enrollment trust before contacting the broker.
func RetryPairingRevocationWithPolicy(ctx context.Context, origin string, data []byte, enrollmentFingerprint, sessionHash string, allowPreview bool) error {
	var recovery pairingRevocation
	defer func() { clear(recovery.Enrollment) }()
	if len(data) == 0 || len(data) > MaxPairingRecoveryBytes || remote.Decode(data, &recovery) != nil ||
		recovery.Schema != pairingRevocationSchema || recovery.Origin != origin ||
		recovery.EnrollmentFingerprint != enrollmentFingerprint || recovery.SessionHash != sessionHash {
		return errors.New("the protected enrollment does not match this revocation")
	}

	return RetryRevocationWithPolicy(ctx, origin, recovery.Enrollment, enrollmentFingerprint, sessionHash, allowPreview)
}

func revokeEnrollmentSession(ctx context.Context, client *remote.Client, sessionHash string) error {
	request := remote.ScopedSignOutRequest{SessionHash: sessionHash}
	if err := client.Call(ctx, remote.ScopedSignOutPath, request, nil); err != nil {
		return errors.New("the network could not confirm session revocation")
	}
	return nil
}

var errSignInUnconfirmed = errors.New("could not confirm sign-in")

func signIn(ctx context.Context, origin string, data []byte,
	newClient func(contract.WorkerConfig) (*remote.Client, error),
) (*Session, []Environment, error) {
	return signInWithPolicy(ctx, origin, data, newClient, true)
}

func signInWithPolicy(ctx context.Context, origin string, data []byte,
	newClient func(contract.WorkerConfig) (*remote.Client, error), allowPreview bool,
) (*Session, []Environment, error) {
	client, invitation, err := enrollmentClient(origin, data, newClient, allowPreview)
	if err != nil {
		return nil, nil, err
	}

	var issued remote.ScopedSession
	if err := client.Call(ctx, remote.ScopedSignInPath, struct{}{}, &issued); err != nil {
		client.HTTP.CloseIdleConnections()
		if errors.Is(err, remote.ErrMachineAdmissionRejected) || remote.IsAccessDenied(err) ||
			errors.Is(err, remote.ErrNamedSignInRequired) || errors.Is(err, remote.ErrOIDCSignInRequired) {
			return nil, nil, errors.New("sign-in failed. Check the network connection and ask the network owner to confirm the invitation")
		}
		return nil, nil, errSignInUnconfirmed
	}
	if !secret(issued.Token) || !issued.CurrentAt(time.Now()) {
		client.HTTP.CloseIdleConnections()
		return nil, nil, errors.New("the network did not issue a valid session")
	}

	client.Token = issued.Token
	platform := invitation.HostApprovalPlatform
	if invitation.HostApprovalTest && platform == "" {
		platform = "linux"
	}

	if !invitation.HostApprovalTest || (platform != "linux" && platform != "darwin") {
		platform = ""
	}

	session := &Session{
		client: client, origin: invitation.Endpoint, enrollmentFingerprint: fingerprintEnrollment(data),
		expiresAt: issued.ExpiresAt, hostApprovalPlatform: platform,
	}
	session.alertsEnabled.Store(issued.AlertsEnabled)
	environments, err := session.Environments(ctx)
	if err != nil {
		defer client.HTTP.CloseIdleConnections()

		revoke, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		revokeErr := session.SignOut(revoke)
		cancel()
		if revokeErr == nil {
			return nil, nil, err
		}

		client.Token = invitation.Token
		retry, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		sessionHash := remote.Hash(issued.Token)
		if revokeEnrollmentSession(retry, client, sessionHash) == nil {
			return nil, nil, err
		}

		return nil, nil, &UnconfirmedRevocationError{
			Origin:                session.origin,
			EnrollmentFingerprint: session.enrollmentFingerprint,
			SessionHash:           sessionHash,
			cause:                 fmt.Errorf("%w. The network could not confirm session revocation", err),
		}
	}

	return session, environments, nil
}

func secret(value string) bool {
	if len(value) != 64 {
		return false
	}
	var decoded [32]byte
	_, err := hex.Decode(decoded[:], []byte(value))
	return err == nil
}

var ErrSessionExpired = errors.New("your session expired. Sign in again")

func (session *Session) Environments(ctx context.Context) ([]Environment, error) {
	if session.expired() {
		return nil, ErrSessionExpired
	}

	var nodes []contract.NodeStatus
	var groups []contract.ConnectionGroupView
	if err := session.client.Call(ctx, "/v1/nodes", struct{}{}, &nodes); err != nil {
		if session.expired() || errors.Is(err, remote.ErrMachineAdmissionRejected) {
			return nil, ErrSessionExpired
		}
		return nil, errors.New("could not confirm access to the network. Try refreshing or sign in again")
	}
	if err := session.client.Call(ctx, "/v1/group-list", struct{}{}, &groups); err != nil {
		if session.expired() || errors.Is(err, remote.ErrMachineAdmissionRejected) {
			return nil, ErrSessionExpired
		}
		return nil, errors.New("could not load the network’s connection groups. Try refreshing")
	}
	if session.expired() {
		return nil, ErrSessionExpired
	}

	if len(nodes) > 64 || len(groups) > contract.MaxConnectionGroups {
		return nil, errors.New("the network returned more environments than this client supports")
	}

	environments := make([]Environment, 0, len(nodes)+len(groups))
	groupMembers := make(map[contract.ConnectionMember]bool)
	for _, group := range groups {
		if !contract.ValidID(group.Name) || len(group.Members) < 1 || len(group.Members) > 2 ||
			len(group.Online) > len(group.Members) {
			return nil, errors.New("the network returned an invalid connection group")
		}
		members := make(map[contract.ConnectionMember]bool)
		for _, member := range group.Members {
			if !contract.ValidID(member.Node) || !secret(member.Fingerprint) || members[member] {
				return nil, errors.New("the network returned an invalid connection group")
			}
			members[member] = true
			groupMembers[member] = true
		}
		available := make(map[contract.ConnectionMember]bool)
		for _, target := range group.Online {
			member := contract.ConnectionMember{Node: target.Node, Fingerprint: target.Fingerprint}
			if target.Validate() != nil || !members[member] {
				return nil, errors.New("the network returned an invalid online target")
			}
			available[member] = true
		}

		status := "Offline"
		online := len(group.Online) > 0
		if online {
			status = "Online"
		}
		display := Environment{Name: group.Name, Kind: "Group", Status: status, Online: online}
		for _, member := range group.Members {
			display.Members = append(display.Members, EnvironmentMember{
				Name: member.Node, Fingerprint: member.Fingerprint, Online: available[member],
			})
		}
		environments = append(environments, display)
	}
	for _, node := range nodes {
		member := contract.ConnectionMember{Node: node.Node, Fingerprint: node.Fingerprint}
		if node.Status != "paired" || groupMembers[member] {
			continue
		}
		if !contract.ValidID(node.Node) {
			return nil, errors.New("the network returned an invalid machine")
		}
		environments = append(environments, Environment{
			Name: node.Node, Fingerprint: node.Fingerprint, Kind: "Machine", Status: "Paired", Access: node.Access,
		})
	}

	sort.Slice(environments, func(i, j int) bool {
		if environments[i].Name == environments[j].Name {
			return environments[i].Kind < environments[j].Kind
		}
		return environments[i].Name < environments[j].Name
	})
	return environments, nil
}

// ClearHostedReviewConnection cancels GitHub sign-in and drops its local token.
func (session *Session) ClearHostedReviewConnection() {
	session.clearGitHubReviewConnection(true)
}

func (session *Session) SignOut(ctx context.Context) error {
	return session.endSession(ctx, false)
}

func (session *Session) LockForBackground(ctx context.Context) error {
	return session.endSession(ctx, session.alertsEnabled.Load())
}

func (session *Session) endSession(ctx context.Context, keepAlerts bool) error {
	session.ClearHostedReviewConnection()
	defer session.client.HTTP.CloseIdleConnections()
	if err := session.client.Call(ctx, remote.ScopedSignOutPath, remote.SessionLock{KeepAlerts: keepAlerts}, nil); err != nil {
		identity := session.RevocationIdentity()
		return &UnconfirmedRevocationError{
			Origin:                identity.Origin,
			EnrollmentFingerprint: identity.EnrollmentFingerprint,
			SessionHash:           identity.SessionHash,
			cause:                 errors.New("signed out on this device. The network could not confirm session revocation"),
		}
	}
	return nil
}

// RollbackPairing revokes a session whose platform enrollment save failed.
// The caller drops the session before rollback and wipes any returned capsule.
func (session *Session) RollbackPairing(ctx context.Context, enrollment []byte) ([]byte, error) {
	revoke, cancel := context.WithTimeout(ctx, 3*time.Second)
	signOutErr := session.SignOut(revoke)
	cancel()
	if signOutErr == nil {
		return nil, nil
	}

	var pending *UnconfirmedRevocationError
	if !errors.As(signOutErr, &pending) || len(enrollment) == 0 ||
		len(enrollment) > MaxInvitationBytes || fingerprintEnrollment(enrollment) != pending.EnrollmentFingerprint {
		return nil, signOutErr
	}

	retry, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if RetryRevocation(retry, pending.Origin, enrollment, pending.EnrollmentFingerprint, pending.SessionHash) == nil {
		return nil, nil
	}

	recovery, encodeErr := encodePairingRevocation(enrollment, pending)
	return recovery, errors.Join(signOutErr, encodeErr)
}
