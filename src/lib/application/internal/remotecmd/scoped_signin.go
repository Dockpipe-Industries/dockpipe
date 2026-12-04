package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

const (
	scopedSessionFilename    = "scoped-session.json"
	scopedRevisionFilename   = "scoped-lock-revision.json"
	scopedPendingSignOutFile = "scoped-sign-out-pending.json" // Read only when migrating legacy state.
	scopedSignOutUnconfirmed = "this device is locked, but the broker did not confirm sign-out"
)

var errMissingScopedRecovery = errors.New("the local session record is missing before sign-out could be recovered")

// ScopedSetupReadiness probes the same scoped session used by the CLI while
// returning only the public state and an operator handoff.
func ScopedSetupReadiness(ctx context.Context, root string) contract.SetupReadiness {
	scoped, err := usesScopedOperator(root)
	if err != nil {
		return contract.SetupReadiness{State: contract.ScopedConfigurationError, OperatorAction: "repair_scoped_client"}
	}
	if !scoped {
		return contract.SetupReadiness{State: contract.ScopedSetupRequired, OperatorAction: "configure_scoped_client"}
	}

	session, state := probeScopedSession(ctx, root)
	readiness := contract.SetupReadiness{State: state, ExpiresAt: session.ExpiresAt}
	switch state {
	case contract.ScopedConfigurationError:
		readiness.OperatorAction = "repair_scoped_client"
	case contract.ScopedSignInRequired:
		readiness.OperatorAction = "sign_in"
	case contract.ScopedSignOutPending:
		readiness.OperatorAction = "confirm_sign_out"
	case contract.ScopedSessionUnconfirmed:
		readiness.OperatorAction = "check_broker_and_sign_in"
	}
	return readiness
}

func probeScopedSession(ctx context.Context, root string) (localScopedSession, contract.ScopedAccessState) {
	client, err := scopedOperatorClient(root)
	if err != nil {
		if !errors.Is(err, remoteio.ErrOperatorLocked) {
			return localScopedSession{}, contract.ScopedConfigurationError
		}
		lock, err := readScopedLockState(root)
		if err != nil {
			return localScopedSession{}, contract.ScopedConfigurationError
		}
		if len(lock.PendingHashes) > 0 || lock.RecoverSession {
			return localScopedSession{}, contract.ScopedSignOutPending
		}
		return localScopedSession{}, contract.ScopedSignInRequired
	}
	defer client.HTTP.CloseIdleConnections()

	check, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := client.Call(check, remoteio.ScopedStatusPath, struct{}{}, nil); err != nil {
		return localScopedSession{}, contract.ScopedSessionUnconfirmed
	}
	session, err := readCurrentScopedSession(root)
	if err != nil || session.Token != client.Token {
		return localScopedSession{}, contract.ScopedSignInRequired
	}
	return session, contract.ScopedAccessReady
}

func scopedSecurityStatus(root string, ctx context.Context) remoteio.SecurityStatus {
	status := remoteio.SecurityStatus{
		RemoteSecurityPolicy: contract.DefaultRemoteSecurityPolicy(),
		ScopedClient:         true, AuthorityAvailable: true, Supported: true, Locked: true,
		Detail: "Sign in to access the computers and features approved by your broker.",
	}
	session, state := probeScopedSession(ctx, root)
	switch state {
	case contract.ScopedConfigurationError:
		status.Detail = "Scoped sign-in configuration is unavailable."
	case contract.ScopedSignOutPending:
		status.Detail = "This computer is locked. Repeat Lock to confirm sign-out with the broker."
	case contract.ScopedSessionUnconfirmed:
		status.Detail = "Your broker could not confirm the session. Sign in again to continue."
	case contract.ScopedAccessReady:
		status.Locked = false
		status.ExpiresAt = session.ExpiresAt
		status.Detail = "This computer is signed in with the broker's scoped permissions."
		if session.User != nil {
			status.NetworkUser = session.User
			status.Detail = fmt.Sprintf("Signed in as %s (%s). Access is governed by the network policy.", session.User.Subject, session.User.Role)
		}
	}
	return status
}

func runScopedSecurity(ctx context.Context, root, command string) error {
	if command == "security-status" {
		return json.NewEncoder(os.Stdout).Encode(scopedSecurityStatus(root, ctx))
	}
	if command == "security-policy" {
		return errors.New("scoped access is managed by the network policy; configure the launcher lock separately")
	}

	if command == "lock" {
		pending, lockErr := lockScopedSession(root)
		signOutErr := finishScopedSignOuts(ctx, root, pending)
		if signOutErr != nil {
			signOutErr = fmt.Errorf("%s: %w", scopedSignOutUnconfirmed, signOutErr)
		}
		if err := errors.Join(lockErr, signOutErr); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(scopedSecurityStatus(root, ctx))
	}

	// Serialize interactive attempts to keep one device's broker sessions in order.
	// Lock only needs the short publication lock and can supersede this attempt.
	releaseSignIn, err := remoteio.LockScopedOperator(root)
	if err != nil {
		return err
	}
	defer releaseSignIn()
	revision, err := currentScopedRevision(root)
	if err != nil {
		return err
	}

	if err := authenticateAppUser(ctx); err != nil {
		return err
	}

	var config scopedOperatorConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "scoped-operator.json"), &config); err != nil {
		return err
	}
	client, err := config.client(config.Token)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()

	var session remoteio.ScopedSession
	err = client.Call(ctx, remoteio.ScopedSignInPath, struct{}{}, &session)
	if errors.Is(err, remoteio.ErrOIDCSignInRequired) {
		session, err = signInScopedOIDC(ctx, client)
	} else if errors.Is(err, remoteio.ErrNamedSignInRequired) {
		var challenge contract.NetworkKeyChallenge
		begin := func() (hardwareCeremonyOptions, error) {
			if err := client.Call(ctx, remoteio.ScopedSignInBeginPath, struct{}{}, &challenge); err != nil {
				return hardwareCeremonyOptions{}, err
			}
			if challenge.User == nil || challenge.User.Validate() != nil || challenge.User.CredentialFingerprint == "" {
				return hardwareCeremonyOptions{}, errors.New("invalid named sign-in challenge")
			}
			return hardwareCeremonyOptions{
				Title: "Sign in to the Dockpipe network", Kind: "get", Options: challenge.Options,
				Details: fmt.Sprintf("Account: %s (%s)\nNetwork: %s", challenge.User.Subject, challenge.User.Role, config.Endpoint),
			}, nil
		}
		finish := func(response []byte) (bool, error) {
			assertion := contract.NetworkKeyAssertion{ChallengeID: challenge.ID, Response: json.RawMessage(response)}
			if err := client.Call(ctx, remoteio.ScopedSignInPath, assertion, &session); err != nil {
				return false, err
			}
			if session.User == nil || *session.User != *challenge.User {
				return false, errors.New("the broker returned a different user after sign-in")
			}
			return false, nil
		}
		err = runHardwareCeremony(ctx, begin, finish)
	}
	if err != nil {
		return err
	}
	if len(session.Token) != 64 || !session.CurrentAt(time.Now()) {
		return errors.New("invalid scoped sign-in response")
	}
	status, err := completeScopedSignIn(ctx, root, revision, session, config, client)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(status)
}

func completeScopedSignIn(ctx context.Context, root, revision string, session remoteio.ScopedSession,
	config scopedOperatorConfig, client *remoteio.Client,
) (remoteio.SecurityStatus, error) {
	if pending, err := publishScopedSession(ctx, root, revision, session); err != nil {
		compensation := context.WithoutCancel(ctx)
		var signOutErr error
		if pending.hash != "" {
			pending.operator = &config
			signOutErr = finishScopedSignOut(compensation, root, pending)
		} else {
			// State I/O prevented recording compensation. Attempt the
			// existing exact-session request before discarding the token.
			client.Token = session.Token
			signOutErr = callScopedSignOut(compensation, client, struct{}{})
		}
		if signOutErr != nil {
			return remoteio.SecurityStatus{}, errors.Join(err, fmt.Errorf("the broker did not confirm sign-out of the unpublished session: %w", signOutErr))
		}
		return remoteio.SecurityStatus{}, err
	}

	// A successful private write is the commit point. The status probe has
	// its own deadline and checks whether Lock superseded the committed file.
	return scopedSecurityStatus(root, context.WithoutCancel(ctx)), nil
}

type scopedLockState struct {
	Revision       string   `json:"revision"`
	PendingHashes  []string `json:"pending_hashes,omitempty"`
	LegacyHash     string   `json:"pending_hash,omitempty"`
	RecoverSession bool     `json:"recover_session,omitempty"`
	legacy         bool
}

type localScopedSession struct {
	remoteio.ScopedSession
	Revision string `json:"revision,omitempty"`
}

func readScopedLockState(root string) (scopedLockState, error) {
	var encoded json.RawMessage
	err := remoteio.ReadPrivate(filepath.Join(root, scopedRevisionFilename), &encoded)
	if err != nil && !os.IsNotExist(err) {
		return scopedLockState{}, err
	}

	var state scopedLockState
	switch {
	case len(encoded) > 0 && encoded[0] == '{':
		if err := remoteio.Decode(encoded, &state); err != nil {
			return scopedLockState{}, err
		}
	case len(encoded) == 0 || encoded[0] == '"':
		state.legacy = true
		if len(encoded) > 0 {
			if err := remoteio.Decode(encoded, &state.Revision); err != nil {
				return scopedLockState{}, err
			}
		}
		err := remoteio.ReadPrivate(filepath.Join(root, scopedPendingSignOutFile), &state.LegacyHash)
		if err != nil && !os.IsNotExist(err) {
			return scopedLockState{}, err
		}
	default:
		return scopedLockState{}, errors.New("invalid scoped lock state")
	}
	if state.Revision != "" && !validScopedHash(state.Revision) {
		return scopedLockState{}, errors.New("invalid scoped lock revision")
	}
	if state.LegacyHash != "" {
		state.PendingHashes = append(state.PendingHashes, state.LegacyHash)
		state.LegacyHash = ""
	}
	seen := make(map[string]bool, len(state.PendingHashes))
	state.PendingHashes = slices.DeleteFunc(state.PendingHashes, func(hash string) bool {
		duplicate := seen[hash]
		seen[hash] = true
		return duplicate
	})
	for _, hash := range state.PendingHashes {
		if !validScopedHash(hash) {
			return scopedLockState{}, errors.New("invalid scoped sign-out digest")
		}
	}
	return state, nil
}

func validScopedHash(hash string) bool {
	return len(hash) == 64 && strings.Trim(hash, "0123456789abcdef") == ""
}

func (state *scopedLockState) remember(hash string) {
	if !slices.Contains(state.PendingHashes, hash) {
		state.PendingHashes = append(state.PendingHashes, hash)
	}
}

func (state scopedLockState) owns(session localScopedSession) bool {
	if len(session.Token) != 64 || state.RecoverSession ||
		slices.Contains(state.PendingHashes, remoteio.Hash(session.Token)) {
		return false
	}
	return session.Revision == state.Revision || state.legacy && session.Revision == ""
}

func readCurrentScopedSession(root string) (localScopedSession, error) {
	var session localScopedSession
	if err := remoteio.ReadPrivate(filepath.Join(root, scopedSessionFilename), &session); err != nil {
		return localScopedSession{}, remoteio.ErrOperatorLocked
	}
	state, err := readScopedLockState(root)
	if err != nil || !state.owns(session) || !session.CurrentAt(time.Now()) {
		return localScopedSession{}, remoteio.ErrOperatorLocked
	}
	return session, nil
}

func currentScopedRevision(root string) (string, error) {
	state, err := readScopedLockState(root)
	return state.Revision, err
}

func writeScopedLockState(root string, state scopedLockState) error {
	return remoteio.WritePrivate(filepath.Join(root, scopedRevisionFilename), state)
}

func publishScopedSession(ctx context.Context, root, revision string, session remoteio.ScopedSession) (scopedSignOut, error) {
	// Once the broker has issued a session, allow a concurrent short lock
	// transition to finish so stale publication can record its compensation.
	wait, cancel := context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
	defer cancel()
	for {
		unlock, err := remoteio.LockScopedSessionPublication(root)
		if err == nil {
			defer unlock()
			break
		}
		select {
		case <-wait.Done():
			return scopedSignOut{}, err
		case <-time.After(10 * time.Millisecond):
		}
	}

	state, err := readScopedLockState(root)
	if err != nil {
		return scopedSignOut{}, err
	}
	switch {
	case state.Revision != revision:
		err = remoteio.ErrOperatorLocked
	case ctx.Err() != nil:
		err = ctx.Err()
	default:
		err = recoverScopedSessionBeforePublication(root, &state)
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			err = remoteio.WritePrivate(filepath.Join(root, scopedSessionFilename), localScopedSession{session, revision})
		}
	}
	if err == nil {
		return scopedSignOut{}, nil
	}

	// Remember this exact session without losing any prior revocation or
	// an unreadable local record that Lock still has to recover.
	pending := newScopedSignOut(session)
	state.remember(pending.hash)
	if saveErr := writeScopedLockState(root, state); saveErr != nil {
		return scopedSignOut{}, errors.Join(err, saveErr)
	}
	return pending, err
}

func recoverScopedSessionBeforePublication(root string, state *scopedLockState) error {
	if !state.RecoverSession {
		return nil
	}

	var prior localScopedSession
	err := remoteio.ReadPrivate(filepath.Join(root, scopedSessionFilename), &prior)
	switch {
	case os.IsNotExist(err):
		// The same enrollment just obtained a new broker session, which
		// ends any earlier session even if its local file cannot be recovered.
	case err != nil:
		return fmt.Errorf("recover the prior local session with Lock before signing in: %w", err)
	case len(prior.Token) != 64:
		return errors.New("recover the invalid prior local session with Lock before signing in")
	default:
		state.remember(remoteio.Hash(prior.Token))
	}

	state.RecoverSession = false
	return writeScopedLockState(root, *state)
}

type scopedSignOut struct {
	hash     string
	token    string // A just-removed session can use the legacy broker request in this process.
	operator *scopedOperatorConfig
}

func newScopedSignOut(session remoteio.ScopedSession) scopedSignOut {
	pending := scopedSignOut{hash: remoteio.Hash(session.Token)}
	if session.CurrentAt(time.Now()) {
		pending.token = session.Token
	}
	return pending
}

func lockScopedSession(root string) ([]scopedSignOut, error) {
	unlock, err := remoteio.LockScopedSessionPublication(root)
	if err != nil {
		return nil, err
	}
	defer unlock()

	state, err := readScopedLockState(root)
	if err != nil {
		return nil, err
	}
	revision, err := remoteio.Secret()
	if err != nil {
		return nil, err
	}

	path := filepath.Join(root, scopedSessionFilename)
	var session localScopedSession
	readErr := remoteio.ReadPrivate(path, &session)
	var captured scopedSignOut
	switch {
	case readErr == nil && len(session.Token) != 64:
		readErr = errors.New("invalid local session record")
	case readErr == nil:
		switch {
		case state.owns(session):
			captured = newScopedSignOut(session.ScopedSession)
		case state.RecoverSession:
			// A recovered file may predate a newer pending session.
			// Address it by digest without expecting its bearer to be live.
			captured.hash = remoteio.Hash(session.Token)
		}
		if captured.hash != "" {
			state.remember(captured.hash)
		}
	case os.IsNotExist(readErr):
		if state.RecoverSession {
			readErr = errMissingScopedRecovery
		} else {
			readErr = nil
		}
	}

	// Commit the new revision and retry state together. A surviving session
	// file stops granting access as soon as the revision is written.
	state.Revision, state.RecoverSession = revision, readErr != nil
	if err := writeScopedLockState(root, state); err != nil {
		return nil, err
	}
	var pending []scopedSignOut
	if len(state.PendingHashes) > 0 {
		var operator scopedOperatorConfig
		var snapshot *scopedOperatorConfig
		if err := remoteio.ReadPrivate(filepath.Join(root, "scoped-operator.json"), &operator); err == nil {
			snapshot = &operator
		}
		for _, hash := range state.PendingHashes {
			revocation := scopedSignOut{hash: hash, operator: snapshot}
			if hash == captured.hash {
				revocation.token = captured.token
			}
			pending = append(pending, revocation)
		}
	}
	if readErr != nil {
		return pending, fmt.Errorf("%s: read local session: %w", scopedSignOutUnconfirmed, readErr)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return pending, err
	}
	return pending, nil
}

func finishScopedSignOuts(ctx context.Context, root string, pending []scopedSignOut) error {
	deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var result error
	for _, revocation := range pending {
		if err := deadline.Err(); err != nil {
			return errors.Join(result, err)
		}
		if err := finishScopedSignOut(deadline, root, revocation); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

func finishScopedSignOut(ctx context.Context, root string, pending scopedSignOut) error {
	if pending.operator == nil {
		return errors.New("the scoped enrollment is unavailable for sign-out")
	}
	config := pending.operator

	// The first request uses the removed session for compatibility with older
	// brokers. Retries use the signed enrollment and only the recorded hash.
	token := pending.token
	var request any = struct{}{}
	if token == "" {
		token = config.Token
		request = remoteio.ScopedSignOutRequest{SessionHash: pending.hash}
	}
	client, err := config.client(token)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()

	if err := callScopedSignOut(ctx, client, request); err != nil {
		return err
	}

	unlock, err := remoteio.LockScopedSessionPublication(root)
	if err != nil {
		return err
	}
	defer unlock()

	state, err := readScopedLockState(root)
	if err != nil {
		return err
	}
	index := slices.Index(state.PendingHashes, pending.hash)
	if index == -1 {
		return nil
	}
	state.PendingHashes = slices.Delete(state.PendingHashes, index, index+1)
	return writeScopedLockState(root, state)
}

func callScopedSignOut(ctx context.Context, client *remoteio.Client, request any) error {
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return client.Call(deadline, remoteio.ScopedSignOutPath, request, nil)
}

func canConfigureScoped(root string) bool {
	_, err := readScopedPairing(root)
	return err == nil
}

// authenticateAppUser checks the calling OS process without creating or
// changing any broker authorization. The launcher uses it to unlock its UI.
func authenticateAppUser(ctx context.Context) error {
	closeAgent, err := startTerminalSecurityAgent(ctx)
	if err != nil {
		return err
	}
	defer closeAgent()
	platform, err := osauth.New()
	if err != nil {
		return err
	}
	return platform.Authenticate(ctx, os.Getpid())
}
