//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"time"
)

// The function runs against a resolved element in an isolated world. An
// Input.insertText request has no element binding and uses whatever focus the
// page happens to hold when Chromium dispatches it.
const insertBoundTextFunction = `function (text) {
	const field = this;
	const ownsFocus = () => field.isConnected && field.getRootNode().activeElement === field
		&& !field.disabled && !field.readOnly;
	if (!ownsFocus()) return false;

	const plain = field instanceof HTMLInputElement || field instanceof HTMLTextAreaElement;
	if (!plain && !field.isContentEditable) return false;

	const eventOptions = {bubbles: true, composed: true, inputType: "insertText", data: text};
	const before = new InputEvent("beforeinput", {...eventOptions, cancelable: true});
	if (!field.dispatchEvent(before) || !ownsFocus()) return false;

	if (plain) {
		const start = field.selectionStart;
		const end = field.selectionEnd;
		if (start === null || end === null) return false;
		const prototype = field instanceof HTMLInputElement
			? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
		prototype.setRangeText.call(field, text, start, end, "end");
	} else {
		const doc = field.ownerDocument;
		const selection = doc.getSelection();
		if (!selection || selection.rangeCount !== 1) return false;
		const range = selection.getRangeAt(0);
		if (!field.contains(range.commonAncestorContainer)) return false;
		const inserted = doc.createTextNode(text);
		range.deleteContents();
		range.insertNode(inserted);
		range.setStartAfter(inserted);
		range.collapse(true);
		selection.removeAllRanges();
		selection.addRange(range);
	}

	field.dispatchEvent(new InputEvent("input", eventOptions));
	return true;
}`

func (engine *chromiumEngine) insertBoundText(ctx context.Context, node chromiumAXNode, value string) error {
	var world struct {
		ID int `json:"executionContextId"`
	}
	if err := engine.request(ctx, "Page.createIsolatedWorld", map[string]string{
		"frameId": engine.semantic.document.Frame, "worldName": "dockpipe-semantic-input",
	}, &world); err != nil {
		return err
	}
	if world.ID == 0 {
		return errSemanticStale
	}

	const group = "dockpipe-semantic-input"
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = engine.request(release, "Runtime.releaseObjectGroup", map[string]string{"objectGroup": group}, nil)
	}()

	var resolved struct {
		Object struct {
			ID string `json:"objectId"`
		} `json:"object"`
	}
	if err := engine.request(ctx, "DOM.resolveNode", map[string]any{
		"backendNodeId": node.BackendID, "executionContextId": world.ID, "objectGroup": group,
	}, &resolved); err != nil {
		return err
	}
	if resolved.Object.ID == "" {
		return errSemanticStale
	}

	// If navigation replaced the frame between world creation and node
	// resolution, the old object must never be used to drive the new document.
	if err := engine.requireDocument(ctx, engine.semantic.document); err != nil {
		return err
	}

	var reply struct {
		Result struct {
			Value bool `json:"value"`
		} `json:"result"`
	}
	if err := engine.request(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId": resolved.Object.ID, "functionDeclaration": insertBoundTextFunction,
		"arguments": []map[string]string{{"value": value}}, "returnByValue": true,
	}, &reply); err != nil {
		return err
	}
	if !reply.Result.Value {
		return errSemanticStale
	}
	return nil
}

type chromiumClickNode struct {
	BackendID int                 `json:"backendNodeId"`
	Name      string              `json:"nodeName"`
	Children  []chromiumClickNode `json:"children"`
}

func (engine *chromiumEngine) clickHitWithinNode(ctx context.Context, target, hit int) (bool, error) {
	if hit == target {
		return true, nil
	}
	if hit <= 0 {
		return false, nil
	}

	var described struct {
		Node chromiumClickNode `json:"node"`
	}
	if err := engine.request(ctx, "DOM.describeNode", map[string]int{
		"backendNodeId": target, "depth": 8,
	}, &described); err != nil {
		return false, err
	}
	if described.Node.BackendID != target {
		return false, errSemanticStale
	}
	return containsClickHit(described.Node.Children, hit), nil
}

func containsClickHit(children []chromiumClickNode, hit int) bool {
	for _, child := range children {
		// A nested native control could handle the action independently of
		// the element that was selected in the semantic snapshot.
		switch child.Name {
		case "A", "AREA", "BUTTON", "INPUT", "LABEL", "SELECT", "TEXTAREA", "SUMMARY":
			continue
		}
		if child.BackendID == hit || containsClickHit(child.Children, hit) {
			return true
		}
	}
	return false
}
