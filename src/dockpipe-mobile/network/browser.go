package network

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	contract "dockpipe/src/lib/domain/remote"
)

const maxMobileBrowserURL = 2048
const maxMobileBrowserDocument = 256 << 10

type MobileBrowserPage struct {
	URL   string              `json:"url"`
	Title string              `json:"title,omitempty"`
	Text  string              `json:"text"`
	Links []MobileBrowserLink `json:"links,omitempty"`
}

type MobileBrowserLink struct {
	URL   string `json:"url"`
	Label string `json:"label"`
}

func (session *Session) MobileBrowserCatalog(ctx context.Context) ([]contract.NetworkCatalog, error) {
	if session.expired() {
		return nil, ErrSessionExpired
	}

	catalogs, err := session.client.BrowserNetworkCatalog(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not load granted browser machines: %w", err)
	}

	available := make([]contract.NetworkCatalog, 0, len(catalogs))
	for _, catalog := range catalogs {
		if catalog.Enabled && (catalog.TLSTrust == nil || catalog.TLSTrust.State != "unavailable") {
			available = append(available, catalog)
		}
	}
	return available, nil
}

func (session *Session) LoadMobileBrowserPage(ctx context.Context, target contract.FeatureTarget, address string) (MobileBrowserPage, error) {
	var page MobileBrowserPage
	if target.Validate() != nil {
		return page, errors.New("select a granted browser machine")
	}
	location, err := mobileBrowserURL(strings.TrimSpace(address))
	if err != nil {
		return page, err
	}
	if session.expired() {
		return page, ErrSessionExpired
	}

	call, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if !session.expiresAt.IsZero() {
		var expire context.CancelFunc
		call, expire = context.WithDeadline(call, session.expiresAt)
		defer expire()
	}

	trust, err := session.mobileBrowserTrust(call, target)
	if err != nil {
		return page, err
	}

	// Every HTTP connection, including redirect targets, uses this exact
	// signed route. The operator's proxy settings and DNS are never consulted.
	transport := &http.Transport{
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 32 << 10,
		TLSHandshakeTimeout:    8 * time.Second,
		ResponseHeaderTimeout:  12 * time.Second,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: trust},
		DialContext: func(_ context.Context, _, destination string) (net.Conn, error) {
			return session.client.DialNetworkTCP(call, target, destination)
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(next *http.Request, previous []*http.Request) error {
			if len(previous) > 5 {
				return errors.New("the page redirected too many times")
			}
			if _, err := mobileBrowserURL(next.URL.String()); err != nil {
				return err
			}
			next.Header.Del("Referer")
			return nil
		},
	}
	request, err := http.NewRequestWithContext(call, http.MethodGet, location.String(), nil)
	if err != nil {
		return page, errors.New("the browser address is invalid")
	}
	request.Header.Set("Accept", "text/html, text/plain;q=0.9")
	request.Header.Set("User-Agent", "Dockpipe Mobile Browser")

	response, err := client.Do(request)
	if err != nil {
		// url.Error includes the complete address. Keep query parameters out of
		// diagnostics while retaining useful transport and certificate errors.
		var failure *url.Error
		if errors.As(err, &failure) {
			err = failure.Err
		}
		return page, fmt.Errorf("could not open the page through %s: %w", target.Node, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return page, fmt.Errorf("the site returned HTTP %d", response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxMobileBrowserDocument+1))
	if err != nil {
		return page, fmt.Errorf("the page could not be read: %w", err)
	}
	if len(body) > maxMobileBrowserDocument {
		return page, errors.New("the page exceeds the 256 KiB preview limit")
	}

	return parseMobileBrowserPage(response.Request.URL, response.Header.Get("Content-Type"), body)
}

func (session *Session) mobileBrowserTrust(ctx context.Context, target contract.FeatureTarget) (*x509.CertPool, error) {
	catalogs, err := session.MobileBrowserCatalog(ctx)
	if err != nil {
		return nil, err
	}
	for _, catalog := range catalogs {
		if catalog.Target != target {
			continue
		}
		if catalog.TLSTrust == nil || catalog.TLSTrust.State == "disabled" {
			return nil, nil
		}

		snapshot, err := session.client.NetworkTrust(ctx, contract.NetworkTrustRequest{
			Schema: contract.NetworkTrustVersion, Target: target, Digest: catalog.TLSTrust.Digest,
		})
		if err != nil || snapshot.Summary() != *catalog.TLSTrust {
			return nil, errors.New("the selected machine's TLS trust could not be verified")
		}
		if len(snapshot.Certificates) == 0 {
			return nil, nil
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			return nil, fmt.Errorf("could not load system TLS roots: %w", err)
		}
		for _, encoded := range snapshot.Certificates {
			certificate, err := x509.ParseCertificate(encoded)
			if err != nil {
				return nil, errors.New("the selected machine supplied an invalid TLS root")
			}
			roots.AddCert(certificate)
		}
		return roots, nil
	}
	return nil, errors.New("the selected browser machine is offline or its grant changed. Refresh machines and select it again")
}

func mobileBrowserURL(address string) (*url.URL, error) {
	if address == "" || len(address) > maxMobileBrowserURL || strings.ContainsAny(address, "\r\n\t\\") {
		return nil, errors.New("enter an HTTP or HTTPS address up to 2048 bytes")
	}
	location, err := url.Parse(address)
	if err != nil || location.User != nil || location.Opaque != "" || location.Hostname() == "" ||
		(location.Scheme != "http" && location.Scheme != "https") {
		return nil, errors.New("enter an HTTP or HTTPS address without embedded credentials")
	}
	port := location.Port()
	if port == "" {
		port = "80"
		if location.Scheme == "https" {
			port = "443"
		}
	}
	if contract.ValidateNetworkAddress(net.JoinHostPort(location.Hostname(), port)) != nil {
		return nil, errors.New("the site's host or port is invalid")
	}
	return location, nil
}
