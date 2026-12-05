package packagebuild

import (
	"archive/tar"
	"bytes"
	"io"
	"path/filepath"
	"strings"
)

// Bound retained data to the same 8 MiB budget used for package metadata
// elsewhere. Large metadata and other members remain readable on demand.
const archiveMemberCacheBytes int64 = 8 << 20

// ArchiveMemberIndex lists members in archive order and retains selected
// payloads from the same verified decoder pass.
type ArchiveMemberIndex struct {
	Paths []string
	path  string
	files map[string][]byte
}

// IndexArchiveMembers captures the first matching non-directory member for
// each requested path. It drains the decoder before exposing any results.
func IndexArchiveMembers(path string, retain func(string) bool) (*ArchiveMemberIndex, error) {
	index := &ArchiveMemberIndex{path: path, files: make(map[string][]byte)}
	remaining := archiveMemberCacheBytes
	paths, err := listArchiveMembers(path, func(header *tar.Header, content io.Reader) error {
		if retain == nil || remaining == 0 || header.Typeflag == tar.TypeDir {
			return nil
		}

		name := tarMemberLookupName(header.Name)
		if name == "" || strings.Contains(name, "..") || !retain(name) {
			return nil
		}
		if _, retained := index.files[name]; retained {
			return nil
		}

		// Charge one tar block per retained name for entry and map overhead.
		overhead := 512 + int64(len(name))
		if overhead > remaining || header.Size > remaining-overhead {
			// Do not cache later copies of an uncached first occurrence.
			remaining = 0
			return nil
		}

		data, err := io.ReadAll(content)
		if err != nil {
			return err
		}
		index.files[name] = data
		remaining -= overhead + int64(len(data))
		return nil
	})
	if err != nil {
		return nil, err
	}

	index.Paths = paths
	return index, nil
}

// ReadFile uses the existing member reader for paths outside the index budget
// or selection, including workflow imports and large legacy metadata.
func (index *ArchiveMemberIndex) ReadFile(entry string) ([]byte, error) {
	entry = filepath.ToSlash(strings.TrimSpace(entry))
	if data, retained := index.files[entry]; retained {
		return bytes.Clone(data), nil
	}

	return ReadFileFromTarGz(index.path, entry)
}
