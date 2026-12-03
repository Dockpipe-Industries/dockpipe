package workspacegit

// A source-neutral two-sided comparison. Missing sides, conflicts and binary
// content are explicit; consumers must never interpret them as empty text diffs.
type WorkspaceGitReview struct {
	Path         string `json:"path"`
	OriginalPath string `json:"original_path,omitempty"`
	Comparison   string `json:"comparison"`
	BeforeLabel  string `json:"before_label"`
	AfterLabel   string `json:"after_label"`
	Revision     string `json:"revision"`
	Patch        string `json:"patch"`
	Binary       bool   `json:"binary"`
	Conflict     bool   `json:"conflict"`
	Limited      bool   `json:"limited"`
	Notice       string `json:"notice,omitempty"`
}

type WorkspaceGitCommit struct {
	ID      string   `json:"id"`
	Parents []string `json:"parents"`
	Subject string   `json:"subject"`
	Author  string   `json:"author"`
	Date    string   `json:"date,omitempty"`
	Refs    []string `json:"refs,omitempty"`
}

type WorkspaceGitBranch struct {
	Name       string `json:"name"`
	ID         string `json:"id"`
	Upstream   string `json:"upstream"`
	Divergence string `json:"divergence"`
}

type WorkspaceGitCatalog struct {
	Commits            []WorkspaceGitCommit `json:"commits"`
	Branches           []WorkspaceGitBranch `json:"branches"`
	Remotes            []string             `json:"remotes"`
	Notice             string               `json:"notice"`
	PullRequests       bool                 `json:"pull_requests"`
	HostedRepositories []HostedRepository   `json:"hosted_repositories,omitempty"`
}
