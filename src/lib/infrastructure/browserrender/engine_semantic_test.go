//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"dockpipe/src/lib/domain/browser"
)

func TestChromiumSemanticSnapshotAndAction(t *testing.T) {
	document := semanticTestDocument("page-one")
	button := semanticTestNode(17, "button", "Submit", false)
	field := semanticTestNode(21, "textbox", "Message", true)
	focusedField := semanticTestNode(21, "textbox", "Message", true)
	focusedField.Properties = append(focusedField.Properties, chromiumAXProperty{
		Name: "focused", Value: chromiumAXValue{Value: true},
	})
	otherFrame := semanticTestNode(23, "button", "Other frame", false)
	otherFrame.Frame = "child-frame"

	engine, wire := newChromiumPipeFixture(t, []chromiumExpectation{
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getFullAXTree", params: map[string]any{"frameId": "main"}, result: map[string]any{"nodes": []chromiumAXNode{button, field, otherFrame}}},
		{method: "Page.getFrameTree", result: document},
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getPartialAXTree", params: map[string]any{"backendNodeId": float64(17), "fetchRelatives": false}, result: map[string]any{"nodes": []chromiumAXNode{button}}},
		{method: "DOM.scrollIntoViewIfNeeded", params: map[string]any{"backendNodeId": float64(17)}},
		{method: "DOM.getContentQuads", result: map[string]any{"quads": [][]float64{{0, 0, 10, 0, 10, 8, 0, 8}}}},
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getPartialAXTree", result: map[string]any{"nodes": []chromiumAXNode{button}}},
		{method: "Page.getLayoutMetrics", result: semanticTestViewport(30, 900)},
		{method: "DOM.getNodeForLocation", params: map[string]any{"x": float64(35), "y": float64(904)}, result: map[string]int{"backendNodeId": 18}},
		{method: "Page.createIsolatedWorld", result: map[string]int{"executionContextId": 6}},
		{method: "DOM.resolveNode", params: map[string]any{"backendNodeId": float64(17)}, result: map[string]any{"object": map[string]string{"objectId": "button"}}},
		{method: "DOM.resolveNode", params: map[string]any{"backendNodeId": float64(18)}, result: map[string]any{"object": map[string]string{"objectId": "click-hit"}}},
		{method: "Page.getFrameTree", result: document},
		{method: "Runtime.callFunctionOn", params: map[string]any{"objectId": "button", "functionDeclaration": clickBoundElementFunction}, result: map[string]any{"result": map[string]bool{"value": true}}},
		{method: "Runtime.releaseObjectGroup"},
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getFullAXTree", result: map[string]any{"nodes": []chromiumAXNode{field}}},
		{method: "Page.getFrameTree", result: document},
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getPartialAXTree", result: map[string]any{"nodes": []chromiumAXNode{field}}},
		{method: "DOM.focus", params: map[string]any{"backendNodeId": float64(21)}},
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getPartialAXTree", result: map[string]any{"nodes": []chromiumAXNode{focusedField}}},
		{method: "Page.createIsolatedWorld", params: map[string]any{"frameId": "main"}, result: map[string]int{"executionContextId": 6}},
		{method: "DOM.resolveNode", params: map[string]any{"backendNodeId": float64(21), "executionContextId": float64(6)}, result: map[string]any{"object": map[string]string{"objectId": "field"}}},
		{method: "Page.getFrameTree", result: document},
		{method: "Runtime.callFunctionOn", params: map[string]any{"objectId": "field", "functionDeclaration": insertBoundTextFunction}, result: map[string]any{"result": map[string]bool{"value": true}}},
		{method: "Runtime.releaseObjectGroup"},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	snapshot, err := engine.Snapshot(ctx, nil)
	if err != nil || len(snapshot.Elements) != 2 ||
		snapshot.Elements[0] != (SemanticElement{Ref: 1, Role: "button", Name: "Submit"}) ||
		!snapshot.Elements[1].Editable {
		t.Fatalf("unexpected semantic snapshot %+v, %v", snapshot, err)
	}

	click := SemanticAction{Kind: "element-click", SnapshotID: snapshot.ID, Ref: 1}
	if err := engine.ApplySemanticAction(ctx, click); err != nil {
		t.Fatal(err)
	}
	if err := engine.ApplySemanticAction(ctx, click); !errors.Is(err, errSemanticStale) {
		t.Fatalf("replayed click error = %v", err)
	}

	fresh, err := engine.Snapshot(ctx, nil)
	if err != nil || fresh.ID == snapshot.ID {
		t.Fatalf("expected a new snapshot: %+v, %v", fresh, err)
	}
	if err := engine.ApplySemanticAction(ctx, SemanticAction{Kind: "element-type", SnapshotID: fresh.ID, Ref: 1, Text: "engine test"}); err != nil {
		t.Fatal(err)
	}
	if err := <-wire; err != nil {
		t.Fatal(err)
	}
}

func TestChromiumSemanticRejectsChangedDocumentAndOcclusion(t *testing.T) {
	document := semanticTestDocument("page-one")
	button := semanticTestNode(17, "button", "Submit", false)
	tree := map[string]any{"nodes": []chromiumAXNode{button}}
	engine, wire := newChromiumPipeFixture(t, []chromiumExpectation{
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getFullAXTree", result: tree},
		{method: "Page.getFrameTree", result: document},
		{method: "Page.getFrameTree", result: semanticTestDocument("page-two")},
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getFullAXTree", result: tree},
		{method: "Page.getFrameTree", result: document},
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getPartialAXTree", result: tree},
		{method: "DOM.scrollIntoViewIfNeeded"},
		{method: "DOM.getContentQuads", result: map[string]any{"quads": [][]float64{{0, 0, 10, 0, 10, 8, 0, 8}}}},
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getPartialAXTree", result: tree},
		{method: "Page.getLayoutMetrics", result: semanticTestViewport(0, 0)},
		{method: "DOM.getNodeForLocation", result: map[string]int{"backendNodeId": 18}},
		{method: "Page.createIsolatedWorld", result: map[string]int{"executionContextId": 6}},
		{method: "DOM.resolveNode", params: map[string]any{"backendNodeId": float64(17)}, result: map[string]any{"object": map[string]string{"objectId": "button"}}},
		{method: "DOM.resolveNode", params: map[string]any{"backendNodeId": float64(18)}, result: map[string]any{"object": map[string]string{"objectId": "occlusion"}}},
		{method: "Page.getFrameTree", result: document},
		{method: "Runtime.callFunctionOn", params: map[string]any{"objectId": "button", "functionDeclaration": clickBoundElementFunction}, result: map[string]any{"result": map[string]bool{"value": false}}},
		{method: "Runtime.releaseObjectGroup"},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for _, scenario := range []string{"changed document", "occluded element"} {
		snapshot, err := engine.Snapshot(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		err = engine.ApplySemanticAction(ctx, SemanticAction{
			Kind: "element-click", SnapshotID: snapshot.ID, Ref: 1,
		})
		if !errors.Is(err, errSemanticStale) {
			t.Fatalf("%s allowed input: %v", scenario, err)
		}
	}
	if err := <-wire; err != nil {
		t.Fatal(err)
	}
}

func TestChromiumSemanticSnapshotMatchesFullAccessibleName(t *testing.T) {
	document := semanticTestDocument("page-one")
	prefix := strings.Repeat("é", maxSemanticName/len("é"))
	nodes := []chromiumAXNode{
		semanticTestNode(17, "button", prefix+" Save changes", false),
		semanticTestNode(18, "button", "Save changes again", false),
	}
	engine, wire := newChromiumPipeFixture(t, []chromiumExpectation{
		{method: "Page.getFrameTree", result: document},
		{method: "Accessibility.getFullAXTree", result: map[string]any{"nodes": nodes}},
		{method: "Page.getFrameTree", result: document},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	filter := browser.SnapshotFilter{Role: "button", NameContains: "save changes", Limit: 1}
	snapshot, err := engine.Snapshot(ctx, &filter)
	if err != nil || !snapshot.Truncated || len(snapshot.Elements) != 1 || snapshot.Elements[0].Name != prefix {
		t.Fatalf("unexpected filtered snapshot %+v, %v", snapshot, err)
	}
	if err := <-wire; err != nil {
		t.Fatal(err)
	}
}

func semanticTestViewport(x, y int) map[string]any {
	return map[string]any{
		"cssVisualViewport": map[string]int{"pageX": x, "pageY": y, "scale": 1},
	}
}

func semanticTestDocument(loader string) map[string]any {
	return map[string]any{
		"frameTree": map[string]any{"frame": chromiumDocument{Frame: "main", Loader: loader}},
	}
}

func semanticTestNode(id int, role, name string, editable bool) chromiumAXNode {
	node := chromiumAXNode{
		BackendID: id,
		Frame:     "main",
		Role:      chromiumAXValue{Value: role},
		Name:      chromiumAXValue{Value: name},
		Properties: []chromiumAXProperty{
			{Name: "focusable", Value: chromiumAXValue{Value: true}},
		},
	}
	if editable {
		node.Properties = append(node.Properties, chromiumAXProperty{
			Name: "editable", Value: chromiumAXValue{Value: "plaintext"},
		})
	}
	return node
}
