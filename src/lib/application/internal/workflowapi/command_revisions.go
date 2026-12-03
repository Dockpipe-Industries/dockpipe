package workflowapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"dockpipe/src/lib/model/managedenvironment"
	api "dockpipe/src/lib/sdk/workflowapi"
)

const commandRevisionKind = "dockpipe-cli"
const environmentApplyRevisionKind = "dockpipe-environment-apply"

type ExecuteCommand func(context.Context, []string, string) api.Run

// EnableCommands grants the command revision capability during trusted
// listener composition. Exact operator approval is still required per run.
func (service *Service) EnableCommands(execute ExecuteCommand, help api.CommandHelp, worker api.WorkflowWorker) {
	service.UseCommandExecutor(execute, worker)
	service.commandTools = true
	service.commandHelp = help
}

// UseCommandExecutor enables approved command revisions created by typed
// application capabilities without publishing arbitrary command tools.
func (service *Service) UseCommandExecutor(execute ExecuteCommand, worker api.WorkflowWorker) {
	service.executeCommand = execute
	service.commandWorker = worker
}

func (service *Service) PrepareCommand(request api.CommandRequest) api.Validation {
	if service.executeCommand == nil {
		return api.Validation{Diagnostics: []string{"command revisions are disabled"}}
	}
	if err := validateCommandArguments(request.Arguments); err != nil {
		return api.Validation{Diagnostics: []string{err.Error()}}
	}

	request.Arguments = slices.Clone(request.Arguments)
	id := commandFingerprint(request.Arguments, service.commandWorker)
	return service.retainRevision(api.Revision{ID: id, Digest: id, Kind: commandRevisionKind, Command: &request, Worker: service.commandWorker})
}

// EnableEnvironmentApply exposes the dedicated start operation for reviewed environment revisions.
func (service *Service) EnableEnvironmentApply() {
	service.environmentApplyTools = true
}

func (service *Service) PrepareEnvironmentApply(arguments []string, source string, provisioning *api.WorkflowSourceReview) api.Validation {
	if service.executeCommand == nil {
		return api.Validation{Diagnostics: []string{"environment apply is disabled"}}
	}
	if err := validateCommandArguments(arguments); err != nil {
		return api.Validation{Diagnostics: []string{err.Error()}}
	}
	if !validEnvironmentReviewSource(source) {
		return api.Validation{Diagnostics: []string{"environment review exceeds its stored input limit"}}
	}
	revision := api.Revision{Kind: environmentApplyRevisionKind, YAML: source, Worker: service.commandWorker,
		Command: &api.CommandRequest{Arguments: slices.Clone(arguments)}, ProvisioningWorkflow: provisioning}
	revision.ID = environmentApplyFingerprint(revision)
	revision.Digest = revision.ID
	return service.retainRevision(revision)
}

func validEnvironmentReviewSource(source string) bool {
	if len(source) == 0 || len(source) > managedenvironment.MaxDefinitionBytes {
		return false
	}
	encoded, _ := json.Marshal(source)
	return len(encoded) <= 128<<10
}

func environmentApplyFingerprint(revision api.Revision) string {
	revision.ID, revision.Digest = "", ""
	data, _ := json.Marshal(revision)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func validateCommandArguments(arguments []string) error {
	if len(arguments) == 0 || len(arguments) > 64 || strings.TrimSpace(arguments[0]) == "" {
		return errors.New("supply between 1 and 64 Dockpipe arguments")
	}
	if arguments[0] == "__state" || len(arguments) > 1 && arguments[0] == "mcp" && arguments[1] == "serve" {
		return errors.New("internal commands and recursive listeners are unavailable")
	}
	if len(arguments) > 1 && arguments[0] == "mcp" && arguments[1] == "terminal-recovery" {
		return errors.New("embedded terminal recovery requires the local operator CLI")
	}

	size := 0
	for _, argument := range arguments {
		size += len(argument)
		if len(argument) > 2048 || size > MaxWorkflowBytes || strings.ContainsRune(argument, '\x00') {
			return errors.New("the command argument vector exceeds its bounds")
		}
	}
	return nil
}

func commandFingerprint(arguments []string, worker api.WorkflowWorker) string {
	data, _ := json.Marshal(arguments)
	if worker != (api.WorkflowWorker{}) {
		data, _ = json.Marshal(api.Revision{Command: &api.CommandRequest{Arguments: arguments}, Worker: worker})
	}
	sum := sha256.Sum256(append([]byte("dockpipe-cli/v1\x00"), data...))
	return hex.EncodeToString(sum[:])
}

func copyRevision(revision api.Revision) api.Revision {
	revision.Artifacts = slices.Clone(revision.Artifacts)
	if revision.Command != nil {
		copy := *revision.Command
		copy.Arguments = slices.Clone(copy.Arguments)
		revision.Command = &copy
	}
	if revision.WorkspaceDelivery != nil {
		copy := *revision.WorkspaceDelivery
		copy.Bundle.Artifacts = slices.Clone(copy.Bundle.Artifacts)
		copy.Bundle.Files = slices.Clone(copy.Bundle.Files)
		for index := range copy.Bundle.Files {
			copy.Bundle.Files[index].Data = slices.Clone(copy.Bundle.Files[index].Data)
		}
		revision.WorkspaceDelivery = &copy
	}
	if revision.PairedProfile != nil {
		copy := *revision.PairedProfile
		copy.Arguments = slices.Clone(copy.Arguments)
		revision.PairedProfile = &copy
	}
	if revision.ProvisioningWorkflow != nil {
		copy := *revision.ProvisioningWorkflow
		revision.ProvisioningWorkflow = &copy
	}
	return revision
}
