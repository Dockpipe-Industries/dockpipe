package operationrecord

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	contract "dockpipe/src/lib/domain/telemetry"
)

const MaxOperationSummaries = 200
const operationSummaryBytes = 64 * 1024

type OperationSummary = contract.OperationSummary

func ReadOperationSummaries(path string) ([]OperationSummary, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("operation log is not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	return readOperationSummaryTail(file, info.Size())
}

// ReadScopedOperationSummaries uses the same sanitized view as the CLI and
// confines the stored log reference to the workspace selected by the listener.
func ReadScopedOperationSummaries(workspace, log string) ([]OperationSummary, error) {
	path, err := filepath.Rel(workspace, log)
	if err != nil || !filepath.IsLocal(path) {
		return nil, fmt.Errorf("operation log is outside the workspace")
	}

	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("operation log is unavailable")
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("operation log changed while opening")
	}

	return readOperationSummaryTail(file, opened.Size())
}

func readOperationSummaryTail(file *os.File, size int64) ([]OperationSummary, error) {
	offset := max(int64(0), size-operationSummaryBytes)
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, operationSummaryBytes))
	if err != nil {
		return nil, err
	}
	lines := bytes.Split(data, []byte{'\n'})
	if offset > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	summaries := make([]OperationSummary, 0, MaxOperationSummaries)
	start := max(0, len(lines)-MaxOperationSummaries-1)
	for _, line := range lines[start:] {
		var event OperationEvent
		if json.Unmarshal(line, &event) != nil || event.Schema != OperationEventSchemaV1 {
			continue
		}
		// Unit/status are protocol identifiers, not arbitrary log strings.
		if !safeOperationIdentifier(event.Unit) || !safeOperationIdentifier(event.Status) || len(event.Timestamp) > 40 {
			continue
		}
		summaries = append(summaries, OperationSummary{Timestamp: event.Timestamp, Unit: event.Unit, Status: event.Status, DurationMS: event.DurationMs})
		if len(summaries) == MaxOperationSummaries {
			break
		}
	}
	return summaries, nil
}

func safeOperationIdentifier(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z') && !(char >= '0' && char <= '9') && char != '.' && char != '_' && char != '-' {
			return false
		}
	}
	return true
}
