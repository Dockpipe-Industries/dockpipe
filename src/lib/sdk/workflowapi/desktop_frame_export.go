package workflowapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	contract "dockpipe/src/lib/domain/remote"
)

const MaxDesktopFrameExportBytes = 2 << 20
const DesktopFrameChunkBytes = 16 << 10

type DesktopFrameExport struct {
	Reference contract.DesktopReference `json:"reference"`
	Sequence  uint64                    `json:"sequence"`
	Width     int                       `json:"width"`
	Height    int                       `json:"height"`
	SHA256    string                    `json:"sha256"`
	Size      int                       `json:"size"`
}

type DesktopViewerExport struct {
	DesktopViewerStatus
	Export *DesktopFrameExport `json:"export,omitempty"`
}

type DesktopFrameRead struct {
	Reference contract.DesktopReference `json:"reference"`
	Sequence  uint64                    `json:"sequence"`
	SHA256    string                    `json:"sha256"`
	Offset    int                       `json:"offset"`
}

type DesktopFrameChunk struct {
	DesktopFrameExport
	Offset int    `json:"offset"`
	Data   []byte `json:"data"`
}

func (client *Client) ExportDesktopViewerFrame(ctx context.Context, input DesktopViewerRead) (DesktopViewerExport, error) {
	var result DesktopViewerExport
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.desktop.viewer.snapshot.export", input, &result)
	return result, err
}

func (client *Client) ReadDesktopViewerFrame(ctx context.Context, input DesktopFrameRead) (DesktopFrameChunk, error) {
	var chunk DesktopFrameChunk
	err := client.call(ctx, http.MethodPost, "/capabilities/dockpipe.desktop.viewer.snapshot.read", input, &chunk)
	return chunk, err
}

// DownloadDesktopViewerFrame returns the authorized PNG after verifying its digest.
func (client *Client) DownloadDesktopViewerFrame(ctx context.Context, export DesktopFrameExport) ([]byte, error) {
	digest, err := hex.DecodeString(export.SHA256)
	if err != nil || len(digest) != sha256.Size || export.Reference.Validate() != nil ||
		export.Sequence == 0 || export.Size < 33 || export.Size > MaxDesktopFrameExportBytes {
		return nil, &APIError{Status: http.StatusBadRequest, Message: "invalid desktop frame export"}
	}

	png := make([]byte, 0, export.Size)
	for len(png) < export.Size {
		offset := len(png)
		input := DesktopFrameRead{Reference: export.Reference, Sequence: export.Sequence, SHA256: export.SHA256, Offset: offset}
		chunk, err := client.ReadDesktopViewerFrame(ctx, input)
		if err != nil {
			return nil, err
		}
		if chunk.DesktopFrameExport != export || chunk.Offset != offset ||
			len(chunk.Data) != min(DesktopFrameChunkBytes, export.Size-offset) {
			return nil, &APIError{Status: http.StatusBadGateway, Message: "desktop frame chunk changed its identity or size"}
		}
		png = append(png, chunk.Data...)
	}

	sum := sha256.Sum256(png)
	if hex.EncodeToString(sum[:]) != export.SHA256 {
		return nil, &APIError{Status: http.StatusBadGateway, Message: "desktop frame failed its digest check"}
	}

	return png, nil
}
