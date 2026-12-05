package workflowapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

type Capability struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

func (client *Client) Capabilities(ctx context.Context) ([]Capability, error) {
	var result []Capability
	err := client.call(ctx, http.MethodGet, "/capabilities", nil, &result)
	return result, err
}

type CapabilityContract struct {
	Capability
	// OutputImageField names the optional base64-encoded PNG field in the response.
	OutputImageField string `json:"output_image_field,omitempty"`
}

// Capability reads the contract of one enabled capability.
func (client *Client) Capability(ctx context.Context, name string) (CapabilityContract, error) {
	var result CapabilityContract
	err := client.call(ctx, http.MethodGet, "/capabilities/"+url.PathEscape(name), nil, &result)
	return result, err
}

// Invoke calls a capability using its published JSON input schema. A client
// may unmarshal the result into the owning service's versioned response type.
func (client *Client) Invoke(ctx context.Context, capability string, input json.RawMessage) (json.RawMessage, error) {
	var result json.RawMessage
	err := client.call(ctx, http.MethodPost, "/capabilities/"+url.PathEscape(capability), input, &result)
	return result, err
}
