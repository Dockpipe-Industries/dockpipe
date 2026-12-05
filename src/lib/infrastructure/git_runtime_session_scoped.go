package infrastructure

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const maxScopedSessions = 1024
const maxScopedSessionRecord = 16 << 10

// ValidScopedSessionID reports whether id is an exact runtime session identifier.
func ValidScopedSessionID(id string) bool {
	// A readable record must contain its full session ID.
	return len(id) <= maxScopedSessionRecord && filepath.IsLocal(id) && sanitizeSessionID(id) == id
}

// ScopedGitSessions reads records in the served workspace's own runtime state.
func ScopedGitSessions(ctx context.Context, workspace, id string) ([]*GitSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if id != "" && !ValidScopedSessionID(id) {
		return nil, errors.New("invalid runtime session ID")
	}

	if workspace == "" {
		return nil, errors.New("missing runtime session workspace")
	}
	workspace, err := filepath.Abs(workspace)
	if err != nil {
		return nil, err
	}

	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	sessionPath := filepath.Join(DockpipeDirRel, "sessions")
	var ids []string
	if id != "" {
		ids = []string{id}
	} else {
		ids, err = scopedGitSessionIDs(root, sessionPath)
		if err != nil {
			return nil, err
		}
	}

	current := scopedCurrentGitSession(root, id)
	sessions := make([]*GitSession, 0, len(ids))

	for _, sessionID := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if current != nil && sessionID == current.SessionID {
			continue
		}

		path := filepath.Join(sessionPath, sessionID, "session.json")
		session := readScopedGitSession(root, path, sessionID)
		if session != nil {
			sessions = append(sessions, session)
		}
	}

	if current != nil {
		sessions = append(sessions, current)
		slices.SortFunc(sessions, func(left, right *GitSession) int {
			return strings.Compare(left.SessionID, right.SessionID)
		})
	}

	return sessions, nil
}

func scopedCurrentGitSession(workspaceRoot *os.Root, requested string) *GitSession {
	workspace := workspaceRoot.Name()
	metadata := filepath.Dir(workspace)
	id := filepath.Base(metadata)
	if !ValidScopedSessionID(id) || requested != "" && requested != id {
		return nil
	}
	ownedLayout := filepath.Join(DockpipeDirRel, "sessions", id, "workspace")
	if !strings.HasSuffix(workspace, string(filepath.Separator)+ownedLayout) {
		return nil
	}

	root, err := os.OpenRoot(metadata)
	if err != nil {
		return nil
	}
	defer root.Close()

	// The adjacent record belongs to the served directory only while the two roots agree.
	openedWorkspace, err := workspaceRoot.Stat(".")
	if err != nil {
		return nil
	}
	managedWorkspace, err := root.Lstat("workspace")
	if err != nil || !managedWorkspace.IsDir() || !os.SameFile(openedWorkspace, managedWorkspace) {
		return nil
	}

	session := readScopedGitSession(root, "session.json", id)
	if session == nil || session.Storage.Workspace != workspace || session.Storage.Mode != "managed" {
		return nil
	}

	return session
}

func scopedGitSessionIDs(root *os.Root, path string) ([]string, error) {
	dir, err := openScopedSessionInventory(root, path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()

	entries, err := dir.ReadDir(maxScopedSessions + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(entries) > maxScopedSessions {
		return nil, errors.New("runtime session inventory exceeds its scan limit")
	}

	var ids []string
	for _, entry := range entries {
		if entry.IsDir() && ValidScopedSessionID(entry.Name()) {
			ids = append(ids, entry.Name())
		}
	}
	slices.Sort(ids)

	return ids, nil
}

func readScopedGitSession(root *os.Root, path, id string) *GitSession {
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxScopedSessionRecord {
		return nil
	}

	file, err := openScopedSessionRecord(root, path)
	if err != nil {
		return nil
	}
	defer file.Close()

	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, maxScopedSessionRecord+1))
	if err != nil || len(data) > maxScopedSessionRecord {
		return nil
	}

	session, err := decodeGitSession(data, filepath.Join(root.Name(), filepath.Dir(path)))
	if err != nil || session.SessionID != id {
		return nil
	}

	return session
}
