//go:build linux || darwin || windows

package application

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	api "dockpipe/src/lib/sdk/workflowapi"
)

func startWorkflowAPITestServer(t *testing.T, parent context.Context, args ...string) (string, func()) {
	t.Helper()

	ctx, cancel := context.WithCancel(parent)
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := serveWorkflowAPI(ctx, args, writer)
		_ = writer.CloseWithError(err)
		done <- err
	}()
	shutdown := sync.OnceFunc(func() {
		cancel()
		_ = reader.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(shutdown)

	address, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		t.Fatalf("read server address: %v", err)
	}
	return strings.TrimSpace(address), shutdown
}

func callWorkflowCapability[Output any](t *testing.T, ctx context.Context, client *api.Client, name string, input any) Output {
	t.Helper()

	request, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("encode %s input: %v", name, err)
	}
	result, err := client.Invoke(ctx, name, request)
	if err != nil {
		t.Fatalf("invoke %s: %v", name, err)
	}

	var output Output
	if err := json.Unmarshal(result, &output); err != nil {
		t.Fatalf("decode %s output: %v", name, err)
	}
	return output
}

func requireWorkflowHTTPStatus(t *testing.T, err error, status int) {
	t.Helper()
	var failure *api.APIError
	if !errors.As(err, &failure) || failure.Status != status {
		t.Fatalf("expected HTTP %d, got %v", status, err)
	}
}
