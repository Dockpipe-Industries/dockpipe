//go:build linux && (amd64 || arm64)

package browserrender

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"math"
	"sync"
	"time"
	"unicode/utf8"

	"dockpipe/src/lib/domain/browser"
)

type chromiumEngine struct {
	control   *engineCDP
	sessionID string
	tabs      []chromiumTab
	activeTab uint64
	nextTab   uint64
	semantic  chromiumSemanticState
	width     int
	height    int
	active    chan struct{}
	stop      func() error
	closeOnce sync.Once
	closeErr  error
}

func (engine *chromiumEngine) initialize(ctx context.Context) error {
	if err := engine.control.request(ctx, "", "Browser.setDownloadBehavior", map[string]string{
		"behavior": "deny",
	}, nil); err != nil {
		return err
	}

	tab, err := engine.createTab(ctx)
	if err != nil {
		return err
	}
	engine.tabs = append(engine.tabs, tab)
	engine.activeTab, engine.sessionID = tab.id, tab.session
	return nil
}

func (engine *chromiumEngine) setViewport(ctx context.Context, width, height int) error {
	return engine.setTabViewport(ctx, engine.sessionID, width, height)
}

func (engine *chromiumEngine) setTabViewport(ctx context.Context, session string, width, height int) error {
	return engine.control.request(ctx, session, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             width,
		"height":            height,
		"deviceScaleFactor": 1,
		"mobile":            false,
	}, nil)
}

func (engine *chromiumEngine) Resize(ctx context.Context, width, height int) error {
	return engine.operate(ctx, func(ctx context.Context) error {
		if err := engine.setViewport(ctx, width, height); err != nil {
			restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()

			restoreErr := engine.setViewport(restoreCtx, engine.width, engine.height)
			if restoreErr != nil {
				return errors.Join(errRendererViewportLost, err, restoreErr)
			}
			return err
		}

		engine.width, engine.height = width, height
		return nil
	})
}

func (engine *chromiumEngine) EditingHint(ctx context.Context) string {
	// Only return an input category. Page content and field values stay on the worker.
	const expression = `(() => {
		let element = document.activeElement;
		for (let depth = 0; element && depth < 8; depth++) {
			const child = element.shadowRoot?.activeElement ?? element.contentDocument?.activeElement;
			if (!child) break;
			element = child;
		}
		if (!element || element.disabled || element.readOnly) return "none";
		if (element.tagName === "TEXTAREA" || element.isContentEditable) return "text";
		if (element.tagName !== "INPUT") return "none";
		if (element.type === "password") return "password";
		return ["text", "search", "email", "url", "tel", "number"].includes(element.type) ? "text" : "none";
	})()`

	var reply struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	err := engine.operate(ctx, func(ctx context.Context) error {
		return engine.request(ctx, "Runtime.evaluate", map[string]any{
			"expression": expression, "returnByValue": true, "throwOnSideEffect": true,
		}, &reply)
	})
	if err != nil {
		return ""
	}

	switch reply.Result.Value {
	case "text", "password", "none":
		return reply.Result.Value
	default:
		return ""
	}
}

func (engine *chromiumEngine) request(ctx context.Context, method string, params, result any) error {
	return engine.control.request(ctx, engine.sessionID, method, params, result)
}

const chromiumCleanupTimeout = time.Second

// acquireResource runs under the engine operation lock. After a canceled wait
// the next command must not discard a reply carrying an unowned resource.
func (engine *chromiumEngine) acquireResource(ctx context.Context, sessionID, method string, params, result any, release func(context.Context) error) error {
	id, err := engine.control.sendRequest(ctx, sessionID, method, params)
	if err != nil {
		return err
	}

	response, err := engine.control.waitResponse(ctx, id, sessionID)
	if err == nil && ctx.Err() == nil {
		decodeErr := response.decode(method, result)
		if decodeErr != nil && response.Error == nil {
			return errors.Join(decodeErr, engine.Close())
		}
		return decodeErr
	}

	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), chromiumCleanupTimeout)
	defer cancel()

	var cleanupErr error
	if err == nil {
		err = ctx.Err()
	} else {
		response, cleanupErr = engine.control.waitResponse(cleanup, id, sessionID)
	}
	if cleanupErr == nil && response.Error == nil {
		cleanupErr = response.decode(method, result)
		if cleanupErr == nil {
			cleanupErr = release(cleanup)
		}
	}
	if cleanupErr != nil {
		return errors.Join(err, fmt.Errorf("could not reconcile Chromium %s: %w", method, cleanupErr), engine.Close())
	}
	return err
}

func (engine *chromiumEngine) operate(ctx context.Context, operation func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, engineOperationTimeout)
	defer cancel()

	select {
	case engine.active <- struct{}{}:
		defer func() { <-engine.active }()
	case <-ctx.Done():
		return ctx.Err()
	case <-engine.control.done:
		return errors.New("the Chromium renderer is closed")
	}

	// The lock and control closure can become ready together.
	select {
	case <-engine.control.done:
		return errors.New("the Chromium renderer is closed")
	default:
	}
	return operation(ctx)
}

func (engine *chromiumEngine) Navigate(ctx context.Context, value string) error {
	if !validAddress(value) {
		return errors.New("browser navigation requires a valid HTTP or HTTPS URL without user information")
	}

	return engine.operate(ctx, func(ctx context.Context) error {
		engine.semantic.elements = nil
		var navigation struct {
			ErrorText  string `json:"errorText"`
			IsDownload bool   `json:"isDownload"`
		}
		if err := engine.request(ctx, "Page.navigate", map[string]string{"url": value}, &navigation); err != nil {
			return err
		}
		if navigation.IsDownload {
			return errors.New("downloads are disabled in the Chromium renderer")
		}
		if navigation.ErrorText != "" {
			return errors.New("could not load the requested page in Chromium")
		}

		return nil
	})
}

func (engine *chromiumEngine) Capture(ctx context.Context) ([]byte, error) {
	var pngBytes []byte
	err := engine.operate(ctx, func(ctx context.Context) error {
		var screenshot struct {
			Data string `json:"data"`
		}
		if err := engine.captureSurface(ctx, &screenshot); err != nil {
			return err
		}
		if len(screenshot.Data) > base64.StdEncoding.EncodedLen(MaxCaptureBytes) {
			return errors.New("the Chromium screenshot exceeds the renderer frame limit")
		}

		var err error
		pngBytes, err = base64.StdEncoding.DecodeString(screenshot.Data)
		if err != nil || len(pngBytes) == 0 || len(pngBytes) > MaxCaptureBytes {
			return errors.New("the screenshot returned by Chromium is empty, invalid or too large")
		}
		size, err := png.DecodeConfig(bytes.NewReader(pngBytes))
		if err != nil || size.Width != engine.width || size.Height != engine.height {
			return errors.New("the Chromium screenshot does not match the renderer viewport")
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return pngBytes, nil
}

func (engine *chromiumEngine) captureSurface(ctx context.Context, result any) error {
	const attempts = 5
	params := map[string]any{
		"format":                "png",
		"fromSurface":           true,
		"captureBeyondViewport": false,
	}

	for attempt := 1; ; attempt++ {
		err := engine.request(ctx, "Page.captureScreenshot", params, result)
		var failure *engineCDPError
		if attempt == attempts || !errors.As(err, &failure) ||
			failure.Code != -32000 || failure.Message != "Not attached to an active page" {
			return err
		}

		// Chromium can commit a cross-process navigation before the new
		// renderer has an active capture surface.
		delay := time.NewTimer(75 * time.Millisecond)
		select {
		case <-delay.C:
		case <-ctx.Done():
			delay.Stop()
			return ctx.Err()
		}
	}
}

func (engine *chromiumEngine) Input(ctx context.Context, action Action) error {
	return engine.operate(ctx, func(ctx context.Context) error {
		if err := engine.validateAction(action); err != nil {
			return err
		}

		engine.semantic.elements = nil

		switch action.Kind {
		case "tap":
			params := map[string]any{
				"x": action.X, "y": action.Y, "button": "left", "clickCount": 1,
			}
			return engine.pressAndRelease(ctx, "Input.dispatchMouseEvent", params, "mousePressed", "mouseReleased")
		case "scroll":
			return engine.request(ctx, "Input.dispatchMouseEvent", map[string]any{
				"type": "mouseWheel", "x": action.X, "y": action.Y,
				"deltaX": action.DeltaX, "deltaY": action.DeltaY,
			}, nil)
		case "key":
			code := engineKeys[action.Key]
			params := map[string]any{"key": action.Key, "code": action.Key, "windowsVirtualKeyCode": code}
			if action.Key == "Enter" {
				params["text"] = "\r"
				return engine.pressAndRelease(ctx, "Input.dispatchKeyEvent", params, "keyDown", "keyUp")
			}
			return engine.pressAndRelease(ctx, "Input.dispatchKeyEvent", params, "rawKeyDown", "keyUp")
		case "text":
			return engine.request(ctx, "Input.insertText", map[string]string{"text": action.Text}, nil)
		case "reload":
			return engine.request(ctx, "Page.reload", nil, nil)
		case "stop":
			return engine.request(ctx, "Page.stopLoading", nil, nil)
		case "back":
			return engine.moveHistory(ctx, -1)
		case "forward":
			return engine.moveHistory(ctx, 1)
		default:
			return fmt.Errorf("unsupported Chromium renderer input")
		}
	})
}

type chromiumHistory struct {
	CurrentIndex int `json:"currentIndex"`
	Entries      []struct {
		ID  int    `json:"id"`
		URL string `json:"url"`
	} `json:"entries"`
}

func (engine *chromiumEngine) history(ctx context.Context) (chromiumHistory, error) {
	var history chromiumHistory
	err := engine.request(ctx, "Page.getNavigationHistory", nil, &history)
	return history, err
}

func (engine *chromiumEngine) Navigation(ctx context.Context) (browser.NavigationState, error) {
	var state browser.NavigationState
	err := engine.operate(ctx, func(ctx context.Context) error {
		history, err := engine.history(ctx)
		if err != nil {
			return err
		}
		index := history.CurrentIndex
		if index < 0 || index >= len(history.Entries) {
			return nil
		}
		address := history.Entries[index].URL
		if validAddress(address) {
			state.Address = address
		}
		state.CanGoBack = index > 0
		state.CanGoForward = index+1 < len(history.Entries)
		return nil
	})
	return state, err
}

func (engine *chromiumEngine) NavigationHistory(ctx context.Context, cursor string) (browser.NavigationHistory, error) {
	var state browser.NavigationHistory
	err := engine.operate(ctx, func(ctx context.Context) error {
		history, err := engine.history(ctx)
		if err != nil {
			return err
		}
		state, err = history.publicHistory(engine.sessionID, cursor)
		return err
	})
	return state, err
}

func (history chromiumHistory) publicHistory(session, cursor string) (browser.NavigationHistory, error) {
	state := browser.NavigationHistory{Entries: []browser.NavigationHistoryEntry{}}
	index := history.CurrentIndex
	count := len(history.Entries)
	if index < 0 || index >= count {
		if cursor != "" {
			return state, errStaleHistoryCursor
		}
		return state, nil
	}

	const limit = browser.MaxNavigationHistoryEntries
	start := min(max(0, index-limit/2), max(0, count-limit))
	end := min(count, start+limit)
	if cursor != "" || start > 0 || end < count {
		// The renderer session ID binds the cursor to the selected tab. The
		// complete history and current position make a changed history stale.
		encoded, err := json.Marshal(history)
		if err != nil {
			return state, err
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(append([]byte(session+"\x00"), encoded...)))
		if cursor != "" {
			requested, direction, boundary, ok := parseHistoryCursor(cursor)
			if !ok || requested != digest || boundary >= count {
				return state, errStaleHistoryCursor
			}
			if direction == "before" {
				start, end = max(0, boundary-limit), boundary
			} else {
				start, end = boundary, min(count, boundary+limit)
			}
		}
		if start > 0 {
			state.Before = fmt.Sprintf("%s:before:%d", digest, start)
		}
		if end < count {
			state.After = fmt.Sprintf("%s:after:%d", digest, end)
		}
	}
	state.Truncated = state.Before != "" || state.After != ""
	for position := start; position < end; position++ {
		address := history.Entries[position].URL
		if validAddress(address) {
			state.Entries = append(state.Entries, browser.NavigationHistoryEntry{Address: address, Offset: position - index})
		}
	}
	return state, nil
}

func (engine *chromiumEngine) Location(ctx context.Context) (string, error) {
	state, err := engine.Navigation(ctx)
	return state.Address, err
}

func (engine *chromiumEngine) validateAction(action Action) error {
	switch action.Kind {
	case "tap", "scroll":
		if !finite(action.X) || !finite(action.Y) ||
			action.X < 0 || action.X >= float64(engine.width) ||
			action.Y < 0 || action.Y >= float64(engine.height) {
			return errors.New("browser input position is outside the viewport")
		}
		if action.Kind == "scroll" && (!finite(action.DeltaX) || !finite(action.DeltaY) ||
			math.Abs(action.DeltaX) > maxViewportWidth || math.Abs(action.DeltaY) > maxViewportHeight) {
			return errors.New("browser scroll distance exceeds the allowed input range")
		}
	case "key":
		if _, supported := engineKeys[action.Key]; !supported {
			return errors.New("browser key is unsupported")
		}
	case "text":
		if action.Text == "" || len(action.Text) > 4096 || !utf8.ValidString(action.Text) {
			return errors.New("browser text input must be valid UTF-8 with 1 to 4096 bytes")
		}
	case "back", "forward", "reload", "stop":
	default:
		return errors.New("browser input action is unsupported")
	}

	return nil
}

var engineKeys = map[string]int{
	"Backspace": 8, "Tab": 9, "Enter": 13, "Escape": 27,
	"End": 35, "Home": 36, "ArrowLeft": 37, "ArrowUp": 38,
	"ArrowRight": 39, "ArrowDown": 40, "Delete": 46,
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func (engine *chromiumEngine) pressAndRelease(ctx context.Context, method string, params map[string]any, press, release string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	params["type"] = press
	pressErr := engine.request(ctx, method, params, nil)

	params["type"] = release
	delete(params, "text")
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()

	return errors.Join(pressErr, engine.request(releaseCtx, method, params, nil))
}

func (engine *chromiumEngine) moveHistory(ctx context.Context, offset int) error {
	history, err := engine.history(ctx)
	if err != nil {
		return err
	}

	position := history.CurrentIndex + offset
	if position < 0 || position >= len(history.Entries) {
		return nil
	}

	return engine.request(ctx, "Page.navigateToHistoryEntry", map[string]int{
		"entryId": history.Entries[position].ID,
	}, nil)
}

func (engine *chromiumEngine) Close() error {
	engine.closeOnce.Do(func() {
		engine.control.close()
		engine.closeErr = engine.stop()
	})

	return engine.closeErr
}
