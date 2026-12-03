//go:build linux && (amd64 || arm64)

package browserrender

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"dockpipe/src/lib/domain/browser"
)

func TestPublicTabHistoryBoundsAndSanitizesRendererEntries(t *testing.T) {
	var entries []string
	for index := range 30 {
		address := fmt.Sprintf("https://example.invalid/%d", index)
		switch index {
		case 10:
			address = "about:blank"
		case 11:
			address = "https://user:password@example.invalid/"
		}
		entries = append(entries, fmt.Sprintf(`{"id":%d,"url":%q}`, index, address))
	}
	var history chromiumHistory
	if err := json.Unmarshal([]byte(`{"currentIndex":15,"entries":[`+strings.Join(entries, ",")+`]}`), &history); err != nil {
		t.Fatal(err)
	}
	result := history.publicHistory()
	if !result.Truncated || len(result.Entries) != 14 || !validNavigationHistory(result) {
		t.Fatalf("unexpected history projection: %+v", result)
	}
	if result.Entries[0].Offset != -8 || result.Entries[13].Offset != 7 {
		t.Fatalf("history window does not surround the current position: %+v", result.Entries)
	}
	for _, entry := range result.Entries {
		if entry.Offset == -5 || entry.Offset == -4 {
			t.Fatalf("exposed an internal address or URL credentials: %+v", entry)
		}
	}

	result.Entries = append(result.Entries, browser.NavigationHistoryEntry{Offset: 0, Address: "https://example.invalid/"})
	if validNavigationHistory(result) {
		t.Fatal("accepted an unsorted history from the renderer")
	}
}
