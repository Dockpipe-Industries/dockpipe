package workflowapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const runStoreVersion = 1

// Allow for JSON escaping of bounded revisions, output, and artifact paths.
const maxRunStoreBytes = 32 << 20

type RunStore struct {
	path    string
	scope   string
	release func()
}

type savedWorkflowState struct {
	Version   int             `json:"version"`
	Scope     string          `json:"scope"`
	Revisions []savedRevision `json:"revisions"`
	Runs      []savedRun      `json:"runs"`
}

type savedRevision struct {
	Revision  api.Revision `json:"revision"`
	ExpiresAt time.Time    `json:"expires_at"`
}

type savedRun struct {
	Run                api.Run   `json:"run"`
	Artifacts          []string  `json:"artifacts,omitempty"`
	Command            bool      `json:"command,omitempty"`
	Kind               string    `json:"kind,omitempty"`
	ArtifactDigest     string    `json:"artifact_digest,omitempty"`
	Key                string    `json:"idempotency_key"`
	RequestFingerprint string    `json:"request_fingerprint"`
	ExpiresAt          time.Time `json:"expires_at,omitzero"`
	CancelRequestedAt  time.Time `json:"cancel_requested_at,omitzero"`
	ProfileBroker      string    `json:"profile_broker,omitempty"`
}

func OpenRunStore(root, workspace, fixedSource string) (*RunStore, error) {
	if err := infrastructure.PreparePrivateDirectory(root); err != nil {
		return nil, err
	}
	release, err := infrastructure.TryLockPrivateState(root, ".workflow-state.lock")
	if err != nil {
		return nil, fmt.Errorf("lock workflow state directory: %w", err)
	}

	return &RunStore{
		path:    filepath.Join(root, "workflow-state.json"),
		scope:   infrastructure.NativeExecutionDigest([]string{workspace, fixedSource}),
		release: release,
	}, nil
}

func (store *RunStore) Close() {
	store.release()
}

// RestoreState runs before the service starts accepting requests. A previously
// running record has an unknown outcome and is never dispatched on restore.
func (service *Service) RestoreState(store *RunStore) error {
	service.store = store
	var state savedWorkflowState
	if err := infrastructure.ReadPrivateJSON(store.path, maxRunStoreBytes, &state); err != nil {
		if os.IsNotExist(err) {
			if err := store.sweepRunFiles(service.runs); err != nil {
				return err
			}
			if service.saveState() {
				return nil
			}
			return service.storeErr
		}
		return err
	}

	if state.Version != runStoreVersion || state.Scope != store.scope ||
		len(state.Revisions) > maxRecords || len(state.Runs) > maxRecords {
		return errors.New("workflow state has an incompatible version, scope, or record count")
	}

	now := time.Now()
	for _, entry := range state.Revisions {
		revision := entry.Revision
		_, duplicate := service.revisions[revision.ID]
		if duplicate || !service.validRetainedRevision(revision) || entry.ExpiresAt.IsZero() {
			return errors.New("invalid saved workflow revision")
		}
		service.revisions[revision.ID] = revisionRecord{revision: revision, expiresAt: entry.ExpiresAt}
	}

	for _, entry := range state.Runs {
		run := entry.Run
		_, duplicateRun := service.runs[run.ID]
		_, duplicateKey := service.keys[entry.Key]
		digest, err := hex.DecodeString(entry.RequestFingerprint)
		if duplicateRun || duplicateKey || err != nil || len(digest) != sha256.Size ||
			run.ID == "" || len(run.ID) > 128 || run.RevisionID == "" || len(run.RevisionID) != 64 ||
			len(entry.Key) == 0 || len(entry.Key) > 128 || run.StartedAt.IsZero() || len(run.Output) > MaxOutputBytes || !validWorkflowArtifacts(entry.Artifacts) {
			return errors.New("invalid saved workflow run")
		}

		if !entry.CancelRequestedAt.IsZero() && (!run.CancelRequested || entry.CancelRequestedAt.Before(run.StartedAt) ||
			(run.FinishedAt != nil && run.FinishedAt.Before(entry.CancelRequestedAt))) {
			return errors.New("invalid saved workflow cancellation history")
		}

		if entry.ArtifactDigest != "" {
			digest, err := hex.DecodeString(entry.ArtifactDigest)
			if err != nil || len(digest) != sha256.Size || run.Status != "succeeded" || len(entry.Artifacts) == 0 {
				return errors.New("invalid saved workflow artifact reference")
			}
			if _, err := store.artifactPath(run.ID); err != nil {
				return err
			}
		}

		switch run.Status {
		case "running":
			run.Status = "interrupted"
			run.FailureReason = "execution outcome unknown after the service restarted"
			run.FinishedAt = &now
			entry.ExpiresAt = now.Add(retention)
		case "succeeded", "failed", "cancelled", "interrupted", "unknown":
			if run.FinishedAt == nil || entry.ExpiresAt.IsZero() {
				return errors.New("saved terminal workflow run lacks retention metadata")
			}
		default:
			return errors.New("unsupported saved workflow run state")
		}

		kind := entry.Kind
		revision := service.revisions[run.RevisionID].revision
		var monitor *contract.Job
		if entry.Run.Status != "running" && now.Before(entry.ExpiresAt) {
			monitor, err = store.readMonitor(run.ID, revision)
			if err != nil {
				return err
			}
		}
		if kind == "" {
			kind = revision.Kind
		}
		if kind == pairedProfileRevisionKind {
			fingerprint, err := hex.DecodeString(entry.ProfileBroker)
			if err != nil || len(fingerprint) != sha256.Size ||
				revision.PairedProfile != nil && revision.PairedProfile.BrokerFingerprint != entry.ProfileBroker {
				return errors.New("invalid saved paired profile broker")
			}
		} else if entry.ProfileBroker != "" {
			return errors.New("unexpected saved paired profile broker")
		}
		service.runs[run.ID] = runRecord{
			run: run, key: entry.Key, requestFingerprint: entry.RequestFingerprint, expiresAt: entry.ExpiresAt, artifacts: entry.Artifacts, artifactDigest: entry.ArtifactDigest,
			command: entry.Command || revision.Command != nil, kind: kind, profileBroker: entry.ProfileBroker,
			cancelRequestedAt: entry.CancelRequestedAt, monitor: monitor,
		}
		service.keys[entry.Key] = run.ID
	}

	service.prune(now)
	if service.storeErr != nil {
		return service.storeErr
	}
	if err := store.sweepRunFiles(service.runs); err != nil {
		return err
	}
	if !service.saveState() {
		return service.storeErr
	}
	return nil
}

func (service *Service) validRetainedRevision(revision api.Revision) bool {
	if revision.ID == "" || revision.ID != revision.Digest {
		return false
	}
	if !validWorkflowArtifacts(revision.Artifacts) || revision.Command != nil && len(revision.Artifacts) != 0 {
		return false
	}
	if revision.PairedProfile != nil {
		return validPairedProfileRevision(revision)
	}
	if revision.WorkspaceDelivery != nil {
		return validWorkspaceDeliveryRevision(revision)
	}
	if revision.Command != nil {
		if revision.Kind == environmentApplyRevisionKind {
			return validEnvironmentReviewSource(revision.YAML) && contract.ValidateReviewedCLIArguments(revision.Command.Arguments) == nil && revision.ID == environmentApplyFingerprint(revision)
		}
		return revision.Kind == commandRevisionKind && revision.YAML == "" &&
			contract.ValidateReviewedCLIArguments(revision.Command.Arguments) == nil &&
			revision.ID == commandFingerprint(revision.Command.Arguments, revision.Worker)
	}
	if revision.Kind != "" || len(revision.YAML) > MaxWorkflowBytes ||
		service.fixedSource != "" && revision.YAML != service.fixedSource {
		return false
	}
	return revision.ID == workflowFingerprint(revision)
}

// saveState runs under the service lock, except during startup. A write
// failure stops new execution admission until the operator restarts the service.
func (service *Service) saveState() bool {
	if service.store == nil {
		return true
	}

	state := savedWorkflowState{Version: runStoreVersion, Scope: service.store.scope}
	for _, revision := range service.revisions {
		state.Revisions = append(state.Revisions, savedRevision{
			Revision: revision.revision, ExpiresAt: revision.expiresAt,
		})
	}
	for _, record := range service.runs {
		state.Runs = append(state.Runs, savedRun{
			Run: record.run, Key: record.key, RequestFingerprint: record.requestFingerprint, ExpiresAt: record.expiresAt,
			Artifacts: record.artifacts, ArtifactDigest: record.artifactDigest, Command: record.command, Kind: record.kind, ProfileBroker: record.profileBroker,
			CancelRequestedAt: record.cancelRequestedAt,
		})
	}
	sort.Slice(state.Revisions, func(i, j int) bool { return state.Revisions[i].Revision.ID < state.Revisions[j].Revision.ID })
	sort.Slice(state.Runs, func(i, j int) bool { return state.Runs[i].Run.ID < state.Runs[j].Run.ID })
	if err := infrastructure.WritePrivateJSON(service.store.path, state); err != nil {
		service.storeErr = err
		return false
	}
	return true
}
