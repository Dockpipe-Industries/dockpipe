package desktopviewer

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

const desktopInputBatchLimit = 32

// A few input batches can wait for the relay. Exhaustion ends control so a
// rejected key or button release cannot leave a connection holding input.
const desktopInputCapacity = 4 * desktopInputBatchLimit
const desktopInputWriteTimeout = time.Second
const desktopMouseButtons = 3
const desktopReleaseInput = "release"

type Input = contract.DesktopInputEvent

func (desktop *Viewer) SendInput(events []Input) error {
	if len(events) == 0 || len(events) > desktopInputBatchLimit {
		return errors.New("invalid desktop input batch size")
	}
	for _, event := range events {
		if !validInput(event) {
			return errors.New("invalid desktop input event")
		}
	}
	return desktop.enqueueInput(events)
}

func validInput(event Input) bool {
	inside := event.X >= 0 && event.X <= 1 && event.Y >= 0 && event.Y <= 1
	switch event.Kind {
	case "key":
		return event.HIDUsage != 0
	case "move", "scroll":
		return inside
	case "button":
		return inside && event.Button < desktopMouseButtons
	}
	return false
}

func (desktop *Viewer) ReleaseInput() error {
	return desktop.enqueueInput([]Input{{Kind: desktopReleaseInput}})
}

func (desktop *Viewer) enqueueInput(events []Input) error {
	desktop.mutex.Lock()
	defer desktop.mutex.Unlock()
	if err := desktop.checkInputLocked(); err != nil {
		return err
	}

	if len(events) > cap(desktop.input)-len(desktop.input) {
		desktop.stopLocked()
		desktop.status.Message = "Desktop control disconnected because the input queue was full."
		desktop.cancel()
		return errors.New(desktop.status.Message)
	}
	for _, event := range events {
		desktop.input <- event
	}
	return nil
}

func (desktop *Viewer) inputDeadline() (time.Time, error) {
	desktop.mutex.Lock()
	defer desktop.mutex.Unlock()
	if err := desktop.checkInputLocked(); err != nil {
		return time.Time{}, err
	}
	return minTime(desktop.lease, time.Now().Add(desktopInputWriteTimeout)), nil
}

func (desktop *Viewer) checkInputLocked() error {
	if desktop.checkInputScope != nil {
		if err := desktop.checkInputScope(); err != nil {
			desktop.stopLocked()
			desktop.cancel()
			return err
		}
	}

	if desktop.input == nil || !desktop.status.Control || desktop.status.State != "running" {
		return errors.New("desktop control is not active")
	}
	if !time.Now().Before(desktop.lease) {
		return errors.New("desktop authorization expired")
	}
	return nil
}

func writeDesktopRecords(ctx context.Context, connection net.Conn, input <-chan Input, inputDeadline func() (time.Time, error)) error {
	writer := desktopRecordWriter{connection: connection, envelopeSequence: 4, inputDeadline: inputDeadline}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for writer.envelopeSequence != 0 {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-ticker.C:
			if err := writer.send(desktopHeartbeat, nil, time.Now().Add(5*time.Second)); err != nil {
				return err
			}
		case event := <-input:
			if event.Kind == desktopReleaseInput {
				if err := writer.release(); err != nil {
					return err
				}
			} else if err := writer.sendInput(event); err != nil {
				return err
			}
		}
	}
	return errors.New("the encrypted desktop sequence ended")
}

type desktopRecordWriter struct {
	connection       net.Conn
	inputDeadline    func() (time.Time, error)
	envelopeSequence uint64
	inputSequence    uint64
	keys             [256]bool
	buttons          [desktopMouseButtons]bool
	x, y             float64
}

func (writer *desktopRecordWriter) sendInput(event Input) error {
	// The provider accepts exactly the fields for the selected input kind.
	fields := map[string]any{"sequence": writer.inputSequence + 1, "kind": event.Kind}
	if event.Kind == "key" {
		fields["hid_usage"] = event.HIDUsage
		fields["down"] = event.Down
	} else {
		fields["x"], fields["y"] = event.X, event.Y
		switch event.Kind {
		case "button":
			fields["button"], fields["down"] = event.Button, event.Down
		case "scroll":
			fields["scroll_x"], fields["scroll_y"] = event.ScrollX, event.ScrollY
		}
	}
	payload, err := json.Marshal(fields)
	if err != nil {
		return errors.New("could not encode desktop input")
	}
	// The session may have locked after this event entered the queue.
	deadline, err := writer.inputDeadline()
	if err != nil {
		return err
	}
	if err := writer.send(desktopInput, payload, deadline); err != nil {
		return err
	}

	writer.inputSequence++
	if event.Kind == "key" {
		writer.keys[event.HIDUsage] = event.Down
	} else {
		writer.x, writer.y = event.X, event.Y
		if event.Kind == "button" {
			writer.buttons[event.Button] = event.Down
		}
	}
	return nil
}

func (writer *desktopRecordWriter) send(kind byte, payload []byte, deadline time.Time) error {
	if writer.envelopeSequence == 0 {
		return errors.New("the encrypted desktop sequence ended")
	}
	if err := writer.connection.SetWriteDeadline(deadline); err != nil {
		return errors.New("could not set the desktop relay write deadline")
	}
	if err := writeDesktopEnvelope(writer.connection, writer.envelopeSequence, kind, payload); err != nil {
		return errors.New("the encrypted desktop relay could not send a record")
	}
	writer.envelopeSequence++
	return nil
}

func (writer *desktopRecordWriter) release() error {
	for button, held := range writer.buttons {
		if held {
			event := Input{Kind: "button", X: writer.x, Y: writer.y, Button: uint8(button)}
			if err := writer.sendInput(event); err != nil {
				return err
			}
		}
	}
	for usage, held := range writer.keys {
		if held {
			event := Input{Kind: "key", HIDUsage: uint8(usage)}
			if err := writer.sendInput(event); err != nil {
				return err
			}
		}
	}
	return nil
}
