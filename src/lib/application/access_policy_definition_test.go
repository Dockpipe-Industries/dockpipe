package application

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"dockpipe/src/lib/model/managedenvironment"
)

func TestAccessScopesRoundTripThroughEnvironmentYAML(t *testing.T) {
	data := []byte(`schema: dockpipe.environment/v1
name: fleet
kind: access-policy
access:
  - source: {node: phone, fingerprint: ` + strings.Repeat("a", 64) + `}
    client_key: ` + base64.RawURLEncoding.EncodeToString(make([]byte, 32)) + `
    client_token_hash: ` + strings.Repeat("b", 64) + `
    user: {issuer: "dockpipe:hardware-key", subject: operator}
    destination: {node: host, fingerprint: ` + strings.Repeat("c", 64) + `}
    grants:
      - {feature: files.read, scope: all}
      - {feature: containers.read, scope: limit, containers: [` + strings.Repeat("d", 64) + `]}
      - {feature: browser.connect, scope: limit, addresses: ["*.example.test:443"]}
      - {feature: workflows.run, scope: limit, profiles: [lint]}
`)
	definition, err := decodeEnvironment(data)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "access.environment.yaml")
	if err := saveNewEnvironment(path, definition); err != nil {
		t.Fatal(err)
	}
	reloaded, err := readEnvironment(path)
	if err != nil || !reflect.DeepEqual(reloaded.BrokerAccessPolicy(), definition.BrokerAccessPolicy()) {
		t.Fatalf("access scopes did not survive save and reload: %v", err)
	}
	rule := reloaded.BrokerAccessPolicy().Rules[0]
	if rule.User == nil || rule.User.Subject != "operator" {
		t.Fatal("reloaded policy dropped the named account binding")
	}
	grants := rule.Grants
	if grants[0].Scope != "all" || !grants[2].AllowsAddress("app.example.test:443") || grants[2].AllowsAddress("example.test:443") {
		t.Fatal("reloaded policy changed the selected scopes")
	}
}

func TestAccessGroupPolicyRoundTrip(t *testing.T) {
	data := []byte(`schema: dockpipe.environment/v1
name: fleet
kind: access-policy
access: []
access_groups:
  - name: production
    members:
      - node: web
        fingerprint: ` + strings.Repeat("a", 64) + `
access_group_links:
  - from: ungrouped
    to: production
`)
	definition, err := decodeEnvironment(data)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "access.yaml")
	if err := saveNewEnvironment(path, definition); err != nil {
		t.Fatal(err)
	}
	reloaded, err := readEnvironment(path)
	if err != nil || !reflect.DeepEqual(reloaded.BrokerAccessPolicy(), definition.BrokerAccessPolicy()) {
		t.Fatalf("access groups did not survive save and reload: %+v, %v", reloaded, err)
	}
}

func TestAccessPolicyEnvironmentPreservesExplicitRevocation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.environment.yaml")
	if err := os.WriteFile(path, []byte("schema: dockpipe.environment/v1\nname: fleet\nkind: access-policy\naccess: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	declaration, err := readEnvironment(path)
	if err != nil || declaration.Kind != managedenvironment.AccessPolicy {
		t.Fatalf("reading empty policy: %+v, %v", declaration, err)
	}

	saved := filepath.Join(filepath.Dir(path), "saved.yaml")
	if err := saveNewEnvironment(saved, declaration); err != nil {
		t.Fatal(err)
	}
	reloaded, err := readEnvironment(saved)
	if err != nil || !reflect.DeepEqual(reloaded, declaration) {
		t.Fatalf("revocation did not round trip: %+v, %v", reloaded, err)
	}

	if err := os.WriteFile(path, []byte("schema: dockpipe.environment/v1\nname: fleet\nkind: access-policy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readEnvironment(path); err == nil {
		t.Fatal("missing rules accepted as an explicit revocation")
	}
}
