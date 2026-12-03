package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const maxMCPArtifactChunk = 256 << 10

func registerMCPRemoteArtifacts(registry workflowapi.Capabilities, state string) error {
	if err := registerMCPRemoteCall(registry, state, "dockpipe.remote.workflow.artifacts.list",
		"List the paths, sizes, and SHA-256 digests published by an authorized paired job.", listMCPRemoteArtifacts); err != nil {
		return err
	}
	return registerMCPRemoteCall(registry, state, "dockpipe.remote.workflow.artifacts.read",
		"Read up to 256 KiB from an exact published paired job artifact. Continue at next_offset until done.", readMCPRemoteArtifact)
}

func listMCPRemoteArtifacts(client *remote.Client, ctx context.Context, input api.RemoteJobReference) ([]api.RemoteArtifact, error) {
	artifacts, err := pairedWorkflowArtifacts(ctx, client, input)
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

func readMCPRemoteArtifact(client *remote.Client, ctx context.Context, input api.RemoteArtifactRequest) (api.RemoteArtifactChunk, error) {
	if !contract.SafeRelative(input.Path) || input.Offset < 0 || input.Limit < 0 || input.Limit > maxMCPArtifactChunk {
		return api.RemoteArtifactChunk{}, &api.APIError{Status: http.StatusBadRequest, Message: "invalid artifact path or byte range"}
	}
	artifacts, err := pairedWorkflowArtifacts(ctx, client, api.RemoteJobReference{ID: input.ID})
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

func pairedWorkflowArtifacts(ctx context.Context, client *remote.Client, input api.RemoteJobReference) (map[string][]byte, error) {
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
