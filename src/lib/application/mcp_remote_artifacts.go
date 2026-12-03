package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"sort"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const maxMCPArtifactChunk = 256 << 10

type mcpArtifactReader struct {
	load func(context.Context, api.RemoteJobReference) (map[string][]byte, error)
}

func registerMCPRemoteArtifacts(registry workflowapi.Capabilities, state string) error {
	return registerMCPArtifactReader(registry, "dockpipe.remote.workflow", scopedMCPArtifactReader(state))
}

func scopedMCPArtifactReader(state string) mcpArtifactReader {
	return mcpArtifactReader{load: func(ctx context.Context, input api.RemoteJobReference) (map[string][]byte, error) {
		client, err := remotecmd.OpenScopedClient(state)
		if err != nil {
			return nil, err
		}
		defer client.HTTP.CloseIdleConnections()
		return monitoredWorkflowArtifacts(ctx, client, input)
	}}
}

func registerMCPRunArtifacts(registry workflowapi.Capabilities, reader mcpArtifactReader, service *workflowapi.Service) error {
	return registerMCPArtifactReader(registry, "dockpipe.run", mcpArtifactReader{
		load: func(ctx context.Context, input api.RemoteJobReference) (map[string][]byte, error) {
			selection, retained, failure := service.ArtifactResult(input.ID)
			if failure != nil {
				return nil, failure
			}
			if len(selection) == 0 {
				return nil, nil
			}
			if retained != nil {
				return retained, nil
			}
			artifacts, err := reader.load(ctx, input)
			if err != nil {
				return nil, err
			}
			if len(artifacts) != len(selection) {
				return nil, errors.New("broker returned an incomplete artifact selection")
			}
			for name := range artifacts {
				if !slices.Contains(selection, name) {
					return nil, errors.New("broker returned an artifact outside the approved selection")
				}
			}
			return artifacts, nil
		},
	})
}

func registerMCPArtifactReader(registry workflowapi.Capabilities, prefix string, reader mcpArtifactReader) error {
	if err := workflowapi.Register(registry, prefix+".artifacts.list",
		"List the paths, sizes, and SHA-256 digests published by an authorized workflow run.", reader.list); err != nil {
		return err
	}
	return workflowapi.Register(registry, prefix+".artifacts.read",
		"Read up to 256 KiB from an exact published workflow artifact. Continue at next_offset until done.", reader.read)
}

func (reader mcpArtifactReader) list(ctx context.Context, input api.RemoteJobReference) ([]api.RemoteArtifact, error) {
	artifacts, err := reader.load(ctx, input)
	if err != nil {
		return nil, err
	}
	result := make([]api.RemoteArtifact, 0, len(artifacts))
	for name, data := range artifacts {
		digest := sha256.Sum256(data)
		result = append(result, api.RemoteArtifact{Path: name, Size: len(data), SHA256: hex.EncodeToString(digest[:])})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result, nil
}

func (reader mcpArtifactReader) read(ctx context.Context, input api.RemoteArtifactRequest) (api.RemoteArtifactChunk, error) {
	if !contract.SafeRelative(input.Path) || input.Offset < 0 || input.Limit < 0 || input.Limit > maxMCPArtifactChunk {
		return api.RemoteArtifactChunk{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid artifact path or byte range"}
	}
	artifacts, err := reader.load(ctx, api.RemoteJobReference{ID: input.ID})
	if err != nil {
		return api.RemoteArtifactChunk{}, err
	}
	data, found := artifacts[input.Path]
	if !found {
		return api.RemoteArtifactChunk{}, &api.APIError{Status: http.StatusNotFound, Message: "published job artifact not found"}
	}
	if input.Offset > len(data) {
		return api.RemoteArtifactChunk{}, &api.APIError{Status: http.StatusRequestedRangeNotSatisfiable, Message: "artifact offset exceeds its size"}
	}
	limit := input.Limit
	if limit == 0 {
		limit = maxMCPArtifactChunk
	}
	next := min(input.Offset+limit, len(data))
	chunk := append(make([]byte, 0, next-input.Offset), data[input.Offset:next]...)
	return api.RemoteArtifactChunk{
		Path: input.Path, Offset: input.Offset, NextOffset: next, Done: next == len(data), Data: chunk,
	}, nil
}

func monitoredWorkflowArtifacts(ctx context.Context, client *remote.Client, input api.RemoteJobReference) (map[string][]byte, error) {
	job, err := readMCPRemoteJob(ctx, client, "/v1/job", input)
	if err != nil {
		return nil, err
	}
	if job.ID != input.ID {
		return nil, errors.New("broker returned a different job")
	}
	if !job.Resolved() {
		return nil, &api.APIError{Status: http.StatusConflict, Message: "job artifacts are available after the job completes"}
	}
	if job.Result == nil {
		return nil, nil
	}
	if err := job.Result.Validate(); err != nil {
		return nil, errors.New("broker returned an invalid job result")
	}
	return job.Result.Artifacts, nil
}
