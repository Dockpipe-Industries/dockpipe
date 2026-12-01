package network

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

const desktopBrokerTimeout = 2 * time.Second
const desktopOpeningTimeout = 18 * time.Second
const desktopSessionLifetime = 30 * time.Minute

// MobileDesktopTarget freezes the broker's authorized machine and provider
// identity at selection time. The broker revalidates it when opening.
type MobileDesktopTarget struct {
	Target   contract.FeatureTarget   `json:"target"`
	Provider contract.DesktopProvider `json:"provider"`
	Epoch    string                   `json:"epoch"`
	Input    bool                     `json:"input,omitempty"`
}

type MobileDesktopStatus struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	Control bool   `json:"control,omitempty"`
}

type MobileDesktop struct {
	cancel context.CancelFunc
	mutex  sync.Mutex
	status MobileDesktopStatus
	frame  DesktopFrame
	lease  time.Time
	input  chan MobileDesktopInput
}

func (session *Session) MobileDesktopTargets(ctx context.Context) ([]MobileDesktopTarget, error) {
	if session.expired() {
		return nil, ErrSessionExpired
	}

	catalogs, err := session.client.DesktopCatalog(ctx)
	if err != nil {
		return nil, viewError(err)
	}

	targets := make([]MobileDesktopTarget, 0, len(catalogs))
	for _, catalog := range catalogs {
		if catalog.View {
			targets = append(targets, MobileDesktopTarget{
				Target: catalog.Target, Provider: catalog.Provider, Epoch: catalog.Epoch, Input: catalog.Input,
			})
		}
	}
	return targets, nil
}

func (session *Session) StartMobileDesktop(parent context.Context, target MobileDesktopTarget) (*MobileDesktop, error) {
	return session.startMobileDesktop(parent, target, "view")
}

func (session *Session) StartMobileDesktopControl(parent context.Context, target MobileDesktopTarget) (*MobileDesktop, error) {
	if !target.Input {
		return nil, errors.New("this desktop does not grant input control")
	}
	return session.startMobileDesktop(parent, target, "control")
}

func (session *Session) startMobileDesktop(parent context.Context, target MobileDesktopTarget, mode string) (*MobileDesktop, error) {
	if session.expired() {
		return nil, ErrSessionExpired
	}

	deadline := time.Now().Add(desktopSessionLifetime)
	if !session.expiresAt.IsZero() && session.expiresAt.Before(deadline) {
		deadline = session.expiresAt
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
	desktop := &MobileDesktop{cancel: cancel, status: MobileDesktopStatus{State: "opening"}}
	if mode == "control" {
		desktop.input = make(chan MobileDesktopInput, desktopInputCapacity)
	}
	go desktop.run(ctx, session.client, request, desktop.input)
	return desktop, nil
}

func (desktop *MobileDesktop) Status() MobileDesktopStatus {
	desktop.mutex.Lock()
	defer desktop.mutex.Unlock()
	if desktop.status.State == "running" && !time.Now().Before(desktop.lease) {
		return MobileDesktopStatus{State: "closing", Message: "Desktop authorization expired."}
	}
	return desktop.status
}

func (desktop *MobileDesktop) FrameAfter(sequence uint64) DesktopFrame {
	desktop.mutex.Lock()
	defer desktop.mutex.Unlock()
	if desktop.status.State != "running" || !time.Now().Before(desktop.lease) || desktop.frame.Sequence <= sequence {
		return DesktopFrame{}
	}
	return desktop.frame
}

func (desktop *MobileDesktop) Close() {
	desktop.mutex.Lock()
	defer desktop.mutex.Unlock()
	desktop.stopLocked()
	desktop.cancel()
}

func (desktop *MobileDesktop) stopLocked() {
	if desktop.status.State == "opening" || desktop.status.State == "running" {
		desktop.status.State = "closing"
	}
	desktop.status.Control = false
	desktop.frame = DesktopFrame{}
	desktop.input = nil
}

func (desktop *MobileDesktop) run(ctx context.Context, client *remote.Client, request contract.DesktopOpen, input <-chan MobileDesktopInput) {
	reference := request.Reference()
	outcome, opened := desktop.stream(ctx, client, request, input)
	requestedClose := errors.Is(ctx.Err(), context.Canceled)
	desktop.Close()

	var confirmed bool
	if opened {
		confirmed = closeMobileDesktop(ctx, client, reference)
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
	desktop.status = MobileDesktopStatus{State: "closed", Message: message}
}

func (desktop *MobileDesktop) stream(ctx context.Context, client *remote.Client, request contract.DesktopOpen, input <-chan MobileDesktopInput) (error, bool) {
	if request.Mode == "control" {
		if err := verifyMobileDesktopInput(ctx, client, request); err != nil {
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
		return viewError(err), true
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
	frames := make(chan DesktopFrame)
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

func verifyMobileDesktopInput(ctx context.Context, client *remote.Client, open contract.DesktopOpen) error {
	call, stop := context.WithTimeout(ctx, desktopBrokerTimeout)
	defer stop()
	catalogs, err := client.DesktopCatalog(call)
	if err != nil {
		return viewError(err)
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
	localPin, peerPin string, frames chan<- DesktopFrame, input <-chan MobileDesktopInput, inputDeadline func() (time.Time, error),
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

func closeMobileDesktop(parent context.Context, client *remote.Client, reference contract.DesktopReference) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 4*time.Second)
	defer cancel()

	call, stop := context.WithTimeout(ctx, desktopBrokerTimeout)
	view, err := client.CloseDesktop(call, reference)
	stop()
	if err == nil && view.State == "closed" {
		return true
	}

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			call, stop := context.WithTimeout(ctx, desktopBrokerTimeout)
			view, err := client.DesktopStatus(call, contract.DesktopRead{Reference: reference, MetadataOnly: true})
			stop()
			if err != nil {
				return false
			}
			if view.State == "closed" {
				return true
			}
		}
	}
}

func minTime(first, second time.Time) time.Time {
	if first.Before(second) {
		return first
	}
	return second
}
