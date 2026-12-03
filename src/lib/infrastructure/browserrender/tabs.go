package browserrender

import (
	"context"
	"errors"

	"dockpipe/src/lib/domain/browser"
)

var (
	errTabUnknown = errors.New("unknown browser tab")
	errTabLimit   = errors.New("browser tab limit reached")
	errTabLast    = errors.New("last tab must remain open for the browser session")
)

type tabEngine interface {
	Tabs(context.Context, string, uint64) (browser.TabState, error)
}

func renderTabCommand(ctx context.Context, engine Engine, request Command) View {
	tabs, ok := engine.(tabEngine)
	if !ok {
		return View{Message: "This browser renderer does not support tabs."}
	}
	state, err := tabs.Tabs(ctx, request.Kind, request.TabID)
	switch {
	case errors.Is(err, errTabUnknown):
		return View{Message: "The browser tab is unavailable."}
	case errors.Is(err, errTabLimit):
		return View{Message: "The browser tab limit has been reached."}
	case errors.Is(err, errTabLast):
		return View{Message: "Close the browser session to close its final tab."}
	case err != nil:
		return View{Message: "The browser could not complete that tab action."}
	default:
		return View{Ready: true, TabState: &state}
	}
}
