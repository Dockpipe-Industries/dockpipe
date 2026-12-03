package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"

	"dockpipe/src/lib/application/internal/workflowapi"
	contract "dockpipe/src/lib/domain/remote"
	"dockpipe/src/lib/model/managedenvironment"
	api "dockpipe/src/lib/sdk/workflowapi"
)

func registerMCPEnvironmentAccessMatrix(registry workflowapi.Capabilities, workspace string) error {
	store := mcpEnvironmentStore{workspace: workspace}
	if err := workflowapi.Register(registry, "dockpipe.environment.access.inspect",
		"Inspect a saved Access Matrix and its review digest.", store.inspectAccess); err != nil {
		return err
	}
	return workflowapi.Register(registry, "dockpipe.environment.access.preview",
		"Preview grant edits to exact indexed rules in the saved Access Matrix.", store.previewAccess)
}

func (store mcpEnvironmentStore) inspectAccess(ctx context.Context, reference api.EnvironmentReference) (api.EnvironmentAccessMatrix, error) {
	document, err := store.accessDocument(ctx, reference)
	if err != nil {
		return api.EnvironmentAccessMatrix{}, err
	}

	return projectEnvironmentAccess(document.Definition, document.SHA256), nil
}

func (store mcpEnvironmentStore) previewAccess(ctx context.Context, input api.EnvironmentAccessPreviewRequest) (api.EnvironmentAccessPreview, error) {
	document, err := store.accessDocument(ctx, input.Reference)
	if err != nil {
		return api.EnvironmentAccessPreview{}, err
	}
	if document.SHA256 != input.SHA256 {
		return api.EnvironmentAccessPreview{}, &api.APIError{Status: http.StatusConflict, Message: "the access matrix changed since inspection"}
	}
	if len(input.Edits) == 0 || len(input.Edits) > contract.MaxAccessRules {
		return api.EnvironmentAccessPreview{}, &api.APIError{Status: http.StatusBadRequest, Message: "supply a bounded list of grant edits"}
	}

	rules := slices.Clone(*document.Definition.Access)
	seen := make(map[int]bool, len(input.Edits))
	for _, edit := range input.Edits {
		if edit.Index < 0 || edit.Index >= len(rules) || seen[edit.Index] || len(edit.Grants) == 0 || len(edit.Grants) > contract.MaxAccessGrants {
			return api.EnvironmentAccessPreview{}, &api.APIError{Status: http.StatusBadRequest, Message: "edits must identify distinct existing rules and provide explicit grants"}
		}
		seen[edit.Index] = true
		rules[edit.Index].Grants = edit.Grants
	}

	var rendered bytes.Buffer
	if err := renderEnvironmentAccessMatrix([]byte(document.YAML), document.Definition, accessMatrixDraft{Rules: rules}, "", &rendered); err != nil {
		return api.EnvironmentAccessPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return api.EnvironmentAccessPreview{}, err
	}

	definition := document.Definition
	definition.Access = &rules
	digest := sha256.Sum256(rendered.Bytes())
	projected := projectEnvironmentAccess(definition, hex.EncodeToString(digest[:]))
	return api.EnvironmentAccessPreview{OriginalSHA256: document.SHA256, Proposed: projected}, nil
}

func (store mcpEnvironmentStore) accessDocument(ctx context.Context, reference api.EnvironmentReference) (api.EnvironmentDocument, error) {
	document, err := store.show(ctx, reference)
	if err != nil {
		return api.EnvironmentDocument{}, err
	}
	if document.Definition.Kind != managedenvironment.AccessPolicy || document.Definition.Access == nil {
		return api.EnvironmentDocument{}, &api.APIError{Status: http.StatusBadRequest, Message: "select an access-policy environment"}
	}

	return document, nil
}

func projectEnvironmentAccess(definition managedenvironment.Definition, digest string) api.EnvironmentAccessMatrix {
	matrix := api.EnvironmentAccessMatrix{SHA256: digest, Name: definition.Name,
		Rules:      make([]api.EnvironmentAccessRule, 0, len(*definition.Access)),
		Groups:     append([]contract.AccessGroup{}, definition.AccessGroups...),
		GroupLinks: append([]contract.AccessGroupLink{}, definition.AccessGroupLinks...),
	}
	for index, rule := range *definition.Access {
		matrix.Rules = append(matrix.Rules, api.EnvironmentAccessRule{
			Index: index, Source: rule.Source, Destination: rule.Destination, Grants: rule.Grants,
		})
	}

	return matrix
}
