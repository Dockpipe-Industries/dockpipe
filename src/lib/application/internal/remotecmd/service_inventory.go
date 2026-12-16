package remotecmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	contract "dockpipe/src/lib/domain/remote"
	remoteio "dockpipe/src/lib/infrastructure/remote"
)

// Registration state describes the installed definition. Status is a separate
// observation from the service manager, never a claim of broker connectivity.
type serviceRegistration struct {
	Name           string `json:"name"`
	Role           string `json:"role"`
	Manager        string `json:"manager"`
	StateDirectory string `json:"state_directory"`
	Endpoint       string `json:"endpoint,omitempty"`
	State          string `json:"state"`
	Status         string `json:"status"`
	Detail         string `json:"detail,omitempty"`
	CanEnable      bool   `json:"can_enable"`
	CanRemove      bool   `json:"can_remove"`
}

type serviceInventory struct {
	remoteInfo
	Services []serviceRegistration `json:"services"`
	Warnings []string              `json:"service_warnings,omitempty"`
}

func inventoryServices(ctx context.Context, info remoteInfo) (serviceInventory, error) {
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var services []serviceRegistration
	var warnings []string
	switch runtime.GOOS {
	case "darwin":
		services, warnings = discoverLaunchAgents(probe)
	case "linux":
		services, warnings = discoverLinuxServices(probe)
	case "windows":
		services, warnings = discoverWindowsServices(probe)
	default:
		return serviceInventory{}, errors.New("service discovery is unavailable on this platform")
	}

	if err := ctx.Err(); err != nil {
		return serviceInventory{}, err
	}
	if probe.Err() != nil {
		warnings = append(warnings, "Service discovery timed out. Some registrations could not be checked.")
	}
	if services == nil {
		services = []serviceRegistration{}
	}
	sort.SliceStable(services, func(i, j int) bool {
		return services[i].Name < services[j].Name
	})
	for index := range services {
		item := &services[index]
		if item.Endpoint == "" {
			item.Endpoint = registrationEndpoint(item.Role, item.StateDirectory)
		}
		if item.StateDirectory != info.StateDirectory {
			continue
		}
		var local *serviceInfo
		if item.Role == "worker" && info.Worker != nil {
			local = info.Worker.Service
		} else if item.Role == "broker" && info.Broker != nil {
			local = info.Broker.Service
		}
		if local != nil && local.Manager == item.Manager {
			local.Status = item.Status
		}
	}
	return serviceInventory{remoteInfo: info, Services: services, Warnings: warnings}, nil
}

// Unreadable or retired state must not hide an orphaned registration.
func registrationEndpoint(role, root string) string {
	if !filepath.IsAbs(root) {
		return ""
	}
	var endpoint string
	switch role {
	case "worker":
		var worker contract.WorkerConfig
		if err := remoteio.ReadPrivate(filepath.Join(root, "worker.json"), &worker); err != nil {
			return ""
		}
		endpoint = worker.Endpoint
	case "broker":
		var operator OperatorConfig
		if err := remoteio.ReadPrivate(filepath.Join(root, "operator.json"), &operator); err != nil {
			return ""
		}
		endpoint = operator.Endpoint
	}
	if contract.Endpoint(endpoint) != nil {
		return ""
	}
	return endpoint
}

func selectedService(ctx context.Context, root, role, manager string, enable bool) (serviceDefinition, error) {
	if runtime.GOOS == "windows" && !enable && (manager == "" || manager == "task-scheduler") {
		return serviceDefinition{role: role, name: remoteServiceName(root, role), manager: "task-scheduler"}, nil
	}
	if runtime.GOOS == "linux" && manager != "" {
		return prepareLinuxRegistration(ctx, root, role, manager)
	}
	definition, err := prepareService(ctx, root, role)
	if err != nil {
		return serviceDefinition{}, err
	}
	expectedManager := definition.manager
	if runtime.GOOS == "darwin" {
		expectedManager = "launchd"
	}
	if manager != "" && manager != expectedManager {
		return serviceDefinition{}, fmt.Errorf("unexpected service manager %q for the selected registration", manager)
	}
	return definition, nil
}

func enableRegistration(ctx context.Context, root string, definition serviceDefinition) error {
	if definition.role == "broker" {
		if err := checkBrokerServiceAddress(ctx, root); err != nil {
			return err
		}
	}
	switch runtime.GOOS {
	case "windows":
		return enableWindowsServiceTask(ctx, definition)
	case "linux":
		return enableLinuxService(ctx, definition)
	case "darwin":
		return enableLaunchAgent(ctx, definition)
	}
	return errors.New("enabling a service is unavailable on this platform")
}

func registrationState(root string, definition serviceDefinition) string {
	state := inspectServiceDefinition(root, definition).State
	if state == "current" {
		if _, err := os.Lstat(filepath.Join(root, definition.role+"-service-update.json")); err == nil {
			return "update-required"
		} else if !os.IsNotExist(err) {
			return "unavailable"
		}
	}
	return state
}
