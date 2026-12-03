#!/usr/bin/env python3
"""Exercise DockPipe's public MCP/REST contract on an isolated fixture host."""

import argparse
import base64
import hashlib
import json
import os
import secrets
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request

PROTOCOL_VERSION = "2025-11-25"
MAX_RESPONSE_BYTES = 10 << 20
FIXTURE_YAML = """name: transport-contract
steps:
  - kind: host
    cmd: |
      sleep 4
      printf 'dockpipe-transport-contract\\n'
"""
MARKER = "dockpipe-transport-contract\n"
CANCELLABLE_YAML = """name: transport-cancellation
steps:
  - kind: host
    cmd: |
      printf 'dockpipe-cancellation-started\\n'
      sleep 25
      printf 'dockpipe-cancellation-missed\\n'
"""
CANCEL_READY = b"dockpipe-cancellation-started\n"
CANCEL_MISSED = "dockpipe-cancellation-missed"
LARGE_SOURCE_BYTES = 16 << 10
LARGE_ARTIFACT_BYTES = 256 << 10
PORTABLE_ARTIFACT_CHUNK_BYTES = 16 << 10
PORTABLE_SOURCE_BYTES = 15 << 10
PIPESERVE_REQUEST_BYTES = 16 << 10
PIPESERVE_RESPONSE_BYTES = 64 << 10
ARTIFACT_PATH = "wire.bin"


class ContractFailure(Exception):
    """A request failed the public contract."""


def require(condition, message):
    if not condition:
        raise ContractFailure(message)


class ServiceClient:
    def __init__(self, base_url, bearer, tls_context, measurements, preview_bounds):
        self.base_url = base_url.rstrip("/")
        self.bearer = bearer
        self.measurements = measurements
        self.preview_bounds = preview_bounds
        self.protocol = None
        self.session_id = None
        self.request_id = 0
        self.opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}),
            urllib.request.HTTPSHandler(context=tls_context),
            RejectRedirects(),
        )

    def request(self, method, path, label, body=None, expected_status=200):
        encoded = None
        if body is not None:
            encoded = json.dumps(body, separators=(",", ":")).encode()
        if self.preview_bounds:
            require(len(encoded or b"") <= PIPESERVE_REQUEST_BYTES, f"{label} exceeded the preview request limit")
        headers = {"Authorization": f"Bearer {self.bearer}"}
        if encoded is not None:
            headers["Content-Type"] = "application/json"
        if path == "/mcp":
            headers["Accept"] = "application/json, text/event-stream"
            if self.protocol:
                headers["MCP-Protocol-Version"] = self.protocol
            if self.session_id:
                headers["Mcp-Session-Id"] = self.session_id
        request = urllib.request.Request(
            self.base_url + path, encoded, headers, method=method
        )
        try:
            response = self.opener.open(request, timeout=8)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            require(response.status == expected_status, f"{label} returned HTTP {response.status}, expected {expected_status}")
            payload = response.read(MAX_RESPONSE_BYTES + 1)
            require(len(payload) <= MAX_RESPONSE_BYTES, f"{label} exceeded the SDK response budget")
            if self.preview_bounds:
                require(len(payload) <= PIPESERVE_RESPONSE_BYTES, f"{label} exceeded the preview response limit")
            measurement = {
                "operation": label,
                "status": response.status,
                "request_body_bytes": len(encoded or b""),
                "response_body_bytes": len(payload),
                "content_type": response.headers.get_content_type(),
            }
            if label not in self.measurements or label != "MCP run status":
                self.measurements[label] = measurement
            if not payload:
                return None, response.headers
            if expected_status >= 400:
                return None, response.headers
            require(response.headers.get_content_type() == "application/json", f"{label} returned a non-JSON response")
            return json.loads(payload), response.headers

    def connect(self):
        result, headers = self.call("initialize", {
            "protocolVersion": PROTOCOL_VERSION,
            "capabilities": {},
            "clientInfo": {"name": "dockpipe-wire-contract", "version": "1"},
        })
        self.protocol = result["protocolVersion"]
        self.session_id = headers.get("Mcp-Session-Id")
        self.request("POST", "/mcp", "MCP initialized", {
            "jsonrpc": "2.0",
            "method": "notifications/initialized",
        }, expected_status=202)

    def call(self, method, parameters, label=None):
        self.request_id += 1
        document, headers = self.request("POST", "/mcp", label or method, {
            "jsonrpc": "2.0",
            "id": self.request_id,
            "method": method,
            "params": parameters,
        })
        require(document.get("id") == self.request_id and "result" in document, f"{method} returned no matching JSON-RPC result")
        return document["result"], headers

    def tool(self, name, arguments, label=None):
        result, _ = self.call("tools/call", {"name": name, "arguments": arguments}, label or name)
        require(not result.get("isError"), f"{name} returned an MCP tool error")
        require("structuredContent" in result, f"{name} returned no structured content")
        return result["structuredContent"]


class RejectRedirects(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, request, response, code, message, headers, new_url):
        return None


def expect_workflow_contract(
    endpoint, caller_token, operator_token, tls_context, exercise_large_payloads,
    preview_bounds, require_discovery_pagination,
):
    measured = {}
    first = ServiceClient(endpoint, caller_token, tls_context, measured, preview_bounds)
    operator = ServiceClient(endpoint, operator_token, tls_context, measured, preview_bounds)
    unauthorized = ServiceClient(endpoint, "fixture-invalid-bearer", tls_context, measured, preview_bounds)
    first.connect()
    names = set()
    cursor, seen_cursors = None, set()
    for page_number in range(1, 65):
        parameters = {"cursor": cursor} if cursor else {}
        label = f"MCP discovery page {page_number}"
        listed, _ = first.call("tools/list", parameters, label)
        require(measured[label]["response_body_bytes"] <= PIPESERVE_RESPONSE_BYTES, "tool discovery exceeded the preview response limit")
        for tool in listed.get("tools", []):
            require(tool["name"] not in names, "tool discovery returned a duplicate tool")
            names.add(tool["name"])
        next_cursor = listed.get("nextCursor")
        if not next_cursor:
            break
        require(next_cursor not in seen_cursors, "tool discovery repeated its cursor")
        seen_cursors.add(next_cursor)
        cursor = next_cursor
    else:
        raise ContractFailure("tool discovery exceeded 64 pages")
    if require_discovery_pagination:
        require(page_number > 1, "the selected tool inventory did not exercise discovery pagination")
    required_tools = {
        "dockpipe.workflow.validate",
        "dockpipe.workflow.run",
        "dockpipe.run.get",
        "dockpipe.run.cancel",
        "dockpipe.run.monitor.log",
        "dockpipe.run.monitor",
        "dockpipe.run.events",
        "dockpipe.approval.status",
    }
    require(required_tools <= names, "missing workflow and monitoring tools in discovery")

    invalid = first.tool("dockpipe.workflow.validate", {"yaml": "steps: ["}, "MCP invalid workflow")
    require(invalid.get("diagnostics") and not invalid.get("revision_id"), "invalid workflow was retained")
    validation_input = {"yaml": FIXTURE_YAML}
    if exercise_large_payloads or preview_bounds:
        source = FIXTURE_YAML + '      head -c 262144 /dev/zero > "$DOCKPIPE_ARTIFACT_ROOT/wire.bin"\n#'
        source_bytes = PORTABLE_SOURCE_BYTES if preview_bounds else LARGE_SOURCE_BYTES
        source += "x" * (source_bytes - len(source))
        validation_input = {"yaml": source, "artifacts": [ARTIFACT_PATH]}
    validation = first.tool("dockpipe.workflow.validate", validation_input, "MCP workflow validation")
    revision_id = validation["revision_id"]
    digest = validation["digest"]
    plan_path = "/api/v1/workflow-plans/" + urllib.parse.quote(revision_id, safe="")
    plan, _ = first.request("GET", plan_path, "REST workflow plan")
    require(plan["digest"] == digest, "workflow plan did not match the revision under review")
    recipe = {"revision_id": revision_id}
    require(first.tool("dockpipe.workflow.plan", recipe, "MCP workflow plan") == plan, "MCP and REST plans differed")
    revision, _ = first.request("GET", "/api/v1/workflow-revisions/" + revision_id, "REST reviewed revision")
    mcp_revision = first.tool("dockpipe.workflow.revision.get", recipe, "MCP reviewed revision")
    require(mcp_revision == revision and revision["yaml"] == validation_input["yaml"], "the retained review changed the submitted source")
    review_path = "/api/v1/approval-requests/" + urllib.parse.quote(revision_id, safe="")
    review_reference = {"revision_id": revision_id}
    unauthorized.request("GET", review_path, "REST unauthorized review read", expected_status=401)
    pending = first.tool("dockpipe.approval.status", review_reference, "MCP pending review")
    operator_view, _ = operator.request("GET", review_path, "REST operator review read")
    require(pending == operator_view and pending["status"] == "pending", "caller and operator disagreed on review state")
    require(pending["digest"] == digest and pending["worker"] == plan["worker"], "review did not identify the planned revision and target")
    request = {
        "revision_id": revision_id, "target": "local",
        "approval_id": "", "idempotency_key": secrets.token_hex(16),
    }
    first.request("POST", "/api/v1/runs", "REST unapproved start", request, expected_status=403)
    review = {"revision_id": revision_id, "digest": digest}
    first.request("POST", "/api/v1/approvals", "REST caller cannot approve", review, expected_status=401)
    approval, _ = operator.request("POST", "/api/v1/approvals", "REST operator approval", review, expected_status=201)
    approved, _ = first.request("GET", review_path, "REST approved review")
    require(approved["status"] == "approved", "review did not reflect operator approval")
    require("approval_id" not in approved and approval["id"] not in json.dumps(approved), "review disclosed the approval credential")
    request["approval_id"] = approval["id"]
    started = first.tool("dockpipe.workflow.run", request, "MCP start")
    require(started["status"] == "running", "workflow did not return an active run ID")
    run_id = started["id"]
    result_path = "/api/v1/runs/" + urllib.parse.quote(run_id, safe="")
    events = first.tool("dockpipe.run.events", {"run_id": run_id}, "MCP run acceptance event")
    require(events["next_after"] == 1 and not events["terminal"], "run did not publish its acceptance event")
    del first

    second = ServiceClient(endpoint, caller_token, tls_context, measured, preview_bounds)
    second.connect()
    consumed = second.tool("dockpipe.approval.status", review_reference, "MCP consumed review")
    require(consumed["status"] == "consumed" and consumed["run_id"] == run_id, "reconnected client could not reconcile approval consumption")
    active = second.tool("dockpipe.run.get", {"run_id": run_id}, "MCP run status")
    require(active["status"] == "running", "the independently connected client missed active status")
    unauthorized.request("GET", result_path, "REST unauthorized read", expected_status=401)
    retry, _ = second.request("POST", "/api/v1/runs", "REST idempotent retry", request, expected_status=202)
    require(retry["id"] == run_id, "accepted retry changed the run ID")
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        result = second.tool("dockpipe.run.get", {"run_id": run_id}, "MCP run status")
        if result["status"] == "running":
            time.sleep(0.1)
            continue
        require(result["status"] == "succeeded" and result["exit_code"] == 0, "fixture did not succeed")
        require(result.get("output") == MARKER, "fixture output differed from the contract")
        final, _ = second.request("GET", result_path, "REST retained result")
        require(final == result, "REST and MCP returned different retained results")
        rest_runs, _ = second.request("GET", "/api/v1/runs", "REST retained run list")
        mcp_runs = second.tool("dockpipe.run.list", {}, "MCP retained run list")
        require(mcp_runs == rest_runs and any(run["id"] == run_id for run in rest_runs["runs"]), "run lists did not retain the run")
        event_input = {"run_id": run_id, "after": events["next_after"]}
        event_path = f"{result_path}/events?after={events['next_after']}"
        latest_events = second.tool("dockpipe.run.events", event_input, "MCP resumed run events")
        rest_events, _ = second.request("GET", event_path, "REST resumed run events")
        require(latest_events == rest_events and latest_events["terminal"], "REST and MCP disagreed on terminal events")
        require(latest_events["next_after"] == 2 and len(latest_events["events"]) == 1, "resumed run events did not advance")
        require(latest_events["events"][0]["status"] == "succeeded", "run event did not retain the successful outcome")
        unauthorized.request("GET", event_path, "REST unauthorized run events", expected_status=401)
        check_broker_job(second, unauthorized, run_id, plan["worker"])
        if exercise_large_payloads or preview_bounds:
            check_large_artifact(second, run_id)
        check_cancellation(second, operator, unauthorized)
        return {
            "discovered_tools": len(names),
            "discovery_pages": page_number,
            "operations": list(measured.values()),
        }
    raise ContractFailure("fixture did not reach a terminal state")


def check_cancellation(client, operator, unauthorized):
    previous = set(client.measurements)
    validation = client.tool(
        "dockpipe.workflow.validate", {"yaml": CANCELLABLE_YAML}, "MCP validate cancellable workflow"
    )
    revision_id = validation["revision_id"]
    approved, _ = operator.request(
        "POST", "/api/v1/approvals", "REST approve cancellable workflow",
        {"revision_id": revision_id, "digest": validation["digest"]}, expected_status=201,
    )
    start = {
        "revision_id": revision_id, "target": "local",
        "approval_id": approved["id"], "idempotency_key": secrets.token_hex(16),
    }
    accepted, _ = client.request(
        "POST", "/api/v1/runs", "REST start cancellable workflow", start, expected_status=202,
    )
    require(accepted["status"] == "running", "cancellable workflow was not accepted")
    run_id = accepted["id"]
    reference = {"run_id": run_id}
    run_path = "/api/v1/runs/" + urllib.parse.quote(run_id, safe="")
    cancel_path = run_path + "/cancel"

    # Wait for evidence from the executing worker, so the fixture exercises
    # cancellation of a running step as well as reconciliation of the run ID.
    deadline = time.monotonic() + 8
    while time.monotonic() < deadline:
        live = client.tool("dockpipe.run.monitor.log", reference, "MCP cancellable workflow live log")["result"]
        require(live["id"] == run_id, "live output changed the cancellable run identity")
        decoded = base64.b64decode(live["log"].get("data", ""), validate=True)
        if live["status"] == "running" and CANCEL_READY in decoded:
            break
        time.sleep(0.1)
    else:
        raise ContractFailure("the worker did not report an active cancellable step")

    unauthorized.request("POST", cancel_path, "REST unauthorized cancellation", expected_status=401)
    active, _ = client.request("GET", run_path, "REST cancellable run before cancellation")
    require(active["status"] == "running" and not active.get("cancel_requested"), "unauthorized cancellation affected the run")
    requested = client.tool("dockpipe.run.cancel", reference, "MCP request cancellation")
    require(requested["id"] == run_id and requested.get("cancel_requested"), "MCP did not record cancellation")
    retried, _ = client.request("POST", cancel_path, "REST repeat cancellation", expected_status=202)
    require(retried["id"] == run_id and retried.get("cancel_requested"), "REST retry changed cancellation identity")

    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        result = client.tool("dockpipe.run.get", reference, "MCP cancelled run status")
        if result["status"] != "running":
            break
        time.sleep(0.1)
    else:
        raise ContractFailure("cancelled workflow did not settle")
    retained, _ = client.request("GET", run_path, "REST retained cancelled run")
    require(
        result == retained and result["status"] == "cancelled" and result.get("cancel_requested"),
        "REST and MCP did not retain the same cancelled run",
    )
    require(result.get("finished_at") and CANCEL_MISSED not in result.get("output", ""), "cancelled step reached its final command")

    event_reference = dict(reference, after=1)
    resumed = client.tool("dockpipe.run.events", event_reference, "MCP resume cancellation events")
    rest_events, _ = client.request("GET", run_path + "/events?after=1", "REST resume cancellation events")
    require(resumed == rest_events and resumed["terminal"] and resumed["next_after"] == 3, "cancellation cursor did not reconcile")
    events = resumed["events"]
    expected = [(2, "cancellation_requested"), (3, "finished")]
    require([(event["sequence"], event["type"]) for event in events] == expected, "cancellation was recorded more than once or out of order")
    require(events[-1]["status"] == "cancelled", "the final lifecycle event lost the cancellation")

    summary = client.tool("dockpipe.run.monitor", dict(reference, summary=True), "MCP cancelled broker summary")["result"]
    require(summary["id"] == run_id and summary["status"] == "cancelled", "broker disagreed with the cancelled run")
    for label in client.measurements.keys() - previous:
        receipt = client.measurements[label]
        require(receipt["request_body_bytes"] <= PIPESERVE_REQUEST_BYTES, f"{label} exceeded the preview request limit")
        require(receipt["response_body_bytes"] <= PIPESERVE_RESPONSE_BYTES, f"{label} exceeded the preview response limit")


def check_broker_job(client, unauthorized, run_id, worker):
    name = "dockpipe.run.monitor"
    path = f"/api/v1/capabilities/{name}"
    reference = {"run_id": run_id}
    unauthorized.request(
        "POST", path, "REST unauthorized broker job read", reference, expected_status=401
    )
    summary_request = dict(reference, summary=True)
    summary = client.tool(name, summary_request, "MCP broker job summary")["result"]
    rest_summary, _ = client.request("POST", path, "REST broker job summary", summary_request)
    require(summary == rest_summary and summary["id"] == run_id, "broker job did not use the public run ID")
    target = {field: worker[field] for field in ("node", "fingerprint", "generation")}
    require(all(target.values()) and summary["target"] == target, "broker job target differed from the reviewed worker")
    require(summary.get("root", "") == worker.get("root", ""), "broker job differed from the reviewed root")
    require(summary.get("requested_by") and summary.get("bundle_hash"), "broker job omitted signed submission identity")
    require(summary["status"] == "success", "broker reported a different run outcome")
    require(not summary["result"]["log"] and "artifacts" not in summary["result"], "broker summary included logs or artifacts")

    if not client.preview_bounds:
        job = client.tool(name, reference, "MCP broker job")["result"]
        rest, _ = client.request("POST", path, "REST broker job", reference)
        require(rest == job and job["result"]["log"] == MARKER, "broker output differed from the retained result")
        expected = dict(job)
        expected["result"] = dict(job["result"], log="")
        expected["result"].pop("artifacts", None)
        require(summary == expected, "broker summary changed job identity or outcome")


def check_large_artifact(client, run_id):
    reference = {"id": run_id, "path": ARTIFACT_PATH}
    manifest, _ = client.request(
        "POST", "/api/v1/capabilities/dockpipe.run.artifacts.list",
        "REST artifact manifest", {"id": run_id},
    )
    mcp_manifest = client.tool(
        "dockpipe.run.artifacts.list", {"id": run_id}, "MCP artifact manifest",
    )["result"]
    require(mcp_manifest == manifest, "REST and MCP artifact manifests differed")
    require(len(manifest) == 1 and manifest[0]["size"] == LARGE_ARTIFACT_BYTES, "fixture artifact size changed")
    expected = hashlib.sha256(bytes(LARGE_ARTIFACT_BYTES)).hexdigest()
    require(expected == manifest[0]["sha256"], "fixture artifact manifest digest changed")
    if not client.preview_bounds:
        rest, _ = client.request(
            "POST", "/api/v1/capabilities/dockpipe.run.artifacts.read",
            "REST artifact read", reference,
        )
        mcp = client.tool("dockpipe.run.artifacts.read", reference, "MCP artifact read")["result"]
        require(rest == mcp and rest["done"], "REST and MCP artifact results differed")
        payload = base64.b64decode(rest["data"], validate=True)
        require(hashlib.sha256(payload).hexdigest() == expected, "fixture artifact content changed")

    digest = hashlib.sha256()
    for offset in range(0, LARGE_ARTIFACT_BYTES, PORTABLE_ARTIFACT_CHUNK_BYTES):
        end = offset + PORTABLE_ARTIFACT_CHUNK_BYTES
        page_request = dict(reference, offset=offset, limit=PORTABLE_ARTIFACT_CHUNK_BYTES)
        page_label = f"portable artifact chunk at {offset}"
        rest_page, _ = client.request(
            "POST", "/api/v1/capabilities/dockpipe.run.artifacts.read",
            "REST " + page_label, page_request,
        )
        mcp_page = client.tool("dockpipe.run.artifacts.read", page_request, "MCP " + page_label)["result"]
        require(rest_page == mcp_page, "REST and MCP artifact pages differed")
        require(rest_page["offset"] == offset and rest_page["next_offset"] == end, "artifact cursor did not advance")
        require(rest_page["done"] == (end == LARGE_ARTIFACT_BYTES), "artifact page had unexpected completion state")
        chunk = base64.b64decode(rest_page["data"], validate=True)
        require(len(chunk) == PORTABLE_ARTIFACT_CHUNK_BYTES, "artifact page had unexpected byte length")
        digest.update(chunk)
    require(digest.hexdigest() == expected, "bounded reads did not reconstruct the artifact")
    for label, receipt in client.measurements.items():
        if "portable artifact chunk" in label or "broker job summary" in label:
            require(receipt["response_body_bytes"] <= PIPESERVE_RESPONSE_BYTES, f"{label} exceeded the preview response limit")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("endpoint", help="fixture host origin")
    payload_mode = parser.add_mutually_exclusive_group()
    payload_mode.add_argument("--exercise-large-payloads", action="store_true", help="include a maximum-sized inline source and a full artifact chunk")
    payload_mode.add_argument("--preview-bounds", action="store_true", help="check every request and response against PipeServe preview body limits")
    parser.add_argument("--require-discovery-pagination", action="store_true", help="require multiple tool discovery pages")
    parser.add_argument("--ca-file")
    parser.add_argument("--client-cert")
    parser.add_argument("--client-key")
    args = parser.parse_args()
    endpoint = urllib.parse.urlsplit(args.endpoint)
    if endpoint.scheme not in {"http", "https"} or not endpoint.hostname or endpoint.username or endpoint.password or endpoint.query or endpoint.fragment or endpoint.path not in {"", "/"}:
        parser.error("endpoint must be an HTTP origin without a path or credentials")
    if endpoint.scheme == "http" and endpoint.hostname not in {"localhost", "127.0.0.1", "::1"}:
        parser.error("unencrypted tests are restricted to loopback")
    if bool(args.client_cert) != bool(args.client_key):
        parser.error("mTLS requires both a client certificate and a private key")
    tls_context = ssl.create_default_context(cafile=args.ca_file)
    if args.client_cert:
        tls_context.load_cert_chain(args.client_cert, args.client_key)
    try:
        result = expect_workflow_contract(
            args.endpoint,
            os.environ["DOCKPIPE_MCP_TOKEN"],
            os.environ["DOCKPIPE_MCP_OPERATOR_TOKEN"],
            tls_context,
            args.exercise_large_payloads,
            args.preview_bounds,
            args.require_discovery_pagination,
        )
    except (ContractFailure, KeyError, ValueError, OSError) as error:
        parser.exit(1, f"contract failed: {error}\n")
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
