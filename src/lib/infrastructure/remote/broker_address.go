package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	contract "dockpipe/src/lib/domain/remote"
)

var ErrBrokerAlreadyRunning = errors.New("a Dockpipe broker is already running")

// CheckBrokerAddress sends no credentials. A new setup has no incumbent.
// Service maintenance may restart the broker whose identity is saved in root.
func CheckBrokerAddress(ctx context.Context, endpoint, root string) error {
	if err := contract.Endpoint(endpoint); err != nil {
		return err
	}
	return checkBrokerAddress(ctx, strings.TrimSuffix(endpoint, "/"), root, edgeHTTPClient())
}

func checkBrokerAddress(ctx context.Context, endpoint, root string, client *http.Client) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/v1/health", strings.NewReader("{}"))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var dns *net.DNSError
		if (errors.As(err, &dns) && dns.IsNotFound) || errors.Is(err, syscall.ECONNREFUSED) {
			return nil
		}
		return fmt.Errorf("cannot check for an existing broker at %s: %w", endpoint, err)
	}
	defer response.Body.Close()

	// A new hostname or a stopped tunnel can already have an edge route.
	switch response.StatusCode {
	case http.StatusNotFound, http.StatusBadGateway, http.StatusGatewayTimeout, 530:
		return nil
	case http.StatusOK:
	default:
		return fmt.Errorf("cannot confirm broker availability at %s (HTTP %d); check the address before retrying", endpoint, response.StatusCode)
	}

	// Health returns a schema identifier only. Reject unrelated success pages
	// and truncated responses instead of assuming the address is unused.
	const maxHealthBytes = 4096
	body, err := io.ReadAll(io.LimitReader(response.Body, maxHealthBytes+1))
	var health struct {
		Schema string `json:"schema"`
	}
	if err != nil || len(body) > maxHealthBytes || json.Unmarshal(body, &health) != nil || health.Schema != contract.Version {
		return fmt.Errorf("another service responded at %s; choose a different broker address", endpoint)
	}

	if root != "" {
		var state BrokerState
		if err := ReadPrivate(filepath.Join(root, "broker.json"), &state); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if state.Identity != nil && probeEdgePublic(ctx, endpoint, state.Identity.PublicKey, client) == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return fmt.Errorf("%w at %s; connect to it or choose another hostname", ErrBrokerAlreadyRunning, endpoint)
}
