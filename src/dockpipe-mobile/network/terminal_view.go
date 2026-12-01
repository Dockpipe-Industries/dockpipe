package network

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
	"unicode/utf8"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

const (
	mobileTerminalCallTimeout = 2 * time.Second
	// Unknown cleanup and legacy closed reports may precede final output.
	// Bound speculative reads without releasing the terminal.
	mobileTerminalDrainWindow = 15 * time.Second
)

// MobileTerminal owns one broker terminal reference and its ordered byte stream.
type MobileTerminal struct {
	mutex            sync.Mutex
	session          *Session
	reference        contract.TerminalReference
	last             contract.TerminalView
	cursor           uint64
	unconfirmedOpen  contract.TerminalOpen
	pending          uint64
	pendingData      []byte
	drainUntil       time.Time
	outputUnverified bool
	closing          bool
	cleanupOnly      bool
	released         bool
}

func (session *Session) OpenMobileTerminal(ctx context.Context, target contract.FeatureTarget, epoch, root string, columns, rows int) (*MobileTerminal, contract.TerminalView, error) {
	return session.openMobileTerminal(ctx, contract.TerminalOpen{
		Target: target, Epoch: epoch, Root: root, Columns: columns, Rows: rows,
	})
}

func (session *Session) OpenMobileRestrictedTerminal(ctx context.Context, target contract.FeatureTarget, epoch, root string, columns, rows int) (*MobileTerminal, contract.TerminalView, error) {
	return session.openMobileTerminal(ctx, contract.TerminalOpen{
		Target: target, Epoch: epoch, Root: root, Restricted: true, Columns: columns, Rows: rows,
	})
}

func (session *Session) OpenMobileContainerTerminal(ctx context.Context, target contract.FeatureTarget, epoch, container, shell string, columns, rows int) (*MobileTerminal, contract.TerminalView, error) {
	return session.openMobileTerminal(ctx, contract.TerminalOpen{
		Target: target, Epoch: epoch, Container: container, Shell: shell, Columns: columns, Rows: rows,
	})
}

func (session *Session) openMobileTerminal(ctx context.Context, request contract.TerminalOpen) (*MobileTerminal, contract.TerminalView, error) {
	if session.expired() {
		return nil, contract.TerminalView{}, ErrSessionExpired
	}
	if err := ctx.Err(); err != nil {
		return nil, contract.TerminalView{}, err
	}

	openContext, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	deadline, _ := openContext.Deadline()
	nonce, err := remote.Secret()
	if err != nil {
		return nil, contract.TerminalView{}, err
	}
	request.Schema = contract.TerminalVersion
	request.Nonce = nonce
	request.Deadline = deadline.UTC()
	request.ID, err = request.Digest()
	if err != nil {
		return nil, contract.TerminalView{}, err
	}
	if err := request.Validate(); err != nil {
		return nil, contract.TerminalView{}, err
	}

	terminal := &MobileTerminal{session: session, reference: request.Reference()}
	view, err := session.client.OpenTerminal(openContext, request)
	if err == nil {
		err = terminal.recordStatus(view)
	}
	if err != nil {
		if remote.IsAccessDenied(err) {
			return nil, contract.TerminalView{}, viewError(err)
		}
		if errors.Is(err, remote.ErrTerminalEpochChanged) {
			return nil, contract.TerminalView{}, err
		}

		// A replacement open could start a second shell after a lost reply.
		terminal.cleanupOnly = true
		terminal.unconfirmedOpen = request
		closed, closeErr := terminal.Close(context.WithoutCancel(ctx))
		if closeErr != nil {
			return terminal, closed, errors.New("terminal open is unconfirmed. Disconnect to retry cleanup before opening another terminal")
		}
		return nil, closed, fmt.Errorf("could not confirm terminal open: %w", err)
	}

	return terminal, terminal.last, nil
}

func (terminal *MobileTerminal) Poll(ctx context.Context) (contract.TerminalView, error) {
	terminal.mutex.Lock()
	defer terminal.mutex.Unlock()

	if terminal.released || terminal.cleanupOnly || terminal.finished() && !terminal.draining() {
		return terminal.last, nil
	}
	if err := terminal.checkSession(ctx); err != nil {
		return contract.TerminalView{}, err
	}

	call, cancel := context.WithTimeout(ctx, mobileTerminalCallTimeout)
	defer cancel()
	read := terminal.session.client.PollTerminal
	if terminal.closing || terminal.finished() {
		read = terminal.session.client.ReadTerminal
	}
	view, err := read(call, terminal.reference, terminal.cursor)
	if err != nil {
		return contract.TerminalView{}, err
	}
	start := max(terminal.cursor, view.Oldest)
	if view.Cursor < start || view.Cursor-start != uint64(len(view.Data)) || view.Truncated != (start > terminal.cursor) {
		return contract.TerminalView{}, errors.New("terminal output cursor changed unexpectedly")
	}
	if err := terminal.recordStatus(view); err != nil {
		return contract.TerminalView{}, err
	}
	if view.State == "closed" && view.Cursor > terminal.cursor {
		terminal.drainUntil = time.Now().Add(mobileTerminalDrainWindow)
	}
	terminal.cursor = view.Cursor
	terminal.last.Cursor = view.Cursor
	terminal.last.Oldest = view.Oldest
	view.Reason = terminal.last.Reason

	return view, nil
}

type terminalInputNotSent struct{ error }

func (err terminalInputNotSent) Unwrap() error { return err.error }

// IsTerminalInputNotSent reports a local input rejection before transport,
// while an uncertain input must be recovered using its original sequence.
func IsTerminalInputNotSent(err error) bool {
	var notSent terminalInputNotSent
	return errors.As(err, &notSent)
}

func (terminal *MobileTerminal) Input(ctx context.Context, data []byte) (contract.TerminalView, error) {
	terminal.mutex.Lock()
	defer terminal.mutex.Unlock()

	if err := terminal.checkSession(ctx); err != nil {
		return contract.TerminalView{}, terminalInputNotSent{err}
	}
	if terminal.last.State != "running" || terminal.closing {
		return contract.TerminalView{}, terminalInputNotSent{errors.New("the terminal is not ready for input")}
	}
	if terminal.pending != 0 {
		return contract.TerminalView{}, terminalInputNotSent{errors.New("wait for the previous terminal input to be acknowledged")}
	}
	if len(data) == 0 || len(data) > contract.MaxTerminalInput || !utf8.Valid(data) {
		return contract.TerminalView{}, terminalInputNotSent{errors.New("terminal input must be nonempty UTF-8 within the input limit")}
	}
	if terminal.last.AckSequence == math.MaxUint64 {
		return contract.TerminalView{}, terminalInputNotSent{errors.New("terminal input sequence is exhausted")}
	}

	terminal.pending = terminal.last.AckSequence + 1
	terminal.pendingData = bytes.Clone(data)
	return terminal.sendPendingInput(ctx, true)
}

// RetryInput only sends the exact original bytes and sequence, or does nothing
// if a read-only poll already acknowledged them.
func (terminal *MobileTerminal) RetryInput(ctx context.Context) (contract.TerminalView, error) {
	terminal.mutex.Lock()
	defer terminal.mutex.Unlock()

	if err := terminal.checkSession(ctx); err != nil {
		return contract.TerminalView{}, err
	}
	if terminal.pending == 0 {
		return terminal.last, nil
	}
	if terminal.last.State != "running" || terminal.closing {
		return contract.TerminalView{}, errors.New("the terminal is not ready for input")
	}
	return terminal.sendPendingInput(ctx, false)
}

func (terminal *MobileTerminal) sendPendingInput(ctx context.Context, firstAttempt bool) (contract.TerminalView, error) {
	call, cancel := context.WithTimeout(ctx, mobileTerminalCallTimeout)
	defer cancel()
	view, err := terminal.session.client.InputTerminal(call, contract.TerminalInput{
		Reference: terminal.reference, Sequence: terminal.pending, Data: terminal.pendingData,
	})
	if firstAttempt && remote.IsTerminalInputNotDispatched(err) {
		terminal.pending = 0
		clear(terminal.pendingData)
		terminal.pendingData = nil
		return terminal.last, terminalInputNotSent{err}
	}
	if err == nil {
		err = terminal.recordStatus(view)
	}
	if err != nil {
		return terminal.last, fmt.Errorf("terminal input acknowledgement is unconfirmed: %w", err)
	}

	return terminal.last, nil
}

func (terminal *MobileTerminal) Resize(ctx context.Context, columns, rows int) (contract.TerminalView, error) {
	terminal.mutex.Lock()
	defer terminal.mutex.Unlock()

	if err := terminal.checkSession(ctx); err != nil {
		return contract.TerminalView{}, err
	}
	if terminal.pending != 0 || terminal.closing || terminal.finished() {
		return contract.TerminalView{}, errors.New("the terminal cannot be resized in its current state")
	}

	call, cancel := context.WithTimeout(ctx, mobileTerminalCallTimeout)
	defer cancel()
	view, err := terminal.session.client.ResizeTerminal(call, contract.TerminalResize{
		Reference: terminal.reference, Columns: columns, Rows: rows,
	})
	if err == nil {
		err = terminal.recordStatus(view)
	}
	if err != nil {
		return contract.TerminalView{}, err
	}

	return terminal.last, nil
}

func (terminal *MobileTerminal) Close(ctx context.Context) (contract.TerminalView, error) {
	terminal.mutex.Lock()
	defer terminal.mutex.Unlock()

	if terminal.released {
		return terminal.last, nil
	}
	terminal.outputUnverified = terminal.outputUnverified || terminal.incompleteOutput()
	terminal.closing = true
	clear(terminal.pendingData)
	terminal.pendingData = nil
	call, cancel := context.WithTimeout(ctx, mobileTerminalCallTimeout)
	defer cancel()
	client := terminal.session.client
	if terminal.last.State != "closed" {
		view, err := client.CloseTerminal(call, terminal.reference)
		if terminal.detachObsoleteReference(err) {
			return terminal.last, nil
		}
		if err != nil {
			if terminal.cleanupOnly && call.Err() == nil {
				// The broker must verify that the exact original open cannot
				// arrive after a release acknowledgement for a missing record.
				if releaseErr := terminal.release(call); releaseErr == nil {
					return terminal.last, nil
				}
			}
			return terminal.last, err
		}
		if err := terminal.recordCloseStatus(view); err != nil {
			return terminal.last, err
		}
	}

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for !terminal.finished() {
		select {
		case <-call.Done():
			return terminal.last, call.Err()
		case <-ticker.C:
			view, err := client.ReadTerminal(call, terminal.reference, terminal.last.End)
			if err != nil {
				return terminal.last, err
			}
			if err := terminal.recordCloseStatus(view); err != nil {
				return terminal.last, err
			}
		}
	}
	if terminal.last.State == "closed" {
		err := terminal.release(call)
		return terminal.last, err
	}
	return terminal.last, errors.New("the broker could not verify cleanup of the original terminal")
}

func (terminal *MobileTerminal) recordCloseStatus(view contract.TerminalView) error {
	err := terminal.recordStatus(view)
	if err == nil || view.State != "closed" {
		return err
	}

	// A verified closed reply settles cleanup even when the earlier output or
	// input counters cannot be reconciled. The signed release still follows.
	terminal.outputUnverified = true
	terminal.last.State, terminal.last.Reason = view.State, view.Reason
	terminal.last.End = max(terminal.last.End, view.End)
	terminal.acknowledgeInput(view.AckSequence)
	terminal.markClosedInputUncertainty(&terminal.last)
	return nil
}

func (terminal *MobileTerminal) detachObsoleteReference(err error) bool {
	if !errors.Is(err, remote.ErrTerminalReferenceObsolete) {
		return false
	}

	// The broker has invalidated the handle. Native cleanup and any durable
	// recovery for the original worker are separate from this local detach.
	terminal.last.State = "unknown"
	terminal.last.Reason = "broker-epoch-changed"
	terminal.pending = 0
	terminal.released = true
	return true
}

func (terminal *MobileTerminal) release(ctx context.Context) error {
	var view contract.TerminalView
	var err error
	if terminal.cleanupOnly && terminal.last.State != "closed" {
		view, err = terminal.session.client.ReleaseUnconfirmedTerminal(ctx, terminal.unconfirmedOpen)
	} else {
		view, err = terminal.session.client.ReleaseTerminal(ctx, terminal.reference)
	}
	if terminal.detachObsoleteReference(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if view.State != "closed" {
		return errors.New("the broker could not confirm terminal release")
	}

	terminal.last.State = "closed"
	terminal.last.End = max(terminal.last.End, view.End)
	if terminal.acknowledgeInput(view.AckSequence) && terminal.last.Reason == "input-uncertain" {
		terminal.last.Reason = view.Reason
	}
	terminal.released = true
	return nil
}

// MoreOutput reports retained output the caller can still poll for.
func (terminal *MobileTerminal) MoreOutput() bool {
	terminal.mutex.Lock()
	defer terminal.mutex.Unlock()

	return !terminal.closing && !terminal.released && terminal.cursor < terminal.last.End &&
		(!terminal.finished() || terminal.draining())
}

func (terminal *MobileTerminal) Draining() bool {
	terminal.mutex.Lock()
	defer terminal.mutex.Unlock()
	return terminal.draining()
}

func (terminal *MobileTerminal) draining() bool {
	if terminal.closing || terminal.released || terminal.cleanupOnly {
		return false
	}

	return terminal.finished() && time.Now().Before(terminal.drainUntil)
}

// IncompleteOutput reports unverified final output independently of cleanup.
func (terminal *MobileTerminal) IncompleteOutput() bool {
	terminal.mutex.Lock()
	defer terminal.mutex.Unlock()

	return terminal.incompleteOutput()
}

func (terminal *MobileTerminal) incompleteOutput() bool {
	if terminal.cleanupOnly || !terminal.finished() {
		return false
	}
	if terminal.released {
		return terminal.last.State == "closed" && (terminal.outputUnverified || terminal.cursor < terminal.last.End)
	}
	return !terminal.closing && !terminal.draining()
}

func (terminal *MobileTerminal) CleanupOnly() bool {
	terminal.mutex.Lock()
	defer terminal.mutex.Unlock()
	return terminal.cleanupOnly
}

func (terminal *MobileTerminal) checkSession(ctx context.Context) error {
	if terminal.session.expired() {
		terminal.closing = true
		return ErrSessionExpired
	}
	return ctx.Err()
}

func (terminal *MobileTerminal) finished() bool {
	return terminal.last.State == "closed" || terminal.last.State == "unknown"
}

func (terminal *MobileTerminal) recordStatus(view contract.TerminalView) error {
	acknowledged := terminal.last.AckSequence
	if view.AckSequence < acknowledged || (view.AckSequence > acknowledged && view.AckSequence != terminal.pending) {
		return errors.New("terminal input acknowledgement changed unexpectedly")
	}
	if view.End < terminal.last.End || (terminal.finished() && view.State != "closed" && view.State != "unknown") {
		return errors.New("terminal state changed unexpectedly")
	}
	if (view.State == "closed" || view.State == "unknown") && !terminal.finished() {
		terminal.drainUntil = time.Now().Add(mobileTerminalDrainWindow)
	}
	if view.State == "unknown" {
		terminal.outputUnverified = true
	}
	terminal.acknowledgeInput(view.AckSequence)
	if view.State == "closed" || view.State == "unknown" {
		clear(terminal.pendingData)
		terminal.pendingData = nil
	}
	terminal.markClosedInputUncertainty(&view)

	view.Data = nil
	view.Cursor = terminal.cursor
	view.Oldest = min(view.Oldest, terminal.cursor)
	view.Truncated = false
	terminal.last = view
	return nil
}

func (terminal *MobileTerminal) acknowledgeInput(sequence uint64) bool {
	if sequence <= terminal.last.AckSequence || sequence != terminal.pending {
		return false
	}

	terminal.last.AckSequence = sequence
	terminal.pending = 0
	clear(terminal.pendingData)
	terminal.pendingData = nil
	return true
}

func (terminal *MobileTerminal) markClosedInputUncertainty(view *contract.TerminalView) {
	if view.State == "closed" && terminal.pending != 0 {
		// Keep the sequence to recognize a late acknowledgement, but never
		// make input retryable once the terminal has stopped accepting it.
		view.Reason = "input-uncertain"
	}
}

func (terminal *MobileTerminal) AwaitingInput() bool {
	terminal.mutex.Lock()
	defer terminal.mutex.Unlock()
	return terminal.pending != 0
}
