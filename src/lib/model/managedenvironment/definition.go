package managedenvironment

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"

	"dockpipe/src/lib/domain/remote"
)

const Schema = "dockpipe.environment/v1"
const MaxDefinitionBytes = 64 << 10
const BlueGreen = "blue-green"
const AccessPolicy = "access-policy"

var ErrKubernetesPodUnsupported = errors.New("environments backed by Kubernetes pods are unsupported")

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type Definition struct {
	Compose          *ComposeProject           `yaml:"compose,omitempty" json:"compose,omitempty"`
	Schema           string                    `yaml:"schema" json:"schema"`
	Name             string                    `yaml:"name" json:"name"`
	Kind             string                    `yaml:"kind" json:"kind"`
	Provision        *Workflow                 `yaml:"provision,omitempty" json:"provision,omitempty"`
	Storage          *Storage                  `yaml:"storage,omitempty" json:"storage,omitempty"`
	Container        *Container                `yaml:"container,omitempty" json:"container,omitempty"`
	VM               *VM                       `yaml:"vm,omitempty" json:"vm,omitempty"`
	Access           *[]remote.AccessRule      `yaml:"access,omitempty" json:"access,omitempty"`
	AccessGroups     []remote.AccessGroup      `yaml:"access_groups,omitempty" json:"access_groups,omitempty"`
	AccessGroupLinks []remote.AccessGroupLink  `yaml:"access_group_links,omitempty" json:"access_group_links,omitempty"`
	Members          []remote.ConnectionMember `yaml:"members,omitempty" json:"members,omitempty"`
}

type Workflow struct {
	Workflow string `yaml:"workflow" json:"workflow"`
	Package  string `yaml:"package,omitempty" json:"package,omitempty"`
}

type Storage struct {
	Profile string `yaml:"profile" json:"profile"`
}

func ValidName(name string) bool {
	return identifier.MatchString(name) && filepath.IsLocal(name+".yaml")
}

func (definition Definition) Validate() error {
	if definition.Schema != Schema {
		return fmt.Errorf("environment schema must be %q", Schema)
	}
	if !ValidName(definition.Name) {
		return fmt.Errorf("invalid environment name %q", definition.Name)
	}
	if definition.Kind != AccessPolicy && (definition.Access != nil || definition.AccessGroups != nil || definition.AccessGroupLinks != nil) {
		return errors.New("access rules and groups require an access-policy environment")
	}

	if definition.Kind == "compose" {
		if definition.Compose == nil || definition.Container != nil || definition.VM != nil || definition.Provision != nil || definition.Storage != nil || definition.Members != nil {
			return errors.New("compose requires only compose settings")
		}
		return definition.Compose.Validate()
	}
	if definition.Compose != nil {
		return errors.New("compose settings require a compose environment")
	}

	switch definition.Kind {
	case AccessPolicy:
		if definition.Access == nil || definition.Provision != nil || definition.Storage != nil || definition.Container != nil || definition.VM != nil || definition.Members != nil {
			return errors.New("access-policy definitions require an explicit access list and no provisioning settings")
		}
		return definition.BrokerAccessPolicy().Validate()
	case "vm", "container":
	case BlueGreen:
		if definition.Provision != nil || definition.Storage != nil || definition.Container != nil || definition.VM != nil {
			return errors.New("blue/green definitions only describe existing paired members")
		}

		return definition.ConnectionGroup().Validate()
	case "kubepod", "kube-pod", "kubernetes-pod":
		return ErrKubernetesPodUnsupported
	default:
		return fmt.Errorf("environment kind must be vm, container, compose, blue-green, or access-policy")
	}
	if definition.Members != nil {
		return errors.New("members require a blue/green environment")
	}
	if definition.Container != nil {
		if definition.Kind != "container" || definition.Provision != nil || definition.Storage != nil || definition.VM != nil {
			return errors.New("container settings require a container environment without a workflow or VM storage profile")
		}
		return definition.Container.Validate()
	}
	if definition.VM != nil {
		if definition.Kind != "vm" || definition.Provision != nil || definition.Storage != nil {
			return errors.New("VM settings require a VM environment without a provisioning workflow or storage profile")
		}
		return definition.VM.Validate()
	}

	if definition.Provision == nil {
		return errors.New("choose a provisioning workflow, container settings, or VM settings")
	}
	if !identifier.MatchString(definition.Provision.Workflow) {
		return fmt.Errorf("invalid environment provisioning workflow %q", definition.Provision.Workflow)
	}
	if definition.Provision.Package != "" && !identifier.MatchString(definition.Provision.Package) {
		return fmt.Errorf("invalid environment provisioning package %q", definition.Provision.Package)
	}
	if definition.Storage != nil {
		if definition.Kind != "vm" {
			return fmt.Errorf("image storage profiles require a VM environment")
		}
		if !ValidName(definition.Storage.Profile) {
			return fmt.Errorf("invalid environment storage profile name")
		}
	}
	return nil
}

func (definition Definition) ConnectionGroup() remote.ConnectionGroup {
	return remote.ConnectionGroup{Name: definition.Name, Members: definition.Members}
}

func (definition Definition) BrokerAccessPolicy() remote.AccessPolicy {
	return remote.AccessPolicy{Name: definition.Name, Rules: *definition.Access,
		Groups: definition.AccessGroups, GroupLinks: definition.AccessGroupLinks}
}
