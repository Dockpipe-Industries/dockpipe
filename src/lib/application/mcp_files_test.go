//go:build linux

package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"dockpipe/src/lib/application/internal/workspacefilescmd"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/domain/workspacefiles"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPWorkspaceFilesLifecycle(t *testing.T) {
	const callerToken = "fixture-workspace-files-caller-0000000"
	t.Setenv("DOCKPIPE_MCP_TOKEN", callerToken)
	t.Setenv("DOCKPIPE_MCP_OPERATOR_TOKEN", "fixture-workspace-files-operator-0000000")
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	workspace := t.TempDir()
	readOnly, paired := t.TempDir(), t.TempDir()
	workerRoot := filepath.Join(t.TempDir(), "files-worker")
	permissions := remote.FeaturePermissions{Schema: contract.FeatureVersion, Roots: []remote.FeatureRootPermission{
		{FeatureRoot: contract.FeatureRoot{ID: "paired", Name: "Paired", FilesRead: true, FilesWrite: true}, Path: paired},
		{FeatureRoot: contract.FeatureRoot{ID: "read-only", Name: "Read only", FilesRead: true, FilesWrite: true}, Path: readOnly},
		{FeatureRoot: contract.FeatureRoot{ID: "private", Name: "Private", FilesRead: true}, Path: t.TempDir()},
	}}
	if err := remote.SaveFeaturePermissions(workerRoot, permissions); err != nil {
		t.Fatal(err)
	}
	grants := []contract.AccessGrant{{Feature: "files.read", Roots: []string{"paired", "read-only"}}, {Feature: "files.write", Roots: []string{"paired"}}}
	state := startMCPPairedWorkerFixture(t, ctx, workerRoot, "", contract.WorkerConfig{Features: true}, grants)
	config, err := json.Marshal(map[string]any{"enable": []string{"files.read", "files.write", "remote", "workspaces.read"}, "scoped_remote_state": state})
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "files-capabilities.json")
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _ := startWorkflowMCPTestServer(t, ctx, "--workdir", workspace, "--allow-submitted-workflows", "--capabilities-file", configPath)
	caller := api.NewClient(base, callerToken, nil)
	mcp := connectWorkflowMCP(t, ctx, base, callerToken)
	defer mcp.Close()
	content := []byte{0xef, 0xbb, 0xbf, 'a', '\r', '\n', 0x00}
	if _, err := caller.FilesWrite(ctx, api.FileRequest{Action: "mkdir", Path: "docs"}); err != nil {
		t.Fatal(err)
	}
	created := callWorkflowMCP[struct{ Result api.FileResult }](t, ctx, mcp, "dockpipe.files.write",
		api.FileRequest{Action: "create", Path: "docs/sample", Content: content}).Result
	read, err := caller.FilesRead(ctx, api.FileRequest{Action: "read", Path: created.Path})
	if err != nil || !bytes.Equal(read.Content, content) || read.Revision != created.Revision {
		t.Fatalf("local file did not retain exact bytes: %+v, %v", read, err)
	}
	large := bytes.Repeat([]byte{0, 0xFF, 'M', 'C', 'P', '\r', '\n'}, 12000)
	if err := os.WriteFile(filepath.Join(workspace, "large-file"), large, 0o600); err != nil {
		t.Fatal(err)
	}
	metadata := callWorkflowMCP[struct{ Result api.FileResult }](t, ctx, mcp, "dockpipe.files.read",
		api.FileRequest{Action: "stat", Path: "large-file"}).Result
	if metadata.Metadata == nil || metadata.Metadata.Size != len(large) || len(metadata.Content) != 0 {
		t.Fatalf("large file stat returned wrong metadata: %+v", metadata)
	}
	downloaded, err := caller.DownloadWorkspaceFile(ctx, "large-file")
	if err != nil || !bytes.Equal(downloaded, large) {
		t.Fatalf("SDK did not reconstruct the large binary file: bytes=%d, %v", len(downloaded), err)
	}
	ambiguous := []api.FilePatch{{Offset: 2, Delete: 3}, {Offset: 4, Content: []byte("overlap")}}
	_, err = caller.PatchWorkspaceFile(ctx, "large-file", metadata.Revision, ambiguous)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	patches := []api.FilePatch{{Offset: 1, Delete: 2, Content: []byte{0xFA, 0xFB}}, {Offset: len(large), Content: []byte{0x55}}}
	patched, err := caller.PatchWorkspaceFile(ctx, "large-file", metadata.Revision, patches)
	if err != nil || patched.Revision == metadata.Revision {
		t.Fatalf("large file patch did not create a new revision: %+v, %v", patched, err)
	}
	expected := bytes.Clone(large)
	copy(expected[1:3], patches[0].Content)
	expected = append(expected, patches[1].Content...)
	actual, err := caller.DownloadWorkspaceFile(ctx, "large-file")
	if err != nil || !bytes.Equal(actual, expected) {
		t.Fatalf("patch changed unrelated bytes in the editor-sized file: %v", err)
	}
	_, err = caller.PatchWorkspaceFile(ctx, "large-file", metadata.Revision, patches)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
	_, err = caller.ReadWorkspaceFileChunk(ctx, "large-file", metadata.Revision, 0)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)

	_, err = caller.FilesRead(ctx, api.FileRequest{Action: "delete", Path: created.Path, Revision: created.Revision})
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	updated := raceMCPFileWrites(t, ctx, caller, created)
	listed, err := caller.FilesRead(ctx, api.FileRequest{Action: "list", Path: "docs", Limit: 1})
	if err != nil || len(listed.Entries) != 1 || listed.Entries[0].Name != "sample" {
		t.Fatalf("unexpected directory listing: %+v, %v", listed, err)
	}
	renamed, err := caller.FilesWrite(ctx, api.FileRequest{Action: "rename", Path: updated.Path, Destination: "docs/renamed", Revision: updated.Revision})
	if err != nil || renamed.Path != "docs/renamed" || renamed.Revision != updated.Revision {
		t.Fatalf("revision-bound rename failed: %+v, %v", renamed, err)
	}
	if _, err := caller.FilesWrite(ctx, api.FileRequest{Action: "delete", Path: renamed.Path, Revision: renamed.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(paired, filepath.Join(workspace, "outside")); err != nil {
		t.Fatal(err)
	}
	if _, err := caller.FilesWrite(ctx, api.FileRequest{Action: "create", Path: "outside/escape", Content: content}); err == nil {
		t.Fatal("write crossed the workspace symlink")
	}

	var peers []contract.FeatureCatalog
	for len(peers) == 0 {
		peers = callWorkflowMCP[struct{ Result []contract.FeatureCatalog }](t, ctx, mcp, "dockpipe.remote.catalog", struct{}{}).Result
		if len(peers) == 0 {
			waitForMCPFixture(t, ctx)
		}
	}
	workspaces, err := caller.PairedWorkspaces(ctx)
	if err != nil || len(workspaces) != 1 || workspaces[0].Target != peers[0].Target {
		t.Fatalf("invalid paired workspace target: %+v, %v", workspaces, err)
	}
	expectedRoots := map[string]bool{"read-only": false, "paired": true}
	for _, root := range workspaces[0].Roots {
		canWrite, granted := expectedRoots[root.ID]
		if !granted || !root.FilesRead || root.FilesWrite != canWrite {
			t.Fatalf("unexpected paired workspace grant: %+v", root)
		}
		delete(expectedRoots, root.ID)
	}
	if len(expectedRoots) != 0 {
		t.Fatalf("missing paired workspace roots: %v", expectedRoots)
	}
	toolWorkspaces := callWorkflowMCP[struct{ Result []api.PairedWorkspaceTarget }](t, ctx, mcp,
		"dockpipe.workspace.paired", struct{}{}).Result
	if !reflect.DeepEqual(workspaces, toolWorkspaces) {
		t.Fatalf("paired workspace discovery differs between REST and MCP: %+v vs %+v", workspaces, toolWorkspaces)
	}

	remoteInput := api.RemoteFileRequest{Target: peers[0].Target, Root: "read-only", Request: api.FileRequest{Action: "create", Path: "sample", Content: content}}
	_, err = caller.PrepareRemoteFile(ctx, remoteInput)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	deniedRequest := remoteInput.Request
	deniedRequest.Schema = workspacefiles.Schema
	denied, err := remote.NewFeatureRequest(remoteInput.Target, remoteInput.Root, "files.create", deniedRequest, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	_, err = caller.SubmitRemoteFeature(ctx, denied)
	requireWorkflowHTTPStatus(t, err, http.StatusUnprocessableEntity)

	for _, root := range workspaces[0].Roots {
		if root.FilesWrite {
			remoteInput.Target, remoteInput.Root = workspaces[0].Target, root.ID
		}
	}
	prepared := callWorkflowMCP[struct{ Result contract.FeatureRequest }](t, ctx, mcp, "dockpipe.files.remote.prepare", remoteInput).Result
	if prepared.Root != "paired" || prepared.Target != peers[0].Target || prepared.Action != "files.create" {
		t.Fatalf("incorrect paired file intent: %+v", prepared)
	}
	if err := prepared.Validate(); err != nil {
		t.Fatalf("MCP structured content did not retain the broker digest: %v", err)
	}
	if _, err := caller.SubmitRemoteFeature(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	if err := mcp.Close(); err != nil {
		t.Fatal(err)
	}
	second := api.NewClient(base, callerToken, nil)
	pairedCreated := awaitMCPFileOperation(t, ctx, second, prepared)
	remoteInput.Request = api.FileRequest{Action: "read", Path: pairedCreated.Path}
	prepared, err = second.PrepareRemoteFile(ctx, remoteInput)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.SubmitRemoteFeature(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	pairedRead := awaitMCPFileOperation(t, ctx, second, prepared)
	if !bytes.Equal(pairedRead.Content, content) || pairedRead.Revision != pairedCreated.Revision {
		t.Fatalf("paired file did not preserve exact bytes and revision: %+v", pairedRead)
	}

	remoteInput.Request = api.FileRequest{Action: "stat", Path: pairedCreated.Path}
	prepared, err = second.PrepareRemoteFile(ctx, remoteInput)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.SubmitRemoteFeature(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	stat := awaitMCPFileOperation(t, ctx, second, prepared)
	if stat.Metadata == nil || stat.Metadata.Size != len(content) || stat.Revision != pairedRead.Revision {
		t.Fatalf("paired metadata did not bind a revision: %+v", stat)
	}
	remoteInput.Request = api.FileRequest{Action: "read-chunk", Path: pairedCreated.Path, Revision: stat.Revision, Offset: 2}
	prepared, err = second.PrepareRemoteFile(ctx, remoteInput)
	if err != nil || prepared.Action != "files.read-chunk" {
		t.Fatalf("paired read-chunk was not scoped as a file read: %+v, %v", prepared, err)
	}
	if _, err := second.SubmitRemoteFeature(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	chunk := awaitMCPFileOperation(t, ctx, second, prepared)
	if !bytes.Equal(chunk.Content, content[2:]) || chunk.Range == nil || !chunk.Range.Done || chunk.Range.NextOffset != len(content) {
		t.Fatalf("signed paired file chunk changed its bytes or offset: %+v", chunk)
	}

	remoteInput.Request = api.FileRequest{Action: "patch", Path: pairedCreated.Path, Revision: stat.Revision,
		Patches: []api.FilePatch{{Offset: 2, Delete: 2, Content: []byte{0xFE}}}}
	readOnlyPatch := remoteInput
	readOnlyPatch.Root = "read-only"
	_, err = second.PrepareRemoteFile(ctx, readOnlyPatch)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	intent, err := second.PrepareRemoteFile(ctx, remoteInput)
	if err != nil || intent.Action != "files.patch" {
		t.Fatalf("paired patch did not use the scoped write path: %+v, %v", intent, err)
	}
	if _, err := second.SubmitRemoteFeature(ctx, intent); err != nil {
		t.Fatal(err)
	}
	pairedPatch := awaitMCPFileOperation(t, ctx, second, intent)
	actual, err = os.ReadFile(filepath.Join(paired, pairedCreated.Path))
	expected = append(bytes.Clone(content[:2]), 0xFE)
	expected = append(expected, content[4:]...)
	if err != nil || !bytes.Equal(actual, expected) || pairedPatch.Revision == stat.Revision {
		t.Fatalf("paired patch changed unrelated bytes: %x, %v", actual, err)
	}

	again := connectWorkflowMCP(t, ctx, base, callerToken)
	defer again.Close()
	testMCPPairedFileDownload(t, ctx, second, again, remoteInput.Target, paired)
	testMCPWorkspaceFileFind(t, ctx, second, again, remoteInput.Target, workspace, readOnly)
}

func testMCPWorkspaceFileFind(t *testing.T, ctx context.Context, sdk *api.Client, mcp *mcp.ClientSession, target contract.FeatureTarget, local, paired string) {
	t.Helper()
	const filename = "search.txt"
	const text = "é\r\n[Ä] then [ä]\r\n[Ä]\n"
	for _, root := range []string{local, paired} {
		if err := os.WriteFile(filepath.Join(root, filename), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stat, err := sdk.StatWorkspaceFile(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	search := api.FileSearch{Query: "[Ä]", Limit: 1}
	request := api.FileRequest{Schema: workspacefiles.Schema, Action: "find", Path: filename, Revision: stat.Revision, Search: &search}
	direct, err := sdk.FindWorkspaceFile(ctx, filename, stat.Revision, search)
	if err != nil || direct.Range == nil || direct.Range.Done || direct.Range.NextOffset != len("é\r\n[Ä]") ||
		!reflect.DeepEqual(direct.Matches, []api.FileMatch{{Offset: len("é\r\n"), Length: len("[Ä]")}}) || len(direct.Content) != 0 {
		t.Fatalf("local search did not return the first literal byte range: %+v, %v", direct, err)
	}
	fromMCP := callWorkflowMCP[struct{ Result api.FileResult }](t, ctx, mcp, "dockpipe.files.read", request).Result
	if !reflect.DeepEqual(fromMCP, direct) {
		t.Fatalf("MCP returned a different file search page: %+v", fromMCP)
	}
	envelope, err := json.Marshal(workspacefilescmd.Envelope{Root: local, Request: request})
	if err != nil {
		t.Fatal(err)
	}
	requestPath := filepath.Join(t.TempDir(), "find.json")
	if err := os.WriteFile(requestPath, envelope, 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := captureStdout(t, func() error {
		return workspacefilescmd.Run([]string{"--request", requestPath})
	})
	if err != nil {
		t.Fatal(err)
	}
	var fromCLI api.FileResult
	if err := json.Unmarshal([]byte(output), &fromCLI); err != nil || !reflect.DeepEqual(fromCLI, direct) {
		t.Fatalf("CLI returned a different file search page: %+v, %v", fromCLI, err)
	}

	file := api.PairedWorkspaceFile{Target: target, Root: "read-only", Path: filename}
	admitted := callWorkflowMCP[struct{ Result contract.FeatureRequest }](t, ctx, mcp, "dockpipe.files.remote.prepare",
		api.RemoteFileRequest{Target: target, Root: file.Root, Request: request}).Result
	if admitted.Action != "files.find" || admitted.Validate() != nil {
		t.Fatalf("paired find was admitted as a different action: %+v", admitted)
	}
	if _, err := sdk.SubmitRemoteFeature(ctx, admitted); err != nil {
		t.Fatalf("submit the MCP-prepared paired file search: %v", err)
	}
	pairedPage := awaitMCPFileOperation(t, ctx, sdk, admitted)
	if !reflect.DeepEqual(pairedPage, direct) {
		t.Fatalf("paired search on the read-only grant returned different matches: %+v", pairedPage)
	}
	search.Offset = direct.Range.NextOffset
	search.Limit = 0
	next, err := sdk.FindRemoteWorkspaceFile(ctx, file, stat.Revision, search)
	want := []api.FileMatch{{Offset: len("é\r\n[Ä] then "), Length: len("[ä]")}, {Offset: len("é\r\n[Ä] then [ä]\r\n"), Length: len("[Ä]")}}
	if err != nil || next.Range == nil || !next.Range.Done || next.Range.NextOffset != len(text) || !reflect.DeepEqual(next.Matches, want) {
		t.Fatalf("paired search did not resume from the reviewed byte cursor: %+v, %v", next, err)
	}
	search.CaseSensitive = true
	exact, err := sdk.FindWorkspaceFile(ctx, filename, stat.Revision, search)
	if err != nil || !reflect.DeepEqual(exact.Matches, want[1:]) {
		t.Fatalf("case-sensitive search admitted a folded match: %+v, %v", exact, err)
	}
	search.Offset = 1
	_, err = sdk.FindWorkspaceFile(ctx, filename, stat.Revision, search)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)
	_, err = sdk.FindRemoteWorkspaceFile(ctx, file, stat.Revision, search)
	requireWorkflowHTTPStatus(t, err, http.StatusBadRequest)

	search.Offset = 0
	private := file
	private.Root = "private"
	_, err = sdk.FindRemoteWorkspaceFile(ctx, private, stat.Revision, search)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
	if err := os.WriteFile(filepath.Join(paired, filename), []byte("new revision\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = sdk.FindRemoteWorkspaceFile(ctx, file, stat.Revision, search)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)
}

func testMCPPairedFileDownload(t *testing.T, ctx context.Context, sdk *api.Client, client *mcp.ClientSession, target contract.FeatureTarget, root string) {
	t.Helper()
	file := api.PairedWorkspaceFile{Target: target, Root: "paired", Path: "large-paired-file"}
	original := bytes.Repeat([]byte{0x00, 0xFE, 0xAB, 0x0D, 0x0A}, 7400)
	if err := os.WriteFile(filepath.Join(root, file.Path), original, 0o600); err != nil {
		t.Fatal(err)
	}
	stat, err := sdk.StatRemoteWorkspaceFile(ctx, file)
	if err != nil || stat.Metadata == nil || stat.Metadata.Size != len(original) {
		t.Fatalf("stat the signed paired file: %+v, %v", stat, err)
	}

	request := api.RemoteFileRequest{Target: file.Target, Root: file.Root, Request: api.FileRequest{
		Action: "read-chunk", Path: file.Path, Revision: stat.Revision, Offset: workspacefiles.ReadChunkBytes,
	}}
	prepared := callWorkflowMCP[struct{ Result contract.FeatureRequest }](t, ctx, client, "dockpipe.files.remote.prepare", request).Result
	if _, err := sdk.SubmitRemoteFeature(ctx, prepared); err != nil {
		t.Fatal(err)
	}
	for {
		operation := callWorkflowMCP[struct{ Result contract.FeatureOperation }](t, ctx, client, "dockpipe.remote.status", prepared).Result
		if operation.Result == nil {
			waitForMCPFixture(t, ctx)
			continue
		}
		var chunk api.FileResult
		err := json.Unmarshal(operation.Result.Payload, &chunk)
		next := 2 * workspacefiles.ReadChunkBytes
		if operation.Status != "success" || operation.Request.ID != prepared.ID || err != nil ||
			chunk.Revision != stat.Revision || chunk.Range == nil || chunk.Range.NextOffset != next ||
			chunk.Range.Done || !bytes.Equal(chunk.Content, original[request.Request.Offset:next]) {
			t.Fatalf("MCP returned a different signed file range: %+v, %v", chunk.Range, err)
		}
		break
	}

	download, err := sdk.DownloadRemoteWorkspaceFile(ctx, file)
	if err != nil || !bytes.Equal(download, original) {
		t.Fatalf("REST SDK did not verify and reconstruct the paired file: %d bytes, %v", len(download), err)
	}

	offset := 2 * workspacefiles.ReadChunkBytes
	patches := []api.FilePatch{{Offset: offset, Delete: 2, Content: []byte{0x42, 0x13, 0x0A}}}
	patch, err := sdk.PrepareRemoteFilePatch(ctx, file, stat.Revision, patches)
	if err != nil || patch.Target != target || patch.Root != file.Root || patch.Action != "files.patch" {
		t.Fatalf("prepare the exact paired patch: %+v, %v", patch, err)
	}
	if _, err := sdk.SubmitRemoteFeature(ctx, patch); err != nil {
		t.Fatal(err)
	}
	revised := awaitMCPFileOperation(t, ctx, sdk, patch)
	if revised.Revision == stat.Revision {
		t.Fatal("paired patch did not change the file revision")
	}
	_, err = sdk.ReadRemoteWorkspaceFileChunk(ctx, file, stat.Revision, offset)
	requireWorkflowHTTPStatus(t, err, http.StatusConflict)

	expected := append(bytes.Clone(original[:offset]), patches[0].Content...)
	expected = append(expected, original[offset+patches[0].Delete:]...)
	download, err = sdk.DownloadRemoteWorkspaceFile(ctx, file)
	if err != nil || !bytes.Equal(download, expected) {
		t.Fatalf("paired patch changed bytes outside its reviewed range: %d bytes, %v", len(download), err)
	}
	file.Root = "private"
	_, err = sdk.DownloadRemoteWorkspaceFile(ctx, file)
	requireWorkflowHTTPStatus(t, err, http.StatusForbidden)
}

func raceMCPFileWrites(t *testing.T, ctx context.Context, client *api.Client, original api.FileResult) api.FileResult {
	t.Helper()
	type outcome struct {
		result api.FileResult
		err    error
	}
	start := make(chan struct{})
	completed := make(chan outcome, 2)
	for _, text := range []string{"first", "second"} {
		go func() {
			<-start
			result, err := client.FilesWrite(ctx, api.FileRequest{Action: "write", Path: original.Path, Revision: original.Revision, Content: []byte(text)})
			completed <- outcome{result, err}
		}()
	}
	close(start)
	var written api.FileResult
	conflicts := 0
	for range 2 {
		attempt := <-completed
		if attempt.err == nil {
			written = attempt.result
			continue
		}
		var failure *api.APIError
		if !errors.As(attempt.err, &failure) || failure.Status != http.StatusConflict {
			t.Fatal(attempt.err)
		}
		conflicts++
	}
	if conflicts != 1 || written.Revision == "" || written.Revision == original.Revision {
		t.Fatalf("concurrent writes did not publish exactly one new revision: %+v, conflicts=%d", written, conflicts)
	}
	return written
}

func awaitMCPFileOperation(t *testing.T, ctx context.Context, client *api.Client, request contract.FeatureRequest) api.FileResult {
	t.Helper()
	for {
		operation, err := client.RemoteFeatureStatus(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		if operation.Result != nil {
			if operation.Status != "success" {
				t.Fatalf("paired file operation failed: %+v", operation.Result)
			}
			var result api.FileResult
			if err := json.Unmarshal(operation.Result.Payload, &result); err != nil {
				t.Fatal(err)
			}
			return result
		}
		waitForMCPFixture(t, ctx)
	}
}
