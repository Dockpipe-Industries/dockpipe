package remotecmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"time"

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

func configureScopedOperator(root string) error {
	unlock, err := remoteio.LockScopedOperator(root)
	if err != nil {
		return err
	}
	defer unlock()

	if err := requireScopedOperatorDirectory(root); err != nil {
		return err
	}
	var worker contract.WorkerConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "worker.json"), &worker); err != nil {
		return err
	}
	source := contract.ConnectionMember{Node: worker.Node, Fingerprint: remoteidentity.Fingerprint(worker.MachineKey)}
	if !contract.ValidID(source.Node) || source.Fingerprint == "" ||
		remoteidentity.Fingerprint(worker.BrokerKey) == "" || worker.GuestGrant != "" {
		return errors.New("client access requires a separately paired machine")
	}

	path := filepath.Join(root, "scoped-operator.json")
	var config scopedOperatorConfig
	if err := remoteio.ReadPrivate(path, &config); os.IsNotExist(err) {
		identity, err := remoteidentity.New()
		if err != nil {
			return err
		}
		token, err := remoteio.Secret()
		if err != nil {
			return err
		}
		config = scopedOperatorConfig{Source: source, Identity: identity,
			BrokerKey: worker.BrokerKey, Endpoint: worker.Endpoint, Token: token}
		if err := remoteio.WritePrivate(path, config); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if config.Source != source || config.BrokerKey != worker.BrokerKey || config.Endpoint != worker.Endpoint ||
		config.Identity.Validate() != nil {
		return errors.New("existing scoped client identity differs from the current pairing")
	}

	// #nosec G117 -- Registration exports a public identity key and a one-way token digest.
	return json.NewEncoder(os.Stdout).Encode(struct {
		Source          contract.ConnectionMember `json:"source"`
		ClientKey       string                    `json:"client_key"`
		ClientTokenHash string                    `json:"client_token_hash"`
	}{config.Source, config.Identity.PublicKey, remoteio.Hash(config.Token)})
}

func scopedOperatorClient(root string) (*remoteio.Client, error) {
	var config scopedOperatorConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "scoped-operator.json"), &config); err != nil {
		return nil, err
	}

	readSession := func() (remoteio.ScopedSession, error) {
		var session remoteio.ScopedSession
		if err := remoteio.ReadPrivate(filepath.Join(root, scopedSessionFilename), &session); err != nil ||
			len(session.Token) != 64 || !session.CurrentAt(time.Now()) {
			return session, remoteio.ErrOperatorLocked
		}
		return session, nil
	}
	session, err := readSession()
	if err != nil {
		return nil, err
	}
	client, err := config.client(session.Token)
	if err != nil {
		return nil, err
	}
	client.CheckScopedSession = func() error {
		current, err := readSession()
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
	flags.SetOutput(io.Discard)
	state := flags.String("state", "", "private state directory")
	if err := flags.Parse(args); err != nil {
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
