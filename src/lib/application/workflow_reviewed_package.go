package application

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"dockpipe/src/lib/domain"
	"dockpipe/src/lib/infrastructure"
)

func cmdWorkflowRunReviewedPackage(args, baseEnviron []string) error {
	flags := flag.NewFlagSet("workflow run-package-reviewed", flag.ContinueOnError)
	archive := flags.String("archive", "", "absolute installed user workflow archive")
	entry := flags.String("entry", "", "workflow config.yml member")
	workdir := flags.String("workdir", "", "absolute serving workspace")
	expected := flags.String("expected-sha256", "", "reviewed archive digest")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if !filepath.IsAbs(*archive) || !filepath.IsAbs(*workdir) || !validReviewedWorkspaceWorkflowDigest(*expected) ||
		!infrastructure.ValidReviewedPackageWorkflowEntry(*entry) || flags.NArg() != 0 {
		return errors.New("workflow run-package-reviewed requires an installed archive, entry, absolute workspace and exact archive digest")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := infrastructure.WithReviewedUserPackageWorkflow(ctx, *archive, *entry, *expected,
		func(_, config, _ string, workflow *domain.Workflow) error {
			services := snapshotRunExecutionServices()
			load := services.loadWorkflow
			services.loadWorkflow = func(path string) (*domain.Workflow, error) {
				if path == config {
					return workflow, nil
				}
				return load(path)
			}
			services.admission.Context = ctx
			arguments := []string{"--workflow-file", config, "--workdir", *workdir}
			return executeWorkflowRun(arguments, baseEnviron, services)
		})

	var exit *runProcessExit
	if errors.As(err, &exit) {
		osExitAppFn(exit.code)
		return nil
	}
	return err
}
