package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

func TestPreviewReportFitsBrokerResultLimit(t *testing.T) {
	const heading = "Preview report complete."
	path := filepath.Join(t.TempDir(), "welcome.txt")
	content := strings.Repeat("x", contract.MaxLog-len(heading)-2) + "é"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	log, truncated, err := readPreviewReport(path, heading)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated || len(log) != contract.MaxLog-1 || !utf8.ValidString(log) ||
		!strings.HasPrefix(log, heading+"\n") {
		t.Fatalf("bounded report has %d bytes, truncation %t and valid UTF-8 %t", len(log), truncated, utf8.ValidString(log))
	}
}

func TestPreviewResourcesUseTheScopedBroker(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("the remote Git view requires Git on the test worker")
	}

	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	scratch := filepath.Join(t.TempDir(), "state")
	if err := remote.PrivateDirectory(scratch); err != nil {
		t.Fatal(err)
	}
	worker, err := createPreviewResources(scratch)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.browser.close()

	ungrantedRoot := filepath.Join(scratch, "other-workspace")
	if err := os.Mkdir(ungrantedRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ungrantedRoot, "secret.txt"), []byte("off-grant preview fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	permissions, err := remote.LoadFeaturePermissions(worker.state)
	if err != nil {
		t.Fatal(err)
	}
	permissions.Roots = append(permissions.Roots, remote.FeatureRootPermission{
		FeatureRoot: contract.FeatureRoot{ID: "other-workspace", Name: "Other workspace", FilesRead: true},
		Path:        ungrantedRoot,
	})
	if err := remote.SaveFeaturePermissions(worker.state, permissions); err != nil {
		t.Fatal(err)
	}

	broker, invitation, err := createFixture(scratch, server.URL, worker)
	if err != nil {
		t.Fatal(err)
	}
	invitation.TestCertificate = server.Certificate().Raw
	handler, err := qrPairing(scratch, invitation, previewResourceRoutes(broker, inventoryOnly(broker)))
	if err != nil {
		t.Fatal(err)
	}
	var lastReadAdmission atomic.Int32
	var oldSession atomic.Pointer[string]
	var oldSessionChallenge atomic.Int32
	mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case remote.ScopedSignOutPath:
			token := request.Header.Get("Authorization")
			oldSession.Store(&token)
		case "/v1/machine-challenge":
			if token := oldSession.Load(); token != nil && *token == request.Header.Get("Authorization") {
				handler.ServeHTTP(previewStatusWriter{ResponseWriter: writer, status: &oldSessionChallenge}, request)
				return
			}
		case "/v1/features-read-submit":
			handler.ServeHTTP(previewStatusWriter{ResponseWriter: writer, status: &lastReadAdmission}, request)
			return
		}

		handler.ServeHTTP(writer, request)
	})
	if err := worker.start(ctx, server.URL, invitation.BrokerKey, server.Certificate()); err != nil {
		t.Fatal(err)
	}

	code, err := os.ReadFile(filepath.Join(scratch, pairingName))
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := network.Connect(ctx, code)
	if err != nil {
		t.Fatal(err)
	}

	targetFor := func(view string) network.MobileViewTarget {
		t.Helper()

		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			targets, err := session.ViewTargets(ctx, view)
			if err != nil {
				t.Fatal(err)
			}
			for _, candidate := range targets {
				if candidate.Target.Node == previewWorkerName {
					return candidate
				}
			}

			select {
			case <-ctx.Done():
				t.Fatalf("no eligible target for %s: %v", view, ctx.Err())
			case <-ticker.C:
			}
		}
	}

	files := targetFor("files")
	request := network.MobileViewRequest{View: "files", Target: files.Target, Root: "preview"}
	view, err := session.LoadView(ctx, request)
	if err != nil || len(view.Rows) != 1 || view.Rows[0].Path != "docs" {
		t.Fatalf("files view: %+v, %v", view, err)
	}
	request.View, request.Path = "file-content", "docs/welcome.txt"
	view, err = session.LoadView(ctx, request)
	if err != nil || !strings.Contains(view.Text, "isolated Dockpipe test worker") {
		t.Fatalf("file preview: %+v, %v", view, err)
	}
	request.Root, request.Path = "other-workspace", "secret.txt"
	if _, err := session.LoadView(ctx, request); err == nil || lastReadAdmission.Load() != http.StatusConflict {
		t.Fatalf("expected the broker to deny the worker-readable root, got HTTP %d and %v", lastReadAdmission.Load(), err)
	}

	git := targetFor("git")
	view, err = session.LoadView(ctx, network.MobileViewRequest{View: "git", Target: git.Target, Root: "preview"})
	if err != nil || len(view.Rows) == 0 || view.Branch != "main" {
		t.Fatalf("git view: %+v, %v", view, err)
	}

	monitoring := time.NewTicker(100 * time.Millisecond)
	defer monitoring.Stop()
	for feature, expected := range map[string]string{"system": "Logical CPUs", "containers": "preview-web"} {
		target := targetFor(feature)
		request := network.MobileViewRequest{View: feature, Target: target.Target}
		var result network.MobileView
		for {
			result, err = session.LoadView(ctx, request)
			if err == nil {
				break
			}
			if err.Error() != "the selected machine has no current monitoring snapshot" {
				t.Fatal(err)
			}

			select {
			case <-ctx.Done():
				t.Fatalf("no monitoring sample for %s: %v", feature, ctx.Err())
			case <-monitoring.C:
			}
		}
		found := false
		for _, row := range result.Rows {
			if row.Title == expected {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%s view is missing %q: %+v", feature, expected, result)
		}
	}

	apps, err := session.Apps(ctx)
	if err != nil || len(apps) != 1 || apps[0].Profile != previewAppProfile ||
		apps[0].Kind != contract.AppKindBackground || apps[0].Target.Node != previewWorkerName {
		t.Fatalf("apps view: %+v, %v", apps, err)
	}

	staleTarget := apps[0].Target
	staleTarget.Generation = strings.Repeat("a", 64)
	if stale, err := session.LaunchApp(ctx, staleTarget, apps[0].Profile); stale.ID != "" ||
		err == nil || err.Error() != "this app or machine changed. Refresh Apps and try again" {
		t.Fatalf("expected the stale app to be rejected before submission, got %+v and %v", stale, err)
	}

	run, err := session.LaunchApp(ctx, apps[0].Target, apps[0].Profile)
	if err != nil || run.ID == "" || run.Machine != previewWorkerName {
		t.Fatalf("app launch: %+v, %v", run, err)
	}
	recovered, err := session.RetryAppLaunch(ctx, apps[0].Target, apps[0].Profile, run.ID)
	if err != nil || recovered.ID != run.ID || recovered.Machine != run.Machine {
		t.Fatalf("app launch retry did not recover the original run: got %+v, %v, original %+v", recovered, err, run)
	}
	run = recovered

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for run.Status == "queued" || run.Status == "running" {
		select {
		case <-ctx.Done():
			t.Fatalf("app run did not finish: %v", ctx.Err())
		case <-ticker.C:
		}
		run, err = session.RunStatus(ctx, run.ID, previewWorkerName)
		if err != nil {
			t.Fatal(err)
		}
	}
	if run.Status != "success" || !strings.Contains(run.Log, "Preview report complete.") {
		t.Fatalf("app result: %+v", run)
	}

	runs, err := session.RecentWorkflowRuns(ctx)
	if err != nil || !slices.ContainsFunc(runs, func(activity network.WorkflowRun) bool {
		return activity.ID == run.ID && activity.Machine == run.Machine && activity.Status == run.Status
	}) {
		t.Fatalf("app activity: %+v, %v", runs, err)
	}

	workflows, err := session.InstalledWorkflows(ctx)
	workflowIndex := slices.IndexFunc(workflows, func(choice network.WorkflowChoice) bool {
		return choice.Profile == previewWorkflowProfile && choice.Target.Node == previewWorkerName
	})
	if err != nil || workflowIndex == -1 {
		t.Fatalf("installed workflows: %+v, %v", workflows, err)
	}
	workflow := workflows[workflowIndex]
	if stale, err := session.RunInstalledWorkflow(ctx, staleTarget, workflow.Profile); stale.ID != "" ||
		err == nil || err.Error() != "this workflow or machine changed. Refresh Workflows and try again" {
		t.Fatalf("expected the stale workflow to be rejected before submission, got %+v and %v", stale, err)
	}
	run, err = session.RunInstalledWorkflow(ctx, workflow.Target, workflow.Profile)
	if err != nil || run.ID == "" || run.Machine != previewWorkerName {
		t.Fatalf("installed workflow submission: %+v, %v", run, err)
	}
	recovered, err = session.RetryInstalledWorkflow(ctx, workflow.Target, workflow.Profile, run.ID)
	if err != nil || recovered.ID != run.ID || recovered.Machine != run.Machine {
		t.Fatalf("workflow retry did not recover the original run: %+v, %v", recovered, err)
	}
	run = recovered
	for run.Status == "queued" || run.Status == "running" {
		select {
		case <-ctx.Done():
			t.Fatalf("installed workflow did not finish: %v", ctx.Err())
		case <-ticker.C:
		}
		run, err = session.RunStatus(ctx, run.ID, previewWorkerName)
		if err != nil {
			t.Fatal(err)
		}
	}
	if run.Status != "success" || !strings.Contains(run.Log, "Preview workspace verified.") {
		t.Fatalf("installed workflow result: %+v", run)
	}

	retryID, err := remote.Secret()
	if err != nil {
		t.Fatal(err)
	}
	recovered, err = session.RetryInstalledWorkflow(ctx, workflow.Target, workflow.Profile, retryID)
	if err != nil || recovered.ID != retryID || recovered.Machine != workflow.Target.Node {
		t.Fatalf("missing run retry did not submit the exact original id: %+v, %v", recovered, err)
	}

	if err := session.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	probe, stop := context.WithTimeout(t.Context(), 3*time.Second)
	defer stop()
	if _, err := session.ViewTargets(probe, "files"); err == nil || oldSessionChallenge.Load() != http.StatusUnauthorized {
		t.Fatalf("expected broker challenge rejection for the signed-out session, got HTTP %d and %v", oldSessionChallenge.Load(), err)
	}
}

type previewStatusWriter struct {
	http.ResponseWriter
	status *atomic.Int32
}

func (writer previewStatusWriter) WriteHeader(status int) {
	writer.status.Store(int32(status))
	writer.ResponseWriter.WriteHeader(status)
}

func TestPreviewGitInitializationIgnoresRepositoryOverrides(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("the preview worker fixture requires Git")
	}

	root := t.TempDir()
	repositoryOverride := filepath.Join(root, "outside-git")
	objectsOverride := filepath.Join(root, "outside-objects")
	t.Setenv("GIT_DIR", repositoryOverride)
	t.Setenv("GIT_OBJECT_DIRECTORY", objectsOverride)

	scratch := filepath.Join(root, "preview")
	worker, err := createPreviewResources(scratch)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.browser.close()

	if info, err := os.Stat(filepath.Join(scratch, "workspace", ".git", "objects")); err != nil || !info.IsDir() {
		t.Fatalf("fixture Git object directory was not created: %v", err)
	}
	for _, outside := range []string{repositoryOverride, objectsOverride} {
		if _, err := os.Stat(outside); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Git used an inherited path outside the preview: %q, %v", outside, err)
		}
	}
}
