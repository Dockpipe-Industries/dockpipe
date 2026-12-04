//go:build linux && (amd64 || arm64)

package browserrender

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"testing"
	"time"
)

type chromiumExpectation struct {
	method      string
	session     string
	params      map[string]any
	result      any
	failure     *engineCDPError
	beforeReply func()
	noReply     bool
}

func TestChromiumRendererUsesBoundedControlCommands(t *testing.T) {
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 16, 12))); err != nil {
		t.Fatal(err)
	}

	engine, protocolError := newChromiumPipeFixture(t, []chromiumExpectation{
		{method: "Browser.setDownloadBehavior", params: map[string]any{"behavior": "deny"}},
		{method: "Target.createTarget", result: map[string]any{"targetId": "target"}},
		{method: "Target.attachToTarget", result: map[string]any{"sessionId": "page"}},
		{method: "Emulation.setDeviceMetricsOverride", session: "page"},
		{method: "Page.navigate", session: "page", params: map[string]any{"url": "https://example.test/"}},
		{method: "Input.dispatchMouseEvent", session: "page", params: map[string]any{"type": "mousePressed"}},
		{method: "Input.dispatchMouseEvent", session: "page", params: map[string]any{"type": "mouseReleased"}},
		{method: "Input.insertText", session: "page", params: map[string]any{"text": "π"}},
		{method: "Input.dispatchKeyEvent", session: "page", params: map[string]any{"type": "keyDown", "key": "Enter", "text": "\r"}},
		{method: "Input.dispatchKeyEvent", session: "page", params: map[string]any{"type": "keyUp", "key": "Enter"}},
		{method: "Page.getNavigationHistory", session: "page", result: map[string]any{
			"currentIndex": 1, "entries": []map[string]int{{"id": 2}, {"id": 3}},
		}},
		{method: "Page.navigateToHistoryEntry", session: "page", params: map[string]any{"entryId": float64(2)}},
		{method: "Page.captureScreenshot", session: "page", failure: &engineCDPError{
			Code: -32000, Message: "Not attached to an active page",
		}},
		{method: "Page.captureScreenshot", session: "page", result: map[string]any{
			"data": base64.StdEncoding.EncodeToString(picture.Bytes()),
		}},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := engine.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"file:///etc/passwd", "https://user:password@example.test/", "https://example.test:01/"} {
		if err := engine.Navigate(ctx, address); err == nil {
			t.Fatalf("accepted navigation to %q", address)
		}
	}

	if err := engine.Navigate(ctx, "https://example.test/"); err != nil {
		t.Fatal(err)
	}

	for _, action := range []Action{
		{Kind: "tap", X: 7, Y: 3},
		{Kind: "text", Text: "π"},
		{Kind: "key", Key: "Enter"},
		{Kind: "back"},
	} {
		if err := engine.Input(ctx, action); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.Input(ctx, Action{Kind: "tap", X: 16, Y: 3}); err == nil {
		t.Fatal("accepted a click outside the viewport")
	}

	frame, err := engine.Capture(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(frame, picture.Bytes()) {
		t.Fatal("capture changed the PNG payload")
	}

	select {
	case err := <-protocolError:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func newChromiumPipeFixture(t *testing.T, expectations []chromiumExpectation) (*chromiumEngine, <-chan error) {
	t.Helper()

	fromController, toChromium, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	fromChromium, toController, err := os.Pipe()
	if err != nil {
		_ = fromController.Close()
		_ = toChromium.Close()
		t.Fatal(err)
	}

	engine := &chromiumEngine{
		control: newEngineCDP(toChromium, fromChromium),
		width:   16,
		height:  12,
		active:  make(chan struct{}, 1),
		stop: func() error {
			_ = fromController.Close()
			return toController.Close()
		},
	}
	t.Cleanup(func() { _ = engine.Close() })

	protocolError := make(chan error, 1)
	go func() {
		protocolError <- runChromiumPipeFixture(fromController, toController, expectations)
	}()

	return engine, protocolError
}

func runChromiumPipeFixture(input, output *os.File, expectations []chromiumExpectation) error {
	scanner := bufio.NewScanner(input)
	scanner.Split(splitCDPFrame)
	for _, expected := range expectations {
		if !scanner.Scan() {
			return fmt.Errorf("Chromium fixture did not receive %s", expected.method)
		}

		var request struct {
			ID        uint64         `json:"id"`
			Method    string         `json:"method"`
			SessionID string         `json:"sessionId"`
			Params    map[string]any `json:"params"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
			return err
		}
		if request.Method != expected.method || request.SessionID != expected.session {
			return fmt.Errorf("Chromium fixture received %s in %q, expected %s in %q",
				request.Method, request.SessionID, expected.method, expected.session)
		}
		for name, wanted := range expected.params {
			if request.Params[name] != wanted {
				return fmt.Errorf("Chromium %s parameter %s = %v, want %v",
					request.Method, name, request.Params[name], wanted)
			}
		}
		if expected.beforeReply != nil {
			expected.beforeReply()
		}
		if expected.noReply {
			continue
		}

		result := expected.result
		if result == nil {
			result = struct{}{}
		}
		reply := map[string]any{"id": request.ID, "sessionId": request.SessionID}
		if expected.failure != nil {
			reply["error"] = expected.failure
		} else {
			reply["result"] = result
		}

		response, err := json.Marshal(reply)
		if err != nil {
			return err
		}
		if _, err := output.Write(append(response, 0)); err != nil {
			return err
		}
	}

	return nil
}
