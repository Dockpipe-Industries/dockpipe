package network

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

const (
	PairingQRPrefix = "dockpipe://pair-test?"
	PairingPath     = "/v1/mobile-test/pair"
)

func PairingQR(origin, code string, certificate []byte) string {
	digest := sha256.Sum256(certificate)
	fields := url.Values{"origin": {origin}, "pin": {hex.EncodeToString(digest[:])}, "code": {code}}
	return PairingQRPrefix + fields.Encode()
}

func redeemPairing(ctx context.Context, data []byte) ([]byte, string, error) {
	invalid := errors.New("scan a Dockpipe test network pairing code")
	if len(data) > MaxInvitationBytes {
		return nil, "", invalid
	}

	qr, err := url.Parse(string(data))
	if err != nil || !strings.HasPrefix(string(data), PairingQRPrefix) || qr.Fragment != "" {
		return nil, "", invalid
	}

	fields, err := url.ParseQuery(qr.RawQuery)
	if err != nil || len(fields) != 3 || len(fields["origin"]) != 1 || len(fields["code"]) != 1 || len(fields["pin"]) != 1 {
		return nil, "", invalid
	}

	origin, code := fields.Get("origin"), fields.Get("code")
	endpoint, err := url.Parse(origin)
	if err != nil || contract.Endpoint(origin) != nil || endpoint.Hostname() == "" ||
		origin != "https://"+endpoint.Host || !secret(code) {
		return nil, "", invalid
	}

	pin, err := hex.DecodeString(fields.Get("pin"))
	if err != nil || len(pin) != sha256.Size {
		return nil, "", invalid
	}

	transport := &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13,
		// The private QR supplies the expected leaf pin. The callback also
		// checks the hostname and certificate validity before sending the code.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return invalid
			}

			leaf := state.PeerCertificates[0]
			digest := sha256.Sum256(leaf.Raw)
			now := time.Now()
			if !bytes.Equal(pin, digest[:]) || leaf.VerifyHostname(endpoint.Hostname()) != nil ||
				now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
				return invalid
			}

			return nil
		},
	}}
	defer transport.CloseIdleConnections()

	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+PairingPath, strings.NewReader(code))
	if err != nil {
		return nil, "", invalid
	}

	response, err := client.Do(request)
	if err != nil {
		return nil, "", errors.New("could not reach the test network securely. Check the connection and scan a fresh code")
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, "", errors.New("this pairing code is invalid, expired, or already used. Ask for a fresh code")
	}

	invitation, err := io.ReadAll(io.LimitReader(response.Body, MaxInvitationBytes+1))
	if err != nil || len(invitation) > MaxInvitationBytes {
		return nil, "", invalid
	}

	return invitation, origin, nil
}
