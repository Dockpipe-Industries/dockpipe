# Dockpipe MCP transport and qualification

The [dockpipe-mcp package](https://github.com/Dockpipe-Industries/dockpipe-mcp)
owns the MCP protocol, PipeServe host, and two-process acceptance fixtures.
Start Dockpipe with `dockpipe workflow serve`. The
[workflow REST API](workflow-api.md) owns authorization, approvals, execution,
monitoring, and run retention. See the
[adapter validation guide](https://github.com/Dockpipe-Industries/dockpipe-mcp/blob/dev/docs/agents/validation.md)
for the wire fixture and how to qualify the installed package.

## Historical Go baseline and PipeServe limits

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

The [operation inventory](mcp-parity.md) maps the existing MCP operations to REST.
Cross-repository acceptance covers approvals, reconnecting by run ID, cancellation,
artifact reconstruction, and discovery pagination. Transport-level full browser
capture limitations are tracked in [PipeServe #9](https://github.com/Dockpipe-Industries/pipeserve/issues/9).
