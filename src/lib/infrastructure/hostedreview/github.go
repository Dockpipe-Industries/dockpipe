// Package hostedreview reads hosted reviews on behalf of the client. A remote
// worker identifies its repository but neither receives a provider token nor
// makes a provider request.
package hostedreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dockpipe/src/lib/infrastructure/workspacegit"
)

const githubPageSize = 30
const githubComparisonFiles = 300
const githubResponseBytes = 4 * 1024 * 1024 // One response of provider-generated diffs or rich comments.
const githubRichJSON = "application/vnd.github.full+json"
const githubStandardJSON = "application/vnd.github+json"

var githubRepositoryPath = regexp.MustCompile(`^/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
var githubCommitID = regexp.MustCompile(`^[0-9a-f]{40}$`)

var ErrGitHubAuthentication = errors.New("GitHub rejected the sign-in")

// ReadGitHub loads the first page of a review, its files, comments and submitted review summaries. BodyHTML is untrusted content and must be sanitized by the renderer.
func ReadGitHub(ctx context.Context, repository workspacegit.HostedRepository, number int) (Review, error) {
	return readGitHub(ctx, http.DefaultTransport, repository, number)
}

// ReadGitHubAuthenticated uses a client-owned GitHub user token. It is never
// accepted by the worker Git catalog or passed to the rich-content renderer.
func ReadGitHubAuthenticated(ctx context.Context, repository workspacegit.HostedRepository, number int, token string) (Review, error) {
	if !gitHubUserToken.MatchString(token) {
		return Review{}, errors.New("connect your GitHub account before loading this review")
	}
	return readGitHub(ctx, gitHubBearerTransport{token: token}, repository, number)
}

type gitHubBearerTransport struct{ token string }

func (transport gitHubBearerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Scheme != "https" || request.URL.Host != "api.github.com" {
		return nil, errors.New("invalid GitHub API destination")
	}
	authenticated := request.Clone(request.Context())
	authenticated.Header.Set("Authorization", "Bearer "+transport.token)
	return http.DefaultTransport.RoundTrip(authenticated)
}

func readGitHub(ctx context.Context, transport http.RoundTripper, repository workspacegit.HostedRepository, number int) (Review, error) {
	location, err := url.Parse(repository.WebURL)
	if err != nil || repository.Provider != "github" || number < 1 ||
		location.Scheme != "https" || location.Host != "github.com" || location.User != nil ||
		location.RawQuery != "" || location.Fragment != "" || location.RawPath != "" ||
		!githubRepositoryPath.MatchString(location.Path) {
		return Review{}, errors.New("select a GitHub repository and pull request number")
	}
	repositoryName := strings.TrimPrefix(location.Path, "/")
	for _, part := range strings.Split(repositoryName, "/") {
		if part == "." || part == ".." {
			return Review{}, errors.New("invalid GitHub repository path")
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	result := Review{Provider: "github"}
	base := "https://api.github.com/repos/" + repositoryName
	reviewNumber := strconv.Itoa(number)
	pull := base + "/pulls/" + reviewNumber

	if _, err := githubJSON(ctx, client, pull, githubRichJSON, &result.PullRequest); err != nil {
		return Review{}, err
	}
	if result.PullRequest.Number != number || !strings.EqualFold(result.PullRequest.Base.Repo.FullName, repositoryName) ||
		!githubCommitID.MatchString(result.PullRequest.Head.SHA) || !githubCommitID.MatchString(result.PullRequest.Base.SHA) {
		return Review{}, errors.New("GitHub returned a different or invalid review")
	}

	page := "?per_page=" + strconv.Itoa(githubPageSize)
	baseCommit := result.PullRequest.Base.SHA
	headCommit := result.PullRequest.Head.SHA
	headRepository := result.PullRequest.Head.Repo.FullName
	if githubRepositoryPath.MatchString("/"+headRepository) && !strings.EqualFold(headRepository, repositoryName) {
		baseOwner, _, _ := strings.Cut(repositoryName, "/")
		headOwner, _, _ := strings.Cut(headRepository, "/")
		baseCommit = baseOwner + ":" + baseCommit
		headCommit = headOwner + ":" + headCommit
	}

	// The pull request files endpoint follows mutable refs. A comparison of
	// captured commit IDs gives each inline anchor an immutable patch.
	var comparison struct {
		BaseCommit struct {
			SHA string `json:"sha"`
		} `json:"base_commit"`
		Files []ChangedFile `json:"files"`
	}
	comparisonURL := base + "/compare/" + baseCommit + "..." + headCommit + "?per_page=1"
	_, comparisonError := githubJSON(ctx, client, comparisonURL, githubStandardJSON, &comparison)
	var status githubStatusError
	switch {
	case comparisonError == nil:
		if comparison.BaseCommit.SHA != result.PullRequest.Base.SHA || len(comparison.Files) > githubComparisonFiles {
			return Review{}, errors.New("GitHub returned an invalid commit comparison")
		}
		result.Files = comparison.Files[:min(len(comparison.Files), githubPageSize)]
		result.DiffPinned = true
	case errors.As(comparisonError, &status) && (status == http.StatusForbidden || status == http.StatusNotFound):
		// A private review can be visible to a token with Pull requests
		// permission even when the Contents comparison is unavailable.
		if _, err := githubJSON(ctx, client, pull+"/files"+page, githubRichJSON, &result.Files); err != nil {
			return Review{}, err
		}
		if len(result.Files) > githubPageSize {
			return Review{}, errors.New("GitHub returned more files than the requested page size")
		}
	default:
		return Review{}, comparisonError
	}

	if _, err := githubJSON(ctx, client, base+"/issues/"+reviewNumber+"/comments"+page, githubRichJSON, &result.Comments); err != nil {
		return Review{}, err
	}
	if _, err := githubJSON(ctx, client, pull+"/comments"+page, githubRichJSON, &result.Inline); err != nil {
		return Review{}, err
	}
	var reviews []ReviewSummary
	moreReviews, err := githubJSON(ctx, client, pull+"/reviews"+page, githubRichJSON, &reviews)
	if err != nil {
		return Review{}, err
	}
	if len(result.Comments) > githubPageSize || len(result.Inline) > githubPageSize || len(reviews) > githubPageSize {
		return Review{}, errors.New("GitHub returned more items than the requested page size")
	}

	for _, review := range reviews {
		if review.State != "PENDING" && review.SubmittedAt != "" &&
			(strings.TrimSpace(review.Body) != "" || strings.TrimSpace(review.BodyHTML) != "") {
			result.Reviews = append(result.Reviews, review)
		}
	}

	// A push or base change during the fetch can invalidate diff anchors.
	var final PullRequest
	if _, err := githubJSON(ctx, client, pull, githubRichJSON, &final); err != nil {
		return Review{}, err
	}
	if final.Number != result.PullRequest.Number || final.Base.Repo.FullName != result.PullRequest.Base.Repo.FullName ||
		final.Head.SHA != result.PullRequest.Head.SHA || final.Base.SHA != result.PullRequest.Base.SHA {
		return Review{}, errors.New("the pull request changed while loading; refresh the review")
	}

	result.PullRequest = final
	result.More = len(result.Files) < final.ChangedFiles || len(result.Comments) < final.Comments ||
		len(result.Inline) < final.ReviewComments || moreReviews
	return result, nil
}

type githubStatusError int

func (status githubStatusError) Error() string {
	return fmt.Sprintf("GitHub returned HTTP %d", status)
}

func githubJSON(ctx context.Context, client *http.Client, address, mediaType string, output any) (bool, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false, err
	}
	request.Header.Set("Accept", mediaType)

	response, err := client.Do(request)
	if err != nil {
		return false, fmt.Errorf("cannot reach GitHub: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusUnauthorized {
		return false, ErrGitHubAuthentication
	}
	if response.StatusCode != http.StatusOK {
		return false, githubStatusError(response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, githubResponseBytes+1))
	if err != nil {
		return false, fmt.Errorf("cannot read GitHub response: %w", err)
	}
	if len(body) > githubResponseBytes {
		return false, errors.New("GitHub review page exceeds the 4 MiB response limit")
	}
	if err := json.Unmarshal(body, output); err != nil {
		return false, errors.New("GitHub returned invalid review data")
	}
	return strings.Contains(strings.Join(response.Header.Values("Link"), ","), `rel="next"`), nil
}
