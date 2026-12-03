//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"encoding/json"
	"errors"

	"dockpipe/src/lib/domain/browser"
)

func (engine *chromiumEngine) FindText(ctx context.Context, options browser.FindOptions) (browser.FindResult, error) {
	var result browser.FindResult
	err := engine.operate(ctx, func(ctx context.Context) error {
		document, err := engine.document(ctx)
		if err != nil {
			return err
		}

		var world struct {
			ID int `json:"executionContextId"`
		}
		params := map[string]string{"frameId": document.Frame, "worldName": "dockpipe-browser-find"}
		if err := engine.request(ctx, "Page.createIsolatedWorld", params, &world); err != nil {
			return err
		}
		if world.ID <= 0 {
			return errors.New("Chromium did not create a document search world")
		}

		// Keep caller input in protocol arguments. The isolated world protects
		// the native search method from page scripts redefining window.find.
		const findText = `function(text, caseSensitive, backwards) {
			return window.find(text, caseSensitive, backwards, true, false, false, false);
		}`
		arguments := []map[string]any{
			{"value": options.Text}, {"value": options.CaseSensitive}, {"value": options.Backwards},
		}
		var response struct {
			Result struct {
				Value *bool `json:"value"`
			} `json:"result"`
			Exception json.RawMessage `json:"exceptionDetails"`
		}
		if err := engine.request(ctx, "Runtime.callFunctionOn", map[string]any{
			"functionDeclaration": findText, "executionContextId": world.ID,
			"arguments": arguments, "returnByValue": true,
		}, &response); err != nil {
			return err
		}
		if response.Result.Value == nil || len(response.Exception) != 0 {
			return errors.New("Chromium did not return a find result")
		}

		current, err := engine.document(ctx)
		if err != nil || current != document {
			return errors.New("the active browser document changed during find")
		}
		result.Matched = *response.Result.Value
		return nil
	})

	return result, err
}
