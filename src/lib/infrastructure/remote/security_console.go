package remote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"time"
)

// Only a verified service and a separate, image-checked console helper use
// this channel. The requesting client never receives the challenge or reply.
func bindConsolePipe(ctx context.Context, pipe net.Conn) (func(), error) {
	deadline := time.Now().Add(120 * time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	if err := pipe.SetDeadline(deadline); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = pipe.Close() })
	return func() { stop() }, nil
}

// Bind the helper's confirmation to this one exchange. The digest prevents
// reflection, not forgery. Trust comes from kernel verification of both ends.
func verifyConsoleHelper(ctx context.Context, pipe net.Conn) error {
	release, err := bindConsolePipe(ctx, pipe)
	if err != nil {
		return err
	}
	defer release()
	var challenge [32]byte
	if _, err := rand.Read(challenge[:]); err != nil {
		return err
	}
	if _, err := pipe.Write(challenge[:]); err != nil {
		return err
	}
	expected := sha256.Sum256(challenge[:])
	var response [32]byte
	if _, err := io.ReadFull(pipe, response[:]); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("the Windows Hello prompt did not complete")
	}
	if subtle.ConstantTimeCompare(expected[:], response[:]) != 1 {
		return errors.New("invalid Windows Hello helper confirmation")
	}
	return ctx.Err()
}

func confirmConsolePrompt(ctx context.Context, pipe net.Conn, prompt func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	release, err := bindConsolePipe(ctx, pipe)
	if err != nil {
		return err
	}
	defer release()
	var challenge [32]byte
	if _, err := io.ReadFull(pipe, challenge[:]); err != nil {
		return err
	}
	// Closing the authenticated pipe revokes a pending prompt. Any second
	// input is also a protocol violation. The server closes after reading.
	complete := make(chan struct{})
	go func() {
		var extra [1]byte
		_, _ = pipe.Read(extra[:])
		close(complete)
		cancel()
	}()
	if err := prompt(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	response := sha256.Sum256(challenge[:])
	if _, err := pipe.Write(response[:]); err != nil {
		return err
	}
	<-complete
	return nil
}

func validConsolePair(serviceSession, clientSession, active uint32, registered, servicePID uint32) bool {
	return serviceSession == 0 && clientSession != 0 && clientSession != ^uint32(0) &&
		clientSession == active && servicePID != 0 && registered == servicePID
}
