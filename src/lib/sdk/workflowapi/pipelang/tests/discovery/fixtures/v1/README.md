# Capability list reference for REST v1

Captured on Linux x64 from DockPipe revision
`d567e07fd57256b617c64b908f927875753fd767` built with the
`workflows/build/cli/config.yml` workflow and DockPipe 0.6.33.
Each file is the decoded GET response from `/api/v1/capabilities` on a
fresh loopback listener with a separate workspace, caller and operator.
No capabilities were invoked. Unauthenticated GET returned 401.

All three profiles allow submitted workflows. The empty enable list in
`empty.json` still advertises five run capabilities. The `system.json`
response adds three system operations. For `full.json`, enable CLI
invocations and use `full-profile.json` with `scoped_remote_state` set
to a fresh absolute directory outside the workspace. These are fixture
configurations. Inventory sizes are not API invariants.

The source of truth for field names is the Go client in
`src/lib/sdk/workflowapi/capability.go`. The runtime owns which operations
are enabled and the meaning of each schema. Preserve decoded nested fields,
including required inputs. Compare by capability name. Review any reference
update separately with the producer revision, profile and field changes.
Normal builds, resolver updates and tests must never regenerate these files.

Compared with the initial capture at `1aaf129c`, the default and system
profiles are unchanged. The full profile adds `profile_argv_sha256` to
`dockpipe.remote.app.start` and `binding_grant` to
`dockpipe.remote.workflow.start`. The workflow prepare and start descriptions
now explain how installed CLI arguments are bound to an approval. The
controlled full profile still exposes 115 capabilities.
