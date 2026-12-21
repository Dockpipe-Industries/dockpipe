# External discovery checks

Compile the consumer outside the SDK tree using the locked
`DockPipe.WorkflowApi@0.1.0` package. The disposable registry must identify
the publishers for both PipeServe.Client and PipeServe.Client.Native as well
as the SDK. Select the Json, Native, Networking and Tls SDK libraries and a
verified TLS provider. No test needs access to a real caller or operator.

## Inventory

Use `Discovery.Entry.Run` with a fixture path and a profile. The profiles are
`default` for the five always-enabled tools, `system` for eight tools and
`full` for the complete REST inventory. Use `empty` for an independent
empty array. See [the recorded inputs](fixtures/v1/README.md). A non-object
input schema must fail before any inventory can be returned.

For a live check, pass the loopback origin, profile, absolute path to a
private caller file and `v1`. Use an ephemeral token file without a trailing
newline. A different token must yield `workflow.access_denied`. Requesting
`v2` must yield `workflow.unsupported_api_version`. The operator token stays
with the service.

## Transport

Use the PipeServe native-http-client fixture peers from revision
`7938f587bccb9e3775b501a2559644ec9c91e5ed` and fresh private directories.
Compile `Discovery.TransportCases.Run` and
`Discovery.TransportCases.RunCancelled` as separate executables.

* For `missing` and `timeout`, launch ClientPeer with the scenario and its
  directory. Pass the loopback origin from its port file and the scenario to
  Run. Timeout must close the socket, then recover on the same listener.
* For `cancel`, launch ClientPeer and write the loopback origin to the
  working directory's `origin` file. Start RunCancelled with the native
  `--cancel-body-on-readable-fd=3` option and an open private FIFO at
  descriptor 3. Signal only after the peer creates `arrived`. Require the
  peer's `closed` marker, a pre-cancelled call without a connection and a
  successful follow-up exchange with a fresh token.
* For `over`, start StreamingPeer with the origin file path. Run must reject
  the chunked body at 10 MiB plus one byte. The test selects large-document
  mode so the transport limit is reached before the default JSON input
  limit. Production consumers may select a lower document limit.

Require successful peer exits, no outstanding TCP handles, and bounded
process deadlines. Keep both positive and negative controls on every run.
