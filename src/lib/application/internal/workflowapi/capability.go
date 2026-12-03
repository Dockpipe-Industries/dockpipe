package workflowapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"sort"
	"time"

	api "dockpipe/src/lib/sdk/workflowapi"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Capabilities contains the operator-enabled actions for the current service.
// Build it before accepting requests.
type Capabilities map[string]capability

type capability struct {
	descriptor api.Capability
	pngField   string
	invoke     func(context.Context, json.RawMessage) (any, *api.APIError)
}

func inputSchema[Input any]() (*jsonschema.Schema, error) {
	return jsonschema.For[Input](&jsonschema.ForOptions{
		TypeSchemas: map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[[]byte]():          {Types: []string{"string", "null"}, ContentEncoding: "base64"},
			reflect.TypeFor[json.RawMessage](): {},
		},
	})
}

func Register[Input, Output any](registry Capabilities, name, description string, invoke func(context.Context, Input) (Output, error), pngField ...string) error {
	schema, err := inputSchema[Input]()
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(schema)
	if err != nil {
		return err
	}

	field := ""
	if len(pngField) > 0 {
		field = pngField[0]
	}
	registry[name] = capability{
		descriptor: api.Capability{Name: name, Description: description, InputSchema: encoded},
		pngField:   field,
		invoke: func(ctx context.Context, args json.RawMessage) (any, *api.APIError) {
			var input Input
			decoder := json.NewDecoder(bytes.NewReader(args))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&input); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
				return nil, problem(http.StatusBadRequest, "invalid capability arguments")
			}
			ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()

			output, err := invoke(ctx, input)
			if err != nil {
				var failure *api.APIError
				if errors.As(err, &failure) {
					return nil, failure
				}
				return nil, problem(http.StatusUnprocessableEntity, "Dockpipe could not complete the capability operation")
			}
			return output, nil
		},
	}
	return nil
}

func registerMCPCapabilities(server *mcp.Server, sdk *api.Client, registry Capabilities) {
	for name, entry := range registry {
		server.AddTool(&mcp.Tool{
			Name: name, Description: entry.descriptor.Description, InputSchema: entry.descriptor.InputSchema,
		}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			input := request.Params.Arguments
			if len(input) == 0 {
				input = json.RawMessage("{}")
			}

			result, err := sdk.Invoke(ctx, name, input)
			if err != nil {
				return nil, toolError(err)
			}
			return capabilityToolResult(result, entry.pngField)
		})
	}
}

func registerCapabilityRoutes(mux *http.ServeMux, token string, registry Capabilities) {
	index := make([]api.Capability, 0, len(registry))
	for _, entry := range registry {
		index = append(index, entry.descriptor)
	}
	sort.Slice(index, func(i, j int) bool { return index[i].Name < index[j].Name })
	mux.Handle("GET /api/v1/capabilities", authenticated(token, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeResult(w, http.StatusOK, index, nil)
	})))
	mux.Handle("GET /api/v1/capabilities/{id}", authenticated(token, identifiedOperation(http.StatusOK,
		func(name string) (api.CapabilityContract, *api.APIError) {
			entry, exists := registry[name]
			if !exists {
				return api.CapabilityContract{}, problem(http.StatusNotFound, "capability not enabled")
			}
			return api.CapabilityContract{Capability: entry.descriptor, MCPImageField: entry.pngField}, nil
		},
	)))
	mux.Handle("POST /api/v1/capabilities/{name}", authenticated(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entry, exists := registry[r.PathValue("name")]
		if !exists {
			writeResult(w, 0, nil, problem(http.StatusNotFound, "capability not enabled"))
			return
		}

		data, err := io.ReadAll(r.Body)
		if err != nil || len(bytes.TrimSpace(data)) == 0 || bytes.TrimSpace(data)[0] != '{' {
			writeResult(w, 0, nil, problem(http.StatusBadRequest, "expected one bounded JSON object"))
			return
		}
		result, failure := entry.invoke(r.Context(), data)
		if failure != nil {
			writeResult(w, 0, nil, failure)
			return
		}
		encoded, err := json.Marshal(result)
		if err != nil || len(encoded) > 9<<20 {
			writeResult(w, 0, nil, problem(http.StatusUnprocessableEntity, "capability response exceeds its limit"))
			return
		}

		writeResult(w, http.StatusOK, json.RawMessage(encoded), nil)
	})))
}

func capabilityToolResult(result json.RawMessage, pngField string) (*mcp.CallToolResult, error) {
	var contents []mcp.Content
	if pngField != "" {
		var metadata map[string]json.RawMessage
		if err := json.Unmarshal(result, &metadata); err != nil {
			return nil, err
		}
		if value, ok := metadata[pngField]; ok {
			var png []byte
			if err := json.Unmarshal(value, &png); err != nil {
				return nil, err
			}
			if len(png) > 0 {
				contents = append(contents, &mcp.ImageContent{Data: png, MIMEType: "image/png"})
			}
			delete(metadata, pngField)
			encoded, err := json.Marshal(metadata)
			if err != nil {
				return nil, err
			}
			result = encoded
		}
	}

	return &mcp.CallToolResult{
		Content:           append(contents, &mcp.TextContent{Text: string(result)}),
		StructuredContent: map[string]any{"result": result},
	}, nil
}
