package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

func TestMobileWorkflowCancellationDoesNotLoadLogs(t *testing.T) {
	var paths []string
	transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
		paths = append(paths, request.URL.Path)
		job := contract.Job{
			Submission: contract.Submission{ID: "run", Node: "worker"},
			Status:     "running",
		}
		switch request.URL.Path {
		case "/v1/job":
		case "/v1/cancel":
			job.CancelRequested = true
		default:
			t.Fatalf("unexpected workflow request: %s", request.URL.Path)
		}

		payload, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload))}, nil
	})
	session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
	view, err := session.CancelWorkflowRun(context.Background(), "run", "worker")
	if err != nil || !view.CancelRequested || strings.Join(paths, ",") != "/v1/job,/v1/cancel" {
		t.Fatalf("cancel returned %+v, %v, calls %v", view, err, paths)
	}
}

func TestMobileMutationAttemptsCancellationAfterLostSubmitReply(t *testing.T) {
	for _, test := range []struct {
		name            string
		callerCancelled bool
		outcome         string
	}{
		{name: "unverified rejection", outcome: "legacy"},
		{name: "caller cancelled and unverified rejection", callerCancelled: true, outcome: "legacy"},
		{name: "cancelled before dispatch", outcome: "fenced"},
		{name: "already running", outcome: "running"},
		{name: "mismatched receipt", outcome: "mismatched"},
	} {
		t.Run(test.name, func(t *testing.T) {
			testMobileMutationCancellationAfterLostSubmit(t, test.callerCancelled, test.outcome)
		})
	}
}

func testMobileMutationCancellationAfterLostSubmit(t *testing.T, callerCancelled bool, outcome string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	target := contract.FeatureTarget{
		Node: "worker", Fingerprint: remote.Hash("worker key"), Generation: remote.Hash("worker generation"),
	}
	var submitted contract.FeatureRequest
	var cancelled bool
	transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/v1/features-write-submit":
			if submitted.Action != "" || json.NewDecoder(request.Body).Decode(&submitted) != nil {
				t.Fatal("invalid or duplicate submit")
			}
			if callerCancelled {
				cancel()
				return nil, request.Context().Err()
			}
			return nil, errors.New("fixture lost the submit reply")
		case "/v1/features-cancel":
			if err := request.Context().Err(); err != nil {
				t.Fatalf("cleanup did not outlive the caller: %v", err)
			}
			if cancelled {
				t.Fatal("an unauthenticated cancellation response triggered a fallback")
			}
			var original contract.FeatureRequest
			if json.NewDecoder(request.Body).Decode(&original) != nil || original.Validate() != nil || original.ID != submitted.ID {
				t.Fatal("cancellation did not send the validated original request")
			}
			cancelled = true
			if outcome == "legacy" {
				return &http.Response{StatusCode: http.StatusConflict, Body: io.NopCloser(strings.NewReader("{}"))}, nil
			}

			original.Payload, original.Nonce = nil, ""
			operation := contract.FeatureOperation{
				Request: original, Status: "cancelled", CancelRequested: true, ReceiptOnly: true,
				CancelledBeforeDispatch: true, Result: &contract.FeatureResult{Status: "cancelled"},
			}
			if outcome == "running" {
				operation.Status, operation.CancelledBeforeDispatch, operation.Result = "running", false, nil
			}
			if outcome == "mismatched" {
				operation.Request.Root = "wrong-root"
			}
			wire, err := json.Marshal(operation)
			if err != nil {
				t.Fatal(err)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(wire))}, nil
		default:
			t.Fatalf("unexpected operation request: %s", request.URL.Path)
			return nil, errors.New("unexpected request")
		}
	})
	session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
	var response json.RawMessage
	payload := map[string]string{"container": strings.Repeat("a", 64)}
	err := session.executeFeature(ctx, target, "", "containers.restart", payload, &response)

	want := "could not confirm"
	if outcome == "fenced" {
		want = "cancelled the operation before it could run"
	}
	if !cancelled || err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("lost submit acknowledgement returned %v, cancellation attempted %t", err, cancelled)
	}
}

func TestMobileAppSubmitKeepsRecoveryIDOnlyForAmbiguousDelivery(t *testing.T) {
	ctx := t.Context()
	session, _, catalog := mobileDesktopFixture(t, ctx, false)
	id := remote.Hash("requested launch")
	run, err := session.submitProfileWithID(ctx, catalog.Target, "ungranted", id)
	if err == nil || run.ID != "" || !strings.Contains(err.Error(), "denied access") {
		t.Fatalf("confirmed signed denial started recovery: %+v, %v", run, err)
	}

	transport := session.client.HTTP.Transport
	session.client.HTTP.Transport = monitoringTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path != "/v1/submit" {
			return transport.RoundTrip(request)
		}
		return nil, io.ErrUnexpectedEOF
	})
	run, err = session.submitProfileWithID(ctx, catalog.Target, "unknown", id)
	if err == nil || run.ID != id || run.Machine != catalog.Target.Node {
		t.Fatalf("unknown submit outcome lost original recovery identity: %+v, %v", run, err)
	}
}

func TestMobileFeatureWriteUsesSignedDenialWithoutCancellation(t *testing.T) {
	ctx := t.Context()
	session, _, catalog := mobileDesktopFixture(t, ctx, false)
	transport := session.client.HTTP.Transport
	var cancelCalls int
	session.client.HTTP.Transport = monitoringTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/v1/features-cancel" {
			cancelCalls++
		}
		return transport.RoundTrip(request)
	})
	var result json.RawMessage
	payload := map[string]string{"container": strings.Repeat("a", 64)}
	err := session.executeFeature(ctx, catalog.Target, "", "containers.restart", payload, &result)
	if err == nil || !strings.Contains(err.Error(), "denied access") || cancelCalls != 0 {
		t.Fatalf("signed feature denial was treated as an ambiguous write: %v, cancellation attempts %d", err, cancelCalls)
	}
}

func TestMobileProfileRetriesReadOriginalRunBeforeCatalog(t *testing.T) {
	target := contract.FeatureTarget{Node: "worker", Fingerprint: remote.Hash("worker"), Generation: remote.Hash("old generation")}
	id := remote.Hash("run")
	for _, mismatch := range []bool{false, true} {
		transport := monitoringTransport(func(request *http.Request) (*http.Response, error) {
			var query map[string]string
			if request.URL.Path != "/v1/job" || json.NewDecoder(request.Body).Decode(&query) != nil || query["id"] != id {
				t.Fatalf("retry consulted current catalog or submitted new work: %s", request.URL.Path)
			}
			job := contract.Job{
				Submission: contract.Submission{ID: id, Node: target.Node, Profile: "reviewed", Target: target}, Status: "running",
			}
			if mismatch {
				job.Target.Generation = remote.Hash("different generation")
			}
			data, err := json.Marshal(job)
			if err != nil {
				t.Fatal(err)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
		})
		session := &Session{client: &remote.Client{Endpoint: "https://broker.example", HTTP: &http.Client{Transport: transport}}}
		for _, retry := range []func(context.Context, contract.FeatureTarget, string, string) (RunDetails, error){
			session.RetryAppLaunch, session.RetryInstalledWorkflow,
		} {
			run, err := retry(t.Context(), target, "reviewed", id)
			if mismatch {
				if err == nil || run.Status != "" {
					t.Fatalf("retry accepted a result for a different generation: %+v, %v", run, err)
				}
			} else if err != nil || run.ID != id || run.Machine != target.Node || run.Status != "running" {
				t.Fatalf("original workflow identity did not reconcile: %+v, %v", run, err)
			}
		}
	}
}

const appRetryFixtureProfile = "reviewed-app"

func appRetryFixture(t *testing.T) (*Session, *remote.Client, contract.FeatureTarget) {
	t.Helper()
	brokerKey, phoneKey, sourceKey, workerKey := testIdentity(t), testIdentity(t), testIdentity(t), testIdentity(t)
	enrollment, workerToken := testSecret(t), testSecret(t)
	source := contract.ConnectionMember{Node: "phone", Fingerprint: remoteidentity.Fingerprint(sourceKey.PublicKey)}
	destination := contract.ConnectionMember{Node: "worker", Fingerprint: remoteidentity.Fingerprint(workerKey.PublicKey)}
	state := remote.BrokerState{
		Schema: contract.Version, Identity: &brokerKey, AdminHash: remote.Hash(testSecret(t)), Jobs: map[string]contract.Job{},
		Nodes: map[string]remote.Enrollment{
			source.Node:      {MachineKey: sourceKey.PublicKey, TokenHash: remote.Hash(testSecret(t))},
			destination.Node: {MachineKey: workerKey.PublicKey, TokenHash: remote.Hash(workerToken)},
		},
		AccessPolicy: &contract.AccessPolicy{Name: "app-retry", Rules: []contract.AccessRule{{
			Source: source, Destination: destination, ClientKey: phoneKey.PublicKey, ClientTokenHash: remote.Hash(enrollment),
			Grants: []contract.AccessGrant{{Feature: "workflows.run", Profiles: []string{appRetryFixtureProfile}}},
		}}},
	}
	root := filepath.Join(t.TempDir(), "broker")
	if err := remote.PrivateDirectory(root); err != nil {
		t.Fatal(err)
	}
	if err := remote.WritePrivate(filepath.Join(root, "broker.json"), state); err != nil {
		t.Fatal(err)
	}
	broker, err := remote.NewBroker(root)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(broker)
	t.Cleanup(server.Close)

	newClient := func(identity remoteidentity.Identity, token string) *remote.Client {
		t.Helper()
		client, err := remote.NewWorkerClient(contract.WorkerConfig{
			Endpoint: server.URL, Token: token, BrokerKey: brokerKey.PublicKey,
			MachineKey: identity.PublicKey, MachinePrivateKey: identity.PrivateKey,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.HTTP.CloseIdleConnections)
		return client
	}
	phone := newClient(phoneKey, enrollment)
	var admitted remote.ScopedSession
	if err := phone.Call(t.Context(), remote.ScopedSignInPath, struct{}{}, &admitted); err != nil || admitted.Token == "" {
		t.Fatalf("could not sign in the app retry fixture: %v", err)
	}
	phone.Token = admitted.Token
	worker := newClient(workerKey, workerToken)
	first := contract.FeatureTarget{Node: destination.Node, Fingerprint: destination.Fingerprint, Generation: remote.Hash("old worker generation")}

	return &Session{client: phone}, worker, first
}

func publishAppRetryGeneration(t *testing.T, worker *remote.Client, target contract.FeatureTarget) {
	t.Helper()
	catalog := contract.FeatureCatalog{
		Schema: contract.FeatureVersion, Target: target, WorkflowProfiles: []string{appRetryFixtureProfile},
		Apps: []contract.RemoteApp{{Profile: appRetryFixtureProfile,
			AppPresentation: contract.AppPresentation{Title: "Reviewed App", Kind: contract.AppKindBackground}}},
	}
	if err := worker.Call(t.Context(), "/v1/features-next", catalog, nil); err != nil {
		t.Fatal(err)
	}
}

func TestMobileAppRetryCurrentGenerationKeepsOriginalWinner(t *testing.T) {
	session, worker, original := appRetryFixture(t)
	current := original
	current.Generation = remote.Hash("new worker generation")
	publishAppRetryGeneration(t, worker, original)

	id := testSecret(t)
	run, err := session.submitProfileWithID(t.Context(), original, appRetryFixtureProfile, id)
	if err != nil || run.ID != id || run.Target != original {
		t.Fatalf("original app did not acquire the run ID: %+v, %v", run, err)
	}
	publishAppRetryGeneration(t, worker, current)

	run, err = session.RetryAppLaunchOnCurrentGeneration(t.Context(), original, current, appRetryFixtureProfile, id)
	if err != nil || run.ID != id || run.Target != original || run.Profile != appRetryFixtureProfile {
		t.Fatalf("explicit retry did not recover the original winner: %+v, %v", run, err)
	}
	if _, err := session.submitProfileWithID(t.Context(), current, appRetryFixtureProfile, id); err == nil {
		t.Fatal("the broker admitted a new generation under an occupied run ID")
	}
}

func TestMobileAppRetryCurrentGenerationKeepsIDAfterLostReply(t *testing.T) {
	session, worker, original := appRetryFixture(t)
	current := original
	current.Generation = remote.Hash("new worker generation")
	publishAppRetryGeneration(t, worker, current)
	id := testSecret(t)

	transport := session.client.HTTP.Transport
	submitLost := false
	session.client.HTTP.Transport = monitoringTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/v1/job" && submitLost {
			return nil, io.ErrUnexpectedEOF
		}
		response, err := transport.RoundTrip(request)
		if request.URL.Path != "/v1/submit" {
			return response, err
		}

		if submitLost || err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("the current generation did not acquire the run ID once: %v", err)
		}
		response.Body.Close()
		submitLost = true
		return nil, io.ErrUnexpectedEOF
	})
	run, err := session.RetryAppLaunchOnCurrentGeneration(t.Context(), original, current, appRetryFixtureProfile, id)
	session.client.HTTP.Transport = transport
	if !submitLost || err == nil || run.ID != id || run.Target != (contract.FeatureTarget{}) || run.Profile != "" || run.Status != "" {
		t.Fatalf("lost retry did not retain an unconfirmed original ID: %+v, %v", run, err)
	}

	// Make the previous generation eligible again. Its delayed request must
	// still lose because the newly admitted intent already owns the exact ID.
	publishAppRetryGeneration(t, worker, original)
	if _, err := session.submitProfileWithID(t.Context(), original, appRetryFixtureProfile, id); err == nil {
		t.Fatal("the broker admitted the delayed original request under the retained ID")
	}
	run, err = session.RunStatus(t.Context(), id, original.Node)
	if err != nil || run.ID != id || run.Target != current || run.Profile != appRetryFixtureProfile {
		t.Fatalf("status did not recover the actual generation after the lost reply: %+v, %v", run, err)
	}
}

func TestMobileAppRetryCurrentGenerationRequiresSameMachineAndCurrentProfile(t *testing.T) {
	session, worker, original := appRetryFixture(t)
	current := original
	current.Generation = remote.Hash("new worker generation")
	publishAppRetryGeneration(t, worker, current)
	id := testSecret(t)
	differentMachine := current
	differentMachine.Fingerprint = remote.Hash("replacement machine")
	stale := current
	stale.Generation = remote.Hash("another unavailable generation")

	for _, test := range []struct {
		target  contract.FeatureTarget
		profile string
	}{
		{target: original, profile: appRetryFixtureProfile},
		{target: differentMachine, profile: appRetryFixtureProfile},
		{target: stale, profile: appRetryFixtureProfile},
		{target: current, profile: "unreviewed-profile"},
	} {
		run, err := session.RetryAppLaunchOnCurrentGeneration(t.Context(), original, test.target, test.profile, id)
		if err == nil || run.Status != "" {
			t.Fatalf("retry accepted an ineligible current target or profile: %+v, %v", run, err)
		}
	}
	if _, err := session.RunStatus(t.Context(), id, original.Node); err == nil {
		t.Fatal("an ineligible retry admitted an app job")
	}
}
