package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	"dockpipe/src/lib/infrastructure/telemetry"
)

const previewWorkerName = "preview-workstation"
const previewAppProfile = "preview-report"
const previewWorkflowProfile = "verify-workspace"

type previewResources struct {
	state    string
	identity remoteidentity.Identity
	token    string
	browser  *previewBrowser
}

func createPreviewResources(scratch string) (*previewResources, error) {
	state := filepath.Join(scratch, "worker")
	workspace := filepath.Join(scratch, "workspace")
	if err := remote.PrivateDirectory(state); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(workspace, "docs"), 0700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(workspace, "docs", "welcome.txt"),
		[]byte("This text was read from the isolated Dockpipe test worker.\n"), 0600); err != nil {
		return nil, err
	}

	// Initialize an empty repository confined to the disposable preview root.
	command := exec.Command("git", "init", "--quiet", "--initial-branch=main", "--template=")
	command.Dir = workspace
	command.Env = slices.DeleteFunc(command.Environ(), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return strings.HasPrefix(strings.ToUpper(name), "GIT_")
	})
	if err := command.Run(); err != nil {
		return nil, err
	}
	permissions := remote.FeaturePermissions{
		Schema: contract.FeatureVersion,
		Roots: []remote.FeatureRootPermission{{
			FeatureRoot: contract.FeatureRoot{ID: "preview", Name: "Preview workspace", FilesRead: true, GitRead: true},
			Path:        workspace,
		}},
	}
	if err := remote.SaveFeaturePermissions(state, permissions); err != nil {
		return nil, err
	}

	identity, err := remoteidentity.New()
	if err != nil {
		return nil, err
	}
	token, err := remote.Secret()
	if err != nil {
		return nil, err
	}

	browser, err := newPreviewBrowser()
	if err != nil {
		return nil, err
	}
	return &previewResources{state: state, identity: identity, token: token, browser: browser}, nil
}

func (worker *previewResources) start(ctx context.Context, origin, brokerKey string, cert *x509.Certificate) error {
	config := contract.WorkerConfig{
		Schema: contract.Version, Endpoint: origin, Node: previewWorkerName, Token: worker.token,
		Features: true, MachineKey: worker.identity.PublicKey, MachinePrivateKey: worker.identity.PrivateKey,
		BrokerKey: brokerKey,
		Profiles: map[string]contract.Profile{
			previewWorkflowProfile: {
				Workdir: filepath.Join(filepath.Dir(worker.state), "workspace"), Workflow: "verify",
				TimeoutSeconds: 5,
			},
			previewAppProfile: {
				Workdir: filepath.Join(filepath.Dir(worker.state), "workspace"), Workflow: "report",
				TimeoutSeconds: 5,
				App: &contract.AppPresentation{
					Title: "Preview report", Kind: contract.AppKindBackground,
				},
			},
		},
	}
	client, err := remote.NewWorkerClient(config)
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	client.HTTP.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}

	go func() {
		if err := remote.RunFeatureWorker(ctx, worker.state, config, client); err != nil && ctx.Err() == nil {
			_, _ = os.Stderr.WriteString("The isolated preview feature worker stopped: " + err.Error() + "\n")
		}
	}()
	go publishPreviewMonitoring(ctx, client)
	go worker.runPreviewProfiles(ctx, client)
	worker.browser.start(ctx, client, worker.identity.PublicKey)

	return nil
}

func (worker *previewResources) runPreviewProfiles(ctx context.Context, client *remote.Client) {
	workerSession, err := remote.Secret()
	if err != nil {
		return
	}
	timer := time.NewTicker(250 * time.Millisecond)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		call, cancel := context.WithTimeout(ctx, 2*time.Second)
		var job *contract.Job
		err := client.Call(call, "/v1/next", map[string]string{"session": workerSession}, &job)
		cancel()
		if err != nil || job == nil || job.Session != workerSession {
			continue
		}
		if job.Status != "running" {
			continue
		}

		var heading string
		switch job.Profile {
		case previewAppProfile:
			heading = "Preview report complete."
		case previewWorkflowProfile:
			heading = "Preview workspace verified."
		default:
			continue
		}
		update, stop := context.WithTimeout(ctx, 2*time.Second)
		result := contract.Result{Status: "cancelled", ExitCode: -1}
		if !job.CancelRequested {
			reportPath := filepath.Join(filepath.Dir(worker.state), "workspace", "docs", "welcome.txt")
			log, truncated, err := readPreviewReport(reportPath, heading)
			if err == nil {
				result = contract.Result{Status: "success", Log: log, LogTruncated: truncated}
			} else {
				result = contract.Result{Status: "failure", ExitCode: 1, Log: "Could not read the fixture report."}
			}
		}

		_ = client.Call(update, "/v1/result", map[string]any{
			"id": job.ID, "session": job.Session, "result": result,
		}, nil)
		stop()
	}
}

func readPreviewReport(path, heading string) (string, bool, error) {
	report, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer report.Close()

	prefix := heading + "\n"
	limit := contract.MaxLog - len(prefix)
	content, err := io.ReadAll(io.LimitReader(report, int64(limit)+1))
	if err != nil {
		return "", false, err
	}

	truncated := len(content) > limit
	if truncated {
		content = content[:limit]
	}

	return prefix + strings.ToValidUTF8(string(content), ""), truncated, nil
}

func publishPreviewMonitoring(ctx context.Context, client *remote.Client) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	defer client.HTTP.CloseIdleConnections()

	total, free := uint64(8<<30), uint64(5<<30)
	snapshot := remote.MachineSnapshot{
		Schema: remote.MonitoringSchema, Node: previewWorkerName, State: "live",
		Execution: &telemetry.Snapshot{
			Schema:  telemetry.Schema,
			System:  &telemetry.SystemResources{LogicalCPUs: 4, MemoryAvailable: &free, MemoryTotal: &total},
			Notices: []string{"Sample metrics from the isolated test worker."},
		},
		Docker: &telemetry.DockerSnapshot{
			Available:  true,
			Containers: []telemetry.DockerContainer{{Names: "preview-web", State: "running", Image: "preview/web"}},
			Notices:    []string{"Sample inventory from the isolated test worker."},
		},
	}
	for {
		snapshot.Execution.CapturedAt = time.Now().UTC()
		call, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = client.Call(call, "/v1/monitor-publish", snapshot, nil)
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func previewResourceRoutes(broker *remote.Broker, inventory http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/v1/network-worker", "/v1/network-catalog", "/v1/network-connect", contract.NetworkRelayPath:
			broker.ServeHTTP(writer, request)
		case "/v1/observe", "/v1/monitor-publish", "/v1/features-next", "/v1/features-pulse",
			"/v1/features-result", "/v1/features-catalog", "/v1/features-read-submit",
			"/v1/features-read-status", "/v1/features-cancel", "/v1/desktop-catalog",
			"/v1/submit", "/v1/next", "/v1/job", "/v1/job-log", "/v1/result", "/v1/cancel":
			request.Body = http.MaxBytesReader(writer, request.Body, contract.MaxBody)
			broker.ServeHTTP(writer, request)
		default:
			inventory.ServeHTTP(writer, request)
		}
	})
}
