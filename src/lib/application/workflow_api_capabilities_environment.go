package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"dockpipe/src/lib/application/internal/workflowapi"
	"dockpipe/src/lib/infrastructure/workspacefiles"
	"dockpipe/src/lib/model/managedenvironment"
	api "dockpipe/src/lib/sdk/workflowapi"
)

type environmentStore struct {
	workspace string
}

func registerEnvironmentReads(registry workflowapi.Capabilities, workspace string) error {
	store := environmentStore{workspace}
	if err := workflowapi.Register(registry, "dockpipe.environment.list",
		"List personal definitions and selected workspace YAML files. Optionally observe the associated local containers.", store.list); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.environment.presets", "List DockPipe's container image and VM hardware presets.",
		func(_ context.Context, _ noCapabilityArguments) (api.EnvironmentPresets, error) {
			return api.EnvironmentPresets{VM: managedenvironment.VMPresets(), Containers: managedenvironment.ContainerPresets()}, nil
		}); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.environment.generate", "Generate validated VM or container YAML for review.", generateEnvironment); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.environment.validate", "Validate a DockPipe environment YAML document without saving or applying it.",
		func(_ context.Context, input api.EnvironmentSource) (managedenvironment.Definition, error) {
			return validateEnvironment(input.YAML)
		}); err != nil {
		return err
	}
	if err := workflowapi.Register(registry, "dockpipe.environment.show", "Read an environment's exact YAML and current revision.", store.show); err != nil {
		return err
	}
	return workflowapi.Register(registry, "dockpipe.environment.status", "Observe a saved container or read the recorded identity of a VM.", store.status)
}

func registerEnvironmentApply(registry workflowapi.Capabilities, workspace string, approvals *workflowapi.Service) error {
	store := environmentStore{workspace}
	return workflowapi.Register(registry, "dockpipe.environment.prepare_apply", "Prepare an exact saved runtime environment for operator approval and supervised apply.",
		func(ctx context.Context, input api.EnvironmentApply) (api.Validation, error) {
			root, path, err := store.location(input.Reference, false)
			if err != nil {
				return api.Validation{}, err
			}
			document, err := readEnvironmentFile(ctx, root, path, input.Reference)
			if err != nil {
				return api.Validation{}, err
			}
			if document.SHA256 != input.SHA256 {
				return api.Validation{}, &api.APIError{Status: http.StatusConflict, Message: "environment definition changed since review"}
			}
			if document.Definition.Kind == managedenvironment.AccessPolicy || document.Definition.Kind == managedenvironment.BlueGreen {
				return api.Validation{}, capabilityDenied()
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

func generateEnvironment(_ context.Context, input managedenvironment.GenerateRequest) (api.EnvironmentDraft, error) {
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

func validateEnvironment(source string) (managedenvironment.Definition, error) {
	if len(source) > maxEnvironmentDefinitionBytes {
		return managedenvironment.Definition{}, &api.APIError{Status: http.StatusBadRequest, Message: "environment definition exceeds 64 KiB"}
	}
	return decodeEnvironment([]byte(source))
}

func (store environmentStore) location(reference api.EnvironmentReference, createDirectory bool) (string, string, error) {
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
		return "", "", capabilityDenied()
	}
	extension := strings.ToLower(filepath.Ext(reference.Path))
	if extension != ".yml" && extension != ".yaml" {
		return "", "", &api.APIError{Status: http.StatusBadRequest, Message: "select an environment YAML file"}
	}
	return store.workspace, reference.Path, nil
}

func (store environmentStore) show(ctx context.Context, reference api.EnvironmentReference) (api.EnvironmentDocument, error) {
	root, path, err := store.location(reference, false)
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	return readEnvironmentFile(ctx, root, path, reference)
}

func readEnvironmentFile(ctx context.Context, root, path string, reference api.EnvironmentReference) (api.EnvironmentDocument, error) {
	result, err := runWorkspaceFile(ctx, root, workspacefiles.Request{Action: "read", Path: path})
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	definition, err := validateEnvironment(string(result.Content))
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	if reference.Name != "" && reference.Name != definition.Name {
		return api.EnvironmentDocument{}, errors.New("personal environment name differs from its saved definition")
	}
	return environmentDocument(reference, definition, string(result.Content), result.Revision), nil
}

func environmentDocument(reference api.EnvironmentReference, definition managedenvironment.Definition, source, revision string) api.EnvironmentDocument {
	digest := sha256.Sum256([]byte(source))
	return api.EnvironmentDocument{Reference: reference, Definition: definition, YAML: source, Revision: revision, SHA256: hex.EncodeToString(digest[:])}
}

func (store environmentStore) save(ctx context.Context, input api.EnvironmentSave) (api.EnvironmentDocument, error) {
	definition, err := validateEnvironment(input.YAML)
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
	result, err := runWorkspaceFile(ctx, root, workspacefiles.Request{Action: action, Path: path, Revision: input.Revision, Content: []byte(input.YAML)})
	if errors.Is(err, workspacefiles.ErrReconcile) {
		return api.EnvironmentDocument{}, &api.APIError{Status: http.StatusConflict, Message: workspacefiles.ErrReconcile.Error()}
	}
	if errors.Is(err, workspacefiles.ErrChanged) || errors.Is(err, os.ErrExist) {
		return api.EnvironmentDocument{}, &api.APIError{Status: http.StatusConflict, Message: workspacefiles.ErrChanged.Error()}
	}
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	return environmentDocument(input.Reference, definition, input.YAML, result.Revision), nil
}

func (store environmentStore) status(ctx context.Context, reference api.EnvironmentReference) (managedenvironment.RuntimeStatus, error) {
	root, path, err := store.location(reference, false)
	if err != nil {
		return managedenvironment.RuntimeStatus{}, err
	}
	document, err := readEnvironmentFile(ctx, root, path, reference)
	if err != nil {
		return managedenvironment.RuntimeStatus{}, err
	}
	kind := document.Definition.Kind
	if kind == managedenvironment.AccessPolicy || kind == managedenvironment.BlueGreen {
		return managedenvironment.RuntimeStatus{Schema: environmentRuntimeSchema, State: "unverified", Reason: "operator-required"}, nil
	}
	instanceID := observedEnvironmentInstanceID(filepath.Join(root, filepath.FromSlash(path)))
	if kind == "vm" {
		status := managedenvironment.RuntimeStatus{
			Schema: environmentRuntimeSchema, InstanceID: instanceID, State: "unverified", Reason: "no-runtime-record",
		}
		if instanceID != "" {
			// The CLI can run a VM resolver's status executable. A read-only
			// REST operation can report the retained identity but cannot run it.
			status.Reason = "operator-required"
		}
		return status, ctx.Err()
	}
	return observeEnvironmentRuntime(ctx, kind, instanceID), ctx.Err()
}
