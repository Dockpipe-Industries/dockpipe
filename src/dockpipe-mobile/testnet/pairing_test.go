package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dockpipe/src/dockpipe-mobile/network"
	"dockpipe/src/lib/infrastructure/remote"
)

func TestPairingQRChecksTheBrokerAndCanBeRedeemedOnce(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	scratch := filepath.Join(t.TempDir(), "network")
	if err := remote.PrivateDirectory(scratch); err != nil {
		t.Fatal(err)
	}

	broker, invitation, err := createFixture(scratch, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	invitation.TestCertificate = server.Certificate().Raw
	invitation.HostApprovalTest = true
	invitation.HostApprovalPlatform = "darwin"

	executions := make(chan approvalProof, 2)
	approval, err := newPreviewApproval(invitation, "darwin", "test-policy",
		func(_ context.Context, proof approvalProof) error {
			executions <- proof
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	broker.SetMobileApprovalHandler(approval.handle)

	handler, err := qrPairing(scratch, invitation, inventoryOnly(broker))
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/", handler)

	data, err := os.ReadFile(filepath.Join(scratch, pairingName))
	if err != nil {
		t.Fatal(err)
	}

	qr, err := url.Parse(string(data))
	if err != nil {
		t.Fatal(err)
	}
	code := qr.Query().Get("code")
	request := func(candidate string) int {
		t.Helper()

		response, err := server.Client().Post(server.URL+network.PairingPath, "text/plain", strings.NewReader(candidate))
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, response.Body)

		return response.StatusCode
	}

	if status := request(strings.Repeat("0", len(code))); status != http.StatusForbidden {
		t.Fatalf("wrong pairing code returned %d", status)
	}

	wrongPin := network.PairingQR(server.URL, code, []byte("different certificate"))
	if session, _, err := network.Connect(ctx, []byte(wrongPin)); err == nil || session != nil {
		t.Fatal("sign-in accepted the wrong certificate pin")
	}

	session, environments, enrollment, err := network.Pair(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(enrollment)

	if !session.CanTestHostApproval() || session.HostApprovalPlatform() != "darwin" || len(environments) != 2 {
		t.Fatalf("unexpected scoped session: host=%q, environments=%d", session.HostApprovalPlatform(), len(environments))
	}

	runs, err := session.RecentWorkflowRuns(ctx)
	if err != nil || len(runs) != 1 || runs[0].ID != "preview-workflow" || runs[0].Machine != "test-blue" {
		t.Fatalf("unexpected scoped workflow runs: %+v, %v", runs, err)
	}

	phone, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	phoneKey, err := phone.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}

	challenge, err := session.BeginHostApproval(ctx, phoneKey)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := challenge.SigningBytes(true)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(payload)
	signature, err := ecdsa.SignASN1(rand.Reader, phone, digest[:])
	if err != nil {
		t.Fatal(err)
	}

	decision := network.HostApprovalDecision{Nonce: challenge.Nonce, Signature: signature}
	if !session.CompleteHostApproval(ctx, decision) || session.CompleteHostApproval(ctx, decision) {
		t.Fatal("the scoped macOS action should be dispatched exactly once")
	}

	if len(executions) != 1 {
		t.Fatalf("native action dispatched %d times", len(executions))
	}

	proof := <-executions
	if proof.Request.Nonce != challenge.Nonce || proof.Request.HostPlatform != "darwin" ||
		proof.Request.OperationDigest != challenge.OperationDigest {
		t.Fatal("the native action received a different approval request")
	}

	if status := request(code); status != http.StatusForbidden {
		t.Fatalf("replayed pairing code returned %d", status)
	}

	if _, _, err := network.Unlock(ctx, "https://different-network.invalid", enrollment); err == nil {
		t.Fatal("saved enrollment unlocked the wrong network")
	}
	unlocked, visible, err := network.Unlock(ctx, server.URL, enrollment)
	if err != nil || len(visible) != len(environments) {
		t.Fatalf("saved enrollment should obtain a fresh session without reusing its QR: %v", err)
	}
	if _, err := session.Environments(ctx); err == nil {
		t.Fatal("issuing a new scoped session left the previous one active")
	}
	if err := unlocked.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := network.Unlock(ctx, server.URL, data); err == nil {
		t.Fatal("unlock accepted a pairing QR in place of the enrollment")
	}
}
