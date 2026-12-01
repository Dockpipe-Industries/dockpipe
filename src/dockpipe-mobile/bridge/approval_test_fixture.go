package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"sync"
	"time"
	"unsafe"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
)

var approvalFixture struct {
	sync.Mutex
	pending     *contract.PendingMobileApproval
	key         *ecdsa.PublicKey
	hostSession *network.Session
	hostNonce   string
}

func fixtureFingerprint(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

//export DockpipeMobileApprovalTestChallenge
func DockpipeMobileApprovalTestChallenge(publicKey *C.char, size C.int, host C.int, expectedSession C.ulonglong) *C.char {
	if previewPairingMode != "enabled" {
		return nil
	}

	approvalFixture.Lock()
	defer approvalFixture.Unlock()

	approvalFixture.pending = nil
	approvalFixture.key = nil
	approvalFixture.hostSession = nil
	approvalFixture.hostNonce = ""
	if publicKey == nil || size != 65 {
		return nil
	}
	publicBytes := C.GoBytes(unsafe.Pointer(publicKey), size)
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), publicBytes)
	if err != nil {
		return nil
	}

	device, err := contract.MobileApprovalDeviceFingerprint(key)
	if err != nil {
		return nil
	}
	if host != 0 {
		connection.Lock()
		defer connection.Unlock()
		session := connection.session
		if session == nil || !session.CanTestHostApproval() || connection.generation != uint64(expectedSession) {
			return nil
		}

		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		request, err := session.BeginHostApproval(ctx, publicBytes)
		if err != nil || request.DeviceFingerprint != device {
			return nil
		}
		challenge, err := request.SigningBytes(true)
		if err != nil {
			return nil
		}

		approvalFixture.hostSession = session
		approvalFixture.hostNonce = request.Nonce
		return C.CString(base64.StdEncoding.EncodeToString(challenge))
	}

	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil
	}
	now := time.Now()
	request := contract.MobileApprovalRequest{
		BrokerFingerprint: fixtureFingerprint("dockpipe-approval-fixture-broker"),
		HostFingerprint:   fixtureFingerprint("dockpipe-approval-fixture-host"),
		HostPlatform:      "darwin",
		DeviceFingerprint: device,
		Operation:         "verify-test-approval",
		OperationDigest:   fixtureFingerprint("dockpipe-approval-fixture-verify-test-approval"),
		PolicyRevision:    fixtureFingerprint("dockpipe-approval-fixture-v1"),
		Nonce:             hex.EncodeToString(nonce[:]),
		IssuedAt:          now,
		ExpiresAt:         now.Add(time.Minute),
	}
	pending, err := contract.NewPendingMobileApproval(request)
	if err != nil {
		return nil
	}
	challenge, err := request.SigningBytes(true)
	if err != nil {
		return nil
	}

	approvalFixture.pending = pending
	approvalFixture.key = key
	return C.CString(base64.StdEncoding.EncodeToString(challenge))
}

//export DockpipeMobileApprovalTestVerify
func DockpipeMobileApprovalTestVerify(signature *C.char, size C.int) C.int {
	if previewPairingMode != "enabled" {
		return 0
	}

	approvalFixture.Lock()
	defer approvalFixture.Unlock()

	pending, key := approvalFixture.pending, approvalFixture.key
	session, nonce := approvalFixture.hostSession, approvalFixture.hostNonce
	approvalFixture.pending = nil
	approvalFixture.key = nil
	approvalFixture.hostSession = nil
	approvalFixture.hostNonce = ""
	if signature == nil || size <= 0 || size > 72 {
		return 0
	}
	signed := C.GoBytes(unsafe.Pointer(signature), size)
	if session != nil {
		connection.Lock()
		defer connection.Unlock()
		if connection.session != session {
			return 0
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if session.CompleteHostApproval(ctx, network.HostApprovalDecision{Nonce: nonce, Signature: signed}) {
			return 1
		}
		return 0
	}
	if pending == nil {
		return 0
	}

	approved, err := pending.Consume(time.Now(), true, key, signed)
	if err != nil || !approved {
		return 0
	}

	return 1
}
