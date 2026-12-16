package remote

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

// ErrTerminalEpochChanged is a confirmed rejection of a terminal open in an old broker epoch.
var ErrTerminalEpochChanged = errors.New("the terminal catalog expired after the broker restarted; refresh it before opening a terminal")

// ErrTerminalReferenceObsolete confirms a close or release cannot address an
// earlier broker epoch. It does not attest to native worker cleanup.
var ErrTerminalReferenceObsolete = errors.New("the terminal reference belongs to an earlier broker epoch")

func terminalEpochRejection(path string) error {
	switch path {
	case "/v1/terminal-open":
		return ErrTerminalEpochChanged
	case "/v1/terminal-close", "/v1/terminal-release":
		return ErrTerminalReferenceObsolete
	default:
		return nil
	}
}

const maxTerminalRetirementReceipts = 512

type terminalBroker struct {
	epoch    string
	records  map[string]*terminalRecord
	catalogs map[string]contract.FeatureCatalog
	retired  []terminalRetirement
}

type terminalRetirement struct {
	view  contract.TerminalView
	owner operatorAdmission
}

func (state *terminalBroker) retiredTerminal(id string) (terminalRetirement, bool) {
	index := slices.IndexFunc(state.retired, func(receipt terminalRetirement) bool {
		return receipt.view.Reference.ID == id
	})
	if index < 0 {
		return terminalRetirement{}, false
	}
	return state.retired[index], true
}

func (state *terminalBroker) retireExpiredTerminals(now time.Time) {
	for id, record := range state.records {
		if !record.released || now.Before(record.open.Deadline) {
			continue
		}

		// Only proven closed records reach release. Keep bounded, owner-bound
		// retry receipts with no terminal buffer or input.
		view, _ := record.view(nil)
		if len(state.retired) == maxTerminalRetirementReceipts {
			state.retired = slices.Delete(state.retired, 0, 1)
		}
		state.retired = append(state.retired, terminalRetirement{view: view, owner: record.admission})
		delete(state.records, id)
	}
}

type terminalRecord struct {
	open            contract.TerminalOpen
	admission       operatorAdmission
	state           string
	reason          string
	close           bool
	released        bool
	input           *contract.TerminalInput
	pendingSequence uint64
	pendingDigest   string
	ackSequence     uint64
	ackDigest       string
	columns         int
	rows            int
	output          *terminalBuffer
	finalCursor     uint64
	changed         chan struct{}
	inputWaiting    bool
}

func (record *terminalRecord) notify() {
	if record.changed != nil {
		close(record.changed)
	}
	record.changed = make(chan struct{})
}

func (record *terminalRecord) release() {
	if record.input != nil {
		clear(record.input.Data)
	}
	if record.output != nil {
		record.finalCursor = record.output.end
		clear(record.output.data[:])
	}
	record.input, record.output, record.released = nil, nil, true
	record.notify()
}

func (broker *Broker) terminalState() *terminalBroker {
	if broker.terminals == nil {
		// Fresh random epoch is intentionally not persisted. Old open intents
		// cannot recreate shells or replay input after a broker restart.
		epoch := Hash(rand.Text())
		broker.terminals = &terminalBroker{epoch: epoch, records: map[string]*terminalRecord{}, catalogs: map[string]contract.FeatureCatalog{}}
	}
	return broker.terminals
}

func terminalPath(path string) bool {
	return strings.HasPrefix(path, "/v1/terminal-")
}

func (broker *Broker) publishTerminalCatalog(catalog contract.FeatureCatalog) contract.FeatureCatalog {
	state := broker.terminalState()
	terminal, connected := state.catalogs[catalog.Target.Node]
	available := connected && terminal.Target == catalog.Target && broker.featureCatalogCurrent(terminal)
	catalog.Roots = append([]contract.FeatureRoot(nil), catalog.Roots...)
	for index := range catalog.Roots {
		root := &catalog.Roots[index]
		if catalog.TerminalOnly {
			root.FilesRead = false
			root.FilesWrite = false
			root.GitRead = false
			root.GitWrite = false
			root.GitPublish = false
		}

		root.Terminal = root.Terminal && available
		verified := terminalRootEntry(terminal, root.ID)
		root.RestrictedTerminal = available && verified.RestrictedTerminal
		root.RestrictedTerminalWrite = root.RestrictedTerminal && verified.RestrictedTerminalWrite
	}
	catalog.DockerExec = catalog.DockerExec && available
	if available {
		catalog.TerminalEpoch = state.epoch
	}
	return catalog
}

func terminalRoot(catalog contract.FeatureCatalog, root string) bool {
	return terminalRootEntry(catalog, root).Terminal
}

func terminalRootEntry(catalog contract.FeatureCatalog, root string) contract.FeatureRoot {
	for _, grant := range catalog.Roots {
		if grant.ID == root {
			return grant
		}
	}
	return contract.FeatureRoot{}
}

func terminalSelectionAllowed(catalog contract.FeatureCatalog, request contract.TerminalOpen) bool {
	if request.Container != "" {
		return catalog.DockerExec && catalog.DockerRead && request.Root == ""
	}
	if request.Restricted {
		return terminalRootEntry(catalog, request.Root).RestrictedTerminal
	}
	return terminalRoot(catalog, request.Root)
}

func (record *terminalRecord) view(cursor *uint64) (contract.TerminalView, error) {
	view := contract.TerminalView{End: record.finalCursor}
	if record.output != nil {
		view.End = record.output.end
	}
	if cursor != nil && record.output != nil {
		var err error
		view, err = record.output.read(*cursor)
		if err != nil {
			return view, err
		}
	}
	if cursor != nil && record.output == nil && record.released {
		view.Cursor, view.Oldest, view.Truncated = record.finalCursor, record.finalCursor, *cursor < record.finalCursor
	}
	view.Reference, view.State, view.AckSequence, view.Reason = record.open.Reference(), record.state, record.ackSequence, record.reason
	return view, nil
}

func (broker *Broker) terminalOperator(path string, raw []byte, admission operatorAdmission) (any, error) {
	state := broker.terminalState()
	now := time.Now()
	state.retireExpiredTerminals(now)
	if path == "/v1/terminal-open" {
		var request contract.TerminalOpen
		if decodeFeature(raw, &request) != nil || request.Validate() != nil {
			return nil, errors.New("invalid terminal open intent")
		}
		if request.Epoch != state.epoch {
			return nil, ErrTerminalEpochChanged
		}
		if !broker.scopedTerminalAllowed(admission, request) {
			return nil, errAccessDenied
		}
		if previous := state.records[request.ID]; previous != nil {
			if !terminalOwner(previous, admission) {
				return nil, errors.New("terminal belongs to another OS session")
			}
			return previous.view(nil)
		}
		if _, retired := state.retiredTerminal(request.ID); retired {
			return nil, errors.New("the original terminal open has been retired")
		}
		catalog, exists := state.catalogs[request.Target.Node]
		if !now.Before(request.Deadline) || request.Deadline.Sub(now) > contract.FeatureLifetime || !exists ||
			catalog.Target != request.Target || !broker.featureCatalogCurrent(catalog) || !terminalSelectionAllowed(catalog, request) {
			return nil, errors.New("terminal target, grant, or open deadline is unavailable")
		}
		retained, onNode := 0, 0
		for _, record := range state.records {
			if record.released {
				continue
			}
			retained++
			if record.open.Target.Node == request.Target.Node {
				onNode++
			}
		}
		if retained >= contract.MaxTerminalBrokerSessions || onNode >= contract.MaxTerminalSessions || len(state.records) >= 512 {
			return nil, errors.New("terminal session capacity reached")
		}
		record := &terminalRecord{open: request, admission: admission, state: "queued", columns: request.Columns, rows: request.Rows, output: &terminalBuffer{}}
		state.records[request.ID] = record
		return record.view(nil)
	}
	var reference contract.TerminalReference
	var input contract.TerminalInput
	var resize contract.TerminalResize
	var read contract.TerminalRead
	var releaseOpen contract.TerminalOpen
	var err error
	switch path {
	case "/v1/terminal-input":
		err = decodeFeature(raw, &input)
		reference = input.Reference
		if err == nil {
			err = input.Validate()
		}
	case "/v1/terminal-resize":
		err = decodeFeature(raw, &resize)
		reference = resize.Reference
		if !contract.ValidTerminalSize(resize.Columns, resize.Rows) {
			err = errors.New("invalid terminal size")
		}
	case "/v1/terminal-read", "/v1/terminal-pulse":
		err = decodeFeature(raw, &read)
		reference = read.Reference
	case "/v1/terminal-close":
		err = decodeFeature(raw, &reference)
	case "/v1/terminal-release":
		err = decodeFeature(raw, &reference)
		if err != nil {
			err = decodeFeature(raw, &releaseOpen)
			if err == nil {
				err = releaseOpen.Validate()
				reference = releaseOpen.Reference()
			}
		}
	default:
		return nil, errors.New("unknown terminal operator action")
	}
	if err != nil || reference.Validate() != nil {
		return nil, errors.New("invalid terminal reference")
	}
	if reference.Epoch != state.epoch {
		if terminalEpochRejection(path) == ErrTerminalReferenceObsolete {
			return nil, ErrTerminalReferenceObsolete
		}
		return nil, errors.New("invalid terminal reference")
	}
	record := state.records[reference.ID]
	if record == nil && (path == "/v1/terminal-close" || path == "/v1/terminal-release") {
		if receipt, retired := state.retiredTerminal(reference.ID); retired {
			if receipt.view.Reference != reference || !sameOperatorSession(receipt.owner, admission) {
				return nil, errAccessDenied
			}
			return receipt.view, nil
		}
		if path == "/v1/terminal-release" && releaseOpen.ID != "" {
			if !broker.scopedTerminalAllowed(admission, releaseOpen) {
				return nil, errAccessDenied
			}
			// A full intent binds the deadline to the reference. A reference
			// alone cannot rule out an open whose request is still in flight.
			if now.Before(releaseOpen.Deadline) {
				return nil, errors.New("the original terminal open is still admissible")
			}
			return contract.TerminalView{Reference: reference, State: "closed"}, nil
		}
	}
	if record == nil || record.open.Reference() != reference || !terminalOwner(record, admission) {
		return nil, errors.New("terminal does not belong to this target and OS session")
	}
	if path == "/v1/terminal-release" {
		if record.state != "closed" {
			return nil, errors.New("terminal cleanup has not completed")
		}
		record.release()
		return record.view(nil)
	}
	if path == "/v1/terminal-close" {
		record.close = true
		record.notify()
		if record.state == "queued" {
			record.state, record.reason = "closed", "closed"
			if record.input != nil {
				clear(record.input.Data)
				record.input = nil
			}
		}
		return record.view(nil)
	}
	// Cleanup by the original authenticated session remains available after
	// its action grant is revoked. Reading and control still require the grant.
	if !broker.scopedTerminalAllowed(admission, record.open) {
		return nil, errAccessDenied
	}
	if path == "/v1/terminal-read" {
		return record.view(&read.Cursor)
	}
	if record.close || record.released || record.state == "closed" || record.state == "unknown" {
		if path == "/v1/terminal-pulse" {
			return record.view(&read.Cursor)
		}
		return record.view(nil)
	}
	// Only these execute-scoped calls renew an existing owner's authority.
	record.admission = admission
	if path == "/v1/terminal-input" {
		digest := contract.TerminalInputDigest(input.Data)
		if input.Sequence == record.ackSequence && digest == record.ackDigest {
			return record.view(nil)
		}
		if record.input != nil {
			if input.Sequence == record.input.Sequence && digest == contract.TerminalInputDigest(record.input.Data) {
				return record.view(nil)
			}
			if input.Sequence == record.input.Sequence {
				record.close = true
				record.notify()
			}
			return nil, errors.New("terminal input pending or changed retry")
		}
		if input.Sequence != record.ackSequence+1 {
			if input.Sequence == record.ackSequence {
				record.close = true
				record.notify()
			}
			return nil, errors.New("terminal input sequence is not next")
		}
		input.Data = append([]byte(nil), input.Data...)
		record.input = &input
		record.pendingSequence, record.pendingDigest = input.Sequence, digest
	}
	if path == "/v1/terminal-resize" {
		record.columns, record.rows = resize.Columns, resize.Rows
	}
	if path == "/v1/terminal-pulse" {
		return record.view(&read.Cursor)
	}
	return record.view(nil)
}

func terminalOwner(record *terminalRecord, admission operatorAdmission) bool {
	return sameOperatorSession(record.admission, admission)
}

func (broker *Broker) terminalLease(record *terminalRecord) int64 {
	if record.close || record.released || record.state == "closed" || record.state == "unknown" || broker.checkOperatorAdmission(record.admission) != nil || !broker.scopedTerminalAllowed(record.admission, record.open) {
		return 0
	}
	catalog, exists := broker.terminalState().catalogs[record.open.Target.Node]
	if !exists || catalog.Target != record.open.Target || !broker.featureCatalogCurrent(catalog) || !terminalSelectionAllowed(catalog, record.open) {
		return 0
	}
	until := time.Now().Add(contract.FeatureLease)
	if record.admission.deadline.Before(until) {
		until = record.admission.deadline
	}
	if (record.state == "queued" || record.state == "opening") && record.open.Deadline.Before(until) {
		until = record.open.Deadline
	}
	return max(int64(0), time.Until(until).Milliseconds())
}

func (broker *Broker) mergeTerminalHeartbeat(node string, catalog contract.FeatureCatalog) {
	previous, exists := broker.features.catalogs[node]
	current := exists && !previous.TerminalOnly && broker.featureCatalogCurrent(previous)
	hasWorkflows := previous.WorkflowDelivery || len(previous.WorkflowProfiles) > 0
	if current && hasWorkflows && previous.Target != catalog.Target {
		// Cleanup reports from an old target are still processed by the caller.
		return
	}

	catalog.TerminalOnly = true
	catalog.WorkflowDelivery = false
	catalog.WorkflowProfiles = nil
	catalog.Apps = nil
	catalog.ContainerTerminals = nil
	catalog.HostTerminals = nil
	// Only the feature worker publishes durable recovery discovery. A terminal
	// heartbeat renews its matching catalog without erasing those references.
	if exists && previous.Target == catalog.Target {
		catalog.ContainerTerminals = append([]contract.ContainerTerminalReference(nil), previous.ContainerTerminals...)
		catalog.HostTerminals = append([]contract.HostTerminalReference(nil), previous.HostTerminals...)
		if current {
			// A terminal heartbeat cannot replace or extend workflow discovery.
			catalog.TerminalOnly = false
			catalog.WorkflowDelivery = previous.WorkflowDelivery
			catalog.BindingGrants = previous.BindingGrants
			catalog.WorkflowProfiles = previous.WorkflowProfiles
			catalog.Apps = previous.Apps
			catalog.ReceivedAt = previous.ReceivedAt
		}
	}
	broker.features.catalogs[node] = catalog
}

func (broker *Broker) terminalWorker(node string, raw []byte) (any, error) {
	state := broker.terminalState()
	enrollment := broker.state.Nodes[node]
	var exchange contract.TerminalExchange
	if enrollment.MachineKey == "" || enrollment.Revoked || decodeFeature(raw, &exchange) != nil || exchange.Schema != contract.TerminalVersion ||
		len(exchange.Catalog.BindingGrants) != 0 ||
		exchange.Catalog.Validate() != nil || len(exchange.Catalog.ScopedTerminalContainers)+len(exchange.Catalog.AccessContainers)+len(exchange.Catalog.ScopedContainerControls)+len(exchange.Catalog.ScopedContainerReads) != 0 || exchange.Catalog.TerminalEpoch != "" || len(exchange.Reports) > contract.MaxTerminalSessions ||
		exchange.Catalog.Target.Node != node || exchange.Catalog.Target.Fingerprint != remoteidentity.Fingerprint(enrollment.MachineKey) {
		return nil, errors.New("invalid authenticated terminal worker exchange")
	}
	response := contract.TerminalExchangeResult{Schema: contract.TerminalVersion, Epoch: state.epoch, Directives: []contract.TerminalDirective{}}
	if exchange.Epoch != state.epoch {
		return response, nil
	}
	exchange.Catalog.ReceivedAt = time.Now().UTC()
	state.catalogs[node] = exchange.Catalog
	broker.mergeTerminalHeartbeat(node, exchange.Catalog)
	for _, report := range exchange.Reports {
		if report.Validate() != nil || report.Reference.Epoch != state.epoch || report.Reference.Target != exchange.Catalog.Target {
			return nil, errors.New("invalid terminal report identity")
		}
		record := state.records[report.Reference.ID]
		if record == nil {
			response.Forget = append(response.Forget, report.Reference)
			continue
		}
		if record.open.Reference() != report.Reference {
			return nil, errors.New("terminal report changed target")
		}
		if record.released {
			response.Forget = append(response.Forget, report.Reference)
			continue
		}
		beforeAck, beforeState, beforeReason := record.ackSequence, record.state, record.reason
		beforeEnd := record.finalCursor
		if record.output != nil {
			beforeEnd = record.output.end
		}
		if report.AckSequence != record.ackSequence {
			if report.AckSequence != record.pendingSequence || report.AckDigest != record.pendingDigest {
				return nil, errors.New("terminal input acknowledgement changed")
			}
			record.ackSequence, record.ackDigest = report.AckSequence, report.AckDigest
			if record.input != nil {
				clear(record.input.Data)
			}
			record.input = nil
			record.pendingSequence, record.pendingDigest = 0, ""
		} else if report.AckDigest != record.ackDigest {
			return nil, errors.New("terminal input acknowledgement digest changed")
		}
		if record.output != nil {
			if err := record.output.append(report.OutputStart, report.Data, report.Truncated); err != nil {
				return nil, err
			}
		}
		recovered := record.state == "unknown" && report.State == "closed"
		if record.state != "closed" && record.state != "unknown" || report.State == "unknown" || recovered {
			// An exact report from the original worker can confirm physical
			// cleanup later. It cannot reopen the terminal or renew a lease.
			record.state, record.reason = report.State, report.Reason
		}
		if record.state == "closed" || record.state == "unknown" {
			if record.input != nil {
				clear(record.input.Data)
				record.input = nil
			}
		}
		afterEnd := record.finalCursor
		if record.output != nil {
			afterEnd = record.output.end
		}
		if beforeAck != record.ackSequence || beforeState != record.state || beforeReason != record.reason || beforeEnd != afterEnd {
			record.notify()
		}
		// Once native cleanup is proven and the original owner is no longer
		// admitted, discard private output and free quota. Keep only the open
		// tombstone until its deadline; unknown cleanup is never reclaimed here.
		if record.state == "closed" && (broker.checkOperatorAdmission(record.admission) != nil || !broker.scopedTerminalAllowed(record.admission, record.open)) {
			record.release()
			response.Forget = append(response.Forget, report.Reference)
		}
	}
	for _, record := range state.records {
		if record.released {
			continue
		}
		if record.open.Target.Node != node {
			continue
		}
		if record.open.Target != exchange.Catalog.Target {
			if record.state != "closed" {
				record.state, record.reason, record.close = "unknown", "authority-lost", true
				record.notify()
			}
			continue
		}
		lease := broker.terminalLease(record)
		if lease == 0 {
			record.close = true
			if record.input != nil {
				clear(record.input.Data)
				record.input = nil
			}
		}
		if lease == 0 && record.state == "queued" {
			record.state, record.reason, record.close = "closed", "authority-lost", true
		}
		// Once dispatched, cancellation must await the worker's cleanup proof.
		// A lost assignment response is not evidence that no PTY was started.
		if lease > 0 && record.state == "queued" {
			record.state = "opening"
		}
		directive := contract.TerminalDirective{Open: record.open, Operator: Hash(fmt.Sprintf("%s:%d", record.admission.session, record.admission.generation)),
			LeaseMillis: lease, Close: lease == 0 || record.close, Input: record.input, Columns: record.columns, Rows: record.rows, Forget: record.released}
		if record.output != nil {
			directive.OutputAck = record.output.end
		}
		response.Directives = append(response.Directives, directive)
	}
	return response, nil
}

// completeContainerTerminalRecovery runs under the broker's existing request
// lock after authenticated feature completion. It acknowledges only verified
// closure of the original terminal; no input is replayed or declared successful.
func (broker *Broker) completeContainerTerminalRecovery(request contract.FeatureRequest, result contract.FeatureResult) error {
	if request.Action != "containers.terminal-recover" || result.Status != "success" {
		return nil
	}
	var receipt struct {
		Schema     string                     `json:"schema"`
		Reference  contract.TerminalReference `json:"reference"`
		Container  string                     `json:"container"`
		Reconciled bool                       `json:"reconciled"`
	}
	if decodeFeature(result.Payload, &receipt) != nil || receipt.Schema != containerTerminalReceiptSchema ||
		receipt.Reference.Validate() != nil || !receipt.Reconciled || len(receipt.Container) != 64 ||
		strings.Trim(receipt.Container, "0123456789abcdef") != "" ||
		receipt.Reference.Target.Node != request.Target.Node || receipt.Reference.Target.Fingerprint != request.Target.Fingerprint {
		return errors.New("container terminal recovery completion changed identity")
	}
	if broker.terminals == nil {
		return nil
	}
	record := broker.terminals.records[receipt.Reference.ID]
	if record == nil {
		return nil
	}
	if len(request.Payload) != 0 {
		var selected terminalRecoveryPayload
		if decodeFeature(request.Payload, &selected) != nil || receipt.Reference != selected.Reference ||
			selected.ExpectedContainer != "" && selected.ExpectedContainer != receipt.Container {
			return errors.New("container terminal recovery changed the reviewed selection")
		}
	}
	if record.open.Reference() != receipt.Reference || record.open.Container != receipt.Container {
		return errors.New("container terminal recovery changed the original session")
	}
	record.state, record.reason, record.close = "closed", "closed", true
	record.release()
	return nil
}

func (broker *Broker) revokeHostTerminalRecovery(request contract.FeatureRequest) error {
	var payload hostTerminalRecoveryPayload
	if decodeFeature(request.Payload, &payload) != nil || payload.Reference.Validate() != nil ||
		payload.Reference.Target.Node != request.Target.Node || payload.Reference.Target.Fingerprint != request.Target.Fingerprint {
		return errors.New("host terminal recovery changed the original paired identity")
	}
	if broker.terminals == nil {
		return nil
	}
	record := broker.terminals.records[payload.Reference.ID]
	if record == nil {
		return nil
	}
	if record.open.Reference() != payload.Reference || record.open.Root != request.Root || record.open.Container != "" {
		return errors.New("host terminal recovery changed the original reference or root")
	}
	// Preserve original ownership and input acknowledgment metadata, while
	// permanently revoking every opening/input lease for this exact transport.
	record.close = true
	record.notify()
	record.admission.deadline = time.Time{}
	if record.input != nil {
		clear(record.input.Data)
		record.input = nil
	}
	return nil
}

func (broker *Broker) completeHostTerminalRecovery(request contract.FeatureRequest, proof contract.HostTerminalRecovery) error {
	if request.Action != "terminal.host-recover" || proof.Validate() != nil || proof.Root != request.Root ||
		proof.Reference.Target.Node != request.Target.Node || proof.Reference.Target.Fingerprint != request.Target.Fingerprint {
		return errors.New("host terminal recovery proof changed paired identity or root")
	}
	if len(request.Payload) != 0 {
		var payload hostTerminalRecoveryPayload
		if decodeFeature(request.Payload, &payload) != nil || payload.Reference != proof.Reference {
			return errors.New("host terminal recovery changed the selected reference")
		}
	}
	if broker.terminals == nil {
		return nil
	}
	record := broker.terminals.records[proof.Reference.ID]
	if record == nil {
		return nil
	}
	if record.open.Reference() != proof.Reference || record.open.Root != proof.Root || record.open.Container != "" {
		return errors.New("host terminal recovery changed the original session")
	}
	record.close, record.state, record.reason = true, "closed", "closed"
	record.admission.deadline = time.Time{}
	record.release()
	return nil
}
