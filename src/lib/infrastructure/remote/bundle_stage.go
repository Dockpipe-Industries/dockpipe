package remote

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
)

func ValidateWorkerAuthority(config contract.WorkerConfig) error {
	if config.Delivery == nil && !config.Features || len(config.Profiles) > 0 {
		if err := ValidateProfiles(config.Profiles); err != nil {
			return err
		}
	}
	if config.Delivery != nil && (config.Delivery.TimeoutSeconds < 1 || config.Delivery.TimeoutSeconds > 86400) {
		return errors.New("delivery timeout must be between 1 and 86400 seconds")
	}
	if config.Delivery != nil && config.Delivery.CLIWorkdir != "" && !filepath.IsAbs(config.Delivery.CLIWorkdir) {
		return errors.New("CLI delivery requires an absolute operator-selected workdir")
	}
	return nil
}

func deliveryProfile(ctx context.Context, client *Client, root string, job contract.Job, permission *contract.DeliveryPermission) (contract.Profile, error) {
	bundle, err := fetchDeliveryBundle(ctx, client, job, permission)
	if err != nil {
		return contract.Profile{}, err
	}
	if len(bundle.CLIArguments) != 0 {
		return deliveredCLIProfile(job.Submission, bundle, *permission)
	}

	return StageBundle(ctx, root, job.Submission, bundle, permission.TimeoutSeconds)
}

func fetchDeliveryBundle(ctx context.Context,
	client *Client,
	job contract.Job,
	permission *contract.DeliveryPermission) (contract.Bundle, error) {
	if permission == nil {
		return contract.Bundle{}, errors.New("workflow delivery is disabled on this worker; pair with --allow-delivery to approve operator-supplied code")
	}

	var bundle contract.Bundle
	request := map[string]string{"id": job.ID, "session": job.Session}
	err := client.callWithRetry(ctx, "/v1/bundle", request, &bundle)
	return bundle, err
}

func deliveredCLIProfile(submission contract.Submission, bundle contract.Bundle, permission contract.DeliveryPermission) (contract.Profile, error) {
	digest, err := bundle.Digest()
	if err != nil || digest != submission.BundleHash || submission.Target.Validate() != nil || len(bundle.CLIArguments) == 0 {
		return contract.Profile{}, errors.New("CLI delivery integrity check failed")
	}
	if !filepath.IsAbs(permission.CLIWorkdir) || infrastructure.ValidateUnlinkedPath(permission.CLIWorkdir) != nil {
		return contract.Profile{}, errors.New("CLI delivery is disabled or its operator-selected workdir is unavailable")
	}
	info, err := os.Stat(permission.CLIWorkdir)
	if err != nil || !info.IsDir() {
		return contract.Profile{}, errors.New("CLI delivery is disabled or its operator-selected workdir is unavailable")
	}

	return contract.Profile{Workdir: permission.CLIWorkdir, TimeoutSeconds: permission.TimeoutSeconds,
		CLIArguments: slices.Clone(bundle.CLIArguments)}, nil
}

// StageBundle creates a fresh per-job source directory after integrity checks.
// No existing checkout or installed/global package store is modified. Failed
// staging is retained for inspection; the journal prevents automatic execution.
func StageBundle(ctx context.Context, root string, submission contract.Submission, bundle contract.Bundle, timeout int) (contract.Profile, error) {
	if err := submission.Validate(); err != nil {
		return contract.Profile{}, err
	}
	digest, err := bundle.Digest()
	if err != nil || digest != submission.BundleHash {
		return contract.Profile{}, errors.New("delivery integrity check failed")
	}
	if len(bundle.CLIArguments) != 0 {
		return contract.Profile{}, errors.New("CLI delivery requires the worker's separate CLI workdir")
	}
	if len(bundle.TerminalArgv) != 0 {
		return contract.Profile{}, errors.New("a terminal command requires separate worker authorization")
	}
	if err := validateBundlePackages(bundle); err != nil {
		return contract.Profile{}, err
	}
	parent := filepath.Join(root, "deliveries")
	if err := PrivateDirectory(parent); err != nil {
		return contract.Profile{}, err
	}
	directory, err := createDeliveryDirectory(parent, submission.ID, runtime.GOOS)
	if err != nil {
		return contract.Profile{}, fmt.Errorf("delivery staging must be new: %w", err)
	}
	stage, err := os.OpenRoot(directory)
	if err != nil {
		return contract.Profile{}, err
	}
	defer stage.Close()
	for _, file := range bundle.Files {
		if err := ctx.Err(); err != nil {
			return contract.Profile{}, err
		}
		if err := stage.MkdirAll(filepath.Dir(file.Path), 0o700); err != nil {
			return contract.Profile{}, err
		}
		mode := os.FileMode(0o600)
		if file.Executable {
			mode = 0o700
		}
		output, err := stage.OpenFile(file.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return contract.Profile{}, err
		}
		_, writeErr := output.Write(file.Data)
		closeErr := output.Close()
		if writeErr != nil {
			return contract.Profile{}, writeErr
		}
		if closeErr != nil {
			return contract.Profile{}, closeErr
		}
	}
	// A generated, minimal project configuration selects only the delivered
	// package store. Never copy the sender's project config or secret settings.
	config := map[string]any{"schema": 1, "compile": map[string]any{"workflows": []string{"store/workflows"}}, "packages": map[string]any{"sources": []map[string]string{{"kind": "store", "path": "store"}}}, "secrets": map[string]string{"vault": "none"}}
	data, err := json.Marshal(config)
	if err != nil {
		return contract.Profile{}, err
	}
	if err := stage.WriteFile("dockpipe.config.json", data, 0o600); err != nil {
		return contract.Profile{}, err
	}
	for _, file := range bundle.Files {
		if file.Path == bundle.WorkflowFile || strings.HasSuffix(file.Path, "/config.yml") && strings.HasPrefix(file.Path, "store/workflows/") {
			if err := infrastructure.ValidateWorkflowYAML(filepath.Join(directory, file.Path)); err != nil {
				return contract.Profile{}, fmt.Errorf("delivered workflow validation failed: %w", err)
			}
		}
	}
	if bundle.TestScript != "" {
		return contract.Profile{Workdir: directory, TimeoutSeconds: timeout, Artifacts: bundle.Artifacts,
			CLIArguments: []string{"workflow", "test-delivered", "--workdir", directory, "--path", bundle.WorkflowFile, "--script", bundle.TestScript},
		}, nil
	}
	return contract.Profile{
		Workdir: directory, WorkflowFile: filepath.Join(directory, bundle.WorkflowFile),
		TimeoutSeconds: timeout, Artifacts: bundle.Artifacts, StagedPackage: bundle.HasPackageWorkflowManifest(),
	}, nil
}

func createDeliveryDirectory(parent, jobID, operatingSystem string) (string, error) {
	directory := filepath.Join(parent, jobID)
	if operatingSystem == "windows" {
		// Preserve room for package expansion and native PowerShell path handling.
		// Retain 128 bits of identity. The leading dot cannot occur in a job ID.
		digest := sha256.Sum256([]byte(jobID))
		compactName := "." + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest[:16]))
		if len(compactName) < len(jobID) {
			// Older workers created the original ID directory. Never reuse its job.
			if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
				if err == nil {
					return "", fmt.Errorf("legacy delivery directory exists: %w", os.ErrExist)
				}
				return "", err
			}

			directory = filepath.Join(parent, compactName)
		}
	}

	if err := os.Mkdir(directory, 0o700); err != nil {
		return "", err
	}
	return directory, nil
}
