package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/osauth"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

const scopedSessionFilename = "scoped-session.json"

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
	if err := remoteio.ReadPrivate(filepath.Join(root, scopedSessionFilename), &session); err != nil || session.Token != client.Token {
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

	unlock, err := remoteio.LockScopedOperator(root)
	if err != nil {
		return err
	}
	defer unlock()

	sessionPath := filepath.Join(root, scopedSessionFilename)
	if command == "lock" {
		client, err := scopedOperatorClient(root)
		if err == nil {
			defer client.HTTP.CloseIdleConnections()
			deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
			_ = client.Call(deadline, remoteio.ScopedSignOutPath, struct{}{}, nil)
			cancel()
		}
		// Locally stop every CLI and relay keepalive even when the broker is unreachable.
		if err := os.Remove(sessionPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(scopedSecurityStatus(root, ctx))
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
	if err := remoteio.WritePrivate(sessionPath, session); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(scopedSecurityStatus(root, ctx))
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
