//go:build linux && (amd64 || arm64)

package browserrender

import (
	"context"
	"errors"
	"math"
	"strings"
	"unicode/utf8"

	"dockpipe/src/lib/domain/browser"
)

type chromiumSemanticState struct {
	id       uint64
	document chromiumDocument
	elements map[int]chromiumAXNode
}

type chromiumDocument struct {
	Frame  string `json:"id"`
	Loader string `json:"loaderId"`
}

type chromiumAXValue struct {
	Value any `json:"value"`
}

type chromiumAXProperty struct {
	Name  string          `json:"name"`
	Value chromiumAXValue `json:"value"`
}

type chromiumAXNode struct {
	BackendID  int                  `json:"backendDOMNodeId"`
	Ignored    bool                 `json:"ignored"`
	Frame      string               `json:"frameId"`
	Role       chromiumAXValue      `json:"role"`
	Name       chromiumAXValue      `json:"name"`
	Properties []chromiumAXProperty `json:"properties"`
}

func (node chromiumAXNode) property(name string) any {
	for _, property := range node.Properties {
		if property.Name == name {
			return property.Value.Value
		}
	}
	return nil
}

func (node chromiumAXNode) disabled() bool {
	return node.property("disabled") == true
}

func (node chromiumAXNode) editable() bool {
	editable, _ := node.property("editable").(string)
	return (editable == "plaintext" || editable == "richtext") &&
		node.property("readonly") != true && !node.disabled()
}

func (engine *chromiumEngine) document(ctx context.Context) (chromiumDocument, error) {
	var result struct {
		Tree struct {
			Frame chromiumDocument `json:"frame"`
		} `json:"frameTree"`
	}
	err := engine.request(ctx, "Page.getFrameTree", nil, &result)
	document := result.Tree.Frame
	if err != nil {
		return chromiumDocument{}, err
	}
	if document.Frame == "" || document.Loader == "" {
		return chromiumDocument{}, errSemanticStale
	}
	return document, nil
}

func (engine *chromiumEngine) Snapshot(ctx context.Context, filter *browser.SnapshotFilter) (SemanticSnapshot, error) {
	var snapshot SemanticSnapshot
	err := engine.operate(ctx, func(ctx context.Context) error {
		engine.semantic.elements = nil
		document, err := engine.document(ctx)
		if err != nil {
			return err
		}

		var tree struct {
			Nodes []chromiumAXNode `json:"nodes"`
		}
		params := map[string]any{"frameId": document.Frame, "depth": 12}
		if err := engine.request(ctx, "Accessibility.getFullAXTree", params, &tree); err != nil {
			return err
		}
		if err := engine.requireDocument(ctx, document); err != nil {
			return err
		}

		engine.semantic.id++
		snapshot = SemanticSnapshot{ID: engine.semantic.id, Elements: make([]SemanticElement, 0)}
		references := make(map[int]chromiumAXNode)
		limit := maxSemanticNodes
		if filter != nil {
			limit = filter.ResultLimit()
		}
		for _, node := range tree.Nodes {
			role, _ := node.Role.Value.(string)
			if node.Ignored || role == "" || node.Frame != "" && node.Frame != document.Frame ||
				node.property("hidden") == true {
				continue
			}
			name, _ := node.Name.Value.(string)
			element := SemanticElement{
				Role: semanticLabel(role, maxSemanticRole), Name: semanticLabel(name, maxSemanticName),
				Editable: node.editable(), Disabled: node.disabled(), Checked: node.checked(), Selected: node.property("selected") == true,
			}
			if filter != nil && !filter.Matches(element) {
				continue
			}
			if len(snapshot.Elements) == limit {
				snapshot.Truncated = true
				break
			}
			focusable := node.property("focusable") == true
			if node.BackendID > 0 && !element.Disabled && (focusable || element.Editable) {
				element.Ref = len(snapshot.Elements) + 1
				references[element.Ref] = node
			}
			snapshot.Elements = append(snapshot.Elements, element)
		}
		engine.semantic.document = document
		engine.semantic.elements = references
		return nil
	})
	return snapshot, err
}

func (node chromiumAXNode) checked() string {
	switch node.property("checked") {
	case true, "true":
		return "true"
	case false, "false":
		return "false"
	case "mixed":
		return "mixed"
	}
	return ""
}

func semanticLabel(value string, limit int) string {
	value = strings.ToValidUTF8(value, "")
	if len(value) <= limit {
		return value
	}
	for !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}

func (engine *chromiumEngine) requireDocument(ctx context.Context, expected chromiumDocument) error {
	current, err := engine.document(ctx)
	if err != nil {
		return err
	}
	if current != expected {
		return errSemanticStale
	}
	return nil
}

func (engine *chromiumEngine) resolveSemanticNode(ctx context.Context, original chromiumAXNode) (chromiumAXNode, error) {
	var result struct {
		Nodes []chromiumAXNode `json:"nodes"`
	}
	params := map[string]any{"backendNodeId": original.BackendID, "fetchRelatives": false}
	if err := engine.request(ctx, "Accessibility.getPartialAXTree", params, &result); err != nil {
		return chromiumAXNode{}, errSemanticStale
	}

	for _, node := range result.Nodes {
		if node.BackendID == original.BackendID && !node.Ignored && !node.disabled() &&
			node.property("hidden") != true && (node.Frame == "" || node.Frame == engine.semantic.document.Frame) &&
			sameSemanticLabel(node.Role, original.Role) && sameSemanticLabel(node.Name, original.Name) {
			return node, nil
		}
	}
	return chromiumAXNode{}, errSemanticStale
}

func sameSemanticLabel(left, right chromiumAXValue) bool {
	leftText, _ := left.Value.(string)
	rightText, _ := right.Value.(string)
	return leftText == rightText
}

func (engine *chromiumEngine) ApplySemanticAction(ctx context.Context, action SemanticAction) error {
	if !action.valid() {
		return errors.New("invalid browser element action")
	}

	return engine.operate(ctx, func(ctx context.Context) error {
		original, exists := engine.semantic.elements[action.Ref]
		if !exists || engine.semantic.id != action.SnapshotID {
			return errSemanticStale
		}

		// Consume the snapshot before dispatch, including an uncertain result.
		engine.semantic.elements = nil
		if err := engine.requireDocument(ctx, engine.semantic.document); err != nil {
			return err
		}
		current, err := engine.resolveSemanticNode(ctx, original)
		if err != nil {
			return err
		}

		switch action.Kind {
		case "element-type", "element-clear":
			return engine.typeSemanticText(ctx, current, action.Text, action.Kind == "element-clear")
		case "element-select":
			return engine.callBoundElement(ctx, current, selectBoundOptionFunction, action.Option)
		case "element-check", "element-uncheck":
			return engine.callBoundElement(ctx, current, setBoundCheckboxFunction, action.Kind == "element-check")
		case "element-scroll":
			return engine.request(ctx, "DOM.scrollIntoViewIfNeeded", map[string]int{"backendNodeId": current.BackendID}, nil)
		default:
			return engine.clickSemanticNode(ctx, current)
		}
	})
}

func (engine *chromiumEngine) typeSemanticText(ctx context.Context, node chromiumAXNode, value string, clear bool) error {
	if !node.editable() {
		return errSemanticStale
	}
	if err := engine.request(ctx, "DOM.focus", map[string]int{"backendNodeId": node.BackendID}, nil); err != nil {
		return err
	}
	if err := engine.requireDocument(ctx, engine.semantic.document); err != nil {
		return err
	}

	focused, err := engine.resolveSemanticNode(ctx, node)
	if err != nil {
		return err
	}
	if !focused.editable() || focused.property("focused") != true {
		return errSemanticStale
	}
	return engine.callBoundElement(ctx, focused, insertBoundTextFunction, value, clear)
}

func (engine *chromiumEngine) clickSemanticNode(ctx context.Context, node chromiumAXNode) error {
	target := map[string]int{"backendNodeId": node.BackendID}
	if err := engine.request(ctx, "DOM.scrollIntoViewIfNeeded", target, nil); err != nil {
		return err
	}
	var reply struct {
		Quads [][]float64 `json:"quads"`
	}
	if err := engine.request(ctx, "DOM.getContentQuads", target, &reply); err != nil {
		return err
	}
	if err := engine.requireDocument(ctx, engine.semantic.document); err != nil {
		return err
	}
	if _, err := engine.resolveSemanticNode(ctx, node); err != nil {
		return err
	}

	var layout struct {
		VisualViewport *struct {
			PageX float64 `json:"pageX"`
			PageY float64 `json:"pageY"`
			Scale float64 `json:"scale"`
		} `json:"cssVisualViewport"`
	}
	if err := engine.request(ctx, "Page.getLayoutMetrics", nil, &layout); err != nil {
		return err
	}
	viewport := layout.VisualViewport
	if viewport == nil || viewport.Scale <= 0 {
		return errSemanticStale
	}

	for _, quad := range reply.Quads {
		if len(quad) != 8 {
			continue
		}
		x := (quad[0] + quad[2] + quad[4] + quad[6]) / 4
		y := (quad[1] + quad[3] + quad[5] + quad[7]) / 4
		if math.IsNaN(x) || math.IsNaN(y) || x < 0 || y < 0 || x >= float64(engine.width) || y >= float64(engine.height) {
			continue
		}
		var hit struct {
			BackendID int `json:"backendNodeId"`
		}
		pointerX, pointerY := int(x), int(y)
		// Chromium hit-tests document CSS coordinates, while its pointer
		// events and content quads use the visible viewport.
		documentPoint := map[string]int{
			"x": int(math.Floor(viewport.PageX + float64(pointerX)/viewport.Scale)),
			"y": int(math.Floor(viewport.PageY + float64(pointerY)/viewport.Scale)),
		}
		if err := engine.request(ctx, "DOM.getNodeForLocation", documentPoint, &hit); err != nil {
			return err
		}
		within, err := engine.clickHitWithinNode(ctx, node.BackendID, hit.BackendID)
		if err != nil {
			return err
		}
		if within {
			params := map[string]any{"x": pointerX, "y": pointerY, "button": "left", "clickCount": 1}
			return engine.pressAndRelease(ctx, "Input.dispatchMouseEvent", params, "mousePressed", "mouseReleased")
		}
	}
	return errSemanticStale
}
