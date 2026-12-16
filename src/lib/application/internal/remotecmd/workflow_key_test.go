//go:build linux || darwin

package remotecmd

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"dockpipe/src/lib/infrastructure/hardwarekey"
	remoteio "dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/internal/testsupport/securitykey"
)

func registerTestWorkflowKey(t *testing.T, path string) *securitykey.Fixture {
	t.Helper()
	fixture := securitykey.New(t)
	registry, err := hardwarekey.NewRegistry(fixture.RootsPEM)
	if err != nil {
		t.Fatal(err)
	}

	options, session, err := registry.BeginRegistration()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.FinishRegistration(*session, fixture.Registration(data)); err != nil {
		t.Fatal(err)
	}
	if err := remoteio.WritePrivate(path, registry); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func TestWorkflowKeyOwnerAndFreshness(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "private")
	path := filepath.Join(directory, "owner.json")
	if _, err := WorkflowKeyAuthenticator(directory); err == nil {
		t.Fatal("accepted missing owner")
	}

	fixture := registerTestWorkflowKey(t, path)
	digest := strings.Repeat("a", 64)
	var response []byte
	calls := 0
	authenticate, err := workflowKeyAuthenticator(directory, func(ctx context.Context, begin func() (hardwareCeremonyOptions, error), finish func([]byte) (bool, error)) error {
		calls++
		options, err := begin()
		if err != nil || options.Kind != "get" || !strings.Contains(options.Details, digest) {
			t.Fatal("incorrect workflow approval challenge", err)
		}
		if response == nil {
			data, err := json.Marshal(options.Options)
			if err != nil {
				t.Fatal(err)
			}
			response = fixture.Assertion(data)
		}
		_, err = finish(response)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := authenticate(t.Context(), digest); err != nil {
		t.Fatal(err)
	}
	registry, err := workflowKey(path)
	if err != nil || registry.Keys[0].Credential.Authenticator.SignCount == 0 {
		t.Fatal("counter not persisted", err)
	}
	if err := authenticate(t.Context(), digest); err == nil {
		t.Fatal("replayed assertion accepted")
	}

	registerTestWorkflowKey(t, path)
	if err := authenticate(t.Context(), digest); err == nil || calls != 2 {
		t.Fatal("changed owner prompted or accepted")
	}
}
