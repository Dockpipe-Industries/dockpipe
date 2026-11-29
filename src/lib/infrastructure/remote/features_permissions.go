package remote

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/terminalsession"
)

const MaxFeaturePermissionBytes = 1 << 20

// FeaturePermissions is private worker-local configuration. Enrollment and
// workflow delivery never create these grants. Root paths are never advertised.
type FeaturePermissions struct {
	ProcessRecovery           string                  `json:"process_recovery,omitempty"`
	Schema                    string                  `json:"schema"`
	Roots                     []FeatureRootPermission `json:"roots"`
	DockerRead                bool                    `json:"docker_read"`
	DockerControl             bool                    `json:"docker_control"`
	DockerExec                bool                    `json:"docker_exec,omitempty"`
	DockerRecovery            bool                    `json:"docker_recovery,omitempty"`
	TerminalProfile           *TerminalProfile        `json:"terminal_profile,omitempty"`
	RestrictedTerminalRuntime string                  `json:"restricted_terminal_runtime,omitempty"`
}

type FeatureRootPermission struct {
	contract.FeatureRoot
	Path string `json:"path"`
}

func (permissions FeaturePermissions) Validate() error {
	if permissions.ProcessRecovery != "" && permissions.ProcessRecovery != "host-reboot" && permissions.ProcessRecovery != "cgroup-v2" {
		return errors.New("process_recovery must select cgroup-v2 or host-reboot")
	}
	if permissions.Schema != contract.FeatureVersion || len(permissions.Roots) > 32 {
		return errors.New("invalid worker-local feature permissions")
	}
	if permissions.DockerControl && !permissions.DockerRead {
		return errors.New("permission to read Docker resources is required for control")
	}
	if (permissions.DockerExec || permissions.DockerRecovery) && !permissions.DockerRead {
		return errors.New("permission to read Docker resources is required for exec")
	}
	seen := map[string]bool{}
	hasTerminalRoot := false
	hasRestrictedRoot := false
	for _, root := range permissions.Roots {
		if root.Terminal {
			hasTerminalRoot = true
		}
		if root.RestrictedTerminal {
			if root.Terminal {
				return errors.New("a folder cannot advertise both restricted and unrestricted terminals")
			}
			hasRestrictedRoot = true
			profile := terminalsession.RestrictedProfile{RuntimeRoot: permissions.RestrictedTerminalRuntime, Workspace: root.Path, Writable: root.RestrictedTerminalWrite}
			if err := profile.Validate(); err != nil {
				return err
			}
		} else if root.RestrictedTerminalWrite {
			return errors.New("restricted terminal write mode requires a restricted terminal grant")
		}
		if root.FilesWrite && !root.FilesRead || (root.GitWrite || root.GitPublish) && !root.GitRead {
			return errors.New("file and Git mutations require their corresponding read permission")
		}
		if !contract.ValidID(root.ID) || seen[root.ID] || !filepath.IsAbs(root.Path) || len(root.Path) > 32768 || strings.ContainsRune(root.Path, 0) {
			return errors.New("feature roots require distinct IDs and absolute local paths")
		}
		seen[root.ID] = true
	}
	if hasTerminalRoot != (permissions.TerminalProfile != nil) {
		return errors.New("terminal authority requires owner-granted roots and a shell profile")
	}
	if hasRestrictedRoot != (permissions.RestrictedTerminalRuntime != "") {
		return errors.New("restricted terminal authority requires owner-granted folders and a dedicated runtime root")
	}
	if permissions.TerminalProfile != nil {
		if err := permissions.TerminalProfile.Validate(); err != nil {
			return err
		}
	}
	return permissions.catalog(contract.FeatureTarget{Node: "validation", Fingerprint: strings.Repeat("a", 64), Generation: strings.Repeat("b", 64)}).Validate()
}

func (permissions FeaturePermissions) catalog(target contract.FeatureTarget) contract.FeatureCatalog {
	roots := make([]contract.FeatureRoot, 0, len(permissions.Roots))
	for _, root := range permissions.Roots {
		published := root.FeatureRoot
		published.Terminal = published.Terminal && terminalSupported()
		// Only a terminal worker that has probed its sandbox can publish this capability.
		published.RestrictedTerminal = false
		published.RestrictedTerminalWrite = false
		roots = append(roots, published)
	}
	return contract.FeatureCatalog{Schema: contract.FeatureVersion, Target: target, Roots: roots, DockerRead: permissions.DockerRead, DockerControl: permissions.DockerControl, DockerExec: permissions.DockerExec && containerTerminalSupported(), DockerRecovery: permissions.DockerRecovery, ProcessRecovery: permissions.ProcessRecovery}
}

func loadFeaturePermissions(root string) (FeaturePermissions, error) {
	return LoadFeaturePermissions(root)
}

func LoadFeaturePermissions(root string) (FeaturePermissions, error) {
	var permissions FeaturePermissions
	if err := readPrivateBounded(filepath.Join(root, "features.json"), &permissions, MaxFeaturePermissionBytes); err != nil {
		return FeaturePermissions{}, err
	}
	return permissions, permissions.Validate()
}

// SaveFeaturePermissions is a worker-owner configuration operation. It cannot
// be invoked through the remote feature protocol to grant the broker more power.
func SaveFeaturePermissions(root string, permissions FeaturePermissions) error {
	if err := permissions.Validate(); err != nil {
		return err
	}
	if permissions.TerminalProfile != nil && !terminalSupported() {
		return errors.New("remote terminal requires a supported worker and its installed native terminal provider on Windows")
	}
	encoded, err := json.Marshal(permissions)
	if err != nil {
		return err
	}
	if len(encoded) > MaxFeaturePermissionBytes {
		return errors.New("worker-local feature permissions exceed 1 MiB")
	}
	if err := PrivateDirectory(root); err != nil {
		return err
	}
	return WritePrivate(filepath.Join(root, "features.json"), permissions)
}
