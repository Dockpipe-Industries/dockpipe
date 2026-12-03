package remote

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

const localTerminalStateSchema = "dockpipe.local-terminal-worker/v1"

type localTerminalState struct {
	workerRoot string
	identity   remoteidentity.Identity
}

type localTerminalStateRecord struct {
	Schema    string                  `json:"schema"`
	Workspace string                  `json:"workspace"`
	Identity  remoteidentity.Identity `json:"identity"`
}

func openLocalTerminalState(terminal LocalTerminal) (localTerminalState, func(), error) {
	return lockLocalTerminalState(terminal, true)
}

func lockLocalTerminalState(terminal LocalTerminal, create bool) (localTerminalState, func(), error) {
	if !filepath.IsAbs(terminal.StateRoot) || !filepath.IsAbs(terminal.Workspace) {
		return localTerminalState{}, nil, errors.New("embedded terminal state and workspace must be absolute")
	}
	stateFromWorkspace, _ := filepath.Rel(terminal.Workspace, terminal.StateRoot)
	workspaceFromState, _ := filepath.Rel(terminal.StateRoot, terminal.Workspace)
	if filepath.IsLocal(stateFromWorkspace) || filepath.IsLocal(workspaceFromState) {
		return localTerminalState{}, nil, errors.New("embedded terminal state and workspace must be disjoint")
	}
	if create {
		if err := PrivateDirectory(terminal.StateRoot); err != nil {
			return localTerminalState{}, nil, err
		}
	} else if _, err := os.Lstat(filepath.Join(terminal.StateRoot, "listener.json")); err != nil {
		return localTerminalState{}, nil, err
	}
	release, err := infrastructure.TryLockPrivateState(terminal.StateRoot, "listener.lock")
	if err != nil {
		return localTerminalState{}, nil, fmt.Errorf("lock embedded terminal worker state: %w", err)
	}

	workerRoot := filepath.Join(terminal.StateRoot, "worker")
	record, err := loadLocalTerminalState(terminal, workerRoot, create)
	if err != nil {
		release()
		return localTerminalState{}, nil, err
	}
	return localTerminalState{workerRoot: workerRoot, identity: record.Identity}, release, nil
}

func loadLocalTerminalState(terminal LocalTerminal, workerRoot string, create bool) (localTerminalStateRecord, error) {
	recordPath := filepath.Join(terminal.StateRoot, "listener.json")
	var record localTerminalStateRecord
	err := readPrivateBounded(recordPath, &record, 8192)
	if err == nil {
		if record.Schema != localTerminalStateSchema || record.Workspace != terminal.Workspace || record.Identity.Validate() != nil {
			return localTerminalStateRecord{}, errors.New("embedded terminal worker state does not match the serving workspace or identity")
		}
		return record, nil
	}
	if !create || !errors.Is(err, os.ErrNotExist) {
		return localTerminalStateRecord{}, err
	}
	if _, err := os.Lstat(workerRoot); !errors.Is(err, os.ErrNotExist) {
		return localTerminalStateRecord{}, errors.New("embedded terminal worker state exists without its recorded identity")
	}

	identity, err := remoteidentity.New()
	if err != nil {
		return localTerminalStateRecord{}, err
	}
	record = localTerminalStateRecord{Schema: localTerminalStateSchema, Workspace: terminal.Workspace, Identity: identity}
	if err := infrastructure.WritePrivateJSONExclusive(recordPath, record); err != nil {
		return localTerminalStateRecord{}, err
	}
	return record, nil
}
