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
reads TLS trust and client credentials when supplied. The Linux Go suite
exercises the small, maximum-payload, and preview-bounded modes against a
disposable DockPipe service when Python 3 is available. The full tool inventory
is paginated, and the wire fixture checks that every discovery page stays
within the response budget. The bearer credentials authorize each request.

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
python3 workflows/ci/core/assets/scripts/mcp_contract.py http://127.0.0.1:PORT --preview-bounds
```

The preview-bounded mode checks the same approval, reconnect, cancellation,
and artifact lifecycle under the 16 KiB request and 64 KiB response ceilings.
It uses a 15 KiB source, job summaries, and 16 KiB artifact chunks to reconstruct
the 256 KiB artifact. The maximum-payload mode exercises existing clients'
16 KiB source submissions and full artifact reads. Use
`--require-discovery-pagination` when qualifying a host with enough tools
to span multiple `tools/list` pages.

For a private HTTPS candidate, supply its fixture CA with `--ca-file` and
its granted test leaf with `--client-cert` and `--client-key` if it requires
mTLS. Keep both authorization roles distinct. Capture the emitted JSON with
the host revision and enabled capabilities. The JSON includes operation sizes
and omits request bodies, response bodies, run IDs and credentials.

## Go baseline and PipeServe limits

The current Go qualification exposed 107 tools over five discovery pages. The
preview-bounded run measured a largest request of 15,512 bytes and a largest
response of 43,974 bytes. The maximum-payload run still measured 16,536 request
bytes and 701,271 response bytes at its peaks.


The small and maximum-payload modes passed on Linux against DockPipe Go commit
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
The existing TLS echo fixture uses `/mcp` as a URL.
[PipeServe transport contract](https://github.com/Dockpipe-Industries/pipeserve/blob/2cd0de087bd585ad0cdd62b09f3cb4f0c0ecdd06/README.md#supported-http-subset-and-bounds)

## DockPipe route adapter

The [DockPipe PipeLang router](../../src/lib/mcp-pipeserve/src/Router.pipe)
classifies the public MCP entry point and versioned REST routes into typed
operations and authorization roles. The C++ adapter implements PipeServe's
`IHttpApplication` port. DockPipe checks the configured HTTPS authority
and any Origin header. It checks caller and operator bearer credentials
against the route's PipeLang policy. The dispatcher receives the typed
operation, admitted role, peer fingerprint, raw resource and query, and
request with the bearer header removed. The PipeLang decoder uses the
installed SDK JSON reader for REST workflow validation, approval, run
admission, and environment apply requests. It rejects malformed fields
before dispatch and supplies the typed values on success. The transition
backend preserves the Go decoder behavior for legacy duplicate or non-ASCII
field names. For a canonical stateless Streamable HTTP request,
workflow validation, revision and plan reads, approval status, run listing,
start, status, event reads, and cancellation decode in PipeLang and use
their versioned REST routes. Broker status, live logs, broker cancellation,
artifact manifests, and bounded artifact reads use the corresponding REST
capabilities. The CLI command guide, command revision preparation, and
approved command start use the same versioned REST SDK routes. Before
preparing or starting via a CLI tool, the adapter checks the running
listener's command guide route for CLI enablement. The adapter preserves
JSON-RPC IDs, revision and run identities, event cursors, artifact paths
and offsets, validation diagnostics, and REST failure messages. If a start
reply is unavailable, retry with the same idempotency key to reconcile
admission. Use the known run ID to check an uncertain cancellation.

The adapter reads the exact live contract for other registered capabilities
and forwards their original JSON arguments to REST. Browser viewport reads
and resizes also use this path because their responses contain dimensions or
a bounded error message. Browser captures and desktop frames use the Go MCP
handler for image result framing and remain subject to PipeServe's 64 KiB
HTTP response ceiling. A generic call
that loses its reply returns a tool error without replaying the operation.
The retained-run service owns workflow validation, authorization of a
revision to run, and execution.

Build and test the adapter against explicit installed PipeLang SDK and
PipeServe prefixes and the OpenSSL Crypto development files. The adapter
uses OpenSSL for SHA-256 and fixed-length digest comparison. PipeServe
owns the choice of TLS transport.

```sh
cmake -S src/lib/mcp-pipeserve -B /absolute/dockpipe-route-build \
  -D PIPELANG_SDK_PREFIX=/absolute/pipelang-sdk \
  -D PIPELANG_SDK_MANIFEST_SHA256="$pipelang_sdk_manifest_sha256" \
  -D PIPESERVE_PREFIX=/absolute/pipeserve
cmake --build /absolute/dockpipe-route-build
ctest --test-dir /absolute/dockpipe-route-build --output-on-failure
```

The test runs the generated route model against the REST inventory's request
forms and passes framed MCP and approval requests through the actual PipeServe
connection and HTTP parser with a fixture transport. It verifies parsed peer
identity and request body handoff, verifies the caller and operator roles,
and checks that invalid credentials, a different Origin or Host, or an
ungranted transport peer stop before dispatch.

## Transition host

Build with `-D DOCKPIPE_MCP_BUILD_TRANSITION_HOST=ON` and the libcurl
development files to enable the opt-in Linux transition executable. Its
public listener uses PipeServe mTLS, the PipeLang router, and DockPipe
bearer authorization. The dispatch port forwards admitted calls to a
single existing DockPipe runtime bound to IPv4 loopback. The Go runtime
owns MCP operation handlers, approval, workflow execution, monitor
jobs, and retained state during this stage. The bridge sets the trusted
backend credential for the admitted role and forwards the MCP protocol
headers. Its upstream destination is fixed at startup. Redirects and
proxy discovery are disabled.

The integration runner starts both listeners once, creates disposable
certificate and bearer identities, and runs the small and preview-bounded
wire fixtures against the public HTTPS address. It also exercises a
reviewed `--version` invocation through CLI preparation and approval,
then checks its signed monitor result from a new client. It also compares
a staged package revision prepared through MCP and REST, replaces an installed
resolver, and retrieves the reviewed resolver script's output through a second
client. The fixture verifies parity for a scoped file read and checks the
advertised browser image field. With `--chromium /absolute/installed/chromium`, the
runner starts a disposable local page and uses the embedded browser grant to
compare viewport resize and read over MCP and REST. It verifies that a real
capture arrives as MCP PNG content without duplicating the image in structured
metadata. A second client discovers the authorized browser through the MCP
and REST session lists, then uses a semantic snapshot to activate a control.
The first client observes the changed page.
The fixture also reconstructs the large capture byte-for-byte through
`capture-export` and bounded `capture-read` calls over mTLS. It starts
readback through MCP and continues across REST using the same digest.
The runtime starts its embedded broker without broker flags.

```sh
python3 workflows/ci/core/assets/scripts/mcp_transition_contract.py \
  --dockpipe /absolute/dockpipe \
  --host /absolute/dockpipe-route-build/dockpipe_mcp_transition_host
```

On Linux, the runner passed both modes over the OpenSSL mTLS listener and
verified that a client without a certificate could not connect. It discovered
104 tools in five pages. The preview-bounded run measured a largest request
of 15,512 bytes and a largest response of 43,974 bytes. Reuse the same fixture
to qualify the PipeLang dispatcher and retained-run implementation when they
replace the Go backend.

The small and preview-bounded fixtures fit the current body limits. Maximum-size
inline workflow submissions and the full monitor and artifact responses exceed them.
Before selecting the port, qualify a transport with sufficient bounds or
agree on compatible submission and response handling for existing clients. For port acceptance, run all three modes, verify both authorization roles, process runs independently of the
HTTP handler, and compare typed SDK behavior against the
[operation inventory](mcp-parity.md). The native PipeLang dispatcher and installed-client interoperability remain open.

Pass `--require-full-browser-media` with `--chromium` to qualify the
single-response `capture` operation above the preview limit. A deterministic local canvas produces a PNG
whose bytes and metadata must agree across loopback REST, mTLS REST and
mTLS MCP. With the current PipeServe release, loopback REST returned
1,100,956 bytes for an 825,648-byte PNG, and both mTLS endpoints returned
HTTP 502. The response also exceeds the installed PipeLang SDK's 1 MiB
single-buffer limit. Full media parity requires a transport that can carry
the existing response envelope across multiple buffers while preserving the
same REST and MCP responses. The owning projects already track the shared
transport work in [PipeServe #9](https://github.com/Dockpipe-Industries/pipeserve/issues/9)
and the [PipeLang SDK byte-stream contract](https://github.com/Dockpipe-Industries/pipelang/issues/85).
DockPipe's large PNG test verifies the application contract once those
streaming primitives are available.

### Native desktop frame fixture

`TestMCPDesktopViewerProviderChannel` uses a signed broker and encrypted
provider fixture to check a PNG larger than the preview response limit. Set
`DOCKPIPE_TEST_DESKTOP_MCP_CLI` to the built DockPipe executable. To also run
the export and reads through PipeServe, set `DOCKPIPE_TEST_DESKTOP_PIPESERVE_HOST`
to the built transition host and `DOCKPIPE_TEST_DESKTOP_PIPESERVE_CERTIFICATES`
to a disposable directory containing the fixture CA, server certificate and
key, and client certificate and key. The existing transition runner's
`create_certificates` helper generates that layout. The test compares the
reassembled PNG with the original loopback snapshot and verifies digest
mismatch and closure denial.
