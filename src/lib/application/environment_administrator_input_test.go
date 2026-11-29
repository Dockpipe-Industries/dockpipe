package application

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnvironmentAdministratorInputEditsOneRule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fleet.yaml")
	policy := fmt.Sprintf(`# Operator policy
schema: dockpipe.environment/v1
kind: access-policy
name: fleet
access:
  - source: {node: workstation, fingerprint: %s}
    destination: {node: windows, fingerprint: %s}
    client_key: %s
    client_token_hash: %s
    grants:
      - feature: desktop.view
      - feature: desktop.control
      - feature: monitoring.system # keep this grant
`, strings.Repeat("a", 64), strings.Repeat("b", 64), base64.RawURLEncoding.EncodeToString(make([]byte, 32)), strings.Repeat("c", 64))
	if err := os.WriteFile(path, []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	inspect := func() string {
		t.Helper()
		var output bytes.Buffer
		if err := editEnvironmentAdministratorInput([]string{"--file", path}, &output); err != nil {
			t.Fatal(err)
		}
		var view struct {
			Digest string              `json:"sha256"`
			Rules  []desktopAccessRule `json:"rules"`
		}
		if err := json.Unmarshal(output.Bytes(), &view); err != nil || len(view.Rules) != 1 || view.Rules[0].Destination != "windows" {
			t.Fatalf("unexpected rule inspection: %+v, %v", view, err)
		}
		return view.Digest
	}
	change := func(digest, setting string, output *bytes.Buffer) error {
		return editEnvironmentAdministratorInput([]string{"--file", path, "--rule", "0", "--expected-sha256", digest, "--setting", setting}, output)
	}

	before := inspect()
	var enabled bytes.Buffer
	if err := change(before, "allow", &enabled); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"# Operator policy", "monitoring.system # keep this grant", administratorInputGrant} {
		if !strings.Contains(enabled.String(), value) {
			t.Fatalf("updated YAML lacked %q", value)
		}
	}
	if err := os.WriteFile(path, enabled.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var disabled bytes.Buffer
	if err := change(before, "deny", &disabled); err == nil {
		t.Fatal("accepted a stale policy digest")
	}
	if err := change(inspect(), "deny", &disabled); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(disabled.String(), administratorInputGrant) || !strings.Contains(disabled.String(), "monitoring.system # keep this grant") {
		t.Fatal("disabling administrator input changed unrelated grants")
	}
}
