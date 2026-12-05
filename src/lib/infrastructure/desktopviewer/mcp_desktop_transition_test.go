//go:build linux

package desktopviewer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func startDesktopMediaTransition(t *testing.T, ctx context.Context, backend string, env []string) (string, http.RoundTripper) {
	t.Helper()
	host := os.Getenv("DOCKPIPE_TEST_DESKTOP_PIPESERVE_HOST")
	if host == "" {
		return backend, http.DefaultTransport
	}

	certificates := os.Getenv("DOCKPIPE_TEST_DESKTOP_PIPESERVE_CERTIFICATES")
	ca := filepath.Join(certificates, "ca.crt")
	clientCert := filepath.Join(certificates, "client.crt")
	encoded, err := os.ReadFile(clientCert)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := pem.Decode(encoded)
	if leaf == nil {
		t.Fatal("invalid fixture client certificate")
	}
	fingerprint := sha256.Sum256(leaf.Bytes)
	certificate, err := tls.LoadX509KeyPair(clientCert, filepath.Join(certificates, "client.key"))
	if err != nil {
		t.Fatal(err)
	}
	caPEM, err := os.ReadFile(ca)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("invalid fixture CA")
	}
	origin, err := url.Parse(backend)
	if err != nil || origin.Hostname() != "127.0.0.1" {
		t.Fatalf("unexpected fixture backend origin: %q", backend)
	}

	command := exec.CommandContext(ctx, host, filepath.Join(certificates, "server.crt"),
		filepath.Join(certificates, "server.key"), ca, hex.EncodeToString(fingerprint[:]), origin.Port())
	command.Env = env
	command.Stderr = os.Stderr
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Signal(os.Interrupt)
		_ = command.Wait()
	})

	address, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || !strings.HasPrefix(address, "https://127.0.0.1:") {
		t.Fatalf("PipeServe transition host did not start: %q, %v", address, err)
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{certificate},
	}}
	t.Cleanup(transport.CloseIdleConnections)

	return strings.TrimSpace(address), transport
}
