# Dockpipe GUI shell

`src/dockpipe-app` owns Dockpipe's Qt GUI shell and native host integration SDKs.
The engine and CLI remain in `src/lib` and `src/cmd`. The app calls their existing
catalog, package, workflow, Git and remote contracts; it does not implement a
second execution engine. Editor extensions belong to DorkPipe, as described in
[editor ownership](../../docs/packages/editor-extensions.md).

## Source ownership

Source is organized by feature context, then responsibility. Keep a class with
its owning context; add a layer only when there is real code for that role.

| Area | Responsibility |
| --- | --- |
| `bootstrap/composition` | Process entrypoints and Qt startup wiring. |
| `shell` | Main window composition, settings persistence, diagnostics and navigation. |
| `execution` | Saved context values, discovery, process lifecycle, activity and launch UI. |
| `catalog` | Workflow/input metadata values, CLI discovery client and selection UI. |
| `workflows` | Script-path policy and workflow editor/canvas presentation. |
| `environments` | Saved definitions, the asynchronous CLI reader, and passive runtime observations for the shared canvas and list. |
| `dashboards`, `workspace-graph` | Layout state, persistence, graph reading and views. |
| `files`, `git`, `remote` | CLI/filesystem adapters and their respective views. |
| `packages`, `host-sdk` | Package integration, native loading and published host contracts. |
| `native-desktop` | OS capture, permissions and desktop-window adapters and controls. |
| `browser`, `terminal` | External browser SDK integration and shared terminal services/views. |
| `observability`, `shared-ui` | Resource views and reusable Qt presentation primitives. |
| `qualification` | Explicit test composition; unavailable in ordinary builds. |

`domain` holds values and pure decisions. QtCore value types are supported; domain
code must not depend on widgets, process execution, network clients or stores.
`application` coordinates a feature's use cases. `infrastructure` owns processes,
filesystem persistence, CLI transport and platform APIs. `presentation` owns Qt
widgets and interaction. `integration` adapts separately released components.

Native DSM authentication and deployment live in workflow assets. Qualification
under `workflows/qualify/synology-host` established real DSM session and kernel
process identity. The production gateway under
`workflows/package/synology-desktop-spk/assets/native-host` owns DSM validation,
operator binding and browser leases; shared DSM helpers live in
`workflows/internal/synology`. The generic worker/client transport and native
machine snapshot contract remain engine-owned. DSM session handling does not
enter the GUI adapter or generic engine.

The catalog value types and their display decisions live in
`catalog/domain/WorkflowCatalogData.*`; `WorkflowCatalog` owns CLI discovery.
The compatibility client header includes the model header, while DTO-only views
include the model directly. `ContextStore` owns the existing JSON representation
and commits saves atomically. `SessionManager` owns process lifecycle and emits
one failure for each failed start, after clearing that attempt's state.

Some existing classes still combine responsibilities: session coordination and
QProcess management, settings values and their store, and large dashboard/main
window controllers. They are placed according to their actual effects, not
labelled pure domain services. Split those further when a concrete change needs
the seam; do not add pass-through interfaces or move external implementations in.

### Opening an installed display from navigation

A single-provider page may opt in by making its first surface action a
public workflow with ID field `id: open-on-navigation.<resource-id>` and
a unique `workflow_id`. Use this only for opening a display. The resource
suffix identifies an existing display to select on return. Ordinary actions,
private workflow files and multi-provider pages do not opt in.

A click or activation in the workspace rail, compact menu or View menu
requests one visible snapshot. Only after success may the page select the
matching display or request the declared workflow through its normal route.
Discovery, passive selection, background polling and startup do not launch
it. Leaving, changing the provider or workspace, or a failed refresh clears
the request. Older launchers retain the ordinary Actions menu.

After registering a window, the launching session can emit a complete
`::dockpipe-display-ready::<launch-id>` line. The active, visible page accepts
one hint for the pending launch and requests an ordinary inventory refresh.
Only the snapshot can resolve the launch. Normal polling remains available
when the hint is absent.

A display workflow that owns the window for its whole lifetime can emit
`::dockpipe-display-closed::<launch-id>` on a separate line after closing
the window and releasing its resources. The host clears a pending route only
when both the session and the launch ID match. This works while the page is
hidden. The signal never opens another window. A detached launcher must not
send this line while its window can still appear.

### Package pages and workspace tools

On a package page, **Show beside** moves the existing Terminal, Git,
Browser or Remote Desktop page into a resizable pane. Narrow layouts
stack the views vertically. **Close side view** and navigation return the
same widget to its original slot. The shell keeps its navigation indices
stable while the tool is visible. Opening a package alone creates no
terminal or browser. Tool selection stays in the host. The package gains
no access to terminal input, session data, browser contents or Git actions.
The existing target selection, access checks and Remote Desktop connection
preferences still apply.

## Adaptive presentation

Classify available content width in Qt logical pixels, including on scaled
desktops and in split-screen windows. The shared width classes follow
[Android adaptive layout guidance](https://developer.android.com/develop/ui/views/layout/use-window-size-classes)
at 600 and 840 logical units. Expanded layouts can show supporting panes next
to the main view. Medium layouts can stack them. Compact layouts should show
one pane and provide a visible way to switch or return. Reflow the existing
widgets so selections, drafts, and running operations survive resizing.

Page headers put the active context first, then the view switch and actions.
Environments and Containers keep those controls in one row at expanded
content widths and stack them in the same order at medium and compact widths.
Environments keeps Add Environment visible and moves Blue/green targets and
Refresh into More at compact widths. The workspace navigation menu shows the
current page when the sidebar is hidden, and keyboard focus follows the
navigation control when switching between the sidebar and menu.

The shared inventory and details panes show both regions side by side at
expanded widths, stack them at medium widths, and use tabs at compact widths.
Environments List, the workflow workspace, and Git review reuse that behavior.
Container and environment canvases own their viewports and inspector
navigation. The Containers List retains its scroll area, and browser, terminal,
remote desktop and editor viewports keep their own input and scrolling.

Aim for 48 logical units in both dimensions for compact touch controls.
The mobile target aligns with [Android accessibility guidance](https://developer.android.com/guide/topics/ui/accessibility/apps)
and meets [Apple’s recommended 44-point target](https://developer.apple.com/design/human-interface-guidelines/accessibility).
Test at 320 and 390 logical pixels wide, a short landscape window, around both
breakpoints, and at a normal desktop size with larger text. Use the 320-pixel
[WCAG reflow guidance for non-web software](https://www.w3.org/TR/wcag2ict-22/)
as a check for page chrome. Code, diffs, and other intrinsically two-dimensional
content can scroll within their own viewport. Keep keyboard focus, meaningful
accessibility labels, safe-area insets, and soft-keyboard occlusion in the
Android and iOS acceptance checks.

Apply these checks to the task a person came to do on each screen:

| Surface | Compact interaction to verify |
| --- | --- |
| Shell, Git, and Files | Reach every page through workspace navigation. Switch between lists, review, and editing without losing the selected item or a draft. |
| Environments and connection setup | Select a target and reach its details and access settings. Keep a list alternative for canvas actions. |
| Apps, packages, dashboards, and system | Stack the available actions and put details behind the selected item. Allow status and error text to wrap. |
| Workflows and runs | Choose a workflow, inspect its target and inputs, and reach Run and Cancel. Keep the canvas and logs independently scrollable. |
| Browser, Terminal, and Remote Desktop | Keep navigation and session actions reachable while the viewport handles its own zoom, scrolling, and input. Check the on-screen keyboard and preserve the session during resizing. |
| Settings and confirmations | Keep the active section and edits while resizing. Allow long content to scroll and keep the relevant action buttons reachable in short windows. |

### First mobile build

The [standalone mobile client](../dockpipe-mobile/README.md) connects to a test
Dockpipe network and lists the environments the broker authorizes. Start live
qualification on iOS, then repeat it on Android. Verify sign-in, recovery after
a network interruption, and denied or expired access on physical devices.

The mobile app links Dockpipe's signed broker transport in-process. The desktop
launcher uses a local CLI subprocess and requires Qt WebEngine. Both mobile
platforms use the same broker access rules and test network. The test client
keeps credentials in memory. Persistent sign-in needs platform credential storage.

## Build and compatibility

`cmake/AppSourceLayout.cmake` explicitly lists private source include directories.
Platform source selection and AUTOMOC remain in the existing CMake targets.
`tests/test_source_layout.py` checks source paths, unique local header names and
the domain dependency boundary. No recursive source glob selects native adapters.

Public branding is **Dockpipe**. These existing machine identities are retained
to preserve installed applications, saved data and package ABI compatibility:

- `dockpipe-launcher` executable, desktop/icon IDs and Qt application identity;
- existing IPC keys, `launcher.json`, configuration/cache directories and schemas;
- `DockPipeLauncherSDK`, `DockPipe::LauncherUI`, `DockPipe::HostBrowser`,
  `DockPipe::LauncherHeaders`, installed header names and native plugin IIDs;
- release component names, SDK version/pins and resource names used by consumers.

Their legacy spelling is a compatibility contract, not the product name or source
location. Source headers moved, but SDK installation keeps the flat
`include/dockpipe-launcher` closure. Browser forwarding headers still consume the
pinned SpatialWeb SDK; this app does not own that browser implementation.

The remote hardware-key ceremony uses a normal private dialog in
`remote/presentation`. The CLI owns native FIDO2 device access and verification;
`RemoteCommand` validates its bounded interaction frames and sends a single
response through the child process's private stdin. The dialog never stores PINs
or credentials and closes when the owning command finishes. Credential interaction
uses `DockpipeChoices::operatorDockpipeBinary`: an explicit absolute host override,
an installed sibling CLI, or an absolute PATH directory. Selected-project binaries
and relative/current-directory PATH entries cannot become implicit PIN endpoints.

Browser sign-in uses a separate private frame from the trusted CLI during an
interactive unlock. The app shows the provider host and opens a temporary
redirect in the system browser. It removes the redirect when sign-in completes
or is cancelled. The CLI owns redemption and session storage.

Remote access security controls are also presentation-only CLI clients. The
Settings dialog's Security tab reads global policy and current lock status from
`dockpipe remote security-status`; lock, native-authenticated unlock and policy
changes use the same trusted operator CLI selection. They do not store duplicate
policy values in `LauncherSettings`. Lock and unlock actions remain reachable if
status reporting is unavailable; the CLI reports whether the host can perform
them. Platform capability gaps are shown explicitly.

An optional `DOCKPIPE_NATIVE_HOST_CONNECTION` reference selects an authenticated
native host for terminal and system/Docker monitoring. MainWindow reads this
absolute file reference once and shares one `NativeHostConnection` with those
views and the dashboard terminal hub. Only the trusted operator CLI's bounded
`host status` response supplies connected host, operator and generation.
Connection/key contents remain CLI-owned and are never read or saved by Qt.

The native terminal launches `host terminal` through the existing local PTY with
no container working directory forwarded. The native worker owns the actual host
PTY, default home and revocation. Status loss or an identity/generation change
closes native terminal entries and removes their replay buffers. Monitoring
clears previous data and retains the unavailable host selection. Container
shells and monitoring remain explicit choices labeled Application container;
paired monitoring retains its existing read-only contract. Deployment-owned
authentication and exclusive stream ownership remain outside this adapter.
Native Docker start/stop actions use the CLI's typed host operation and require a
matching action/resource success receipt. Failed or cancelled mutations trigger
inventory reconciliation without retrying the mutation. Read-only native inspection and the last 200 container log lines use the typed,
bounded `host docker-query` contract. Selection, pause, host identity and generation
changes cancel pending queries and discard stale responses. Raw inspect is local
to the authenticated operator view. Container exec remains in the native host
terminal; paired-node controls remain unavailable.
Terminal cleanup covers the owned PTY/session. Intentionally detached or
privilege-changing processes follow normal host terminal semantics and may
outlive terminal closure.

## Verification

Use `workflows/build/desktop-development/config.yml` with `--configure-only` for
configuration admission, or repeated `--target` for a focused native build. Run
selected tests through `workflows/ci/desktop-native/config.yml --build ... --regex ...`.
Use task-owned output directories; do not reuse a CMake cache that names the old
source directory. A successful configure, focused test, native GUI run and
cross-platform build are separate evidence. The source cleanup does not itself
qualify Windows/macOS behavior, packaging, native embedding or GPU presentation.

## Native package worker host

The explicit macOS `--native-worker-host --request <private-file>` mode dispatches
before QApplication and GUI single-instance handling. It runs one admitted native
package entrypoint on the main thread inside the existing Dockpipe app identity;
it does not create a separate provider app or start a remote session implicitly.

The C-compatible Native Worker Package ABI v1 is separate from the Qt Display
and Workspace SDKs. The package owns its backend, native run loop and opaque local
profile; the host owns private descriptor/hash/signature admission, stop signaling
and module lifetime. Production preserves Developer ID/team and library-validation
boundaries. Explicit hash-pinned ad-hoc review is not production signing. Unknown
cleanup is never success, and code remains mapped until the dedicated process
ends. The CLI reference must select the app's bundled CLI. Existing services and
paired state remain independent in this first slice.

The host reconciles each registered native worker independently. Its package
infrastructure verifies release asset metadata, both installed image digests,
signing policy and SDK/ABI. It stages
pinned template copies and retains the previous private registration through
activation. Package-specific readiness is supplied by the caller. Desktop
readiness checks belong to the native desktop integration. They use the signed
worker diagnostic for the selected state directory.

See [Native Worker Package ABI v1](../../docs/packages/native-worker-sdk.md) for the
bounded descriptor and lifecycle contract. Published Display SDK1.0 is unchanged.

## Optional display pre-close

`packages/infrastructure/NativeDisplaySession` coordinates an optional QObject
pre-close operation exposed by a package surface. It captures the reference and
bounded completion budget, ignores foreign or late results, and supports explicit
cancellation. `PackageDisplayWidget` retains the surface and module until that
operation finishes, then calls the unchanged synchronous SDK close method before
deletion. Immediate completion is deferred out of the package's signal stack.

The remote desktop page owns its Closing state and validates completion against
the selected session context. Hiding the page starts asynchronous closure by
default. The visible, persisted "Keep connected across tabs" option defaults off;
opting in retains the surface and session while hidden and clears input focus.
Explicit disconnect still closes the session. Destruction and legacy providers
retain bounded synchronous cancellation without
claiming remote cleanup proof. Protocol, media and native input cleanup stay in
the package. No asynchronous semantics are added to the published SDK 1.0 virtual
close contract.

Remote desktop preferences are app-owned presentation and connection options.
The shell selects an installed resolver by the `remote.desktop` capability and
the catalog's provider identity/version. It launches that resolver's native display
with the provider-independent `dockpipe.remote.desktop-display/v1` options envelope:
`cli`, `state_directory`, the exact `catalog`, `mode`, and the `capture`, `display`
and `decoder` preference hints. These hints do not select a transport or grant
capture/input authority. The provider validates its supported settings and reports
unsupported requests; it owns protocol negotiation and platform behavior. See the
[native display contract](../../docs/packages/package-model.md#package-owned-native-display-widgets).
Quality and frame rate are passed to the package at explicit connection time;
the package owns authenticated media negotiation and the native capture limits.
The optional virtual-desktop choice uses those same preset sizes and is frozen
with the capture options. The package owns OS display creation, target selection
and teardown; the GUI does not create displays or change physical monitor modes.
The local decoder preference is also frozen per connection. Software preserves
the existing default; Automatic may fall back with actual-backend reporting,
while Hardware only must not silently select software. Remote hardware encoding
remains package-owned and independent of this viewer preference.
Fit/actual-size and cursor preferences can update an existing surface through the
optional QObject `setPresentationOptions(QJsonObject)` hook. The generic display
adapter validates the existing JSON bounds and, when exposed, checks the optional
`presentationOptions` readback property. This does not change SDK 1.0 virtuals.
Fullscreen temporarily preserves the same surface while reparenting it and
restores the user's tab-retention preference when it returns. Dashboard tiles
reuse this remote-desktop page in compact presentation with independent sessions.

The "Share text clipboard" preference is frozen into control connections as the
package-owned `capture.clipboard_text` option. It defaults on for control and is
omitted for view-only sessions or when disabled. The shell does not read remote
clipboard contents or add clipboard logic to the generic broker. The provider
owns negotiation, focused-session text transfer, acknowledgment ordering and OS
access. Clipboard changes apply on the next connection, like capture settings.

Image and regular-file sharing use independent opt-in connection preferences,
`capture.clipboard_images` and `capture.clipboard_files`. Both default off and
are omitted for view-only connections. An explicit rich paste shortcut can wait
for transfer confirmation and finish that original paste once its physical keys
are released. File drops transfer copies and then paste into the active remote
application; they do not claim native drag into a destination under the pointer.
The package binds one pending gesture to the session, clipboard generation,
focus epoch and modifier policy. Intervening input, focus loss or changed content
cancels it; ordinary clipboard changes never initiate a paste. Preparation,
acknowledged byte progress and final publication are shown by the package.
Image validation, streaming, private staging, quotas and clipboard publication
remain package-owned. These extensions remain under qualification.

The optional `display.swap_control_command` presentation preference defaults off.
When enabled, the viewer maps both physical Control keys to Command and both
Windows/Super keys to Control. Alt/Option is unchanged. A live change releases
already-sent keys before applying the new map. The physical emergency release
chord remains Ctrl+Alt+Shift+Escape. This is local viewer behavior and changes no
Mac keyboard preference or generic input protocol.

## Operation feedback

Keep process waits, filesystem discovery, and network requests off the UI
thread. Apply results on the UI thread only while the initiating page,
operation and target still match. Keep the controls for unrelated work
available. Use the current operation's local state to prevent duplicate
submissions and distinguish cancellation from failure.

[OperationFeedback](src/shared-ui/presentation/OperationFeedback.h) supplies
delayed pending state for foreground actions. Keep a status beside the owning
control and show determinate progress when the service provides real work
units. An error the user can fix belongs with the field or action and should
preserve their input. Use a [content dialog](MODAL_INVENTORY.md) when a failure
requires a decision or when the originating surface cannot present sufficient
details. Cancel and retry should run through the same lifecycle as the first
attempt.

Send background failures the user can act on to Notifications under a stable
producer and operation ID. Repeated failures update the same entry. Clear it
when recovery is confirmed or the operation no longer applies. Provide the
specific failed action, a short summary and details the user can inspect.
The remote service and pairing flows demonstrate their notification routing in
[RemoteWidget](src/remote/presentation/RemoteWidget.cpp).

## Actionable notifications

The inbox distinguishes unresolved actions from activity the user can mark
read. The producer owns each pending item, its stable ID, expiry, and
resolution. The shell routes the selected item to its owning feature for
review. Pairing requests use the broker's current pending list and the
existing security-key ceremony. Mobile can route the device's own pairing
status back to its setup screen.

For workflow notifications, preserve the run identity and outcome so desktop
and mobile can show the same activity. User subscriptions should filter on
producer, event type, severity, and authored workflow tags. A workflow tag
is a routing label and conveys no authority. A follow-up workflow should use
an explicit configured event rule with its own execution grant, an idempotency
key tied to the source event and rule, and a recorded execution result.
Privileged actions must enter the owning review and approval flow.
