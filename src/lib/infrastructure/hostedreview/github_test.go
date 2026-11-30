package hostedreview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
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
		name      string
		finalHead string
	}{
		{name: "stable", finalHead: head},
		{name: "push while opening", finalHead: changed},
	} {
		t.Run(test.name, func(t *testing.T) {
			var paths []string
			metadataReads := 0
			transport := reviewTransport(func(request *http.Request) (*http.Response, error) {
				if request.URL.Host != "api.github.com" || request.Method != http.MethodGet ||
					request.Header.Get("Authorization") != "" {
					t.Fatal("unexpected provider request")
				}
				if request.Header.Get("Accept") != "application/vnd.github.full+json" {
					t.Fatal("request did not ask for rendered comment bodies")
				}

				path := request.URL.RequestURI()
				paths = append(paths, path)
				var body string
				switch path {
				case "/repos/team/project/pulls/12":
					sha := head
					if metadataReads > 0 {
						sha = test.finalHead
					}
					metadataReads++
					body = fmt.Sprintf(`{"number":12,"title":"Change","head":{"sha":%q},"base":{"sha":%q,"repo":{"full_name":"team/project"}},"changed_files":2,"comments":1,"review_comments":1}`, sha, base)
				case "/repos/team/project/pulls/12/files?per_page=30":
					body = `[{"filename":"src/app.go","patch":"@@ -1 +1 @@\n-old\n+new"}]`
				case "/repos/team/project/issues/12/comments?per_page=30":
					body = `[{"id":32,"user":{"login":"review-bot"},"body_html":"<details><summary>Review info</summary>Report</details>"}]`
				case "/repos/team/project/pulls/12/comments?per_page=30":
					body = fmt.Sprintf(`[{"id":45,"path":"src/app.go","line":1,"side":"RIGHT","commit_id":%q}]`, head)
				default:
					t.Fatalf("unexpected GitHub request %s", path)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})

			result, err := readGitHub(context.Background(), transport, repository, 12)
			expectedPaths := []string{
				"/repos/team/project/pulls/12",
				"/repos/team/project/pulls/12/files?per_page=30",
				"/repos/team/project/issues/12/comments?per_page=30",
				"/repos/team/project/pulls/12/comments?per_page=30",
				"/repos/team/project/pulls/12",
			}
			if !reflect.DeepEqual(paths, expectedPaths) {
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
			if !result.More || result.PullRequest.Head.SHA != head || len(result.Inline) != 1 ||
				result.Inline[0].CommitID != head || result.Inline[0].Line != 1 ||
				len(result.Comments) != 1 || !strings.Contains(result.Comments[0].BodyHTML, "<details>") {
				t.Fatalf("review lost its page, revision or comment data: %+v", result)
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
