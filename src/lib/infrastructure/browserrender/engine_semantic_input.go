//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"slices"
	"time"
)

// The function runs against a resolved element in an isolated world. An
// Input.insertText request has no element binding and uses whatever focus the
// page happens to hold when Chromium dispatches it.
const insertBoundTextFunction = `function (text, clear) {
	const field = this;
	const ownsFocus = () => field.isConnected && field.getRootNode().activeElement === field
		&& !field.disabled && !field.readOnly;
	if (!ownsFocus()) return false;

	const plain = field instanceof HTMLInputElement || field instanceof HTMLTextAreaElement;
	if (!plain && !field.isContentEditable) return false;

	const eventOptions = {bubbles: true, composed: true,
		inputType: clear ? "deleteContentBackward" : "insertText", data: clear ? null : text};
	const before = new InputEvent("beforeinput", {...eventOptions, cancelable: true});
	if (!field.dispatchEvent(before) || !ownsFocus()) return false;

	if (plain) {
		const start = clear ? 0 : field.selectionStart;
		const end = clear ? field.value.length : field.selectionEnd;
		const prototype = field instanceof HTMLInputElement
			? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
		if (field.selectionStart === null) {
			// Email and number inputs lack the Selection API. Use their
			// native setter with deterministic append and clear semantics.
			if (field.type !== "email" && field.type !== "number") return false;
			const setValue = Object.getOwnPropertyDescriptor(prototype, "value").set;
			const previous = field.value;
			const next = clear ? "" : previous + text;
			setValue.call(field, next);
			if (field.value !== next) {
				setValue.call(field, previous);
				return false;
			}
		} else {
			prototype.setRangeText.call(field, text, start, end, "end");
		}
	} else {
		const doc = field.ownerDocument;
		const selection = doc.getSelection();
		if (!selection || (!clear && selection.rangeCount !== 1)) return false;
		const range = clear ? doc.createRange() : selection.getRangeAt(0);
		if (clear) range.selectNodeContents(field);
		if (!field.contains(range.commonAncestorContainer)) return false;
		range.deleteContents();
		if (!clear) {
			const inserted = doc.createTextNode(text);
			range.insertNode(inserted);
			range.setStartAfter(inserted);
		}
		range.collapse(true);
		selection.removeAllRanges();
		selection.addRange(range);
	}

	field.dispatchEvent(new InputEvent("input", eventOptions));
	return true;
}`

var nestedNativeClickControls = [...]string{"A", "AREA", "BUTTON", "INPUT", "LABEL", "SELECT", "TEXTAREA", "SUMMARY"}

// Check the hit and dispatch activation in the same browser task. Native
// coordinate input remains available through the separate pointer action.
const clickBoundElementFunction = `function (x, y, nativeControls) {
	const field = this;
	if (!field.isConnected || field.matches(":disabled")) return false;
	const root = field.getRootNode();
	const hit = root.elementFromPoint(x, y);
	if (!hit || !field.contains(hit)) return false;
	for (let node = hit; node !== field; node = node.parentElement) {
		if (nativeControls.includes(node.nodeName)) return false;
	}

	if (hit instanceof HTMLElement) {
		HTMLElement.prototype.click.call(hit);
	} else {
		hit.dispatchEvent(new MouseEvent("click", {
			bubbles: true, cancelable: true, composed: true, clientX: x, clientY: y
		}));
	}
	return true;
}`

const selectBoundOptionFunction = `function (label) {
	const field = this;
	if (!field.isConnected || !(field instanceof HTMLSelectElement) || field.multiple || field.matches(":disabled")) return false;
	const choices = Array.from(field.options).filter(option => option.label === label && !option.matches(":disabled") && !option.hidden);
	if (choices.length !== 1) return false;
	const option = choices[0];
	if (field.selectedOptions[0] === option) return true;
	Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "selectedIndex").set.call(field, option.index);
	field.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
	if (field.isConnected) field.dispatchEvent(new Event("change", {bubbles: true}));
	return field.isConnected && field.selectedOptions[0] === option;
}`

const setBoundCheckboxFunction = `function (checked) {
	const field = this;
	if (!field.isConnected || !(field instanceof HTMLInputElement) || field.type !== "checkbox" || field.matches(":disabled")) return false;
	if (field.checked === checked && !field.indeterminate) return true;
	if (field.indeterminate && field.checked === checked) {
		Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "indeterminate").set.call(field, false);
		field.dispatchEvent(new Event("input", {bubbles: true, composed: true}));
		if (field.isConnected) field.dispatchEvent(new Event("change", {bubbles: true}));
	} else {
		HTMLElement.prototype.click.call(field);
	}
	return field.isConnected && !field.indeterminate && field.checked === checked;
}`

func (engine *chromiumEngine) callBoundElement(ctx context.Context, node chromiumAXNode, function string, arguments ...any) error {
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
	values := make([]map[string]any, 0, len(arguments))
	for _, argument := range arguments {
		values = append(values, map[string]any{"value": argument})
	}
	if err := engine.request(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId": resolved.Object.ID, "functionDeclaration": function,
		"arguments": values, "returnByValue": true,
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
		if slices.Contains(nestedNativeClickControls[:], child.Name) {
			continue
		}
		if child.BackendID == hit || containsClickHit(child.Children, hit) {
			return true
		}
	}
	return false
}
