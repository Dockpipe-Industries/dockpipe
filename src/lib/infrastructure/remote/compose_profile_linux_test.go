package remote

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
)

func TestComposeProfileQualification(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	t.Setenv("DOCKPIPE_DOCKER_BIN", "")
	t.Setenv("PATH", home+":/usr/bin:/bin")
	t.Setenv("TOKEN", "placeholder")
	cli := os.Getenv("DOCKPIPE_COMPOSE_TEST_CLI")
	if cli == "" {
		t.Skip("set DOCKPIPE_COMPOSE_TEST_CLI to a built candidate")
	}
	if !filepath.IsAbs(cli) {
		t.Fatal("candidate must be an absolute path")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	project := "paired-" + strings.ToLower(rand.Text())
	file := filepath.Join(root, "compose.yaml")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	resolverDir, err := infrastructure.PackagesResolversDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(resolverDir, 0700); err != nil {
		t.Fatal(err)
	}
	resolver := filepath.Join(resolverDir, "fixture")
	if err := os.Mkdir(resolver, 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(resolver, "profile"), "DOCKPIPE_SECRET_ENVIRONMENT_RESOLVE=resolve.sh\n")
	write(filepath.Join(resolver, "resolve.sh"), `set -eu
read -r value < "$HOME/fixture"
printf '{"schema":"dockpipe.secret-environment/v1","values":{"TOKEN":"%s"}}' "$value"
`)
	write(filepath.Join(root, "dockpipe.config.json"), `{"secrets":{"environments":{"development":{"resolver":"fixture","bindings":{"TOKEN":"DEMO"}}}}}`)

	source, err := os.ReadFile("../../../../examples/compose-environment/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	write(file, strings.Replace(string(source), "  web:\n", "  web:\n    environment:\n      TOKEN: ${TOKEN:?required}\n", 1))

	run := func(program string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Dir = root
		output, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(output), "fixture-value") {
			t.Fatalf("failed %s: %v", program, err)
		}
		return strings.TrimSpace(string(output))
	}
	docker := func(args ...string) string {
		return run("docker", append([]string{"compose", "-p", project, "-f", file}, args...)...)
	}
	defer func() {
		cleanup, stopCleanup := context.WithTimeout(context.Background(), 30*time.Second)
		defer stopCleanup()
		command := exec.CommandContext(cleanup, "docker", "compose", "-p", project, "-f", file, "down", "-t", "0", "--volumes")
		if err := command.Run(); err != nil {
			t.Errorf("cleanup of %s failed: %v", project, err)
		}
	}()
	docker("up", "--pull", "never", "--wait", "-d")
	web := docker("ps", "-q", "web")
	db := docker("ps", "-q", "db")
	docker("exec", "-T", "db", "touch", "/data/sentinel")

	path := run(cli, "environment", "generate", "--kind", "compose", "--project", project, "--compose-file", file, "--name", "Demo", "--personal", "--print-path")
	settings := fmt.Sprintf("schema: dockpipe.environment/v1\nname: Demo\nkind: compose\ncompose:\n  project: %s\n  files: [%q]\n  secrets: {environment: development, bindings: [TOKEN]}\n", project, file)
	write(path, settings)
	args := []string{"environment", "reconcile", "--name", "Demo", "--service", "web"}
	var review struct{ Approve string }
	if json.Unmarshal([]byte(run(cli, args...)), &review) != nil || review.Approve == "" {
		t.Fatal("invalid preview")
	}
	args = append(args, "--approve", review.Approve)

	_, admin, _, config, state, permissions, _ := featureFixture(t)
	permissions.DockerRead = true
	if err := WritePrivate(filepath.Join(state, "features.json"), permissions); err != nil {
		t.Fatal(err)
	}
	config.Profiles = map[string]contract.Profile{"demo-web": {CLIArguments: args, Workdir: root, TimeoutSeconds: 45}}
	workerCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- runWorker(workerCtx, state, cli, config, true, nil, localWorkerOptions{}) }()
	defer func() { stop(); <-done }()
	var target contract.FeatureTarget
	for target.Node == "" && ctx.Err() == nil {
		catalogs, err := admin.InstalledWorkflowCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, catalog := range catalogs {
			if slices.Contains(catalog.WorkflowProfiles, "demo-web") {
				target = catalog.Target
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	for index, value := range []string{"fixture-value-one", "fixture-value-two"} {
		write(filepath.Join(home, "fixture"), value+"\n")
		submit := contract.Submission{
			ID:                fmt.Sprintf("demo-%d", index),
			Node:              target.Node,
			Target:            target,
			Profile:           "demo-web",
			ProfileArgvSHA256: contract.InstalledCLIArgumentsDigest(args),
		}

		var job contract.Job
		if err := admin.Call(ctx, "/v1/submit", submit, &job); err != nil || job.Submission != submit {
			t.Fatal("submit", err)
		}
		for job.Result == nil && ctx.Err() == nil {
			time.Sleep(150 * time.Millisecond)
			if err := admin.Call(ctx, "/v1/job", map[string]string{"id": submit.ID}, &job); err != nil {
				t.Fatal(err)
			}
		}
		if job.Result == nil || job.Result.Status != "success" || len(job.Result.Artifacts) > 0 || strings.Contains(job.Result.Log, "fixture-value") {
			t.Fatal("worker failure or disclosure", job.Status)
		}
		check := exec.CommandContext(ctx, "docker", "compose", "-p", project, "-f", file, "exec", "-T", "web", "sh", "-c", `read -r expected && test "$TOKEN" = "$expected"`)
		check.Stdin = strings.NewReader(value + "\n")
		if err := check.Run(); err != nil {
			t.Fatal("rotation not received")
		}
		next := docker("ps", "-q", "web")
		if next == "" || db == "" || next == web || db != docker("ps", "-q", "db") {
			t.Fatal("unexpected replacement")
		}
		web = next
		docker("exec", "-T", "db", "test", "-f", "/data/sentinel")
		t.Log("verified worker rotation", index+1)
	}
}
