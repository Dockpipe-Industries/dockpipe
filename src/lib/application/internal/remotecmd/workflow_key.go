package remotecmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/hardwarekey"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

// RegisterWorkflowKey uses the native ceremony without extending pairing trust
// to workflows. Enrollment is local and cannot replace an existing owner.
func RegisterWorkflowKey(ctx context.Context, directory, rootsPath string) error {
	roots, err := readAttestationRoots(rootsPath)
	if err != nil {
		return err
	}
	registry, err := hardwarekey.NewRegistry(string(roots))
	if err != nil {
		return err
	}

	path := filepath.Join(directory, "owner.json")
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return errors.New("workflow approval key already enrolled")
	}

	options, session, err := registry.BeginRegistration()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithDeadline(ctx, session.Expires)
	defer cancel()
	return runHardwareCeremony(ctx, func() (hardwareCeremonyOptions, error) {
		return hardwareCeremonyOptions{
			Kind: "create", Options: options, Title: "Register workflow approval key",
			Details: "This key will authorize workflow revisions on this account.",
		}, nil
	}, func(response []byte) (bool, error) {
		if err := registry.FinishRegistration(*session, response); err != nil {
			return false, err
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return false, infrastructure.WritePrivateJSONExclusive(path, registry)
	})
}

func workflowKey(path string) (*hardwarekey.Registry, error) {
	var registry hardwarekey.Registry
	if err := remoteio.ReadPrivate(path, &registry); err != nil {
		return nil, fmt.Errorf("read workflow approval key: %w", err)
	}
	if len(registry.Keys) != 1 {
		return nil, errors.New("expected one workflow approval key")
	}
	return &registry, registry.Validate()
}

// WorkflowKeyAuthenticator pins the enrolled identity at listener startup.
// Reload counters under the same lock for every fresh assertion.
func WorkflowKeyAuthenticator(directory string) (func(context.Context, string) error, error) {
	return workflowKeyAuthenticator(directory, runHardwareCeremony)
}

type keyCeremony func(context.Context, func() (hardwareCeremonyOptions, error), func([]byte) (bool, error)) error

func workflowKeyAuthenticator(directory string, interact keyCeremony) (func(context.Context, string) error, error) {
	if err := infrastructure.ValidatePrivatePath(directory, true); err != nil {
		return nil, err
	}

	path := filepath.Join(directory, "owner.json")
	pinned, err := workflowKey(path)
	if err != nil {
		return nil, err
	}

	return func(ctx context.Context, digest string) error {
		unlock, err := remoteio.Lock(filepath.Join(directory, "approval.lock"))
		if err != nil {
			return err
		}
		defer unlock()

		current, err := workflowKey(path)
		if err != nil {
			return err
		}
		expected := pinned.Keys[0].Credential
		actual := current.Keys[0].Credential
		if !bytes.Equal(expected.ID, actual.ID) || !bytes.Equal(expected.PublicKey, actual.PublicKey) ||
			!bytes.Equal(pinned.UserID, current.UserID) || pinned.RootsPEM != current.RootsPEM {
			return errors.New("workflow approval owner changed")
		}

		options, session, err := current.BeginAssertion()
		if err != nil {
			return err
		}
		return interact(ctx, func() (hardwareCeremonyOptions, error) {
			return hardwareCeremonyOptions{
				Kind: "get", Options: options, Title: "Approve one workflow revision",
				Details: "Compare the reviewed revision digest before using your key.\n" + digest,
			}, nil
		}, func(response []byte) (bool, error) {
			updated, err := current.FinishAssertion(*session, response)
			if err != nil {
				return false, err
			}
			if err := ctx.Err(); err != nil {
				return false, err
			}
			return false, remoteio.WritePrivate(path, updated)
		})
	}, nil
}
