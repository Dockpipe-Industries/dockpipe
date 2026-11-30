package network

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"unicode/utf8"

	"dockpipe/src/lib/infrastructure/workspacefiles"
	"dockpipe/src/lib/infrastructure/workspacegit"
)

func (session *Session) loadFilesGit(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	switch request.View {
	case "files":
		return session.loadFileDirectory(ctx, request)
	case "file-content":
		return session.loadFileContent(ctx, request)
	case "file-save":
		return session.saveFile(ctx, request)
	case "git":
		return session.loadGitStatus(ctx, request)
	case "git-diff":
		return session.loadGitDiff(ctx, request)
	case "git-index":
		return session.updateGitIndex(ctx, request)
	case "git-history":
		return session.loadGitHistory(ctx, request)
	case "git-commit":
		return session.loadGitCommit(ctx, request)
	default:
		return MobileView{}, errors.New("unknown Files or Git view")
	}
}

func (session *Session) loadGitHistory(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	const pageSize = 25
	input := workspacegit.WorkspaceGitRequest{Action: "history", Offset: request.Offset, Limit: pageSize}
	var snapshot workspacegit.WorkspaceGitSnapshot
	if err := session.readFeature(ctx, request.Target, request.Root, "git.history", input, &snapshot); err != nil {
		return MobileView{}, err
	}
	if request.Offset > 0 && snapshot.Head != request.Revision {
		return MobileView{HistoryChanged: true}, errors.New("the branch changed; refresh history to continue")
	}
	history := snapshot.History
	if history == nil || history.Offset != request.Offset || history.Limit != pageSize || len(history.Commits) > pageSize {
		return MobileView{}, errors.New("the machine returned an invalid Git history page")
	}
	return MobileView{GitHistory: history, Revision: snapshot.Head, Branch: mobileGitBranch(snapshot)}, nil
}

func (session *Session) loadGitCommit(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	commit := request.Path
	if len(commit) != 40 && len(commit) != 64 {
		return MobileView{}, errors.New("select an exact commit to review")
	}
	if _, err := hex.DecodeString(commit); err != nil {
		return MobileView{}, errors.New("select an exact commit to review")
	}

	input := workspacegit.WorkspaceGitRequest{Action: "commit-review", Commit: commit}
	var snapshot workspacegit.WorkspaceGitSnapshot
	if err := session.readFeature(ctx, request.Target, request.Root, "git.commit-review", input, &snapshot); err != nil {
		return MobileView{}, err
	}
	review := snapshot.CommitReview
	if review == nil || review.Commit.ID != commit {
		return MobileView{}, errors.New("the machine returned a different Git commit")
	}

	before := "Empty tree"
	if len(review.Commit.Parents) > 0 {
		parent := review.Commit.Parents[0]
		before = parent[:min(8, len(parent))]
	}
	return MobileView{Text: review.Patch, Notice: review.Notice, CommitBody: strings.TrimSpace(review.Body),
		GitReview: &MobileGitReview{Before: before, After: commit[:8], Limited: review.Limited}}, nil
}

func (session *Session) loadFileDirectory(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	directory := request.Path
	if directory == "" {
		directory = "."
	}
	if request.After != "" && request.Revision == "" {
		return MobileView{}, errors.New("refresh the folder before loading another page")
	}

	payload := workspacefiles.Request{
		Schema: workspacefiles.Schema, Action: "list", Path: directory,
		After: request.After, Revision: request.Revision, Limit: workspacefiles.MaxPageEntries,
	}
	var result workspacefiles.Result
	if err := session.readFeature(ctx, request.Target, request.Root, "files.list", payload, &result); err != nil {
		if err.Error() == workspacefiles.ErrChanged.Error() {
			return MobileView{FolderChanged: true}, err
		}
		return MobileView{}, err
	}
	if result.Schema != workspacefiles.Schema || result.Path != directory || len(result.Entries) > payload.Limit ||
		(result.More && (result.Revision == "" || result.After <= request.After)) {
		return MobileView{}, errors.New("the network returned an invalid folder page")
	}

	view := MobileView{Rows: make([]MobileViewRow, 0, len(result.Entries))}
	if result.More {
		view.After = result.After
		view.Revision = result.Revision
	}
	if len(result.Entries) == 0 {
		view.Text = "This folder is empty."
	}

	for _, entry := range result.Entries {
		row := MobileViewRow{Title: entry.Name}
		switch entry.Kind {
		case "directory":
			row.Detail = "Folder"
			row.Directory = true
		case "file":
			row.Detail = fmt.Sprintf("%d bytes", entry.SizeBytes)
		case "link":
			row.Detail = "Symbolic link"
		default:
			row.Detail = "Unavailable"
		}

		// A listed name may be valid on the worker yet unaddressable by the
		// workspace file protocol. Keep the row visible without an open action.
		if entry.Kind == "directory" || entry.Kind == "file" {
			child := path.Join(directory, entry.Name)
			if fs.ValidPath(entry.Name) && entry.Name != "." &&
				!strings.ContainsAny(entry.Name, "/\\\x00") &&
				!strings.EqualFold(entry.Name, ".git") && len(child) <= workspacefiles.MaxPathBytes {
				row.Path = child
			} else {
				row.Detail += " · Cannot open"
			}
		}
		view.Rows = append(view.Rows, row)
	}

	return view, nil
}

func (session *Session) loadFileContent(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	if request.Path == "" || request.Path == "." {
		return MobileView{}, errors.New("select a file to preview")
	}

	payload := workspacefiles.Request{Schema: workspacefiles.Schema, Action: "read", Path: request.Path}
	var result workspacefiles.Result
	if err := session.readFeature(ctx, request.Target, request.Root, "files.read", payload, &result); err != nil {
		return MobileView{}, err
	}

	return mobileFileText(request.Path, result)
}

func mobileFileText(expectedPath string, result workspacefiles.Result) (MobileView, error) {
	if result.Schema != workspacefiles.Schema || result.Path != expectedPath {
		return MobileView{}, errors.New("the network returned an unexpected file")
	}
	if len(result.Content) > workspacefiles.MaxFileBytes || !utf8.Valid(result.Content) ||
		bytes.IndexByte(result.Content, 0) >= 0 {
		return MobileView{}, errors.New("file preview supports UTF-8 text up to 1 MiB")
	}

	digest := sha256.Sum256(result.Content)
	if hex.EncodeToString(digest[:]) != result.Revision {
		return MobileView{}, errors.New("the network returned a file with an invalid revision")
	}

	bom := []byte("\xef\xbb\xbf")
	content := bytes.TrimPrefix(result.Content, bom)
	crlf := bytes.Count(content, []byte("\r\n"))
	mixed := bytes.Count(content, []byte("\r")) != crlf ||
		(crlf > 0 && bytes.Count(content, []byte("\n")) != crlf)

	return MobileView{
		Text: string(content), Revision: result.Revision, BOM: bytes.HasPrefix(result.Content, bom),
		CRLF: crlf > 0, MixedEOL: mixed,
	}, nil
}

func (session *Session) saveFile(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	if request.Revision == "" {
		return MobileView{}, errors.New("open the file before saving")
	}
	if !utf8.ValidString(request.Text) || strings.ContainsAny(request.Text, "\x00\r") {
		return MobileView{}, errors.New("save requires UTF-8 text with standard line endings")
	}

	text := request.Text
	if request.CRLF {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if request.BOM {
		text = "\ufeff" + text
	}
	if len(text) > workspacefiles.MaxFileBytes {
		return MobileView{}, workspacefiles.ErrLimit
	}

	payload := workspacefiles.Request{
		Schema: workspacefiles.Schema, Action: "write", Path: request.Path,
		Revision: request.Revision, Content: []byte(text),
	}
	var result workspacefiles.Result
	if err := session.executeFeature(ctx, request.Target, request.Root, "files.write", payload, &result); err != nil {
		if err.Error() == workspacefiles.ErrChanged.Error() {
			return MobileView{RevisionConflict: true}, errors.New("the file changed on the machine. Your unsaved edits are still here")
		}
		return MobileView{}, err
	}

	result.Content = payload.Content
	return mobileFileText(request.Path, result)
}

func (session *Session) loadGitStatus(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	payload := workspacegit.WorkspaceGitRequest{Action: "status"}
	var snapshot workspacegit.WorkspaceGitSnapshot
	if err := session.readFeature(ctx, request.Target, request.Root, "git.status", payload, &snapshot); err != nil {
		return MobileView{}, err
	}
	return mobileGitStatus(snapshot)
}

func (session *Session) updateGitIndex(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	if request.Action != "stage" && request.Action != "unstage" {
		return MobileView{}, errors.New("unsupported Git index action")
	}
	if request.Path == "" || request.Revision == "" {
		return MobileView{}, errors.New("refresh Git before changing the index")
	}

	input := workspacegit.WorkspaceGitRequest{
		Action: request.Action, Paths: []string{request.Path}, Snapshot: request.Revision,
	}
	var snapshot workspacegit.WorkspaceGitSnapshot
	if err := session.executeFeature(ctx, request.Target, request.Root, "git."+request.Action, input, &snapshot); err != nil {
		return MobileView{}, err
	}
	return mobileGitStatus(snapshot)
}

func mobileGitStatus(snapshot workspacegit.WorkspaceGitSnapshot) (MobileView, error) {
	if snapshot.Snapshot == "" {
		return MobileView{}, errors.New("the network returned an invalid Git status")
	}

	view := MobileView{
		Rows: make([]MobileViewRow, 0, len(snapshot.Changes)), Revision: snapshot.Snapshot,
		Notice: snapshot.Notice, HasHead: snapshot.Head != "",
	}
	view.Branch = mobileGitBranch(snapshot)
	if snapshot.Operation != nil {
		if view.Notice != "" {
			view.Notice += "\n"
		}
		view.Notice += "Operation in progress · " + snapshot.Operation.Kind
	}
	if len(snapshot.Changes) == 0 {
		view.Text = "Working tree is clean."
	}

	for _, change := range snapshot.Changes {
		detail := mobileGitChangeDetail(change.Status)
		if change.OriginalPath != "" {
			detail += " · From " + change.OriginalPath
		}
		view.Rows = append(view.Rows, MobileViewRow{
			Title: path.Base(change.Path), Detail: detail, Path: change.Path,
			Status: change.Status, OriginalPath: change.OriginalPath,
		})
	}

	return view, nil
}

func mobileGitBranch(snapshot workspacegit.WorkspaceGitSnapshot) string {
	switch {
	case snapshot.Branch != "":
		return snapshot.Branch
	case snapshot.Head != "":
		return "Detached HEAD at " + snapshot.Head[:min(12, len(snapshot.Head))]
	default:
		return "No commits yet"
	}
}

type MobileGitReview struct {
	Before   string `json:"before"`
	After    string `json:"after"`
	Binary   bool   `json:"binary"`
	Conflict bool   `json:"conflict"`
	Limited  bool   `json:"limited"`
}

func (session *Session) loadGitDiff(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	if request.Path == "" || request.Revision == "" {
		return MobileView{}, errors.New("refresh Git before reviewing this change")
	}

	comparison := request.Comparison
	if comparison == "" {
		comparison = "combined"
	}
	switch comparison {
	case "staged", "unstaged", "combined":
	default:
		return MobileView{}, errors.New("invalid Git comparison")
	}

	payload := workspacegit.WorkspaceGitRequest{
		Action: "compare", Snapshot: request.Revision, Paths: []string{request.Path}, Comparison: comparison,
	}
	var snapshot workspacegit.WorkspaceGitSnapshot
	if err := session.readFeature(ctx, request.Target, request.Root, "git.compare", payload, &snapshot); err != nil {
		return MobileView{}, err
	}
	if snapshot.Snapshot != request.Revision {
		return MobileView{}, errors.New("the repository changed; refresh Git to review the latest changes")
	}

	review := snapshot.Review
	if review == nil || review.Path != request.Path || review.Comparison != comparison {
		return MobileView{}, errors.New("the network returned a different Git comparison")
	}

	return MobileView{Text: review.Patch, Notice: review.Notice, GitReview: &MobileGitReview{
		Before: review.BeforeLabel, After: review.AfterLabel, Binary: review.Binary,
		Conflict: review.Conflict, Limited: review.Limited,
	}}, nil
}

func mobileGitChangeDetail(status string) string {
	switch {
	case status == "??":
		return "Untracked"
	case len(status) != 2:
		return "Unknown status"
	case strings.Contains(status, "U") || status == "AA" || status == "DD":
		return "Conflict"
	case status[0] == ' ':
		return "Unstaged · " + strings.TrimSpace(status)
	case status[1] == ' ':
		return "Staged · " + strings.TrimSpace(status)
	default:
		return "Staged and unstaged · " + status
	}
}
