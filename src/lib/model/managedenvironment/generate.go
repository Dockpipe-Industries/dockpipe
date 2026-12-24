package managedenvironment

import (
	"errors"
	"fmt"
	"slices"
)

type GenerateRequest struct {
	Compose        *ComposeProject `json:"compose,omitempty"`
	Name           string          `json:"name"`
	Kind           string          `json:"kind"`
	Preset         string          `json:"preset,omitempty"`
	Provision      *Workflow       `json:"provision,omitempty"`
	StorageProfile string          `json:"storage_profile,omitempty"`
	Container      *Container      `json:"container,omitempty"`
	VM             *VMOptions      `json:"vm,omitempty"`
}

type VMOptions struct {
	OS           string `json:"os,omitempty"`
	CPUs         *uint  `json:"cpus,omitempty"`
	MemoryGiB    *uint  `json:"memory_gib,omitempty"`
	DiskGiB      *uint  `json:"disk_gib,omitempty"`
	InstallerISO string `json:"installer_iso,omitempty"`
	Resolver     string `json:"resolver,omitempty"`
}

// GenerateDefinition resolves presets and validates a VM or container draft.
func GenerateDefinition(input GenerateRequest) (Definition, error) {
	definition := Definition{
		Compose: input.Compose, Schema: Schema, Name: input.Name, Kind: input.Kind,
		Provision: input.Provision, Container: input.Container,
	}
	if input.StorageProfile != "" {
		definition.Storage = &Storage{Profile: input.StorageProfile}
	}

	if input.Kind == "vm" && (input.Preset != "" || input.VM != nil) {
		var settings VMOptions
		if input.VM != nil {
			settings = *input.VM
		}
		vm, err := generateVM(input.Preset, settings)
		if err != nil {
			return Definition{}, err
		}
		definition.VM = &vm
	} else if input.Preset != "" {
		var container Container
		if input.Container != nil {
			container = *input.Container
		}
		if container.Image != "" {
			return Definition{}, errors.New("choose either --image or --preset")
		}
		presets := ContainerPresets()
		index := slices.IndexFunc(presets, func(preset ContainerPreset) bool {
			return preset.Name == input.Preset
		})
		if index < 0 {
			return Definition{}, fmt.Errorf("unknown container preset %q; see dockpipe environment presets", input.Preset)
		}
		container.Image = presets[index].Image
		if container.Startup == "" {
			container.Startup = presets[index].Startup
		}
		definition.Container = &container
	}

	if input.Kind != "vm" && input.VM != nil {
		return Definition{}, errors.New("VM options require --kind vm")
	}
	if err := definition.Validate(); err != nil {
		return Definition{}, err
	}
	return definition, nil
}

func generateVM(presetName string, settings VMOptions) (VM, error) {
	if presetName != "" && settings.OS != "" {
		return VM{}, errors.New("choose either --os or --preset for a VM")
	}
	if presetName == "" {
		presetName = settings.OS
	}
	presets := VMPresets()
	index := slices.IndexFunc(presets, func(preset VM) bool {
		return preset.OS == presetName
	})
	if index < 0 {
		return VM{}, fmt.Errorf("unknown VM preset %q; see dockpipe environment presets --kind vm", presetName)
	}

	preset := presets[index]
	preset.Resolver = settings.Resolver
	preset.InstallerISO = settings.InstallerISO
	if settings.CPUs != nil {
		preset.CPUs = *settings.CPUs
	}
	if settings.MemoryGiB != nil {
		preset.MemoryGiB = *settings.MemoryGiB
	}
	if settings.DiskGiB != nil {
		preset.DiskGiB = *settings.DiskGiB
	}
	return preset, nil
}
