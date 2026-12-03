package workspacegit

// HostedRepository describes a recognized Git hosting repository. It carries
// its canonical web URL, never the checkout's clone URL or authentication data.
type HostedRepository struct {
	Remote   string `json:"remote"`
	Provider string `json:"provider"`
	WebURL   string `json:"web_url"`
}
