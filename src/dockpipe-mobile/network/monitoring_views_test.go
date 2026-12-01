package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
	"dockpipe/src/lib/infrastructure/telemetry"
)

type monitoringTransport func(*http.Request) (*http.Response, error)

func (transport monitoringTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestMobileMonitoringViewsUsePinnedObservationAndBrokerState(t *testing.T) {
	target := contract.FeatureTarget{Node: "worker", Fingerprint: remote.Hash("worker key")}
	memoryTotal, memoryAvailable := uint64(8<<30), uint64(2<<30)
	for _, test := range []struct {
		name          string
		view          string
		snapshot      remote.MachineSnapshot
		wantRowTitle  string
		wantRowDetail string
		wantError     string
	}{
		{
			name: "system metrics", view: "system",
			snapshot: remote.MachineSnapshot{State: "live", Execution: &telemetry.Snapshot{
				Schema: telemetry.Schema, System: &telemetry.SystemResources{MemoryTotal: &memoryTotal, MemoryAvailable: &memoryAvailable},
			}},
			wantRowTitle: "Memory", wantRowDetail: "2.0 GiB available of 8.0 GiB",
		},
		{
			name: "published containers", view: "containers",
			snapshot: remote.MachineSnapshot{State: "live", Docker: &telemetry.DockerSnapshot{
				Available: true, Containers: []telemetry.DockerContainer{{Names: "builder", State: "running", Image: "test-image"}},
			}},
			wantRowTitle: "builder", wantRowDetail: "running\ntest-image",
		},
		{
			name: "stale data", view: "system", snapshot: remote.MachineSnapshot{State: "stale"},
			wantError: "snapshot is stale",
		},
		{
			name: "missing monitoring grant or publication", view: "containers", snapshot: remote.MachineSnapshot{State: "live"},
			wantError: "disabled or no longer granted",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.snapshot.Schema = remote.MonitoringSchema
			test.snapshot.Node = target.Node
			transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
				var input remote.MonitoringRequest
				if request.URL.Path != "/v1/observe" || json.NewDecoder(request.Body).Decode(&input) != nil ||
					input.Node != target.Node || input.Fingerprint != target.Fingerprint {
					t.Fatalf("unexpected monitoring request %s %+v", request.URL.Path, input)
				}
				data, err := json.Marshal(test.snapshot)
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
			})
			session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
			view, err := session.LoadView(context.Background(), MobileViewRequest{View: test.view, Target: target})
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) || len(view.Rows) > 0 {
					t.Fatalf("got view %+v and error %v, want failure containing %q", view, err, test.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if test.view == "system" {
				if view.System == nil || view.System.Resources == nil || view.System.Resources.MemoryAvailable == nil ||
					*view.System.Resources.MemoryAvailable != memoryAvailable || view.System.Resources.CPUTotal != nil {
					t.Fatalf("expected measured memory and absent CPU counters, got %+v", view.System)
				}
			}
			for _, row := range view.Rows {
				if row.Title == test.wantRowTitle && row.Detail == test.wantRowDetail {
					return
				}
			}
			t.Fatalf("missing %q row with detail %q in %+v", test.wantRowTitle, test.wantRowDetail, view)
		})
	}
}

func TestMobileContainersUsesReadOnlyFeatureForCatalogTarget(t *testing.T) {
	target := contract.FeatureTarget{
		Node: "worker", Fingerprint: remote.Hash("worker key"), Generation: remote.Hash("worker generation"),
	}
	transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
		var input contract.FeatureRequest
		if request.URL.Path != "/v1/features-read-submit" || json.NewDecoder(request.Body).Decode(&input) != nil ||
			input.Target != target || input.Action != "containers.snapshot" || input.Root != "" || string(input.Payload) != "{}" {
			t.Fatalf("unexpected container request %s %+v", request.URL.Path, input)
		}
		inventory := telemetry.DockerSnapshot{
			Available: true,
			Containers: []telemetry.DockerContainer{
				{Names: "server", Status: "Up 4 minutes", Image: "test-server"},
			},
		}
		payload, err := json.Marshal(inventory)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(contract.FeatureOperation{
			Request: input, Status: "success", Result: &contract.FeatureResult{Status: "success", Payload: payload},
		})
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
	view, err := session.LoadView(context.Background(), MobileViewRequest{View: "containers", Target: target})
	if err != nil || len(view.Rows) != 1 || view.Rows[0].Title != "server" || view.Rows[0].Detail != "Up 4 minutes\ntest-server" {
		t.Fatalf("unexpected container view %+v, error %v", view, err)
	}
}

func TestMobileContainersRetainsMonitoringTargetsWhenFeatureDiscoveryFails(t *testing.T) {
	fingerprint := remote.Hash("worker key")
	for _, available := range []bool{false, true} {
		var targets []contract.NodeStatus
		if available {
			targets = []contract.NodeStatus{{
				Node: "worker", Fingerprint: fingerprint, Status: "paired",
				Access: &contract.NodeAccess{MonitoringContainers: true},
			}}
		}
		transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
			switch request.URL.Path {
			case "/v1/nodes":
				data, err := json.Marshal(targets)
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
			case "/v1/features-catalog":
				return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
			default:
				t.Fatalf("unexpected discovery route: %s", request.URL.Path)
				return nil, nil
			}
		})
		session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
		list, notice, err := session.ViewTargetsWithNotice(t.Context(), "containers")
		if available {
			want := contract.FeatureTarget{Node: "worker", Fingerprint: fingerprint}
			if err != nil || len(list) != 1 || list[0].Target != want || notice == "" {
				t.Fatalf("monitoring-only discovery got %+v, notice %q, error %v", list, notice, err)
			}
		} else if err == nil || len(list) != 0 || notice != "" {
			t.Fatalf("discovery without a monitoring target got %+v, notice %q, error %v", list, notice, err)
		}
	}
}

func TestMobileContainersUsesCatalogWhenMonitoringDiscoveryFails(t *testing.T) {
	target := contract.FeatureTarget{Node: "worker", Fingerprint: remote.Hash("worker"), Generation: remote.Hash("generation")}
	for _, available := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
		transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
			switch request.URL.Path {
			case "/v1/nodes":
				deadline, bounded := request.Context().Deadline()
				parentDeadline, _ := ctx.Deadline()
				if !bounded || !deadline.Before(parentDeadline) {
					t.Fatal("monitoring discovery consumed the full parent budget")
				}
				return nil, context.DeadlineExceeded
			case "/v1/features-catalog":
				catalog := []contract.FeatureCatalog{{Schema: contract.FeatureVersion, Target: target, DockerRead: available}}
				data, err := json.Marshal(catalog)
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
			default:
				t.Fatalf("unexpected catalog route: %s", request.URL.Path)
				return nil, nil
			}
		})
		session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
		list, notice, err := session.ViewTargetsWithNotice(ctx, "containers")
		cancel()
		if available {
			if err != nil || len(list) != 1 || list[0].Target != target || notice == "" {
				t.Fatalf("catalog discovery was lost after monitoring failure: %+v, %q, %v", list, notice, err)
			}
		} else if err == nil || len(list) != 0 || notice != "" {
			t.Fatalf("discovery returned success without an authorized target: %+v, %q, %v", list, notice, err)
		}
	}
}

func TestMobileContainersOptionalCatalogDeadlinePreservesMonitoring(t *testing.T) {
	for _, cancelParent := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
		targets := []contract.NodeStatus{{
			Node: "worker", Fingerprint: remote.Hash("worker"), Status: "paired",
			Access: &contract.NodeAccess{MonitoringContainers: true},
		}}
		transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
			switch request.URL.Path {
			case "/v1/nodes":
				data, err := json.Marshal(targets)
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
			case "/v1/features-catalog":
				parentDeadline, _ := ctx.Deadline()
				deadline, bounded := request.Context().Deadline()
				if !bounded || !deadline.Before(parentDeadline) {
					t.Fatal("optional discovery inherited the entire parent deadline")
				}
				if cancelParent {
					cancel()
					return nil, request.Context().Err()
				}
				return nil, context.DeadlineExceeded
			default:
				t.Fatalf("unexpected discovery request: %s", request.URL.Path)
				return nil, nil
			}
		})
		session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
		list, notice, err := session.ViewTargetsWithNotice(ctx, "containers")
		cancel()
		if cancelParent {
			if !errors.Is(err, context.Canceled) || len(list) != 0 {
				t.Fatalf("cancelled parent returned degraded success: %+v, %v", list, err)
			}
		} else if err != nil || len(list) != 1 || notice == "" {
			t.Fatalf("optional discovery timeout discarded monitoring: %+v, %q, %v", list, notice, err)
		}
	}
}

func TestMobileContainerControlChallengeRejectionDoesNotSubmitOrCancel(t *testing.T) {
	identity, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}
	broker, err := remoteidentity.New()
	if err != nil {
		t.Fatal(err)
	}

	var paths []string
	transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
		paths = append(paths, request.URL.Path)
		return &http.Response{StatusCode: http.StatusUnauthorized, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	session := &Session{client: &remote.Client{
		Endpoint: "https://broker.example", Identity: &identity, BrokerKey: broker.PublicKey,
		HTTP: &http.Client{Transport: transport},
	}}
	_, err = session.LoadView(t.Context(), containerRestartIntent())
	if len(paths) != 1 || paths[0] != "/v1/machine-challenge" {
		t.Fatalf("challenged write used unexpected routes %v", paths)
	}
	if err == nil || !strings.Contains(err.Error(), "Sign in again") {
		t.Fatalf("challenge rejection returned error %v, want sign-in guidance", err)
	}
}

func TestMobileContainerControlRoutesUnknownWriteToRecovery(t *testing.T) {
	for _, test := range []struct {
		name       string
		reconciled bool
	}{
		{name: "unresolved"},
		{name: "reconciled", reconciled: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var input contract.FeatureRequest
			transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
				if request.URL.Path != "/v1/features-write-submit" || json.NewDecoder(request.Body).Decode(&input) != nil {
					t.Fatalf("unexpected container mutation request %s", request.URL.Path)
				}

				payload, err := json.Marshal(contract.FeatureOperation{
					Request: input, Status: "unknown", Reconciled: test.reconciled,
					Result: &contract.FeatureResult{Status: "unknown"},
				})
				if err != nil {
					t.Fatal(err)
				}

				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload))}, nil
			})
			session := &Session{client: &remote.Client{
				Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport},
			}}
			_, err := session.LoadView(t.Context(), containerRestartIntent())
			if err == nil {
				t.Fatal("unknown write reported success")
			}

			if test.reconciled {
				if !strings.Contains(err.Error(), "Refresh the machine") {
					t.Fatalf("expected read-back guidance, got %v", err)
				}
				return
			}

			message, metadata, found := strings.Cut(err.Error(), "Operation metadata: ")
			if !found || !strings.Contains(message, "dockpipe remote feature-reconcile") {
				t.Fatalf("expected operator recovery guidance, got %v", err)
			}
			var receipt contract.FeatureRequest
			if err := json.Unmarshal([]byte(metadata), &receipt); err != nil {
				t.Fatal(err)
			}
			if receipt.Reference() != input.Reference() || receipt.Action != input.Action ||
				!receipt.Deadline.Equal(input.Deadline) || receipt.Nonce != "" || receipt.Payload != nil {
				t.Fatalf("unexpected operation metadata %+v", receipt)
			}
		})
	}
}

func containerRestartIntent() MobileViewRequest {
	return MobileViewRequest{
		View: "container-control", Kind: "container", Action: "restart", Path: remote.Hash("container"),
		Target: contract.FeatureTarget{
			Node: "worker", Fingerprint: remote.Hash("worker"), Generation: remote.Hash("generation"),
		},
	}
}
