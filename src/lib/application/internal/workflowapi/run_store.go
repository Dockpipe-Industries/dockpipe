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

// Reserve room for the active run's escaped output and completion metadata.
const runCompletionReserve = 64 << 10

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
	Run                 api.Run   `json:"run"`
	Artifacts           []string  `json:"artifacts,omitempty"`
	Command             bool      `json:"command,omitempty"`
	Kind                string    `json:"kind,omitempty"`
	ArtifactDigest      string    `json:"artifact_digest,omitempty"`
	Key                 string    `json:"idempotency_key"`
	RequestFingerprint  string    `json:"request_fingerprint"`
	ExpiresAt           time.Time `json:"expires_at,omitzero"`
	CancelRequestedAt   time.Time `json:"cancel_requested_at,omitzero"`
	CancelUncertain     *bool     `json:"cancel_uncertain,omitempty"`
	ProfileBroker       string    `json:"profile_broker,omitempty"`
	SubmissionAuthority *string   `json:"submission_authority,omitempty"`
	BrokerOwned         *bool     `json:"broker_owned,omitempty"`
}

func validSubmissionAuthority(authority string) bool {
	digest, err := hex.DecodeString(authority)
	return err == nil && len(digest) == sha256.Size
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

// RestoreState runs before accepting requests. Broker-owned work is reconciled
// by ID. The service never dispatches a previously running record again.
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
			return service.publicationErr
		}
		return err
	}

	if state.Version != runStoreVersion || state.Scope != store.scope ||
		len(state.Revisions) > maxRecords || len(state.Runs) > maxRecords {
		return errors.New("workflow state has an incompatible version, scope, or record count")
	}

	now := time.Now()
	recovering := false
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

		// Run event sequence records their order. Persisted wall clocks can
		// move backwards between acceptance, cancellation, and completion.
		if !entry.CancelRequestedAt.IsZero() && !run.CancelRequested {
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

		revision := service.revisions[run.RevisionID].revision
		brokerOwned := false
		if entry.BrokerOwned != nil {
			brokerOwned = *entry.BrokerOwned
		} else if revision.ID != "" && service.brokerOwnsExecution != nil {
			brokerOwned = service.brokerOwnsExecution(revision)
		}
		var submissionAuthority string
		if entry.SubmissionAuthority != nil {
			submissionAuthority = *entry.SubmissionAuthority
			if !brokerOwned || submissionAuthority != "" && !validSubmissionAuthority(submissionAuthority) {
				return errors.New("invalid saved broker submission authority")
			}
		}

		switch run.Status {
		case "running":
			if brokerOwned && entry.SubmissionAuthority != nil && submissionAuthority == "" {
				// The new executor cannot dispatch without persisting its authority.
				run.Status = "failed"
				run.FailureReason = "the service restarted before the workflow submission could be sent"
				if run.CancelRequested {
					run.Status = "cancelled"
					run.FailureReason = ""
				}
				run.FinishedAt = &now
				entry.ExpiresAt = now.Add(retention)
			} else if brokerOwned {
				if service.reconcile == nil || revision.ID == "" || recovering {
					return errors.New("cannot safely reconcile the saved broker run")
				}
				recovering = true
			} else {
				run.Status = "interrupted"
				run.FailureReason = "execution outcome unknown after the service restarted"
				run.FinishedAt = &now
				entry.ExpiresAt = now.Add(retention)
			}
		case "succeeded", "failed", "cancelled", "interrupted", "unknown":
			if run.FinishedAt == nil || entry.ExpiresAt.IsZero() {
				return errors.New("saved terminal workflow run lacks retention metadata")
			}
		default:
			return errors.New("unsupported saved workflow run state")
		}

		kind := entry.Kind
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
		// Older active broker runs may already have sent a cancellation.
		// Recovery can resolve that uncertainty only with an exact broker cancellation.
		cancelUncertain := brokerOwned && run.Status == "running" &&
			(entry.CancelUncertain == nil || *entry.CancelUncertain)

		service.runs[run.ID] = runRecord{
			run: run, key: entry.Key, requestFingerprint: entry.RequestFingerprint, expiresAt: entry.ExpiresAt, artifacts: entry.Artifacts, artifactDigest: entry.ArtifactDigest,
			command: entry.Command || revision.Command != nil, kind: kind, profileBroker: entry.ProfileBroker,
			cancelRequestedAt: entry.CancelRequestedAt, cancelUncertain: cancelUncertain, monitor: monitor, brokerOwned: brokerOwned,
			submissionAuthority: submissionAuthority, submissionTracked: entry.SubmissionAuthority != nil,
		}
		service.keys[entry.Key] = run.ID
	}

	service.prune(now)
	if service.cleanupErr != nil {
		return service.cleanupErr
	}
	if err := store.sweepRunFiles(service.runs); err != nil {
		return err
	}
	if !service.saveState() {
		return service.publicationErr
	}
	service.active = recovering
	return nil
}

// ResumeBrokerRuns starts recovery after the run store and retention readers
// have been configured, before the server accepts requests.
func (service *Service) ResumeBrokerRuns() {
	if !service.active {
		return
	}
	for id, record := range service.runs {
		if record.brokerOwned && record.run.Status == "running" {
			revision := service.revisions[record.run.RevisionID].revision
			service.workers.Go(func() {
				service.reconcileRun(id, revision)
			})
			return
		}
	}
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

// stateAvailable is called under the service lock after pruning.
func (service *Service) stateAvailable() bool {
	return service.cleanupErr == nil && (service.publicationErr == nil || service.saveState())
}

// saveState runs under the service lock, except during startup. A write
// failure stops new execution admission until publication succeeds or the service restarts.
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
	writeLimit := int64(maxRunStoreBytes)
	for _, record := range service.runs {
		var cancelUncertain *bool
		var submissionAuthority *string
		if record.submissionTracked {
			submissionAuthority = new(record.submissionAuthority)
		}
		if record.run.Status == "running" {
			writeLimit = maxRunStoreBytes - runCompletionReserve
			if record.brokerOwned {
				cancelUncertain = new(record.cancelUncertain)
			}
		}
		state.Runs = append(state.Runs, savedRun{
			Run: record.run, Key: record.key, RequestFingerprint: record.requestFingerprint, ExpiresAt: record.expiresAt,
			Artifacts: record.artifacts, ArtifactDigest: record.artifactDigest, Command: record.command, Kind: record.kind, ProfileBroker: record.profileBroker,
			CancelRequestedAt: record.cancelRequestedAt, CancelUncertain: cancelUncertain, BrokerOwned: new(record.brokerOwned),
			SubmissionAuthority: submissionAuthority,
		})
	}
	sort.Slice(state.Revisions, func(i, j int) bool { return state.Revisions[i].Revision.ID < state.Revisions[j].Revision.ID })
	sort.Slice(state.Runs, func(i, j int) bool { return state.Runs[i].Run.ID < state.Runs[j].Run.ID })
	service.publicationErr = infrastructure.WritePrivateJSONLimited(service.store.path, writeLimit, state)
	if service.publicationErr != nil {
		return false
	}
	for id, record := range service.runs {
		if record.pendingTerminal {
			record.pendingTerminal = false
			service.runs[id] = record
		}
	}
	return true
}
