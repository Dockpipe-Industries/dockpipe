# DockPipe workflow contract for PipeServe

The [wire fixture](../../workflows/ci/core/assets/scripts/mcp_contract.py)
exercises a running host through Streamable HTTP MCP and the versioned REST
routes. It covers tool discovery, valid and invalid workflow submissions,
operator-only approval, and approval-bound execution. A second client
reconciles the consumed approval by revision ID, reads the active run and
retries the start idempotently before retrieving the retained result and
resuming the lifecycle event cursor. It also checks
that MCP and REST expose the same broker job under the public run ID, with
the worker identity shown in the reviewed plan. It also waits for live output
from a second run, rejects an unauthorized cancellation, and cancels from
MCP with an idempotent REST retry. Both surfaces must return the same
cancelled result and event cursor, and the broker must report the same
terminal outcome. An optional
mode adds a 16 KiB workflow source and a 256 KiB artifact. It checks both the
full artifact read and reconstruction using 16 KiB chunks. The fixture
reads TLS trust and client credentials when supplied. The Linux Go runtime
suite runs both modes against a disposable DockPipe service when Python 3
is available. It never treats a run
ID as a credential.

## Run against a candidate

Use a disposable workspace, a listener configured to allow submitted workflows,
and distinct fixture caller and operator bearer credentials. Start the host
before running the fixture. For the Go baseline, start with
`dockpipe mcp serve --workdir /absolute/fixture-workspace --allow-submitted-workflows`.
DockPipe starts the private broker and worker inside that service process.
There is no separate broker to install, start, or configure for this test.
The host and fixture both use `DOCKPIPE_MCP_TOKEN` and
`DOCKPIPE_MCP_OPERATOR_TOKEN`.

```sh
python3 workflows/ci/core/assets/scripts/mcp_contract.py http://127.0.0.1:PORT
python3 workflows/ci/core/assets/scripts/mcp_contract.py http://127.0.0.1:PORT --exercise-large-payloads
```

For a private HTTPS candidate, supply its fixture CA with `--ca-file` and
its granted test leaf with `--client-cert` and `--client-key` if it requires
mTLS. Keep both authorization roles distinct. Capture the emitted JSON with
the host revision and enabled capabilities. The JSON includes operation sizes
and omits request bodies, response bodies, run IDs and credentials.

## Go baseline and PipeServe limits

Both modes passed on Linux against DockPipe Go commit
`e04962dd9a234f4f0336eb49f712decccedb1c59`. The minimal launch discovered
13 tools. The large-payload launch enabled 91 tools. Both used the embedded
broker without broker flags. The body counts below are uncompressed JSON bytes.

| Operation | Observed size | PipeServe preview bound |
| --- | ---: | ---: |
| MCP discovery response, 91 tools on one page | 45,846 bytes | 65,536 bytes |
| MCP validation request for the small fixture | 241 bytes | 16,384 bytes |
| MCP validation request containing a 16 KiB workflow and its artifact selection | 16,536 bytes | 16,384 bytes |
| MCP monitor response for the small fixture | 2,153 bytes | 65,536 bytes |
| REST monitor response for a job with a 256 KiB artifact | 350,539 bytes | 65,536 bytes |
| MCP monitor response for the same job | 701,271 bytes | 65,536 bytes |
| REST response for a 256 KiB artifact chunk | 349,602 bytes | 65,536 bytes |
| MCP response for the same chunk | 699,322 bytes | 65,536 bytes |

The current Go fixture also exercises `summary: true` and 16 KiB artifact
paging. For the same large run, the metadata-only read used 954 REST bytes
and 2,094 MCP bytes. The final 16 KiB artifact chunk used 21,927 REST bytes
and 43,972 MCP bytes. The fixture checks every page against the 65,536-byte
response limit and verifies the reconstructed artifact's SHA-256 digest.
Clients can use the summary and bounded reads with the same run ID and grants.


The current PipeServe checkout at
`2cd0de087bd585ad0cdd62b09f3cb4f0c0ecdd06` provides synchronous HTTP/1.1
application dispatch and verified mTLS peer identity. The transport processes
one request per connection and has no SSE or streaming body support. The
application owns endpoint routing, typed decoding, authorization and state.
The existing TLS echo fixture uses `/mcp` as a URL. A DockPipe MCP dispatcher
and retained-run service still need to be implemented and exercised on that
host. [PipeServe transport contract](https://github.com/Dockpipe-Industries/pipeserve/blob/2cd0de087bd585ad0cdd62b09f3cb4f0c0ecdd06/README.md#supported-http-subset-and-bounds)

The small fixture fits the current body limits. The large submitted workflow
and the existing full monitor and artifact responses still exceed them.
Before selecting the port, qualify a transport with sufficient bounds or
agree on compatible submission and response handling for existing clients. For the port acceptance, run both
modes, verify both authorization roles, process runs independently of the
HTTP handler, and compare typed SDK behavior against the
[operation inventory](mcp-parity.md). PipeServe application and
installed-client interoperability remain unverified.
