package infrastructure

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"dockpipe/src/lib/domain/telemetry"
	"dockpipe/src/lib/model/managedenvironment"
)

// Never request command lines, environment variables or arbitrary labels.
const composeInventoryFormat = `{"id":{{json .ID}},"state":{{json .State}},"status":{{json .Status}},"service":{{json (.Label "com.docker.compose.service")}},"project":{{json (.Label "com.docker.compose.project")}},"files":{{json (.Label "com.docker.compose.project.config_files")}},"oneoff":{{json (.Label "com.docker.compose.oneoff")}},"owner":{{json (.Label "com.dockpipe.environment.instance")}}}`

type composeRow struct {
	managedenvironment.ComposeService
	Status  string
	Project string
	Files   string
	OneOff  string
	Owner   string
}

func ObserveComposeProject(ctx context.Context, project managedenvironment.ComposeProject) ([]managedenvironment.ComposeService, error) {
	if project.Worker != nil {
		return nil, errors.New("paired observation unavailable")
	}
	if err := project.Validate(); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	docker, err := localDockerEnvironment(ctx, os.Environ())
	if err != nil {
		return nil, errors.New("local Docker unavailable")
	}

	return docker.composeInventory(ctx, project)
}

func (docker environmentDocker) composeInventory(ctx context.Context, project managedenvironment.ComposeProject) ([]managedenvironment.ComposeService, error) {
	output, err := docker.run(ctx, "container", "ls", "--all", "--no-trunc",
		"--filter", "label=com.docker.compose.project="+project.Project, "--format", composeInventoryFormat)
	if err != nil {
		return nil, errors.New("compose inventory unavailable")
	}

	return composeServices(project, output)
}

func composeServices(project managedenvironment.ComposeProject, output []byte) ([]managedenvironment.ComposeService, error) {
	rows, truncated, err := inventoryRows[composeRow](output)
	if err != nil || truncated {
		return nil, errors.New("incomplete compose inventory")
	}

	return validateComposeRows(project, rows)
}

const composeOneOffLabel = "com.docker.compose.oneoff"
const composeFilesDigest = "com.dockpipe.compose.files-sha256"

func composeFileIdentity(files string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(files)))
}

func PairedComposeServices(project managedenvironment.ComposeProject, snapshot telemetry.DockerSnapshot) ([]managedenvironment.ComposeService, error) {
	if !snapshot.Available || snapshot.Truncated || len(snapshot.Topology) != len(snapshot.Containers) {
		return nil, errors.New("incomplete worker topology")
	}

	containers := make(map[string]telemetry.DockerContainer)
	for _, container := range snapshot.Containers {
		containers[container.ID] = container
	}

	var rows []composeRow
	files := strings.Join(project.Files, ",")
	for _, item := range snapshot.Topology {
		container, exists := containers[item.ID]
		if !exists {
			return nil, errors.New("inconsistent worker inventory")
		}
		delete(containers, item.ID)
		if item.Labels["com.docker.compose.project"] != project.Project {
			continue
		}
		if item.Labels[composeOneOffLabel] == "true" {
			continue
		}
		if item.Labels[composeFilesDigest] != composeFileIdentity(files) {
			return nil, errors.New("unverified worker project")
		}

		service := managedenvironment.ComposeService{
			Service: item.Labels["com.docker.compose.service"],
			ID:      container.ID,
			State:   container.State,
		}
		rows = append(rows, composeRow{
			ComposeService: service,
			Status:         container.Status,
			Project:        project.Project,
			Files:          files,
			OneOff:         "false",
		})
	}
	return validateComposeRows(project, rows)
}

func validateComposeRows(project managedenvironment.ComposeProject, rows []composeRow) ([]managedenvironment.ComposeService, error) {
	files := strings.Join(project.Files, ",")
	var services []managedenvironment.ComposeService
	for _, row := range rows {
		if strings.EqualFold(row.OneOff, "true") {
			continue
		}
		if row.Project != project.Project || row.Files != files || row.Owner != "" ||
			!strings.EqualFold(row.OneOff, "false") || !isFullContainerID(row.ID) || !managedenvironment.ValidName(row.Service) {
			return nil, errors.New("ambiguous compose project")
		}

		switch row.State {
		case "created", "running", "paused", "restarting", "removing", "exited", "dead":
		default:
			return nil, errors.New("unknown compose service state")
		}

		switch {
		case strings.HasSuffix(row.Status, "(healthy)"):
			row.Health = "healthy"
		case strings.HasSuffix(row.Status, "(unhealthy)"):
			row.Health = "unhealthy"
		case strings.HasSuffix(row.Status, "(health: starting)"):
			row.Health = "starting"
		default:
			row.Health = ""
		}

		services = append(services, row.ComposeService)
	}
	return services, nil
}
