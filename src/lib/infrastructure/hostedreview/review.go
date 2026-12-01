package hostedreview

type Review struct {
	Provider    string          `json:"provider"`
	PullRequest PullRequest     `json:"pull_request"`
	Files       []ChangedFile   `json:"files"`
	Comments    []Comment       `json:"comments"`
	Reviews     []ReviewSummary `json:"reviews"`
	Inline      []Comment       `json:"inline"`
	DiffPinned  bool            `json:"diff_pinned"`
	More        bool            `json:"more"`
}

type Actor struct {
	Login     string `json:"login"`
	AvatarURL string `json:"avatar_url"`
	Type      string `json:"type"`
}

type Ref struct {
	SHA   string `json:"sha"`
	Label string `json:"label"`
	Repo  struct {
		FullName string `json:"full_name"`
	} `json:"repo"`
}

type PullRequest struct {
	Number             int     `json:"number"`
	Title              string  `json:"title"`
	Body               string  `json:"body"`
	BodyHTML           string  `json:"body_html"`
	HTMLURL            string  `json:"html_url"`
	State              string  `json:"state"`
	Draft              bool    `json:"draft"`
	Merged             bool    `json:"merged"`
	User               Actor   `json:"user"`
	Head               Ref     `json:"head"`
	Base               Ref     `json:"base"`
	ChangedFiles       int     `json:"changed_files"`
	Comments           int     `json:"comments"`
	RequestedReviewers []Actor `json:"requested_reviewers"`
	ReviewComments     int     `json:"review_comments"`
}

type ChangedFile struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename"`
	Status           string `json:"status"`
	Patch            string `json:"patch"`
}

type Comment struct {
	ID               int64  `json:"id"`
	HTMLURL          string `json:"html_url"`
	User             Actor  `json:"user"`
	Body             string `json:"body"`
	BodyHTML         string `json:"body_html"`
	CreatedAt        string `json:"created_at"`
	Path             string `json:"path,omitempty"`
	Side             string `json:"side,omitempty"`
	Line             int    `json:"line,omitempty"`
	OriginalLine     int    `json:"original_line,omitempty"`
	CommitID         string `json:"commit_id,omitempty"`
	OriginalCommitID string `json:"original_commit_id,omitempty"`
	InReplyToID      int64  `json:"in_reply_to_id,omitempty"`
}

type ReviewSummary struct {
	ID          int64  `json:"id"`
	HTMLURL     string `json:"html_url"`
	User        Actor  `json:"user"`
	State       string `json:"state"`
	SubmittedAt string `json:"submitted_at"`
	Body        string `json:"body"`
	BodyHTML    string `json:"body_html"`
}
