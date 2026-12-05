package infrastructure

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure/engineversion"
)

// LoadWorkflow reads a workflow YAML file from disk or from a gzip tar (see tryResolveWorkflowTarballURI)
// and parses it (including imports:).
func LoadWorkflow(path string) (*domain.Workflow, error) {
	return loadWorkflow(path, nil, nil)
}

// LoadWorkflowRevision fingerprints the source files read by the workflow parser.
// The caller gets the parsed workflow from those same bytes.
func LoadWorkflowRevision(path, workspace string) (*domain.Workflow, string, error) {
	return loadWorkflowRevision(path, workspace, false, nil)
}

func loadWorkflowRevision(path, workspace string, captureDelivery bool, captureSource func(string, []byte) error) (*domain.Workflow, string, error) {
	digest := sha256.New()
	encoder := json.NewEncoder(digest)
	if err := encoder.Encode(path); err != nil {
		return nil, "", err
	}
	var readFile func(string) ([]byte, error)
	if !strings.HasPrefix(path, "tar://") {
		root, err := reviewedWorkflowRoot(path, workspace)
		if err != nil {
			return nil, "", err
		}
		defer root.Close()
		readFile = func(name string) ([]byte, error) {
			if captureDelivery {
				return readDeliveryWorkflowFile(root, name, MaxWorkspaceDeliveryBytes)
			}
			return readReviewedWorkflowFile(root, name)
		}
	}
	var totalBytes, sourceCount int
	workflow, err := loadWorkflow(path, readFile, func(name string, data []byte) error {
		totalBytes += len(data)
		sourceCount++
		if totalBytes > 32<<20 || sourceCount > 1024 {
			return fmt.Errorf("reviewed workflow sources exceed the aggregate limit")
		}
		if captureSource != nil {
			if err := captureSource(name, data); err != nil {
				return err
			}
		}
		sum := sha256.Sum256(data)
		return encoder.Encode([2]string{name, hex.EncodeToString(sum[:])})
	})
	if err != nil {
		return nil, "", err
	}
	return workflow, hex.EncodeToString(digest.Sum(nil)), nil
}

func loadWorkflow(path string, readFile func(string) ([]byte, error), observe func(string, []byte) error) (*domain.Workflow, error) {
	if strings.HasPrefix(path, "tar://") {
		tarPath, entry, ok := SplitTarWorkflowURI(path)
		if !ok {
			return nil, fmt.Errorf("invalid tar workflow URI")
		}
		return loadWorkflowFromTarball(tarPath, entry, observe)
	}
	if readFile == nil {
		if err := checkPackageEngineFile(path); err != nil {
			return nil, err
		}
		readFile = os.ReadFile
	} else {
		manifestPath := filepath.Join(filepath.Dir(path), PackageManifestFilename)
		data, err := readFile(manifestPath)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if err == nil {
			if err := observe(manifestPath, data); err != nil {
				return nil, err
			}
			if err := checkPackageEngineManifest(data, engineversion.Current()); err != nil {
				return nil, err
			}
		}
	}
	if observe != nil {
		open := readFile
		readFile = func(name string) ([]byte, error) {
			data, err := open(name)
			if err == nil {
				err = observe(name, data)
			}
			return data, err
		}
	}
	data, err := readFile(path)
	if err != nil {
		return nil, err
	}
	return domain.ParseWorkflowFromDisk(data, filepath.Dir(path), readFile)
}

const maxReviewedWorkflowFileBytes = 8 << 20

func reviewedWorkflowRoot(path, workspace string) (*os.Root, error) {
	if !filepath.IsAbs(path) || !filepath.IsAbs(workspace) {
		return nil, fmt.Errorf("reviewed workflow paths must be absolute")
	}
	if relative, err := filepath.Rel(workspace, path); err == nil && filepath.IsLocal(relative) {
		return os.OpenRoot(workspace)
	}
	return os.OpenRoot(filepath.Dir(path))
}

func readReviewedWorkflowFile(root *os.Root, path string) ([]byte, error) {
	return readBoundedReviewedWorkflowFile(root, path, maxReviewedWorkflowFileBytes)
}

func readBoundedReviewedWorkflowFile(root *os.Root, path string, limit int) ([]byte, error) {
	relative, err := filepath.Rel(root.Name(), path)
	if err != nil || !filepath.IsLocal(relative) {
		return nil, fmt.Errorf("workflow import is outside its reviewed source root")
	}
	return readReviewedFileRelative(root, relative, limit, root.Stat)
}

func readReviewedFileRelative(root *os.Root, relative string, limit int, stat func(string) (os.FileInfo, error)) ([]byte, error) {
	before, err := stat(relative)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Size() > int64(limit) {
		return nil, fmt.Errorf("reviewed workflow input must be a bounded regular file")
	}
	file, err := openReviewedWorkflowFile(root, relative)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(before, info) || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("reviewed workflow input changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if len(data) > limit {
		return nil, fmt.Errorf("reviewed workflow input exceeds the size limit")
	}
	return data, err
}
