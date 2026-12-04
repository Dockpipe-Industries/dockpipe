//go:build linux

package desktopviewer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func TestRESTDesktopViewerProviderChannel(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_DESKTOP_API_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_DESKTOP_API_CLI to a built Dockpipe CLI")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	state := filepath.Join(t.TempDir(), "scoped")
	appGrant := contract.AccessGrant{Feature: "workflows.run", Profiles: []string{"report", "background"}}
	brokerCaller, worker, catalog := desktopFixture(t, ctx, true, state, appGrant)
	appTarget := catalog.Target
	appTarget.Generation = strings.Repeat("2", 64)
	apps := contract.FeatureCatalog{
		Schema: contract.FeatureVersion, Target: appTarget, WorkflowOnly: true,
		WorkflowProfiles: []string{"report", "background", "private"},
		Apps: []contract.RemoteApp{
			{Profile: "report", AppPresentation: contract.AppPresentation{Title: "Desktop report", Kind: contract.AppKindDesktop}},
			{Profile: "background", AppPresentation: contract.AppPresentation{Title: "Background report", Kind: contract.AppKindBackground}},
			{Profile: "private", AppPresentation: contract.AppPresentation{Title: "Private desktop", Kind: contract.AppKindDesktop}},
		},
	}
	if err := worker.Call(ctx, "/v1/features-next", apps, nil); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	data, err := json.Marshal(map[string]any{"enable": []string{"desktop", "remote"}, "scoped_remote_state": state})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capabilities, data, 0o600); err != nil {
		t.Fatal(err)
	}

	callerToken := testSecret(t)
	operatorToken := testSecret(t)
	command := exec.CommandContext(ctx, executable, "workflow", "serve", "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", capabilities)
	command.Env = append(os.Environ(), "DOCKPIPE_API_TOKEN="+callerToken, "DOCKPIPE_API_OPERATOR_TOKEN="+operatorToken)
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = command.Process.Signal(os.Interrupt)
		_ = command.Wait()
	}()
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "http://127.0.0.1:") {
		t.Fatalf("workflow API listener did not start: %q, %v", line, err)
	}
	endpoint := strings.TrimSpace(line)
	client := api.NewClient(endpoint, callerToken, nil)
	emptyViewers, err := client.ListDesktopViewers(ctx, api.DesktopViewerListRequest{})
	if err != nil || emptyViewers.Viewers == nil || len(emptyViewers.Viewers) != 0 {
		t.Fatalf("new listener did not return an empty desktop inventory: %+v, %v", emptyViewers, err)
	}
	readiness := api.DesktopSetupRequest{
		Target: &catalog.Target, Provider: &catalog.Provider, Epoch: catalog.Epoch, Mode: "control",
	}
	setup, err := client.DesktopSetupStatus(ctx, readiness)
	if err != nil || setup.State != "ready" || setup.OperatorAction != "" || len(setup.Providers) != 1 ||
		setup.Providers[0].Provider != catalog.Provider || setup.Providers[0].Target != catalog.Target || setup.Providers[0].Epoch != catalog.Epoch {
		t.Fatalf("REST desktop setup did not identify the granted provider: %+v, %v", setup, err)
	}
	stale := catalog.Target
	stale.Generation = strings.Repeat("1", 64)
	unavailable, err := client.DesktopSetupStatus(ctx, api.DesktopSetupRequest{Target: &stale})
	if err != nil || unavailable.State != "provider_unavailable" || len(unavailable.Providers) != 0 {
		t.Fatalf("setup exposed a stale or ungranted target: %+v, %v", unavailable, err)
	}

	staleProvider := readiness
	staleProvider.Epoch = strings.Repeat("1", 64)
	unavailable, err = client.DesktopSetupStatus(ctx, staleProvider)
	if err != nil || unavailable.State != "provider_unavailable" || len(unavailable.Providers) != 0 {
		t.Fatalf("setup substituted the current epoch for a stale request: %+v, %v", unavailable, err)
	}
	staleProvider.Epoch = catalog.Epoch
	unavailableProvider := catalog.Provider
	unavailableProvider.Version = "unavailable-fixture-version"
	staleProvider.Provider = &unavailableProvider
	unavailable, err = client.DesktopSetupStatus(ctx, staleProvider)
	if err != nil || unavailable.State != "provider_unavailable" || len(unavailable.Providers) != 0 {
		t.Fatalf("setup substituted a different provider version: %+v, %v", unavailable, err)
	}

	incomplete := readiness
	incomplete.Epoch = ""
	_, err = client.DesktopSetupStatus(ctx, incomplete)
	var setupError *api.APIError
	if !errors.As(err, &setupError) || setupError.Status != http.StatusBadRequest {
		t.Fatalf("setup accepted an incomplete provider identity: %v", err)
	}

	appRequest := api.RemoteAppDesktopRequest{Target: appTarget, Profile: "report"}
	viewOnly, err := client.ResolveRemoteAppDesktop(ctx, appRequest)
	if err != nil || viewOnly.Mode != "view" || viewOnly.Target != catalog.Target || viewOnly.Epoch != catalog.Epoch {
		t.Fatalf("desktop app did not resolve to the default view mode: %+v, %v", viewOnly, err)
	}

	for _, denied := range []struct {
		profile string
		status  int
	}{{"private", http.StatusForbidden}, {"background", http.StatusUnprocessableEntity}} {
		invalid := appRequest
		invalid.Profile = denied.profile
		_, err := client.ResolveRemoteAppDesktop(ctx, invalid)
		var failure *api.APIError
		if !errors.As(err, &failure) || failure.Status != denied.status {
			t.Fatalf("desktop app resolver accepted profile %q: %v", denied.profile, err)
		}
	}

	appRequest.Mode = "control"
	presentation, err := client.ResolveRemoteAppDesktop(ctx, appRequest)
	if err != nil || presentation.Target != catalog.Target || presentation.Provider != catalog.Provider ||
		presentation.Epoch != catalog.Epoch || presentation.Mode != "control" || presentation.Target == appTarget {
		t.Fatalf("desktop app did not resolve to its authorized provider: %+v, %v", presentation, err)
	}

	workerDone := make(chan error, 1)
	providerChannel := make(chan net.Conn, 1)
	go func() {
		workerDone <- serveDesktopFixture(ctx, worker, catalog, "control", func(connection net.Conn) { providerChannel <- connection }, nil)
	}()
	start, err := client.OpenDesktopViewer(ctx, presentation)
	if err != nil || start.Reference.Validate() != nil {
		t.Fatalf("invalid desktop viewer session: %+v, %v", start, err)
	}
	ref := start.Reference
	frame, err := client.DesktopViewerSnapshot(ctx, api.DesktopViewerRead{Reference: ref, WaitMS: 4000})
	if err != nil || frame.State != "running" || !frame.Control || frame.Sequence != 1 {
		t.Fatalf("REST wait did not receive the first frame: %+v, %v", frame.DesktopViewerStatus, err)
	}
	decoded, err := png.Decode(bytes.NewReader(frame.PNG))
	if err != nil || decoded.Bounds().Dx() != 2 || decoded.Bounds().Dy() != 2 {
		t.Fatalf("snapshot did not preserve provider frame dimensions: %v", err)
	}
	reconnected := api.NewClient(endpoint, callerToken, nil)
	capability, err := reconnected.Capability(ctx, "dockpipe.desktop.viewer.snapshot")
	if err != nil || capability.OutputImageField != "png" {
		t.Fatalf("snapshot capability did not describe the PNG result field: %+v, %v", capability, err)
	}
	snapshot, err := reconnected.DesktopViewerSnapshot(ctx, api.DesktopViewerRead{Reference: ref})
	if err != nil || snapshot.Sequence != frame.Sequence || !bytes.Equal(snapshot.PNG, frame.PNG) {
		t.Fatalf("new client did not recover the current PNG frame: %+v, %v", snapshot.DesktopViewerStatus, err)
	}

	var provider net.Conn
	select {
	case provider = <-providerChannel:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Release a second provider frame while the reconnected REST client is waiting.
	sent := make(chan error, 1)
	go func() {
		timer := time.NewTimer(75 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			sent <- ctx.Err()
		case <-timer.C:
			const width, height = 320, 180
			pixels := make([]byte, width*height*4)
			random := rand.New(rand.NewPCG(17, 48))
			for offset := 0; offset < len(pixels); offset += 4 {
				pixels[offset] = byte(random.Uint32())
				pixels[offset+1] = byte(random.Uint32())
				pixels[offset+2] = byte(random.Uint32())
				pixels[offset+3] = 255
			}
			payload := desktopFixtureSizedFrame(pixels, width, height, 2)
			sent <- writeDesktopEnvelope(provider, 5, desktopVideo, payload)
		}
	}()
	newer, err := reconnected.DesktopViewerSnapshot(ctx, api.DesktopViewerRead{Reference: ref, After: frame.Sequence, WaitMS: 4000})
	if err != nil || len(newer.PNG) == 0 || newer.Sequence != 2 {
		t.Fatalf("REST wait did not return the newer frame: %+v, %v", newer.DesktopViewerStatus, err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}

	mediaEndpoint, mediaTransport := startDesktopMediaTransition(t, ctx, endpoint, command.Env)
	mediaSDK := api.NewClient(mediaEndpoint, callerToken, &http.Client{Transport: mediaTransport})
	viewerList, err := mediaSDK.ListDesktopViewers(ctx, api.DesktopViewerListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	fromREST, err := mediaSDK.ListDesktopViewers(ctx, api.DesktopViewerListRequest{Limit: 1})
	if err != nil || len(fromREST.Viewers) != 1 || len(viewerList.Viewers) != 1 ||
		fromREST.Viewers[0] != viewerList.Viewers[0] || fromREST.NextAfter != "" ||
		fromREST.Viewers[0].Reference != ref || !fromREST.Viewers[0].Control || fromREST.Viewers[0].Mode != "control" ||
		fromREST.Viewers[0].Provider != catalog.Provider {
		t.Fatalf("reconnected clients did not find the exact authorized viewer: %+v / %+v, %v", fromREST, viewerList, err)
	}
	afterViewer, err := mediaSDK.ListDesktopViewers(ctx, api.DesktopViewerListRequest{After: ref.ID})
	if err != nil || len(afterViewer.Viewers) != 0 {
		t.Fatalf("desktop inventory replayed a prior viewer: %+v, %v", afterViewer, err)
	}
	operator := api.NewClient(mediaEndpoint, operatorToken, &http.Client{Transport: mediaTransport})
	_, err = operator.ListDesktopViewers(ctx, api.DesktopViewerListRequest{})
	var authorityError *api.APIError
	if !errors.As(err, &authorityError) || authorityError.Status != http.StatusUnauthorized {
		t.Fatalf("the operator token could read the caller's active viewers: %v", err)
	}
	exported, err := mediaSDK.ExportDesktopViewerFrame(ctx, api.DesktopViewerRead{Reference: ref, After: frame.Sequence})
	if err != nil || exported.Export == nil {
		t.Fatalf("desktop export had no manifest: %+v, %v", exported.DesktopViewerStatus, err)
	}
	manifest := *exported.Export
	if manifest.Sequence != 2 || manifest.Size != len(newer.PNG) || manifest.Size <= 64<<10 || manifest.Width != 320 || manifest.Height != 180 {
		t.Fatalf("fixture desktop export did not exercise large frame bounds: %+v", manifest)
	}

	read := api.DesktopFrameRead{Reference: ref, Sequence: manifest.Sequence, SHA256: manifest.SHA256}
	page, err := mediaSDK.ReadDesktopViewerFrame(ctx, read)
	if err != nil || page.DesktopFrameExport != manifest ||
		len(page.Data) != api.DesktopFrameChunkBytes || !bytes.Equal(page.Data, newer.PNG[:api.DesktopFrameChunkBytes]) {
		t.Fatalf("desktop chunk changed the encoded frame: %v", err)
	}
	pngBytes, err := mediaSDK.DownloadDesktopViewerFrame(ctx, manifest)
	if err != nil || !bytes.Equal(pngBytes, newer.PNG) {
		t.Fatalf("REST SDK did not reconstruct the exact encrypted provider PNG: %d bytes, %v", len(pngBytes), err)
	}
	wrong := read
	wrong.SHA256 = strings.Repeat("0", 64)
	if _, err := mediaSDK.ReadDesktopViewerFrame(ctx, wrong); err == nil {
		t.Fatal("desktop export accepted a different frame digest")
	}

	// A local lock can precede broker confirmation. Cached pixels must stop
	// being available even while the provider channel remains active.
	scopedSession := filepath.Join(state, "scoped-session.json")
	savedSession := filepath.Join(state, "fixture-session-backup.json")
	if err := os.Rename(scopedSession, savedSession); err != nil {
		t.Fatal(err)
	}
	assertDesktopMediaDenied(t, ctx, endpoint, callerToken, "snapshot",
		api.DesktopViewerRead{Reference: ref}, http.StatusForbidden, "action not granted by this capability")
	assertDesktopMediaDenied(t, ctx, endpoint, callerToken, "snapshot.read",
		read, http.StatusNotFound, "the desktop frame export is unavailable for this viewer")

	if err := os.Rename(savedSession, scopedSession); err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	empty, err := client.DesktopViewerSnapshot(ctx, api.DesktopViewerRead{Reference: ref, After: 2, WaitMS: 100})
	if err != nil || time.Since(started) < 100*time.Millisecond || empty.Sequence != 0 || empty.State != "running" {
		t.Fatalf("REST wait did not time out with status only: %+v, %v", empty, err)
	}
	_, err = client.DesktopViewerSnapshot(ctx, api.DesktopViewerRead{Reference: ref, After: 2, WaitMS: 5001})
	var failure *api.APIError
	if !errors.As(err, &failure) || failure.Status != http.StatusBadRequest {
		t.Fatalf("expected out-of-range wait to be rejected: %v", err)
	}
	readCtx, cancelRead := context.WithTimeout(ctx, 100*time.Millisecond)
	_, err = client.DesktopViewerSnapshot(readCtx, api.DesktopViewerRead{Reference: ref, After: 2, WaitMS: 4000})
	cancelRead()
	if err == nil {
		t.Fatal("expected the client to cancel its pending read")
	}

	if _, err := client.SendDesktopViewerInput(ctx, api.DesktopViewerInput{Reference: ref, Events: []contract.DesktopInputEvent{{Kind: "key", HIDUsage: 4, Down: true}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ReleaseDesktopViewerInput(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	sequence := uint64(4)
	for _, expected := range []string{
		`{"down":true,"hid_usage":4,"kind":"key","sequence":1}`,
		`{"down":false,"hid_usage":4,"kind":"key","sequence":2}`,
	} {
		for {
			kind, record, err := readDesktopEnvelope(provider, sequence, 4096)
			sequence++
			if kind == desktopHeartbeat && len(record) == 0 && err == nil {
				continue
			}
			if err != nil || kind != desktopInput || string(record) != expected {
				t.Fatalf("provider input record: %d, %s, %v", kind, record, err)
			}
			break
		}
	}
	// Lock the fixture's local session while its broker lease is still valid.
	activeSession := filepath.Join(state, "scoped-session.json")
	heldSession := filepath.Join(state, "held-session.json")
	if err := os.Rename(activeSession, heldSession); err != nil {
		t.Fatal(err)
	}
	_, err = client.SendDesktopViewerInput(ctx, api.DesktopViewerInput{Reference: ref, Events: []contract.DesktopInputEvent{{Kind: "move"}}})
	if !errors.As(err, &failure) || failure.Status != http.StatusForbidden {
		t.Fatalf("locked desktop accepted input or returned an unrelated failure: %v", err)
	}
	_, err = client.ReleaseDesktopViewerInput(ctx, ref)
	if !errors.As(err, &failure) || failure.Status != http.StatusForbidden {
		t.Fatalf("locked desktop accepted a release or returned an unrelated failure: %v", err)
	}
	if err := os.Rename(heldSession, activeSession); err != nil {
		t.Fatal(err)
	}

	if err := brokerCaller.Call(ctx, remote.ScopedSignOutPath, struct{}{}, nil); err != nil {
		t.Fatalf("revoke the fixture desktop caller lease: %v", err)
	}
	revokedViewers, err := client.ListDesktopViewers(ctx, api.DesktopViewerListRequest{})
	if len(revokedViewers.Viewers) != 0 || err != nil && (!errors.As(err, &failure) || failure.Status != http.StatusUnprocessableEntity) {
		t.Fatalf("revoked desktop viewer remained visible through the listener: %+v, %v", revokedViewers, err)
	}
	if _, err := client.CloseDesktopViewer(ctx, ref); err != nil {
		t.Fatal(err)
	}
	closedViewers, err := client.ListDesktopViewers(ctx, api.DesktopViewerListRequest{})
	if err != nil || len(closedViewers.Viewers) != 0 {
		t.Fatalf("closed desktop viewer remained discoverable: %+v, %v", closedViewers, err)
	}
	_, err = mediaSDK.ReadDesktopViewerFrame(ctx, read)
	if !errors.As(err, &failure) || failure.Status != http.StatusNotFound {
		t.Fatalf("desktop export remained readable after the viewer closed: %v", err)
	}
	closedCtx, cancelClosed := context.WithTimeout(ctx, time.Second)
	defer cancelClosed()
	closed, err := client.DesktopViewerSnapshot(closedCtx, api.DesktopViewerRead{Reference: ref, After: 2, WaitMS: 4000})
	if err != nil || closed.Sequence != 0 || (closed.State != "closing" && closed.State != "closed") {
		t.Fatalf("closed viewer retained a frame or waited on the stream: %+v, %v", closed, err)
	}
	select {
	case err := <-workerDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func assertDesktopMediaDenied(t *testing.T, ctx context.Context, endpoint, token, method string, input any, status int, message string) {
	t.Helper()

	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		endpoint+"/api/v1/capabilities/dockpipe.desktop.viewer."+method, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	const maxDenialBytes = 4096
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDenialBytes+1))
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > maxDenialBytes {
		t.Fatalf("%s returned a denial larger than %d bytes", method, maxDenialBytes)
	}
	expected, err := json.Marshal(api.APIError{Message: message})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != status || !bytes.Equal(bytes.TrimSpace(body), expected) {
		t.Fatalf("%s returned HTTP %d without the expected error-only response", method, response.StatusCode)
	}
}
