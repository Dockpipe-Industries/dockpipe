package remote

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/process"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

type LocalTerminalRecoveryReceipt struct {
	Reference contract.TerminalReference `json:"reference"`
	Container string                     `json:"container"`
	Phase     string                     `json:"phase"`
	SHA256    string                     `json:"sha256"`
}

// ListLocalTerminalRecovery reads private recovery receipts while the listener
// is stopped. The machine, workspace and state lock are verified on both paths.
func ListLocalTerminalRecovery(terminal LocalTerminal) ([]LocalTerminalRecoveryReceipt, error) {
	state, release, err := lockLocalTerminalState(terminal, false)
	if err != nil {
		return nil, err
	}
	defer release()
	receipts, err := readLocalTerminalRecovery(state)
	if err != nil {
		return nil, err
	}

	outstanding := make([]LocalTerminalRecoveryReceipt, 0, len(receipts))
	for _, receipt := range receipts {
		if !receipt.Reconciled && (!receipt.Resource.Completed || !receipt.ClientStopped) {
			outstanding = append(outstanding, localRecoveryReceipt(receipt))
		}
	}
	sort.Slice(outstanding, func(i, j int) bool { return outstanding[i].Reference.ID < outstanding[j].Reference.ID })
	return outstanding, nil
}

// ReconcileLocalTerminalRecovery may stop the recorded host-side relay scope.
// It checks the existing exec and never starts or stops the container itself.
func ReconcileLocalTerminalRecovery(ctx context.Context, terminal LocalTerminal, id, digest string) error {
	if !isLocalRecoveryDigest(id) || !isLocalRecoveryDigest(digest) {
		return errors.New("terminal recovery requires an exact receipt ID and reviewed SHA-256")
	}
	state, release, err := lockLocalTerminalState(terminal, false)
	if err != nil {
		return err
	}
	defer release()
	receipts, err := readLocalTerminalRecovery(state)
	if err != nil {
		return err
	}
	for _, receipt := range receipts {
		if receipt.Reference.ID != id {
			continue
		}
		if localRecoveryReceipt(receipt).SHA256 != digest {
			return errors.New("terminal recovery receipt changed; list and review it again")
		}
		if receipt.Reconciled {
			return nil
		}
		if err := confirmLocalTerminalCleanup(ctx, receipt); err != nil {
			return err
		}
		receipt.ClientStopped, receipt.Reconciled = true, true
		return saveContainerTerminalReceipt(state.workerRoot, receipt)
	}
	return errors.New("embedded terminal recovery receipt was not found")
}

func readLocalTerminalRecovery(state localTerminalState) ([]containerTerminalReceipt, error) {
	unlock, err := lockContainerTerminalStore(state.workerRoot)
	if err != nil {
		return nil, err
	}
	defer unlock()
	receipts, err := readContainerTerminalReceiptsLocked(state.workerRoot, false)
	if err != nil {
		return nil, err
	}
	for _, receipt := range receipts {
		target := receipt.Reference.Target
		if target.Node != localWorkflowWorkerNode || target.Fingerprint != remoteidentity.Fingerprint(state.identity.PublicKey) {
			return nil, errors.New("terminal receipt belongs to another worker identity")
		}
	}
	return receipts, nil
}

func localRecoveryReceipt(receipt containerTerminalReceipt) LocalTerminalRecoveryReceipt {
	// The approved receipt digest remains stable if a retry arrives before
	// the worker consumes the successful reconciliation.
	receipt.ClientStopped, receipt.Reconciled = false, false
	encoded, _ := json.Marshal(receipt)
	return LocalTerminalRecoveryReceipt{Reference: receipt.Reference, Container: receipt.Resource.Container,
		Phase: receipt.Resource.Phase, SHA256: Hash(string(encoded))}
}

func isLocalRecoveryDigest(value string) bool {
	return len(value) == 64 && strings.Trim(value, "0123456789abcdef") == ""
}

func confirmLocalTerminalCleanup(ctx context.Context, receipt containerTerminalReceipt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if receipt.Resource.Phase == "start-requested" {
		return errors.New("the recovery receipt was retained because Docker exec start is unconfirmed")
	}
	if receipt.Scope != nil {
		if err := process.StopScope(ctx, *receipt.Scope); err != nil {
			return err
		}
	}
	switch receipt.Resource.Phase {
	case "planned", "create-requested":
		// The attach request cannot be sent before recording start-requested.
		return nil
	case "running", "closed":
		return infrastructure.InspectContainerExecClosureWithEnvironment(ctx, receipt.Resource, localTerminalDockerEnvironment())
	default:
		return errors.New("unsupported terminal recovery receipt phase")
	}
}
