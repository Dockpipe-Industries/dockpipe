package network

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/infrastructure"
	"dockpipe/src/lib/infrastructure/remote"
	"dockpipe/src/lib/infrastructure/telemetry"
)

type MobileSystemSample struct {
	CapturedMS   int64                      `json:"captured_ms"`
	Resources    *telemetry.SystemResources `json:"resources,omitempty"`
	ProcessCount int                        `json:"process_count"`
	Truncated    bool                       `json:"truncated"`
}

func (session *Session) loadMonitoringView(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	if request.View == "containers" && request.Target.Generation != "" {
		var inventory telemetry.DockerSnapshot
		if err := session.readFeature(ctx, request.Target, "", "containers.snapshot", struct{}{}, &inventory); err != nil {
			return MobileView{}, err
		}

		return mobileContainerView(inventory)
	}

	snapshot, err := session.observeMachine(ctx, request)
	if err != nil {
		return MobileView{}, err
	}

	if request.View == "containers" {
		if snapshot.Docker == nil {
			return MobileView{}, errors.New("container monitoring is disabled or no longer granted for the selected machine")
		}

		return mobileContainerView(*snapshot.Docker)
	}

	if snapshot.Execution == nil {
		return MobileView{}, errors.New("system monitoring is disabled or no longer granted for the selected machine")
	}

	return mobileSystemView(*snapshot.Execution), nil
}

func (session *Session) observeMachine(ctx context.Context, request MobileViewRequest) (remote.MachineSnapshot, error) {
	target := request.Target
	if !contract.ValidID(target.Node) || !secret(target.Fingerprint) {
		return remote.MachineSnapshot{}, errors.New("select a paired machine for monitoring")
	}

	var snapshot remote.MachineSnapshot
	input := remote.MonitoringRequest{Node: target.Node, Fingerprint: target.Fingerprint}
	if err := session.client.Call(ctx, "/v1/observe", input, &snapshot); err != nil {
		if ctx.Err() != nil {
			return remote.MachineSnapshot{}, ctx.Err()
		}

		return remote.MachineSnapshot{}, fmt.Errorf("could not load monitoring for the selected machine: %w", err)
	}
	if err := validateMobileObservation(snapshot, target.Node); err != nil {
		return remote.MachineSnapshot{}, err
	}

	return snapshot, nil
}

func mobileSystemView(snapshot telemetry.Snapshot) MobileView {
	view := MobileView{Rows: []MobileViewRow{
		{Title: "Processes in sample", Detail: fmt.Sprint(len(snapshot.Processes))},
	}, System: &MobileSystemSample{
		CapturedMS: snapshot.CapturedAt.UnixMilli(), Resources: snapshot.System,
		ProcessCount: len(snapshot.Processes), Truncated: snapshot.Truncated,
	}}
	notices := append([]string(nil), snapshot.Notices...)
	if snapshot.Truncated {
		notices = append(notices, "The process sample is incomplete.")
	}
	if system := snapshot.System; system != nil {
		if system.LogicalCPUs > 0 {
			view.Rows = append(view.Rows, MobileViewRow{Title: "Logical CPUs", Detail: fmt.Sprint(system.LogicalCPUs)})
		}
		if system.Load1 != nil {
			view.Rows = append(view.Rows, MobileViewRow{Title: "Load average (1 minute)", Detail: fmt.Sprintf("%.2f", *system.Load1)})
		}
		if system.UptimeSeconds != nil {
			view.Rows = append(view.Rows, MobileViewRow{Title: "Uptime", Detail: fmt.Sprintf("%.1f hours", *system.UptimeSeconds/3600)})
		}
		for _, resource := range []struct {
			title     string
			available *uint64
			total     *uint64
		}{
			{title: "Memory", available: system.MemoryAvailable, total: system.MemoryTotal},
			{title: "Disk", available: system.DiskAvailable, total: system.DiskTotal},
			{title: "Swap", available: system.SwapFree, total: system.SwapTotal},
		} {
			if resource.available != nil && resource.total != nil {
				detail := fmt.Sprintf("%s available of %s", mobileMetricBytes(*resource.available), mobileMetricBytes(*resource.total))
				view.Rows = append(view.Rows, MobileViewRow{Title: resource.title, Detail: detail})
			}
		}
		if system.NetworkReceived != nil {
			view.Rows = append(view.Rows, MobileViewRow{Title: "Network received", Detail: mobileMetricBytes(*system.NetworkReceived)})
		}
		if system.NetworkSent != nil {
			view.Rows = append(view.Rows, MobileViewRow{Title: "Network sent", Detail: mobileMetricBytes(*system.NetworkSent)})
		}
		notices = append(notices, system.Notices...)
	}
	view.Text = strings.Join(notices, "\n")
	return view
}

func mobileMetricBytes(bytes uint64) string {
	const gibibyte = 1 << 30
	const mebibyte = 1 << 20
	const kibibyte = 1 << 10
	if bytes >= gibibyte {
		return fmt.Sprintf("%.1f GiB", float64(bytes)/gibibyte)
	}
	if bytes >= mebibyte {
		return fmt.Sprintf("%.1f MiB", float64(bytes)/mebibyte)
	}
	if bytes >= kibibyte {
		return fmt.Sprintf("%.1f KiB", float64(bytes)/kibibyte)
	}
	return fmt.Sprintf("%d B", bytes)
}

func mobileContainerView(inventory telemetry.DockerSnapshot) (MobileView, error) {
	if len(inventory.Containers) > telemetry.MaxDockerObjects || len(inventory.Networks) > telemetry.MaxDockerObjects ||
		len(inventory.Volumes) > telemetry.MaxDockerObjects || len(inventory.Topology) > telemetry.MaxDockerObjects {
		return MobileView{}, errors.New("the machine returned too many Docker objects")
	}
	if !inventory.Available {
		if len(inventory.Notices) > 0 {
			return MobileView{}, fmt.Errorf("the Docker inventory is unavailable. %s", strings.Join(inventory.Notices, " "))
		}

		return MobileView{}, errors.New("the Docker inventory is unavailable on the selected machine")
	}

	view := MobileView{Rows: make([]MobileViewRow, 0, len(inventory.Containers)), Docker: &inventory}
	for _, container := range inventory.Containers {
		title := container.Names
		if title == "" {
			title = container.ID
		}
		status := container.Status
		if status == "" {
			status = container.State
		}
		detail := strings.Trim(strings.Join([]string{status, container.Image}, "\n"), "\n")
		view.Rows = append(view.Rows, MobileViewRow{Title: title, Detail: detail})
	}
	notices := append([]string(nil), inventory.Notices...)
	if inventory.Truncated {
		notices = append(notices, "The Docker inventory is incomplete.")
	}
	view.Text = strings.Join(notices, "\n")
	return view, nil
}

func (session *Session) loadContainerDetail(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	input := infrastructure.ContainerReadRequest{Action: request.Action, Kind: request.Kind, Object: request.Path}
	if err := infrastructure.ValidateContainerReadRequest(input); err != nil {
		return MobileView{}, err
	}

	payload := struct {
		Kind   string `json:"kind"`
		Object string `json:"object"`
	}{input.Kind, input.Object}
	var detail infrastructure.ContainerReadResult
	if err := session.readFeature(ctx, request.Target, "", "containers."+input.Action, payload, &detail); err != nil {
		return MobileView{}, err
	}
	if detail.Schema != "dockpipe.containers/v1" || detail.Action != input.Action || detail.Kind != input.Kind || detail.Object != input.Object {
		return MobileView{}, errors.New("the machine returned details for a different Docker object")
	}
	if input.Action == "logs" {
		return MobileView{Text: detail.Logs}, nil
	}

	var inspected []json.RawMessage
	if json.Unmarshal(detail.Inspect, &inspected) != nil || len(inspected) != 1 {
		return MobileView{}, errors.New("the machine returned an invalid Docker inspection")
	}
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, inspected[0], "", "  "); err != nil {
		return MobileView{}, err
	}

	return MobileView{Text: formatted.String()}, nil
}

func (session *Session) controlContainer(ctx context.Context, request MobileViewRequest) (MobileView, error) {
	switch request.Action {
	case "start", "stop", "restart":
	default:
		return MobileView{}, errors.New("unsupported container action")
	}
	if request.Kind != "container" || !secret(request.Path) {
		return MobileView{}, errors.New("select an exact container before running this action")
	}

	var result infrastructure.ContainerControlResult
	payload := struct {
		Container string `json:"container"`
	}{request.Path}
	if err := session.executeFeature(ctx, request.Target, "", "containers."+request.Action, payload, &result); err != nil {
		return MobileView{}, err
	}
	if result.Schema != "dockpipe.containers/v1" || result.Action != request.Action || result.Container != request.Path {
		return MobileView{}, errors.New("the container operation could not be confirmed; refresh before retrying")
	}

	return MobileView{}, nil
}

func validateMobileObservation(snapshot remote.MachineSnapshot, node string) error {
	if snapshot.Schema != remote.MonitoringSchema || snapshot.Node != node {
		return errors.New("the network returned an invalid monitoring snapshot")
	}
	switch snapshot.State {
	case "live":
		return nil
	case "disabled":
		return errors.New("monitoring is disabled on the selected machine")
	case "stale":
		return errors.New("the selected machine’s monitoring snapshot is stale")
	case "unavailable":
		return errors.New("the selected machine has no current monitoring snapshot")
	default:
		return errors.New("the network returned an unknown monitoring state")
	}
}
