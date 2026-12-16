package application

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure/osauth"
	"golang.org/x/term"
)

type workflowOSAuthenticator interface {
	AuthenticateWorkflowApproval(context.Context) error
}

func workflowApprovalAuthenticator(mode string) (workflowapi.ApprovalAuthenticator, error) {
	switch mode {
	case "operator":
		return nil, nil
	case "os":
		platform, err := osauth.New()
		if err != nil {
			return nil, err
		}
		authenticator, ok := platform.(workflowOSAuthenticator)
		if !ok {
			return nil, errors.New("dedicated workflow OS authentication is unavailable on this platform")
		}
		return func(ctx context.Context, digest string) error {
			terminal, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer terminal.Close()
			if !term.IsTerminal(int(terminal.Fd())) {
				return errors.New("workflow approval requires a local terminal")
			}

			if _, err := fmt.Fprintf(terminal, "\nApprove one workflow revision. Compare this digest with the reviewed revision before authenticating.\n%s\n", digest); err != nil {
				return err
			}
			return authenticator.AuthenticateWorkflowApproval(ctx)
		}, nil
	case "security-key":
		directory, err := workflowApprovalDirectory()
		if err != nil {
			return nil, err
		}
		return remotecmd.WorkflowKeyAuthenticator(directory)
	default:
		return nil, errors.New("--approval-auth must be operator, os, or security-key")
	}
}

func workflowApprovalDirectory() (string, error) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return "", errors.New("workflow security keys require Linux or macOS")
	}

	platform, err := osauth.New()
	if err != nil {
		return "", err
	}
	root, err := platform.SecurityDirectory()
	if err != nil {
		return "", err
	}

	return filepath.Join(root, "workflow-approval"), nil
}

func registerWorkflowApprovalKey(ctx context.Context, args []string) error {
	if len(args) != 2 || args[0] != "--attestation-roots" {
		return errors.New("usage: dockpipe workflow register-approval-key --attestation-roots <manufacturer.pem>")
	}

	directory, err := workflowApprovalDirectory()
	if err != nil {
		return err
	}

	return remotecmd.RegisterWorkflowKey(ctx, directory, args[1])
}
