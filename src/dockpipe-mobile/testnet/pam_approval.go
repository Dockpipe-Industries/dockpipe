package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"dockpipe/src/dockpipe-mobile/network"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure/remote"
)

const pamService = "dockpipe-mobile-preview"

func configurePAMApproval(scratch, probe string, invitation network.Invitation) (*previewApproval, error) {
	if runtime.GOOS != "linux" || !filepath.IsAbs(probe) {
		return nil, errors.New("the PAM preview needs a native Linux probe executable")
	}
	info, err := os.Stat(probe)
	if err != nil {
		return nil, fmt.Errorf("inspect the PAM preview probe: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return nil, errors.New("the PAM preview probe must be an executable file")
	}

	binary, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if err := validatePAMScratchPath(scratch); err != nil {
		return nil, err
	}
	if strings.ContainsAny(binary, " \t\r\n#\\") {
		return nil, errors.New("PAM preview executable and scratch paths must avoid whitespace, # comments, and backslash continuation")
	}

	proof := filepath.Join(scratch, "pam-proof.json")
	directory := filepath.Join(scratch, "pam.d")
	if err := os.Mkdir(directory, 0700); err != nil {
		return nil, err
	}
	profile := fmt.Sprintf("auth requisite pam_exec.so quiet %s --verify-pam-proof %s\n", binary, proof)
	if err := os.WriteFile(filepath.Join(directory, pamService), []byte(profile), 0600); err != nil {
		return nil, err
	}
	return newPreviewApproval(invitation, "linux", "dockpipe-mobile-preview-pam/v1",
		func(ctx context.Context, proof approvalProof) error {
			proofPath := filepath.Join(scratch, "pam-proof.json")
			if err := remote.WritePrivate(proofPath, proof); err != nil {
				return err
			}
			defer os.Remove(proofPath)

			ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			if err := exec.CommandContext(ctx, probe, directory).Run(); err != nil {
				var rejected *exec.ExitError
				if !errors.As(err, &rejected) {
					log.Printf("PAM preview probe could not start: %v", err)
				}
				return errors.New("the Linux PAM service denied the test operation")
			}

			receipt := filepath.Join(scratch, "receipt-"+proof.Request.Nonce)
			return os.WriteFile(receipt, []byte(network.HostTestOperation+" authorized by "+pamService+"\n"), 0600)
		})
}

func validatePAMScratchPath(scratch string) error {
	if strings.ContainsAny(scratch, " \t\r\n#\\") {
		return errors.New("PAM preview executable and scratch paths must avoid whitespace, # comments, and backslash continuation")
	}
	return nil
}

func verifyPAMProof(path string) error {
	if os.Getenv("PAM_SERVICE") != pamService || os.Getenv("PAM_TYPE") != "auth" {
		return errors.New("dedicated native PAM authentication service required")
	}
	var proof approvalProof
	if err := remote.ReadPrivate(path, &proof); err != nil {
		return err
	}
	if proof.Request.HostPlatform != "linux" || proof.Request.Operation != network.HostTestOperation ||
		proof.Request.OperationDigest != network.HostTestOperationDigest() {
		return errors.New("the signed action does not match the PAM service")
	}
	pending, err := contract.NewPendingMobileApproval(proof.Request)
	if err != nil {
		return err
	}
	approved, err := pending.Consume(time.Now(), true, parseApprovalKey(proof.PublicKey), proof.Signature)
	if err != nil || !approved {
		return errors.New("the PAM service rejected the signed action")
	}

	return nil
}
