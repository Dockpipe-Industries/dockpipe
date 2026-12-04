package browserrender

import (
	"context"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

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
	case "navigation-stop":
		return "stop", true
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

func renderNavigationStart(ctx context.Context, engine Engine, address string) View {
	if !validAddress(address) {
		return View{Message: "Enter an HTTP or HTTPS address without credentials."}
	}
	if err := engine.Navigate(ctx, address); err != nil {
		return View{Message: "The browser could not start that navigation."}
	}
	return View{Ready: true, NavigationStart: &browser.NavigationStart{RequestedAddress: address}}
}

type navigationHistoryEngine interface {
	NavigationHistory(context.Context, string) (browser.NavigationHistory, error)
}

var errStaleHistoryCursor = errors.New("browser history cursor expired")

const maxHistoryOffset = 1 << 20

func renderNavigationHistory(ctx context.Context, engine Engine, cursor string) View {
	historyEngine, ok := engine.(navigationHistoryEngine)
	if !ok {
		return View{Message: "This browser renderer does not report tab history."}
	}
	if cursor != "" {
		if _, _, _, ok := parseHistoryCursor(cursor); !ok {
			return View{Message: "The browser history cursor is invalid."}
		}
	}
	history, err := historyEngine.NavigationHistory(ctx, cursor)
	if errors.Is(err, errStaleHistoryCursor) {
		return View{Message: "The browser history changed. Read it again without a cursor."}
	}
	if err != nil {
		return View{Message: "The browser could not read the current tab history."}
	}
	return View{Ready: true, History: &history}
}

func validNavigationHistory(history browser.NavigationHistory) bool {
	if history.Entries == nil || len(history.Entries) > browser.MaxNavigationHistoryEntries {
		return false
	}
	for _, cursor := range []string{history.Before, history.After} {
		if cursor != "" {
			if _, _, _, ok := parseHistoryCursor(cursor); !ok {
				return false
			}
		}
	}
	previous := -maxHistoryOffset - 1
	for _, entry := range history.Entries {
		if entry.Offset <= previous || entry.Offset > maxHistoryOffset || !validAddress(entry.Address) {
			return false
		}
		previous = entry.Offset
	}
	return true
}

func parseHistoryCursor(cursor string) (digest, direction string, boundary int, ok bool) {
	if len(cursor) > 79 {
		return "", "", 0, false
	}
	digest, position, found := strings.Cut(cursor, ":")
	direction, index, separated := strings.Cut(position, ":")
	if !found || !separated || len(digest) != 64 || (direction != "before" && direction != "after") {
		return "", "", 0, false
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return "", "", 0, false
	}
	boundary, err := strconv.Atoi(index)
	return digest, direction, boundary, err == nil && boundary > 0 && boundary <= maxHistoryOffset
}
