package workflowapi

import (
	"context"
	"net/http"

	"dockpipe/src/lib/model/managedenvironment"
)

type EnvironmentListRequest struct {
	Paths   []string `json:"paths,omitempty" jsonschema:"Up to 32 workspace-relative environment YAML files"`
	Observe bool     `json:"observe,omitempty" jsonschema:"Observe containers associated with the returned definitions"`
}

type EnvironmentReference struct {
	Name string `json:"name,omitempty"`
	Path string `json:"path,omitempty"`
}

type EnvironmentSource struct {
	YAML string `json:"yaml"`
}

type EnvironmentDraft struct {
	Definition managedenvironment.Definition `json:"definition"`
	YAML       string                        `json:"yaml"`
	SHA256     string                        `json:"sha256"`
}

type EnvironmentSave struct {
	Reference EnvironmentReference `json:"reference"`
	YAML      string               `json:"yaml"`
	Revision  string               `json:"revision,omitempty"`
}

type EnvironmentDocument struct {
	Reference  EnvironmentReference          `json:"reference"`
	Definition managedenvironment.Definition `json:"definition"`
	YAML       string                        `json:"yaml"`
	Revision   string                        `json:"revision"`
	SHA256     string                        `json:"sha256"`
}

type EnvironmentPresets struct {
	VM         []managedenvironment.VM              `json:"vm"`
	Containers []managedenvironment.ContainerPreset `json:"containers"`
}

type EnvironmentApply struct {
	Reference EnvironmentReference `json:"reference"`
	SHA256    string               `json:"sha256"`
}

func (client *Client) EnvironmentList(ctx context.Context) ([]managedenvironment.DefinitionEntry, error) {
	return client.EnvironmentDefinitions(ctx, EnvironmentListRequest{})
}

func (client *Client) EnvironmentDefinitions(ctx context.Context, input EnvironmentListRequest) ([]managedenvironment.DefinitionEntry, error) {
	var result []managedenvironment.DefinitionEntry
	err := client.environmentCapability(ctx, "list", input, &result)
	return result, err
}

func (client *Client) EnvironmentPresets(ctx context.Context) (EnvironmentPresets, error) {
	var result EnvironmentPresets
	err := client.environmentCapability(ctx, "presets", struct{}{}, &result)
	return result, err
}

func (client *Client) GenerateEnvironment(ctx context.Context, input managedenvironment.GenerateRequest) (EnvironmentDraft, error) {
	var result EnvironmentDraft
	err := client.environmentCapability(ctx, "generate", input, &result)
	return result, err
}

func (client *Client) ValidateEnvironment(ctx context.Context, input EnvironmentSource) (managedenvironment.Definition, error) {
	var result managedenvironment.Definition
	err := client.environmentCapability(ctx, "validate", input, &result)
	return result, err
}

func (client *Client) EnvironmentShow(ctx context.Context, reference EnvironmentReference) (EnvironmentDocument, error) {
	var result EnvironmentDocument
	err := client.environmentCapability(ctx, "show", reference, &result)
	return result, err
}

func (client *Client) EnvironmentStatus(ctx context.Context, reference EnvironmentReference) (managedenvironment.RuntimeStatus, error) {
	var result managedenvironment.RuntimeStatus
	err := client.environmentCapability(ctx, "status", reference, &result)
	return result, err
}

func (client *Client) SaveEnvironment(ctx context.Context, input EnvironmentSave) (EnvironmentDocument, error) {
	var result EnvironmentDocument
	err := client.environmentCapability(ctx, "save", input, &result)
	return result, err
}

func (client *Client) PrepareEnvironmentApply(ctx context.Context, input EnvironmentApply) (Validation, error) {
	var result Validation
	err := client.environmentCapability(ctx, "prepare_apply", input, &result)
	return result, err
}

func (client *Client) ApplyEnvironment(ctx context.Context, input StartRequest) (Run, error) {
	var result Run
	err := client.call(ctx, http.MethodPost, "/environment-applies", input, &result)
	return result, err
}

func (client *Client) environmentCapability(ctx context.Context, operation string, input, output any) error {
	return client.call(ctx, http.MethodPost, "/capabilities/dockpipe.environment."+operation, input, output)
}
