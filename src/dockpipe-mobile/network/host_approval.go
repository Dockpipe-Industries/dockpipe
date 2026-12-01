package network

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	contract "dockpipe/src/lib/domain/remote"
)

const HostTestOperation = "write-test-receipt"

func HostTestOperationDigest() string {
	digest := sha256.Sum256([]byte("dockpipe.mobile.test/v1/write-test-receipt"))
	return hex.EncodeToString(digest[:])
}

type HostApprovalStart struct {
	PublicKey []byte `json:"public_key"`
}

type HostApprovalDecision struct {
	Nonce     string `json:"nonce"`
	Signature []byte `json:"signature"`
}

func (session *Session) BeginHostApproval(ctx context.Context, publicKey []byte) (contract.MobileApprovalRequest, error) {
	var request contract.MobileApprovalRequest
	if err := session.client.Call(ctx, contract.MobileApprovalBeginPath, HostApprovalStart{PublicKey: publicKey}, &request); err != nil {
		return request, errors.New("this network could not start the native host approval test")
	}
	if !session.CanTestHostApproval() || request.HostPlatform != session.HostApprovalPlatform() || request.Operation != HostTestOperation || request.OperationDigest != HostTestOperationDigest() {
		return request, errors.New("the broker requested a different action")
	}

	return request, nil
}

func (session *Session) CompleteHostApproval(ctx context.Context, decision HostApprovalDecision) bool {
	var result struct {
		Authorized bool `json:"authorized"`
	}
	return session.client.Call(ctx, contract.MobileApprovalCompletePath, decision, &result) == nil && result.Authorized
}
