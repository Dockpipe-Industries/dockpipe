package workspacegit

import (
	"context"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// HostedRepository describes a recognized Git hosting repository. It carries
// its canonical web URL, never the checkout's clone URL or authentication data.
type HostedRepository struct {
	Remote   string `json:"remote"`
	Provider string `json:"provider"`
	WebURL   string `json:"web_url"`
}

var hostedPathPart = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
var azurePathPart = regexp.MustCompile(`^[\pL\pN_. -]+$`)

func hostedWorkspaceRepositories(ctx context.Context, root string) ([]HostedRepository, error) {
	raw, err := workspaceGitCommand(ctx, root, "config", "--null", "--get-regexp", `^remote\..*\.url$`)
	if err != nil {
		if workspaceGitMissingRef(err) {
			return nil, nil
		}
		return nil, err
	}

	var hosted []HostedRepository
	seen := make(map[HostedRepository]bool)
	for _, record := range strings.Split(string(raw), "\x00") {
		key, cloneURL, found := strings.Cut(record, "\n")
		if !found {
			continue
		}
		repository, ok := hostedRepositoryFromCloneURL(cloneURL)
		if !ok {
			continue
		}
		repository.Remote = strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".url")
		if !seen[repository] {
			hosted = append(hosted, repository)
			seen[repository] = true
		}
	}
	sort.SliceStable(hosted, func(i, j int) bool { return hosted[i].Remote < hosted[j].Remote })
	return hosted, nil
}

func hostedRepositoryFromCloneURL(raw string) (HostedRepository, bool) {
	// The SCP-like form is only admitted for known SSH provider hosts below.
	// Parse it without reusing the checkout's userinfo, port or URL components.
	if !strings.Contains(raw, "://") {
		host, path, found := strings.Cut(raw, ":")
		if !found || strings.ContainsAny(host, "/\\?#") {
			return HostedRepository{}, false
		}
		raw = "ssh://" + host + "/" + strings.TrimPrefix(path, "/")
	}
	clone, err := url.Parse(raw)
	if err != nil || clone.Port() != "" || clone.RawPath != "" ||
		(clone.Scheme != "https" && clone.Scheme != "http" && clone.Scheme != "ssh") ||
		clone.RawQuery != "" || clone.Fragment != "" {
		return HostedRepository{}, false
	}

	host := strings.ToLower(clone.Hostname())
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(clone.Path, "/"), "/"), "/")
	for index, part := range parts {
		if index == len(parts)-1 {
			part = strings.TrimSuffix(part, ".git")
			parts[index] = part
		}
		match := hostedPathPart.MatchString
		if host == "dev.azure.com" || host == "ssh.dev.azure.com" {
			match = azurePathPart.MatchString
		}
		if part == "." || part == ".." || strings.TrimSpace(part) != part || !match(part) {
			return HostedRepository{}, false
		}
	}

	var provider string
	switch {
	case host == "github.com" && len(parts) == 2:
		provider = "github"
	case host == "gitlab.com" && len(parts) >= 2 && !strings.Contains(clone.Path, "/-/"):
		provider = "gitlab"
	case host == "bitbucket.org" && len(parts) == 2:
		provider = "bitbucket"
	case host == "dev.azure.com" && len(parts) == 4 && parts[2] == "_git" && clone.Scheme != "ssh":
		provider = "azure-devops"
	case host == "ssh.dev.azure.com" && len(parts) == 4 && parts[0] == "v3" && clone.Scheme == "ssh":
		provider = "azure-devops"
		host = "dev.azure.com"
		parts = []string{parts[1], parts[2], "_git", parts[3]}
	default:
		return HostedRepository{}, false
	}

	web := url.URL{Scheme: "https", Host: host, Path: "/" + strings.Join(parts, "/")}
	return HostedRepository{Provider: provider, WebURL: web.String()}, true
}
