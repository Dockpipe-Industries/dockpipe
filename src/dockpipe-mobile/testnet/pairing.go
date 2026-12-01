package main

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"dockpipe/src/dockpipe-mobile/network"
	"dockpipe/src/lib/infrastructure/remote"
)

const pairingName = "pairing-qr.txt"

func qrPairing(scratch string, invitation network.Invitation, fallback http.Handler) (http.Handler, error) {
	code, err := remote.Secret()
	if err != nil {
		return nil, err
	}

	pairingURI := network.PairingQR(invitation.Endpoint, code, invitation.TestCertificate)
	wire, err := json.Marshal(invitation)
	if err != nil {
		return nil, err
	}

	if err := os.WriteFile(filepath.Join(scratch, pairingName), []byte(pairingURI), 0600); err != nil {
		return nil, err
	}

	var lock sync.Mutex
	used := false
	expires := time.Now().Add(15 * time.Minute)

	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != network.PairingPath {
			fallback.ServeHTTP(writer, request)
			return
		}

		if request.Method != http.MethodPost {
			writer.Header().Set("Allow", http.MethodPost)
			writer.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		candidate, err := io.ReadAll(http.MaxBytesReader(writer, request.Body, int64(len(code))))
		if err != nil || subtle.ConstantTimeCompare(candidate, []byte(code)) != 1 {
			writer.WriteHeader(http.StatusForbidden)
			return
		}

		lock.Lock()
		if used || !time.Now().Before(expires) {
			lock.Unlock()
			writer.WriteHeader(http.StatusForbidden)
			return
		}
		used = true
		lock.Unlock()

		writer.Header().Set("Content-Type", "application/json")
		writer.Header().Set("Cache-Control", "no-store")
		_, _ = writer.Write(wire)
	}), nil
}
