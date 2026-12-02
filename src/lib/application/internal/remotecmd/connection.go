package remotecmd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

// A separate file preserves compatibility with existing operator/edge state.
// Hosted credentials stay private; info uses an explicit public projection.
type connectionConfig struct {
	Schema     string                          `json:"schema"`
	Mode       string                          `json:"mode"`
	Endpoint   string                          `json:"endpoint"`
	Resolver   infrastructure.ResolverMetadata `json:"resolver"`
	Token      string                          `json:"token,omitempty"`
	EdgeDigest string                          `json:"edge_digest,omitempty"`
}

func readConnection(root string) (*connectionConfig, error) {
	var config connectionConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "connection.json"), &config); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if config.Schema != contract.Version || (config.Mode != "local" && config.Mode != "hosted") {
		return nil, errors.New("invalid remote connection metadata")
	}
	if err := contract.Endpoint(config.Endpoint); err != nil {
		return nil, err
	}
	if config.Mode == "hosted" {
		for _, name := range []string{"operator.json", "broker.json", "edge.json"} {
			if _, err := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(err) {
				return nil, errors.New("hosted and local broker state overlap; preserve state and select separate connection directories")
			}
		}
		if err := validateHostedCredential(config.Endpoint, config.Token); err != nil {
			return nil, err
		}
	}
	return &config, nil
}

func validateHostedCredential(endpoint, token string) error {
	if err := contract.Endpoint(endpoint); err != nil {
		return err
	}
	if !strings.HasPrefix(endpoint, "https://") || len(token) < 32 || len(token) > 8192 {
		return errors.New("hosted broker requires an HTTPS origin and a bounded private credential")
	}
	for _, character := range token {
		if character < 33 || character > 126 {
			return errors.New("hosted broker credential must contain only visible ASCII characters")
		}
	}
	return nil
}

func edgeDigest(edge contract.EdgeConfig) string {
	data, _ := json.Marshal(edge)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func operatorClient(root string) (*remoteio.Client, error) {
	scoped, err := usesScopedOperator(root)
	if err != nil {
		return nil, err
	}
	if scoped {
		return scopedOperatorClient(root)
	}
	return localOperatorClient(root)
}

func usesScopedOperator(root string) (bool, error) {
	_, err := os.Lstat(filepath.Join(root, "scoped-operator.json"))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := requireScopedOperatorDirectory(root); err != nil {
		return false, err
	}
	return true, nil
}

func requireScopedOperatorDirectory(root string) error {
	_, err := os.Lstat(filepath.Join(root, "operator.json"))
	if err == nil {
		return errors.New("scoped client and local broker owner must use separate remote state directories")
	}
	if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func localOperatorClient(root string) (*remoteio.Client, error) {
	connection, err := readConnection(root)
	if err != nil {
		return nil, err
	}
	if connection != nil && connection.Mode == "hosted" {
		return nil, errors.New("hosted broker management requires OS-session protocol support; static bearer fallback is disabled")
	}
	var config OperatorConfig
	if err := remoteio.ReadPrivate(filepath.Join(root, "operator.json"), &config); err != nil {
		if os.IsNotExist(err) {
			return nil, errors.New("broker management is not configured on this computer; worker pairing only permits receiving workflows. Manage jobs from the computer that approved pairing, or sign in to your hosted broker here")
		}
		return nil, err
	}
	if err := validateListen(config.Listen); err != nil {
		return nil, err
	}
	// Locally hosted administration stays on loopback, never on its public edge.
	var brokerState remoteio.BrokerState
	if err := remoteio.ReadPrivate(filepath.Join(root, "broker.json"), &brokerState); err != nil {
		return nil, err
	}
	if brokerState.OperatorSecurity != contract.OperatorSecurityVersion || brokerState.Identity == nil {
		return nil, errors.New("local broker requires an explicit updated service restart before OS-authenticated remote access is available")
	}
	client, err := remoteio.NewClient("http://"+config.Listen, config.Token)
	if err != nil {
		return nil, err
	}
	client.ProtectLocalOperator(brokerState.Identity.PublicKey)
	client.ReauthenticateOperator = reauthenticateRemote
	return client, nil
}

// OpenScopedClient opens an already authenticated scoped operator session.
// Service clients must never fall back to the local broker owner's authority.
func OpenScopedClient(root string) (*remoteio.Client, error) {
	scoped, err := usesScopedOperator(root)
	if err != nil {
		return nil, err
	}
	if !scoped {
		return nil, errors.New("a scoped operator session is required")
	}
	return scopedOperatorClient(root)
}
