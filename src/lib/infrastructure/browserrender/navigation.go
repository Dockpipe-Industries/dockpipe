package browserrender

import (
	"context"

	"dockpipe/src/lib/domain/browser"
)

type navigationEngine interface {
	Navigation(context.Context) (browser.NavigationState, error)
}

func navigationAction(kind string) (string, bool) {
	switch kind {
	case "navigation":
		return "", true
	case "navigation-back":
		return "back", true
	case "navigation-forward":
		return "forward", true
	case "navigation-reload":
		return "reload", true
	default:
		return "", false
	}
}

func renderNavigation(ctx context.Context, engine Engine, action string) View {
	navigation, ok := engine.(navigationEngine)
	if !ok {
		return View{Message: "This browser renderer does not report navigation state."}
	}

	if action != "" {
		if err := engine.Input(ctx, Action{Kind: action}); err != nil {
			return View{Message: "The browser could not complete that navigation action."}
		}
	}
	state, err := navigation.Navigation(ctx)
	if err != nil {
		return View{Message: "The browser could not read the current tab navigation state."}
	}
	return View{Ready: true, Navigation: &state}
}
