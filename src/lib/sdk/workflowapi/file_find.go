package workflowapi

import (
	"context"
	"net/http"

	"dockpipe/src/lib/domain/workspacefiles"
)

type FileSearch = workspacefiles.TextSearch
type FileMatch = workspacefiles.TextMatch

// FindWorkspaceFile returns one page of literal byte ranges on a reviewed revision.
func (client *Client) FindWorkspaceFile(ctx context.Context, path, revision string, search FileSearch) (FileResult, error) {
	request := FileRequest{Schema: workspacefiles.Schema, Action: "find", Path: path, Revision: revision, Search: &search}
	result, err := client.FilesRead(ctx, request)
	if err != nil {
		return FileResult{}, err
	}
	return verifyFileMatches(request, result)
}

// FindRemoteWorkspaceFile searches a file through an exact paired worker and root.
func (client *Client) FindRemoteWorkspaceFile(ctx context.Context, file PairedWorkspaceFile, revision string, search FileSearch) (FileResult, error) {
	request := FileRequest{Schema: workspacefiles.Schema, Action: "find", Path: file.Path, Revision: revision, Search: &search}
	result, err := client.readRemoteWorkspaceFile(ctx, file, request)
	if err != nil {
		return FileResult{}, err
	}
	return verifyFileMatches(request, result)
}

func sameFileSearch(left, right *FileSearch) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func verifyFileMatches(request FileRequest, result FileResult) (FileResult, error) {
	search := *request.Search
	limit := search.Limit
	if limit == 0 {
		limit = workspacefiles.MaxSearchMatches
	}

	invalid := &APIError{Status: http.StatusBadGateway, Message: "invalid workspace file search result"}
	if !validWorkspaceFileMetadata(request.Path, result) || result.Revision != request.Revision ||
		result.Range == nil || result.Range.Offset != search.Offset || search.Offset < 0 ||
		result.Range.NextOffset < search.Offset || result.Range.NextOffset > result.Metadata.Size ||
		len(result.Content) != 0 || len(result.Matches) > limit {
		return FileResult{}, invalid
	}

	end := search.Offset
	for _, match := range result.Matches {
		if match.Offset < end || match.Length <= 0 || match.Length > result.Range.NextOffset-match.Offset {
			return FileResult{}, invalid
		}
		end = match.Offset + match.Length
	}
	if result.Range.Done != (result.Range.NextOffset == result.Metadata.Size) ||
		!result.Range.Done && (len(result.Matches) != limit || result.Range.NextOffset != end || end == search.Offset) {
		return FileResult{}, invalid
	}
	return result, nil
}
