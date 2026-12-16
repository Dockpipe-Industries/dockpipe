package remotecmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
)

func TestLaunchAgentDisabledRequiresExplicitEnable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	root := privateConnectionDirectory(t)
	t.Setenv("PATH", root)
	t.Setenv("TEST_ROOT", root)
	name := remoteServiceName(root, "worker")
	t.Setenv("TEST_LABEL", name)
	script := `#!/bin/sh
echo "$1" >> "$TEST_ROOT/actions"
case "$1" in
    print-disabled)
        if [ ! -f "$TEST_ROOT/enabled" ] || [ -s "$TEST_ROOT/reverted" ]; then
            printf 'disabled services = {\n  "%s" => disabled\n  "other" => enabled\n}\n' "$TEST_LABEL"
        fi
        ;;
    print)
        case "$2" in
            */"$TEST_LABEL") exit 113 ;;
        esac
        ;;
    enable)
        : > "$TEST_ROOT/reverted"
        [ "$2" = "$TEST_TARGET" ] || exit 9
        : > "$TEST_ROOT/enabled"
        ;;
    disable)
        echo disabled > "$TEST_ROOT/reverted"
        ;;
    bootstrap)
        [ -z "$FAIL_BOOTSTRAP" ] || exit 9
        [ -f "$TEST_ROOT/enabled" ] || exit 5
        ;;
    *) exit 1 ;;
esac
`
	t.Setenv("TEST_TARGET", launchAgentDomain()+"/"+name)
	if err := os.WriteFile(filepath.Join(root, "launchctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "plutil"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := serviceDefinition{
		name: name, role: "worker", path: filepath.Join(root, name+".plist"), content: "verified",
		args: []string{filepath.Join(root, "dockpipe"), "remote", "worker", "--state", root},
	}
	pending := filepath.Join(root, "worker-service-update.json")
	writeConnectionFixture(t, root, "worker-service-update.json", map[string]bool{"pending": true})
	if err := os.WriteFile(definition.path, []byte(definition.content), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	for _, mode := range []serviceUpdateMode{replaceServiceRegistration, updateStandardWorker, recoverLaunchAgentRegistration} {
		err := activateLaunchAgent(ctx, definition, mode, true)
		if err == nil || !strings.Contains(err.Error(), "Enable service") {
			t.Fatalf("expected actionable disabled diagnosis: %v", err)
		}
	}
	calls, _ := os.ReadFile(filepath.Join(root, "actions"))
	if strings.Contains(string(calls), "bootstrap") || strings.Contains(string(calls), "enable") || strings.Contains(string(calls), "bootout") {
		t.Fatalf("disabled service was changed: %s", calls)
	}

	if _, err := os.Stat(pending); err != nil {
		t.Fatal("disabled service lost its pending marker")
	}
	t.Setenv("FAIL_BOOTSTRAP", "true")
	if err := enableLaunchAgent(ctx, definition); err == nil {
		t.Fatal("failed bootstrap reported success")
	}
	if marker, err := os.Stat(filepath.Join(root, "reverted")); err != nil || marker.Size() == 0 {
		t.Fatal("idle registration was not disabled after failed startup")
	}
	if err := os.Truncate(filepath.Join(root, "actions"), 0); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAIL_BOOTSTRAP", "")
	if err := enableLaunchAgent(ctx, definition); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatal("successful bootstrap left a pending update")
	}
	calls, _ = os.ReadFile(filepath.Join(root, "actions"))
	if !strings.Contains(string(calls), "enable\n") || strings.Count(string(calls), "bootstrap\n") != 1 {
		t.Fatalf("expected enable followed by one bootstrap: %s", calls)
	}
}

func TestLaunchAgentInventoryAcrossStateDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	directory := t.TempDir()
	t.Setenv("PATH", directory)
	t.Setenv("TEST_DIR", directory)
	// The fixture feeds the same JSON that plutil emits to the identity reader.
	if err := os.WriteFile(filepath.Join(directory, "plutil"), []byte("#!/bin/sh\n/bin/cat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
case "$1" in
    print-disabled) printf '"%s" => true\n' "$TEST_DISABLED" ;;
    print)
        name=${2##*/}
        [ "$name" != "$TEST_DISABLED" ] || exit 113
        printf '\tpath = %s/%s.plist\n' "$TEST_DIR" "$name"
        if [ "$name" = "$TEST_BROKER" ]; then
            printf '\tstate = running\n\tpid = 42\n'
        else
            printf '\tstate = spawn scheduled\n\truns = 19\n\tlast exit code = 1\n'
        fi
        ;;
    *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(directory, "launchctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	definitions := make(map[string]serviceDefinition)
	for index, role := range []string{"worker", "worker", "worker", "broker"} {
		root := filepath.Join(directory, fmt.Sprintf("state %d", index))
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
		command := role
		name := remoteServiceName(root, role)
		if index == 0 {
			t.Setenv("TEST_DISABLED", name)
		}
		endpoint := fmt.Sprintf("https://manager-%d.example.com", index)
		if role == "broker" {
			command = "serve"
			t.Setenv("TEST_BROKER", name)
			writeConnectionFixture(t, root, "operator.json", OperatorConfig{Schema: contract.Version, Endpoint: endpoint})
		} else {
			writeConnectionFixture(t, root, "worker.json", contract.WorkerConfig{Schema: contract.Version, Endpoint: endpoint})
		}
		args := []string{filepath.Join(directory, "dockpipe"), "remote", command, "--state", root}
		data, err := json.Marshal(launchAgentPlist{Label: name, ProgramArguments: args})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(directory, name+".plist")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		definitions[name] = serviceDefinition{name: name, role: role, path: path, args: args, content: string(data)}
	}

	items, warnings := inspectLaunchAgents(context.Background(), directory, func(ctx context.Context, root, role string) (serviceDefinition, error) {
		return definitions[remoteServiceName(root, role)], nil
	})
	if len(warnings) != 0 || len(items) != 4 {
		t.Fatalf("incomplete inventory: %v, %v", items, warnings)
	}
	counts := map[string]int{}
	for _, item := range items {
		counts[item.Status]++
		if !item.CanRemove || item.CanEnable != (item.Status == "disabled") || registrationEndpoint(item.Role, item.StateDirectory) == "" {
			t.Fatalf("wrong service controls or missing endpoint: %+v", item)
		}
	}
	if counts["disabled"] != 1 || counts["crash-loop"] != 2 || counts["running"] != 1 {
		t.Fatalf("wrong manager states: %v", counts)
	}
}

func TestLaunchAgentLoadedInvocationMatchesProfile(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "dockpipe")
	definition := serviceDefinition{path: filepath.Join(root, "worker.plist"), args: []string{executable, "remote", "worker", "--state", root}}
	output := fmt.Sprintf("\tpath = %s\n\tprogram = %s\n\targuments = {\n\t\t%s\n\t}\n", definition.path, executable, strings.Join(definition.args, "\n\t\t"))
	if !matchesLaunchInvocation(definition, output) {
		t.Fatal("matching loaded job rejected")
	}
	for _, stale := range []string{strings.Replace(output, "\t\tworker\n", "\t\tserve\n", 1), strings.Replace(output, "--state\n\t\t"+root, "--state\n\t\t"+root+"-old", 1), strings.Replace(output, "program = "+executable, "program = other", 1)} {
		if matchesLaunchInvocation(definition, stale) {
			t.Fatal("accepted stale invocation")
		}
	}
}

func TestServiceSelectionRejectsWrongStateDirectory(t *testing.T) {
	wrong := remoteServiceName(t.TempDir(), "worker")
	err := manageRegistration(context.Background(), t.TempDir(), "worker", wrong, "launchd", false)
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("unexpected selection result: %v", err)
	}
}
