//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"errors"
	"testing"
	"time"

	"dockpipe/src/lib/domain/browser"
)

func TestChromiumPrintClosesStreamReturnedAfterCancellation(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	printCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	engine, wire := newChromiumPipeFixture(t, []chromiumExpectation{
		{method: "Page.printToPDF", session: "page", beforeReply: cancel, result: map[string]string{"stream": "late"}},
		{method: "IO.close", session: "page", params: map[string]any{"handle": "late"}},
		{method: "Page.printToPDF", session: "page", result: map[string]string{"stream": "next"}},
		{method: "IO.read", session: "page", params: map[string]any{"handle": "next"}, result: map[string]any{"data": "pdf", "eof": true}},
		{method: "IO.close", session: "page", params: map[string]any{"handle": "next"}},
	})
	engine.sessionID = "page"

	data, err := engine.PrintPDF(printCtx, browser.PrintOptions{})
	if !errors.Is(err, context.Canceled) || len(data) != 0 {
		t.Fatalf("canceled print returned %q, %v", data, err)
	}
	data, err = engine.PrintPDF(ctx, browser.PrintOptions{})
	if err != nil || string(data) != "pdf" {
		t.Fatalf("next print returned %q, %v", data, err)
	}
	if err := <-wire; err != nil {
		t.Fatal(err)
	}
}

func TestChromiumTabOpenClosesTargetReturnedAfterCancellation(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	openCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	engine, wire := newChromiumPipeFixture(t, []chromiumExpectation{
		{method: "Target.createTarget", beforeReply: cancel, result: map[string]string{"targetId": "late"}},
		{method: "Target.closeTarget", params: map[string]any{"targetId": "late"}, result: map[string]bool{"success": true}},
		{method: "Target.createTarget", result: map[string]string{"targetId": "next"}},
		{method: "Target.attachToTarget", params: map[string]any{"targetId": "next"}, result: map[string]string{"sessionId": "page"}},
		{method: "Emulation.setDeviceMetricsOverride", session: "page"},
		{method: "Target.getTargetInfo", params: map[string]any{"targetId": "next"}},
	})

	if _, err := engine.Tabs(openCtx, "tab-open", 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled tab open returned %v", err)
	}
	state, err := engine.Tabs(ctx, "tab-open", 0)
	if err != nil || state.ActiveTabID != 1 || len(state.Tabs) != 1 || state.Tabs[0].ID != 1 {
		t.Fatalf("next tab open returned %+v, %v", state, err)
	}
	if err := <-wire; err != nil {
		t.Fatal(err)
	}
}

func TestChromiumTabOpenClosesRendererWhenTargetCannotBeReconciled(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	openCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	engine, wire := newChromiumPipeFixture(t, []chromiumExpectation{
		{method: "Target.createTarget", beforeReply: cancel, noReply: true},
	})
	if _, err := engine.Tabs(openCtx, "tab-open", 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled tab open returned %v", err)
	}
	select {
	case <-engine.control.done:
	default:
		t.Fatal("the renderer remained available with an unaccounted target")
	}
	if _, err := engine.Tabs(ctx, "tab-list", 0); err == nil {
		t.Fatal("a closed renderer returned a tab list")
	}
	if err := <-wire; err != nil {
		t.Fatal(err)
	}
}

func TestChromiumReconcilesTabWhenCloseResponseIsLost(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		active bool
		live   bool
	}{
		{name: "missing active target", active: true},
		{name: "missing inactive target"},
		{name: "live active target", active: true, live: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			closeCtx, cancel := context.WithCancel(ctx)
			defer cancel()

			remaining := chromiumTab{id: 1, target: "first", session: "page-one"}
			closing := chromiumTab{id: 2, target: "second", session: "page-two"}
			var expected []chromiumExpectation
			if scenario.active {
				expected = append(expected,
					chromiumExpectation{method: "Emulation.setDeviceMetricsOverride", session: remaining.session},
					chromiumExpectation{method: "Target.activateTarget", params: map[string]any{"targetId": remaining.target}},
				)
			}
			expected = append(expected, chromiumExpectation{
				method: "Target.closeTarget", params: map[string]any{"targetId": closing.target}, beforeReply: cancel, noReply: true,
			})
			probe := chromiumExpectation{method: "Target.getTargetInfo", params: map[string]any{"targetId": closing.target}}
			if scenario.live {
				probe.result = map[string]any{"targetInfo": map[string]string{"targetId": closing.target}}
			} else {
				probe.failure = &engineCDPError{Code: -32602, Message: "No target with given id found"}
			}
			expected = append(expected, probe)
			if scenario.live && scenario.active {
				expected = append(expected,
					chromiumExpectation{method: "Emulation.setDeviceMetricsOverride", session: closing.session},
					chromiumExpectation{method: "Target.activateTarget", params: map[string]any{"targetId": closing.target}},
				)
			}
			expected = append(expected, chromiumExpectation{method: "Target.getTargetInfo", params: map[string]any{"targetId": remaining.target}})
			if scenario.live {
				expected = append(expected, chromiumExpectation{method: "Target.getTargetInfo", params: map[string]any{"targetId": closing.target}})
			}

			engine, wire := newChromiumPipeFixture(t, expected)
			engine.tabs = []chromiumTab{remaining, closing}
			engine.useTab(remaining)
			if scenario.active {
				engine.useTab(closing)
			}

			if _, err := engine.Tabs(closeCtx, "tab-close", closing.id); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled tab close returned %v", err)
			}
			list, err := engine.Tabs(ctx, "tab-list", 0)
			wantActive, wantCount := remaining.id, 1
			if scenario.live {
				wantActive, wantCount = closing.id, 2
			}
			if err != nil || list.ActiveTabID != wantActive || len(list.Tabs) != wantCount {
				t.Fatalf("reconciled tab list %+v, %v", list, err)
			}
			if err := <-wire; err != nil {
				t.Fatal(err)
			}
		})
	}
}
