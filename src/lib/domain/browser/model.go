package browser

import (
	"strings"
	"unicode/utf8"
)

type Command struct {
	SnapshotFilter *SnapshotFilter `json:"snapshot_filter,omitempty"`
	ReadScreenshot *ScreenshotRead `json:"read_screenshot,omitempty"`
	Print          *PrintOptions   `json:"print,omitempty"`
	Find           *FindOptions    `json:"find,omitempty"`
	ReadPDF        *PDFRead        `json:"read_pdf,omitempty"`
	HistoryCursor  string          `json:"history_cursor,omitempty"`
	TabID          uint64          `json:"tab_id,omitempty"`
	SnapshotID     uint64          `json:"snapshot_id,omitempty"`
	ElementRef     int             `json:"element_ref,omitempty"`
	Kind           string          `json:"kind"`
	Address        string          `json:"address,omitempty"`
	X              float64         `json:"x,omitempty"`
	Y              float64         `json:"y,omitempty"`
	DeltaX         float64         `json:"delta_x,omitempty"`
	DeltaY         float64         `json:"delta_y,omitempty"`
	Key            string          `json:"key,omitempty"`
	Text           string          `json:"text,omitempty"`
	Option         string          `json:"option,omitempty"`
	Width          int             `json:"width,omitempty"`
	Height         int             `json:"height,omitempty"`
}

type View struct {
	Screenshot      *ScreenshotExport  `json:"screenshot,omitempty"`
	ScreenshotChunk *ScreenshotChunk   `json:"screenshot_chunk,omitempty"`
	PDF             *PDFExport         `json:"pdf,omitempty"`
	Find            *FindResult        `json:"find,omitempty"`
	PDFChunk        *PDFChunk          `json:"pdf_chunk,omitempty"`
	Viewport        *Viewport          `json:"viewport,omitempty"`
	History         *NavigationHistory `json:"history,omitempty"`
	NavigationStart *NavigationStart   `json:"navigation_start,omitempty"`
	Navigation      *NavigationState   `json:"navigation,omitempty"`
	TabState        *TabState          `json:"tab_state,omitempty"`
	Snapshot        *SemanticSnapshot  `json:"snapshot,omitempty"`
	Ready           bool               `json:"ready,omitempty"`
	Image           []byte             `json:"image,omitempty"`
	Width           int                `json:"width,omitempty"`
	Height          int                `json:"height,omitempty"`
	Address         string             `json:"address,omitempty"`
	Message         string             `json:"message,omitempty"`
	Adaptive        bool               `json:"adaptive,omitempty"`
	Editor          string             `json:"editor,omitempty"`
}

type FindOptions struct {
	Text          string `json:"text" jsonschema:"Literal visible page text, up to 512 UTF-8 bytes"`
	Backwards     bool   `json:"backwards,omitempty"`
	CaseSensitive bool   `json:"case_sensitive,omitempty"`
}

type FindResult struct {
	Matched bool `json:"matched"`
}

type Viewport struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// NavigationStart records the accepted destination without waiting for the document.
type NavigationStart struct {
	RequestedAddress string `json:"requested_address"`
}

// NavigationState describes the selected tab without disclosing its history.
type NavigationState struct {
	Address      string `json:"address,omitempty"`
	CanGoBack    bool   `json:"can_go_back"`
	CanGoForward bool   `json:"can_go_forward"`
}

const MaxNavigationHistoryEntries = 16

// NavigationHistory contains a page of entries owned by the active isolated tab.
type NavigationHistory struct {
	Entries   []NavigationHistoryEntry `json:"entries"`
	Before    string                   `json:"before,omitempty"`
	After     string                   `json:"after,omitempty"`
	Truncated bool                     `json:"truncated,omitempty"`
}

type NavigationHistoryEntry struct {
	// Offset is relative to the selected entry. Zero is the current page.
	Offset  int    `json:"offset"`
	Address string `json:"address"`
}

const MaxTabs = 8

type Tab struct {
	ID      uint64 `json:"id"`
	Address string `json:"address,omitempty"`
	Title   string `json:"title,omitempty"`
}

type TabState struct {
	ActiveTabID uint64 `json:"active_tab_id"`
	Tabs        []Tab  `json:"tabs"`
}

const (
	MaxSemanticNodes = 256
	MaxSemanticName  = 256
	MaxSemanticRole  = 64
	MaxSemanticText  = 2048
)

const MaxFilteredSemanticNodes = 32

type SnapshotFilter struct {
	Role         string `json:"role,omitempty" jsonschema:"Exact accessibility role, case insensitive"`
	NameContains string `json:"name_contains,omitempty" jsonschema:"Literal substring of the accessible name, case insensitive"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Maximum returned matches between 1 and 32, defaults to 32"`
}

func (filter SnapshotFilter) Valid() bool {
	return (filter.Role != "" || filter.NameContains != "" || filter.Limit > 0) &&
		len(filter.Role) <= MaxSemanticRole && utf8.ValidString(filter.Role) &&
		len(filter.NameContains) <= MaxSemanticName && utf8.ValidString(filter.NameContains) &&
		filter.Limit >= 0 && filter.Limit <= MaxFilteredSemanticNodes
}

func (filter SnapshotFilter) ResultLimit() int {
	if filter.Limit == 0 {
		return MaxFilteredSemanticNodes
	}
	return filter.Limit
}

func (filter SnapshotFilter) Matches(element SemanticElement) bool {
	return (filter.Role == "" || strings.EqualFold(element.Role, filter.Role)) &&
		(filter.NameContains == "" || strings.Contains(strings.ToLower(element.Name), strings.ToLower(filter.NameContains)))
}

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
	Checked  string `json:"checked,omitempty"`
	Selected bool   `json:"selected,omitempty"`
}

func (snapshot SemanticSnapshot) Valid() bool {
	if snapshot.ID == 0 || len(snapshot.Elements) > MaxSemanticNodes {
		return false
	}

	for index, element := range snapshot.Elements {
		if element.Ref != 0 && element.Ref != index+1 ||
			element.Role == "" || len(element.Role) > MaxSemanticRole || !utf8.ValidString(element.Role) ||
			len(element.Name) > MaxSemanticName || !utf8.ValidString(element.Name) ||
			element.Checked != "" && element.Checked != "true" && element.Checked != "false" && element.Checked != "mixed" {
			return false
		}
	}
	return true
}
