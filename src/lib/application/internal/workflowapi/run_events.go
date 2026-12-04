package workflowapi

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func (service *Service) RunEvents(input api.RunEventsRequest) (api.RunEventsPage, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	service.prune(time.Now())
	record, found := service.runs[input.RunID]
	if !found {
		return api.RunEventsPage{}, problem(http.StatusNotFound, "run not found")
	}

	run, failure := service.readRun(input.RunID, record)
	if failure != nil {
		return api.RunEventsPage{}, failure
	}
	events := []api.RunEvent{{Sequence: 1, Type: "accepted", At: run.StartedAt}}
	if !record.cancelRequestedAt.IsZero() {
		events = append(events, api.RunEvent{
			Sequence: uint64(len(events) + 1), Type: "cancellation_requested", At: record.cancelRequestedAt,
		})
	}
	if run.FinishedAt != nil {
		events = append(events, api.RunEvent{
			Sequence: uint64(len(events) + 1), Type: "finished", At: *run.FinishedAt,
			Status: run.Status, ExitCode: run.ExitCode, CancelRequested: run.CancelRequested,
		})
	}
	next := uint64(len(events))
	if input.After > next {
		return api.RunEventsPage{}, problem(http.StatusBadRequest, "event cursor is ahead of the run")
	}
	return api.RunEventsPage{
		RunID: run.ID, RevisionID: run.RevisionID, Events: events[input.After:],
		NextAfter: next, Terminal: run.FinishedAt != nil,
	}, nil
}

func runEventsHandler(service *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeResult(w, 0, nil, problem(http.StatusBadRequest, "invalid event query"))
			return
		}
		var after uint64
		if values, exists := query["after"]; exists && len(query) == 1 && len(values) == 1 {
			after, err = strconv.ParseUint(values[0], 10, 64)
		} else if len(query) != 0 {
			writeResult(w, 0, nil, problem(http.StatusBadRequest, "invalid event query"))
			return
		}
		if err != nil {
			writeResult(w, 0, nil, problem(http.StatusBadRequest, "invalid event cursor"))
			return
		}
		page, failure := service.RunEvents(api.RunEventsRequest{RunID: r.PathValue("id"), After: after})
		writeResult(w, http.StatusOK, page, failure)
	}
}
