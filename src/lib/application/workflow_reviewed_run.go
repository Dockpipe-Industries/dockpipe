package application

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"

	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
)

func validReviewedWorkspaceWorkflowDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && value == strings.ToLower(value)
}

func cmdWorkflowRunReviewed(args, baseEnviron []string) error {
	flags := flag.NewFlagSet("workflow run-reviewed", flag.ContinueOnError)
	path := flags.String("path", "", "workflow YAML path relative to the workspace")
	workdir := flags.String("workdir", "", "absolute serving workspace")
	expected := flags.String("expected-sha256", "", "reviewed workflow source and import digest")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if !filepath.IsAbs(*workdir) || !validReviewedWorkspaceWorkflowDigest(*expected) || flags.NArg() != 0 {
		return errors.New("workflow run-reviewed requires an absolute workspace and exact source digest")
	}

	workflow, digest, err := infrastructure.ValidateWorkspaceWorkflow(*workdir, *path)
	if err != nil {
		return fmt.Errorf("recheck reviewed workflow: %w", err)
	}
	if digest != *expected {
		return errors.New("saved workflow or its imports changed after approval")
	}

	locator := filepath.Join(*workdir, filepath.FromSlash(*path))
	execution := snapshotRunExecutionServices()
	execution.loadWorkflow = func(selected string) (*domain.Workflow, error) {
		if selected != locator {
			return nil, errors.New("the selected workflow differs from the reviewed source")
		}
		return workflow, nil
	}
	return runWithExecutionServices([]string{"--workflow-file", locator, "--workdir", *workdir}, baseEnviron, execution)
}
