# TASK-046 — Native remote desktop and codec benchmarking

The mobile viewer defaults to View and can explicitly request Control through
the signed relay when the broker and paired sender both grant input. The mobile
Qt UI sent 34 ordered click, drag, physical key and Enter events to a disposable
signed desktop fixture at phone width and confirmed session cleanup. Focused
race tests cover view-only denial, forged permissions, expiry, queue saturation
and input release. The signed iPhone build installed, and physical touch and
keyboard input against a native sender remain to be verified.

The 2026-11-12 contained-client follow-up passed one live Flatpak Platform
view-only session with strict GNU 15.2 / Qt 6.10.3 admission, three software-decoded
1920×1080 frames and exact package/Core/native closure. No pixels were saved and
the view-only session disabled input/clipboard. A separate fresh control session
verified one physical shortcut and one generated-fixture phase change, followed
by exact package/Core/native closure and fixture-process/file cleanup. Clipboard
sharing stayed disabled. A different active session was preserved during a
preliminary reservation conflict. Installed Flatpak GUI, contained clipboard and
distribution qualification remain open; see
[remote feature qualification](../../../runtime/remote-platforms.md).

The next viewer follow-up adds automatic completion of an explicit rich paste
shortcut and copy-only file drops into the active remote application, with
preparation/acknowledged-byte/verification progress. It binds one gesture to the
session/selection/epoch/mapping, waits for checked outgoing commit and physical
release, and cancels on intervening input or focus/selection/authority changes.
Incoming clipboard publication never triggers a paste. Validated canonical PNG
reuse preserves full decode and bounds for new untrusted images; generated local
4K UI preparation measured 358→82 ms with unchanged PNG sizes. The owning Linux
producer passes all 42 CTest targets and its Go suite; inactive installed-consumer
admission passes. Fresh paired acceptance passed generated Unicode, 3840×2160
PNG and regular-file content in both directions. The image test used one
original physical Ctrl+V before transfer commit, then observed automatic paste
without a second shortcut. A generated copy-only Qt drop into the installed
Surface transferred files and pasted into the active remote app; this does not
claim full OS file-manager XDND gesture qualification. Package/Core closure,
native channel absence and exact fixture exit all passed, and the new preview
was reopened. The final release queries current native modifier state because
Qt's cached state can remain held after actual Control release. Old-transfer
cancellations and queued Offers retain their true generation and cannot retire
a newer paste intent.

The requested follow-up adds an optional Control/Command viewer mapping and
separately negotiated image/regular-file clipboard transfers. The mapping has
local viewer/input tests and GUI preference qualification. The rich extension's
owning Linux producer passes 41 CTest targets plus its Go suite; component tests
include 143 Qt checks, Go race/fuzz tests and portable native cancellation checks.
The GUI has 42 passing preference/connection checks. Native Darwin compilation
and all 36 selected native checks passed on the paired worker after correcting
two generated fixture roots for macOS's `/tmp` alias; production no-follow rules
were preserved. The reviewed module/helper were activated on the paired worker.
Generated text again matched in both directions with verified session closure.
Live modifier switching exposed a viewer epoch-ordering race: a new Arm could
overtake the preceding Pause acknowledgment. A delayed-ACK regression reproduces
the failure against the preimage and passes with the focused viewer fix. The
rebuilt owning Linux producer passes all 41 CTest targets and its Go suite; the
sealed consumer passes inactive admission checks. The repaired viewer and
installed Darwin worker passed generated Unicode text, 3840×2160 PNG and two
regular-file transfers in both directions, including physical Control copy/paste
after a live modifier-policy change. Native counters recorded one exact match
per format with no rejected actions. The package close callback remained
conservatively unknown; independent exact Core Closed/ACK, native channel
absence and fixture-process exit were verified. Its close-report attribution
remains a follow-up; automatic package-close qualification is not claimed.
The worker-side receive path is unchanged. File drops use transfer-then-paste,
not an OS drag into the remote app.
Drop gestures have component coverage; the paired file test used clipboard URLs.

Status: **first native slice in progress**, explicitly authorized 2026-11-09.

A Win11 Control reconnect encountered a retained broker reservation after the
sender generation changed. The Core fix retires a request on authority loss
only while it is still queued. The worker exchange marks it opening before
returning an open directive. Opening and running sessions still require
native cleanup proof. The live retained reservation needs a separate
recovery receipt.

The 2026-11-20 Windows sender work passed owner-private channel and cancellable
pipe tests on physical Win11. A separate native capture check read a real
1920×1200 primary-display frame in memory. A hardware encoder probe scaled a
real capture to 640×400 and produced H.264 that passed the package's viewer
frame validator. The per-user Win11 preview sender then streamed the primary
display into the Linux Dockpipe app. A focused standard-user Win32 fixture
received the click and physical key sent through the app. The wider Windows
distribution, display and clipboard matrix remains open.
See [remote platform qualification](../../../runtime/remote-platforms.md).

### Windows service and administrator-window control

The installed preview uses a least-privilege interactive scheduled task. A live
Win11 check observed the sender at standard integrity while the foreground app
was elevated. Input reached the sender, but the elevated window did not receive
the click. Bringing a standard-user Explorer window forward restored an eligible
target in the same paired session.

On physical Win11, a missing broker cleanup acknowledgment stopped the preview
sender while Terminal remained reachable. The package source now treats that
timeout as recoverable after verified native cleanup and exit of the previous
bridge. The sender rechecks owner policy and starts a fresh bridge. An
acknowledgment for a different session still fails closed. A Windows native
regression test passed. The signed preview sender was installed and advertised
View and Control with its existing grants and three scheduled restart retries.
Live reconnect attempts were rejected while an earlier Control session
retained its reservation with a zero lease and unverified native cleanup.

The worker bridge now journals a verified native close report before delivery.
After losing a broker response, it replays that report for the exact original
session before advertising readiness again. The replay carries no input lease
or signaling. The test-signed bridge was installed in the existing physical
Win11 sender task. The sender published View and Control after the update
preserved the original private manifest permissions. Closing the retained
session again returned to `unknown` at a zero lease, and the desktop app's
Control attempt ended before streaming. A coordinated Windows reboot and
broker restart cleared that earlier reservation. The existing connector
required explicit recovery after its maintenance guard was clear. On
physical Win11, the Linux viewer then completed three Control disconnects
and reconnects and verified mouse and keyboard input on the unlocked desktop.
The preview sender showed a console window because its executable was built
for the Windows console subsystem. Minimizing that console preserved streaming.

The Linux preview viewer enabled the text clipboard for the same signed
Win11 sender while withholding the image and file options that it rejects.
Synthetic text crossed in both directions on physical Win11. The initial
Windows-to-Linux attempt failed, and the retry passed after refocusing the
viewer to start a new clipboard watch. A subsequent signed sender preview
started without a console and streamed the Windows pointer. The Linux viewer
showed and hid its local pointer when the setting was toggled during Control.

The Windows image clipboard adapter candidate passed bounded PNG and DIB codec
tests and validation-before-write tests on physical Win11 amd64. It has not
been integrated into the sender or exercised through Windows clipboard
publication. The next signed Win11 amd64 sender enabled regular-file
clipboard sharing. A Linux X11 viewer received a generated Win11 file
byte-for-byte. Explorer then pasted two generated Linux files, one via the
keyboard shortcut and one via a viewer drop. A separate Win11 read verified
both file contents. The Windows ARM64 sender and tests cross-compiled, and
installed ARM64 qualification remains open.

The Windows installation should use a Dockpipe service to supervise the desktop
components. Windows runs services in Session 0. Capture and ordinary input still
belong to the existing user's interactive Default desktop. Administrator-window
input requires a separate, owner-approved capability and a narrowly scoped
interactive input helper installed by an administrator from the trusted Windows
package. The service and helper must authenticate the exact operator and local
session, expire with the desktop grant, and release owned keys and buttons on
disconnect. The existing worker, delivery lane and clipboard keep their current
privileges. UAC secure desktop, OS lock and other user sessions remain outside
the supported control surface.

Qualification requires an administrator-installed, reviewed package, then live
input through Dockpipe into both a standard-user fixture and an elevated
fixture. Also verify denial without the administrator-window grant, lock and
logoff revocation, and service upgrade and removal. Track signed Windows
distribution under [TASK-048](../signpath-windows-code-signing/overview.md).

Physical Win11 passed the earlier lifecycle fixtures with a generated endpoint
and the local identity and session rejection tests. The package now includes
the SCM runner, an administrator-input helper executable and a protected
launcher. The launcher requires a valid Windows signature, the installed
image digest and an approved elevated token for the active console user.
The local pipe binds the server to the SCM service in Session 0 and the client
to the exact launched helper process. The helper acknowledges readiness after
checking the interactive desktop. It enforces the lease and reports whether
native input cleanup completed. These changes cross-build for Windows amd64
and arm64. The new launcher and pipe have no physical Windows receipt yet.

The broker source now implements a separate administrator-input operation. It
requires the original operator, a running Control session and consent signed
by an independently pinned Windows service key. A broker owner can provision
those public keys in the private broker state file
`desktop-administrator-services.json` with schema
`dockpipe.remote.desktop-admin-services/v1` and `services` entries containing
`node`, `fingerprint`, `public_key` and `relay_token_hash`. The fingerprint
identifies the paired machine. The public key and relay credential belong to
its approved administrator-input service. The relay credential is distinct
from the desktop worker and operator credentials. Consent and leases bind the
original operator, exact desktop reference and both TLS endpoints. They expire
independently of ordinary Control.

The protected Windows helper offers a separate local approval dialog with
No selected by default. It validates the active console user, desktop and
elevated integrity before showing the prompt. The service signs only after
approval and a verified exit of that helper invocation. The helper then
starts separately when it receives an authenticated input grant.

The native viewer channel accepts a separate private administrator-input
descriptor and the signed grant in its trusted configuration. It checks the
service TLS identity and waits for the service to report helper readiness.
Physical keyboard and mouse events then use only the dedicated input stream.
The private parent channel can deliver a signed lease renewal. Normal viewer
sessions keep their existing input path. Broker tests cover issuance, access
denial, operator and viewer mismatch, and desktop closure. The local TLS
fixture passed physical keyboard and mouse records through the viewer and
service. The viewer and service tests cross-build for Windows amd64 and arm64.

The launcher offers Administrator input after an eligible Windows service
polls the broker. Choosing it sends a separate approval request through the
native viewer. The SCM service polls with its protected credential, prompts
at the Windows console and posts the signed decision. The viewer leases and
renews the resulting dedicated relay. The dedicated relay has separate
one-use tickets and closes independently of the ordinary media relay. The
administrator display uses its own launch schema so an older viewer rejects
the request.

The local **Authorize Administrator Input** shortcut asks Windows to launch the
installed helper through UAC. The service accepts the exact signed helper for
the configured logged-on console user and retains its donated token for up to
five minutes. It revokes input on disconnect, expiry, console changes or
service stop. Each remote session still requires a separate approval at the
Windows console.

The Remote Desktop package owns a separate Windows x64 and ARM64 MSI recipe.
It verifies the architecture and pinned Authenticode publisher of the staged
executables, registers the service for manual start, and stops and removes the
service on uninstall. After installation, `administrator-provision` verifies
the signed service, helper and CLI against their release digests. It generates
the independent service credentials on Windows, publishes the LocalSystem-only
state together, and returns only the public service registration and token hash
for the broker. An identical retry retains the existing enrollment.

The Win11 pairing and active console SID were verified through the existing
broker and a read-only Windows console lookup. The private qualification draft
still needs the final three signed executable digests. A native fixture records
mouse and keyboard events inside an elevated window. The signed MSI build,
broker rollout, native Win11 approval and input proof, and install, upgrade and
uninstall checks are pending.

The 2026-11-11 text-clipboard addition is implemented and paired-qualified for
the Linux X11 viewer and Darwin worker. It negotiates bounded plain-text transfer
inside the existing encrypted channel, with a host setting and focus/control
gates. Thirty native Mac fixtures passed. The reviewed worker was activated;
generated multiline Unicode text matched exactly in both directions using the
sealed viewer and installed worker, followed by native/Core verified closure.
Files, images and clipboard history are excluded. This short-session proof does
not qualify unattended worker uptime: an idle bridge exit with verified cleanup
and no capture/input attempt was separately observed and safely restarted; its
underlying cause remains a follow-up.

The 2026-11-10 keep-awake addition has host-owned Off, While connected, and While
remote desktop is enabled choices. Eighteen native component checks and the real
IOKit acquire/readback/release probe passed. A separate package companion is
installed with Enabled selected on the private Mac, preserving its app, consent,
owner policy and desktop worker. Actual Off/Enabled transitions, shutdown release
and saved-policy restoration after companion restart passed. The upgraded worker supports Connected; its actual session lifecycle is a separate check. Keeping the system/display awake
does not unlock an already locked session. A later live read verified an unlocked
headless session and both assertions still active after fourteen hours.

The private m6 preview has the native virtual-display worker installed. It
passed 27 native fixtures and two headless create/remove cycles per picker
preset, including real 3840×2160 at 60 Hz. A dedicated child owns the display;
the worker verifies cleanup after capture and input stop. Existing-display
capture remains the default. Paired view checks passed at all four presets
with CUDA decoding and verified cleanup. An isolated 1080p click also passed.
The paired checks used the 30 fps setting; sustained 4K60 remains unqualified.

The Linux private preview now includes CUDA/OpenGL presentation. Its package
workflow passed 32 checks, including actual GPU colors and repeated resource
resets. Short m6 motion runs with a 4K stream in a 960×540 viewer improved the
60 fps profile's observed output from about 31 fps to 57 fps. CPU download and
color conversion counts were zero in the GPU runs. A packaged-consumer repeat
observed about 56 fps with verified closure. Full-size viewport attempts ended
during native virtual-display startup before any captured frame, so full-size
presentation and sustained-throughput acceptance remain open.

The user selected native Dockpipe desktop with Cloudflare relay fallback after
considering and declining the VNC compatibility route. Target one Linux Qt viewer
and one paired Darwin arm64 worker, one monitor, view/control, independent desktop
grants, revocation and clean disconnect. The selected first transport is an
authenticated binary WebSocket relay over the existing tunnel, with endpoint-pinned
TLS 1.3 inside it; WebRTC/TURN remains later work. Keep the broker route and pairing
intact. Audio/multi-monitor, VNC/WARP setup, commit, publication or
unreviewed account/billing changes are implied.

The [canonical proposal](../../../architecture/native-remote-desktop.md) records
the design and the admitted first slice. Goal: eventually replace reliance on RustDesk for personal access and
provide representative, comparable NLV-1/Nucleon benchmarks. The first paired
Linux/Darwin view test verified an isolated window through Cloudflare on
2026-11-09. Its initially unknown disconnect was reconciled through verified
view-only process-exit proof and an independent closed-status read. The corrected
worker's five Mac fixtures passed. User-requested setup consolidation now replaces
standalone helper consent with an in-process provider under the existing Dockpipe
app identity. Targeted legacy capture/control consent cleanup completed while
preserving worker services. The private canonical Mac app passed focused native
build/tests, signing and dependency checks, and actual module admission with an
empty isolated state before permission/session APIs. Installed-app screen/control
consent is now verified. The first in-process view rendered correctly but crashed
on encoder teardown; its focused shared-state lifetime fix passed native
regressions. Exact view-only recovery subsequently closed the crashed session.
The replacement module preserved native consent and passed fresh view/close.
A control test beyond 30 seconds verified text, button input and Shift release.
Qualified release verification and process-exit proof reconciled earlier uncertain
test sessions. Suppressing duplicate local status reports then allowed live worker
cleanup, authoritative broker closure and automatic ready-again startup to pass.
Client asynchronous pre-close observation subsequently passed live view and
control through Cloudflare, with independent Closed status, empty retained test
references and fresh worker readiness. GUI lifecycle, sealed package-root loading
and translations passed focused checks. The package worker now selects macOS
accessory activation policy without changing the permission-owning app. Ten native
fixtures passed; the installed process reported accessory policy with no foreground
activation and advertised view/control readiness. A fresh capture/input session on
that module remains separate from these startup checks. The SDK 1.0 cancel/join contract and
installed Mac app identity are preserved. This is private qualification of the
Linux X11 / Darwin arm64 pair; the broader platform roadmap remains open. Process
exit alone cannot close a control session. Existing remote execution support does not
qualify desktop behavior.

The settings/dashboard candidate adds saved quality and frame-rate choices,
live fit/actual-size and cursor presentation controls, and fullscreen using the
same surface. Compact dashboard tiles reuse the page with independent explicit
connections; saved layouts contain no desktop grant or session reference.
Twenty-eight focused desktop UI checks, six shared display/dashboard/translation
checks and six source-layout checks passed locally. Thirteen native fixtures and
matching encrypted-channel tests passed before the module/helper activation.
Two view-only paired checks then verified negotiated Low/10 and High/30 profiles,
actual decoded dimensions of 1280×720 and 1920×1080, synthetic colors and exact
independent broker closure. A fresh worker advertised view/control afterward;
the unchanged app retained its permissions. FPS and bitrate remain configured
targets, not measured throughput claims. Live dashboard interaction and the new
settings module's control-input path have not been separately qualified.

The subsequent 60 fps/4K candidate is privately activated on the same pair.
Thirty-three focused UI checks, five shared checks, fifteen native fixtures and
twenty-two package suites passed. All six original synthetic encoder samples
decoded correctly in both software and CUDA modes, including full-size 4K and
valid coded padding. Live High/60, Ultra/30 and Ultra/60 checks verified CUDA,
colors, negotiated profiles and independent broker closure without input.
The physical display remains 1920×1080; sustained 60 fps and live 4K throughput
remain unqualified. Defaults stay High/30/software, with explicit Automatic and
Hardware only choices. Generic engine and published display SDK boundaries stay
unchanged; no release or broader platform qualification is implied.

User testing subsequently found the 60 fps setting unusable. Investigation
identified GPU teardown/recreation on frame gaps; an initial flush alternative
also caused substantial driver stalls and was rejected before deployment.
A local recovery candidate instead awaits a verified IDR without resetting a
healthy decoder. Full-size synthetic recovery checks verify resource reuse,
colors, dependent-frame rejection and replay guards. Local 4K decode cost still
exceeds a 60 fps frame budget on the tested CUDA download/conversion path.
This evidence does not qualify sustained relay or presentation performance;
the active paired display is still 1920×1080, enlarged by Fit on a 4K viewer.

Native virtual displays are now an authorized implementation slice, using only
the existing four resolution presets and no BetterDisplay dependency. The UI
defaults to the current desktop; virtual selection is frozen in package-owned
negotiation. Thirty-eight focused UI checks and five shared suites passed, plus
focused Go/race and profile/viewer boundary checks. A read-only target probe
confirmed the required private API classes and method shapes on the current OS.
Existing headless viewing was separately confirmed with no RustDesk,
BetterDisplay or DeskPad processes running; virtual displays add configurable
resolution rather than basic headless capability.

## Reuse and dependencies

| Existing work | Reuse / prerequisite; do not duplicate |
| --- | --- |
| [TASK-044](../closed/ecosystem-extraction/index.yaml) | Extraction completed through staging; preserve external ownership and pinned dependencies; qualify new provider/codec behavior separately |
| [TASK-036](../remote-node-onboarding/index.yaml), [remote nodes](../../../runtime/remote-nodes.md) | Existing broker, pairing, revocation, identity and delivery lifecycle; audit enrollment/passkey assumptions and add scoped desktop grants without redesigning the broker |
| [TASK-043](../configurable-networking/index.yaml) | Shared ingress/egress/proxy policy and diagnostics; own only desktop signaling/media extensions here |
| [TASK-047](../paired-storage-mounts/index.yaml) | Share provider connectivity setup provisioned through existing pairing; keep RDP authorization, its dedicated tab and storage mounts independent; revisit tab overload before final navigation placement |
| [TASK-045](../vm-guest-tools/index.yaml) | Reuse generic native display/Canvas/Tiling lifecycle; remote desktop is separate from local QEMU transport and Guest Tools |
| [TASK-025](../supported-platform-program/index.yaml), [TASK-032](../windows-platform-support/index.yaml), [TASK-033](../macos-platform-support/index.yaml) | Platform qualification and truthful support matrix; Windows remote workers are still a documented gap, not an assumed foundation |
| [Execution observability](../../../runtime/execution-observability.md) | Reuse run/session relationships and bounded diagnostics; keep codec and transport measurements distinguishable |

No existing native remote desktop epic was found in the inspected backlog. These
dependencies remain owned by their existing tasks; none is reopened or reclassified.

## Grouped implementation stories

The first bounded implementation advances RD-01/02/04/07 and the corresponding
RD-08 evidence. Remaining stories are planned. Story IDs below are local to this
epic, not new global tasks.

| ID | Scope | Depends on | Acceptance before completion |
| --- | --- | --- | --- |
| RD-01 | Architecture and native transport/codec/session interfaces | Stabilization; reuse inventory | Record ownership, native C/C++ WebRTC library assessment, track versus binary-channel feasibility, bounded queues/cancellation, protocol versions, support matrix and open decisions; no mandatory media dependency in generic core |
| RD-02 | Desktop authorization and broker signaling | RD-01; TASK-036 identity audit | Extend existing broker for authenticated session negotiation/termination and audit; separate view/input/clipboard grants from execution delivery; test expiry, revocation, replay, endpoint substitution and reconnect. Assess enrollment hardening without rebuilding existing protections |
| RD-03 | ICE/STUN, managed and self-hosted TURN | RD-01, RD-02; TASK-043 | Prove direct connectivity and explicit relay fallback under controlled NAT/failure scenarios; interchangeable Cloudflare and self-hosted providers, short-lived credential handling, bounded recovery and truthful route diagnostics; verify pricing/terms/quotas before rollout |
| RD-04 | Windows, macOS, Wayland and X11 capture/input | RD-01, RD-02; platform qualification | The private Win11 x64 sender and Linux X11 preview passed physical display switching, mixed-DPI fullscreen, clicks and typing in standard Control. Release artifacts, approved administrator input on both displays, other roles and architectures remain open. |
| RD-05 | Codec abstraction, H.264/AV1 and NLV-1 benchmarking | RD-01, RD-03, RD-04 | Capability negotiation and compatibility fallback; [optional codec installation tip](../../../architecture/native-remote-desktop.md#optional-codec-installation) with an OS-specific install action and persistent dismissal; qualified H.264/AV1 paths where practical; versioned Nucleon integration; repeatable codec-only and end-to-end comparisons at comparable visual quality |
| RD-06 | RDP/VNC compatibility providers | RD-01, RD-02; existing adapter inventory | Resolver capabilities for Windows RDP, macOS Screen Sharing/VNC and Linux RDP/VNC; disclose existing-desktop versus separate-login semantics; test each provider's authentication, permissions and lifecycle without forcing its media through WebRTC |
| RD-07 | Dedicated Qt view, Canvas, Tiling and CLI/API | RD-02, RD-04; RD-03 for later ICE/TURN routes; TASK-045 generic seams | Select machine/session independently in each workspace surface; show status, route/codec and recovery; shared lifecycle/authorization through CLI/API; disconnect releases the view/session as intended without stopping unrelated workloads |
| RD-08 | Observability, integration/performance qualification and deployment | RD-02–RD-07, incrementally | Publish sanitized diagnostics and repeatable native acceptance evidence across the supported matrix; test network degradation, resource bounds and cleanup; document self-managed BYOC, optional Cloud administration and Cloud-independent on-prem signaling/TURN |

RD-08 instrumentation starts with the first vertical slice; its final acceptance
depends on the selected release scope. RD-05 starts with a baseline codec and adds
AV1/NLV-1 comparisons later. RDP/VNC compatibility can progress independently once
shared authorization and provider contracts exist; it does not block a native MVP.

RD-05 now has a viewer contract for available codecs, a saved codec preference,
and provider-backed install tips in Notifications and Remote Desktop settings.
The app fixture covers multiple choices, retry with the chosen preference, and
persistent dismissal. The optional Linux viewer build adds lossless fallback
and a checksum-pinned Cisco OpenH264 download. Its isolated viewer fixture
connects without a decoder installed, downloads the official binary during the
fallback session, and decodes H.264 on reconnect. The encrypted channel tests
cover both codecs. Live paired verification with the updated platform senders
and release qualification remain open.

### Staging Marketplace delivery

The Linux amd64 viewer preview has passed a real view-only session against a
macOS arm64 sender. Dockpipe 0.6.41 installed the preview from a loopback
Marketplace in a fresh app profile, and its installed archive matched the
catalog checksum. The viewer is still absent from the public staging Marketplace.

The [viewer source PR](https://github.com/Dockpipe-Industries/dockpipe-packages/pull/24)
pins the FFmpeg 7.1.3 and Qt Multimedia 6.10.3 sources for the Linux viewer media
libraries and stubs. The relocated module loaded all eight private media
libraries. The package includes the verified source archives and Qt recipes and
records the actual FFmpeg version and build configuration.

The independent [Linux amd64 dev viewer build](https://github.com/Dockpipe-Industries/dockpipe-packages/actions/runs/45761226137)
passed the native X11 and channel tests and exported the resolver with the
standalone Dockpipe CLI. Dockpipe 0.6.41 installed that exact archive in a fresh
Linux app profile using a loopback HTTPS catalog. The installed checksum matches
the admitted dev artifact. The [staging promotion integration](https://github.com/Dockpipe-Industries/dockpipe-packages/pull/25)
checks the successful owning dev build, artifact, manifest and archive digests,
source-bound distribution review, and installation through the Linux consumer
before changing the staging pointer.
The read-only plan passed against all six staging catalogs while preserving
unrelated packages and each package's declared platform support.
Verify installation through the public staging Marketplace once those gates pass.

The distribution evidence for this exact viewer verifies the bundled source
inventory, LGPL notices, direct and transitive shared-library linkage, the
FFmpeg build configuration, and the installed archive checksum. In a private
copy, the original viewer module also loaded a modified, ABI-compatible
`libavutil.so.59` rebuilt from the bundled source and reported its distinctive
version string. The exact installed Linux viewer also opened an encrypted H.264
control session to an existing paired macOS sender. The viewer decoded a
temporary test dialog, sent the expected marker, disconnected, and reported
native cleanup for the session. Public release review still needs a recorded
license and relinking decision and H.264/AVC distribution clearance.

## Milestones and recommended MVP

1. **M0 — First route selected:** package-owned ScreenCaptureKit/VideoToolbox
   sender, Qt/FFmpeg viewer and endpoint-pinned TLS 1.3 over the existing broker's
   authenticated binary WebSocket relay. Keep media libraries out of generic core.
   Qualify dependency closure, permissions, bounds, provider terms and the exact
   Linux amd64 / Darwin arm64 pair. WebRTC dependency research remains a candidate
   for later direct connectivity.
2. **M1 — Native MVP in progress:** one monitor, baseline H.264, reliable viewing
   and mouse/keyboard control, independent view/input grants, revocation, cleanup,
   dedicated Qt view and CLI/API recovery. Prove the real existing Cloudflare path;
   do not equate local relay fixtures with deployed acceptance. TURN setup is
   deferred until another route needs it. Exclude clipboard, audio, advanced
   multi-monitor and adaptive codec switching from this slice.
3. **M2 — Workspace and platform parity:** independent Canvas/Tiling selection,
   scoped clipboard, remaining native capture/input backends, self-hosted TURN and
   RDP/VNC compatibility, with native permission/session-type acceptance evidence.
4. **M3 — Codec and deployment qualification:** comparable H.264/AV1/NLV-1 results,
   controlled network impairment and resource tests, BYOC/Cloud/on-prem operations,
   and a support matrix. Adaptive codec switching and audio remain later candidates.

Minimum measurement dimensions: encode/decode and input-to-display latency, network
traffic/bitrate, CPU/GPU/memory, frame rate/dropped frames and text readability for
static and changing desktops under bandwidth, jitter and loss variation. Keep
codec-only evidence separate from transport and full-session evidence.

## Decisions still open

- Later native WebRTC library and custom-frame track versus binary-channel
  integration; measured TCP relay latency and the value of a direct route.
- Capture/input APIs, OS permissions, elevated/locked sessions, service versus
  logged-in agent operation, and exact OS/architecture support.
- Existing enrollment/passkey capability inventory, additional desktop scopes,
  unattended-access policy, future FIDO2 approval and session identity binding.
- TURN credentials, provider capabilities/costs/terms and on-prem distribution.
- Codec licensing/acceleration, versioned Nucleon API, comparable quality targets,
  clock methodology and quantitative performance/resource acceptance budgets.

The first implementation is authorized above and uses package-owned native H.264
and TLS adapters. The broader roadmap remains planned. No service purchase, codec
advantage, production qualification or change to the current VM task is implied.

## P1 shared authentication refinement linkage (2026-10-26)

Link the existing enrollment/passkey and future FIDO2 assessment to the
[security and reliability initiative](../dependency-lifecycle/overview.md).
TASK-036/039 now explicitly require mandatory hardware-backed security-key gates
for pairing authorization. OS-authenticated remote unlock and global auto-lock
policy are refined in TASK-036; per-operation hardware prompts are deferred. This supersedes an
optional-only interpretation for those operations; it does not assert hardware
authentication is implemented or extend the mandate to every desktop action.
Keep the broader desktop/session policy decision explicit and reuse shared
registration, key revocation, scoped grants and expiration rather than duplicate
identity systems. TASK-052 consumes the shared authorization tests; desktop/media
qualification remains owned here. P1 applies to this shared security refinement.
