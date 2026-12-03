package workflowapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"

	"dockpipe/src/lib/domain/workspacefiles"
)

func (client *Client) StatWorkspaceFile(ctx context.Context, path string) (FileResult, error) {
	return client.FilesRead(ctx, FileRequest{Action: "stat", Path: path})
}

func (client *Client) ReadWorkspaceFileChunk(ctx context.Context, path, revision string, offset int) (FileResult, error) {
	return client.FilesRead(ctx, FileRequest{Action: "read-chunk", Path: path, Revision: revision, Offset: offset})
}

// DownloadWorkspaceFile reads one retained revision and verifies the assembled bytes.
func (client *Client) DownloadWorkspaceFile(ctx context.Context, path string) ([]byte, error) {
	stat, err := client.StatWorkspaceFile(ctx, path)
	if err != nil {
		return nil, err
	}
	digest, err := hex.DecodeString(stat.Revision)
	if err != nil || len(digest) != sha256.Size || stat.Schema != workspacefiles.Schema || stat.Path != path ||
		stat.Metadata == nil || stat.Metadata.Size < 0 || stat.Metadata.Size > workspacefiles.MaxFileBytes {
		return nil, &APIError{Status: http.StatusBadGateway, Message: "invalid workspace file metadata"}
	}

	size := stat.Metadata.Size
	data := make([]byte, 0, size)
	for len(data) < size {
		offset := len(data)
		part, err := client.ReadWorkspaceFileChunk(ctx, path, stat.Revision, offset)
		if err != nil {
			return nil, err
		}
		next := min(size, offset+workspacefiles.ReadChunkBytes)
		if part.Schema != stat.Schema || part.Path != path || part.Revision != stat.Revision || part.Metadata == nil ||
			part.Metadata.Size != size || part.Range == nil || part.Range.Offset != offset ||
			part.Range.NextOffset != next || part.Range.Done != (next == size) || len(part.Content) != next-offset {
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
