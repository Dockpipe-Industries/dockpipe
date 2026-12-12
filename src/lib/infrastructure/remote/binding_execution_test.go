package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/secretenv"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestBindingWorkerAuthority(t *testing.T) {
	worker, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}
	broker, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}

	client := &Client{Identity: &worker, BrokerKey: broker.PublicKey}
	config := contract.WorkerConfig{
		Node: "node", MachineKey: worker.PublicKey, BrokerKey: broker.PublicKey,
		Delivery:      &contract.DeliveryPermission{TimeoutSeconds: 30},
		BindingGrants: []string{Hash("selected")},
	}
	job := contract.Job{
		Status: "running", Session: Hash("session"),
		Submission: contract.Submission{
			ID: "job", Node: config.Node, Target: workflowOnlyTarget(config, "instance"),
			BundleHash: Hash("bundle"), BindingGrant: config.BindingGrants[0],
		},
	}
	if !bindingWorkerAuthorized(client, config, job) {
		t.Fatal("paired worker grant rejected")
	}

	for _, change := range []func(*Client, *contract.WorkerConfig, *contract.Job){
		func(c *Client, _ *contract.WorkerConfig, _ *contract.Job) { c.Identity = nil },
		func(c *Client, _ *contract.WorkerConfig, _ *contract.Job) { c.BrokerKey = worker.PublicKey },
		func(_ *Client, c *contract.WorkerConfig, _ *contract.Job) { c.Delivery = nil },
		func(_ *Client, c *contract.WorkerConfig, _ *contract.Job) { c.GuestGrant = "guest" },
		func(_ *Client, c *contract.WorkerConfig, _ *contract.Job) { c.BindingGrants = nil },
		func(_ *Client, _ *contract.WorkerConfig, j *contract.Job) { j.RequestedBy = "delegated" },
		func(_ *Client, _ *contract.WorkerConfig, j *contract.Job) { j.BindingGrant = Hash("other") },
		func(_ *Client, _ *contract.WorkerConfig, j *contract.Job) { j.Target.Generation = Hash("another") },
		func(_ *Client, _ *contract.WorkerConfig, j *contract.Job) { j.Status = "unknown" },
		func(_ *Client, _ *contract.WorkerConfig, j *contract.Job) { j.CancelRequested = true },
	} {
		// Each case must stop before the first network call. No transport is configured.
		other := &Client{Identity: &worker, BrokerKey: broker.PublicKey}
		candidate, assignment := config, job
		change(other, &candidate, &assignment)
		result := executeBindingDelivery(t.Context(), other, t.TempDir(), "", candidate, "instance", assignment)
		if result.Status != "failure" {
			t.Fatal("unauthorized handoff reached execution")
		}
	}
}

func TestBindingWorkflowAdmission(t *testing.T) {
	for _, test := range []struct {
		name  string
		body  string
		allow bool
	}{
		{"host", "vault: environment\nsteps: [{kind: host, cmd: echo}]", true},
		{"YAML", "vault: environment\nforward_secrets: {environment: dev, bindings: [TOKEN]}\nsteps: [{kind: host, cmd: echo}]", true},
		{"wrong grant", "vault: environment\nforward_secrets: {environment: dev, bindings: [OTHER]}\nsteps: [{kind: host, cmd: echo}]", false},
		{"vault disabled", "vault: none\nsteps: [{kind: host, cmd: echo}]", false},
		{"container", "vault: environment\nsteps: [{cmd: echo}]", false},
		{"finally", "vault: environment\nsteps: [{kind: host, cmd: echo}]\nfinally: [{cmd: echo}]", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			bundle := contract.Bundle{
				WorkflowFile: "config.yml",
				Files:        []contract.BundleFile{{Path: "config.yml", Data: []byte("name: check\n" + test.body + "\n")}},
			}
			submission := bindingTestSubmission(t, bundle)
			_, err := bindingCommand(t.Context(), t.TempDir(), "dockpipe", "instance", submission, bundle, 10)
			if (err == nil) != test.allow {
				t.Fatalf("workflow admission failed: %v", err)
			}
		})
	}
}

func TestBindingRejectsOtherDeliveryModes(t *testing.T) {
	workflow := contract.BundleFile{Path: "config.yml", Data: []byte("name: sample\nvault: environment\nsteps: [{kind: host, cmd: echo}]\n")}
	testScript := contract.BundleFile{Path: "tests/run.sh", Data: []byte("exit 0\n")}
	for _, bundle := range []contract.Bundle{
		{WorkflowFile: workflow.Path, Files: []contract.BundleFile{workflow, testScript}, TestScript: testScript.Path},
		{CLIArguments: []string{"version"}},
		{WorkflowFile: workflow.Path, Files: []contract.BundleFile{workflow}, Artifacts: []string{"output"}},
		{TerminalArgv: []string{"relative"}},
	} {
		submission := bindingTestSubmission(t, bundle)
		_, err := bindingCommand(t.Context(), t.TempDir(), "", "instance", submission, bundle, 10)
		if err == nil {
			t.Fatal("worker accepted an unsupported binding delivery")
		}
	}
}

func bindingTestSubmission(t *testing.T, bundle contract.Bundle) contract.Submission {
	t.Helper()
	digest, err := bundle.Digest()
	if err != nil {
		t.Fatal(err)
	}
	submission := contract.Submission{
		ID: "job", Node: "worker", BundleHash: digest,
		Target: contract.FeatureTarget{Node: "worker", Generation: Hash("generation"), Fingerprint: Hash("worker")},
	}
	submission.BindingGrant = BindingGrant(submission, secretenv.Selection{Environment: "dev", Bindings: []string{"TOKEN"}})
	return submission
}

func TestBindingTerminalRootAndProcessLifetime(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("requires a POSIX shell")
	}
	root := privateTestDirectory(t)
	workdir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	permissions := FeaturePermissions{
		Schema: contract.FeatureVersion,
		Roots: []FeatureRootPermission{
			{FeatureRoot: contract.FeatureRoot{ID: "work", Name: "Work", Terminal: true}, Path: workdir},
			{FeatureRoot: contract.FeatureRoot{ID: "files", Name: "Files", FilesRead: true}, Path: workdir},
		},
		TerminalProfile: &TerminalProfile{Executable: "/bin/sh"},
	}
	if err := SaveFeaturePermissions(root, permissions); err != nil {
		t.Fatal(err)
	}

	const script = `test "${#SYNTHETIC}" -eq 10 || exit 1
test -z "$AMBIENT" || exit 2
printf '%s' "$SYNTHETIC"
printf '%s' "$SYNTHETIC" >&2
(
    touch "$1-ready"
    attempt=0
    while [ "$attempt" -lt 200 ]; do
        attempt=$((attempt + 1))
        if [ -f "$1-release" ]; then
            touch "$1-survived"
            exit
        fi
        sleep 0.05
    done
) &
if [ "$1" = "complete" ]; then
    while [ ! -f "$1-ready" ]; do
        sleep 0.01
    done
else
    wait
fi`
	t.Setenv("AMBIENT", "ignored")
	for _, mode := range []string{"complete", "cancel", "timeout", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			bundle := contract.Bundle{TerminalArgv: []string{"/bin/sh", "-c", script, "command", mode}}
			submission := bindingTestSubmission(t, bundle)
			submission.Target.Generation = Hash("instance" + permissionFingerprint(permissions))
			submission.Root = "files"
			if _, err := bindingCommand(t.Context(), root, "", "instance", submission, bundle, 5); err == nil {
				t.Fatal("terminal used a file-only grant")
			}

			submission.Root = "work"
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)

			command, err := bindingCommand(ctx, root, "", "instance", submission, bundle, 5)
			if err != nil || command.Dir != workdir || command.Stdin != nil || command.Stdout != nil || command.Stderr != nil {
				t.Fatalf("invalid scoped command: %v", err)
			}
			done := make(chan error, 1)
			go func() {
				done <- runBindingCommand(command, true, map[string]string{"SYNTHETIC": "child-only"})
			}()

			ready := filepath.Join(workdir, mode+"-ready")
			deadline := time.Now().Add(3 * time.Second)
			for {
				if _, err := os.Stat(ready); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("terminal did not start")
				}
				time.Sleep(5 * time.Millisecond)
			}
			switch mode {
			case "timeout":
				timeout, stop := context.WithTimeout(ctx, 100*time.Millisecond)
				defer stop()
				<-timeout.Done()
				cancel(timeout.Err())
			case "cancel":
				cancel(context.Canceled)
			case "disconnect":
				cancel(workflowHeartbeatFailure(errors.New("disconnect")))
			}
			err = <-done
			if (err == nil) != (mode == "complete") || strings.Contains(strings.Join(command.Args, " "), "child-only") {
				t.Fatalf("unexpected process result: %v", err)
			}
			if err := os.WriteFile(filepath.Join(workdir, mode+"-release"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			time.Sleep(300 * time.Millisecond)
			if _, err := os.Stat(filepath.Join(workdir, mode+"-survived")); !os.IsNotExist(err) {
				t.Fatal("descendant outlived the handoff")
			}
			next := workerCommand(t.Context(), "/bin/sh", []string{"-c", "test -z \"$SYNTHETIC\""}, contract.Profile{Workdir: workdir})
			if err := next.Run(); err != nil {
				t.Fatal("later invocation inherited the binding")
			}
		})
	}
}
