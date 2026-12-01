# Dockpipe-to-PipeLang module plan

**Status.** Local app story drafts under TASK-060. The companion [core and CLI plan](core-and-cli.md) covers the rest of the product. Source names below identify current ownership. The service names and sequence are proposals. The [current shell architecture](../../../../src/dockpipe-app/ARCHITECTURE.md) and [network epic](../open-federated-application-network/overview.md) remain the starting references.

## Application and protocol boundary

Each application owns its typed operations, domain decisions, and persistence. Qt remains the UI toolkit, with PipeLang views running through Dockpipe’s Qt integration both standalone and embedded. Both views use the same public service contract, with an in-process transport available offline. A federated caller uses the same contract over PNP. The broker verifies identity, finds the service, and enforces applicable policy. The resource-owning process performs the operation and enforces local grants. Desktop hosts the views and supplies shared navigation and lifecycle. It does not become the implementation of those services.

Use typed service references that carry the selected provider identity, resource ID, and lifetime. Keep credentials behind the host’s authorization boundary. Negotiate service versions and capabilities. Return typed outcomes for cancellation, stale reviews, expired grants, and uncertain mutation results. Capture the concrete worker and root on submission or session open. Revalidation can refuse new work, while existing work retains its captured target. Never retry an uncertain mutation on a replacement worker.

Use standalone, embedded, and federated contract fixtures where the operation supports each deployment model. Some surfaces, such as window chrome and trusted local security prompts, remain host-local adapters. Server-side features use public business operations. They do not remote the view or expose arbitrary host commands. Keep existing Go services, native providers, and external SDKs in place at migration seams until the replacement has parity, qualified native behavior, and rollback.

## Source coverage and module plan

| Current source area under `src/dockpipe-app/src` | Port scope and story range |
| --- | --- |
| `git` | Public Git app, review safety, repo session lifecycle, and Windows responsiveness. MIG-501–503. |
| `files` | Files app and PipeLang document intelligence with separate root-safe services. MIG-504–507. |
| `dashboards`, `workspace-graph` | Dashboard composition and graph apps with independent data ownership. MIG-508–509. |
| `environments`, `remote` | Environments, shared workspace routing, pairing, authorization, and worker lifecycle. MIG-601–605. |
| `workflows`, `catalog`, `execution` | Workflow Studio, catalog, and execution apps with separate ownership. MIG-606–608. |
| `browser`, `terminal`, `native-desktop` | Native views over scoped network and session services. MIG-609–612. |
| `observability` | Container controls and monitoring with independent grants and resource identities. MIG-613–614. |
| `bootstrap`, `shell`, `shared-ui` | App host, navigation, notifications, settings, and platform presentation adapters. MIG-701–704. |
| `packages`, `host-sdk` | Package app and SDK compatibility, update and install path. MIG-705–707. |
| `qualification` | Installed-product proof and release gates. MIG-708. |

## Order and cutover gates

1. Capture current installed behavior, defect evidence, supported entry points, and hot-path baselines. Prioritize the before-port issues below in their current owners. Preserve their test receipts when the module moves.
2. Qualify a read-only Git reference slice with the existing Git backend behind a public typed service. Exercise offline standalone use, embedded PipeView, and federated diff on a second test machine. Gate the next federation slice on contract, access, and responsiveness results.
3. Add reviewed Git mutations and Files with root-safe access. Land the minimal Environments, pairing, and access contracts needed to select and authorize those targets. Complete language-provider and shared-host slices as their platform dependencies qualify.
4. Migrate workflow authoring, catalog, execution, dashboards, and graph through the proven service seams. Sequence Browser, Terminal, Remote Desktop, Containers, and Monitoring by native-provider and access readiness. Packaging and qualification remain continuous across the sequence.
5. Switch defaults per module after the old and new paths pass shared contract fixtures, data migration tests, and native installed-build checks where applicable. If a module fails its gate, preserve the supported path and keep its follow-up linked. Validate rollback of user settings and package data as well as the UI.

## Staging defect disposition

Issue numbers refer to the [staging desktop triage](../remote-node-onboarding/staging-desktop-triage.md). **Before** means fix or verify the existing source fix on the affected installed build. **During** means the documented defect becomes acceptance for the owning slice. **Separate** means the existing owner handles it and the migration records that dependency. The triage document owns current evidence and closure. Historical Linux UI, modeled latency, and Windows cross-build results do not establish native Windows acceptance.

| Issue | Disposition | Story and gate |
| --- | --- | --- |
| 1. Disabled remote workspace picker | Before | MIG-601. Switch between two granted folders, exercise revocation and unsaved-edit handling, and confirm the contents and identity change together. |
| 2. Duplicate connection warnings, unclear roles, unfinished service update | Before for setup UX. Separate service recovery. | MIG-603, MIG-605. Verify both roles and manager identity. Diagnose the failed updater independently using the affected role and an installed build. |
| 3. PipeLang disconnect banner in Files | During | MIG-507, MIG-702. Keep ordinary startup quiet and route unexpected failure to Notifications with recovery. |
| 4. First document opens below an empty region | During | MIG-505. Verify first open, last close, viewport fill, and both intentional splits at normal macOS window sizes. |
| 5. PipeLang language features on local and remote files | During | MIG-506. Prove unsaved updates, imports and diagnostics across granted roots and same-name files on two machines. |
| 6. Inconsistent macOS permissions card | During | MIG-704. Preserve native permission actions and verify appearance and return-to-app behavior in both themes. |
| 7. Homebrew prompts, signer warning, and duplicate app entries | Separate release repair before install cutover | MIG-707. Trace credential prompt, bundle ownership, and signing independently on clean install and upgrade. |
| 8. Missing Windows resize cursor | Before | MIG-701. Verify all edges and corners at both reported scaling settings and preserve maximize and full-screen behavior. |
| 9. Windows Unstaged Files can block input | Before | MIG-503. Keep list and tree input live under slow comparisons and discard obsolete results. |
| 10. Windows change previews take three to five seconds | Before for baseline and regression fix. During for steady-state service budget. | MIG-501, MIG-503. Compare cold and warm native runs, attribute each stage, and preserve exact review validation. |
| 11. Windows Browser navigation delay | Before for native qualification of the current loading fix. During for renderer budget. | MIG-609. Measure handler, view availability, and renderer interaction separately, cold and warm. Preserve tabs and lazy startup. |
| 12. Windows OS-owned security banner and unlock gap | Before | MIG-604. Distinguish worker from broker, verify the installed authority and real Windows Hello, and cover lock, expiry, rejection, and restart. |
| 13. Unlock dialog clips on all platforms | Before | MIG-604, MIG-703. Keep the explanation and actions reachable with long text, scaling, and small windows. |

Related baseline risks stay with their existing owners. Track Windows boot worker and one-broker bidirectional proof in MIG-605, per-direction feature and folder grants in MIG-604, and native desktop clipboard and reconnect in MIG-612. Use an isolated broker and test identities for migration evidence.
