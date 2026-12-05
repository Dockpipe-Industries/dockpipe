package workspacegit

// WorkspaceGitTagPublication records an exact remote observation, not a local tag.
type WorkspaceGitTagPublication struct {
	Name             string `json:"name"`
	Commit           string `json:"commit"`
	Remote           string `json:"remote"`
	RemoteIdentity   string `json:"remote_identity"`
	DestinationRef   string `json:"destination_ref"`
	ObservedCommit   string `json:"observed_commit"`
	AlreadyPublished bool   `json:"already_published"`
	Recovered        bool   `json:"recovered"`
}
