//go:build linux

package application

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTCLIScaffoldsWithInstalledCLI(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_CLI to a built DockPipe executable")
	}
	const callerToken = "fixture-scaffold-caller-000000000000000"
	const operatorToken = "fixture-scaffold-operator-000000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", operatorToken)
	t.Setenv("DOCKPIPE_GLOBAL_ROOT", t.TempDir())

	workspace := filepath.Join(t.TempDir(), "scaffold-project")
	baseline := filepath.Join(t.TempDir(), filepath.Base(workspace))
	for _, directory := range []string{workspace, baseline} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(workspace, "capabilities.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	base, _ := runRESTFixtureCLI(t, ctx, executable, workspace, filepath.Join(t.TempDir(), "run-store"), filepath.Join(workspace, "capabilities.json"), "--allow-cli-invocations")
	caller := api.NewClient(base, callerToken, nil)
	operator := api.NewClient(base, operatorToken, nil)
	commands := []struct {
		name      string
		arguments []string
		paths     []string
		editPath  string
		fail      bool
	}{
		{"project", []string{"init", "--gitignore"}, []string{"README.md", "dockpipe.config.json", ".gitignore", "workflows/example/config.yml"}, "", false},
		{"workflow", []string{"init", "starter job", "--from", "init"}, []string{"workflows/starter job/config.yml"}, "", false},
		{"action", []string{"action", "init", "scripts/fixture-action"}, []string{"scripts/fixture-action.sh"}, "", false},
		{"pre", []string{"pre", "init", "scripts/fixture-pre"}, []string{"scripts/fixture-pre.sh"}, "", false},
		{"template", []string{"template", "init", "--from", "blank", "starter-template"}, []string{"starter-template/config.yml"}, "", false},
		{"duplicate workflow", []string{"init", "starter job", "--from", "blank"}, []string{"workflows/starter job/config.yml"}, "workflows/starter job/config.yml", true},
		{"duplicate action", []string{"action", "init", "scripts/fixture-action"}, []string{"scripts/fixture-action.sh"}, "scripts/fixture-action.sh", true},
		{"duplicate pre", []string{"pre", "init", "scripts/fixture-pre"}, []string{"scripts/fixture-pre.sh"}, "scripts/fixture-pre.sh", true},
		{"duplicate template", []string{"template", "init", "starter-template"}, []string{"starter-template/config.yml"}, "starter-template/config.yml", true},
		{"preserve project", []string{"init"}, []string{"README.md", "dockpipe.config.json", ".gitignore", "workflows/example/config.yml"}, "README.md", false},
	}

	for _, command := range commands {
		t.Run(command.name, func(t *testing.T) {
			var editedPath string
			var original []byte
			var originalMode os.FileMode
			if command.editPath != "" {
				editedPath = filepath.Join(workspace, command.editPath)
				markScaffoldFile(t, filepath.Join(baseline, command.editPath))
				markScaffoldFile(t, editedPath)
				original, originalMode = readScaffoldFile(t, editedPath)
			}

			native := exec.CommandContext(ctx, restFixtureExecutable(t, executable), command.arguments...)
			native.Dir = baseline
			output, nativeErr := native.CombinedOutput()
			wantExit := 0
			if command.fail {
				var exit *exec.ExitError
				if !errors.As(nativeErr, &exit) {
					t.Fatalf("native CLI did not reject the duplicate scaffold: %v, %s", nativeErr, output)
				}
				wantExit = exit.ExitCode()
			} else if nativeErr != nil {
				t.Fatalf("native CLI scaffold failed: %v, %s", nativeErr, output)
			}

			first := api.NewClient(base, callerToken, nil)
			input := api.CommandRequest{Arguments: command.arguments}
			revision := prepareRawRESTCommand(t, ctx, base, callerToken, command.arguments)
			sdkRevision, err := caller.PrepareCommand(ctx, input)
			if err != nil || revision.RevisionID == "" || revision.RevisionID != sdkRevision.RevisionID || revision.Digest != sdkRevision.Digest {
				t.Fatalf("raw and typed REST did not prepare the same command: %+v / %+v, %v", revision, sdkRevision, err)
			}
			view, err := operator.Revision(ctx, revision.RevisionID)
			if err != nil || view.Command == nil || !slices.Equal(view.Command.Arguments, command.arguments) || view.Worker.Fingerprint == "" {
				t.Fatalf("operator review missed exact arguments or worker: %+v, %v", view, err)
			}

			request := api.StartRequest{RevisionID: revision.RevisionID, Target: "local", IdempotencyKey: command.name}
			if command.name == "project" {
				_, err := caller.Start(ctx, request)
				requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
				if _, err := os.Stat(filepath.Join(workspace, "dockpipe.config.json")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unapproved init created project state: %v", err)
				}
			}
			approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: revision.RevisionID, Digest: revision.Digest})
			if err != nil {
				t.Fatal(err)
			}
			request.ApprovalID = approval.ID
			started, startedErr := first.Start(ctx, request)
			if startedErr != nil {
				t.Fatal(startedErr)
			}
			retry, err := caller.Start(ctx, request)
			if err != nil || started.ID == "" || retry.ID != started.ID {
				t.Fatalf("REST retry got a different run: %+v / %+v, %v", started, retry, err)
			}

			result := waitRESTRun(t, ctx, caller, started.ID)
			transport := &http.Transport{}
			defer transport.CloseIdleConnections()
			second := api.NewClient(base, callerToken, &http.Client{Transport: transport})
			reconnected, reconnectedErr := second.Get(ctx, result.ID)
			if reconnectedErr != nil {
				t.Fatal(reconnectedErr)
			}
			wantStatus, wantJobStatus := "succeeded", "success"
			if command.fail {
				wantStatus, wantJobStatus = "failed", "failure"
			}
			if result.Status != wantStatus || result.ExitCode == nil || *result.ExitCode != wantExit ||
				reconnected.ID != result.ID || reconnected.Status != result.Status || reconnected.Output != result.Output {
				t.Fatalf("scaffold result disagreed with native CLI after reconnect: %+v / %+v", result, reconnected)
			}
			job, err := caller.MonitorRunSummary(ctx, result.ID)
			if err != nil || job.ID != result.ID || job.Status != wantJobStatus {
				t.Fatalf("scaffold run was missing from the shared DockPipe monitor: %+v, %v", job, err)
			}

			if editedPath != "" {
				contents, mode := readScaffoldFile(t, editedPath)
				if !bytes.Equal(original, contents) || mode != originalMode {
					t.Fatalf("scaffold changed existing user content or permissions in %s", editedPath)
				}
			}
			for _, path := range command.paths {
				checkScaffoldFile(t, filepath.Join(baseline, path), filepath.Join(workspace, path))
			}
		})
	}
}

func markScaffoldFile(t *testing.T, path string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.WriteString("\n# User-authored fixture edit\n")
	if err := errors.Join(writeErr, file.Close()); err != nil {
		t.Fatal(err)
	}
}

func checkScaffoldFile(t *testing.T, native, agent string) {
	t.Helper()
	expected, nativeMode := readScaffoldFile(t, native)
	actual, agentMode := readScaffoldFile(t, agent)
	if !bytes.Equal(expected, actual) {
		t.Fatalf("approved scaffold changed native CLI output for %s", agent)
	}
	if nativeMode != agentMode {
		t.Fatalf("approved scaffold changed native CLI permissions for %s", agent)
	}
}

func readScaffoldFile(t *testing.T, path string) ([]byte, os.FileMode) {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	return contents, info.Mode().Perm()
}
