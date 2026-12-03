package application

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"net/http"
	"slices"
	"sync"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/desktopviewer"
	api "dockpipe/src/lib/sdk/workflowapi"
)

type mcpDesktopViewers struct {
	ctx     context.Context
	state   string
	mutex   sync.Mutex
	viewers map[string]*mcpDesktopViewerSession
}

type mcpDesktopViewerSession struct {
	*desktopviewer.Viewer
	provider   contract.DesktopProvider
	mode       string
	checkScope func() error
	export     mcpDesktopFrameExport
}

func registerMCPDesktopViewer(ctx context.Context, registry workflowapi.Capabilities, state string) error {
	service := &mcpDesktopViewers{ctx: ctx, state: state, viewers: make(map[string]*mcpDesktopViewerSession)}
	if err := workflowapi.Register(registry, "dockpipe.desktop.viewer.open", "Open a granted native desktop for view or control using the captured provider and epoch.", service.open); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.desktop.viewer.status", "Read the state of the exact native desktop viewer.", service.status); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.desktop.viewer.list",
		"List active native desktop viewers for reconnect under the current desktop grants.", service.list); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.desktop.viewer.snapshot", "Read a new PNG frame from the verified native desktop stream. Use after and optional wait_ms to wait for the next frame.", service.snapshot, "png"); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.desktop.viewer.snapshot.export",
		"Retain one native desktop PNG and return its sequence, size and digest.", service.exportFrame); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.desktop.viewer.snapshot.read",
		"Read a bounded chunk of an exported frame from the exact live desktop viewer.", service.readFrame); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.desktop.viewer.input", "Send an ordered input batch to a granted desktop control session.", service.input); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.desktop.viewer.release_input", "Release held keys and buttons in the exact control session.", service.releaseInput); err != nil {
		return err
	}
	return workflowapi.Register(registry, "dockpipe.desktop.viewer.close", "Close the viewer and request cleanup of the exact broker session.", service.close)
}

func (service *mcpDesktopViewers) open(ctx context.Context, input api.DesktopViewerOpen) (api.DesktopViewerStatus, error) {
	mode := input.Mode
	if mode == "" {
		mode = "view"
	}
	if mode != "view" && mode != "control" {
		return api.DesktopViewerStatus{}, &api.APIError{Status: http.StatusBadRequest, Message: "desktop mode must be view or control"}
	}
	client, err := remotecmd.OpenScopedClient(service.state)
	if err != nil {
		return api.DesktopViewerStatus{}, err
	}
	owned := false
	defer func() {
		if !owned {
			client.HTTP.CloseIdleConnections()
		}
	}()
	targets, err := desktopviewer.Targets(ctx, client)
	if err != nil {
		return api.DesktopViewerStatus{}, err
	}
	selected := slices.IndexFunc(targets, func(target desktopviewer.Target) bool {
		return target.Target == input.Target && target.Provider == input.Provider && target.Epoch == input.Epoch
	})
	if selected < 0 || mode == "control" && !targets[selected].Input {
		return api.DesktopViewerStatus{}, deniedMCPAction()
	}

	service.mutex.Lock()
	defer service.mutex.Unlock()
	if len(service.viewers) >= contract.MaxDesktopSessions {
		for id, viewer := range service.viewers {
			select {
			case <-viewer.Done():
				delete(service.viewers, id)
			default:
			}
		}
	}
	if len(service.viewers) >= contract.MaxDesktopSessions || service.ctx.Err() != nil {
		return api.DesktopViewerStatus{}, &api.APIError{Status: http.StatusServiceUnavailable, Message: "desktop viewer service is unavailable"}
	}
	native, err := desktopviewer.Start(service.ctx, client, targets[selected], mode, time.Time{})
	if err != nil {
		return api.DesktopViewerStatus{}, err
	}
	viewer := &mcpDesktopViewerSession{Viewer: native, provider: targets[selected].Provider, mode: mode, checkScope: client.CheckScopedSession}
	service.viewers[viewer.Reference().ID] = viewer
	owned = true
	go func() {
		<-viewer.Done()
		service.mutex.Lock()
		viewer.export = mcpDesktopFrameExport{}
		service.mutex.Unlock()
		client.HTTP.CloseIdleConnections()
	}()
	return mcpDesktopViewerStatus(viewer), nil
}

func (service *mcpDesktopViewers) lookup(reference contract.DesktopReference) (*mcpDesktopViewerSession, error) {
	service.mutex.Lock()
	viewer := service.viewers[reference.ID]
	service.mutex.Unlock()
	if viewer == nil || viewer.Reference() != reference {
		return nil, &api.APIError{Status: http.StatusNotFound, Message: "desktop viewer not found"}
	}
	return viewer, nil
}

func mcpDesktopViewerStatus(viewer *mcpDesktopViewerSession) api.DesktopViewerStatus {
	status := viewer.Status()
	return api.DesktopViewerStatus{Reference: viewer.Reference(), State: status.State, Message: status.Message, Control: status.Control}
}

func (service *mcpDesktopViewers) status(_ context.Context, reference contract.DesktopReference) (api.DesktopViewerStatus, error) {
	viewer, err := service.lookup(reference)
	if err != nil {
		return api.DesktopViewerStatus{}, err
	}
	return mcpDesktopViewerStatus(viewer), nil
}

func (service *mcpDesktopViewers) snapshot(ctx context.Context, input api.DesktopViewerRead) (api.DesktopViewerFrame, error) {
	if input.WaitMS < 0 || input.WaitMS > 5000 {
		return api.DesktopViewerFrame{}, &api.APIError{Status: http.StatusBadRequest, Message: "wait_ms must be between 0 and 5000"}
	}
	viewer, err := service.lookup(input.Reference)
	if err != nil {
		return api.DesktopViewerFrame{}, err
	}
	var frame desktopviewer.Frame
	if input.WaitMS == 0 {
		frame = viewer.FrameAfter(input.After)
	} else {
		wait, cancel := context.WithTimeout(ctx, time.Duration(input.WaitMS)*time.Millisecond)
		defer cancel()
		frame, err = viewer.WaitFrameAfter(wait, input.After)
		if ctx.Err() != nil {
			return api.DesktopViewerFrame{}, ctx.Err()
		}
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return api.DesktopViewerFrame{}, err
		}
	}
	status := mcpDesktopViewerStatus(viewer)
	if frame.Sequence == 0 || status.State != "running" {
		return api.DesktopViewerFrame{DesktopViewerStatus: status}, nil
	}
	encoded, err := encodeMCPDesktopFrame(status, frame)
	if err != nil {
		return api.DesktopViewerFrame{}, err
	}
	status = mcpDesktopViewerStatus(viewer)
	if status.State != "running" {
		return api.DesktopViewerFrame{DesktopViewerStatus: status}, nil
	}
	return encoded, nil
}

func encodeMCPDesktopFrame(status api.DesktopViewerStatus, frame desktopviewer.Frame) (api.DesktopViewerFrame, error) {
	pixels := &image.RGBA{Pix: frame.Pixels, Stride: frame.Width * 4, Rect: image.Rect(0, 0, frame.Width, frame.Height)}
	var output bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&output, pixels); err != nil {
		return api.DesktopViewerFrame{}, err
	}
	return api.DesktopViewerFrame{DesktopViewerStatus: status, Sequence: frame.Sequence, Width: frame.Width, Height: frame.Height, PNG: output.Bytes()}, nil
}

func (service *mcpDesktopViewers) input(_ context.Context, request api.DesktopViewerInput) (api.DesktopViewerStatus, error) {
	viewer, err := service.lookup(request.Reference)
	if err != nil {
		return api.DesktopViewerStatus{}, err
	}
	if err := viewer.SendInput(request.Events); err != nil {
		return api.DesktopViewerStatus{}, err
	}
	return mcpDesktopViewerStatus(viewer), nil
}

func (service *mcpDesktopViewers) releaseInput(_ context.Context, reference contract.DesktopReference) (api.DesktopViewerStatus, error) {
	viewer, err := service.lookup(reference)
	if err != nil {
		return api.DesktopViewerStatus{}, err
	}
	if err := viewer.ReleaseInput(); err != nil {
		return api.DesktopViewerStatus{}, err
	}
	return mcpDesktopViewerStatus(viewer), nil
}

func (service *mcpDesktopViewers) close(_ context.Context, reference contract.DesktopReference) (api.DesktopViewerStatus, error) {
	viewer, err := service.lookup(reference)
	if err != nil {
		return api.DesktopViewerStatus{}, err
	}
	viewer.Close()
	return mcpDesktopViewerStatus(viewer), nil
}
