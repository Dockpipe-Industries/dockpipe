package remote

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
)

const (
	brokerBackupIssuerSettings = "oidc-issuer.json"
	brokerBackupExternalOIDC   = "oidc.json"
	brokerBackupSigningPrefix  = "oidc-signing-"
	brokerBackupAckPrefix      = "job-interruption-acknowledgement-"
)

var brokerBackupTopLevel = []string{
	"broker.json",
	"operator.json",
	brokerBackupIssuerSettings,
	brokerBackupExternalOIDC,
	administratorServiceConfigName,
	"feature-operations.json",
}

var brokerBackupJobDirectories = []string{"bundles", "results", "terminal-jobs"}

func brokerBackupMemberLimit(name string) int64 {
	switch name {
	case "broker.json":
		return 32 << 20
	case "operator.json", brokerBackupExternalOIDC, brokerBackupIssuerSettings:
		return 32 << 10
	case administratorServiceConfigName:
		return 32 << 10
	case "feature-operations.json":
		return contract.MaxFeatureStorage
	}

	directory, base, nested := strings.Cut(name, "/")
	if nested {
		id, ok := strings.CutSuffix(base, ".json")
		if !ok || !contract.ValidID(id) {
			return 0
		}

		switch directory {
		case "bundles", "results":
			return contract.MaxBody
		case "terminal-jobs":
			return maxArchivedJobBytes
		}
		return 0
	}

	base, ok := strings.CutSuffix(name, ".json")
	if !ok {
		return 0
	}
	if issuer, ok := strings.CutPrefix(base, brokerBackupSigningPrefix); ok && validMachineNonce(issuer) {
		return 2 << 10
	}
	if id, ok := strings.CutPrefix(base, brokerBackupAckPrefix); ok && contract.ValidID(id) {
		return maxJobInterruptionAcknowledgementBytes
	}
	return 0
}

func visitBrokerBackupDirectory(ctx context.Context, root, directory string, visit func(string) error) error {
	path := filepath.Join(root, directory)
	if err := infrastructure.ValidatePrivatePath(path, true); err != nil {
		if directory != "" && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}

	handle, err := os.Open(path)
	if err != nil {
		return err
	}
	defer handle.Close()

	// Read in bounded batches, including unrecognized entries, so a directory
	// that cannot be inspected within the documented count fails explicitly.
	count := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := handle.Readdirnames(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		count += len(names)
		if count > maxBrokerBackupMembers {
			return errors.New("broker backup cannot inspect more than 16384 names in a state directory")
		}
		for _, name := range names {
			if directory != "" {
				name = directory + "/" + name
			} else if !strings.HasPrefix(name, brokerBackupAckPrefix) {
				continue
			}

			if brokerBackupMemberLimit(name) != 0 {
				if err := visit(name); err != nil {
					return err
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
}

func brokerBackupKeyName(data []byte) (string, error) {
	var settings struct {
		Issuer   string `json:"issuer"`
		ClientID string `json:"client_id"`
	}
	if err := Decode(data, &settings); err != nil {
		return "", errors.New("invalid built-in OIDC settings in broker state")
	}

	issuer, err := url.Parse(settings.Issuer)
	identity := contract.NetworkUserIdentity{Issuer: settings.Issuer, Subject: "validation"}
	if err != nil || identity.Validate() != nil || issuer.Scheme != "https" || !builtinOIDCClientID.MatchString(settings.ClientID) {
		return "", errors.New("invalid built-in OIDC settings in broker state")
	}
	return brokerBackupSigningPrefix + Hash(settings.Issuer) + ".json", nil
}

func validateBrokerBackupMembers(members []brokerBackupMember) error {
	var broker, operator, issuerSettings, signingKey []byte
	signingKeyName := ""
	for _, member := range members {
		if !json.Valid(member.data) {
			return fmt.Errorf("invalid JSON in broker backup member %s", member.name)
		}

		switch member.name {
		case "broker.json":
			broker = member.data
		case "operator.json":
			operator = member.data
		case brokerBackupIssuerSettings:
			issuerSettings = member.data
		case brokerBackupExternalOIDC:
			var settings struct {
				Issuer          string `json:"issuer"`
				ClientID        string `json:"client_id"`
				RedirectURI     string `json:"redirect_uri"`
				ClientSecretEnv string `json:"client_secret_env,omitempty"`
			}
			if err := Decode(member.data, &settings); err != nil {
				return errors.New("external OIDC settings must contain only the provider configuration and its secret environment reference")
			}
		default:
			if strings.HasPrefix(member.name, brokerBackupSigningPrefix) {
				if signingKeyName != "" {
					return errors.New("broker backup contains multiple built-in OIDC signing keys")
				}
				signingKey, signingKeyName = member.data, member.name
			}
		}
	}

	// Validate the agreement of the durable authority and operator credential
	// without a broker startup, which would mutate the restored snapshot.
	var state struct {
		Nodes        map[string]Enrollment   `json:"nodes"`
		Jobs         map[string]contract.Job `json:"jobs"`
		Schema       string                  `json:"schema"`
		AdminHash    string                  `json:"admin_hash"`
		Pairings     json.RawMessage         `json:"pairings"`
		PairingUntil time.Time               `json:"pairing_until"`
	}
	var config struct {
		Schema   string `json:"schema"`
		Endpoint string `json:"endpoint"`
		Listen   string `json:"listen"`
		Token    string `json:"token"`
	}
	if json.Unmarshal(broker, &state) != nil || state.Schema != contract.Version || state.Nodes == nil || state.Jobs == nil || len(state.Nodes) > 64 || len(state.Jobs) > contract.MaxJobs ||
		Decode(operator, &config) != nil || config.Schema != contract.Version ||
		contract.Endpoint(config.Endpoint) != nil || config.Listen == "" ||
		!validMachineNonce(config.Token) || !matches(config.Token, state.AdminHash) {
		return errors.New("invalid or incomplete local broker and operator credentials")
	}

	if len(state.Pairings) != 0 || !state.PairingUntil.IsZero() {
		return errors.New("broker backup contains a pending pairing session or open pairing window")
	}

	if issuerSettings == nil {
		if signingKey != nil {
			return errors.New("built-in OIDC signing key has no issuer configuration")
		}
		return nil
	}

	expected, err := brokerBackupKeyName(issuerSettings)
	if err != nil {
		return err
	}
	if signingKeyName != expected {
		return errors.New("built-in OIDC signing key is missing; verify the issuer has been initialized before backing it up")
	}
	var der []byte
	defer func() { clear(der) }()
	if err := Decode(signingKey, &der); err != nil {
		return errors.New("invalid built-in OIDC signing key in broker backup")
	}
	if key, err := x509.ParsePKCS1PrivateKey(der); err != nil || key.N.BitLen() != 2048 {
		return errors.New("invalid built-in OIDC signing key in broker backup")
	}
	return nil
}

func resetBrokerBackupPairing(data []byte) ([]byte, error) {
	var state map[string]json.RawMessage
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, err
	}

	delete(state, "pairings")
	delete(state, "pairing_until")
	return json.Marshal(state)
}

func collectBrokerBackup(ctx context.Context, root string) ([]byte, error) {
	var snapshot []byte
	var issuerKey string
	count := 0
	visit := func(name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := readPrivateData(filepath.Join(root, filepath.FromSlash(name)), brokerBackupMemberLimit(name))
		if err != nil {
			return err
		}
		defer clear(data)

		if name == brokerBackupIssuerSettings {
			issuerKey, err = brokerBackupKeyName(data)
			if err != nil {
				return err
			}
		}
		if name == "broker.json" {
			data, err = resetBrokerBackupPairing(data)
			if err != nil {
				return errors.New("invalid broker metadata")
			}
			defer clear(data)
		}
		if count == maxBrokerBackupMembers {
			return errors.New("broker backup exceeds its member limit")
		}
		count++
		snapshot, err = appendBrokerBackupMember(snapshot, name, data)
		return err
	}

	for _, name := range brokerBackupTopLevel {
		if err := visit(name); err != nil && (!errors.Is(err, os.ErrNotExist) || name == "broker.json" || name == "operator.json") {
			clear(snapshot)
			return nil, fmt.Errorf("read broker backup member %s: %w", name, err)
		}
	}
	if issuerKey != "" {
		if err := visit(issuerKey); err != nil {
			clear(snapshot)
			return nil, fmt.Errorf("read built-in OIDC signing key: %w", err)
		}
	}
	for _, directory := range append([]string{""}, brokerBackupJobDirectories...) {
		if err := visitBrokerBackupDirectory(ctx, root, directory, visit); err != nil {
			clear(snapshot)
			return nil, err
		}
	}
	return snapshot, nil
}
