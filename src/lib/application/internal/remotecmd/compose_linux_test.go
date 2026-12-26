package remotecmd

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt in only on a local test daemon with the example image already cached.
func TestComposeDisposableLifecycle(t *testing.T) {
	cli := os.Getenv("DOCKPIPE_COMPOSE_TEST_CLI")
	if cli == "" {
		t.Skip("set DOCKPIPE_COMPOSE_TEST_CLI to a built candidate")
	}
	if !filepath.IsAbs(cli) {
		t.Fatal("candidate path must be absolute")
	}

	root := forwardingTestProject(t)
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DOCKPIPE_DOCKER_BIN", "")
	project := "example-" + strings.ToLower(rand.Text())
	compose := filepath.Join(root, "compose.yaml")
	definition := filepath.Join(root, "environment.yaml")
	source, err := os.ReadFile("../../../../../examples/compose-environment/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	writeForwardingFixture(t, compose, string(source))
	installForwardingResolver(t, root, `
IFS= read -r request || true
printf '{"schema":"dockpipe.secret-environment/v1","values":{"TOKEN":"%s"}}' "$FIXTURE_ROTATION"
`)

	run := func(program string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, program, args...)
		command.Dir = root
		output, err := command.CombinedOutput()
		if err != nil || strings.Contains(string(output), "fixture-value") {
			t.Fatalf("unexpected failure or disclosure from %s: %v", filepath.Base(program), err)
		}
		return strings.TrimSpace(string(output))
	}

	docker := func(args ...string) string {
		t.Helper()
		return run("docker", append([]string{"compose", "-p", project, "-f", compose}, args...)...)
	}
	t.Setenv("TOKEN", "placeholder")
	defer docker("down", "-t", "0", "--volumes")
	docker("up", "-d", "--pull", "never", "--wait")
	database := docker("ps", "-q", "db")
	web := docker("ps", "-q", "web")
	docker("exec", "-T", "db", "touch", "/data/sentinel")
	run(cli, "environment", "generate", "--name", "Demo", "--kind", "compose", "--project", project, "--compose-file", compose, "--file", definition)
	for _, action := range []string{"stop", "start"} {
		run(cli, "environment", action, "--file", definition, "--container-id", web)
	}

	settings := fmt.Sprintf("schema: dockpipe.environment/v1\nname: Demo\nkind: compose\ncompose:\n  project: %s\n  files: [%q]\n  secrets: {environment: development, bindings: [TOKEN]}\n", project, compose)
	writeForwardingFixture(t, definition, settings)
	updated := strings.Replace(string(source), "  web:\n", "  web:\n    environment:\n      TOKEN: ${TOKEN:?required}\n", 1)
	writeForwardingFixture(t, compose, updated)
	command := []string{"environment", "reconcile", "--file", definition, "--service", "web"}
	var review struct{ Approve string }
	if json.Unmarshal([]byte(run(cli, command...)), &review) != nil || review.Approve == "" {
		t.Fatal("missing preview")
	}

	for _, value := range []string{"fixture-value-one", "fixture-value-two"} {
		t.Setenv("FIXTURE_ROTATION", value)
		run(cli, append(command, "--approve", review.Approve)...)
		// Compare only synthetic values inside the fixture. Never print them.
		check := exec.CommandContext(t.Context(), "docker", "compose", "-p", project, "-f", compose,
			"exec", "-T", "web", "sh", "-c", `read -r expected && test "$TOKEN" = "$expected"`)
		check.Stdin = strings.NewReader(value + "\n")
		if err := check.Run(); err != nil {
			t.Fatal("service did not receive the reviewed binding")
		}
		next := docker("ps", "-q", "web")
		if next == "" || next == web || database == "" || database != docker("ps", "-q", "db") {
			t.Fatal("unexpected identities after rotation")
		}
		web = next
		docker("exec", "-T", "db", "test", "-f", "/data/sentinel")
		run(cli, append(command, "--approve", review.Approve)...)
		if web != docker("ps", "-q", "web") {
			t.Fatal("no-op replaced service")
		}
	}
	run(cli, "environment", "status", "--file", definition)
}
