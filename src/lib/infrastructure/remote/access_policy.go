package remote

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

var errAccessDenied = errors.New("broker access policy denied this operation")

// IsAccessDenied reports whether the broker explicitly denied the operation.
func IsAccessDenied(err error) bool {
	return errors.Is(err, errAccessDenied)
}

type accessPolicyChange struct {
	Policy         contract.AccessPolicy `json:"policy"`
	ExpectedDigest string                `json:"expected_digest,omitempty"`
}

func (b *Broker) manageAccessPolicy(raw []byte, apply bool) (any, error) {
	var request accessPolicyChange
	if decodeFeature(raw, &request) != nil || request.Policy.Validate() != nil {
		return nil, errors.New("invalid access policy")
	}
	for _, group := range request.Policy.Groups {
		for _, member := range group.Members {
			if !b.accessEnrollment(member) {
				return nil, errors.New("access groups require current paired identities")
			}
		}
	}
	for _, rule := range request.Policy.Rules {
		if !b.accessEnrollment(rule.Source) || !b.accessEnrollment(rule.Destination) ||
			rule.ClientKey == b.state.Identity.PublicKey || rule.ClientTokenHash == b.state.AdminHash {
			return nil, errors.New("access policy requires current paired identities and a separate client credential")
		}
		if rule.User != nil && !b.ruleUserAllowed(rule) {
			return nil, errors.New("the access rule's network user must already be bound to the registered device")
		}
		for _, enrollment := range b.state.Nodes {
			if rule.ClientKey == enrollment.MachineKey || rule.ClientTokenHash == enrollment.TokenHash {
				return nil, errors.New("worker credentials cannot be used for client access")
			}
		}
	}

	// The digest binds the exact reviewed replacement and the installed policy.
	previous := b.state.AccessPolicy
	review, err := json.Marshal([]any{previous, request.Policy})
	if err != nil {
		return nil, err
	}
	digest := Hash(string(review))
	if apply {
		if request.ExpectedDigest != digest {
			return nil, errors.New("access policy preview changed; preview again")
		}
		b.installAccessPolicy(&request.Policy)
		saveErr := b.save()
		b.revokeScopedConnections()
		if saveErr != nil {
			return nil, saveErr
		}
	}
	return struct {
		Previous *contract.AccessPolicy `json:"previous"`
		Policy   contract.AccessPolicy  `json:"policy"`
		Digest   string                 `json:"digest"`
	}{previous, request.Policy, digest}, nil
}

// installAccessPolicy retires named bindings when the replacement removes the
// enrollment's last rule. Revoking a user alone must leave its binding in place.
func (b *Broker) installAccessPolicy(policy *contract.AccessPolicy) {
	// A replacement cannot transfer a previous approval to a new enrollment.
	for key := range b.batches {
		b.endBatch(key, "policy-replaced")
	}
	b.state.AccessPolicy = policy
	if len(b.state.NetworkUserClients) == 0 {
		return
	}

	retained := make(map[string]struct{})
	if policy != nil {
		for _, rule := range policy.Rules {
			retained[rule.ClientKey] = struct{}{}
		}
	}
	for key := range b.state.NetworkUserClients {
		if _, exists := retained[key]; !exists {
			delete(b.state.NetworkUserClients, key)
		}
	}
}

func (b *Broker) accessEnrollment(member contract.ConnectionMember) bool {
	enrollment, ok := b.state.Nodes[member.Node]
	return ok && enrollment.TokenHash != "" && enrollment.GuestGrant == "" &&
		b.enrollmentActive(enrollment, time.Now()) && remoteidentity.Fingerprint(enrollment.MachineKey) == member.Fingerprint
}

func (b *Broker) scopedClient(token string) (contract.AccessRule, bool) {
	if b.state.AccessPolicy != nil {
		for _, rule := range b.state.AccessPolicy.Rules {
			if matches(token, rule.ClientTokenHash) && b.accessEnrollment(rule.Source) {
				return rule, true
			}
		}
	}
	return contract.AccessRule{}, false
}

func (b *Broker) accessGrants(client, node, fingerprint string) []contract.AccessGrant {
	if _, bound := b.state.NetworkUserClients[client]; bound {
		if _, active := b.networkMembershipForClient(client); !active {
			return nil
		}
	}

	if policy := b.state.AccessPolicy; policy != nil {
		for _, rule := range policy.Rules {
			if rule.ClientKey == client && rule.Destination.Node == node &&
				(fingerprint == "" || fingerprint == rule.Destination.Fingerprint) &&
				policy.AllowsGroupAccess(rule.Source, rule.Destination) && b.ruleUserAllowed(rule) &&
				b.accessEnrollment(rule.Source) && b.accessEnrollment(rule.Destination) {
				return rule.Grants
			}
		}
	}
	return nil
}

func (b *Broker) ruleUserAllowed(rule contract.AccessRule) bool {
	if rule.User == nil {
		return true
	}

	membership, active := b.networkMembershipForClient(rule.ClientKey)
	return active && membership.NetworkUserIdentity == *rule.User
}

func (b *Broker) nodeAccessGroup(member contract.ConnectionMember) string {
	if policy := b.state.AccessPolicy; policy != nil && b.accessEnrollment(member) {
		if name, current := policy.AccessGroupFor(member); current && name != contract.UngroupedAccess {
			return name
		}
	}
	return ""
}

func workflowCatalogRequired(submission contract.Submission, client string) bool {
	return client != "" || submission.Target != (contract.FeatureTarget{})
}

func (b *Broker) workflowGrantRequired(submission contract.Submission, client string) bool {
	return client != "" || b.state.AccessPolicy != nil && submission.Target != (contract.FeatureTarget{})
}

func (b *Broker) awaitingWorkflowCatalog(submission contract.Submission) bool {
	target := submission.Target
	if target != (contract.FeatureTarget{}) && remoteidentity.Fingerprint(b.state.Nodes[submission.Node].MachineKey) != target.Fingerprint {
		// A replacement enrollment cannot republish the pinned identity.
		return false
	}
	catalog, exists := b.features.catalogs[submission.Node]
	if exists && target != (contract.FeatureTarget{}) && catalog.Target != target {
		return false
	}
	return !exists || catalog.TerminalOnly || !b.featureCatalogCurrent(catalog)
}

func (b *Broker) workerAllowsWorkflow(submission contract.Submission) bool {
	catalog, exists := b.features.catalogs[submission.Node]
	if !exists || !b.featureCatalogCurrent(catalog) {
		return false
	}
	if submission.BundleHash == "" {
		return slices.Contains(catalog.WorkflowProfiles, submission.Profile)
	}
	return catalog.WorkflowDelivery &&
		(submission.Target == (contract.FeatureTarget{}) ||
			catalog.Target == submission.Target && b.validateDeliveryTarget(submission) == nil)
}

func (b *Broker) scopedJobAllowed(job contract.Job) bool {
	if job.BatchID != "" {
		// Expiry and batch revocation gate assignment, not running jobs.
		return b.batchGrantAllows(job.RequestedBy, job.Submission)
	}
	return job.RequestedBy == "" ||
		b.clientAllowsWorkflow(job.RequestedBy, job.Submission, job.RequestedWorkerFingerprint)
}

func (b *Broker) clientAllowsWorkflow(client string, submission contract.Submission, fingerprint string) bool {
	if submission.BundleHash != "" && submission.Target == (contract.FeatureTarget{}) {
		return false
	}
	for _, grant := range b.accessGrants(client, submission.Node, fingerprint) {
		if grant.AllowsWorkflow(submission) || grant.Feature == "workflows.run" && b.localWorkflowAllows(client, submission, fingerprint) {
			return true
		}
	}
	return false
}

func (b *Broker) featureAllowed(client string, request contract.FeatureRequest) bool {
	feature, _, _ := strings.Cut(request.Action, ".")
	access := contract.FeatureAccess(request.Action)
	switch feature {
	case "files", "git":
	case "containers":
		return containerFeatureAllowed(b.accessGrants(client, request.Target.Node, request.Target.Fingerprint), request, access)
	default:
		return false
	}

	return hasAccess(b.accessGrants(client, request.Target.Node, request.Target.Fingerprint), feature+"."+access, request.Root)
}

func hasAccess(grants []contract.AccessGrant, feature, root string) bool {
	for _, grant := range grants {
		if grant.Feature == feature && grant.AllowsRoot(root) {
			return true
		}
	}
	return false
}

func (b *Broker) scopedOperator(ctx context.Context, admission operatorAdmission, path string, raw []byte) (any, error) {
	client := admission.scopedClient
	switch path {
	case contract.NetworkUsersPath, contract.NetworkUserChangeBeginPath, contract.NetworkUserChangeFinishPath:
		return b.networkUserOperator(path, raw, admission)
	case "/v1/desktop-catalog", "/v1/desktop-open", "/v1/desktop-status", "/v1/desktop-pulse",
		"/v1/desktop-close", "/v1/desktop-signal", contract.DesktopRelayTicketPath,
		contract.DesktopAdministratorApprovalPath, contract.DesktopAdministratorGrantPath, contract.DesktopAdministratorRelayTicketPath:
		return b.desktopOperator(path, raw, admission)
	case "/v1/terminal-input":
		return b.terminalInputAndWait(ctx, raw, admission)
	case "/v1/terminal-open", "/v1/terminal-pulse", "/v1/terminal-read", "/v1/terminal-resize",
		"/v1/terminal-close", "/v1/terminal-release":
		return b.terminalOperator(path, raw, admission)
	case "/v1/network-catalog", "/v1/network-connect", "/v1/network-pulse", "/v1/network-trust":
		return b.networkOperator(path, raw, admission)
	case "/v1/observe":
		return b.scopedObservation(client, raw)
	case "/v1/submit", contract.SubmissionFencePath:
		return b.operatorFor(path, raw, client)
	case "/v1/features-catalog", "/v1/features-read-submit", "/v1/features-write-submit",
		"/v1/features-read-status", "/v1/features-write-status", "/v1/features-cancel":
		return b.featureOperator(path, raw, admission)
	case "/v1/nodes":
		value, err := b.operator(path, raw)
		if err != nil {
			return nil, err
		}
		nodes := []contract.NodeStatus{}
		for _, node := range value.([]contract.NodeStatus) {
			grants := b.accessGrants(client, node.Node, node.Fingerprint)
			if len(grants) == 0 {
				continue
			}
			target := contract.FeatureTarget{Node: node.Node, Fingerprint: node.Fingerprint}
			node.Access = &contract.NodeAccess{
				DesktopView:          hasAccess(grants, "desktop.view", ""),
				Browser:              b.scopedNetworkAllowed(admission, target, ""),
				MonitoringSystem:     hasAccess(grants, "monitoring.system", ""),
				MonitoringContainers: hasAccess(grants, "monitoring.containers", ""),
			}
			nodes = append(nodes, node)
		}
		return nodes, nil
	case "/v1/jobs":
		value, err := b.operator(path, raw)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(value.([]contract.Job), func(job contract.Job) bool {
			return job.RequestedBy != client ||
				!b.clientAllowsWorkflow(client, job.Submission, job.RequestedWorkerFingerprint)
		}), nil
	case "/v1/group-list":
		return b.listGroupsFor(client), nil
	case "/v1/group-preview":
		var request contract.GroupPreview
		if err := decodeFeature(raw, &request); err != nil {
			return nil, err
		}
		return b.resolveGroupFor(request, client)
	case "/v1/job", "/v1/job-log", "/v1/cancel":
		request, err := decodeJobOperatorRequest(path, raw)
		if err != nil {
			return nil, errAccessDenied
		}
		job, _, err := b.lookupJob(request.ID)
		if err != nil || job.RequestedBy != client ||
			!b.clientAllowsWorkflow(client, job.Submission, job.RequestedWorkerFingerprint) {
			return nil, errAccessDenied
		}
		return b.operator(path, raw)
	default:
		return nil, errAccessDenied
	}
}

func scopedCatalog(catalog contract.FeatureCatalog, grants []contract.AccessGrant, includeWorkflowProfiles bool) contract.FeatureCatalog {
	roots := []contract.FeatureRoot{}
	for _, root := range catalog.Roots {
		root.FilesRead = root.FilesRead && hasAccess(grants, "files.read", root.ID)
		root.FilesWrite = root.FilesWrite && hasAccess(grants, "files.write", root.ID)
		root.GitRead = root.GitRead && hasAccess(grants, "git.read", root.ID)
		root.GitWrite = root.GitWrite && hasAccess(grants, "git.write", root.ID)
		root.GitPublish = root.GitPublish && hasAccess(grants, "git.publish", root.ID)
		root.Terminal = root.Terminal && hasAccess(grants, "terminal.host", root.ID)
		root.RestrictedTerminal = root.RestrictedTerminal && hasAccess(grants, "terminal.restricted", root.ID)
		root.RestrictedTerminalWrite = root.RestrictedTerminal && root.RestrictedTerminalWrite
		if root.FilesRead || root.FilesWrite || root.GitRead || root.GitWrite || root.GitPublish || root.Terminal || root.RestrictedTerminal ||
			slices.ContainsFunc(grants, func(grant contract.AccessGrant) bool {
				return grant.Feature == "workflows.run" && slices.Contains(grant.Roots, root.ID)
			}) {
			roots = append(roots, root)
		}
	}
	catalog.Roots = roots
	workerDockerRead := catalog.DockerRead
	catalog.DockerRead = catalog.DockerRead && hasAccess(grants, "containers.read", "")
	if catalog.DockerRead {
		for _, grant := range grants {
			if grant.Feature == "containers.read" && grant.Scope == "limit" {
				catalog.ScopedContainerReads = slices.Clone(grant.Containers)
			}
		}
	}
	catalog.DockerControl = catalog.DockerControl && hasAccess(grants, "containers.control", "")
	if catalog.DockerControl {
		for _, grant := range grants {
			if grant.Feature == "containers.control" && grant.Scope == "limit" {
				catalog.ScopedContainerControls = slices.Clone(grant.Containers)
			}
		}
	}
	catalog.ScopedTerminalContainers = nil
	allTerminalContainers := false
	if catalog.DockerExec && workerDockerRead {
		for _, grant := range grants {
			if grant.Feature == "terminal.container" {
				allTerminalContainers = grant.Scope == "all"
				catalog.ScopedTerminalContainers = slices.Clone(grant.Containers)
			}
		}
	}
	catalog.DockerExec = allTerminalContainers || len(catalog.ScopedTerminalContainers) != 0
	catalog.DockerRecovery = false
	if !catalog.DockerExec && !slices.ContainsFunc(roots, func(root contract.FeatureRoot) bool { return root.Terminal || root.RestrictedTerminal }) {
		catalog.TerminalEpoch = ""
	}
	catalog.ProcessRecovery = ""
	catalog.ContainerTerminals = nil
	catalog.HostTerminals = nil
	catalog.WorkflowDelivery = false
	if includeWorkflowProfiles {
		catalog.WorkflowProfiles = slices.DeleteFunc(slices.Clone(catalog.WorkflowProfiles), func(profile string) bool {
			return !profileGranted(grants, profile)
		})
	} else {
		catalog.WorkflowProfiles = nil
	}
	if len(catalog.Apps) != 0 {
		catalog.Apps = slices.DeleteFunc(slices.Clone(catalog.Apps), func(app contract.RemoteApp) bool {
			return !profileGranted(grants, app.Profile)
		})
	}
	return catalog
}

func profileGranted(grants []contract.AccessGrant, profile string) bool {
	submission := contract.Submission{Profile: profile}
	return slices.ContainsFunc(grants, func(grant contract.AccessGrant) bool {
		return grant.AllowsWorkflow(submission)
	})
}
