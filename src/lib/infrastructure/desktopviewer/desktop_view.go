package desktopviewer

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"slices"
	"sync"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

const desktopBrokerTimeout = 2 * time.Second
const desktopOpeningTimeout = 18 * time.Second
const desktopSessionLifetime = 30 * time.Minute

// Target freezes the broker's authorized machine and provider
// identity at selection time. The broker revalidates it when opening.
type Target struct {
	Target   contract.FeatureTarget   `json:"target"`
	Provider contract.DesktopProvider `json:"provider"`
	Epoch    string                   `json:"epoch"`
	Input    bool                     `json:"input,omitempty"`
}

type Status struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	Control bool   `json:"control,omitempty"`
}

type Viewer struct {
	reference       contract.DesktopReference
	done            chan struct{}
	cancel          context.CancelFunc
	mutex           sync.Mutex
	status          Status
	frame           Frame
	frameChange     chan struct{}
	lease           time.Time
	input           chan Input
	checkInputScope func() error
}

func Targets(ctx context.Context, client *remote.Client) ([]Target, error) {
	catalogs, err := client.DesktopCatalog(ctx)
	if err != nil {
		return nil, err
	}

	targets := make([]Target, 0, len(catalogs))
	for _, catalog := range catalogs {
		if catalog.View {
			targets = append(targets, Target{
				Target: catalog.Target, Provider: catalog.Provider, Epoch: catalog.Epoch, Input: catalog.Input,
			})
		}
	}
	return targets, nil
}

func Start(parent context.Context, client *remote.Client, target Target, mode string, expiresAt time.Time) (*Viewer, error) {
	if mode != "view" && mode != "control" {
		return nil, errors.New("desktop mode must be view or control")
	}
	if mode == "control" && !target.Input {
		return nil, errors.New("this desktop does not grant input control")
	}

	deadline := time.Now().Add(desktopSessionLifetime)
	if !expiresAt.IsZero() && expiresAt.Before(deadline) {
		deadline = expiresAt
	}

	nonce, err := remote.Secret()
	if err != nil {
		return nil, errors.New("could not prepare a desktop session")
	}
	request := contract.DesktopOpen{
		Schema: contract.DesktopVersion, Target: target.Target, Epoch: target.Epoch,
		Provider: target.Provider, Mode: mode, Nonce: nonce, Deadline: deadline.UTC(),
	}
	request.ID, err = request.Digest()
	if err != nil || request.Validate() != nil {
		return nil, errors.New("the selected desktop changed. Reload the desktop list")
	}

	ctx, cancel := context.WithDeadline(parent, deadline)
	desktop := &Viewer{reference: request.Reference(), done: make(chan struct{}), cancel: cancel, status: Status{State: "opening"}}
	if mode == "control" {
		desktop.input = make(chan Input, desktopInputCapacity)
		desktop.checkInputScope = client.CheckScopedSession
	}
	go desktop.run(ctx, client, request, desktop.input)
	return desktop, nil
}

func (desktop *Viewer) Reference() contract.DesktopReference { return desktop.reference }

func (desktop *Viewer) Done() <-chan struct{} { return desktop.done }

func (desktop *Viewer) Status() Status {
	desktop.mutex.Lock()
	defer desktop.mutex.Unlock()
	if desktop.status.State == "running" && !time.Now().Before(desktop.lease) {
		return Status{State: "closing", Message: "Desktop authorization expired."}
	}
	return desktop.status
}

func (desktop *Viewer) FrameAfter(sequence uint64) Frame {
	desktop.mutex.Lock()
	defer desktop.mutex.Unlock()
	return desktop.frameAfterLocked(sequence)
}

func (desktop *Viewer) frameAfterLocked(sequence uint64) Frame {
	if desktop.status.State != "running" || !time.Now().Before(desktop.lease) || desktop.frame.Sequence <= sequence {
		return Frame{}
	}
	frame := desktop.frame
	frame.Pixels = slices.Clone(frame.Pixels)
	return frame
}

// WaitFrameAfter waits for a newer authorized frame, viewer closure, or
// cancellation of this read. It does not change the viewer lease.
func (desktop *Viewer) WaitFrameAfter(ctx context.Context, sequence uint64) (Frame, error) {
	for {
		if err := ctx.Err(); err != nil {
			return Frame{}, err
		}
		desktop.mutex.Lock()
		frame := desktop.frameAfterLocked(sequence)
		active := desktop.status.State == "opening" ||
			desktop.status.State == "running" && time.Now().Before(desktop.lease)
		if frame.Sequence != 0 || !active {
			desktop.mutex.Unlock()
			return frame, nil
		}
		if desktop.frameChange == nil {
			desktop.frameChange = make(chan struct{})
		}
		changed := desktop.frameChange
		desktop.mutex.Unlock()

		select {
		case <-changed:
		case <-ctx.Done():
			return Frame{}, ctx.Err()
		}
	}
}

func (desktop *Viewer) signalFrameChangeLocked() {
	if desktop.frameChange != nil {
		close(desktop.frameChange)
		desktop.frameChange = nil
	}
}

func (desktop *Viewer) Close() {
	desktop.mutex.Lock()
	defer desktop.mutex.Unlock()
	desktop.stopLocked()
	desktop.cancel()
}

func (desktop *Viewer) stopLocked() {
	if desktop.status.State == "opening" || desktop.status.State == "running" {
		desktop.status.State = "closing"
	}
	desktop.status.Control = false
	desktop.frame = Frame{}
	desktop.signalFrameChangeLocked()
	desktop.input = nil
}

func (desktop *Viewer) run(ctx context.Context, client *remote.Client, request contract.DesktopOpen, input <-chan Input) {
	defer close(desktop.done)
	outcome, opened := desktop.stream(ctx, client, request, input)
	requestedClose := errors.Is(ctx.Err(), context.Canceled)
	desktop.Close()

	var confirmed bool
	if opened {
		confirmed = closeMobileDesktop(ctx, client, request)
	}
	desktop.mutex.Lock()
	defer desktop.mutex.Unlock()
	message := desktop.status.Message
	if message == "" {
		message = "Desktop disconnected."
		if outcome != nil && !requestedClose {
			message = outcome.Error()
		}
	}
	if opened && !confirmed {
		message += " Host cleanup is unconfirmed."
	}
	desktop.status = Status{State: "closed", Message: message}
}

func (desktop *Viewer) stream(ctx context.Context, client *remote.Client, request contract.DesktopOpen, input <-chan Input) (error, bool) {
	if request.Mode == "control" {
		if err := verifyInput(ctx, client, request); err != nil {
			return err, false
		}
	}

	identity, localPin, err := newDesktopIdentity()
	if err != nil {
		return err, false
	}
	if err := ctx.Err(); err != nil {
		return err, false
	}

	reference := request.Reference()
	openingDeadline := time.Now().Add(desktopOpeningTimeout)
	call, stop := context.WithTimeout(ctx, desktopBrokerTimeout)
	view, err := client.OpenDesktop(call, request)
	stop()
	// A lost reply can still leave an open reservation. Always close the
	// original reference after the first open attempt.
	if err != nil {
		return remote.ViewError(err), true
	}
	if view.Ack != 0 || len(view.Signals) != 0 {
		return errors.New("the new desktop session already contains signaling"), true
	}

	binding := desktopSignalState{reference: reference}
	if err := binding.update(view); err != nil {
		return err, true
	}
	call, stop = context.WithDeadline(ctx, minTime(binding.lease, time.Now().Add(desktopBrokerTimeout)))
	view, err = client.SignalDesktop(call, contract.DesktopSignal{
		Reference: reference, Type: "binding", Sequence: 1, Fingerprint: localPin,
	})
	stop()
	if err != nil {
		return errors.New("could not publish the desktop viewer identity"), true
	}

	// The signal response carries the acknowledgment and lease. The provider
	// signals are fetched using our previous cursor on the next pulse.
	if err := binding.update(view); err != nil {
		return err, true
	}

	mediaCtx, cancelMedia := context.WithCancel(ctx)
	frames := make(chan Frame)
	finished := make(chan error, 1)
	mediaStarted := false
	defer func() {
		desktop.mutex.Lock()
		desktop.stopLocked()
		desktop.mutex.Unlock()
		cancelMedia()
		if mediaStarted {
			<-finished
		}
	}()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		if !time.Now().Before(binding.lease) {
			return errors.New("desktop authorization expired"), true
		}
		if !mediaStarted && binding.acknowledged && binding.peerPin != "" {
			mediaStarted = true
			go func(peer string) {
				finished <- receiveDesktopStream(mediaCtx, client, request, identity, localPin, peer, frames, input, desktop.inputDeadline)
			}(binding.peerPin)
		}

		desktop.mutex.Lock()
		desktop.lease = binding.lease
		desktop.mutex.Unlock()

		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return errors.New("desktop authorization expired"), true
			}
			return ctx.Err(), true
		case err := <-finished:
			mediaStarted = false
			return err, true
		case frame := <-frames:
			desktop.mutex.Lock()
			if desktop.status.State != "closing" && time.Now().Before(desktop.lease) {
				desktop.frame = frame
				desktop.status.State = "running"
				desktop.status.Control = input != nil
				desktop.signalFrameChangeLocked()
			}
			desktop.mutex.Unlock()
		case <-ticker.C:
			if desktop.Status().State == "opening" && !time.Now().Before(openingDeadline) {
				return errors.New("the host did not start the desktop stream in time"), true
			}
			call, stop := context.WithDeadline(ctx, minTime(binding.lease, time.Now().Add(desktopBrokerTimeout)))
			view, err := client.PulseDesktop(call, contract.DesktopRead{Reference: reference, After: binding.sequence})
			stop()
			if err != nil {
				// A timeout can lose a renewal reply while the current lease is
				// still valid. Poll the same session again within that lease.
				var timeout net.Error
				if ctx.Err() == nil && time.Now().Before(binding.lease) &&
					errors.As(err, &timeout) && timeout.Timeout() {
					continue
				}
				return errors.New("desktop authorization could not be renewed"), true
			}
			if err := binding.update(view); err != nil {
				return err, true
			}
		}
	}
}

func verifyInput(ctx context.Context, client *remote.Client, open contract.DesktopOpen) error {
	call, stop := context.WithTimeout(ctx, desktopBrokerTimeout)
	defer stop()
	catalogs, err := client.DesktopCatalog(call)
	if err != nil {
		return remote.ViewError(err)
	}

	// The selected target is client data. The signed catalog and the broker's
	// separate open check both bind input to this provider and generation.
	for _, catalog := range catalogs {
		if !catalog.View || catalog.Target.Node != open.Target.Node || catalog.Target.Fingerprint != open.Target.Fingerprint {
			continue
		}

		if catalog.Target != open.Target || catalog.Provider != open.Provider || catalog.Epoch != open.Epoch {
			return errors.New("the desktop connection changed. Refresh the machine list and try again")
		}
		if !catalog.Input {
			return errors.New("this desktop does not grant input control")
		}
		return nil
	}
	return errors.New("the selected desktop is no longer available. Refresh the machine list and try again")
}

type desktopSignalState struct {
	reference    contract.DesktopReference
	lease        time.Time
	acknowledged bool
	sequence     uint64
	peerPin      string
}

func (state *desktopSignalState) update(view contract.DesktopView) error {
	if view.LeaseMillis <= 0 {
		return errors.New("the network ended desktop access")
	}
	if view.Reference != state.reference || view.Ack > 1 || (state.acknowledged && view.Ack != 1) {
		return errors.New("the desktop signaling acknowledgment changed")
	}
	for _, signal := range view.Signals {
		if signal.Reference != state.reference || signal.Type != "binding" || signal.Sequence != 1 || state.sequence != 0 {
			return errors.New("the authenticated desktop endpoint changed")
		}
		state.peerPin = signal.Fingerprint
		state.sequence = signal.Sequence
	}
	state.acknowledged = view.Ack == 1
	state.lease = time.Now().Add(time.Duration(view.LeaseMillis) * time.Millisecond)
	return nil
}

func receiveDesktopStream(
	ctx context.Context, client *remote.Client, open contract.DesktopOpen, identity tls.Certificate,
	localPin, peerPin string, frames chan<- Frame, input <-chan Input, inputDeadline func() (time.Time, error),
) error {
	connection, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	binding := contract.DesktopRelayRequest{
		Reference: open.Reference(), Role: "viewer", LocalFingerprint: localPin, PeerFingerprint: peerPin,
	}
	ticket, err := client.DesktopRelayTicket(connection, binding)
	if err != nil || ticket.Mode != open.Mode || ticket.Provider != open.Provider {
		return errors.New("the network did not authorize the desktop relay")
	}
	relay, err := client.AttachDesktopRelay(connection, ticket)
	if err != nil {
		return errors.New("could not connect to the authenticated desktop relay")
	}
	stop()

	defer relay.Close()
	return receiveDesktopMedia(ctx, relay, open, identity, peerPin, frames, input, inputDeadline)
}

func closeMobileDesktop(parent context.Context, client *remote.Client, request contract.DesktopOpen) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 4*time.Second)
	defer cancel()

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	closeAccepted := false
	for {
		call, stop := context.WithTimeout(ctx, desktopBrokerTimeout)
		var view contract.DesktopView
		var err error
		if closeAccepted {
			view, err = client.DesktopStatus(call, contract.DesktopRead{Reference: request.Reference(), MetadataOnly: true})
		} else {
			view, err = client.CloseDesktopIntent(call, request)
			closeAccepted = err == nil
		}
		stop()
		if err == nil && view.State == "closed" {
			return true
		}
		if remote.IsAccessDenied(err) || remote.IsAuthenticatedRejection(err) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
}

func minTime(first, second time.Time) time.Time {
	if first.Before(second) {
		return first
	}
	return second
}
