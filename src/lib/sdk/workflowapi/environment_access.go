package workflowapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	contract "dockpipe/src/lib/domain/remote"
)

type EnvironmentAccessRule struct {
	Index       int                       `json:"index"`
	Source      contract.ConnectionMember `json:"source"`
	Destination contract.ConnectionMember `json:"destination"`
	Grants      []contract.AccessGrant    `json:"grants"`
}

type EnvironmentAccessMatrix struct {
	SHA256     string                     `json:"sha256"`
	Name       string                     `json:"name"`
	Rules      []EnvironmentAccessRule    `json:"rules"`
	Groups     []contract.AccessGroup     `json:"groups"`
	GroupLinks []contract.AccessGroupLink `json:"group_links"`
}

type EnvironmentAccessGrantEdit struct {
	Index  int                    `json:"index" jsonschema:"Rule index from the reviewed Access Matrix"`
	Grants []contract.AccessGrant `json:"grants" jsonschema:"Replacement grants for the exact existing rule"`
}

func (edit *EnvironmentAccessGrantEdit) UnmarshalJSON(data []byte) error {
	var fields struct {
		Index  *int                   `json:"index"`
		Grants []contract.AccessGrant `json:"grants"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fields); err != nil {
		return err
	}
	if fields.Index == nil {
		return errors.New("a grant edit requires an explicit index")
	}

	*edit = EnvironmentAccessGrantEdit{Index: *fields.Index, Grants: fields.Grants}
	return nil
}

type EnvironmentAccessPreviewRequest struct {
	Reference EnvironmentReference         `json:"reference"`
	SHA256    string                       `json:"sha256"`
	Edits     []EnvironmentAccessGrantEdit `json:"edits"`
}

type EnvironmentAccessPreview struct {
	OriginalSHA256 string                  `json:"original_sha256"`
	Proposed       EnvironmentAccessMatrix `json:"proposed"`
}

func (client *Client) InspectEnvironmentAccess(ctx context.Context, reference EnvironmentReference) (EnvironmentAccessMatrix, error) {
	var result EnvironmentAccessMatrix
	err := client.environmentCapability(ctx, "access.inspect", reference, &result)
	return result, err
}

func (client *Client) PreviewEnvironmentAccess(ctx context.Context, input EnvironmentAccessPreviewRequest) (EnvironmentAccessPreview, error) {
	var result EnvironmentAccessPreview
	err := client.environmentCapability(ctx, "access.preview", input, &result)
	return result, err
}
