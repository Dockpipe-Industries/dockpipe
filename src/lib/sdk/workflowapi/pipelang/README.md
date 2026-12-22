# DockPipe.WorkflowApi

Use `WorkflowClient` to access the loopback DockPipe workflow REST v1 API.
PipeServe.Client owns the HTTP exchange. DockPipe owns the wire contracts,
authorization, approvals, execution and records. MCP clients translate
protocol messages into these operations.

- `Capabilities` and `CapabilitiesAsync` read the current caller's inventory.
  A failed or cancelled request yields no partial list.
- `SnapshotAsync` streams the registry and checks optional operations with
  the same credential. Inventory sizes vary by runtime profile and caller.
- `ReadAsync` retrieves one resource or collection. A resource identifier
  alone grants no access.
- `SubmitAsync` sends an operation once. A lost reply can follow a successful
  operation. Never replay a submission automatically.
  For `ReadArtifact`, allow 415064 input and decoded bytes in the caller-owned
  JSON document for a full base64 chunk and its envelope. Smaller document
  budgets can reject otherwise valid chunks.

Forward the caller and remaining deadline on every exchange. Preserve
cancellation separately from failure. A previous snapshot cannot authorize
a later call. Keep the caller's JSON services alive for the lifetime of
the client. When decoding a `CapabilityList`, retain the owning document
until all uses of dynamic input schemas finish.

The 0.1.0 candidate uses the discovery-test registry. Qualify the installed
package with fresh, warm and offline locked consumers. Keep disposable
registry keys and publisher identities out of release configuration.
