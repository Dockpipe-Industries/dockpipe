//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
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
		// Chromium scopes the adjusted range to the selection's own tree.
		const selection = field.getRootNode().getSelection();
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
const clickBoundElementFunction = `function (x, y, nativeControls, protocolHit) {
	const field = this;
	if (!field.isConnected || field.matches(":disabled")) return false;
	const root = field.getRootNode();
	const hit = root.elementFromPoint(x, y);
	const belongsToField = (child) => {
		for (let node = child; node; node = node.parentNode) {
			if (node === field) return true;
			if (nativeControls.includes(node.nodeName)) return false;
		}
		return false;
	};
	if (!belongsToField(protocolHit) || !belongsToField(hit)) return false;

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

type chromiumBoundNode int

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

	objectID, err := engine.resolveBoundObject(ctx, node.BackendID, world.ID, group)
	if err != nil {
		return err
	}

	values := make([]map[string]any, 0, len(arguments))
	for _, argument := range arguments {
		bound, isNode := argument.(chromiumBoundNode)
		if !isNode {
			values = append(values, map[string]any{"value": argument})
			continue
		}

		boundID := objectID
		if int(bound) != node.BackendID {
			boundID, err = engine.resolveBoundObject(ctx, int(bound), world.ID, group)
			if err != nil {
				return err
			}
		}
		values = append(values, map[string]any{"objectId": boundID})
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
		"objectId": objectID, "functionDeclaration": function,
		"arguments": values, "returnByValue": true,
	}, &reply); err != nil {
		return err
	}
	if !reply.Result.Value {
		return errSemanticStale
	}
	return nil
}

func (engine *chromiumEngine) resolveBoundObject(ctx context.Context, backendID, worldID int, group string) (string, error) {
	var resolved struct {
		Object struct {
			ID string `json:"objectId"`
		} `json:"object"`
	}
	params := map[string]any{
		"backendNodeId": backendID, "executionContextId": worldID, "objectGroup": group,
	}
	if err := engine.request(ctx, "DOM.resolveNode", params, &resolved); err != nil {
		return "", err
	}
	if resolved.Object.ID == "" {
		return "", errSemanticStale
	}
	return resolved.Object.ID, nil
}
