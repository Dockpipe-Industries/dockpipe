package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

const (
	scopedSessionFilename    = "scoped-session.json"
	scopedPendingSignOutFile = "scoped-sign-out-pending.json"
	scopedSignOutUnconfirmed = "this device is locked, but the broker did not confirm sign-out"
)

func scopedSecurityStatus(root string, ctx context.Context) remoteio.SecurityStatus {
	status := remoteio.SecurityStatus{
		RemoteSecurityPolicy: contract.DefaultRemoteSecurityPolicy(),
		ScopedClient:         true, AuthorityAvailable: true, Supported: true, Locked: true,
		Detail: "Sign in to access the computers and features approved by your broker.",
	}
	client, err := scopedOperatorClient(root)
	if err != nil {
		if !errors.Is(err, remoteio.ErrOperatorLocked) {
			status.Detail = "Scoped sign-in configuration is unavailable."
		} else if pending, _ := readScopedSignOut(root); pending != "" {
			status.Detail = "This computer is locked. Repeat Lock to confirm sign-out with the broker."
		}
		return status
	}
	defer client.HTTP.CloseIdleConnections()

	check, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := client.Call(check, remoteio.ScopedStatusPath, struct{}{}, nil); err != nil {
		status.Detail = "Your broker could not confirm the session. Sign in again to continue."
		return status
	}
	var session remoteio.ScopedSession
	if err := remoteio.ReadPrivate(filepath.Join(root, scopedSessionFilename), &session); err != nil ||
		session.Token != client.Token || !session.CurrentAt(time.Now()) {
		return status
	}
	status.Locked = false
	status.ExpiresAt = session.ExpiresAt
	status.Detail = "This computer is signed in with the broker's scoped permissions."
	if session.User != nil {
		status.NetworkUser = session.User
		status.Detail = fmt.Sprintf("Signed in as %s (%s). Access is governed by the network policy.", session.User.Subject, session.User.Role)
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
		pending, err := lockScopedSession(root)
		if err != nil {
			return err
		}
		if pending.hash != "" {
			if err := finishScopedSignOut(ctx, root, pending); err != nil {
				return fmt.Errorf("%s: %w", scopedSignOutUnconfirmed, err)
			}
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
	if err := publishScopedSession(root, revision, session); err != nil {
		client.Token = session.Token
		if signOutErr := callScopedSignOut(ctx, client, struct{}{}); signOutErr != nil {
			return errors.Join(err, fmt.Errorf("the broker did not confirm sign-out of the unpublished session: %w", signOutErr))
		}
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(scopedSecurityStatus(root, ctx))
}

const scopedRevisionFilename = "scoped-lock-revision.json"

func currentScopedRevision(root string) (string, error) {
	var revision string
	err := remoteio.ReadPrivate(filepath.Join(root, scopedRevisionFilename), &revision)
	if os.IsNotExist(err) {
		return "", nil
	}
	return revision, err
}

func publishScopedSession(root, revision string, session remoteio.ScopedSession) error {
	unlock, err := remoteio.LockScopedSessionPublication(root)
	if err != nil {
		return err
	}
	defer unlock()

	current, err := currentScopedRevision(root)
	if err != nil {
		return err
	}
	if current != revision {
		return remoteio.ErrOperatorLocked
	}
	return remoteio.WritePrivate(filepath.Join(root, scopedSessionFilename), session)
}

type scopedSignOut struct {
	hash  string
	token string // A just-removed session can use the legacy broker request in this process.
}

func readScopedSignOut(root string) (string, error) {
	var hash string
	err := remoteio.ReadPrivate(filepath.Join(root, scopedPendingSignOutFile), &hash)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if len(hash) != 64 || strings.Trim(hash, "0123456789abcdef") != "" {
		return "", errors.New("invalid pending scoped sign-out")
	}
	return hash, nil
}

// The caller holds the publication lock. The broker may have at most one
// active session for this enrollment, so issuing session supersedes any
// previously recorded session for the same device.
func rememberScopedSignOut(root string, session remoteio.ScopedSession) (scopedSignOut, error) {
	pending := scopedSignOut{hash: remoteio.Hash(session.Token)}
	if session.CurrentAt(time.Now()) {
		pending.token = session.Token
	}
	err := remoteio.WritePrivate(filepath.Join(root, scopedPendingSignOutFile), pending.hash)
	return pending, err
}

func lockScopedSession(root string) (scopedSignOut, error) {
	unlock, err := remoteio.LockScopedSessionPublication(root)
	if err != nil {
		return scopedSignOut{}, err
	}
	defer unlock()

	revision, err := remoteio.Secret()
	if err != nil {
		return scopedSignOut{}, err
	}
	if err := remoteio.WritePrivate(filepath.Join(root, scopedRevisionFilename), revision); err != nil {
		return scopedSignOut{}, err
	}

	path := filepath.Join(root, scopedSessionFilename)
	var session remoteio.ScopedSession
	var pending scopedSignOut
	if err := remoteio.ReadPrivate(path, &session); err == nil && len(session.Token) == 64 {
		pending, err = rememberScopedSignOut(root, session)
		if err != nil {
			return scopedSignOut{}, err
		}
	} else {
		pending.hash, err = readScopedSignOut(root)
		if err != nil {
			return scopedSignOut{}, err
		}
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return scopedSignOut{}, err
	}
	return pending, nil
}

func finishScopedSignOut(ctx context.Context, root string, pending scopedSignOut) error {
	var config scopedOperatorConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "scoped-operator.json"), &config); err != nil {
		return err
	}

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

	current, err := readScopedSignOut(root)
	if err != nil || current != pending.hash {
		return err
	}
	if err := os.Remove(filepath.Join(root, scopedPendingSignOutFile)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func callScopedSignOut(ctx context.Context, client *remoteio.Client, request any) error {
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return client.Call(deadline, remoteio.ScopedSignOutPath, request, nil)
}

func canConfigureScoped(root string) bool {
	if _, err := os.Lstat(filepath.Join(root, "operator.json")); !os.IsNotExist(err) {
		return false
	}
	var worker contract.WorkerConfig
	return remoteio.ReadPrivate(filepath.Join(root, "worker.json"), &worker) == nil &&
		worker.MachineKey != "" && worker.BrokerKey != "" && worker.GuestGrant == ""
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
