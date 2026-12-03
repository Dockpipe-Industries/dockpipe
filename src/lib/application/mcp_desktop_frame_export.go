package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	api "dockpipe/src/lib/sdk/workflowapi"
)

type mcpDesktopFrameExport struct {
	manifest api.DesktopFrameExport
	png      []byte
}

func (service *mcpDesktopViewers) exportFrame(ctx context.Context, input api.DesktopViewerRead) (api.DesktopViewerExport, error) {
	frame, err := service.snapshot(ctx, input)
	if err != nil {
		return api.DesktopViewerExport{}, err
	}
	result := api.DesktopViewerExport{DesktopViewerStatus: frame.DesktopViewerStatus}
	if len(frame.PNG) == 0 {
		return result, nil
	}
	if len(frame.PNG) > api.MaxDesktopFrameExportBytes {
		return api.DesktopViewerExport{}, &api.APIError{Status: http.StatusUnprocessableEntity, Message: "desktop frame exceeds its export limit"}
	}

	digest := sha256.Sum256(frame.PNG)
	export := api.DesktopFrameExport{
		Reference: input.Reference, Sequence: frame.Sequence, Width: frame.Width, Height: frame.Height,
		SHA256: hex.EncodeToString(digest[:]), Size: len(frame.PNG),
	}
	service.mutex.Lock()
	defer service.mutex.Unlock()

	viewer := service.viewers[input.Reference.ID]
	if viewer == nil || viewer.Reference() != input.Reference || viewer.Status().State != "running" {
		return api.DesktopViewerExport{}, mcpDesktopExportUnavailable()
	}
	if viewer.export.manifest.Sequence > frame.Sequence {
		return api.DesktopViewerExport{}, &api.APIError{Status: http.StatusConflict, Message: "a newer desktop frame was exported"}
	}

	viewer.export = mcpDesktopFrameExport{manifest: export, png: frame.PNG}
	result.Export = &export
	return result, nil
}

func (service *mcpDesktopViewers) readFrame(_ context.Context, input api.DesktopFrameRead) (api.DesktopFrameChunk, error) {
	service.mutex.Lock()
	defer service.mutex.Unlock()

	viewer := service.viewers[input.Reference.ID]
	if viewer == nil || viewer.Reference() != input.Reference || viewer.Status().State != "running" {
		return api.DesktopFrameChunk{}, mcpDesktopExportUnavailable()
	}
	export := viewer.export
	if export.manifest.Sequence != input.Sequence || export.manifest.SHA256 != input.SHA256 ||
		input.Offset < 0 || input.Offset >= len(export.png) {
		return api.DesktopFrameChunk{}, mcpDesktopExportUnavailable()
	}

	end := min(len(export.png), input.Offset+api.DesktopFrameChunkBytes)
	return api.DesktopFrameChunk{DesktopFrameExport: export.manifest, Offset: input.Offset, Data: export.png[input.Offset:end]}, nil
}

func mcpDesktopExportUnavailable() *api.APIError {
	return &api.APIError{Status: http.StatusNotFound, Message: "the desktop frame export is unavailable for this viewer"}
}
