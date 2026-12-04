package workflowapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"dockpipe/src/lib/domain/workspacefiles"
)

func (client *Client) StatWorkspaceFile(ctx context.Context, path string) (FileResult, error) {
	return client.FilesRead(ctx, FileRequest{Schema: workspacefiles.Schema, Action: "stat", Path: path})
}

func (client *Client) ReadWorkspaceFileChunk(ctx context.Context, path, revision string, offset int) (FileResult, error) {
	return client.FilesRead(ctx, FileRequest{Schema: workspacefiles.Schema, Action: "read-chunk", Path: path, Revision: revision, Offset: offset})
}

// DownloadWorkspaceFile reads one retained revision and verifies the assembled bytes.
func (client *Client) DownloadWorkspaceFile(ctx context.Context, path string) ([]byte, error) {
	stat, err := client.StatWorkspaceFile(ctx, path)
	if err != nil {
		return nil, err
	}
	return downloadWorkspaceFile(path, stat, func(revision string, offset int) (FileResult, error) {
		return client.ReadWorkspaceFileChunk(ctx, path, revision, offset)
	})
}

func downloadWorkspaceFile(path string, stat FileResult, readChunk func(string, int) (FileResult, error)) ([]byte, error) {
	if !validWorkspaceFileMetadata(path, stat) {
		return nil, &APIError{Status: http.StatusBadGateway, Message: "invalid workspace file metadata"}
	}

	size := stat.Metadata.Size
	data := make([]byte, 0, size)
	for len(data) < size {
		offset := len(data)
		part, err := readChunk(stat.Revision, offset)
		if err != nil {
			return nil, err
		}
		if !validWorkspaceFileChunk(path, stat.Revision, offset, part) || part.Metadata.Size != size {
			return nil, &APIError{Status: http.StatusBadGateway, Message: "workspace file chunk changed its identity or size"}
		}
		data = append(data, part.Content...)
	}

	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != stat.Revision {
		return nil, &APIError{Status: http.StatusBadGateway, Message: "workspace file failed its revision check"}
	}

	return data, nil
}

func validWorkspaceFileMetadata(path string, result FileResult) bool {
	digest, err := hex.DecodeString(result.Revision)
	return err == nil && len(digest) == sha256.Size && result.Schema == workspacefiles.Schema && result.Path == path &&
		result.Metadata != nil && result.Metadata.Size >= 0 && result.Metadata.Size <= workspacefiles.MaxFileBytes
}

func validWorkspaceFileChunk(path, revision string, offset int, chunk FileResult) bool {
	if !validWorkspaceFileMetadata(path, chunk) || chunk.Revision != revision ||
		offset < 0 || offset > chunk.Metadata.Size || chunk.Range == nil {
		return false
	}
	next := min(chunk.Metadata.Size, offset+workspacefiles.ReadChunkBytes)
	return chunk.Range.Offset == offset && chunk.Range.NextOffset == next &&
		chunk.Range.Done == (next == chunk.Metadata.Size) && len(chunk.Content) == next-offset
}
