package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

type featureBrokerState struct {
	Schema     string                               `json:"schema"`
	Operations map[string]contract.FeatureOperation `json:"operations"`
}

const maxFeatureCancelFencesPerEnrollment = 4
const maxFeatureCancelFences = 32

// Once acknowledged, an exact cancellation stays durable. The lifetime bound
// limits new cancellation proofs instead of evicting old replay protection.
const maxFeatureCancellationHistory = 4096

type featureBroker struct {
	state                featureBrokerState
	catalogs             map[string]contract.FeatureCatalog
	admissions           map[string]operatorAdmission
	recoveries           map[string]operatorAdmission
	cancelOwners         map[string]string
	scopedOwners         map[string]string
	retiredCancellations map[string]featureReceipt
	// Preserve cutoffs from ledgers written before exact retirement receipts.
	cancellationReplayThrough time.Time
}

func (broker *Broker) loadFeatures() error {
	features := &featureBroker{
		state:    featureBrokerState{Schema: contract.FeatureVersion, Operations: map[string]contract.FeatureOperation{}},
		catalogs: map[string]contract.FeatureCatalog{}, admissions: map[string]operatorAdmission{}, recoveries: map[string]operatorAdmission{},
		cancelOwners: map[string]string{}, scopedOwners: map[string]string{},
		retiredCancellations: map[string]featureReceipt{},
	}
	path := filepath.Join(filepath.Dir(broker.path), "feature-operations.json")
	ledger, err := readFeatureLedger(path)
	if err != nil {
		// Older brokers must fail closed on ownership and replay metadata
		// they cannot enforce. Use a compatible binary for the saved state.
		return fmt.Errorf("load durable feature receipts: %w", err)
	}
	if ledger.CancellationReplayThrough != nil {
		features.cancellationReplayThrough = *ledger.CancellationReplayThrough
	}
	if ledger.RetiredCancellations != nil {
		features.retiredCancellations = ledger.RetiredCancellations
	}
	for id, receipt := range ledger.Records {
		if id != receipt.ID || receipt.validate() != nil {
			return errors.New("invalid stored feature receipt")
		}
		features.state.Operations[id] = receipt.metadataOperation()
		if receipt.CancelFenceOwner != "" {
			features.cancelOwners[id] = receipt.CancelFenceOwner
		}
		if receipt.ScopedOwner != "" {
			features.scopedOwners[id] = receipt.ScopedOwner
		}
	}
	if len(features.cancelOwners)+len(features.retiredCancellations) > maxFeatureCancellationHistory {
		return errors.New("invalid feature cancellation history size")
	}
	broker.features = features
	return nil
}

// Only the status route can read a reclaimed, expired mutation from the last
// durable snapshot. The caller never gets the payload or an execution lease.
func (broker *Broker) retainedFeatureStatus(reference contract.FeatureReference) (contract.FeatureOperation, string, bool) {
	receipt, retired := broker.features.retiredCancellations[reference.ID]
	if !retired {
		ledger, err := readFeatureLedger(filepath.Join(filepath.Dir(broker.path), "feature-operations.json"))
		if err != nil {
			return contract.FeatureOperation{}, "", false
		}
		var exists bool
		receipt, exists = ledger.Records[reference.ID]
		if !exists || time.Now().Before(receipt.Deadline) {
			return contract.FeatureOperation{}, "", false
		}
	}
	if receipt.ID != reference.ID || receipt.Target != reference.Target || receipt.validate() != nil {
		return contract.FeatureOperation{}, "", false
	}
	switch receipt.Status {
	case "success", "failure", "cancelled":
		owner := receipt.ScopedOwner
		if owner == "" {
			owner = receipt.CancelFenceOwner
		}
		return receipt.metadataOperation(), owner, true
	default:
		return contract.FeatureOperation{}, "", false
	}
}

func (broker *Broker) storeFeature(operation contract.FeatureOperation) error {
	encodedOperation, err := json.Marshal(operation)
	if err != nil || len(encodedOperation) > contract.MaxBody {
		return errors.New("feature operation exceeds the transport response budget")
	}
	previous, existed := broker.features.state.Operations[operation.Request.ID]
	broker.features.state.Operations[operation.Request.ID] = operation
	data, err := json.Marshal(broker.features.state)
	if err == nil && len(data) > contract.MaxFeatureStorage {
		err = errors.New("remote feature storage budget exhausted")
	}
	if err != nil {
		if existed {
			broker.features.state.Operations[operation.Request.ID] = previous
		} else {
			delete(broker.features.state.Operations, operation.Request.ID)
		}
		return err
	}
	if contract.FeatureAccess(operation.Request.Action) == "read" {
		return nil
	}
	ledger := featureLedger{
		Schema: contract.FeatureVersion, Records: map[string]featureReceipt{},
		RetiredCancellations: broker.features.retiredCancellations,
	}
	if !broker.features.cancellationReplayThrough.IsZero() {
		cutoff := broker.features.cancellationReplayThrough
		ledger.CancellationReplayThrough = &cutoff
	}
	for id, retained := range broker.features.state.Operations {
		if contract.FeatureAccess(retained.Request.Action) == "read" {
			continue
		}
		ledger.Records[id] = broker.featureReceipt(retained)
	}
	if err := WritePrivate(filepath.Join(filepath.Dir(broker.path), "feature-operations.json"), ledger); err != nil {
		broker.poisoned = true
		return err
	}
	return nil
}

func (broker *Broker) featureReceipt(operation contract.FeatureOperation) featureReceipt {
	digest := operation.ResultDigest
	if !operation.ReceiptOnly {
		digest = featureResultDigest(operation.Result)
	}

	receipt := receiptFor(operation.Request, operation.Status, operation.CancelRequested, digest)
	receipt.CancelFenceOwner = broker.features.cancelOwners[operation.Request.ID]
	receipt.ScopedOwner = broker.features.scopedOwners[operation.Request.ID]
	receipt.RecoveryRequested = operation.RecoveryRequested
	receipt.Reconciled = operation.Reconciled
	receipt.RecoveryChoice = operation.RecoveryChoice
	receipt.RecoveryResource = operation.RecoveryResource
	receipt.RecoveryError = operation.RecoveryError
	receipt.HostRecovery = operation.HostRecovery
	return receipt
}

func (broker *Broker) reclaimFeatures(now time.Time) {
	for id, operation := range broker.features.state.Operations {
		if now.Before(operation.Request.Deadline) || operation.Status == "running" || operation.Status == "unknown" || operation.Status == "queued" {
			continue
		}
		if operation.CancelledBeforeDispatch && broker.features.cancelOwners[id] != "" {
			broker.features.retiredCancellations[id] = broker.featureReceipt(operation)
		}
		delete(broker.features.state.Operations, id)
		delete(broker.features.admissions, id)
		delete(broker.features.cancelOwners, id)
		delete(broker.features.scopedOwners, id)
	}
	// The ledger publishes the move to exact retirement receipts atomically.
	// Until publication succeeds, a restart loads the original live proof.
}

func featureAdmissionDeadlineValid(now, deadline time.Time) bool {
	return now.Before(deadline) && deadline.Sub(now) <= contract.FeatureLifetime
}

func (broker *Broker) featureScopedOwner(admission operatorAdmission) (string, error) {
	if admission.scopedClient == "" || broker.checkOperatorAdmission(admission) != nil {
		return "", errAccessDenied
	}

	record := broker.scopedSessions[admission.session]
	// Bind the proof to the verified enrollment and named user. Session
	// refresh is allowed, but a different enrollment cannot recover it.
	identity := []string{"dockpipe.feature-cancel-owner/v1", record.key, record.tokenHash,
		record.source.Node, record.source.Fingerprint, record.user.Issuer, record.user.Subject}

	return Hash(strings.Join(identity, "\x00")), nil
}

func featureContainerControl(action string) bool {
	switch action {
	case "containers.start", "containers.stop", "containers.restart":
		return true
	default:
		return false
	}
}

func featureControlResource(request contract.FeatureRequest) (string, error) {
	if !featureContainerControl(request.Action) {
		return "", nil
	}
	var input featureContainerRequest
	if decodeFeature(request.Payload, &input) != nil || !validMachineNonce(input.Container) {
		return "", errors.New("invalid container recovery identity")
	}
	return input.Container, nil
}

func (broker *Broker) scopedMutationStatusAllowed(client string, operation contract.FeatureOperation) bool {
	request := operation.Request
	if !featureContainerControl(request.Action) {
		return broker.featureAllowed(client, request)
	}

	grants := broker.accessGrants(client, request.Target.Node, request.Target.Fingerprint)
	return validMachineNonce(operation.RecoveryResource) && slices.ContainsFunc(grants, func(grant contract.AccessGrant) bool {
		return grant.Feature == "containers.control" && grant.AllowsContainer(operation.RecoveryResource)
	})
}

func sameFeatureIntent(metadata, request contract.FeatureRequest) bool {
	return metadata.Reference() == request.Reference() && metadata.Root == request.Root &&
		metadata.Action == request.Action && metadata.Deadline.Equal(request.Deadline)
}

func (broker *Broker) retainedFeatureCancel(request contract.FeatureRequest, owner string) (contract.FeatureOperation, bool, error) {
	receipt, retired := broker.features.retiredCancellations[request.ID]
	if !retired {
		ledger, err := readFeatureLedger(filepath.Join(filepath.Dir(broker.path), "feature-operations.json"))
		if err != nil {
			return contract.FeatureOperation{}, false, err
		}
		var exists bool
		receipt, exists = ledger.Records[request.ID]
		if !exists || receipt.CancelFenceOwner == "" {
			return contract.FeatureOperation{}, false, nil
		}
	}
	if receipt.validate() != nil || !sameFeatureIntent(receipt.requestMetadata(), request) ||
		receipt.CancelFenceOwner != owner {
		return contract.FeatureOperation{}, false, errAccessDenied
	}

	return receipt.metadataOperation(), true, nil
}

func (broker *Broker) cancelFeatureIntent(raw []byte, admission operatorAdmission) (contract.FeatureOperation, error) {
	var request contract.FeatureRequest
	if decodeFeature(raw, &request) != nil || request.Validate() != nil || validateFeaturePayload(request) != nil ||
		contract.FeatureAccess(request.Action) == "read" {
		return contract.FeatureOperation{}, errors.New("invalid feature cancellation intent")
	}
	owner, err := broker.featureScopedOwner(admission)
	if err != nil || !broker.featureAllowed(admission.scopedClient, request) {
		return contract.FeatureOperation{}, errAccessDenied
	}

	operation, exists := broker.features.state.Operations[request.ID]
	if currentOwner, fenced := broker.features.cancelOwners[request.ID]; fenced {
		if owner != currentOwner || !sameFeatureIntent(operation.Request, request) {
			return contract.FeatureOperation{}, errAccessDenied
		}

		return operation, nil
	}
	if exists {
		if !sameOperatorSession(broker.features.admissions[request.ID], admission) ||
			!sameFeatureIntent(operation.Request, request) {
			return contract.FeatureOperation{}, errAccessDenied
		}
		if operation.Status != "queued" {
			return broker.cancelFeatureOperation(operation)
		}
	}

	now := time.Now().UTC()
	belowCutoff := !request.Deadline.After(broker.features.cancellationReplayThrough)
	_, retired := broker.features.retiredCancellations[request.ID]
	if !exists && (retired || belowCutoff || !featureAdmissionDeadlineValid(now, request.Deadline)) {
		if retired || belowCutoff || !now.Before(request.Deadline) {
			if retained, ok, err := broker.retainedFeatureCancel(request, owner); ok || err != nil {
				return retained, err
			}
		}
		return contract.FeatureOperation{}, errors.New("feature cancellation intent is outside its admission window")
	}
	var ownerCount int
	for _, currentOwner := range broker.features.cancelOwners {
		if currentOwner == owner {
			ownerCount++
		}
	}
	if ownerCount >= maxFeatureCancelFencesPerEnrollment || len(broker.features.cancelOwners) >= maxFeatureCancelFences ||
		len(broker.features.cancelOwners)+len(broker.features.retiredCancellations) >= maxFeatureCancellationHistory ||
		!exists && len(broker.features.state.Operations) >= contract.MaxJobs {
		if exists {
			// Already queued operations can still use ordinary cancellation
			// without creating another durable owner proof.
			return broker.cancelFeatureOperation(operation)
		}
		return contract.FeatureOperation{}, errors.New("remote feature cancellation capacity reached")
	}

	resource, err := featureControlResource(request)
	if err != nil {
		return contract.FeatureOperation{}, err
	}
	cancelled := &contract.FeatureResult{Status: "cancelled"}
	receipt := receiptFor(request, "cancelled", true, featureResultDigest(cancelled))
	receipt.CancelFenceOwner, receipt.ScopedOwner, receipt.RecoveryResource = owner, owner, resource
	operation = receipt.metadataOperation()
	previousOwner := broker.features.scopedOwners[request.ID]
	broker.features.cancelOwners[request.ID] = owner
	broker.features.scopedOwners[request.ID] = owner
	if err := broker.storeFeature(operation); err != nil {
		delete(broker.features.cancelOwners, request.ID)
		if previousOwner == "" {
			delete(broker.features.scopedOwners, request.ID)
		} else {
			broker.features.scopedOwners[request.ID] = previousOwner
		}
		return contract.FeatureOperation{}, err
	}
	delete(broker.features.admissions, request.ID)

	return operation, nil
}

func (broker *Broker) cancelFeatureOperation(operation contract.FeatureOperation) (contract.FeatureOperation, error) {
	operation.CancelRequested = true
	if operation.Status == "queued" {
		operation.Status = "cancelled"
		operation.Result = &contract.FeatureResult{Status: "cancelled"}
	}

	return operation, broker.storeFeature(operation)
}

func featureOperatorPath(path string) bool {
	return strings.HasPrefix(path, "/v1/features-")
}

func (broker *Broker) featureOperator(path string, raw []byte, admission operatorAdmission) (any, error) {
	value, err := broker.runFeatureOperator(path, raw, admission)
	if err != nil {
		return nil, err
	}

	return broker.containerFeatureReply(value, admission.scopedClient)
}

func (broker *Broker) runFeatureOperator(path string, raw []byte, admission operatorAdmission) (any, error) {
	broker.reclaimFeatures(time.Now())
	if path == "/v1/features-catalog" {
		var request struct {
			Schema                    string `json:"schema"`
			IncludeWorkflowOnly       bool   `json:"include_workflow_only,omitempty"`
			IncludeApps               bool   `json:"include_apps,omitempty"`
			IncludeWorkflowProfiles   bool   `json:"include_workflow_profiles,omitempty"`
			IncludeAccessChoices      bool   `json:"include_access_choices,omitempty"`
			IncludeScopedControls     bool   `json:"include_scoped_container_controls,omitempty"`
			IncludeScopedReads        bool   `json:"include_scoped_container_reads,omitempty"`
			IncludeRestrictedTerminal bool   `json:"include_restricted_terminals,omitempty"`
		}
		if decodeFeature(raw, &request) != nil || request.Schema != contract.FeatureVersion {
			return nil, errors.New("invalid feature catalog request")
		}
		if request.IncludeAccessChoices && admission.scopedClient != "" {
			return nil, errAccessDenied
		}
		catalogs := []contract.FeatureCatalog{}
		for _, catalog := range broker.features.catalogs {
			if catalog.WorkflowOnly && !request.IncludeWorkflowOnly {
				continue
			}
			if broker.featureCatalogCurrent(catalog) {
				// Binding grants are admission evidence, never delegated capabilities.
				catalog.BindingGrants = nil
				catalog.LocalBindingAudience = ""
				if request.IncludeAccessChoices && catalog.DockerRead {
					snapshot, err := broker.observeMachine(MonitoringRequest{Node: catalog.Target.Node, Fingerprint: catalog.Target.Fingerprint})
					if err == nil && snapshot.State == "live" && snapshot.Docker != nil {
						for _, container := range snapshot.Docker.Containers {
							if validMachineNonce(container.ID) {
								catalog.AccessContainers = append(catalog.AccessContainers, contract.FeatureContainerChoice{ID: container.ID, Name: container.Names})
							}
						}
					}
				}
				if !request.IncludeApps {
					catalog.Apps = nil
				}
				if !request.IncludeWorkflowProfiles {
					catalog.WorkflowProfiles = nil
					catalog.WorkflowDelivery = false
				}
				if !catalog.WorkflowOnly {
					catalog = broker.publishTerminalCatalog(catalog)
				}
				if admission.scopedClient != "" {
					grants := broker.accessGrants(admission.scopedClient, catalog.Target.Node, catalog.Target.Fingerprint)
					if len(grants) == 0 {
						continue
					}
					catalog = scopedCatalog(catalog, grants, request.IncludeWorkflowProfiles)
					if !request.IncludeScopedReads {
						catalog.ScopedContainerReads = nil
					}
					if !request.IncludeScopedControls && len(catalog.ScopedContainerControls) != 0 {
						catalog.DockerControl = false
						catalog.ScopedContainerControls = nil
					}
				}
				if !request.IncludeRestrictedTerminal {
					catalog.Roots = slices.Clone(catalog.Roots)
					for index := range catalog.Roots {
						catalog.Roots[index].RestrictedTerminal = false
						catalog.Roots[index].RestrictedTerminalWrite = false
					}
				}
				catalogs = append(catalogs, catalog)
			}
		}
		sort.Slice(catalogs, func(i, j int) bool { return catalogs[i].Target.Node < catalogs[j].Target.Node })
		return catalogs, nil
	}
	if path == "/v1/features-read-submit" || path == "/v1/features-write-submit" {
		var request contract.FeatureRequest
		if err := decodeFeature(raw, &request); err != nil || request.Validate() != nil || validateFeaturePayload(request) != nil {
			return nil, errors.New("invalid typed feature request")
		}
		if (contract.FeatureAccess(request.Action) == "read") != (path == "/v1/features-read-submit") {
			return nil, errors.New("feature access does not match authenticated route")
		}
		if admission.scopedClient != "" && !broker.featureAllowed(admission.scopedClient, request) {
			return nil, errAccessDenied
		}
		if previous, exists := broker.features.state.Operations[request.ID]; exists {
			if currentOwner, fenced := broker.features.cancelOwners[request.ID]; fenced {
				owner, err := broker.featureScopedOwner(admission)
				if err != nil || owner != currentOwner || !sameFeatureIntent(previous.Request, request) {
					return nil, errAccessDenied
				}

				return previous, nil
			}
			if admission.scopedClient != "" && !sameOperatorSession(broker.features.admissions[request.ID], admission) {
				return nil, errAccessDenied
			}
			return previous, nil
		}
		now := time.Now().UTC()
		if path == "/v1/features-write-submit" {
			if _, retired := broker.features.retiredCancellations[request.ID]; retired {
				return nil, errors.New("the exact mutation was cancelled before dispatch")
			}
			if !request.Deadline.After(broker.features.cancellationReplayThrough) {
				return nil, errors.New("mutation deadline is at or before the legacy cancellation cutoff")
			}
		}
		if !featureAdmissionDeadlineValid(now, request.Deadline) {
			return nil, errors.New("feature deadline must be within two minutes")
		}
		catalog, exists := broker.features.catalogs[request.Target.Node]
		if !exists || catalog.Target != request.Target || !broker.featureCatalogCurrent(catalog) || !featureCatalogAllows(catalog, request) {
			return nil, errors.New("selected machine, generation or feature grant is unavailable")
		}
		broker.reclaimFeatures(now)
		if len(broker.features.state.Operations) >= contract.MaxJobs {
			return nil, errors.New("remote feature operation capacity reached")
		}
		operation := contract.FeatureOperation{Request: request, Status: "queued"}
		if request.Action == "terminal.host-recover" {
			if err := broker.revokeHostTerminalRecovery(request); err != nil {
				return nil, err
			}
		}
		resource, err := featureControlResource(request)
		if err != nil {
			return nil, err
		}
		operation.RecoveryResource = resource
		if admission.scopedClient != "" && path == "/v1/features-write-submit" {
			owner, err := broker.featureScopedOwner(admission)
			if err != nil {
				return nil, err
			}
			broker.features.scopedOwners[request.ID] = owner
		}
		if err := broker.storeFeature(operation); err != nil {
			delete(broker.features.scopedOwners, request.ID)
			return nil, err
		}
		broker.features.admissions[request.ID] = admission
		return operation, nil
	}
	var reference contract.FeatureReference
	choice := "verify"
	reviewedResource := ""
	if path == "/v1/features-reconcile" {
		var recovery contract.FeatureRecoveryRequest
		if decodeFeature(raw, &recovery) != nil || recovery.FeatureReference.Validate() != nil ||
			recovery.Choice != "" && recovery.Choice != "verify" && recovery.Choice != "retire-container" {
			return nil, errors.New("invalid feature recovery request")
		}
		reference = recovery.FeatureReference
		if recovery.Choice != "" {
			choice = recovery.Choice
		}
		reviewedResource = recovery.Resource
	} else if err := decodeFeature(raw, &reference); err != nil || reference.Validate() != nil {
		if path == "/v1/features-cancel" {
			return broker.cancelFeatureIntent(raw, admission)
		}
		return nil, errors.New("invalid feature operation reference")
	}
	operation, exists := broker.features.state.Operations[reference.ID]
	scopedOwner := broker.features.scopedOwners[reference.ID]
	if scopedOwner == "" {
		scopedOwner = broker.features.cancelOwners[reference.ID]
	}
	if !exists && path == "/v1/features-write-status" {
		operation, scopedOwner, exists = broker.retainedFeatureStatus(reference)
	}
	if admission.scopedClient != "" {
		if !exists || operation.Request.Target != reference.Target {
			return nil, errAccessDenied
		}

		sameSession := sameOperatorSession(broker.features.admissions[reference.ID], admission)
		if path == "/v1/features-write-status" && scopedOwner != "" {
			owner, err := broker.featureScopedOwner(admission)
			if err != nil || owner != scopedOwner || !broker.scopedMutationStatusAllowed(admission.scopedClient, operation) {
				return nil, errAccessDenied
			}
			if !sameSession {
				return featureMetadataOperation(operation), nil
			}
		} else if !sameSession || !broker.featureAllowed(admission.scopedClient, operation.Request) {
			return nil, errAccessDenied
		}
	}
	if !exists || operation.Request.Target != reference.Target {
		return nil, errors.New("feature operation does not belong to this machine lifetime")
	}
	access := contract.FeatureAccess(operation.Request.Action)
	switch path {
	case "/v1/features-read-status", "/v1/features-write-status":
		if (access == "read") != (path == "/v1/features-read-status") {
			return nil, errors.New("feature status route cannot renew this operation")
		}
		if previous, exists := broker.features.admissions[reference.ID]; exists &&
			sameOperatorSession(previous, admission) {
			broker.features.admissions[reference.ID] = admission
		}
		if previous, exists := broker.features.recoveries[reference.ID]; exists && previous.session == admission.session && previous.generation == admission.generation {
			broker.features.recoveries[reference.ID] = admission
		}
		return operation, nil
	case "/v1/features-cancel":
		return broker.cancelFeatureOperation(operation)
	case "/v1/features-reconcile":
		if access == "read" || choice == "retire-container" && !strings.HasPrefix(operation.Request.Action, "containers.") {
			return nil, errors.New("recovery strategy does not match the captured mutation")
		}
		if choice == "retire-container" {
			catalog, exists := broker.features.catalogs[reference.Target.Node]
			if !exists || !broker.featureCatalogCurrent(catalog) || !catalog.DockerRecovery || catalog.Target.Fingerprint != reference.Target.Fingerprint ||
				!validMachineNonce(reviewedResource) || operation.RecoveryResource != reviewedResource {
				return nil, errors.New("container retirement requires its exact resource and an independent live worker recovery grant")
			}
		}
		if operation.Status == "queued" {
			operation.CancelRequested = true
			operation.Status = "cancelled"
			operation.Result = &contract.FeatureResult{Status: "cancelled"}
			delete(broker.features.admissions, reference.ID)
			if err := broker.storeFeature(operation); err != nil {
				return nil, err
			}
			return featureMetadataOperation(operation), nil
		}
		if operation.Status != "running" && operation.Status != "unknown" {
			return featureMetadataOperation(operation), nil
		}
		// Revocation is permanent for this captured intent. Status polling cannot
		// recreate the removed admission, and no new assignment can execute it.
		operation.CancelRequested = true
		operation.RecoveryRequested = true
		operation.RecoveryChoice = choice
		operation.RecoveryError = ""
		delete(broker.features.admissions, reference.ID)
		broker.features.recoveries[reference.ID] = admission
		if err := broker.storeFeature(operation); err != nil {
			return nil, err
		}
		return featureMetadataOperation(operation), nil
	default:
		return nil, errors.New("unknown operator feature operation")
	}
}

func (broker *Broker) featureCatalogCurrent(catalog contract.FeatureCatalog) bool {
	enrollment, exists := broker.state.Nodes[catalog.Target.Node]
	now := time.Now()
	return exists && broker.enrollmentActive(enrollment, now) && enrollment.TokenHash != "" && enrollment.MachineKey != "" &&
		remoteidentity.Fingerprint(enrollment.MachineKey) == catalog.Target.Fingerprint && now.Sub(catalog.ReceivedAt) <= contract.FeatureCatalogFreshness
}

func featureCatalogAllows(catalog contract.FeatureCatalog, request contract.FeatureRequest) bool {
	if catalog.WorkflowOnly || catalog.TerminalOnly {
		return false
	}

	access := contract.FeatureAccess(request.Action)
	if request.Action == "terminal.host-recover" {
		return terminalRoot(catalog, request.Root)
	}
	if strings.HasPrefix(request.Action, "containers.") {
		if request.Action == "containers.terminal-recover" {
			var payload terminalRecoveryPayload
			if decodeFeature(request.Payload, &payload) != nil {
				return false
			}
			return catalog.DockerRead && (payload.Retire && catalog.DockerRecovery || !payload.Retire && catalog.DockerExec)
		}
		return access == "read" && catalog.DockerRead || access == "write" && catalog.DockerControl
	}
	for _, root := range catalog.Roots {
		if root.ID != request.Root {
			continue
		}
		return root.AllowsWorkspaceFeature(request.Action)
	}
	return false
}

func (broker *Broker) featureLease(operation contract.FeatureOperation) contract.FeaturePulse {
	admission, exists := broker.features.admissions[operation.Request.ID]
	if !exists || operation.CancelRequested || !time.Now().Before(operation.Request.Deadline) {
		return contract.FeaturePulse{Cancel: true}
	}
	if admission.scopedClient != "" {
		if broker.checkOperatorAdmission(admission) != nil || !broker.featureAllowed(admission.scopedClient, operation.Request) {
			return contract.FeaturePulse{Cancel: true}
		}
	} else if broker.security == nil || broker.security.CheckAdmission(admission) != nil {
		return contract.FeaturePulse{Cancel: true}
	}
	catalog, exists := broker.features.catalogs[operation.Request.Target.Node]
	if !exists || !broker.featureCatalogCurrent(catalog) || catalog.Target != operation.Request.Target || !featureCatalogAllows(catalog, operation.Request) {
		return contract.FeaturePulse{Cancel: true}
	}
	until := time.Now().Add(contract.FeatureLease)
	if admission.deadline.Before(until) {
		until = admission.deadline
	}
	if operation.Request.Deadline.Before(until) {
		until = operation.Request.Deadline
	}
	return contract.FeaturePulse{LeaseMillis: time.Until(until).Milliseconds()}
}

func (broker *Broker) featureWorker(node, path string, raw []byte) (any, error) {
	enrollment := broker.state.Nodes[node]
	if enrollment.MachineKey == "" || enrollment.Revoked {
		return nil, errors.New("remote features require paired machine identities")
	}
	if path == "/v1/features-next" {
		broker.reclaimFeatures(time.Now())
		var catalog contract.FeatureCatalog
		if decodeFeature(raw, &catalog) != nil || catalog.Validate() != nil || len(catalog.ScopedTerminalContainers)+len(catalog.AccessContainers)+len(catalog.ScopedContainerControls)+len(catalog.ScopedContainerReads) != 0 || catalog.Target.Node != node || catalog.Target.Fingerprint != remoteidentity.Fingerprint(enrollment.MachineKey) {
			return nil, errors.New("invalid authenticated feature catalog")
		}
		if enrollment.GuestGrant != "" && (!catalog.WorkflowOnly || len(catalog.Apps) != 0) {
			return nil, errors.New("guests can only advertise workflow delivery")
		}
		for _, app := range catalog.Apps {
			if !slices.Contains(catalog.WorkflowProfiles, app.Profile) {
				return nil, errors.New("remote app must identify an advertised worker profile")
			}
		}

		catalog.ReceivedAt = time.Now().UTC()
		broker.features.catalogs[node] = catalog
		if catalog.WorkflowOnly {
			return nil, nil
		}
		// Recoveries do not execute work. An unrelated unknown receipt must not
		// prevent the worker from acknowledging the specifically revoked intent.
		for _, operation := range broker.features.state.Operations {
			if operation.Request.Target.Node == node && operation.RecoveryRequested && !operation.Reconciled &&
				(operation.Status == "running" || operation.Status == "unknown") {
				lease := broker.featureRecoveryLease(operation)
				if operation.RecoveryChoice == "retire-container" && lease.Cancel {
					return nil, nil
				}
				assignment := contract.FeatureAssignment{Request: featureMetadataOperation(operation).Request, Reconcile: true, RecoveryChoice: operation.RecoveryChoice, RecoveryResource: operation.RecoveryResource}
				if operation.RecoveryChoice == "retire-container" {
					assignment.LeaseMillis = lease.LeaseMillis
					admission := broker.features.recoveries[operation.Request.ID]
					assignment.Operator = Hash(fmt.Sprintf("%s:%d", admission.session, admission.generation))
				}
				return assignment, nil
			}
		}
		// One operation per worker serializes all root writes and container control.
		for _, operation := range broker.features.state.Operations {
			if operation.Request.Target.Node == node && (operation.Status == "running" || operation.Status == "unknown" && !operation.Reconciled) {
				lease := broker.featureLease(operation)
				if contract.FeatureAccess(operation.Request.Action) == "read" && (lease.Cancel || operation.Request.Target != catalog.Target) {
					operation.Status = "cancelled"
					operation.Result = &contract.FeatureResult{Status: "cancelled"}
					if err := broker.storeFeature(operation); err != nil {
						return nil, err
					}
					continue
				}
				if operation.Status == "running" && operation.Request.Target == catalog.Target && !lease.Cancel {
					return broker.featureAssignment(operation.Request, lease), nil
				}
				return nil, nil
			}
		}
		ids := make([]string, 0, len(broker.features.state.Operations))
		for id := range broker.features.state.Operations {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			operation := broker.features.state.Operations[id]
			if operation.Status != "queued" || operation.Request.Target.Node != node {
				continue
			}
			lease := broker.featureLease(operation)
			if lease.Cancel || operation.Request.Target != catalog.Target {
				operation.Status = "cancelled"
				operation.Result = &contract.FeatureResult{Status: "cancelled", Error: "Feature authority or worker generation changed before dispatch."}
				if err := broker.storeFeature(operation); err != nil {
					return nil, err
				}
				continue
			}
			operation.Status = "running"
			if err := broker.storeFeature(operation); err != nil {
				return nil, err
			}
			return broker.featureAssignment(operation.Request, lease), nil
		}
		return nil, nil
	}
	if path == "/v1/features-reconciled" {
		return broker.featureReconciled(node, raw)
	}
	if path == "/v1/features-recovery-pulse" {
		var reference contract.FeatureReference
		if decodeFeature(raw, &reference) != nil || reference.Validate() != nil || reference.Target.Node != node {
			return nil, errors.New("invalid recovery lease reference")
		}
		operation, exists := broker.features.state.Operations[reference.ID]
		if !exists || operation.Request.Target != reference.Target {
			return nil, errors.New("recovery operation identity changed")
		}
		return broker.featureRecoveryLease(operation), nil
	}
	if path == "/v1/features-recovery-failed" {
		return broker.featureRecoveryFailed(node, raw)
	}
	var reference contract.FeatureReference
	var completion contract.FeatureCompletion
	if path == "/v1/features-result" {
		// Results include native maps such as Docker labels. Their byte bound is
		// authoritative; request-schema object-field limits do not apply to data.
		if Decode(raw, &completion) != nil || completion.Result.Validate() != nil || completion.Deadline.IsZero() {
			return nil, errors.New("invalid feature completion")
		}
		if completion.ReceiptOnly {
			if len(completion.Result.Payload) != 0 || completion.ResultDigest != "" && !validMachineNonce(completion.ResultDigest) {
				return nil, errors.New("invalid recovered feature receipt")
			}
		} else if completion.ResultDigest != featureResultDigest(&completion.Result) {
			return nil, errors.New("feature result digest mismatch")
		}
		if completion.Reconciled && (!completion.ReceiptOnly || completion.Result.Status != "unknown") {
			return nil, errors.New("invalid reconciliation receipt")
		}
		reference = completion.Reference
	} else if decodeFeature(raw, &reference) != nil {
		return nil, errors.New("invalid feature reference")
	}
	operation, exists := broker.features.state.Operations[reference.ID]
	if !exists && path == "/v1/features-result" && completion.ReceiptOnly && (completion.Result.Status != "unknown" || completion.Reconciled) &&
		reference.Validate() == nil && reference.Target.Node == node && reference.Target.Fingerprint == remoteidentity.Fingerprint(enrollment.MachineKey) && !time.Now().Before(completion.Deadline) {
		// The paired worker may discard an expired metadata-only receipt. This
		// neither creates an operation nor authorizes execution of missing work.
		return contract.FeatureResultAck{Reference: reference, Expired: true}, nil
	}
	if reference.Validate() != nil || !exists || reference.Target.Node != node || reference.Target != operation.Request.Target || reference.Target.Fingerprint != remoteidentity.Fingerprint(enrollment.MachineKey) {
		return nil, errors.New("feature operation identity changed")
	}
	if path == "/v1/features-pulse" {
		if operation.Status != "running" {
			return contract.FeaturePulse{Cancel: true}, nil
		}
		// Pulses do not renew the operator admission or catalog grant. The worker
		// republishes its same catalog while running through a separate request.
		return broker.featureLease(operation), nil
	}
	if path != "/v1/features-result" {
		return nil, errors.New("unknown worker feature operation")
	}
	if operation.CancelledBeforeDispatch {
		return nil, errors.New("a cancelled feature intent was never dispatched")
	}
	if !completion.Deadline.Equal(operation.Request.Deadline) {
		return nil, errors.New("feature completion deadline changed")
	}
	if operation.Request.Action == "containers.terminal-recover" && completion.Result.Status == "success" && !completion.ReceiptOnly {
		if err := broker.completeContainerTerminalRecovery(operation.Request, completion.Result); err != nil {
			return nil, err
		}
	}
	if completion.RecoveryResource != "" {
		if !validMachineNonce(completion.RecoveryResource) || operation.RecoveryResource != "" && operation.RecoveryResource != completion.RecoveryResource {
			return nil, errors.New("completion changed the captured recovery resource")
		}
		if operation.RecoveryResource == "" && operation.Request.Action != "containers.terminal-recover" {
			return nil, errors.New("completion introduced an unrelated recovery resource")
		}
		operation.RecoveryResource = completion.RecoveryResource
	}
	if completion.Reconciled && !operation.Reconciled {
		return nil, errors.New("reconciliation requires the worker cleanup protocol")
	}
	if operation.Reconciled {
		if completion.HostRecovery != nil {
			return nil, errors.New("reconciled feature outcome cannot acquire a different terminal recovery result")
		}
		// A late pre-reconciliation completion cannot erase the acknowledgment
		// or relabel the unknown outcome as success.
		return contract.FeatureResultAck{Reference: reference, Expired: !time.Now().Before(operation.Request.Deadline)}, nil
	}
	if operation.Status != "running" && operation.Status != "unknown" {
		digest := operation.ResultDigest
		if !operation.ReceiptOnly {
			digest = featureResultDigest(operation.Result)
		}
		if digest != completion.ResultDigest {
			return nil, errors.New("feature result changed after publication")
		}
		if err := broker.acceptHostTerminalCompletion(&operation, completion); err != nil {
			return nil, err
		}
		return contract.FeatureResultAck{Reference: reference, Expired: !time.Now().Before(operation.Request.Deadline)}, nil
	}
	if err := broker.acceptHostTerminalCompletion(&operation, completion); err != nil {
		return nil, err
	}
	operation.Result = &completion.Result
	if completion.Result.Status == "unknown" && operation.RecoveryError != "" {
		result := completion.Result
		result.Error = recoveryFailureMessage(operation.RecoveryError)
		operation.Result = &result
	}
	operation.Status = completion.Result.Status
	operation.ReceiptOnly = operation.ReceiptOnly || completion.ReceiptOnly
	operation.ResultDigest = completion.ResultDigest
	if completion.ReceiptOnly {
		operation.Request = receiptFor(operation.Request, operation.Status, operation.CancelRequested, operation.ResultDigest).requestMetadata()
	}
	if err := broker.storeFeature(operation); err != nil {
		return nil, err
	}
	return contract.FeatureResultAck{Reference: reference, Expired: !time.Now().Before(operation.Request.Deadline)}, nil
}

func (broker *Broker) featureAssignment(request contract.FeatureRequest, lease contract.FeaturePulse) contract.FeatureAssignment {
	admission := broker.features.admissions[request.ID]
	return contract.FeatureAssignment{Request: request, LeaseMillis: lease.LeaseMillis,
		Operator: Hash(fmt.Sprintf("%s:%d", admission.session, admission.generation))}
}
