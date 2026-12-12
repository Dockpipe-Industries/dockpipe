package infrastructure

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
	"gopkg.in/yaml.v3"
)

const MaxWorkspaceDeliveryBytes = 128 << 10
const MaxWorkspaceDeliveryFiles = 128

type WorkspaceDeliverySelection struct {
	Files     []contract.BundleFileSelection
	Artifacts []string
}

// CaptureWorkspaceWorkflowBundle retains the bytes observed by scoped
// validation and captures additional files explicitly selected for review.
func CaptureWorkspaceWorkflowBundle(workspace, relative string, selection WorkspaceDeliverySelection) (contract.Bundle, string, error) {
	bundle := contract.Bundle{WorkflowFile: filepath.ToSlash(filepath.Clean(relative)), Artifacts: slices.Clone(selection.Artifacts)}
	if len(selection.Files) >= MaxWorkspaceDeliveryFiles {
		return contract.Bundle{}, "", fmt.Errorf("reviewed workflow file selection exceeds the delivery bounds")
	}
	files := make(map[string]contract.BundleFile)
	total := 0
	addFile := func(file contract.BundleFile) error {
		total += len(file.Data)
		if total > MaxWorkspaceDeliveryBytes || len(files) >= MaxWorkspaceDeliveryFiles {
			return fmt.Errorf("reviewed workflow files exceed the delivery bounds")
		}
		files[strings.ToLower(file.Path)] = file
		bundle.Files = append(bundle.Files, file)
		return nil
	}
	workflow, digest, err := validateWorkspaceWorkflow(workspace, relative, func(filename string, data []byte) error {
		name, err := filepath.Rel(workspace, filename)
		if err != nil || !contract.SafeBundlePath(filepath.ToSlash(name)) {
			return fmt.Errorf("reviewed source cannot be sent in a delivery bundle")
		}
		name = filepath.ToSlash(name)
		if filepath.Base(name) != PackageManifestFilename {
			var document struct {
				Imports []string `yaml:"imports"`
			}
			if err := yaml.Unmarshal(data, &document); err != nil {
				return err
			}
			for _, imported := range document.Imports {
				if strings.ContainsAny(imported, "\\:") {
					return fmt.Errorf("workflow import %q must use a portable forward-slash path", imported)
				}
			}
		}
		if previous, found := files[strings.ToLower(name)]; found {
			if previous.Path != name || !bytes.Equal(previous.Data, data) {
				return fmt.Errorf("reviewed source %q changed while preparing the delivery", name)
			}
			return nil
		}
		return addFile(contract.BundleFile{Path: name, Data: data})
	})
	if err != nil {
		return contract.Bundle{}, "", err
	}
	if workflow.ForwardSecrets != nil {
		return contract.Bundle{}, "", fmt.Errorf("forward_secrets requires an approved remote submit operation")
	}
	if len(selection.Files) != 0 {
		root, err := os.OpenRoot(workspace)
		if err != nil {
			return contract.Bundle{}, "", err
		}
		defer root.Close()
		for _, file := range selection.Files {
			name := filepath.ToSlash(filepath.Clean(file.Path))
			if !contract.SafeBundlePath(file.Path) || name != file.Path {
				return contract.Bundle{}, "", fmt.Errorf("invalid additional delivery file path")
			}
			if _, exists := files[strings.ToLower(name)]; exists {
				return contract.Bundle{}, "", fmt.Errorf("duplicate delivery file %q", name)
			}
			data, err := readDeliveryWorkflowFile(root, filepath.Join(workspace, filepath.FromSlash(name)), MaxWorkspaceDeliveryBytes-total)
			if err != nil {
				return contract.Bundle{}, "", fmt.Errorf("read additional delivery file %q: %w", name, err)
			}
			if err := addFile(contract.BundleFile{Path: name, Data: data, Executable: file.Executable}); err != nil {
				return contract.Bundle{}, "", err
			}
		}
	}
	slices.SortFunc(bundle.Files, func(a, b contract.BundleFile) int {
		return cmp.Compare(a.Path, b.Path)
	})
	if err := bundle.Validate(); err != nil {
		return contract.Bundle{}, "", err
	}
	if err := bundle.ValidatePackages(); err != nil {
		return contract.Bundle{}, "", err
	}
	return bundle, digest, nil
}

// ParseWorkspaceWorkflowBundle reconstructs the review plan from retained
// delivery bytes without reading the live workspace.
func ParseWorkspaceWorkflowBundle(bundle contract.Bundle) (*domain.Workflow, error) {
	files := make(map[string][]byte, len(bundle.Files))
	for _, file := range bundle.Files {
		files[file.Path] = file.Data
	}
	source, found := files[bundle.WorkflowFile]
	if !found {
		return nil, fmt.Errorf("workflow entry is absent from its reviewed bundle")
	}
	entry := filepath.FromSlash(bundle.WorkflowFile)
	return domain.ParseWorkflowFromDisk(source, filepath.Dir(entry), func(name string) ([]byte, error) {
		data, found := files[filepath.ToSlash(name)]
		if !found {
			return nil, fmt.Errorf("workflow import is absent from its reviewed bundle")
		}
		return data, nil
	})
}
