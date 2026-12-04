package remoteidentity

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"time"
)

// The private pairing QR and the signed desktop relay binding carry a SHA-256
// fingerprint, so the trusted leaf is available only during the TLS handshake.
// Desktop peers have a session identity in place of a DNS name.
func PinnedServerTrust(fingerprint, hostname string, checkChannel func(tls.ConnectionState) error) (*tls.Config, error) {
	pin, err := hex.DecodeString(fingerprint)
	if err != nil || len(pin) != sha256.Size {
		return nil, errors.New("invalid server certificate fingerprint")
	}

	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		ServerName: hostname,
		// VerifyConnection authenticates the leaf against the supplied pin
		// before using it as the sole trust anchor for X.509 verification.
		InsecureSkipVerify: true, // #nosec G402 -- VerifyConnection requires the exact pin and validates the leaf.
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("missing server certificate")
			}

			leaf := state.PeerCertificates[0]
			digest := sha256.Sum256(leaf.Raw)
			if subtle.ConstantTimeCompare(digest[:], pin) != 1 {
				return errors.New("server certificate fingerprint mismatch")
			}

			roots := x509.NewCertPool()
			roots.AddCert(leaf)
			now := time.Now()
			if !now.Before(leaf.NotAfter) {
				return errors.New("server certificate has expired")
			}
			if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: hostname, CurrentTime: now}); err != nil {
				return err
			}

			if checkChannel != nil {
				return checkChannel(state)
			}
			return nil
		},
	}, nil
}
