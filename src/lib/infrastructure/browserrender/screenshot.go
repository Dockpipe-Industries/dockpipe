package browserrender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image/png"

	"dockpipe/src/lib/domain/browser"
)

type rendererScreenshot struct {
	export browser.ScreenshotExport
	data   []byte
}

func (screenshot *rendererScreenshot) capture(ctx context.Context, engine Engine, width, height int) View {
	data, err := engine.Capture(ctx)
	if err != nil || len(data) > browser.MaxScreenshotBytes || !validScreenshotPrefix(data, width, height) {
		return View{Message: "The browser could not export the active tab as PNG."}
	}

	digest := sha256.Sum256(data)
	screenshot.export = browser.ScreenshotExport{SHA256: hex.EncodeToString(digest[:]), Size: len(data), Width: width, Height: height}
	screenshot.data = data

	return View{Ready: true, Screenshot: &screenshot.export}
}

func (screenshot rendererScreenshot) read(input *browser.ScreenshotRead) View {
	if input == nil || len(screenshot.data) == 0 || input.SHA256 != screenshot.export.SHA256 ||
		input.Offset < 0 || input.Offset >= len(screenshot.data) {
		return View{Message: "The screenshot export or requested offset is unavailable in this session."}
	}

	end := min(len(screenshot.data), input.Offset+browser.ScreenshotChunkBytes)
	return View{Ready: true, ScreenshotChunk: &browser.ScreenshotChunk{
		ScreenshotExport: screenshot.export, Offset: input.Offset, Data: screenshot.data[input.Offset:end],
	}}
}

func validScreenshotResult(command Command, view View) bool {
	switch {
	case view.Screenshot != nil:
		return command.Kind == "capture-export" && view.Ready && view.ScreenshotChunk == nil &&
			len(view.Image) == 0 && validScreenshotExport(*view.Screenshot)
	case view.ScreenshotChunk != nil:
		chunk := view.ScreenshotChunk
		input := command.ReadScreenshot
		return command.Kind == "capture-read" && view.Ready && input != nil && len(view.Image) == 0 &&
			validScreenshotExport(chunk.ScreenshotExport) && chunk.SHA256 == input.SHA256 &&
			chunk.Offset == input.Offset && chunk.Offset >= 0 && chunk.Offset < chunk.Size &&
			len(chunk.Data) == min(browser.ScreenshotChunkBytes, chunk.Size-chunk.Offset) &&
			(chunk.Offset != 0 || validScreenshotPrefix(chunk.Data, chunk.Width, chunk.Height))
	default:
		return !view.Ready || (command.Kind != "capture-export" && command.Kind != "capture-read")
	}
}

func validScreenshotExport(export browser.ScreenshotExport) bool {
	if len(export.SHA256) != sha256.Size*2 || export.Size < 33 || export.Size > browser.MaxScreenshotBytes ||
		export.Width < 1 || export.Width > maxViewportWidth || export.Height < 1 || export.Height > maxViewportHeight {
		return false
	}
	_, err := hex.DecodeString(export.SHA256)
	return err == nil
}

func validScreenshotPrefix(data []byte, width, height int) bool {
	image, err := png.DecodeConfig(bytes.NewReader(data))
	return err == nil && image.Width == width && image.Height == height
}
