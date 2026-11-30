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

	if command == "lock" {
		client, err := lockScopedSession(root)
		if err != nil {
			return err
		}
		if client != nil {
			defer client.HTTP.CloseIdleConnections()
			if err := signOutScopedSession(ctx, client); err != nil {
				return errors.New("this device is locked, but the broker did not confirm sign-out")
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
		if signOutErr := signOutScopedSession(ctx, client); signOutErr != nil {
			return errors.Join(err, errors.New("the broker did not confirm sign-out of the unpublished session"))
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

func lockScopedSession(root string) (*remoteio.Client, error) {
	unlock, err := remoteio.LockScopedSessionPublication(root)
	if err != nil {
		return nil, err
	}
	defer unlock()

	revision, err := remoteio.Secret()
	if err != nil {
		return nil, err
	}
	if err := remoteio.WritePrivate(filepath.Join(root, scopedRevisionFilename), revision); err != nil {
		return nil, err
	}

	client, _ := scopedOperatorClient(root)
	if err := os.Remove(filepath.Join(root, scopedSessionFilename)); err != nil && !os.IsNotExist(err) {
		if client != nil {
			client.HTTP.CloseIdleConnections()
		}
		return nil, err
	}
	if client != nil {
		// This captured credential may now only be used to sign out at the broker.
		client.CheckScopedSession = nil
	}
	return client, nil
}

func signOutScopedSession(ctx context.Context, client *remoteio.Client) error {
	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return client.Call(deadline, remoteio.ScopedSignOutPath, struct{}{}, nil)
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
