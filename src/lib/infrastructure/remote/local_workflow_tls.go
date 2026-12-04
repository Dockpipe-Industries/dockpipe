package remote

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"math/big"
	"net"
	"net/http"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

// Each embedded broker has its own TLS identity. Only clients provisioned by
// this monitor trust it. Broker message signatures and grants still apply.
func localWorkflowTLS() (*tls.Config, *x509.CertPool, error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.AddDate(1, 0, 0),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	encoded, err := x509.CreateCertificate(rand.Reader, &template, &template, public, private)
	if err != nil {
		return nil, nil, err
	}
	certificate, err := x509.ParseCertificate(encoded)
	if err != nil {
		return nil, nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(certificate)
	config := &tls.Config{
		MinVersion: tls.VersionTLS13,
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{encoded}, PrivateKey: private, Leaf: certificate,
		}},
	}
	return config, roots, nil
}

func newLocalWorkflowClient(config contract.WorkerConfig, roots *x509.CertPool) (*Client, error) {
	client, err := NewWorkerClient(config)
	if err != nil {
		return nil, err
	}
	client.HTTP.Transport.(*http.Transport).TLSClientConfig.RootCAs = roots
	return client, nil
}
