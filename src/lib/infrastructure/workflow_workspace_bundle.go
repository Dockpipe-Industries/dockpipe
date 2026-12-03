package infrastructure

import (
	"bytes"
	"cmp"
	"fmt"
	"path/filepath"
	"slices"

	"dockpipe/src/lib/domain"
	contract "dockpipe/src/lib/domain/remote"
)

const MaxWorkspaceDeliveryBytes = 128 << 10
const MaxWorkspaceDeliveryFiles = 128

// CaptureWorkspaceWorkflowBundle retains the bytes observed by the same scoped
// validation pass that produces the source fingerprint.
func CaptureWorkspaceWorkflowBundle(workspace, relative string, artifacts []string) (contract.Bundle, string, error) {
	bundle := contract.Bundle{WorkflowFile: filepath.ToSlash(filepath.Clean(relative)), Artifacts: slices.Clone(artifacts)}
	files := make(map[string][]byte)
	total := 0
	_, digest, err := validateWorkspaceWorkflow(workspace, relative, func(filename string, data []byte) error {
		name, err := filepath.Rel(workspace, filename)
		if err != nil || !contract.SafeBundlePath(filepath.ToSlash(name)) {
			return fmt.Errorf("reviewed source cannot be sent in a delivery bundle")
		}
		name = filepath.ToSlash(name)
		if previous, found := files[name]; found {
			if !bytes.Equal(previous, data) {
				return fmt.Errorf("reviewed source %q changed while preparing the delivery", name)
			}
			return nil
		}
		total += len(data)
		if total > MaxWorkspaceDeliveryBytes || len(files) >= MaxWorkspaceDeliveryFiles {
			return fmt.Errorf("reviewed workflow source exceeds the delivery bounds")
		}
		files[name] = data
		bundle.Files = append(bundle.Files, contract.BundleFile{Path: name, Data: data})
		return nil
	})
	if err != nil {
		return contract.Bundle{}, "", err
	}
	slices.SortFunc(bundle.Files, func(a, b contract.BundleFile) int {
		return cmp.Compare(a.Path, b.Path)
	})
	if err := bundle.Validate(); err != nil {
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
