package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"errors"
	"time"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/remoteidentity"
)

type previewApproval struct {
	clientKey string
	broker    string
	host      string
	platform  string
	policy    string
	execute   func(context.Context, approvalProof) error
	session   string
	request   contract.MobileApprovalRequest
	pending   *contract.PendingMobileApproval
	publicKey []byte
}

type approvalProof struct {
	Request   contract.MobileApprovalRequest `json:"request"`
	PublicKey []byte                         `json:"public_key"`
	Signature []byte                         `json:"signature"`
}

func newPreviewApproval(invitation network.Invitation, platform, policy string,
	execute func(context.Context, approvalProof) error,
) (*previewApproval, error) {
	host, err := remote.Secret()
	if err != nil {
		return nil, err
	}

	return &previewApproval{
		clientKey: invitation.Identity.PublicKey,
		broker:    remoteidentity.Fingerprint(invitation.BrokerKey),
		host:      host,
		platform:  platform,
		policy:    policy,
		execute:   execute,
	}, nil
}

func (approval *previewApproval) handle(ctx context.Context, session, clientKey, path string, raw []byte) (any, error) {
	if clientKey != approval.clientKey {
		return nil, errors.New("mobile approval is restricted to the invited client")
	}
	if path == contract.MobileApprovalBeginPath {
		var start network.HostApprovalStart
		if err := remote.Decode(raw, &start); err != nil {
			return nil, err
		}
		fingerprint, err := contract.MobileApprovalDeviceFingerprint(parseApprovalKey(start.PublicKey))
		if err != nil {
			return nil, err
		}
		nonce, err := remote.Secret()
		if err != nil {
			return nil, err
		}
		now := time.Now()
		request := contract.MobileApprovalRequest{
			BrokerFingerprint: approval.broker, HostFingerprint: approval.host, HostPlatform: approval.platform,
			DeviceFingerprint: fingerprint, Operation: network.HostTestOperation,
			OperationDigest: network.HostTestOperationDigest(), PolicyRevision: remote.Hash(approval.policy),
			Nonce: nonce, IssuedAt: now, ExpiresAt: now.Add(time.Minute),
		}
		pending, err := contract.NewPendingMobileApproval(request)
		if err != nil {
			return nil, err
		}
		approval.session, approval.request, approval.pending, approval.publicKey = session, request, pending, start.PublicKey
		return request, nil
	}

	var decision network.HostApprovalDecision
	if err := remote.Decode(raw, &decision); err != nil {
		return nil, err
	}
	if approval.pending == nil || approval.session != session || approval.request.Nonce != decision.Nonce {
		return nil, errors.New("the approval does not match the current session and request")
	}
	approved, err := approval.pending.Consume(time.Now(), true, parseApprovalKey(approval.publicKey), decision.Signature)
	if err != nil || !approved {
		return nil, errors.New("the phone signature was rejected")
	}
	approval.pending = nil

	proof := approvalProof{Request: approval.request, PublicKey: approval.publicKey, Signature: decision.Signature}
	if err := approval.execute(ctx, proof); err != nil {
		return nil, err
	}

	return map[string]bool{"authorized": true}, nil
}

func parseApprovalKey(encoded []byte) *ecdsa.PublicKey {
	if len(encoded) != 65 {
		return nil
	}
	curve := elliptic.P256()
	x, y := elliptic.Unmarshal(curve, encoded)
	return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}
}
