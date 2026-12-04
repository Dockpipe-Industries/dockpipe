//go:build linux || darwin || windows

package application

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/packagebuild"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func runRESTFixtureCLI(t *testing.T, parent context.Context, executable, workspace, state, capabilities string, options ...string) (string, func()) {
	t.Helper()
	ctx, stop := context.WithCancel(parent)
	args := []string{"workflow", "serve", "--workdir", workspace,
		"--allow-submitted-workflows", "--run-store", state, "--capabilities-file", capabilities}
	command := exec.CommandContext(ctx, restFixtureExecutable(t, executable), append(args, options...)...)
	command.Dir = workspace
	if runtime.GOOS != "windows" {
		command.Cancel = func() error { return command.Process.Signal(os.Interrupt) }
	}
	command.WaitDelay = 2 * time.Second
	command.Stderr = os.Stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		stop()
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	shutdown := sync.OnceFunc(func() {
		stop()
		_ = command.Wait()
	})
	t.Cleanup(shutdown)
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "http://127.0.0.1:") {
		t.Fatalf("could not read the CLI workflow API listener address: %q, %v", line, err)
	}
	return strings.TrimSpace(line), shutdown
}

func restFixtureExecutable(t *testing.T, executable string) string {
	t.Helper()
	if filepath.IsAbs(executable) || filepath.Base(executable) == executable {
		return executable
	}

	path, err := filepath.Abs(executable)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func prepareRawRESTCommand(t *testing.T, ctx context.Context, base, token string, arguments []string) api.Validation {
	t.Helper()
	payload, err := json.Marshal(struct {
		Arguments []string `json:"arguments"`
	}{Arguments: arguments})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/command-revisions", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("raw command preparation returned %s", response.Status)
	}
	var revision api.Validation
	if err := json.NewDecoder(response.Body).Decode(&revision); err != nil {
		t.Fatal(err)
	}
	return revision
}

func waitRESTRun(t *testing.T, ctx context.Context, client *api.Client, id string) api.Run {
	t.Helper()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	for {
		run, err := client.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if run.Status != "running" {
			return run
		}

		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}
}

func writeRESTCapabilityConfig(t *testing.T, content string) string {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const name = "capabilities.json"
	writeRESTPackageWorkflowFile(t, directory, name, content)
	return filepath.Join(directory, name)
}

func TestRESTCapabilityFixtureUsesCanonicalPath(t *testing.T) {
	path := writeRESTCapabilityConfig(t, `{"enable":["files.write"]}`)
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || path != canonical {
		t.Fatalf("capability fixture returned a linked path: %q, canonical %q, %v", path, canonical, err)
	}
}

func writeRESTPackageWorkflowFile(t *testing.T, root, path, content string) {
	t.Helper()
	filename := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeReviewedWorkflowArchive(t *testing.T, global, source, name string) contract.PackageArchiveSelection {
	return writeReviewedFixtureArchive(t, global, source, "workflow", name)
}

func writeReviewedFixtureArchive(t *testing.T, global, source, kind, name string) contract.PackageArchiveSelection {
	t.Helper()
	archive := filepath.Join(global, "packages", kind+"s", "dockpipe-"+kind+"-"+name+"-1.0.0.tar.gz")
	if err := os.MkdirAll(filepath.Dir(archive), 0o700); err != nil {
		t.Fatal(err)
	}
	digest, err := packagebuild.WriteDirTarGzWithPrefix(source, archive, kind+"s/"+name)
	if err != nil {
		t.Fatal(err)
	}
	return contract.PackageArchiveSelection{Archive: archive, SHA256: digest}
}
