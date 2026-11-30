package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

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
	broker, invitation, err := createFixture(scratch, server.URL, worker)
	if err != nil {
		t.Fatal(err)
	}
	invitation.TestCertificate = server.Certificate().Raw
	handler, err := qrPairing(scratch, invitation, previewResourceRoutes(broker, inventoryOnly(broker)))
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/", handler)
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
	request.Root = "other-workspace"
	if _, err := session.LoadView(ctx, request); err == nil {
		t.Fatal("broker admitted a file read outside the granted workspace")
	}

	git := targetFor("git")
	view, err = session.LoadView(ctx, network.MobileViewRequest{View: "git", Target: git.Target, Root: "preview"})
	if err != nil || len(view.Rows) == 0 || view.Branch != "main" {
		t.Fatalf("git view: %+v, %v", view, err)
	}

	for feature, expected := range map[string]string{"system": "Logical CPUs", "containers": "preview-web"} {
		target := targetFor(feature)
		result, err := session.LoadView(ctx, network.MobileViewRequest{View: feature, Target: target.Target})
		if err != nil {
			t.Fatal(err)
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
	if _, err := session.LaunchApp(ctx, staleTarget, apps[0].Profile); err == nil {
		t.Fatal("app launch accepted a stale worker generation")
	}

	run, err := session.LaunchApp(ctx, apps[0].Target, apps[0].Profile)
	if err != nil || run.ID == "" || run.Machine != previewWorkerName {
		t.Fatalf("app launch: %+v, %v", run, err)
	}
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
	if _, err := session.RunInstalledWorkflow(ctx, staleTarget, workflow.Profile); err == nil {
		t.Fatal("installed workflow accepted a stale worker generation")
	}
	run, err = session.RunInstalledWorkflow(ctx, workflow.Target, workflow.Profile)
	if err != nil || run.ID == "" || run.Machine != previewWorkerName {
		t.Fatalf("installed workflow submission: %+v, %v", run, err)
	}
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

	if err := session.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := session.ViewTargets(ctx, "files"); err == nil {
		t.Fatal("signed-out client retained remote access")
	}
}
