package network

import (
	"context"
	"errors"
	"sync"

	"dockpipe/src/lib/infrastructure/hostedreview"
	"dockpipe/src/lib/infrastructure/workspacegit"
)

type mobileGitHubConnection struct {
	mu         sync.Mutex
	challenge  *hostedreview.GitHubDeviceSignIn
	cancel     context.CancelFunc
	token      string
	generation uint64
}

func (session *Session) startGitHubReviewSignIn(ctx context.Context, clientID string) (MobileView, error) {
	connection := &session.github
	generation := session.clearGitHubReviewConnection(false)

	challenge, err := hostedreview.StartGitHubDeviceSignIn(ctx, clientID)
	if err != nil {
		return MobileView{}, err
	}

	connection.mu.Lock()
	defer connection.mu.Unlock()
	if generation != connection.generation {
		return MobileView{}, context.Canceled
	}
	connection.challenge = challenge
	return MobileView{ProviderCode: challenge.UserCode()}, nil
}

func (session *Session) finishGitHubReviewSignIn(ctx context.Context) (MobileView, error) {
	connection := &session.github
	connection.mu.Lock()
	challenge := connection.challenge
	if challenge == nil || connection.cancel != nil {
		connection.mu.Unlock()
		return MobileView{}, errors.New("start GitHub sign-in first")
	}
	ctx, cancel := context.WithCancel(ctx)
	connection.cancel = cancel
	connection.mu.Unlock()
	defer cancel()

	token, err := challenge.Wait(ctx)
	connection.mu.Lock()
	defer connection.mu.Unlock()
	if connection.challenge != challenge {
		return MobileView{}, context.Canceled
	}
	connection.challenge = nil
	connection.cancel = nil
	if err != nil {
		return MobileView{}, err
	}
	connection.token = token
	return MobileView{ProviderConnected: true}, nil
}

func (session *Session) clearGitHubReviewConnection(clearToken bool) uint64 {
	connection := &session.github
	connection.mu.Lock()
	defer connection.mu.Unlock()
	if connection.cancel != nil {
		connection.cancel()
	}
	connection.generation++
	connection.cancel = nil
	connection.challenge = nil
	if clearToken {
		connection.token = ""
	}
	return connection.generation
}

// loadHostedReview resolves repository identity through the signed remote Git
// read. The provider request runs here on the phone, with no worker credentials.
func (session *Session) loadHostedReview(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	if request.ReviewNumber < 0 || (request.ReviewNumber == 0 && request.Path != "") ||
		(request.ReviewNumber > 0 && request.Path == "") {
		return MobileView{}, errors.New("select a hosted repository and pull request")
	}

	var snapshot workspacegit.WorkspaceGitSnapshot
	payload := workspacegit.WorkspaceGitRequest{Action: "catalog"}
	if err := session.readFeature(ctx, request.Target, request.Root, "git.catalog", payload, &snapshot); err != nil {
		return MobileView{}, err
	}
	if snapshot.Catalog == nil {
		return MobileView{}, errors.New("the selected machine did not return a Git catalog")
	}
	if request.ReviewNumber == 0 {
		session.github.mu.Lock()
		connected := session.github.token != ""
		session.github.mu.Unlock()
		return MobileView{HostedRepositories: snapshot.Catalog.HostedRepositories, ProviderConnected: connected}, nil
	}

	for _, repository := range snapshot.Catalog.HostedRepositories {
		if repository.WebURL != request.Path {
			continue
		}
		if repository.Provider != "github" {
			return MobileView{}, errors.New("in-app review reads currently require GitHub")
		}
		session.github.mu.Lock()
		token := session.github.token
		generation := session.github.generation
		session.github.mu.Unlock()
		var review hostedreview.Review
		var err error
		if token == "" {
			review, err = hostedreview.ReadGitHub(ctx, repository, request.ReviewNumber)
		} else {
			review, err = hostedreview.ReadGitHubAuthenticated(ctx, repository, request.ReviewNumber, token)
		}
		if token != "" && errors.Is(err, hostedreview.ErrGitHubAuthentication) {
			session.github.mu.Lock()
			defer session.github.mu.Unlock()
			if session.github.generation != generation || session.github.token != token {
				return MobileView{}, errors.New("GitHub sign-in changed. Open the review again")
			}
			session.github.token = ""
			return MobileView{ProviderReconnect: true}, nil
		}
		if err != nil {
			return MobileView{}, err
		}
		return MobileView{HostedReview: &review}, nil
	}
	return MobileView{}, errors.New("the review repository is not a remote of the selected workspace")
}
