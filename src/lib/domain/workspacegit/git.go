package workspacegit

// WorkspaceGitRequest is a human-driven project action, separate from managed
// agent sessions. Writes bind to the exact snapshot last reviewed in the UI.
type WorkspaceGitRequest struct {
	Workdir          string   `json:"workdir,omitempty"`
	Action           string   `json:"action"`
	Snapshot         string   `json:"snapshot,omitempty"`
	Paths            []string `json:"paths,omitempty"`
	Message          string   `json:"message,omitempty"`
	Comparison       string   `json:"comparison,omitempty"`
	Context          int      `json:"context,omitempty"`
	Confirm          bool     `json:"confirm,omitempty"`
	Query            string   `json:"query,omitempty"`
	Match            string   `json:"match,omitempty"`
	Ref              string   `json:"ref,omitempty"`
	Offset           int      `json:"offset,omitempty"`
	Limit            int      `json:"limit,omitempty"`
	Commit           string   `json:"commit,omitempty"`
	Commits          []string `json:"commits,omitempty"`
	Name             string   `json:"name,omitempty"`
	Stash            string   `json:"stash,omitempty"`
	StashSelector    string   `json:"stash_selector,omitempty"`
	IncludeUntracked bool     `json:"include_untracked,omitempty"`
}

type WorkspaceGitChange struct {
	Path         string `json:"path"`
	Status       string `json:"status"`
	OriginalPath string `json:"original_path,omitempty"`
	Revision     string `json:"revision"`
	Bytes        int64  `json:"bytes,omitempty"`
	Binary       bool   `json:"binary,omitempty"`
}

type WorkspaceGitSnapshot struct {
	Root           string                      `json:"root"`
	Branch         string                      `json:"branch"`
	Head           string                      `json:"head"`
	Snapshot       string                      `json:"snapshot"`
	Changes        []WorkspaceGitChange        `json:"changes"`
	Diff           string                      `json:"diff"`
	Notice         string                      `json:"notice,omitempty"`
	Review         *WorkspaceGitReview         `json:"review,omitempty"`
	Catalog        *WorkspaceGitCatalog        `json:"catalog,omitempty"`
	History        *WorkspaceGitHistory        `json:"history,omitempty"`
	CommitReview   *WorkspaceGitCommitReview   `json:"commit_review,omitempty"`
	Stashes        []WorkspaceGitStash         `json:"stashes,omitempty"`
	Operation      *WorkspaceGitOperation      `json:"operation,omitempty"`
	TagPublication *WorkspaceGitTagPublication `json:"tag_publication,omitempty"`
}
