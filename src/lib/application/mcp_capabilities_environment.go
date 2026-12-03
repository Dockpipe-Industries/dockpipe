package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure/workspacefiles"
	"dockpipe/src/lib/model/managedenvironment"
	api "dockpipe/src/lib/sdk/workflowapi"
)

type mcpEnvironmentStore struct {
	workspace string
}

func registerMCPEnvironmentReads(registry workflowapi.Capabilities, workspace string) error {
	store := mcpEnvironmentStore{workspace}
	if err := workflowapi.Register(registry, "dockpipe.environment.list", "List saved personal environment definitions.",
		func(_ context.Context, _ mcpNoArguments) ([]environmentDefinitionEntry, error) {
			return collectEnvironmentDefinitions(nil)
		}); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.environment.presets", "List DockPipe's container image and VM hardware presets.",
		func(_ context.Context, _ mcpNoArguments) (api.EnvironmentPresets, error) {
			return api.EnvironmentPresets{VM: managedenvironment.VMPresets(), Containers: managedenvironment.ContainerPresets()}, nil
		}); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.environment.generate", "Generate validated VM or container YAML for review.", generateMCPEnvironment); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.environment.validate", "Validate a DockPipe environment YAML document without saving or applying it.",
		func(_ context.Context, input api.EnvironmentSource) (managedenvironment.Definition, error) {
			return validateMCPEnvironment(input.YAML)
		}); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.environment.show", "Read an environment's exact YAML and current revision.", store.show); err != nil {
		return err
	}
	return workflowapi.Register(registry, "dockpipe.environment.status", "Observe a saved environment instance using the existing runtime records.", store.status)
}

func registerMCPEnvironmentApply(registry workflowapi.Capabilities, workspace string, approvals *workflowapi.Service) error {
	store := mcpEnvironmentStore{workspace}
	return workflowapi.Register(registry, "dockpipe.environment.prepare_apply", "Prepare an exact saved runtime environment for operator approval and supervised apply.",
		func(ctx context.Context, input api.EnvironmentApply) (api.Validation, error) {
			root, path, err := store.location(input.Reference, false)
			if err != nil {
				return api.Validation{}, err
			}
			document, err := readMCPEnvironmentFile(ctx, root, path, input.Reference)
			if err != nil {
				return api.Validation{}, err
			}
			if document.SHA256 != input.SHA256 {
				return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "environment definition changed since review"}
			}
			if document.Definition.Kind == managedenvironment.AccessPolicy || document.Definition.Kind == managedenvironment.BlueGreen {
				return api.Validation{}, deniedMCPAction()
			}
			arguments := []string{"environment", "apply", "--file", filepath.Join(root, filepath.FromSlash(path)), "--workdir", workspace,
				"--definition-root", root, "--expected-definition-sha256", document.SHA256}
			var provisioning *api.WorkflowSourceReview
			if document.Definition.Provision != nil {
				provisioning, err = reviewEnvironmentWorkflow(workspace, *document.Definition.Provision)
				if err != nil {
					return api.Validation{}, err
				}
				arguments = append(arguments, "--reviewed-workflow", provisioning.Locator, "--expected-workflow-sha256", provisioning.SHA256)
			}
			result := approvals.PrepareEnvironmentApply(arguments, document.YAML, provisioning)
			return result, nil
		})
}

func generateMCPEnvironment(_ context.Context, input managedenvironment.GenerateRequest) (api.EnvironmentDraft, error) {
	definition, err := managedenvironment.GenerateDefinition(input)
	if err != nil {
		return api.EnvironmentDraft{}, &api.APIError{Status: http.StatusBadRequest, Message: err.Error()}
	}
	var encoded bytes.Buffer
	if err := writeEnvironment(&encoded, definition); err != nil {
		return api.EnvironmentDraft{}, err
	}
	sum := sha256.Sum256(encoded.Bytes())
	return api.EnvironmentDraft{Definition: definition, YAML: encoded.String(), SHA256: hex.EncodeToString(sum[:])}, nil
}

func validateMCPEnvironment(source string) (managedenvironment.Definition, error) {
	if len(source) > maxEnvironmentDefinitionBytes {
		return managedenvironment.Definition{}, &api.APIError{Status: http.StatusBadRequest, Message: "environment definition exceeds 64 KiB"}
	}
	return decodeEnvironment([]byte(source))
}

func (store mcpEnvironmentStore) location(reference api.EnvironmentReference, createDirectory bool) (string, string, error) {
	if (reference.Name == "") == (reference.Path == "") {
		return "", "", &api.APIError{Status: http.StatusBadRequest, Message: "choose a personal environment name or a workspace-relative YAML path"}
	}
	if reference.Name != "" {
		absolute, err := personalEnvironmentPath(reference.Name, createDirectory)
		if err != nil {
			return "", "", err
		}
		return filepath.Dir(absolute), filepath.Base(absolute), nil
	}
	if !fs.ValidPath(reference.Path) || !filepath.IsLocal(reference.Path) || strings.Contains(reference.Path, "\\") {
		return "", "", deniedMCPAction()
	}
	extension := strings.ToLower(filepath.Ext(reference.Path))
	if extension != ".yml" && extension != ".yaml" {
		return "", "", &api.APIError{Status: http.StatusBadRequest, Message: "select an environment YAML file"}
	}
	return store.workspace, reference.Path, nil
}

func (store mcpEnvironmentStore) show(ctx context.Context, reference api.EnvironmentReference) (api.EnvironmentDocument, error) {
	root, path, err := store.location(reference, false)
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	return readMCPEnvironmentFile(ctx, root, path, reference)
}

func readMCPEnvironmentFile(ctx context.Context, root, path string, reference api.EnvironmentReference) (api.EnvironmentDocument, error) {
	result, err := runMCPWorkspaceFile(ctx, root, workspacefiles.Request{Action: "read", Path: path})
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	definition, err := validateMCPEnvironment(string(result.Content))
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	if reference.Name != "" && reference.Name != definition.Name {
		return api.EnvironmentDocument{}, errors.New("personal environment name differs from its saved definition")
	}
	return mcpEnvironmentDocument(reference, definition, string(result.Content), result.Revision), nil
}

func mcpEnvironmentDocument(reference api.EnvironmentReference, definition managedenvironment.Definition, source, revision string) api.EnvironmentDocument {
	digest := sha256.Sum256([]byte(source))
	return api.EnvironmentDocument{Reference: reference, Definition: definition, YAML: source, Revision: revision, SHA256: hex.EncodeToString(digest[:])}
}

func (store mcpEnvironmentStore) save(ctx context.Context, input api.EnvironmentSave) (api.EnvironmentDocument, error) {
	definition, err := validateMCPEnvironment(input.YAML)
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	if input.Reference.Name != "" && input.Reference.Name != definition.Name {
		return api.EnvironmentDocument{}, errors.New("personal environment name differs from its saved definition")
	}
	root, path, err := store.location(input.Reference, input.Revision == "")
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	action := "create"
	if input.Revision != "" {
		action = "write"
	}
	result, err := runMCPWorkspaceFile(ctx, root, workspacefiles.Request{Action: action, Path: path, Revision: input.Revision, Content: []byte(input.YAML)})
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	return mcpEnvironmentDocument(input.Reference, definition, input.YAML, result.Revision), nil
}

func (store mcpEnvironmentStore) status(ctx context.Context, reference api.EnvironmentReference) (managedenvironment.RuntimeStatus, error) {
	root, path, err := store.location(reference, false)
	if err != nil {
		return managedenvironment.RuntimeStatus{}, err
	}
	document, err := readMCPEnvironmentFile(ctx, root, path, reference)
	if err != nil {
		return managedenvironment.RuntimeStatus{}, err
	}
	kind := document.Definition.Kind
	if kind == managedenvironment.AccessPolicy || kind == managedenvironment.BlueGreen {
		return managedenvironment.RuntimeStatus{Schema: environmentRuntimeSchema, State: "unverified", Reason: "operator-required"}, nil
	}
	return observeEnvironmentRuntime(ctx, kind, observedEnvironmentInstanceID(filepath.Join(root, filepath.FromSlash(path)))), ctx.Err()
}
