package workflowapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	api "dockpipe/src/lib/sdk/workflowapi"
)

const commandRevisionKind = "dockpipe-cli"

type ExecuteCommand func(context.Context, []string, string) api.Run

// EnableCommands grants the command revision capability during trusted
// listener composition. Exact operator approval is still required per run.
func (service *Service) EnableCommands(execute ExecuteCommand, help api.CommandHelp, worker api.WorkflowWorker) {
	service.executeCommand = execute
	service.commandHelp = help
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

func validateCommandArguments(arguments []string) error {
	if len(arguments) == 0 || len(arguments) > 64 || strings.TrimSpace(arguments[0]) == "" {
		return errors.New("supply between 1 and 64 Dockpipe arguments")
	}
	if arguments[0] == "__state" || len(arguments) > 1 && arguments[0] == "mcp" && arguments[1] == "serve" {
		return errors.New("internal commands and recursive listeners are unavailable")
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
	if revision.Command != nil {
		copy := *revision.Command
		copy.Arguments = slices.Clone(copy.Arguments)
		revision.Command = &copy
	}
	return revision
}
