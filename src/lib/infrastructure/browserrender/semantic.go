package browserrender

import (
	"context"
	"errors"
	"unicode/utf8"
)

const (
	maxSemanticNodes = 256
	maxSemanticName  = 256
	maxSemanticRole  = 64
	maxSemanticText  = 2048
)

type SemanticSnapshot struct {
	ID        uint64            `json:"id"`
	Elements  []SemanticElement `json:"elements"`
	Truncated bool              `json:"truncated,omitempty"`
}

type SemanticElement struct {
	Ref      int    `json:"ref,omitempty"`
	Role     string `json:"role"`
	Name     string `json:"name,omitempty"`
	Editable bool   `json:"editable,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

func (snapshot SemanticSnapshot) valid() bool {
	if snapshot.ID == 0 || len(snapshot.Elements) > maxSemanticNodes {
		return false
	}

	for index, element := range snapshot.Elements {
		if element.Ref != 0 && element.Ref != index+1 ||
			element.Role == "" || len(element.Role) > maxSemanticRole || !utf8.ValidString(element.Role) ||
			len(element.Name) > maxSemanticName || !utf8.ValidString(element.Name) {
			return false
		}
	}
	return true
}

type SemanticAction struct {
	Kind       string
	SnapshotID uint64
	Ref        int
	Text       string
}

func (action SemanticAction) valid() bool {
	if action.SnapshotID == 0 || action.Ref < 1 || action.Ref > maxSemanticNodes {
		return false
	}
	switch action.Kind {
	case "element-click":
		return action.Text == ""
	case "element-type":
		return action.Text != "" && len(action.Text) <= maxSemanticText && utf8.ValidString(action.Text)
	default:
		return false
	}
}

// semanticEngine is optional so existing renderer providers retain their
// viewport contract and report unsupported on semantic requests.
type semanticEngine interface {
	Snapshot(context.Context) (SemanticSnapshot, error)
	ApplySemanticAction(context.Context, SemanticAction) error
}

var errSemanticStale = errors.New("the browser element changed; capture a new snapshot")

func renderSemanticCommand(ctx context.Context, engine Engine, request Command) View {
	semantic, ok := engine.(semanticEngine)
	if !ok {
		return View{Message: "This browser renderer does not support semantic actions."}
	}
	if request.Kind == "snapshot" {
		snapshot, err := semantic.Snapshot(ctx)
		if err != nil || !snapshot.valid() {
			return View{Message: "The browser could not capture a semantic snapshot."}
		}
		return View{Ready: true, Snapshot: &snapshot}
	}

	action := SemanticAction{Kind: request.Kind, SnapshotID: request.SnapshotID, Ref: request.ElementRef, Text: request.Text}
	if !action.valid() {
		return View{Message: "A valid snapshot and element reference are required."}
	}
	if err := semantic.ApplySemanticAction(ctx, action); err != nil {
		if errors.Is(err, errSemanticStale) {
			return View{Message: errSemanticStale.Error()}
		}
		return View{Message: "The browser could not complete that element action."}
	}
	return View{Ready: true}
}
