package hostedreview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"dockpipe/src/lib/infrastructure/workspacegit"
)

type reviewTransport func(*http.Request) (*http.Response, error)

func (transport reviewTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestGitHubReviewReportsAuthenticationRejectionSeparately(t *testing.T) {
	repository := workspacegit.HostedRepository{Provider: "github", WebURL: "https://github.com/team/project"}
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound} {
		transport := reviewTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
		})

		_, err := readGitHub(t.Context(), transport, repository, 12)
		if err == nil || errors.Is(err, ErrGitHubAuthentication) != (status == http.StatusUnauthorized) {
			t.Fatalf("status %d returned %v", status, err)
		}
	}
}

func TestGitHubReviewKeepsRichCommentsAndRejectsChangedDiff(t *testing.T) {
	const head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const base = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const changed = "cccccccccccccccccccccccccccccccccccccccc"
	repository := workspacegit.HostedRepository{Provider: "github", WebURL: "https://github.com/team/project"}

	for _, test := range []struct {
		name             string
		finalHead        string
		repo             string
		reverted         bool
		comparisonStatus int
		reviewsNext      bool
	}{
		{name: "stable", finalHead: head, repo: "team/project"},
		{name: "review summaries have another page", finalHead: head, repo: "team/project", reviewsNext: true},
		{name: "fork", finalHead: head, repo: "contributor/project"},
		{name: "push while opening", finalHead: changed, repo: "team/project"},
		{name: "push and revert during patch request", finalHead: head, repo: "team/project", reverted: true},
		{name: "private review permission", finalHead: head, repo: "team/project", comparisonStatus: http.StatusForbidden},
		{name: "comparison not visible", finalHead: head, repo: "team/project", comparisonStatus: http.StatusNotFound},
		{name: "provider error", finalHead: head, repo: "team/project", comparisonStatus: http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			var paths []string
			metadataReads := 0
			activeHead := head
			fallback := test.comparisonStatus == http.StatusForbidden || test.comparisonStatus == http.StatusNotFound
			comparisonPath := "/repos/team/project/compare/" + base + "..." + head + "?per_page=1"
			if test.repo != "team/project" {
				comparisonPath = "/repos/team/project/compare/team:" + base + "...contributor:" + head + "?per_page=1"
			}
			transport := reviewTransport(func(request *http.Request) (*http.Response, error) {
				if request.URL.Host != "api.github.com" || request.Method != http.MethodGet ||
					request.Header.Get("Authorization") != "" {
					t.Fatal("unexpected provider request")
				}
				path := request.URL.RequestURI()
				accept := "application/vnd.github.full+json"
				if path == comparisonPath {
					accept = "application/vnd.github+json"
				}
				if request.Header.Get("Accept") != accept {
					t.Fatalf("unexpected media type for %s", path)
				}
				paths = append(paths, path)
				headers := make(http.Header)
				var body string
				switch path {
				case "/repos/team/project/pulls/12":
					sha := head
					if metadataReads > 0 {
						sha = test.finalHead
					}
					metadataReads++
					body = fmt.Sprintf(`{"number":12,"title":"Change","head":{"sha":%q,"repo":{"full_name":%q}},"base":{"sha":%q,"repo":{"full_name":"team/project"}},"changed_files":1,"comments":1,"review_comments":1}`, sha, test.repo, base)
					if test.reverted && metadataReads == 1 {
						activeHead = changed
					}
				case comparisonPath:
					if test.comparisonStatus != 0 {
						return &http.Response{StatusCode: test.comparisonStatus, Body: io.NopCloser(strings.NewReader(""))}, nil
					}
					body = fmt.Sprintf(`{"base_commit":{"sha":%q},"files":[{"filename":"src/app.go","patch":"@@ -1 +1 @@\n-old\n+new"}]}`, base)
				case "/repos/team/project/pulls/12/files?per_page=30":
					if !fallback {
						t.Fatalf("mutable files request could select the wrong patch at %s", activeHead)
					}
					body = `[{"filename":"src/app.go","patch":"@@ -1 +1 @@\n-old\n+new"}]`
				case "/repos/team/project/issues/12/comments?per_page=30":
					body = `[{"id":32,"user":{"login":"review-bot"},"body_html":"<details><summary>Review info</summary>Report</details>"}]`
				case "/repos/team/project/pulls/12/comments?per_page=30":
					activeHead = head
					body = fmt.Sprintf(`[{"id":45,"path":"src/app.go","line":1,"side":"RIGHT","commit_id":%q}]`, head)
				case "/repos/team/project/pulls/12/reviews?per_page=30":
					body = `[{"id":50,"state":"CHANGES_REQUESTED","submitted_at":"2026-11-29T12:00:00Z","user":{"login":"reviewer"},"body":"Fix the preview.","body_html":"<p>Fix the preview.</p>"},
                        {"id":51,"state":"PENDING","body":"Draft must stay hidden"},
                        {"id":52,"state":"APPROVED","submitted_at":"2026-11-29T13:00:00Z","body":" "}]`
					if test.reviewsNext {
						headers.Set("Link", `<https://api.github.com/repos/team/project/pulls/12/reviews?per_page=30&page=2>; rel="next"`)
					}
				default:
					t.Fatalf("unexpected GitHub request %s", path)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: headers, Body: io.NopCloser(strings.NewReader(body))}, nil
			})

			result, err := readGitHub(context.Background(), transport, repository, 12)
			expectedPaths := []string{
				"/repos/team/project/pulls/12",
				comparisonPath,
				"/repos/team/project/issues/12/comments?per_page=30",
				"/repos/team/project/pulls/12/comments?per_page=30",
				"/repos/team/project/pulls/12/reviews?per_page=30",
				"/repos/team/project/pulls/12",
			}
			if test.comparisonStatus == http.StatusInternalServerError {
				if err == nil || result.PullRequest.Number != 0 || !slices.Equal(paths, expectedPaths[:2]) {
					t.Fatal("an unrelated provider failure triggered an unpinned read")
				}
				return
			}
			if fallback {
				expectedPaths = slices.Insert(expectedPaths, 2, "/repos/team/project/pulls/12/files?per_page=30")
			}
			if !slices.Equal(paths, expectedPaths) {
				t.Fatalf("unexpected request sequence: %v", paths)
			}
			if test.finalHead == changed {
				if err == nil || result.PullRequest.Number != 0 {
					t.Fatal("a changed diff returned a usable review")
				}
				return
			}

			if err != nil {
				t.Fatal(err)
			}
			if result.More != test.reviewsNext || result.DiffPinned == fallback || activeHead != head || result.PullRequest.Head.SHA != head || len(result.Inline) != 1 ||
				len(result.Files) != 1 || !strings.Contains(result.Files[0].Patch, "+new") ||
				result.Inline[0].CommitID != head || result.Inline[0].Line != 1 ||
				len(result.Comments) != 1 || !strings.Contains(result.Comments[0].BodyHTML, "<details>") {
				t.Fatalf("review lost its page, revision or comment data: %+v", result)
			}
			if len(result.Reviews) != 1 || result.Reviews[0].State != "CHANGES_REQUESTED" ||
				result.Reviews[0].SubmittedAt != "2026-11-29T12:00:00Z" || result.Reviews[0].User.Login != "reviewer" ||
				result.Reviews[0].BodyHTML != "<p>Fix the preview.</p>" {
				t.Fatalf("review lost submitted summary or exposed a pending/empty review: %+v", result.Reviews)
			}
		})
	}
}

func TestGitHubReviewRejectsUntrustedLocationAndRedirect(t *testing.T) {
	requests := 0
	transport := reviewTransport(func(request *http.Request) (*http.Response, error) {
		requests++
		return &http.Response{
			StatusCode: http.StatusMovedPermanently,
			Header:     http.Header{"Location": []string{"https://elsewhere.example/"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	})

	for _, address := range []string{
		"https://github.com/team/../project",
		"https://github.com.attacker.example/team/project",
		"https://operator:password@github.com/team/project",
		"https://github.com/team/project?token=secret",
	} {
		if _, err := readGitHub(context.Background(), transport,
			workspacegit.HostedRepository{Provider: "github", WebURL: address}, 12); err == nil {
			t.Fatal("an untrusted repository URL was accepted")
		}
	}
	if requests != 0 {
		t.Fatal("an untrusted repository URL triggered a request")
	}

	_, err := readGitHub(context.Background(), transport,
		workspacegit.HostedRepository{Provider: "github", WebURL: "https://github.com/team/project"}, 12)
	if err == nil || requests != 1 {
		t.Fatalf("redirect was not rejected: requests=%d error=%v", requests, err)
	}
}
