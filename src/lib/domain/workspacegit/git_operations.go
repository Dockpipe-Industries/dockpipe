package workspacegit

type WorkspaceGitHistory struct {
	Commits []WorkspaceGitCommit `json:"commits"`
	Offset  int                  `json:"offset"`
	Limit   int                  `json:"limit"`
	HasMore bool                 `json:"has_more"`
}

type WorkspaceGitCommitReview struct {
	Commit  WorkspaceGitCommit `json:"commit"`
	Body    string             `json:"body"`
	Patch   string             `json:"patch"`
	Limited bool               `json:"limited"`
	Notice  string             `json:"notice,omitempty"`
}

type WorkspaceGitStash struct {
	ID       string `json:"id"`
	Selector string `json:"selector"`
	Subject  string `json:"subject"`
}

type WorkspaceGitOperation struct {
	Kind        string   `json:"kind"`
	Current     string   `json:"current"`
	Remaining   []string `json:"remaining"`
	Conflicts   []string `json:"conflicts"`
	CanContinue bool     `json:"can_continue"`
	CanSkip     bool     `json:"can_skip"`
	CanAbort    bool     `json:"can_abort"`
}
