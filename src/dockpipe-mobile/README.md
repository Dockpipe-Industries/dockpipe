# Dockpipe mobile preview

The preview signs in to an isolated test network and lists the machines and
connection groups that the broker grants to the signed-in device. It uses the
same signed broker requests and scoped sessions as the desktop client.

The mobile drawer follows the desktop's main navigation names and order,
without Dashboard. Sections that have no mobile view yet are disabled.
Windows at least 840 logical pixels wide show the same navigation alongside
the active view. Resizing preserves the active view and broker session.
Settings shows the active network and exposes approval diagnostics in
supported debug builds. Remote views use the existing Dockpipe broker,
session and permission contracts across platforms.
Environments can be filtered and opened to inspect broker-visible group
members or machine permissions. Workflows lists installed profiles the current
device can run. Choose a profile and review its machine before submitting.
Activity shows jobs this device submitted and can still access. Open a run to
check its progress, read its bounded log, or request cancellation.

Files browses granted workspaces with paged listings, folder navigation, and
an on-demand folder filter. Tap a UTF-8 text file to open its contents with
line numbers and the same syntax definitions as Dockpipe desktop. On wide
windows the files stay beside the editor. Undo, redo, and common brackets
are available above the software keyboard. A write grant enables editing and
Save. Saving checks the revision you opened and preserves LF or CRLF and a
UTF-8 BOM. Read-only and mixed-line-ending files open for viewing. Returning
to the folder keeps the current listing and scroll position. The file header
keeps Back and the navigation menu available while a file is open.
Use Switch machine in navigation to focus the remote tools on a machine, or
choose All machines to clear the filter. Use Switch workspace to choose a
workspace. Files, Git, and Terminal share that choice and check their own
access. Close an active session before switching machines.
Git shows the active branch and groups conflicts, staged changes, working-tree
edits, and untracked files in the selected workspace. Tap a file for a unified
diff with old and new line numbers. When the file has both staged and unstaged
edits, switch comparisons without returning to the list. Step between changes,
or hide unchanged context. A workspace with Git write access lets you stage
or unstage the selected file. Reviews and index actions are bound to the same
Git snapshot shown in the list.
On compact screens, Git uses a bottom bar to switch between Changes and History.
History lists commits for the current branch and opens the patch for a selected
commit. Workflows uses the same bar for Catalog and Activity, and Containers
uses it for Containers, Networks, and Volumes.
File contents and Git previews use the desktop editor's bundled syntax
definitions, including PipeLang. Git keeps the diff's addition and deletion
backgrounds while applying the syntax foreground colors for each file.

The mobile interface uses bundled [Inter 4.1](https://github.com/rsms/inter/releases/tag/v4.1)
under the [SIL Open Font License](resources/inter/LICENSE.txt). Code and terminal
output use the platform's monospace font.

System shows CPU utilization from consecutive samples on the same machine and
boot, with up to a minute of history, and summarizes published capacity and
activity. It refreshes while the view is in the foreground. Containers lists containers,
networks, and volumes. Tap a resource to see its details and follow its
attachments. Container logs, start, stop, restart, and a container shell
depend on the machine's grants and capabilities. Both tools preserve the
selected machine identity. Pinned observations require a broker that accepts
the optional monitoring fingerprint.
Terminal opens a grant-scoped remote shell with line input and plain-text
scrollback. Tap **Keyboard** for the system keyboard, shell punctuation,
command recall, and Ctrl+C. A hardware keyboard can use Up and Down to recall
commands. Scroll up to pause following new output, then tap **Latest** to jump
back to the live output. The session menu can copy a selection or the full
scrollback. Terminal requests closure when the view is left or the app
backgrounds. Container shells use the same controls.
Apps lists launchable workflow profiles on machines the session can use.
Each launch confirms the machine, submits a run pinned to that worker, and
shows progress, the result, and a bounded log. Runs continue when you leave
Apps and appear in Workflows. A web or desktop app can open the corresponding
viewer when the same machine grants access.

Browser opens HTTP and HTTPS pages through the selected machine's Dockpipe
relay. Standard mobile builds use the interactive viewer when the selected
machine advertises an authorized browser renderer. The current machine appears
in the header and opens the machine picker. In phone portrait, Back, Forward,
Reload, and page actions sit below the page. Landscape and wide layouts keep
navigation in the address bar and menu. Use **Copy page link** to copy the URL
to the system clipboard. Updated renderers resize the web viewport when the
app changes size and open text
entry when a supported form field is tapped. The menu also opens text entry
manually. Machines without a renderer offer the text-and-links view.

Remote Desktop starts in View mode and uses the sender's lossless fallback
codec. If the paired worker advertises input and your network grants control,
select **Control with touch and keyboard** before connecting. Tap to click,
drag to move with the button held, and hold to right-click. Turn on **Scroll
mode** from the desktop options to scroll by dragging, pinch to zoom, and use
**Keyboard** to type. Landscape puts the desktop directly below the main
navigation bar. **Full screen** hides the bar, and double-tapping the remote
display or selecting **Exit full screen** brings it back. Mobile text
entry sends physical key events for a US layout. The session closes when you
leave the view or background the app. Full-screen terminal rendering and
remote package management also remain pending.

## Local verification

Run from the repository root with Go, a C compiler, a C++17-capable compiler,
CMake 3.22 or later, and Qt Quick installed.

Run the keyboard and right-to-left target picker fixture with Qt's Quick Test runner.

```sh
QT_QPA_PLATFORM=offscreen QT_QUICK_BACKEND=software \
  qmltestrunner -input src/dockpipe-mobile/tests
```

```sh
mobile_build="$(mktemp -d)"
GOWORK=off go test ./src/dockpipe-mobile/...
GOWORK=off go build -buildmode=c-archive -ldflags='-X main.previewPairingMode=enabled' \
  -o "$mobile_build/dockpipe_mobile_transport.a" ./src/dockpipe-mobile/bridge
qt-cmake -S src/dockpipe-mobile -B "$mobile_build/preview-app" \
  -DCMAKE_BUILD_TYPE=Debug -DCMAKE_CONFIGURATION_TYPES=Debug \
  -DDOCKPIPE_MOBILE_PREVIEW_BUILD=ON \
  -DDOCKPIPE_MOBILE_PREVIEW_TRANSPORT_LIBRARY="$mobile_build/dockpipe_mobile_transport.a"
cmake --build "$mobile_build/preview-app" --config Debug
```

The iOS and Android preview scripts generate Debug-only qualification projects.
Use a clean, separate build directory when switching between preview and
Release, or when replacing an older project that cached its transport without
a build mode. Build the Release Go transport without the preview linker flag
and configure with `DOCKPIPE_MOBILE_PREVIEW_BUILD=OFF`.
Pass the resulting archive through `DOCKPIPE_MOBILE_GO_ARCHIVE` or the Android
shared library through `DOCKPIPE_MOBILE_GO_SHARED_LIBRARY`. Release builds
use owner-enrolled device credentials. Their Go transport rejects saved
test-network enrollments.

The tests use a loopback HTTPS broker with disposable identities. For an
interactive preview test, start the isolated broker with a certificate trusted by
the client and a new scratch directory:

```sh
GOWORK=off go run ./src/dockpipe-mobile/testnet \
  --origin https://127.0.0.1:47831 \
  --cert /path/to/test-certificate.pem --key /path/to/test-key.pem \
  --scratch "$mobile_build/test-network"
```

For a phone test, use a reachable test origin and pass its interface and port
with `--listen`. Render the private `pairing-qr.txt` as a QR code and choose
**Scan pairing code** on iOS or Android. Android uses Google Code Scanner
through Google Play services. If the scanner is unavailable, copy the
link and choose **Paste pairing link**. The code expires after 15 minutes and
can be redeemed once. The test link pins the server certificate for its HTTPS
origin. iOS remembers the validated enrollment in Keychain after a successful
pairing. Android and desktop preview builds keep sign-in in memory.
If pairing fails and session revocation remains unconfirmed, use the retry
action in the iOS revocation warning when it is available. This action uses
protected recovery and needs neither a saved network nor a new pairing code.
On Android and desktop, or when iOS could not retain recovery, ask the network
owner to revoke the device's access.
For Files, Git, System, Containers, Apps, Workflows, and Browser qualification,
install Git 2.28 or later and add `--remote-views`. This starts a worker in
the disposable directory with sample resources, an installed workflow, and a
background app. Open the
printed Browser address through `preview-workstation` to read its loopback
document. A Remote Desktop session requires a separately authorized sender.
The fixture also serves an `/interactive` page with an external script and a
form that verifies its session cookie. Use this with a browser that can prove
its requests use the authorized proxy.

### Interactive Browser host

The renderer runs on a Linux paired worker with Chromium, bubblewrap, and
socat installed. Run `dockpipe remote browser-host --chromium /absolute/path/to/chromium`
as a standard user on that worker. Configure the worker's independent network
permission to advertise `"browser_renderer": "127.0.0.1:47630"`. Allow that
exact address and the website destinations in the mobile client's
`browser.connect` grant. See the [network relay setup](../../docs/runtime/network-relay.md).

The browser runs in an isolated network namespace with a fresh profile.
The mobile session authorizes each renderer request through the broker.
Leaving the page or signing out ends the renderer session. Downloads,
clipboard integration, and physical-device qualification remain open.

iOS qualification requires full Xcode, the matching Qt iOS kit, and a
development-signed build for a registered device. Android qualification uses
the Qt Android kit for the phone or emulator ABI, with its supported Android SDK,
NDK, and JDK. Build the Go archive for the same SDK and architecture as the app.
Verify sign-in, restricted inventory, refresh after connection loss, and
sign-out on each target. See the [Qt iOS requirements](https://doc.qt.io/qt-6.10/supported-platforms.html#ios)
and [Qt Android setup](https://doc.qt.io/qt-6.10/android-getting-started.html).

### Build on an Apple silicon Mac

Use the Qt iOS device kit for a phone build or the ARM64 Qt iOS Simulator
kit for a simulator build. Install the matching Qt macOS host tools alongside
either kit. The build selects full Xcode locally through `DEVELOPER_DIR`.

```sh
bash src/dockpipe-mobile/build-ios.sh iphonesimulator /path/to/qt-cmake /path/to/build
```

For a development-signed phone build, use the `iphoneos` target and set
`DOCKPIPE_IOS_TEAM` to an already configured Xcode development team. A
simulator build can validate the app and test-network sign-in. Test the
Secure Enclave diagnostic on a development-signed iPhone using the
[device approval instructions](#device-approval-design). Production approval
is still pending.

Set `DOCKPIPE_EXPERIMENTAL_IOS_WEB_BROWSER=ON` for an isolated iOS debug
qualification build with iOS 17 or later. The interactive viewer uses the
phone's HTTPS trust and App Transport Security policy and accepts HTTPS DNS
hostnames. Use an isolated test network and public-trust HTTPS content.
The simulator reached its loopback origin directly despite disabled proxy
failover, so the experiment rejects loopback and numeric page addresses. A
separate Simulator fixture used an HTTPS hostname and verified proxy
authentication, script loading, and form submission with a cookie. After the
proxy stopped, the page failed to load. Default enablement still requires
device egress qualification.

### Android debug APK

With JDK 17, Android SDK 36, build tools 36.0.0, NDK 27.2.12479018, and
Qt 6.10 for Android plus the matching Qt host tools installed, run:

```sh
export ANDROID_SDK_ROOT=/path/to/Android/sdk
bash src/dockpipe-mobile/build-android.sh arm64-v8a /path/to/qt-cmake /path/to/build
```

Use `x86_64` with the matching Qt kit for an x86-64 Android emulator.
The script builds a Go transport shared library and a debug APK for each chosen
ABI in a separate build directory. Install the APK with `adb install`.

## Signed workflow decisions

When a foreground broker has `--forward-enroll` enabled, signing in after
QR pairing offers **Set up with biometrics**. The phone signs an enrollment
challenge with its hardware key. Compare the two groups of digits on both
devices, then confirm on the desktop only if they match. Never send the QR
or enter a fingerprint. Each workflow still needs a separate approval.
Android keeps a single pending owner pairing in memory until connection,
discard or process exit. A new session needs pairing again after sign-out.

**Workflows → Review secret access** shows the signed-in scoped client
fingerprint and requests the current broker review. The owner must pin
that fingerprint for an exact sender scope. Follow the
[broker setup and decision procedure](../../docs/runtime/remote-nodes.md#require-a-decision-from-another-device).
Verify the target, source, environment and binding names before deciding.
Approval requires the broker to pin the biometric key as well as the client
fingerprint. Each affirmative decision includes a signature bound to that
review. Denial only requires the signed session. Cancellation, expiry and
unavailable hardware cannot authorize execution.

### Offline biometric check

Use separate build directories and a development signing team for iPhone.
The diagnostic uses a separate application ID and synthetic challenges.
It needs no broker, pairing, workflow or vault.

```bash
DOCKPIPE_BIOMETRIC_CHECK=ON bash src/dockpipe-mobile/build-ios.sh iphoneos "$IOS_QT_CMAKE" "$PWD/build/check-ios"
DOCKPIPE_BIOMETRIC_CHECK=ON bash src/dockpipe-mobile/build-android.sh arm64-v8a "$ANDROID_QT_CMAKE" "$PWD/build/check-android"
```

On an enrolled phone, tap **Run one check** three times. Approve the first
two independent prompts and cancel the third. Expect **2 of 3 checks verified**.
A missing prompt or a successful third check fails qualification. Android
requires a hardware-backed key with strong per-use authentication. A software
emulator can exercise refusal but cannot qualify physical hardware. Test the
paired decision separately with a disposable workflow and both pins.

## Device approval design

The phone should show the exact operation, target, and requested access before
the user chooses Approve or Deny. Approval needs a separate device enrollment
and an explicit grant from the broker. On iOS, use LocalAuthentication and a
Secure Enclave signing key with per-use biometric authorization. On Android,
use BiometricPrompt and a hardware-backed Keystore key with per-use
authorization. Desktop integrations continue through the shared OS-auth
boundary for macOS, Windows Hello, and Linux polkit. A host administrator
explicitly enables phone approval for each supported operation.

| Host | Authorization integration |
| --- | --- |
| Linux | Use a dedicated polkit action or an adapter for a specifically configured PAM service. |
| macOS | Use a dedicated Authorization Services right whose authorization plug-in verifies and consumes the approval for that operation. |
| Windows | Use a locally installed Dockpipe service for allowlisted operations that an administrator has delegated to it. Windows Hello and UAC remain the native paths for interactive sign-in and elevation. |

The phone decides whether to approve the identified operation. The host
applies its current permissions and can still require interactive consent.
Approval applies to one operation and expires after at most two minutes.
Combine this with the broker's current device grant and host policy before
dispatch. An offline host or unavailable approval service must fail closed
or offer the existing local authorization flow.

The broker should issue a short-lived challenge tied to the request digest,
target, privilege, tenant, policy revision, and enrolled device. It verifies
the signature and current grant, consumes the challenge once, and records the
decision. A changed operation needs a new review. Policies that require a
specific authenticator need verifiable authenticator evidence. The executor
checks the approved operation and current authorization before acting.
If a service displays a code, use it to match the request shown on the host
to the request on the phone. The biometric-gated signing key supplies the
approval proof. Send only the decision and signed challenge to the broker.

The shared verifier checks the signed request and consumes it once in a live
request record. The broker must own that record, generate a fresh nonce for
each request, and invalidate pending requests on restart so an old decision
cannot be consumed again.

On a physical iPhone running the iOS debug build, open **Settings → Approval diagnostics**
and select **Face ID test**. Review the operation, then tap **Approve with Face ID**.
The default test creates a fresh Secure Enclave key and verifies a one-time
signed decision on the phone. Try canceling the prompt before accepting a
fresh request to verify both outcomes.

For a broker-backed preview, compile `testnet/pamprobe/main.c` on Linux with
the Linux-PAM development headers and link with `-lpam`. Start the disposable
test network with `--pam-probe` pointing to the compiled executable and sign
in on the iPhone with the generated invitation. Open **Settings → Approval diagnostics**,
select **Linux PAM test**, and tap **Approve with Face ID** to review one action
and write a verification receipt on the Linux test host. The broker
binds the signed decision to the session and action and consumes it once.
The host uses `pam_authenticate` with a private `dockpipe-mobile-preview`
service configuration. The PAM verifier checks the signature and exact action
again before the host writes a receipt. The preview leaves `/etc/pam.d` alone
and uses an ephemeral session and device key.

Persistent device enrollment, Android biometric prompting, installed host
policies, and the macOS and Windows authorization integrations remain open.

## Background approval notifications

Foreground review uses the signed network session on every build. For native
alerts, see [operator configuration](../../docs/runtime/remote-nodes.md#optional-push-delivery).
Choose **Enable approval notifications** in the signed-in phone menu. This
registers a route in broker memory. Background lock ends the session but can
keep alerts for your enrolled biometric key for up to eight hours. Tap the
notification and unlock the paired network to review the request. Approving
requires a fresh biometric check. Sign out explicitly to stop delivery.

- **iOS** — For a dedicated signed build, set `DOCKPIPE_APNS_ENTITLEMENTS` to
  an absolute external entitlements file with the correct `aps-environment`.
  Use a matching App ID and provisioning profile with Push Notifications.
- **Android** — Set `DOCKPIPE_FIREBASE_RESOURCES` to an external Firebase
  Android string resources XML for the application ID, including
  `google_app_id`, `google_api_key`, `gcm_defaultSenderId` and `project_id`.
  Use client resources only. Provider credentials belong on the broker.

The build scripts pass these settings through to CMake. Use a fresh build
directory when switching projects or disabling push. The offline biometric
diagnostic excludes registration. Qualify a real device with the app in the
foreground, background and terminated. Test notification denial, expiry, a
different account and a desktop decision before tapping. Only a fresh matching
request may display action buttons. Verify biometric cancellation and OS
denial separately from provider delivery.

## Native macOS approval preview

The receipt fixture in `testnet/macosprobe/main.c` checks the exact
`com.dockpipe.preview.mobile-approval` right before calling
`AuthorizationCopyRights`. A missing right or unexpected mechanism fails
closed before requesting authorization. The fixture requires a private
scratch directory and writes one receipt only after Authorization Services
grants the specified right. Compile it on a Mac with
`clang -Wall -Wextra -Werror main.c -framework CoreFoundation -framework Security`.

The test plug-in uses `ReceiptPolicy.plist` for the dedicated right.
Start the disposable broker as an unprivileged user with `--macos-probe`
pointing to the compiled receipt probe. It creates a temporary P-256 signing
key and publishes the corresponding public key and private spool location
in `macos-policy.json`. The administrator installs it as
`/var/db/com.dockpipe.preview.mobile-approval/policy.json` for the dedicated
right alongside the plug-in. Set the directory owner to root and mode to
`0700`. Set the policy owner to root and mode to `0600`. For a fresh
enrollment, stop the old preview broker and retire its policy before removing the root-owned
`/var/db/com.dockpipe.preview.mobile-approval/consumed` marker. Activate the
new policy only after this reset. Keep the marker while its policy is active
to prevent reusing an approval.

The broker checks the phone's signed decision, then signs the same action
and phone proof for the native plug-in. The plug-in reads the root-owned
policy, verifies both signatures with Apple's Security framework, and uses
a root-owned marker to consume the approval once. Only after Authorization
Services grants the right does the probe write the receipt. Qualify the
dedicated right with approval, denial, expiry, and replay cases.

## Network pairing plan

The disposable iOS preview supports single-use QR codes. For self-hosted
networks, start from **Connect to a network**. An administrator
on that network issues a short-lived, single-use pairing invitation. The phone
can scan a QR code or open the invitation link. For a phone with a known broker
address, allow entering the address and a pairing code. Confirm the network and
broker identity before enrolling the phone's device key. The broker should
show the pending phone alongside other pairing requests and let an authorized
administrator approve its access. Enroll phones as clients with their own
revocable permissions for environment access and action approval.

Managed networks can use OpenID Connect for user sign-in and apply the same
broker-side device enrollment and grants. The JSON invitation is specific to
the disposable mobile preview.


### Connect an iPhone to a self-hosted broker

1. In the iPhone app, choose **Set up a self-hosted network**. Enter the HTTPS
   broker address, a name for the phone, and the public broker key obtained
   from the network owner. An owner can share those values as a
   `dockpipe://pair?origin=...&node=...&key=...` link or QR. Scanning fills the
   setup form. Review the address and choose **Request pairing**.
2. Open pairing on the broker. Compare the displayed code with the one on the
   phone, then choose the machines and features the phone needs.
   Enter permitted workspace or other scope IDs where requested. Confirm with
   the broker's registered security key to save the selected access.
3. Return to Dockpipe on the phone and choose **Check pairing**, then **Connect**.
   The app automatically saves the network for biometric unlock. A pending
   request can be resumed from **Pending networks** with the same device identity.

If the app stops during activation, resume the same pending entry. A new
successful activation replaces any earlier session for that client key.
Discarding the pending entry removes the device's enrollment for resuming
setup and can leave an issued broker session active. If the pending entry is
unavailable or activation cannot be resumed, ask the network owner to revoke
the device. A preview pairing interrupted before local storage can also
require owner revocation.

Pairing stores the device and scoped client credentials in iOS Keychain. The
broker continues to enforce the scoped grant and can revoke it independently of
the phone’s local lock. Named hardware-key and external OIDC sessions require
their sign-in flow on mobile before those named accounts can connect.

Linux PAM and macOS Authorization Services approvals currently use dedicated
preview host policies. Production use needs a registered Face ID approval key
linked to the enrolled phone, host-originated requests limited to configured PAM
services and macOS rights, and an in-app approval queue.

### Saved networks on iOS

The sign-in screen lists previously paired networks by broker hostname. Tap a
network and use Face ID or Touch ID to unlock it. Use **Add network** to scan
another invitation or paste its link. Successful pairing saves the network
automatically. The app reports a save failure on the sign-in screen. Use
**Switch network** in the navigation drawer or **Lock network** in Settings to
return to the list. Backgrounding the app also locks a saved network. The sign-in
screen and Settings show the app build number.

Dockpipe saves the enrollment in iOS Keychain with biometric access control.
It keeps the broker address in a separate Keychain entry so the sign-in screen
can show saved networks before Face ID authentication. Unlocking asks the broker for a fresh scoped session using the saved enrollment.
If the broker revokes the enrolled device, biometric authentication cannot
restore access. Privileged changes remain subject to the broker's approval
policy.

Use the remove button beside a saved network to erase its enrollment from this
iPhone. To revoke a phone's access across the network, an administrator removes
its device grant from the broker. Other saved networks stay available.

Qualify this with two saved networks. Force-quit and reopen the app, unlock
each network without a new QR, and verify each shows its own allowed
environments. Cancel authentication and verify remote views stay locked.
Revoke one device or membership on the broker and verify it cannot unlock
while the other network remains usable. Remove one entry and verify its key
is gone and it stays removed after relaunch.
