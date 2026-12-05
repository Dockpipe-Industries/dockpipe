//go:build linux

package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"dockpipe/src/lib/application/internal/workflowapi"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const pairedReportTail = "paired report final chunk"

func TestRESTPairedCLIJobs(t *testing.T) {
	const callerToken = "fixture-paired-cli-caller-000000000000"
	t.Setenv("DOCKPIPE_API_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_API_OPERATOR_TOKEN", "fixture-paired-cli-operator-00000000000")
	ctx, stop := context.WithTimeout(t.Context(), 28*time.Second)
	defer stop()

	workspace := t.TempDir()
	requestedPath := filepath.Join(workspace, "path with spaces; literal")
	if err := os.Mkdir(requestedPath, 0o700); err != nil {
		t.Fatal(err)
	}
	holdWorkflow := filepath.Join(workspace, "hold.yml")
	if err := os.WriteFile(holdWorkflow, []byte("name: cli-job\nsteps:\n  - kind: host\n    cmd: |\n      printf 'paired-cli-started\\n'\n      sleep 20\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reportWorkflow := filepath.Join(workspace, "report.yml")
	reportYAML := fmt.Sprintf(`name: report
steps:
  - kind: host
    cmd: |
      head -c %d /dev/zero > report.bin
      printf '%s' >> report.bin
      printf 'dockpipe report' > summary.txt
`, maxArtifactChunk, pairedReportTail)
	if err := os.WriteFile(reportWorkflow, []byte(reportYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := contract.Profile{Workdir: workspace, TimeoutSeconds: 30, CLIArguments: []string{"get", "workdir", "--workdir", requestedPath}}
	worker := contract.WorkerConfig{
		Delivery: &contract.DeliveryPermission{TimeoutSeconds: 30, CLIWorkdir: requestedPath},
		Profiles: map[string]contract.Profile{
			"workspace": profile,
			"private":   profile,
			"hold":      {Workdir: workspace, TimeoutSeconds: 30, CLIArguments: []string{"--workdir", workspace, "--workflow-file", holdWorkflow}},
			"report": {
				Workdir: workspace, TimeoutSeconds: 30, WorkflowFile: reportWorkflow,
				Artifacts: []string{"summary.txt", "report.bin"},
			},
		}}
	delivery := contract.Bundle{CLIArguments: []string{"get", "workdir"}}
	digest, err := delivery.Digest()
	if err != nil {
		t.Fatal(err)
	}
	grants := []contract.AccessGrant{{Feature: "workflows.run",
		Profiles: []string{"workspace", "hold", "report"}, Bundles: []string{digest},
	}}
	state := startPairedWorkerFixture(t, ctx, filepath.Join(t.TempDir(), "worker"), pairedCLIWorkerExecutable(t), worker, grants)
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	scopedStateJSON, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capabilities, []byte(`{"enable":["remote","desktop"],"scoped_remote_state":`+string(scopedStateJSON)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowAPITestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", capabilities)
	caller := api.NewClient(base, callerToken, nil)
	var catalogs []contract.FeatureCatalog
	for ctx.Err() == nil {
		var err error
		catalogs, err = caller.RemoteWorkflowCatalog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(catalogs) != 0 {
			break
		}
		waitForRESTFixture(t, ctx)
	}
	if len(catalogs) != 1 || !slices.Equal(catalogs[0].WorkflowProfiles, []string{"hold", "report", "workspace"}) {
		t.Fatalf("catalog did not project the granted profiles: %+v", catalogs)
	}
	target := catalogs[0].Target
	targets, err := caller.RemoteTargetCatalog(ctx)
	if err != nil || len(targets) != 1 || targets[0].Target != target {
		t.Fatalf("REST SDK target catalog did not match the scoped workflow catalog: %+v, %v", targets, err)
	}
	desktop, err := caller.DesktopCatalog(ctx)
	if err != nil || len(desktop) != 0 {
		t.Fatalf("ungranted desktop providers were visible: %+v, %v", desktop, err)
	}
	request := contract.Submission{ID: "private-job", Node: target.Node, Target: target, Profile: "private"}
	_, err = caller.StartRemoteWorkflow(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	first := api.NewClient(base, callerToken, nil)
	request.ID, request.Profile = "paired-cli-argv", "workspace"
	request.ProfileArgvSHA256 = contract.InstalledCLIArgumentsDigest(profile.CLIArguments)
	started := callWorkflowCapability[contract.Job](t, ctx, first, "dockpipe.remote.workflow.start", request)
	if started.Submission != request || started.RequestedBy == "" {
		t.Fatalf("unexpected broker admission: %+v", started)
	}
	second := api.NewClient(base, callerToken, nil)
	retry, err := caller.StartRemoteWorkflow(ctx, request)
	if err != nil || retry.Submission != request || !retry.CreatedAt.Equal(started.CreatedAt) {
		t.Fatalf("retry did not preserve the exact job: %+v, %v", retry, err)
	}
	ref := api.RemoteJobReference{ID: request.ID}
	for {
		job := callWorkflowCapability[contract.Job](t, ctx, second, "dockpipe.remote.workflow.status", ref)
		if job.Resolved() {
			if job.Status != "success" || job.Result == nil || !strings.Contains(job.Result.Log, requestedPath+"\n") {
				t.Fatalf("paired CLI did not preserve the exact path argument: %+v", job.Result)
			}
			break
		}
		waitForRESTFixture(t, ctx)
	}
	jobs, err := caller.RemoteWorkflowJobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].ID != request.ID || jobs[0].Result != nil {
		t.Fatalf("unexpected scoped broker jobs: %+v, %v", jobs, err)
	}

	// A transport failure after the real broker records the job can be
	// reconciled with the original ID without sending another submission.
	lostReply := request
	lostReply.ID = "paired-cli-lost-reply"
	verifyRESTPairedCLILostReply(t, ctx, state, caller, lostReply)
	verifyRESTReviewedPairedProfile(t, ctx, base, caller, second, target, requestedPath)
	verifyRESTReviewedPairedDelivery(t, ctx, base, caller, second, target, digest, requestedPath)

	request.ID, request.Profile = "paired-cli-report", "report"
	request.ProfileArgvSHA256 = ""
	verifyRESTPairedWorkflowArtifacts(t, ctx, second, caller, workspace, request)

	request.ID, request.Profile = "paired-cli-cancel", "hold"
	request.ProfileArgvSHA256 = contract.InstalledCLIArgumentsDigest(worker.Profiles["hold"].CLIArguments)
	if _, err := caller.StartRemoteWorkflow(ctx, request); err != nil {
		t.Fatal(err)
	}
	ref.ID = request.ID
	for {
		preview := callWorkflowCapability[contract.LiveLogView](t, ctx, second, "dockpipe.remote.workflow.log", ref)
		if preview.Status == "running" && bytes.Contains(preview.Log.Data, []byte("paired-cli-started\n")) {
			break
		}
		if preview.Status == "failure" {
			job, err := caller.RemoteWorkflowStatus(ctx, ref)
			t.Fatalf("paired CLI job failed before publishing live output: %+v, %v", job.Result, err)
		}
		waitForRESTFixture(t, ctx)
	}
	if job, err := caller.CancelRemoteWorkflow(ctx, ref); err != nil || !job.CancelRequested {
		t.Fatalf("paired CLI cancellation was not accepted: %+v, %v", job, err)
	}
	for {
		job, err := caller.RemoteWorkflowStatus(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		if job.Resolved() {
			if job.Status != "cancelled" {
				t.Fatalf("unexpected terminal job status: %+v", job)
			}
			break
		}
		waitForRESTFixture(t, ctx)
	}
}

func verifyRESTPairedWorkflowArtifacts(t *testing.T, ctx context.Context, session *api.Client, caller *api.Client, workspace string, request contract.Submission) {
	t.Helper()
	if _, err := caller.StartRemoteWorkflow(ctx, request); err != nil {
		t.Fatal(err)
	}
	ref := api.RemoteJobReference{ID: request.ID}
	for {
		job, err := caller.RemoteWorkflowStatus(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		if job.Resolved() {
			if job.Status != "success" || job.Result == nil || len(job.Result.Artifacts) != 0 {
				t.Fatalf("paired report status did not return the bounded result: status=%s", job.Status)
			}
			break
		}
		waitForRESTFixture(t, ctx)
	}
	if err := os.WriteFile(filepath.Join(workspace, "report.bin"), []byte("replaced after the run"), 0o600); err != nil {
		t.Fatal(err)
	}
	artifacts := callWorkflowCapability[[]api.RemoteArtifact](t, ctx, session, "dockpipe.remote.workflow.artifacts.list", ref)
	sdkArtifacts, err := caller.RemoteWorkflowArtifacts(ctx, ref)
	if err != nil || !slices.Equal(artifacts, sdkArtifacts) || len(artifacts) != 2 ||
		artifacts[0].Path != "report.bin" || artifacts[0].Size != maxArtifactChunk+len(pairedReportTail) || artifacts[1].Path != "summary.txt" {
		t.Fatalf("unexpected artifact manifest: %+v, %+v, %v", artifacts, sdkArtifacts, err)
	}
	read := api.RemoteArtifactRequest{ID: request.ID, Path: artifacts[0].Path}
	first, err := caller.ReadRemoteWorkflowArtifact(ctx, read)
	if err != nil || first.Offset != 0 || first.NextOffset != maxArtifactChunk || first.Done || len(first.Data) != maxArtifactChunk {
		t.Fatalf("read first artifact chunk: offset=%d next=%d done=%t bytes=%d error=%v", first.Offset, first.NextOffset, first.Done, len(first.Data), err)
	}
	read.Offset = first.NextOffset
	last := callWorkflowCapability[api.RemoteArtifactChunk](t, ctx, session, "dockpipe.remote.workflow.artifacts.read", read)
	if last.Offset != read.Offset || last.NextOffset != artifacts[0].Size || !last.Done {
		t.Fatalf("read final artifact chunk: offset=%d next=%d done=%t", last.Offset, last.NextOffset, last.Done)
	}
	data := append(first.Data, last.Data...)
	expected := append(make([]byte, maxArtifactChunk), pairedReportTail...)
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != artifacts[0].SHA256 || !bytes.Equal(data, expected) {
		t.Fatal("artifact bytes did not match the retained broker result")
	}
	read.Offset = last.NextOffset + 1
	_, err = caller.ReadRemoteWorkflowArtifact(ctx, read)
	requireWorkflowHTTPStatus(t, err, http.StatusRequestedRangeNotSatisfiable)
	read.Path, read.Offset = "../report.bin", 0
	_, err = caller.ReadRemoteWorkflowArtifact(ctx, read)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	read.Path = "missing.bin"
	_, err = caller.ReadRemoteWorkflowArtifact(ctx, read)
	requireWorkflowHTTPStatus(t, err, http.StatusNotFound)
}

func waitForRESTFixture(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-time.After(80 * time.Millisecond):
	}
}

func verifyRESTReviewedPairedProfile(t *testing.T, ctx context.Context, base string, caller *api.Client,
	session *api.Client, target contract.FeatureTarget, wantedOutput string) {
	t.Helper()

	input := api.PairedProfileRequest{
		Target: target, Profile: "workspace", Arguments: []string{"get", "workdir", "--workdir", wantedOutput},
	}
	validation := callWorkflowCapability[api.Validation](t, ctx, session, "dockpipe.remote.workflow.prepare", input)
	if validation.RevisionID == "" || validation.Digest != validation.RevisionID {
		t.Fatalf("paired profile did not produce an immutable review: %+v", validation)
	}
	rest, err := caller.PreparePairedProfile(ctx, input)
	if err != nil || rest.RevisionID != validation.RevisionID {
		t.Fatalf("typed and raw REST reviewed different paired profiles: %+v, %v", rest, err)
	}
	denied := input
	denied.Profile = "private"
	_, err = caller.PreparePairedProfile(ctx, denied)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)

	request := api.StartRequest{RevisionID: validation.RevisionID, Target: "paired", IdempotencyKey: "reviewed-profile"}
	_, err = caller.Start(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	operator := api.NewClient(base, "fixture-paired-cli-operator-00000000000", nil)
	revision, err := operator.Revision(ctx, validation.RevisionID)
	if err != nil || revision.PairedProfile == nil || !reflect.DeepEqual(revision.PairedProfile.PairedProfileRequest, input) ||
		len(revision.PairedProfile.BrokerFingerprint) != 64 ||
		revision.PairedProfile.ProfileArgvSHA256 != contract.InstalledCLIArgumentsDigest(input.Arguments) {
		t.Fatalf("operator could not inspect the paired identity: %+v, %v", revision, err)
	}
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: revision.ID, Digest: revision.Digest})
	if err != nil {
		t.Fatal(err)
	}
	request.ApprovalID = approval.ID
	request.Target = "local"
	_, err = caller.Start(ctx, request)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	request.Target = "paired"
	run, runErr := session.Start(ctx, request)
	if runErr != nil {
		t.Fatal(runErr)
	}
	retry, err := caller.Start(ctx, request)
	if err != nil || retry.ID != run.ID {
		t.Fatalf("retry did not preserve the reviewed run ID: %+v, %v", retry, err)
	}
	final := waitRESTRun(t, ctx, caller, run.ID)
	if final.Status != "succeeded" || !strings.Contains(final.Output, wantedOutput+"\n") {
		t.Fatalf("reviewed paired profile did not preserve its installed CLI output: %+v", final)
	}
	broker, err := caller.MonitorRunSummary(ctx, run.ID)
	if err != nil || broker.ID != run.ID || broker.Target != target || broker.Profile != input.Profile || broker.RequestedBy == "" ||
		broker.ProfileArgvSHA256 != revision.PairedProfile.ProfileArgvSHA256 {
		t.Fatalf("reviewed profile did not use the signed broker monitor: %+v, %v", broker, err)
	}

	// The selector still names the installed profile. A changed argv
	// assertion must fail on the worker without executing that profile.
	input.Arguments = slices.Clone(input.Arguments)
	input.Arguments[3] += "-not-installed"
	mismatch, err := caller.PreparePairedProfile(ctx, input)
	if err != nil || mismatch.RevisionID == validation.RevisionID {
		t.Fatalf("different argv did not create a distinct revision: %+v, %v", mismatch, err)
	}
	approvedMismatch, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: mismatch.RevisionID, Digest: mismatch.Digest})
	if err != nil {
		t.Fatal(err)
	}
	request.RevisionID, request.ApprovalID, request.IdempotencyKey = mismatch.RevisionID, approvedMismatch.ID, "mismatched-argv"
	rejected, err := caller.Start(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	rejected = waitRESTRun(t, ctx, caller, rejected.ID)
	if rejected.Status != "failed" || rejected.ExitCode == nil || *rejected.ExitCode != -1 ||
		!strings.Contains(rejected.Output, "installed CLI argv does not match the reviewed arguments") {
		t.Fatalf("the worker did not fail the mismatch before CLI execution: %+v", rejected)
	}
}

func verifyRESTReviewedPairedDelivery(t *testing.T, ctx context.Context, base string, caller *api.Client,
	session *api.Client, target contract.FeatureTarget, digest, workdir string) {
	t.Helper()

	request := api.PairedCLIRequest{Target: target, Arguments: []string{"get", "workdir"}}
	prepared := callWorkflowCapability[api.Validation](t, ctx, session, "dockpipe.remote.cli.prepare", request)
	rest, err := caller.PreparePairedCLI(ctx, request)
	if err != nil || rest.RevisionID == "" || rest.RevisionID != prepared.RevisionID {
		t.Fatalf("raw and typed REST prepared different CLI deliveries: %+v, %v", rest, err)
	}
	operator := api.NewClient(base, "fixture-paired-cli-operator-00000000000", nil)
	revision, err := operator.Revision(ctx, prepared.RevisionID)
	if err != nil || revision.PairedProfile == nil || revision.PairedProfile.Profile != "" ||
		revision.PairedProfile.BundleDigest != digest || !slices.Equal(revision.PairedProfile.Arguments, request.Arguments) {
		t.Fatalf("operator review lost CLI argv or signed grant digest: %+v, %v", revision, err)
	}
	start := api.StartRequest{RevisionID: prepared.RevisionID, Target: "paired", IdempotencyKey: "cli-delivery"}
	_, err = caller.Start(ctx, start)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	approval, err := operator.Approve(ctx, api.ApprovalRequest{RevisionID: revision.ID, Digest: revision.Digest})
	if err != nil {
		t.Fatal(err)
	}
	start.ApprovalID = approval.ID
	run, runErr := session.Start(ctx, start)
	if runErr != nil {
		t.Fatal(runErr)
	}
	final := waitRESTRun(t, ctx, caller, run.ID)
	if final.Status != "succeeded" || !strings.Contains(final.Output, workdir+"\n") {
		t.Fatalf("paired worker did not run the newly supplied argv in its configured workdir: %+v", final)
	}
	job, err := caller.MonitorRunSummary(ctx, run.ID)
	if err != nil || job.ID != run.ID || job.Target != target || job.Profile != "" || job.BundleHash != digest {
		t.Fatalf("paired CLI delivery escaped the signed monitor: %+v, %v", job, err)
	}

	request.Arguments = []string{"--version"}
	ungranted, err := caller.PreparePairedCLI(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	approval, err = operator.Approve(ctx, api.ApprovalRequest{RevisionID: ungranted.RevisionID, Digest: ungranted.Digest})
	if err != nil {
		t.Fatal(err)
	}
	start.RevisionID, start.ApprovalID, start.IdempotencyKey = ungranted.RevisionID, approval.ID, "ungranted-cli-delivery"
	run, err = caller.Start(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	final = waitRESTRun(t, ctx, caller, run.ID)
	if final.Status != "failed" || !strings.Contains(final.FailureReason, "broker denied") {
		t.Fatalf("per-run approval bypassed the broker's exact digest grant: %+v", final)
	}
}

type pairedCLILostReplyTransport struct {
	upstream    http.RoundTripper
	submissions int
	lookups     int
}

func (transport *pairedCLILostReplyTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := transport.upstream.RoundTrip(request)
	if request.URL.Path == "/v1/job" {
		transport.lookups++
	}
	if request.URL.Path != "/v1/submit" {
		return response, err
	}

	transport.submissions++
	if err != nil || response.StatusCode != http.StatusOK {
		return response, err
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()

	return nil, io.ErrUnexpectedEOF
}

func verifyRESTPairedCLILostReply(t *testing.T, ctx context.Context, state string, sdk *api.Client, request contract.Submission) {
	t.Helper()

	client, err := remotecmd.OpenScopedClient(state)
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()
	upstream := client.HTTP.Transport
	if upstream == nil {
		upstream = http.DefaultTransport
	}
	transport := &pairedCLILostReplyTransport{upstream: upstream}
	client.HTTP.Transport = transport

	started, err := startRemoteInstalledWorkflow(client, ctx, request)
	if err != nil || started.Submission != request || transport.submissions != 1 || transport.lookups != 1 {
		t.Fatalf("lost paired CLI reply was not reconciled exactly once: %+v, %v", started, err)
	}
	observed, err := sdk.RemoteWorkflowStatus(ctx, api.RemoteJobReference{ID: request.ID})
	if err != nil || observed.Submission != request || !observed.CreatedAt.Equal(started.CreatedAt) {
		t.Fatalf("REST SDK could not read the recovered job: %+v, %v", observed, err)
	}

	conflict := request
	conflict.Profile = "hold"
	_, err = startRemoteInstalledWorkflow(client, ctx, conflict)
	var rejection *remote.HTTPError
	if !errors.As(err, &rejection) || rejection.StatusCode != http.StatusConflict ||
		transport.submissions != 2 || transport.lookups != 2 {
		t.Fatalf("recovery did not preserve the signed rejection of different work: %v", err)
	}
}

func pairedCLIWorkerExecutable(t *testing.T) string {
	t.Helper()
	testExecutable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "dockpipe-test-cli")
	quoted := "'" + strings.ReplaceAll(testExecutable, "'", "'\\''") + "'"
	entry := "#!/bin/sh\nexec " + quoted + " -test.run '^TestRESTPairedCLIWorkerProcess$' -- dockpipe-paired-cli-fixture \"$@\"\n"
	if err := os.WriteFile(path, []byte(entry), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRESTPairedCLIWorkerProcess(t *testing.T) {
	index := slices.Index(os.Args, "--")
	if index < 0 || index+1 >= len(os.Args) || os.Args[index+1] != "dockpipe-paired-cli-fixture" {
		return
	}
	if err := Run(os.Args[index+2:], nil); err != nil {
		t.Fatal(err)
	}
}

func TestRESTBrokerLogUsesCompleteUTF8(t *testing.T) {
	for _, prefixBytes := range []int{workflowapi.MaxOutputBytes - 1, workflowapi.MaxOutputBytes} {
		prefix := strings.Repeat("x", prefixBytes)
		log, truncated := boundedRunResultLog(prefix+"é", false)
		if log != prefix || !truncated {
			t.Fatalf("bounded log has %d bytes, expected %d complete bytes and a truncation flag", len(log), prefixBytes)
		}
	}
}
