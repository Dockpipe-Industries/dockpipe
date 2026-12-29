package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

type Client struct {
	securityCall           func(context.Context, SecurityRequest) (SecurityResponse, error)
	CheckScopedSession     func() error
	ReauthenticateOperator func(context.Context) error
	OperatorProof          func(context.Context, string, []byte) (SecurityProof, error)
	Identity               *remoteidentity.Identity
	BrokerKey              string
	Endpoint               string
	Token                  string
	HTTP                   *http.Client
	desktopDiscoveryEpoch  atomic.Pointer[string]
}

func NewClient(endpoint, token string) (*Client, error) {
	if err := contract.Endpoint(endpoint); err != nil {
		return nil, err
	}
	return &Client{
		Endpoint: strings.TrimSuffix(endpoint, "/"),
		Token:    token,
		HTTP: &http.Client{
			Timeout:       20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("remote redirects are forbidden") },
			Transport: &http.Transport{
				TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS13},
				MaxResponseHeaderBytes: 16 << 10,
				IdleConnTimeout:        30 * time.Second,
			},
		},
	}, nil
}

type workflowMutationNotDispatched struct{ error }

func (err workflowMutationNotDispatched) Unwrap() error { return err.error }

// IsWorkflowMutationNotDispatched reports that the client failed before
// handing the workflow submission or cancellation request to HTTP.
func IsWorkflowMutationNotDispatched(err error) bool {
	var notDispatched workflowMutationNotDispatched
	return errors.As(err, &notDispatched)
}

func (c *Client) Call(ctx context.Context, path string, input, output any) error {
	switch path {
	case terminalInputPath, contract.BatchSubmitPath, "/v1/submit", "/v1/cancel":
		var dispatched bool
		err := c.call(ctx, path, input, output, &dispatched, c.machineNonce)
		if err == nil || dispatched {
			return err
		}
		if path == terminalInputPath {
			return terminalInputNotDispatched{err}
		}
		return workflowMutationNotDispatched{err}
	default:
		return c.call(ctx, path, input, output, nil, c.machineNonce)
	}
}

func (c *Client) call(ctx context.Context, path string, input, output any, dispatched *bool, challenge func(context.Context) (string, error)) error {
	if c.CheckScopedSession != nil {
		if err := c.CheckScopedSession(); err != nil {
			return err
		}
	}

	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	if len(data) > contract.MaxBody {
		return errors.New("remote request exceeds size limit")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.Token)
	request.Header.Set("Content-Type", "application/json")
	if path == "/v1/next" {
		request.Header.Set(batchWorkerHeader, "1")
	}
	var operatorProof SecurityProof
	if c.OperatorProof != nil && contract.OperatorScope(path) != "" {
		operatorProof, err = c.OperatorProof(ctx, path, data)
		if err != nil {
			return err
		}
		request.Header.Set(operatorProofHeader, operatorProof.Header)
	}
	nonce := ""
	if c.Identity != nil {
		if remoteidentity.Fingerprint(c.BrokerKey) == "" {
			return errors.New("paired broker machine identity is required")
		}
		nonce, err = challenge(ctx)
		if err != nil {
			return err
		}
		signature, signErr := c.Identity.Sign(machineMessage("request", nonce, path, 0, data))
		if signErr != nil {
			return signErr
		}
		request.Header.Set(machineNonceHeader, nonce)
		request.Header.Set(machineSignatureHeader, signature)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dispatched != nil {
		*dispatched = true
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return fmt.Errorf("remote connection failed: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, contract.MaxBody+1))
	if err != nil {
		return err
	}
	if len(body) > contract.MaxBody {
		return errors.New("remote response exceeds size limit")
	}
	if c.Identity != nil && !remoteidentity.Verify(c.BrokerKey, machineMessage("response", nonce, path, response.StatusCode, body), response.Header.Get(machineSignatureHeader)) {
		return errors.New("broker machine response verification failed")
	}
	if operatorProof.Header != "" && !remoteidentity.Verify(operatorProof.BrokerKey,
		machineMessage("operator-response", operatorProof.Nonce, path, response.StatusCode, body), response.Header.Get(operatorResponseHeader)) {
		return errors.New("broker operator response verification failed; authority may have locked or expired")
	}
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusConflict && (operatorProof.Header != "" || c.Identity != nil) {
			if string(body) == errAccessDenied.Error() {
				return errAccessDenied
			}
			if rejection := terminalEpochRejection(path); rejection != nil && string(body) == rejection.Error() {
				return rejection
			}
			if c.Identity != nil && string(body) == ErrNamedSignInRequired.Error() {
				return ErrNamedSignInRequired
			}
			if c.Identity != nil && string(body) == ErrOIDCSignInRequired.Error() {
				return ErrOIDCSignInRequired
			}
			if reason := groupRejection(string(body)); reason != nil {
				return reason
			}
		}
		// Provider error pages and reflected content are not safe diagnostics.
		return &HTTPError{StatusCode: response.StatusCode, authenticated: c.Identity != nil || operatorProof.Header != ""}
	}
	if output == nil {
		return nil
	}
	return Decode(body, output)
}

// NewWorkerClient retains legacy paired workers, while new pairings require
// proof from both persistent machine identities on every worker request.
func NewWorkerClient(config contract.WorkerConfig) (*Client, error) {
	client, err := NewClient(config.Endpoint, config.Token)
	if err != nil {
		return nil, err
	}
	if config.MachineKey == "" && len(config.MachinePrivateKey) == 0 && config.BrokerKey == "" {
		return client, nil
	}
	identity := remoteidentity.Identity{PublicKey: config.MachineKey, PrivateKey: config.MachinePrivateKey}
	if err := identity.Validate(); err != nil {
		return nil, err
	}
	if remoteidentity.Fingerprint(config.BrokerKey) == "" {
		return nil, errors.New("paired broker machine identity is required")
	}
	client.Identity = &identity
	client.BrokerKey = config.BrokerKey
	return client, nil
}
