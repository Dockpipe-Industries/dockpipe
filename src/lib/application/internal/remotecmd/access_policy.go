package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

type scopedOperatorConfig struct {
	Source    contract.ConnectionMember `json:"source"`
	Identity  remoteidentity.Identity   `json:"identity"`
	BrokerKey string                    `json:"broker_key"`
	Endpoint  string                    `json:"endpoint"`
	Token     string                    `json:"token"`
}

type scopedPairing struct {
	Source    contract.ConnectionMember
	BrokerKey string
	Endpoint  string
}

func readScopedPairing(root string) (scopedPairing, error) {
	if err := requireScopedOperatorDirectory(root); err != nil {
		return scopedPairing{}, err
	}
	var worker contract.WorkerConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "worker.json"), &worker); err != nil {
		return scopedPairing{}, err
	}
	source := contract.ConnectionMember{Node: worker.Node, Fingerprint: remoteidentity.Fingerprint(worker.MachineKey)}
	if !contract.ValidID(source.Node) || source.Fingerprint == "" || remoteidentity.Fingerprint(worker.BrokerKey) == "" ||
		worker.GuestGrant != "" || contract.Endpoint(worker.Endpoint) != nil {
		return scopedPairing{}, errors.New("client access requires a separately paired machine with a valid broker address")
	}
	return scopedPairing{Source: source, BrokerKey: worker.BrokerKey, Endpoint: worker.Endpoint}, nil
}

func newScopedOperator(pairing scopedPairing) (scopedOperatorConfig, error) {
	identity, err := remoteidentity.New()
	if err != nil {
		return scopedOperatorConfig{}, err
	}
	token, err := remoteio.Secret()
	if err != nil {
		return scopedOperatorConfig{}, err
	}
	return scopedOperatorConfig{
		Source: pairing.Source, Identity: identity, BrokerKey: pairing.BrokerKey,
		Endpoint: pairing.Endpoint, Token: token,
	}, nil
}

func configureScopedOperator(root string) error {
	unlock, err := remoteio.LockScopedOperator(root)
	if err != nil {
		return err
	}
	defer unlock()

	pairing, err := readScopedPairing(root)
	if err != nil {
		return err
	}

	path := filepath.Join(root, "scoped-operator.json")
	var config scopedOperatorConfig
	err = remoteio.ReadPrivate(path, &config)
	switch {
	case os.IsNotExist(err):
		config, err = newScopedOperator(pairing)
		if err != nil {
			return err
		}
		if err := remoteio.WritePrivate(path, config); err != nil {
			return err
		}
	case err != nil:
		return err
	case config.Identity.Validate() != nil || len(config.Token) != 64:
		return errors.New("invalid scoped client identity")
	case config.Source != pairing.Source || config.BrokerKey != pairing.BrokerKey:
		replacement, err := newScopedOperator(pairing)
		if err != nil {
			return err
		}
		if err := replaceScopedOperator(root, path, pairing, config, replacement); err != nil {
			return err
		}
		config = replacement
	case config.Endpoint != pairing.Endpoint:
		// The same paired source and broker key retain their registration
		// when the pinned broker is reached at a different address.
		publication, err := remoteio.LockScopedSessionPublication(root)
		if err != nil {
			return err
		}
		config.Endpoint = pairing.Endpoint
		err = remoteio.WritePrivate(path, config)
		publication()
		if err != nil {
			return err
		}
	}

	// #nosec G117 -- Registration exports a public identity key and a one-way token digest.
	return json.NewEncoder(os.Stdout).Encode(struct {
		Source          contract.ConnectionMember `json:"source"`
		ClientKey       string                    `json:"client_key"`
		ClientTokenHash string                    `json:"client_token_hash"`
	}{config.Source, config.Identity.PublicKey, remoteio.Hash(config.Token)})
}

func replaceScopedOperator(root, path string, pairing scopedPairing, previous, next scopedOperatorConfig) error {
	pending, lockErr := lockScopedSession(root)
	if lockErr != nil && !errors.Is(lockErr, errMissingScopedRecovery) {
		return lockErr
	}
	signOutErr := errors.Join(lockErr, finishScopedSignOuts(context.Background(), root, pending))

	unlock, err := remoteio.LockScopedSessionPublication(root)
	if err != nil {
		return err
	}
	defer unlock()

	currentPairing, err := readScopedPairing(root)
	if err != nil {
		return err
	}
	if currentPairing != pairing {
		return errors.New("the worker pairing changed during scoped setup; rerun client-init")
	}
	previousState, err := readScopedLockState(root)
	if err != nil {
		return err
	}
	revision, err := remoteio.Secret()
	if err != nil {
		return err
	}
	// Fence all previous local sessions and pending sign-outs before
	// publishing the replacement broker and client identity.
	if err := writeScopedLockState(root, scopedLockState{Revision: revision}); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(root, scopedSessionFilename)); err != nil && !os.IsNotExist(err) {
		return errors.Join(err, writeScopedLockState(root, previousState))
	}
	if err := remoteio.WritePrivate(path, next); err != nil {
		var installed scopedOperatorConfig
		if readErr := remoteio.ReadPrivate(path, &installed); readErr == nil &&
			installed.Identity.PublicKey == previous.Identity.PublicKey && installed.Token == previous.Token {
			return errors.Join(err, writeScopedLockState(root, previousState))
		}
		return err
	}
	if signOutErr != nil {
		fmt.Fprintln(os.Stderr, "Client registration replaced. The previous broker did not confirm sign-out. Ask its owner to revoke the old client's access.")
	}
	return nil
}

func scopedOperatorClient(root string) (*remoteio.Client, error) {
	unlock, err := remoteio.LockScopedSessionPublication(root)
	if err != nil {
		return nil, err
	}
	defer unlock()

	var config scopedOperatorConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "scoped-operator.json"), &config); err != nil {
		return nil, err
	}

	session, err := readCurrentScopedSession(root)
	if err != nil {
		return nil, err
	}
	client, err := config.client(session.Token)
	if err != nil {
		return nil, err
	}
	client.CheckScopedSession = func() error {
		current, err := readCurrentScopedSession(root)
		if err != nil || current.Token != session.Token {
			return remoteio.ErrOperatorLocked
		}
		return nil
	}
	return client, nil
}

func (config scopedOperatorConfig) client(token string) (*remoteio.Client, error) {
	return remoteio.NewWorkerClient(contract.WorkerConfig{
		Endpoint: config.Endpoint, Token: token, BrokerKey: config.BrokerKey,
		MachineKey: config.Identity.PublicKey, MachinePrivateKey: config.Identity.PrivateKey,
	})
}

func readActiveAccessPolicy(ctx context.Context, root string) error {
	ctx, cancel := context.WithTimeout(ctx, featureCommandTimeout)
	defer cancel()

	client, err := localOperatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()
	return printActiveAccessPolicy(ctx, client)
}

func printActiveAccessPolicy(ctx context.Context, client *remoteio.Client) error {
	var installed *contract.AccessPolicy
	if err := client.Call(ctx, "/v1/access-policy-status", struct{}{}, &installed); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(installed)
}

func EnvironmentAccessPolicy(ctx context.Context, policy contract.AccessPolicy, expected string, status bool) error {
	root, err := stateRoot("")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, remoteAuthenticationKey{}, true), featureCommandTimeout)
	defer cancel()

	client, err := localOperatorClient(root)
	if err != nil {
		return err
	}
	defer client.HTTP.CloseIdleConnections()

	if status {
		return printActiveAccessPolicy(ctx, client)
	}

	path := "/v1/access-policy-preview"
	if expected != "" {
		path = "/v1/access-policy-apply"
	}
	request := struct {
		Policy   contract.AccessPolicy `json:"policy"`
		Expected string                `json:"expected_digest,omitempty"`
	}{policy, expected}
	var result json.RawMessage
	if err := client.Call(ctx, path, request, &result); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func scopedClientSetup(args []string) error {
	flags := flag.NewFlagSet("remote client-init", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	state := flags.String("state", "", "private state directory")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("client-init accepts only --state")
	}
	directory, err := stateRoot(*state)
	if err != nil {
		return err
	}
	return configureScopedOperator(directory)
}
