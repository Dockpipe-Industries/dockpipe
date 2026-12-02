package application

import (
	"context"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/telemetry"
)

func registerMCPObservability(registry workflowapi.Capabilities, workspace, name string) error {
	switch name {
	case "system":
		return workflowapi.Register(registry, "dockpipe.system.snapshot", "Inspect this host's processes and resource usage.",
			func(ctx context.Context, _ mcpNoArguments) (telemetry.Snapshot, error) {
				return infrastructure.ReadExecutionSnapshot(ctx, workspace, true, true)
			})
	case "containers.read":
		if err := workflowapi.Register(registry, "dockpipe.containers.list", "Inspect local Docker inventory.",
			func(ctx context.Context, _ mcpNoArguments) (telemetry.DockerSnapshot, error) {
				return infrastructure.CollectLocalContainerInventory(ctx)
			}); err != nil {
			return err
		}

		return workflowapi.Register(registry, "dockpipe.containers.read", "Inspect an exact Docker resource or retrieve its bounded logs.", infrastructure.ReadContainer)
	default:
		return workflowapi.Register(registry, "dockpipe.containers.control", "Apply a supported control to an exact local container.", infrastructure.ControlContainer)
	}
}
