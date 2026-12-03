package browserrender

import (
	"context"
	"errors"
	"unicode/utf8"

	browsercontract "dockpipe/src/lib/domain/browser"
)

const (
	maxSemanticNodes = browsercontract.MaxSemanticNodes
	maxSemanticName  = browsercontract.MaxSemanticName
	maxSemanticRole  = browsercontract.MaxSemanticRole
	maxSemanticText  = browsercontract.MaxSemanticText
)

type SemanticSnapshot = browsercontract.SemanticSnapshot
type SemanticElement = browsercontract.SemanticElement

type SemanticAction struct {
	Kind       string
	SnapshotID uint64
	Ref        int
	Text       string
	Option     string
}

func (action SemanticAction) valid() bool {
	if action.SnapshotID == 0 || action.Ref < 1 || action.Ref > maxSemanticNodes {
		return false
	}
	switch action.Kind {
	case "element-click", "element-check", "element-uncheck", "element-clear", "element-scroll":
		return action.Text == "" && action.Option == ""
	case "element-type":
		return action.Option == "" && action.Text != "" && len(action.Text) <= maxSemanticText && utf8.ValidString(action.Text)
	case "element-select":
		return action.Text == "" && action.Option != "" && len(action.Option) <= maxSemanticName && utf8.ValidString(action.Option)
	default:
		return false
	}
}

// semanticEngine is optional so existing renderer providers retain their
// viewport contract and report unsupported on semantic requests.
type semanticEngine interface {
	Snapshot(context.Context, *browsercontract.SnapshotFilter) (SemanticSnapshot, error)
	ApplySemanticAction(context.Context, SemanticAction) error
}

var errSemanticStale = errors.New("the browser element changed; capture a new snapshot")

func renderSemanticCommand(ctx context.Context, engine Engine, request Command) View {
	semantic, ok := engine.(semanticEngine)
	if !ok {
		return View{Message: "This browser renderer does not support semantic actions."}
	}
	if request.Kind == "snapshot" || request.Kind == "snapshot-controls" {
		filter := request.SnapshotFilter
		if filter != nil && !filter.Valid() {
			return View{Message: "Supply a role, a name substring, or a limit between 1 and 32."}
		}
		snapshot, err := semantic.Snapshot(ctx, filter)
		if err != nil || !snapshot.Valid() {
			return View{Message: "The browser could not capture a semantic snapshot."}
		}
		if request.Kind == "snapshot" {
			for index := range snapshot.Elements {
				snapshot.Elements[index].Checked = ""
				snapshot.Elements[index].Selected = false
			}
		}
		return View{Ready: true, Snapshot: &snapshot}
	}

	action := SemanticAction{Kind: request.Kind, SnapshotID: request.SnapshotID, Ref: request.ElementRef, Text: request.Text, Option: request.Option}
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
