//go:build !windows

package remote

import (
	"context"
	"errors"
	"net"
)

func bindConsolePrompt(ctx context.Context, _ net.Conn, _ int) context.Context {
	return ctx
}

func readSecurityReply(_ context.Context, connection net.Conn, _ int, _ string) ([]byte, error) {
	return readOperatorSecurityResponse(connection)
}

func RunConsoleHelper(context.Context, string) error {
	return errors.New("the broker console helper requires Windows")
}
