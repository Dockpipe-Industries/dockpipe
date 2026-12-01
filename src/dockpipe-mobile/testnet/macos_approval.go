package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"dockpipe/src/dockpipe-mobile/network"
	"dockpipe/src/lib/infrastructure/remote"
)

type macOSApprovalPolicy struct {
	BrokerKey []byte
	Spool     string
	OwnerUID  int
}

type macOSApprovalTicket struct {
	Payload   []byte
	PhoneKey  []byte
	Signature []byte
}

type macOSApprovalEnvelope struct {
	Ticket          []byte
	BrokerSignature []byte
}

func configureMacOSApproval(scratch, probe string, invitation network.Invitation) (*previewApproval, error) {
	if runtime.GOOS != "darwin" || os.Getuid() == 0 || !filepath.IsAbs(probe) {
		return nil, errors.New("the macOS preview needs an absolute native probe and an unprivileged broker user")
	}

	signer, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}

	spool, err := filepath.EvalSymlinks(scratch)
	if err != nil {
		return nil, err
	}

	brokerKey, err := signer.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}

	policy := macOSApprovalPolicy{
		BrokerKey: brokerKey,
		Spool:     spool,
		OwnerUID:  os.Getuid(),
	}
	if err := remote.WritePrivate(filepath.Join(spool, "macos-policy.json"), policy); err != nil {
		return nil, err
	}

	return newPreviewApproval(invitation, "darwin", "dockpipe-mobile-preview-macos/v1",
		func(ctx context.Context, proof approvalProof) error {
			payload, err := proof.Request.SigningBytes(true)
			if err != nil {
				return err
			}

			ticket, err := json.Marshal(macOSApprovalTicket{
				Payload: payload, PhoneKey: proof.PublicKey, Signature: proof.Signature,
			})
			if err != nil {
				return err
			}

			digest := sha256.Sum256(ticket)
			signed, err := ecdsa.SignASN1(rand.Reader, signer, digest[:])
			if err != nil {
				return err
			}

			envelope := filepath.Join(spool, "macos-envelope.json")
			if err := remote.WritePrivate(envelope, macOSApprovalEnvelope{Ticket: ticket, BrokerSignature: signed}); err != nil {
				return err
			}
			defer os.Remove(envelope)

			ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
			defer cancel()
			if output, err := exec.CommandContext(ctx, probe, spool).CombinedOutput(); err != nil {
				fmt.Fprintln(os.Stderr, "macOS Authorization Services test failed:", err, string(output))
				return errors.New("macOS Authorization Services denied the test operation")
			}

			return nil
		})
}
