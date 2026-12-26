package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"dockpipe/src/lib/application/internal/remotecmd"
	"dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/model/managedenvironment"
)

func composeInventory(ctx context.Context, project managedenvironment.ComposeProject) ([]managedenvironment.ComposeService, remote.FeatureTarget, error) {
	if err := ctx.Err(); err != nil {
		return nil, remote.FeatureTarget{}, err
	}
	if project.Worker == nil {
		services, err := infrastructure.ObserveComposeProject(ctx, project)
		return services, remote.FeatureTarget{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	snapshot, target, err := remotecmd.ComposeSnapshot(ctx, *project.Worker)
	if err != nil {
		return nil, target, err
	}
	services, err := infrastructure.PairedComposeServices(project, snapshot)
	return services, target, err
}

func controlComposeService(project *managedenvironment.ComposeProject, action, id string) error {
	if project == nil || id == "" {
		return errors.New("select a Compose definition and a full container ID")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	services, target, err := composeInventory(ctx, *project)
	if err != nil {
		return errors.New("cannot verify current Compose membership")
	}
	for _, service := range services {
		if service.ID != id {
			continue
		}
		if project.Worker != nil {
			return remotecmd.ControlComposeContainer(ctx, target, action, id)
		}

		_, err := infrastructure.ControlContainer(ctx, infrastructure.ContainerControlRequest{Action: action, Container: id})
		return err
	}
	return errors.New("container identity changed or does not belong to this project")
}

func reconcileCompose(definition managedenvironment.Definition, service, expectedID, approval, profile, jobID string) error {
	project := definition.Compose
	if project == nil || !managedenvironment.ValidName(service) {
		return errors.New("select a Compose environment and existing service")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	services, target, err := composeInventory(ctx, *project)
	if err != nil {
		return errors.New("cannot verify Compose project")
	}
	id, err := infrastructure.ComposeServiceID(services, service)
	if err != nil {
		return err
	}

	if expectedID != "" && id != expectedID {
		return errors.New("selected Compose container has changed; refresh before review")
	}

	if project.Worker != nil {
		if !remote.ValidID(profile) || !remote.ValidID(jobID) || len(approval) != 64 || strings.Trim(approval, "0123456789abcdef") != "" {
			return errors.New("paired reconciliation requires a reviewed worker digest, installed profile and job ID")
		}

		arguments := []string{"environment", "reconcile", "--name", definition.Name, "--service", service, "--approve", approval}
		if err := remotecmd.SubmitComposeProfile(ctx, target, profile, jobID, arguments); err != nil {
			return err
		}
		fmt.Printf("Submitted %s; check remote result before refreshing\n", jobID)
		return nil
	}
	if profile != "" || jobID != "" {
		return errors.New("profile and job ID require a paired project")
	}

	if project.Secrets != nil && !opInjectWanted(nil) {
		return errors.New("vault injection is disabled")
	}

	digest, values, err := remotecmd.ComposeReview(ctx, definition, service, approval)
	if err != nil {
		return err
	}
	defer clear(values)
	if approval == "" {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{
			"project": project.Project, "files": project.Files, "service": service,
			"current_id": id, "secrets": project.Secrets, "approve": digest,
		})
	}

	current, _, err := remotecmd.ComposeReview(ctx, definition, service, "")
	if err != nil || current != digest {
		return errors.New("the Compose source files changed during review")
	}
	return infrastructure.ReconcileCompose(ctx, *project, service, id, values)
}
