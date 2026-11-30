package application

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/model/managedenvironment"
)

func TestEnvironmentAccessMatrixRoundTripsTypedRules(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "fleet.yaml")
	editPath := filepath.Join(directory, "rules.json")
	key := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	policy := fmt.Appendf(nil, `# Operator policy
schema: dockpipe.environment/v1
kind: access-policy
name: fleet # reviewed name
access:
  - source: {node: workstation, fingerprint: %s}
    destination: {node: windows, fingerprint: %s}
    client_key: %s
    client_token_hash: %s
    grants:
      - feature: files.read
        roots: [documents]
      - feature: browser.connect # keep the browser grant
        addresses: [preview.example:443]
      - feature: workflows.run
        bundles: [%s]
        profiles: [test]
      - feature: terminal.container
        containers: [%s]
  - source: {node: workstation, fingerprint: %s}
    destination: {node: linux, fingerprint: %s}
    client_key: %s
    client_token_hash: %s
    grants:
      - feature: monitoring.system # keep the unrelated grant
        roots: []
`, strings.Repeat("a", 64), strings.Repeat("b", 64), key, strings.Repeat("c", 64), strings.Repeat("d", 64), strings.Repeat("e", 64),
		strings.Repeat("a", 64), strings.Repeat("f", 64), key, strings.Repeat("c", 64))
	writeAccessMatrixTestFile(t, path, policy)
	matrix := inspectAccessMatrixForTest(t, path)
	if matrix.Digest != fmt.Sprintf("%x", sha256.Sum256(policy)) || len(matrix.Rules) != 2 ||
		matrix.Groups == nil || len(matrix.Groups) != 0 || matrix.GroupLinks == nil || len(matrix.GroupLinks) != 0 {
		t.Fatalf("unexpected inspection: %+v", matrix)
	}
	first := matrix.Rules[0]
	if first.Source.Node != "workstation" || first.Source.Fingerprint != strings.Repeat("a", 64) ||
		first.Destination.Node != "windows" || first.Destination.Fingerprint != strings.Repeat("b", 64) ||
		first.ClientKey != key || first.ClientTokenHash != strings.Repeat("c", 64) {
		t.Fatalf("unexpected identities: %+v", first)
	}
	expectedGrants := []remote.AccessGrant{
		{Feature: "files.read", Roots: []string{"documents"}},
		{Feature: "browser.connect", Addresses: []string{"preview.example:443"}},
		{Feature: "workflows.run", Bundles: []string{strings.Repeat("d", 64)}, Profiles: []string{"test"}},
		{Feature: "terminal.container", Containers: []string{strings.Repeat("e", 64)}},
	}
	if !slices.EqualFunc(first.Grants, expectedGrants, equalAccessMatrixGrant) {
		t.Fatalf("unexpected grant scopes: %+v", first.Grants)
	}

	args := []string{"--file", path, "--expected-sha256", matrix.Digest, "--edit-file", editPath}
	var inspected bytes.Buffer
	if err := editEnvironmentAccessMatrix([]string{"--file", path}, &inspected); err != nil {
		t.Fatal(err)
	}
	writeAccessMatrixTestFile(t, editPath, inspected.Bytes())
	var output bytes.Buffer
	if err := editEnvironmentAccessMatrix(args, &output); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(output.Bytes(), policy) {
		t.Fatal("the no-op changed the original YAML bytes")
	}

	matrix.Rules[0].Grants[0].Roots = []string{"new-root", "documents"}
	edited, err := json.Marshal(matrix)
	if err != nil {
		t.Fatal(err)
	}
	writeAccessMatrixTestFile(t, editPath, edited)
	output.Reset()
	if err := editEnvironmentAccessMatrix(args, &output); err != nil {
		t.Fatal(err)
	}
	for _, comment := range []string{
		"# Operator policy",
		"name: fleet # reviewed name",
		"browser.connect # keep the browser grant",
		"monitoring.system # keep the unrelated grant",
		"roots: []",
	} {
		if !strings.Contains(output.String(), comment) {
			t.Fatalf("edited YAML lost %q", comment)
		}
	}
	definition, err := decodeEnvironment(output.Bytes())
	if err != nil || !slices.EqualFunc(*definition.Access, matrix.Rules, equalAccessMatrixRule) {
		t.Fatalf("edited YAML changed the requested matrix: %+v, %v", definition, err)
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, policy) {
		t.Fatalf("rendering an edit changed the original policy: %v", err)
	}

	writeAccessMatrixTestFile(t, path, append(policy, '\n'))
	output.Reset()
	if err := editEnvironmentAccessMatrix(args, &output); err == nil || !strings.Contains(err.Error(), "access policy changed") || output.Len() != 0 {
		t.Fatalf("accepted a stale edit: %v, %q", err, output.String())
	}
}

func TestEnvironmentAccessMatrixEditsGroupsWithoutChangingRules(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "network.yaml")
	edit := filepath.Join(directory, "draft.json")
	writeAccessMatrixTestFile(t, path, []byte("schema: dockpipe.environment/v1\nname: fleet\nkind: access-policy\naccess: [] # keep these grants\n"))
	current := inspectAccessMatrixForTest(t, path)
	draft := fmt.Appendf(nil, `{"rules":[],"access_groups":[{"name":"build","members":[{"node":"builder","fingerprint":"%s"}]}],"access_group_links":[{"from":"ungrouped","to":"build"}]}`, strings.Repeat("a", 64))
	writeAccessMatrixTestFile(t, edit, draft)
	var output bytes.Buffer
	args := []string{"--file", path, "--expected-sha256", current.Digest, "--edit-file", edit}
	if err := editEnvironmentAccessMatrix(args, &output); err != nil {
		t.Fatal(err)
	}
	updated := output.Bytes()
	if !strings.Contains(string(updated), "# keep these grants") {
		t.Fatalf("group edit changed the existing rules section: %s", updated)
	}
	writeAccessMatrixTestFile(t, path, updated)
	current = inspectAccessMatrixForTest(t, path)
	if len(current.Groups) != 1 || len(current.GroupLinks) != 1 || current.Groups[0].Members[0].Node != "builder" {
		t.Fatalf("group data did not round trip: %+v", current)
	}
	writeAccessMatrixTestFile(t, edit, []byte(`{"rules":[],"access_groups":[],"access_group_links":[]}`))
	output.Reset()
	args[3] = current.Digest
	if err := editEnvironmentAccessMatrix(args, &output); err != nil {
		t.Fatal(err)
	}
	definition, err := decodeEnvironment(output.Bytes())
	if err != nil || len(definition.AccessGroups) != 0 || len(definition.AccessGroupLinks) != 0 {
		t.Fatalf("explicit removal did not clear the group policy: %+v, %v", definition, err)
	}
}

func TestEnvironmentAccessMatrixCreatesAndRevokes(t *testing.T) {
	directory := t.TempDir()
	editPath := filepath.Join(directory, "rules.json")
	path := filepath.Join(directory, "fleet.yaml")
	rules := []remote.AccessRule{{
		Source:          remote.ConnectionMember{Node: "workstation", Fingerprint: strings.Repeat("a", 64)},
		Destination:     remote.ConnectionMember{Node: "windows", Fingerprint: strings.Repeat("b", 64)},
		ClientKey:       base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
		ClientTokenHash: strings.Repeat("c", 64),
		Grants:          []remote.AccessGrant{{Feature: "desktop.view"}},
	}}
	writeAccessMatrixTestRules(t, editPath, rules)
	create := []string{"--name", "fleet", "--edit-file", editPath}
	var output bytes.Buffer
	if err := editEnvironmentAccessMatrix(create, &output); err != nil {
		t.Fatal(err)
	}
	definition, err := decodeEnvironment(output.Bytes())
	if err != nil || definition.Kind != managedenvironment.AccessPolicy || definition.Name != "fleet" ||
		!slices.EqualFunc(*definition.Access, rules, equalAccessMatrixRule) {
		t.Fatalf("unexpected new policy: %+v, %v", definition, err)
	}
	writeAccessMatrixTestFile(t, path, output.Bytes())
	matrix := inspectAccessMatrixForTest(t, path)

	var copyOutput bytes.Buffer
	copyArgs := []string{"--file", path, "--expected-sha256", matrix.Digest, "--edit-file", editPath, "--copy-name", "fleet-copy"}
	if err := editEnvironmentAccessMatrix(copyArgs, &copyOutput); err != nil {
		t.Fatal(err)
	}
	copied, err := decodeEnvironment(copyOutput.Bytes())
	if err != nil || copied.Name != "fleet-copy" || !slices.EqualFunc(*copied.Access, rules, equalAccessMatrixRule) {
		t.Fatalf("unexpected copied policy: %+v, %v", copied, err)
	}
	if view := inspectAccessMatrixForTest(t, path); view.Digest != matrix.Digest {
		t.Fatal("rendering a copy changed the source policy")
	}

	writeAccessMatrixTestFile(t, editPath, []byte("[]"))
	output.Reset()
	update := []string{"--file", path, "--expected-sha256", matrix.Digest, "--edit-file", editPath}
	if err := editEnvironmentAccessMatrix(update, &output); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), "access: []") {
		t.Fatalf("revocation is missing an explicit empty rule list: %s", output.String())
	}
	writeAccessMatrixTestFile(t, path, output.Bytes())
	if view := inspectAccessMatrixForTest(t, path); view.Rules == nil || len(view.Rules) != 0 {
		t.Fatalf("empty access matrix did not round trip: %+v", view)
	}

	for _, invalid := range []string{"null", "[] []", `[{"unexpected":true}]`} {
		writeAccessMatrixTestFile(t, editPath, []byte(invalid))
		output.Reset()
		if err := editEnvironmentAccessMatrix(create, &output); err == nil || output.Len() != 0 {
			t.Fatalf("accepted invalid edit input %q: %v", invalid, err)
		}
	}
	for _, invalidGrant := range []remote.AccessGrant{
		{Feature: "desktop.administrator-input"},
		{Feature: "files.write"},
		{Feature: "desktop.control", Roots: []string{"overbroad"}},
	} {
		rules[0].Grants = []remote.AccessGrant{invalidGrant}
		writeAccessMatrixTestRules(t, editPath, rules)
		output.Reset()
		if err := editEnvironmentAccessMatrix(create, &output); err == nil || output.Len() != 0 {
			t.Fatalf("accepted invalid grant %+v: %v", invalidGrant, err)
		}
	}
}

func TestEnvironmentAccessMatrixRejectsSharedYAMLChanges(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "fleet.yaml")
	editPath := filepath.Join(directory, "rules.json")
	policy := fmt.Appendf(nil, `schema: dockpipe.environment/v1
kind: access-policy
name: fleet
access: &rules
  - source: {node: workstation, fingerprint: %s}
    destination: {node: windows, fingerprint: %s}
    client_key: %s
    client_token_hash: %s
    grants: [{feature: monitoring.system}]
`, strings.Repeat("a", 64), strings.Repeat("b", 64), base64.RawURLEncoding.EncodeToString(make([]byte, 32)), strings.Repeat("c", 64))
	writeAccessMatrixTestFile(t, path, policy)
	matrix := inspectAccessMatrixForTest(t, path)
	writeAccessMatrixTestFile(t, editPath, []byte("[]"))

	var output bytes.Buffer
	args := []string{"--file", path, "--expected-sha256", matrix.Digest, "--edit-file", editPath}
	if err := editEnvironmentAccessMatrix(args, &output); err == nil || !strings.Contains(err.Error(), "anchors") || output.Len() != 0 {
		t.Fatalf("accepted a change to shared YAML: %v, %q", err, output.String())
	}
}

func inspectAccessMatrixForTest(t *testing.T, path string) environmentAccessMatrix {
	t.Helper()

	var output bytes.Buffer
	if err := editEnvironmentAccessMatrix([]string{"--file", path}, &output); err != nil {
		t.Fatal(err)
	}
	var matrix environmentAccessMatrix
	if err := json.Unmarshal(output.Bytes(), &matrix); err != nil {
		t.Fatal(err)
	}
	return matrix
}

func writeAccessMatrixTestRules(t *testing.T, path string, rules []remote.AccessRule) {
	t.Helper()

	data, err := json.Marshal(rules)
	if err != nil {
		t.Fatal(err)
	}
	writeAccessMatrixTestFile(t, path, data)
}

func writeAccessMatrixTestFile(t *testing.T, path string, data []byte) {
	t.Helper()

	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
