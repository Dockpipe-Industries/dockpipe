package workflowapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"dockpipe/src/lib/domain/browser"
)

func (client *Client) ExportBrowserScreenshot(ctx context.Context, session BrowserReference) (browser.ScreenshotExport, error) {
	view, err := client.BrowserAction(ctx, BrowserRequest{ID: session.ID, Command: browser.Command{Kind: "capture-export"}})
	if err != nil {
		return browser.ScreenshotExport{}, err
	}
	if !view.Ready || view.Screenshot == nil {
		return browser.ScreenshotExport{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}

	return *view.Screenshot, nil
}

func (client *Client) ReadBrowserScreenshot(ctx context.Context, session BrowserReference, input browser.ScreenshotRead) (browser.ScreenshotChunk, error) {
	view, err := client.BrowserAction(ctx, BrowserRequest{
		ID: session.ID, Command: browser.Command{Kind: "capture-read", ReadScreenshot: &input},
	})
	if err != nil {
		return browser.ScreenshotChunk{}, err
	}
	if !view.Ready || view.ScreenshotChunk == nil {
		return browser.ScreenshotChunk{}, &APIError{Status: http.StatusUnprocessableEntity, Message: view.Message}
	}

	return *view.ScreenshotChunk, nil
}

// DownloadBrowserScreenshot returns the original encoded PNG after verifying its digest.
func (client *Client) DownloadBrowserScreenshot(ctx context.Context, session BrowserReference, export browser.ScreenshotExport) ([]byte, error) {
	digest, err := hex.DecodeString(export.SHA256)
	if err != nil || len(digest) != sha256.Size || export.Size < 33 || export.Size > browser.MaxScreenshotBytes {
		return nil, &APIError{Status: http.StatusBadRequest, Message: "invalid screenshot export"}
	}

	data := make([]byte, 0, export.Size)
	for len(data) < export.Size {
		offset := len(data)
		input := browser.ScreenshotRead{SHA256: export.SHA256, Offset: offset}
		chunk, err := client.ReadBrowserScreenshot(ctx, session, input)
		if err != nil {
			return nil, err
		}
		if chunk.ScreenshotExport != export || chunk.Offset != offset ||
			len(chunk.Data) != min(browser.ScreenshotChunkBytes, export.Size-offset) {
			return nil, &APIError{Status: http.StatusBadGateway, Message: "browser screenshot chunk changed its identity or size"}
		}
		data = append(data, chunk.Data...)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != export.SHA256 {
		return nil, &APIError{Status: http.StatusBadGateway, Message: "browser screenshot failed its digest check"}
	}

	return data, nil
}
