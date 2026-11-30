package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/hostedreview"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/telemetry"
	"dockpipe/src/lib/infrastructure/workspacegit"
)

type MobileViewRequest struct {
	View             string                 `json:"view"`
	Target           contract.FeatureTarget `json:"target"`
	Root             string                 `json:"root"`
	Path             string                 `json:"path"`
	After            string                 `json:"after"`
	Revision         string                 `json:"revision"`
	Text             string                 `json:"text,omitempty"`
	BOM              bool                   `json:"bom,omitempty"`
	CRLF             bool                   `json:"crlf,omitempty"`
	Kind             string                 `json:"kind,omitempty"`
	Action           string                 `json:"action,omitempty"`
	Comparison       string                 `json:"comparison,omitempty"`
	Offset           int                    `json:"offset,omitempty"`
	ReviewNumber     int                    `json:"review_number,omitempty"`
	ProviderClientID string                 `json:"provider_client_id,omitempty"`
}

type MobileView struct {
	Rows               []MobileViewRow                   `json:"rows"`
	Text               string                            `json:"text"`
	After              string                            `json:"after"`
	Revision           string                            `json:"revision"`
	BOM                bool                              `json:"bom,omitempty"`
	CRLF               bool                              `json:"crlf,omitempty"`
	MixedEOL           bool                              `json:"mixed_eol,omitempty"`
	Branch             string                            `json:"branch,omitempty"`
	HasHead            bool                              `json:"has_head,omitempty"`
	Notice             string                            `json:"notice,omitempty"`
	FolderChanged      bool                              `json:"folder_changed,omitempty"`
	RevisionConflict   bool                              `json:"file_revision_conflict,omitempty"`
	Docker             *telemetry.DockerSnapshot         `json:"docker,omitempty"`
	System             *MobileSystemSample               `json:"system,omitempty"`
	GitReview          *MobileGitReview                  `json:"git_review,omitempty"`
	GitHistory         *workspacegit.WorkspaceGitHistory `json:"git_history,omitempty"`
	HistoryChanged     bool                              `json:"history_changed,omitempty"`
	CommitBody         string                            `json:"commit_body,omitempty"`
	HostedRepositories []workspacegit.HostedRepository   `json:"hosted_repositories,omitempty"`
	HostedReview       *hostedreview.Review              `json:"hosted_review,omitempty"`
	ProviderCode       string                            `json:"provider_code,omitempty"`
	ProviderConnected  bool                              `json:"provider_connected,omitempty"`
	ProviderReconnect  bool                              `json:"provider_reconnect,omitempty"`
}

type MobileViewRow struct {
	Title        string `json:"title"`
	Detail       string `json:"detail"`
	Path         string `json:"path"`
	Directory    bool   `json:"directory"`
	Status       string `json:"status,omitempty"`
	OriginalPath string `json:"original_path,omitempty"`
}

type MobileViewTarget struct {
	Target                   contract.FeatureTarget `json:"target"`
	Roots                    []contract.FeatureRoot `json:"roots"`
	Epoch                    string                 `json:"epoch,omitempty"`
	DockerControl            bool                   `json:"docker_control,omitempty"`
	DockerExec               bool                   `json:"docker_exec,omitempty"`
	ScopedTerminalContainers []string               `json:"scoped_terminal_containers,omitempty"`
	ScopedContainerControls  []string               `json:"scoped_container_controls,omitempty"`
}

const (
	mobileContainerMonitoringTimeout = 4 * time.Second
	mobileContainerCatalogTimeout    = 4 * time.Second
)

func (session *Session) ViewTargets(ctx context.Context, view string) ([]MobileViewTarget, error) {
	targets, _, err := session.ViewTargetsWithNotice(ctx, view)
	return targets, err
}

// ViewTargetsWithNotice reports when monitoring-only targets are available but
// optional feature discovery could not load detailed inventory and controls.
func (session *Session) ViewTargetsWithNotice(ctx context.Context, view string) ([]MobileViewTarget, string, error) {
	if session.expired() {
		return nil, "", ErrSessionExpired
	}

	targets := make(map[string]MobileViewTarget)
	var notice string
	var monitoringErr error
	if view == "system" || view == "containers" {
		var nodes []contract.NodeStatus
		monitoringContext := ctx
		cancel := func() {}
		if view == "containers" {
			monitoringContext, cancel = context.WithTimeout(ctx, mobileContainerMonitoringTimeout)
		}
		monitoringErr = session.client.Call(monitoringContext, "/v1/nodes", struct{}{}, &nodes)
		cancel()

		if monitoringErr != nil {
			if view != "containers" {
				return nil, "", viewError(monitoringErr)
			}
			nodes = nil
		}
		for _, node := range nodes {
			if node.Status != "paired" || node.Access == nil || !contract.ValidID(node.Node) || !secret(node.Fingerprint) {
				continue
			}
			if view == "system" && node.Access.MonitoringSystem || view == "containers" && node.Access.MonitoringContainers {
				targets[node.Node] = MobileViewTarget{Target: contract.FeatureTarget{
					Node: node.Node, Fingerprint: node.Fingerprint,
				}}
			}
		}
	}

	switch view {
	case "files", "git", "containers", "terminal":
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		if session.expired() {
			return nil, "", ErrSessionExpired
		}
		catalogContext := ctx
		cancel := func() {}
		if view == "containers" {
			// Leave the outer bridge deadline for returning usable monitoring data.
			catalogContext, cancel = context.WithTimeout(ctx, mobileContainerCatalogTimeout)
		}
		catalogs, err := session.client.FeatureCatalog(catalogContext)
		cancel()

		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		if session.expired() {
			return nil, "", ErrSessionExpired
		}
		if err != nil {
			if monitoringErr != nil {
				return nil, "", viewError(monitoringErr)
			}
			if view != "containers" || len(targets) == 0 {
				return nil, "", viewError(err)
			}
			notice = "Showing published container monitoring. Detailed inventory and controls are unavailable."
			break
		}
		for _, catalog := range catalogs {
			entry := MobileViewTarget{
				Target: catalog.Target, Epoch: catalog.TerminalEpoch, DockerControl: catalog.DockerControl,
				DockerExec: catalog.DockerExec, ScopedTerminalContainers: catalog.ScopedTerminalContainers,
				ScopedContainerControls: catalog.ScopedContainerControls,
			}
			for _, root := range catalog.Roots {
				if view == "files" && root.FilesRead || view == "git" && root.GitRead || view == "terminal" && (root.Terminal || root.RestrictedTerminal) {
					entry.Roots = append(entry.Roots, root)
				}
			}
			if len(entry.Roots) > 0 || view == "containers" && catalog.DockerRead {
				targets[catalog.Target.Node] = entry
			}
		}
	case "system":
	default:
		return nil, "", errors.New("unsupported mobile view")
	}

	if monitoringErr != nil {
		if len(targets) == 0 {
			return nil, "", viewError(monitoringErr)
		}
		notice = "Showing detailed container inventory. Published-only monitoring targets are unavailable."
	}

	result := make([]MobileViewTarget, 0, len(targets))
	for _, entry := range targets {
		result = append(result, entry)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Target.Node < result[j].Target.Node })

	return result, notice, nil
}

func (session *Session) LoadView(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	if request.View == "git-github-cancel" {
		session.clearGitHubReviewConnection(false)
		return MobileView{}, nil
	}
	if session.expired() {
		return MobileView{}, ErrSessionExpired
	}
	switch request.View {
	case "files", "file-content", "file-save", "git", "git-diff", "git-index", "git-history", "git-commit":
		return session.loadFilesGit(ctx, request)
	case "git-hosted-review":
		return session.loadHostedReview(ctx, request)
	case "git-github-start":
		return session.startGitHubReviewSignIn(ctx, request.ProviderClientID)
	case "git-github-complete":
		return session.finishGitHubReviewSignIn(ctx)
	case "system", "containers":
		return session.loadMonitoringView(ctx, request)
	case "container-detail":
		return session.loadContainerDetail(ctx, request)
	case "container-control":
		return session.controlContainer(ctx, request)
	default:
		return MobileView{}, errors.New("unsupported mobile view")
	}
}

func (session *Session) expired() bool {
	return !session.expiresAt.IsZero() && !time.Now().Before(session.expiresAt)
}

func viewError(err error) error {
	if errors.Is(err, remote.ErrMachineAdmissionRejected) {
		return errors.New("the network rejected this session. Sign in again")
	}
	if remote.IsAccessDenied(err) {
		return errors.New("the network denied access. Check your session and feature grants")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("the machine took too long to respond")
	}
	var status *remote.HTTPError
	if errors.As(err, &status) {
		switch status.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return errors.New("the network denied access. Check your session and feature grants")
		case http.StatusConflict:
			return errors.New("the machine or its permissions changed. Reload the machine list")
		}
	}
	return errors.New("could not load remote data. Check your connection and try again")
}

func (session *Session) readFeature(ctx context.Context, target contract.FeatureTarget, root, action string, payload, result any) error {
	if contract.FeatureAccess(action) != "read" {
		return errors.New("this view only supports read operations")
	}

	return session.executeFeature(ctx, target, root, action, payload, result)
}

func (session *Session) executeFeature(ctx context.Context, target contract.FeatureTarget, root, action string, payload, result any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	writing := contract.FeatureAccess(action) != "read"
	unknownWrite := errors.New("could not confirm the operation. Refresh the machine's current state before retrying")
	if action == "files.write" {
		unknownWrite = errors.New("could not confirm the save. Your edits are still here. Check the file on the machine before retrying")
	}

	deadline, _ := ctx.Deadline()
	request, err := remote.NewFeatureRequest(target, root, action, payload, deadline)
	if err != nil {
		return err
	}
	cancelRequest := func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer stop()

		_ = session.client.CancelFeature(cleanup, request.Reference())
	}

	operation, err := session.client.SubmitFeature(ctx, request)
	recoveringSubmit := err != nil
	if recoveringSubmit {
		var status *remote.HTTPError
		if !writing || errors.Is(err, remote.ErrMachineAdmissionRejected) || remote.IsAccessDenied(err) || errors.As(err, &status) {
			return viewError(err)
		}

		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		operation, err = session.client.CancelFeatureIntent(cleanup, request)
		stop()
		if err != nil || operation.Status == "queued" || operation.Status == "running" ||
			operation.Status == "cancelled" && !operation.CancelledBeforeDispatch {
			return unknownWrite
		}
	}

	finished := false
	defer func() {
		if !finished && !recoveringSubmit {
			cancelRequest()
		}
	}()

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		if operation.Request.Reference() != request.Reference() || operation.Request.Root != request.Root ||
			operation.Request.Action != request.Action || !operation.Request.Deadline.Equal(request.Deadline) {
			return errors.New("the broker returned a response for a different request")
		}
		switch operation.Status {
		case "success", "failure", "cancelled", "unknown":
			finished = true
			if operation.Result == nil || operation.Result.Status != operation.Status || operation.Result.Validate() != nil {
				return errors.New("the broker returned an invalid remote result")
			}
			if writing && operation.CancelledBeforeDispatch && operation.Status == "cancelled" &&
				operation.CancelRequested && operation.ReceiptOnly {
				return errors.New("the broker cancelled the operation before it could run")
			}
			if operation.Status != "success" || operation.ReceiptOnly {
				if writing && operation.Status == "unknown" && !operation.Reconciled {
					return unresolvedFeatureWrite(request)
				}
				if writing && (operation.Status == "unknown" || operation.ReceiptOnly) {
					return unknownWrite
				}
				if operation.Result.Error != "" {
					return errors.New(operation.Result.Error)
				}
				return errors.New("the remote operation did not complete")
			}
			if err := remote.Decode(operation.Result.Payload, result); err != nil {
				return errors.New("the machine returned unreadable data")
			}
			return nil
		case "queued", "running":
			if operation.Result != nil {
				return errors.New("the broker returned a result before the read finished")
			}
		default:
			return errors.New("the broker returned an invalid remote status")
		}

		select {
		case <-ctx.Done():
			if writing {
				return unknownWrite
			}
			return viewError(ctx.Err())
		case <-ticker.C:
			operation, err = session.client.FeatureStatus(ctx, request)
			if err != nil {
				if writing {
					return unknownWrite
				}
				return viewError(err)
			}
		}
	}
}

func unresolvedFeatureWrite(request contract.FeatureRequest) error {
	request.Nonce = ""
	request.Payload = nil
	metadata, err := json.Marshal(request)
	message := "the operation is still unresolved. Ask your network operator to reconcile it with dockpipe remote feature-reconcile before refreshing or retrying"
	if request.Action == "files.write" {
		message += ". Your unsaved edits are still here"
	}
	if err != nil {
		return errors.New(message)
	}

	return fmt.Errorf("%s. Operation metadata: %s", message, metadata)
}
