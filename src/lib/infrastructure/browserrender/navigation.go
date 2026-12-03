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

type navigationHistoryEngine interface {
	NavigationHistory(context.Context) (browser.NavigationHistory, error)
}

func renderNavigationHistory(ctx context.Context, engine Engine) View {
	historyEngine, ok := engine.(navigationHistoryEngine)
	if !ok {
		return View{Message: "This browser renderer does not report tab history."}
	}
	history, err := historyEngine.NavigationHistory(ctx)
	if err != nil {
		return View{Message: "The browser could not read the current tab history."}
	}
	return View{Ready: true, History: &history}
}

func validNavigationHistory(history browser.NavigationHistory) bool {
	if history.Entries == nil || len(history.Entries) > browser.MaxNavigationHistoryEntries {
		return false
	}
	previous := -browser.MaxNavigationHistoryEntries
	for _, entry := range history.Entries {
		if entry.Offset <= previous || entry.Offset >= browser.MaxNavigationHistoryEntries || !validAddress(entry.Address) {
			return false
		}
		previous = entry.Offset
	}
	return true
}
