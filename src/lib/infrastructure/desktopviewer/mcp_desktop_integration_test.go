//go:build linux

package desktopviewer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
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

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPDesktopViewerProviderChannel(t *testing.T) {
	executable := os.Getenv("DOCKPIPE_TEST_DESKTOP_MCP_CLI")
	if executable == "" {
		t.Skip("set DOCKPIPE_TEST_DESKTOP_MCP_CLI to a built Dockpipe CLI")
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
	capabilities := filepath.Join(workspace, "capabilities.json")
	data, err := json.Marshal(map[string]any{"enable": []string{"desktop", "remote"}, "scoped_remote_state": state})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capabilities, data, 0o600); err != nil {
		t.Fatal(err)
	}

	callerToken := testSecret(t)
	operatorToken := testSecret(t)
	command := exec.CommandContext(ctx, executable, "mcp", "serve", "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", capabilities)
	command.Env = append(os.Environ(), "DOCKPIPE_MCP_TOKEN="+callerToken, "DOCKPIPE_MCP_OPERATOR_TOKEN="+operatorToken)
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
		t.Fatalf("MCP listener did not start: %q, %v", line, err)
	}
	endpoint := strings.TrimSpace(line)
	connectTo := func(url string, upstream http.RoundTripper) *mcp.ClientSession {
		t.Helper()
		client := mcp.NewClient(&mcp.Implementation{Name: "desktop-fixture", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
			Endpoint: url + "/mcp", DisableStandaloneSSE: true,
			HTTPClient: &http.Client{Transport: desktopTestTransport(func(request *http.Request) (*http.Response, error) {
				signed := request.Clone(request.Context())
				signed.Header.Set("Authorization", "Bearer "+callerToken)
				return upstream.RoundTrip(signed)
			})},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	connect := func() *mcp.ClientSession { return connectTo(endpoint, http.DefaultTransport) }
	mcpSession := connect()
	defer mcpSession.Close()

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
	setupTool, err := mcpSession.CallTool(ctx, &mcp.CallToolParams{Name: "dockpipe.desktop.setup.status", Arguments: readiness})
	if err != nil || setupTool.IsError {
		t.Fatalf("MCP desktop setup failed: %+v, %v", setupTool, err)
	}
	setupJSON, err := json.Marshal(setupTool.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var viaMCP struct{ Result api.DesktopSetupReadiness }
	if err := json.Unmarshal(setupJSON, &viaMCP); err != nil ||
		viaMCP.Result.State != setup.State || viaMCP.Result.Broker != setup.Broker ||
		len(viaMCP.Result.Providers) != 1 || viaMCP.Result.Providers[0].Target != catalog.Target ||
		viaMCP.Result.Providers[0].Provider != catalog.Provider || viaMCP.Result.Providers[0].Epoch != catalog.Epoch {
		t.Fatalf("MCP and REST desktop setup disagree: %+v, %v", viaMCP.Result, err)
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
	discovered, err := mcpSession.CallTool(ctx, &mcp.CallToolParams{Name: "dockpipe.remote.app.desktop", Arguments: appRequest})
	if err != nil || discovered.IsError {
		t.Fatalf("MCP desktop app discovery failed: %+v, %v", discovered, err)
	}
	discoveryJSON, err := json.Marshal(discovered.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var resolved struct{ Result api.DesktopViewerOpen }
	if err := json.Unmarshal(discoveryJSON, &resolved); err != nil || resolved.Result != presentation {
		t.Fatalf("MCP and REST desktop app discovery disagree: %+v, %v", resolved, err)
	}

	workerDone := make(chan error, 1)
	providerChannel := make(chan net.Conn, 1)
	go func() {
		workerDone <- serveDesktopFixture(ctx, worker, catalog, "control", func(connection net.Conn) { providerChannel <- connection }, nil)
	}()
	opened, err := mcpSession.CallTool(ctx, &mcp.CallToolParams{Name: "dockpipe.desktop.viewer.open", Arguments: resolved.Result})
	if err != nil || opened.IsError {
		t.Fatalf("MCP viewer open failed: %+v, %v", opened, err)
	}
	structured, err := json.Marshal(opened.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var start struct{ Result api.DesktopViewerStatus }
	if err := json.Unmarshal(structured, &start); err != nil || start.Result.Reference.Validate() != nil {
		t.Fatalf("invalid MCP desktop session: %+v, %v", start, err)
	}
	if err := mcpSession.Close(); err != nil {
		t.Fatal(err)
	}
	ref := start.Result.Reference
	frame, err := client.DesktopViewerSnapshot(ctx, api.DesktopViewerRead{Reference: ref, WaitMS: 4000})
	if err != nil || frame.State != "running" || !frame.Control || frame.Sequence != 1 {
		t.Fatalf("REST wait did not receive the first frame: %+v, %v", frame.DesktopViewerStatus, err)
	}
	decoded, err := png.Decode(bytes.NewReader(frame.PNG))
	if err != nil || decoded.Bounds().Dx() != 2 || decoded.Bounds().Dy() != 2 {
		t.Fatalf("snapshot did not preserve provider frame dimensions: %v", err)
	}
	reconnected := connect()
	defer reconnected.Close()
	snapshot, err := reconnected.CallTool(ctx, &mcp.CallToolParams{Name: "dockpipe.desktop.viewer.snapshot", Arguments: api.DesktopViewerRead{Reference: ref}})
	if err != nil || snapshot.IsError || len(snapshot.Content) == 0 {
		t.Fatalf("MCP viewer snapshot failed: %+v, %v", snapshot, err)
	}
	if image, ok := snapshot.Content[0].(*mcp.ImageContent); !ok || image.MIMEType != "image/png" || len(image.Data) == 0 {
		t.Fatalf("MCP snapshot did not return PNG image content: %+v", snapshot.Content)
	}
	var provider net.Conn
	select {
	case provider = <-providerChannel:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Release a second provider frame while the reconnected MCP client is waiting.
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
	next, err := reconnected.CallTool(ctx, &mcp.CallToolParams{Name: "dockpipe.desktop.viewer.snapshot",
		Arguments: api.DesktopViewerRead{Reference: ref, After: frame.Sequence, WaitMS: 4000}})
	if err != nil || next.IsError || len(next.Content) == 0 {
		t.Fatalf("MCP wait for next frame failed: %+v, %v", next, err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	structured, err = json.Marshal(next.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var newer struct{ Result api.DesktopViewerFrame }
	image, isImage := next.Content[0].(*mcp.ImageContent)
	if err := json.Unmarshal(structured, &newer); err != nil || !isImage || len(image.Data) == 0 || newer.Result.Sequence != 2 {
		t.Fatalf("MCP wait did not return the newer frame: %+v, %v", newer.Result.DesktopViewerStatus, err)
	}

	mediaEndpoint, mediaTransport := startDesktopMediaTransition(t, ctx, endpoint, command.Env)
	mediaSession := connectTo(mediaEndpoint, mediaTransport)
	defer mediaSession.Close()
	mediaSDK := api.NewClient(mediaEndpoint, callerToken, &http.Client{Transport: mediaTransport})
	discovery, err := mediaSession.CallTool(ctx, &mcp.CallToolParams{Name: "dockpipe.desktop.viewer.list", Arguments: api.DesktopViewerListRequest{}})
	if err != nil || discovery.IsError {
		t.Fatalf("a new MCP client could not discover the native viewer: %+v, %v", discovery, err)
	}
	discoveredBytes, err := json.Marshal(discovery.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var viewerList struct{ Result api.DesktopViewerPage }
	if err := json.Unmarshal(discoveredBytes, &viewerList); err != nil {
		t.Fatal(err)
	}
	fromREST, err := mediaSDK.ListDesktopViewers(ctx, api.DesktopViewerListRequest{Limit: 1})
	if err != nil || len(fromREST.Viewers) != 1 || len(viewerList.Result.Viewers) != 1 ||
		fromREST.Viewers[0] != viewerList.Result.Viewers[0] || fromREST.NextAfter != "" ||
		fromREST.Viewers[0].Reference != ref || !fromREST.Viewers[0].Control || fromREST.Viewers[0].Mode != "control" ||
		fromREST.Viewers[0].Provider != catalog.Provider {
		t.Fatalf("reconnected clients did not find the exact authorized viewer: %+v / %+v, %v", fromREST, viewerList.Result, err)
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
	exportResult, err := mediaSession.CallTool(ctx, &mcp.CallToolParams{Name: "dockpipe.desktop.viewer.snapshot.export",
		Arguments: api.DesktopViewerRead{Reference: fromREST.Viewers[0].Reference, After: frame.Sequence}})
	if err != nil || exportResult.IsError {
		t.Fatalf("MCP desktop export failed: %+v, %v", exportResult, err)
	}
	exportJSON, err := json.Marshal(exportResult.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var exported struct{ Result api.DesktopViewerExport }
	if err := json.Unmarshal(exportJSON, &exported); err != nil || exported.Result.Export == nil {
		t.Fatalf("MCP desktop export had no manifest: %s, %v", exportJSON, err)
	}
	manifest := *exported.Result.Export
	if manifest.Sequence != 2 || manifest.Size != len(image.Data) || manifest.Size <= 64<<10 || manifest.Width != 320 || manifest.Height != 180 {
		t.Fatalf("fixture desktop export did not exercise large frame bounds: %+v", manifest)
	}
	read := api.DesktopFrameRead{Reference: ref, Sequence: manifest.Sequence, SHA256: manifest.SHA256}
	firstChunk, err := mediaSession.CallTool(ctx, &mcp.CallToolParams{Name: "dockpipe.desktop.viewer.snapshot.read", Arguments: read})
	if err != nil || firstChunk.IsError {
		t.Fatalf("MCP desktop chunk failed: %+v, %v", firstChunk, err)
	}
	firstChunkJSON, err := json.Marshal(firstChunk.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var page struct{ Result api.DesktopFrameChunk }
	if err := json.Unmarshal(firstChunkJSON, &page); err != nil || page.Result.DesktopFrameExport != manifest ||
		len(page.Result.Data) != api.DesktopFrameChunkBytes || !bytes.Equal(page.Result.Data, image.Data[:api.DesktopFrameChunkBytes]) {
		t.Fatalf("MCP desktop chunk changed the encoded frame: %v", err)
	}
	pngBytes, err := mediaSDK.DownloadDesktopViewerFrame(ctx, manifest)
	if err != nil || !bytes.Equal(pngBytes, image.Data) {
		t.Fatalf("REST SDK did not reconstruct the exact encrypted provider PNG: %d bytes, %v", len(pngBytes), err)
	}
	wrong := read
	wrong.SHA256 = strings.Repeat("0", 64)
	if _, err := mediaSDK.ReadDesktopViewerFrame(ctx, wrong); err == nil {
		t.Fatal("desktop export accepted a different frame digest")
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
