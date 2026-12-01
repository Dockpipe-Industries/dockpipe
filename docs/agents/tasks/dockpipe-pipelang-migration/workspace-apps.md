# Workspace application port stories

These drafts are part of [TASK-060](overview.md). Use the [module plan](module-plan.md) for authorization, deployment modes, and defect timing.

## MIG-501 — Open and review a repository in the federated Git app

- **Outcome.** Open a local repository in standalone PipeView, embed the same app in Dockpipe, or select an authorized remote repository through PNP. The host that owns the repo serves typed status, history, changes, diff, and branch data. The client renders it.
- **Boundary.** PipeLang owns review state and application behavior. Wrap the existing workspace Git adapter and its runtime session contracts. Keep Git subprocesses, credential providers, filesystem reads, and repository locking on the repository owner. The broker only handles authorization and routing. Preserve exact reviewed snapshot and file identity. [Git runtime sessions](../../../runtime/git-runtime-sessions.md)
- **Dependencies.** NET-201, the read-only public SDK slice, MIG-601 workspace identity, and MIG-604 policy. Begin offline with the native adapter. Federation waits for those contracts.
- **Acceptance.** Run the same read-only fixture through all three modes on one local and one remote repository. Confirm history, staging state, rename paths, binary files, large diffs, progressive loading, and cancellation. A forged or revoked repo reference cannot read another root. Close and reopen the app without losing the selected repo and review context. Record cold/warm timings from staging issue 10.

## MIG-502 — Apply reviewed Git changes on the repository owner

- **Outcome.** Stage, unstage, commit, discard, and use the existing branch, stash, conflict, sync, and publish actions through an authorized Git app session.
- **Boundary.** Require the current captured review where existing actions depend on one. Preserve read, write, and publish as distinct grants. Keep fetch/pull/push credential exchanges and protected branch policy in the host runtime. Use explicit operation identity and typed outcomes for conflicts, stale review, cancellation, and uncertain results. A lost reply triggers status lookup and reconciliation rather than an automatic second write.
- **Dependencies.** MIG-501 and the authorization and operation contracts in MIG-604 and MIG-608.
- **Acceptance.** Change the repo after review and verify the mutation is refused. Prove read-only users cannot write and write-only approval cannot publish. Exercise staged and unstaged changes, conflict continuation/abort, exact-target retention during group failover, and repeat/lost reply across a broker reconnect.

## MIG-503 — Keep Git responsive while loading and comparing changes

- **Before porting.** Qualify the existing non-blocking Unstaged Files repair and profile the native Windows delay in staging issues 9–10. Capture input handling, CLI startup, snapshot validation, patch generation, and render time separately. Repair demonstrated current regressions in the current owner.
- **During the port.** Move I/O off the presentation thread and use cancellable, latest-selection-wins reads. Share an exact validated snapshot where reuse is safe. Keep mutation review checks intact.
- **Acceptance.** Compare the same small and large change lists on matching Windows builds, cold and warm, using the triage measurement fixture. Scroll and switch rapidly while reads are slow. Stale results never replace the current diff. The migrated path meets the measured input and click-to-diff budgets set from the baseline.

## MIG-504 — Browse and edit a workspace through the Files app

- **Outcome.** Use one typed Files service for local and remote browse, read, create, edit, rename, and delete. Support standalone and embedded presentations, with authorized federation to the filesystem owner.
- **Boundary.** Root-relative operations resolve against an explicit granted root on the owner. Carry revision identity for writes and edits. The file service owns canonical path checks, conflict detection, and atomic publication. Browser, Git, and language tools consume their own scoped contracts.
- **Dependencies.** MIG-601 and MIG-604. Reuse the existing remote feature and local filesystem adapters until cutover.
- **Acceptance.** Save, refresh, rename, and reopen on both paths. Detect external modification before saving. Test unauthorized roots, path traversal and link escapes, disconnect after write, and same-name files in two machines. Preserve unsaved buffers during target switching.

## MIG-505 — Port the editor workspace, tabs, and split layout

- **During the port.** Use one editor state model for empty views, open tabs, active panes, splits, and dirty indicators. Fix staging issue 4 in the new layout and preserve existing navigation, undo, and file-type behavior.
- **Dependencies.** MIG-504 and the host widget contract in MIG-701.
- **Acceptance.** The first document fills the area below the toolbar. Empty and last-close states fit. Both explicit split directions remain available, and unsaved edits stay tied to their document reference through layout changes. Check the installed macOS build at normal and constrained window sizes.

## MIG-506 — Provide PipeLang language features for local and remote documents

- **During the port.** Use a workspace-scoped document service with an exact host, granted root, document identity, and revision. Keep analyzer execution on a trusted provider with the imports and permissions for that workspace. Use the public PipeLang language API or its existing server adapter. Track SDK/compiler gaps with the [owning editor and language contracts](../../../packages/editor-extensions.md).
- **Dependencies.** MIG-504, MIG-604, and qualified installed language tooling.
- **Acceptance.** Staging issue 5 is covered by hover and diagnostics after unsaved edits, import resolution, stale response suppression, same-name files on separate hosts, and permission revocation. Test on both local and remote workspaces with the installed distribution. Verify that no document or dependency outside the allowed root becomes visible.

## MIG-507 — Route language service failures to Notifications

- **During the port.** Publish a typed failed-start or unexpected-disconnect event with recovery context. Leave the editor usable and show configuration and retry in their owning surfaces. Quiet startup and plain-text editing produce no failure entry.
- **Dependencies.** MIG-506 and MIG-702.
- **Acceptance.** Reproduce staging issue 3, then check a failed start, dropped live session, repeated failure, retry, and successful reconnect. One useful notification is visible per incident. Raw process logs remain behind details.

## MIG-508 — Compose dashboards from independently owned apps

- **Outcome.** Persist dashboard layouts, widget references, pinned or inherited contexts, and user preferences in the Dashboard app. Embed existing Git, Files, workflows, terminal, and monitoring views through the host SDK.
- **Dependencies.** MIG-701, MIG-706, and each embedded service port. Use compatibility surfaces during migration.
- **Acceptance.** Restore an existing dashboard from saved data, switch context with dirty widgets, and show unavailable providers without hiding or clearing their saved widgets. Two panels can target distinct roots without sharing drafts, credentials, or session authority.

## MIG-509 — Separate workspace graph reading, layout, and presentation

- **Outcome.** Run graph discovery against a granted root on its owner. Offer bounded typed graph snapshots. Keep presentation layout and user preferences in the graph app so views can embed it without adopting its provider internals.
- **Dependencies.** MIG-504 root contract and MIG-701 host composition.
- **Acceptance.** Use the same fixture for standalone, embedded, and federated graph data. Exercise an empty workspace, cyclic and large graphs, cancellation, and switching targets while old results are in flight. Confirm sensitive or ungranted paths stay out of the graph.
