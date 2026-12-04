package workflowapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

// ArtifactLoader reads a completed broker result using its scoped job grant.
type ArtifactLoader func(context.Context, string) (map[string][]byte, error)

// RetainArtifacts enables a durable local copy of published broker artifacts.
// Configure after restoring the optional run store, before handling requests.
func (service *Service) RetainArtifacts(load ArtifactLoader, retainFor func(api.Revision) bool) {
	if service.store != nil {
		service.loadArtifacts = load
		service.retainArtifactsFor = retainFor
	}
}

func (service *Service) retainArtifacts(id string, selection []string, recovering bool) (string, error) {
	path, err := service.store.artifactPath(id)
	if err != nil {
		return "", err
	}
	var artifacts map[string][]byte
	reusing := false
	if recovering {
		artifacts, err = readArtifactPayload(path, selection)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		reusing = err == nil
	}

	// Completion may coincide with the workflow deadline or service shutdown.
	// The worker has already returned a successful result.
	if !reusing {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(service.ctx), 5*time.Second)
		defer cancel()
		artifacts, err = service.loadArtifacts(ctx, id)
		if err != nil {
			return "", err
		}
		if err := validateArtifactPayload(selection, artifacts); err != nil {
			return "", err
		}
	}

	digest, err := artifactPayloadDigest(artifacts)
	if err != nil {
		return "", err
	}
	// An exclusive retry syncs the existing entry's directory before it
	// reports ErrExist. Accept that outcome only for a verified private copy.
	if err := infrastructure.WritePrivateJSONExclusive(path, artifacts); err != nil && (!reusing || !os.IsExist(err)) {
		return "", err
	}
	return digest, nil
}

func (service *Service) ArtifactResult(id string) ([]string, map[string][]byte, *api.APIError) {
	service.mu.Lock()
	defer service.mu.Unlock()

	service.prune(time.Now())
	record, found := service.runs[id]
	if !found {
		return nil, nil, problem(http.StatusNotFound, "run not found")
	}
	if _, failure := service.readRun(record); failure != nil {
		return nil, nil, failure
	}
	if record.run.FinishedAt == nil {
		return nil, nil, problem(http.StatusConflict, "run artifacts are available after the run completes")
	}
	if record.run.Status != "succeeded" {
		return nil, nil, nil
	}
	selection := slices.Clone(record.artifacts)
	if record.artifactDigest == "" {
		return selection, nil, nil
	}
	artifacts, err := service.store.readArtifacts(id, record.artifactDigest, selection)
	if err != nil {
		return nil, nil, problem(http.StatusServiceUnavailable, "retained workflow artifacts could not be verified")
	}
	return selection, artifacts, nil
}

func (store *RunStore) readArtifacts(id, expectedDigest string, selection []string) (map[string][]byte, error) {
	path, err := store.artifactPath(id)
	if err != nil {
		return nil, err
	}
	artifacts, err := readArtifactPayload(path, selection)
	if err != nil {
		return nil, err
	}
	digest, err := artifactPayloadDigest(artifacts)
	if err != nil || digest != expectedDigest {
		return nil, errors.New("workflow artifact payload digest changed")
	}
	return artifacts, nil
}

func readArtifactPayload(path string, selection []string) (map[string][]byte, error) {
	var artifacts map[string][]byte
	// Base64 expansion and bounded path metadata fit in the signed broker body limit.
	if err := infrastructure.ReadPrivateJSON(path, contract.MaxBody, &artifacts); err != nil {
		return nil, err
	}
	if err := validateArtifactPayload(selection, artifacts); err != nil {
		return nil, err
	}
	return artifacts, nil
}

func artifactPayloadDigest(artifacts map[string][]byte) (string, error) {
	data, err := json.Marshal(artifacts)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func validateArtifactPayload(selection []string, artifacts map[string][]byte) error {
	if len(selection) != len(artifacts) {
		return errors.New("broker returned an incomplete artifact selection")
	}
	for name := range artifacts {
		if !slices.Contains(selection, name) {
			return errors.New("broker returned an artifact outside the approved selection")
		}
	}
	return (contract.Result{Status: "success", Artifacts: artifacts}).Validate()
}

func (store *RunStore) artifactPath(id string) (string, error) {
	if !contract.ValidID(id) || !filepath.IsLocal(id) {
		return "", errors.New("invalid workflow artifact run ID")
	}
	return filepath.Join(store.artifactDirectory(), id+".json"), nil
}

func (store *RunStore) artifactDirectory() string {
	return filepath.Join(filepath.Dir(store.path), "workflow-artifacts")
}

func (store *RunStore) removeArtifacts(id string) error {
	path, err := store.artifactPath(id)
	if err != nil {
		return err
	}
	return removeRunFile(path)
}

func removeRunFile(path string) error {
	if err := infrastructure.ValidatePrivatePath(filepath.Dir(path), true); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (store *RunStore) sweepRunFiles(runs map[string]runRecord) error {
	if err := sweepRunFiles(store.artifactDirectory(), func(id string) bool {
		record := runs[id]
		return record.artifactDigest != "" ||
			record.brokerOwned && record.run.Status == "running" && len(record.artifacts) != 0
	}); err != nil {
		return err
	}
	return sweepRunFiles(store.monitorDirectory(), func(id string) bool { return runs[id].monitor != nil })
}

func sweepRunFiles(directory string, keep func(string) bool) error {
	if err := infrastructure.ValidatePrivatePath(directory, true); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".dockpipe-state-") && strings.HasSuffix(name, ".tmp") {
			if err := os.Remove(filepath.Join(directory, name)); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		id, recognized := strings.CutSuffix(name, ".json")
		if recognized && contract.ValidID(id) && filepath.IsLocal(id) && !keep(id) {
			if err := removeRunFile(filepath.Join(directory, name)); err != nil {
				return err
			}
		}
	}
	return nil
}
