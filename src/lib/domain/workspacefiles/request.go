// Package workspacefiles defines the bounded workspace file contract shared by
// native, remote, and REST clients.
package workspacefiles

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const Schema = "dockpipe.files/v1"

// These bounds match the existing built-in text editor and graph directory page.
const MaxFileBytes = 1 << 20
const MaxPageEntries = 150
const ReadChunkBytes = 16 << 10
const MaxPatchBytes = 8 << 10
const MaxPatches = 32
const MaxPathBytes = 32768
const MaxSearchQueryBytes = 256
const MaxSearchMatches = 64

var (
	ErrInvalidRequest = errors.New("invalid workspace file request")
	ErrOutsideRoot    = errors.New("workspace paths cannot traverse links, Git metadata, or another root")
	ErrNotRegular     = errors.New("the selected item is not a regular file")
	ErrNotText        = errors.New("file search requires UTF-8 text")
	ErrChanged        = errors.New("the selected file or directory changed; refresh before retrying")
	ErrLimit          = errors.New("the selected file exceeds the 1 MiB editor limit")
)

// Root selection is trusted composition, not a field a remote request can change.
// Content is the exact byte representation, including BOM and line endings.
type Request struct {
	Schema      string      `json:"schema,omitempty"`
	Action      string      `json:"action"`
	Path        string      `json:"path"`
	Destination string      `json:"destination,omitempty"`
	Revision    string      `json:"revision,omitempty"`
	Content     []byte      `json:"content,omitempty"`
	After       string      `json:"after,omitempty"`
	Limit       int         `json:"limit,omitempty"`
	Hidden      bool        `json:"hidden,omitempty"`
	Offset      int         `json:"offset,omitempty"`
	Patches     []BytePatch `json:"patches,omitempty"`
	Search      *TextSearch `json:"search,omitempty"`
}

type TextSearch struct {
	Query         string `json:"query" jsonschema:"Literal UTF-8 text to find"`
	CaseSensitive bool   `json:"case_sensitive,omitempty" jsonschema:"Match case exactly; defaults to Unicode case-insensitive matching"`
	Offset        int    `json:"offset,omitempty" jsonschema:"Byte offset from the previous page's next_offset"`
	Limit         int    `json:"limit,omitempty" jsonschema:"Maximum matches up to 64; defaults to 64"`
}

// TextMatch identifies a non-overlapping byte range in the reviewed file.
type TextMatch struct {
	Offset int `json:"offset"`
	Length int `json:"length"`
}

// BytePatch replaces a range of bytes in the original reviewed revision.
type BytePatch struct {
	Offset  int    `json:"offset"`
	Delete  int    `json:"delete"`
	Content []byte `json:"content,omitempty"`
}

type Entry struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	SizeBytes int64  `json:"size_bytes,omitempty,string"`
}

type FileMetadata struct {
	Size int `json:"size"`
}

type ReadRange struct {
	Offset     int  `json:"offset"`
	NextOffset int  `json:"next_offset"`
	Done       bool `json:"done"`
}

type Result struct {
	Metadata *FileMetadata `json:"metadata,omitempty"`
	Range    *ReadRange    `json:"range,omitempty"`
	Schema   string        `json:"schema"`
	Path     string        `json:"path"`
	Revision string        `json:"revision,omitempty"`
	Content  []byte        `json:"content,omitempty"`
	Matches  []TextMatch   `json:"matches,omitempty"`
	Entries  []Entry       `json:"entries,omitempty"`
	More     bool          `json:"more,omitempty"`
	After    string        `json:"after,omitempty"`
}

func validPath(value string, directory bool) bool {
	if len(value) == 0 || len(value) > MaxPathBytes || !utf8.ValidString(value) || strings.ContainsRune(value, '\x00') {
		return false
	}
	if value == "." {
		return directory
	}
	if !fs.ValidPath(value) || strings.Contains(value, "\\") || filepath.IsAbs(value) || filepath.VolumeName(value) != "" {
		return false
	}
	for _, component := range strings.Split(value, "/") {
		if strings.EqualFold(component, ".git") {
			return false
		}
	}
	return true
}

func validRevision(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, character := range value {
		if !strings.ContainsRune("0123456789abcdef", character) {
			return false
		}
	}
	return true
}

func (request Request) Validate() error {
	if request.Schema != Schema {
		return ErrInvalidRequest
	}
	switch request.Action {
	case "list", "read", "stat", "read-chunk", "find", "write", "patch", "create", "rename", "delete", "mkdir":
	default:
		return ErrInvalidRequest
	}
	if !validPath(request.Path, request.Action == "list") {
		return ErrOutsideRoot
	}
	if request.Action == "rename" {
		if !validPath(request.Destination, false) || request.Destination == request.Path {
			return ErrOutsideRoot
		}
	} else if request.Destination != "" {
		return ErrInvalidRequest
	}
	if len(request.Content) > MaxFileBytes {
		return ErrLimit
	}
	if request.Action != "write" && request.Action != "create" && len(request.Content) != 0 {
		return ErrInvalidRequest
	}
	if request.Action == "write" || request.Action == "patch" || request.Action == "rename" ||
		request.Action == "delete" || request.Action == "read-chunk" || request.Action == "find" {
		if !validRevision(request.Revision) {
			return ErrInvalidRequest
		}
	} else if request.Action == "list" {
		if request.Revision != "" && !validRevision(request.Revision) {
			return ErrInvalidRequest
		}
	} else if request.Revision != "" {
		return ErrInvalidRequest
	}
	if request.Action == "find" {
		search := request.Search
		if search == nil || len(search.Query) == 0 || len(search.Query) > MaxSearchQueryBytes ||
			!utf8.ValidString(search.Query) || strings.ContainsRune(search.Query, '\x00') ||
			search.Offset < 0 || search.Offset > MaxFileBytes || search.Limit < 0 || search.Limit > MaxSearchMatches {
			return ErrInvalidRequest
		}
	} else if request.Search != nil {
		return ErrInvalidRequest
	}
	if request.Action == "patch" {
		if err := validateBytePatches(request.Patches); err != nil {
			return err
		}
	} else if len(request.Patches) != 0 {
		return ErrInvalidRequest
	}
	if request.Offset < 0 || request.Offset > MaxFileBytes || request.Action != "read-chunk" && request.Offset != 0 {
		return ErrInvalidRequest
	}
	if request.Action == "read-chunk" {
		if request.Limit < 0 || request.Limit > ReadChunkBytes || request.After != "" || request.Hidden {
			return ErrInvalidRequest
		}
		return nil
	}
	if request.Action == "list" {
		if request.Limit < 1 || request.Limit > MaxPageEntries || len(request.After) > MaxPathBytes || !utf8.ValidString(request.After) {
			return ErrInvalidRequest
		}
		if request.After != "" && (!validPath(request.After, false) || strings.Contains(request.After, "/")) {
			return ErrInvalidRequest
		}
	} else if request.Limit != 0 || request.After != "" || request.Hidden {
		return ErrInvalidRequest
	}
	return nil
}

func validateBytePatches(patches []BytePatch) error {
	if len(patches) == 0 || len(patches) > MaxPatches {
		return ErrInvalidRequest
	}

	previousOffset, previousEnd, added := -1, 0, 0
	for _, patch := range patches {
		if patch.Offset <= previousOffset || patch.Offset < previousEnd || patch.Offset > MaxFileBytes ||
			patch.Delete < 0 || patch.Delete > MaxFileBytes-patch.Offset ||
			patch.Delete == 0 && len(patch.Content) == 0 ||
			len(patch.Content) > MaxPatchBytes-added {
			return ErrInvalidRequest
		}
		previousOffset = patch.Offset
		previousEnd = patch.Offset + patch.Delete
		added += len(patch.Content)
	}

	return nil
}
