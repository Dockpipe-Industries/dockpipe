# Desktop host, package, and delivery port stories

These drafts are part of [TASK-060](overview.md). Use the [module plan](module-plan.md) for cutover gates and staging defect timing.

## MIG-701 — Port Desktop composition and native window behavior

- **Outcome.** The bootstrap and shell compose independently executable PipeLang applications through Dockpipe’s Qt integration. Qt owns the native window and widget lifecycle. The public host contract carries route, view lifecycle, theme, focus, and context so the same views can ship and launch independently.
- **Before porting.** Qualify the Windows resize cursor repair from staging issue 8. Preserve the existing native resize behavior behind its adapter.
- **Acceptance.** Launch the same Qt-backed Git view standalone and embedded through Dockpipe with identical service behavior. Switch views during slow initialization without blocking input or discarding app state. Verify edges and corners at 100% and 150% scaling, normal cursor restoration, maximize, and full-screen behavior on installed Windows. Preserve platform menus, translations, keyboard navigation, and accessibility during rollout.

## MIG-702 — Port Notifications and app-wide activity events

- **Outcome.** Local and federated apps emit bounded, typed operation or incident events through their public interfaces. A standalone view can show its own events. Desktop aggregates events using their source identity, user-facing status, and recovery action.
- **Dependencies.** MIG-701 host integration and the first language and execution event producers in MIG-507 and MIG-608.
- **Acceptance.** Demonstrate one incident for a language provider failure, ordinary startup without warning, deduplication across reconnect, and recovery when the event source is no longer open. Keep logs separately available and keep notifications scoped to authorized contexts. Covers staging issue 3.

## MIG-703 — Port settings, preferences, and shared dialogs

- **Outcome.** Introduce typed settings and versioned migration for app and host preferences. Keep operating-system authority settings a separate adapter-backed scope. Use reusable dialogs for confirmations and lock status with accessible layout, focus, and localization.
- **Before porting.** Fix or verify the cross-platform unlock prompt layout from staging issue 13 with MIG-604. Port the verified behavior as a fixture.
- **Acceptance.** Open existing settings and round-trip theme, language, window, path, and application preferences. Test apply, cancel, corrupt data, rollback, keyboard focus, long translated text, larger text, display scaling, and small windows. The full unlock status and actions remain accessible.

## MIG-704 — Adapt operating-system permissions and local application discovery

- **Outcome.** Keep capture, accessibility, window APIs, and local app discovery in audited platform adapters. PipeView renders normalized permission and availability states with native actions delegated to the host.
- **During the port.** Correct the macOS permissions card from staging issue 6. Preserve the distinction between an installed local provider, requested permission, and an actually authorized capability.
- **Acceptance.** Check both themes and all permission rows on installed macOS. Exercise Request access, Open System Settings, return-to-app refresh, and OS-required restart messaging. Validate disabled and unsupported states on other platforms without displaying controls that cannot work.

## MIG-705 — Port the Packages and Apps catalog surfaces

- **Outcome.** A Packages app owns catalog browsing, trust and version presentation, plan/review, install, update, remove, and provider discovery. Keep installed package state, resolver invocation, dependency lifecycle, and commit/rollback in the existing core.
- **Boundary.** An authorized remote package operation is an explicit request to an owning host with its own grants. Package actions cannot inherit workflow execution or host administration permission from catalog access.
- **Acceptance.** Use a pinned fixture to browse, review, install, update, inspect dependencies, and remove through the same CLI and app contracts. Preserve data across an interrupted update and recovery. Check package trust failure, absent or incompatible SDK support, and independent installation state on two targets. [Package model](../../../packages/package-model.md)

## MIG-706 — Preserve and evolve the published host SDK

- **Outcome.** Offer a versioned host SDK for embedding public app views, routes, and capabilities while retaining existing package-contributed pages, native worker/display adapters, and host API contracts during the transition.
- **Dependencies.** MIG-701 composition, the public network SDK for federated services, and existing [native worker SDK](../../../packages/native-worker-sdk.md) compatibility.
- **Acceptance.** Build a first-party view and a separate consumer against the same pinned published SDK without sibling source dependencies. Test supported old and new packages, absent provider capability, refused incompatible API version, unload and session cleanup, and isolated embedded contexts.

## MIG-707 — Protect the installer and updater cutover

- **Separate release repair.** Reproduce staging issue 7 with installed Homebrew builds. Trace the GitHub credential request, identify both application bundle or index paths and signatures, and separate signer-change behavior from filesystem permission prompts. Keep package-manager ownership and signing decisions with the release and [self-update owners](../dockpipe-self-update/overview.md).
- **Acceptance.** On clean install and upgrade, verify anonymous retrieval of public artifacts, the version and identity of the launched bundle, and one correct package-manager-owned entry. Preserve independently installed builds and explain any OS-required permission transition. Qualify coherent CLI, GUI, worker, and broker upgrades and interrupted replacement on native platforms before retiring an old entrypoint.

## MIG-708 — Carry qualification through every module cutover

- **Outcome.** Keep test-only composition isolated from ordinary builds. Run shared contract, migration, performance, and native installed-build checks as part of each module’s review, including standalone, embedded, and federated entry points where applicable.
- **Dependencies.** MIG-101/102 baseline, native provider and installer evidence, and the [network conformance plan](../open-federated-application-network/overview.md).
- **Acceptance.** Record versions, OS and host roles, fixture types, user-visible outcomes, and open gaps in the owning task. Verify the reference Git app end to end, later modules against their saved data and grants, and cross-version and rollback paths. Keep production identities and routing outside the test fixtures. Keep failures such as missing native Windows evidence distinct from simulated or cross-build passes.
