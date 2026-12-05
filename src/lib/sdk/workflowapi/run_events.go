package workflowapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type RunEventsRequest struct {
	RunID string `json:"run_id" jsonschema:"Exact DockPipe run ID"`
	After uint64 `json:"after,omitempty" jsonschema:"Last event sequence already received for this run"`
}

type RunEvent struct {
	At              time.Time `json:"at"`
	Sequence        uint64    `json:"sequence"`
	Type            string    `json:"type"`
	Status          string    `json:"status,omitempty"`
	ExitCode        *int      `json:"exit_code,omitempty"`
	CancelRequested bool      `json:"cancel_requested,omitempty"`
}

type RunEventsPage struct {
	RunID      string     `json:"run_id"`
	RevisionID string     `json:"revision_id"`
	Events     []RunEvent `json:"events"`
	NextAfter  uint64     `json:"next_after"`
	Terminal   bool       `json:"terminal"`
}

// ReadRunEvents resumes the retained service lifecycle after a run-local
// sequence. Active runs can be polled with the page's NextAfter value.
func (client *Client) ReadRunEvents(ctx context.Context, input RunEventsRequest) (RunEventsPage, error) {
	path := "/runs/" + url.PathEscape(input.RunID) + "/events?after=" + strconv.FormatUint(input.After, 10)
	var page RunEventsPage
	err := client.call(ctx, http.MethodGet, path, nil, &page)
	return page, err
}
