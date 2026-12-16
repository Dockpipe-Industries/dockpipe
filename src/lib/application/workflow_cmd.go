package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"dockpipe/src/lib/application/internal/clonecmd"
	"dockpipe/src/lib/application/internal/workflowdocumentcmd"
	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
)

func cmdWorkflowValidate(path string) error {
	ids := map[string]string{}
	if trimmed := strings.TrimSpace(path); trimmed != "" {
		ids["requested_path"] = filepath.ToSlash(trimmed)
	}
	resolved, err := infrastructure.ResolveWorkflowYAMLPath(path)
	if err != nil {
		infrastructure.LogOperationResult(os.Stderr, infrastructure.OperationResult{
			Unit:       "workflow.validate",
			Status:     infrastructure.OperationStatusFail,
			DurationMs: 0,
			IDs:        ids,
			Error:      err.Error(),
		})
		return err
	}
	ids["path"] = filepath.ToSlash(resolved)
	return infrastructure.RunOperationWithOptions(os.Stderr, "workflow.validate", "", ids, infrastructure.OperationOptions{Spinner: false}, func() error {
		return infrastructure.ValidateResolvedWorkflowYAML(resolved)
	})
}

func cmdWorkflow(args []string, baseEnviron []string) error {
	if len(args) == 0 {
		return usageError(`usage: dockpipe workflow build-control <config.yml> --sdk <prefix> --sdk-sha256 <digest>
       dockpipe workflow validate [path]
       dockpipe workflow serve --workdir <absolute path> (--workflow-file <absolute path> | --allow-submitted-workflows) [--approval-auth operator|os|security-key]
       dockpipe workflow register-approval-key --attestation-roots <manufacturer.pem>
       dockpipe workflow run-reviewed --path <workspace-relative YAML> --workdir <absolute path> --expected-sha256 <digest>
       dockpipe workflow run-package-reviewed --archive <absolute file path> --entry <member> --workdir <absolute path> --expected-sha256 <digest>
       dockpipe workflow test [--workdir <path>] [--only <workflow>]
       dockpipe workflow list [--workdir <path>] [--format json|text]
       dockpipe workflow clone <workflow-id> [--workdir <path>] [--name <name>] [--format json|text]
       dockpipe workflow document < request.json

  Validates workflow YAML (parse + JSON Schema). Relative paths resolve from the current directory, then from the repo root (DOCKPIPE_REPO_ROOT / materialized bundle). Omit path when exactly one workflows/*/config.yml exists under the workflows root.`)
	}
	switch args[0] {
	case "build-control":
		return cmdWorkflowBuildControl(args[1:])
	case "clone":
		return cmdWorkflowClone(args[1:])
	case "clone-package-reviewed":
		return clonecmd.RunReviewed(args[1:])
	case "document":
		return workflowdocumentcmd.Run(args[1:])
	case "run-reviewed":
		return cmdWorkflowRunReviewed(args[1:], baseEnviron)
	case "run-package-reviewed":
		return cmdWorkflowRunReviewedPackage(args[1:], baseEnviron)
	case "serve", "register-approval-key":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		stopOnShutdown := context.AfterFunc(ctx, stop)
		defer stopOnShutdown()

		if args[0] == "register-approval-key" {
			return registerWorkflowApprovalKey(ctx, args[1:])
		}
		return serveWorkflowAPI(ctx, args[1:], os.Stdout)
	case "validate":
		path := ""
		if len(args) > 1 {
			path = args[1]
		}
		return cmdWorkflowValidate(path)
	case "list":
		format := "text"
		workdir := ""
		for i := 1; i < len(args); i++ {
			switch args[i] {
			case "--workdir":
				if i+1 >= len(args) {
					return fmt.Errorf("--workdir requires a path")
				}
				workdir = args[i+1]
				i++
			case "--format":
				if i+1 >= len(args) {
					return fmt.Errorf("--format requires json or text")
				}
				format = strings.ToLower(strings.TrimSpace(args[i+1]))
				i++
			case "--help", "-h":
				fmt.Print(`dockpipe workflow list [--workdir <path>] [--format json|text]

Print the workflow catalog resolved by Dockpipe for the given project/workdir.
`)
				return nil
			default:
				if strings.HasPrefix(args[i], "-") {
					return fmt.Errorf("unknown option %s", args[i])
				}
				return fmt.Errorf("unexpected argument %q", args[i])
			}
		}
		if workdir == "" {
			wd, err := os.Getwd()
			if err != nil {
				return err
			}
			workdir = wd
		}
		projectRoot, err := domain.FindProjectRootWithDockpipeConfig(workdir)
		if err != nil {
			return err
		}
		out, err := buildCatalogListOutput(projectRoot, workdir)
		if err != nil {
			return err
		}
		switch format {
		case "json":
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(out.Workflows)
		case "text":
			for _, wf := range out.Workflows {
				writeWorkflowCatalogText(os.Stdout, "", wf)
			}
			return nil
		default:
			return fmt.Errorf("unknown --format %q (use json or text)", format)
		}
	case "test":
		return cmdWorkflowTest(args[1:])
	case "test-delivered":
		return cmdWorkflowTestDelivered(args[1:])
	default:
		return fmt.Errorf("unknown workflow subcommand %q (try: build-control, validate, serve, run-reviewed, test, list, clone, or document)", args[0])
	}
}
