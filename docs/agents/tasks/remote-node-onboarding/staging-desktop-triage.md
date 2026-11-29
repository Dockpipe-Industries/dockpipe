# Dockpipe 0.6.41 staging desktop issues

These reports cover the staging desktop app on Apple Silicon macOS and
Windows 11. Source inspection identifies some causes. Each issue needs
its own verification.

The first source changes cover the remote workspace menu, Connection setup,
the Files editor and Notifications layout, the macOS permissions card, and
the Homebrew dependency warning. Native follow-up includes remote PipeLang
analysis, the on-machine service update failure, and both macOS app entries.

Five Linux Qt suites passed with the changes applied to the staging source,
including the launcher fixture and the local editor with the native PipeLang
compiler. The Homebrew generator passed 23 tests. Remote folder contents
and the permissions card still need verification on macOS.

The Windows follow-up passed the Linux Qt launcher, Git, window controls,
and two remote security suites. Native Windows cursor behavior, performance
timings, and broker unlock still need separate qualification.

The same follow-up includes installing and upgrading the Windows boot worker,
rechecking job pickup from the installed Windows client, and qualifying the
shared network and target selectors. Track the implementation and installed
acceptance checks in [Windows boot worker](pairing-and-managed-broker.md#windows-boot-worker),
[bidirectional remote testing](bidirectional-remote-testing.md), and
[connection groups](connection-groups.md). The simple groups use online worker
presence. Cloud account and enterprise networks and managed broker backups
remain follow-on work.

## 1. Remote workspace picker is disabled

- **Observed.** With a remote computer selected in Files, the workspace
  dropdown could not be opened to choose another folder.
- **Confirmed.** [MainWindowRemote.cpp](../../../../src/dockpipe-app/src/shell/presentation/MainWindowRemote.cpp)
  disables the workspace button for remote selections.
  [The workspace menu](../../../../src/dockpipe-app/src/shell/presentation/MainWindow.cpp)
  lists local folders only. The machine menu already has the remote
  computer's granted roots.
- **Acceptance.** Open the workspace dropdown on a remote computer. Switch
  between two granted folders and verify that Files shows each folder's
  contents. Exercise the locked or revoked case and the unsaved-edit guard.

## 2. Connection setup duplicates warnings and obscures roles

- **Observed.** When both background services needed updates, Connection
  setup showed the same warning twice, followed by broker and worker update
  buttons. It was unclear what this computer did or which manager it used.
- **Confirmed.** [RemoteWidget.cpp](../../../../src/dockpipe-app/src/remote/presentation/RemoteWidget.cpp)
  reused the same warning and omitted the worker summary when both roles
  were configured. The [remote info response](../../../../src/lib/application/internal/remotecmd/info.go)
  gives a worker's paired name and its manager's configured address. An
  external manager's computer name is unavailable from that response.
- **Acceptance.** Explain whether this computer manages connections,
  receives work, or does both. Show where it gets work. Use the known
  manager's computer name, the hosting provider where available, or the
  configured address when machine identity is unavailable. Put each
  service's warning beside its action. Exercise both roles independently
  and together, including a computer whose worker uses a different manager.
- **Separate failure.** The screenshot also showed an unfinished service
  update. Capture the selected role and update details on a controlled
  retry. Verify the intended service restarts and pairing still works.

## 3. PipeLang disconnection belongs in Notifications

- **Observed.** Files showed “PipeLang language server disconnected” and
  server controls with no file open and while editing a plain text file.
- **Confirmed.** [FileEditorWorkspace.cpp](../../../../src/dockpipe-app/src/files/presentation/FileEditorWorkspace.cpp)
  inserts the controls above the editor.
  [PipeLangEditorSession.cpp](../../../../src/dockpipe-app/src/files/presentation/PipeLangEditorSession.cpp)
  initializes the row to disconnected.
- **Acceptance.** Keep the editor clear. Report a failed connection or
  unexpected exit in app-wide Notifications. Keep configuration and recovery
  reachable. Ordinary startup before a connection attempt shows no alert.

## 4. The first file opens too far down in Files

- **Observed.** Opening the first file left a large blank region above the
  tab and text. The empty-state hint appeared clipped before a file opened.
- **Source lead.** The PipeLang controls and the editor splitter share the
  same vertical layout in [FileEditorWorkspace.cpp](../../../../src/dockpipe-app/src/files/presentation/FileEditorWorkspace.cpp).
  Verify how height is allocated when the first tab appears.
- **Acceptance.** The first tab and text pane start below the document
  toolbar and fill the available editor height. Check the empty state,
  first open, closing the last tab, and both explicit split directions at
  a normal macOS window size.

## 5. PipeLang needs to work on local and remote files

- **Observed.** The editor showed disconnected. The sequence that triggered
  the disconnect and the installed tool paths are still unknown.
- **Confirmed.** The [editor setup](../../../packages/editor-extensions.md)
  requires selecting local Node, language server, and compiler executables.
  [Remote Files](../../../../src/dockpipe-app/src/files/presentation/WorkspaceFilesController.cpp)
  uses virtual absolute paths. The [language client](../../../../src/dockpipe-app/src/files/infrastructure/PipeLangLanguageClient.cpp)
  currently turns document paths into local file URIs.
- **Acceptance.** Verify hover and diagnostics after an unsaved edit in a
  local PipeLang file and in a granted remote workspace. Check that imports
  resolve in the selected workspace, same-named files on different machines
  produce diagnostics for the right buffer, and switching folders clears
  stale results. Keep tool selection trusted and remote reads within grants.
  Verify startup with the installed staging distribution.

## 6. The macOS permissions panel has inconsistent styling

- **Observed.** Settings → General showed a gray permissions panel with its
  heading across the border. Nearby cards placed their headings inside.
- **Confirmed.** [SettingsDialog.cpp](../../../../src/dockpipe-app/src/shell/presentation/SettingsDialog.cpp)
  uses a shared themed card for neighboring sections.
  [DesktopPermissionsWidget.cpp](../../../../src/dockpipe-app/src/native-desktop/presentation/DesktopPermissionsWidget.cpp)
  uses a native group box for this panel.
- **Acceptance.** Verify that the permissions card matches its neighbors
  in light and dark themes. Both permission rows fit, and Request access,
  Open System Settings, and returning to the app work on macOS.

## 7. Homebrew prompts and duplicate app entries after upgrade

- **Observed.** Homebrew reported upgrading from 0.6.30 to 0.6.41. The
  session showed a GitHub Keychain prompt from the Git credential helper,
  a Terminal app-modification notice, and a signer-change warning.
  Spotlight showed two Dockpipe entries. One was reported broken and the
  launched version looked older than expected. A prior development copy
  was suggested as a possible explanation.
- **Open questions.** Identify the Git operation requesting credentials.
  Resolve both Spotlight entries to bundle paths, versions, and signing
  identities. Determine whether the second entry refers to a live bundle
  or a stale search result.
- **Follow-up evidence.** The staging tap and cask can be read anonymously.
  The cask generator now uses the supported syntax for its existing
  macOS Ventura minimum. The credential prompt and duplicate entry still
  need an on-machine trace.
- **Acceptance.** Reproduce a clean staging install and an upgrade from
  the prior staging version. Verify public tap and artifact access without
  a GitHub login prompt, then open the installed app and check its version.
  Identify the owner of each app entry and verify Homebrew handles the
  bundle it owns. Diagnose the permission and signer warnings separately.

## 8. Windows resize cursor is missing at the window border

- **Observed.** Hovering near the Dockpipe window edge gives no visual
  indication that it can be resized.
- **Source fix.** [WindowChrome.cpp](../../../../src/dockpipe-app/src/shared-ui/presentation/WindowChrome.cpp)
  uses the same edge calculation for the Windows cursor and Qt's
  system resize gesture. The Qt 6.10 Windows backend routes the cursor
  message through the native filter and supplies the screen cursor position.
  [Windows cursor message](https://learn.microsoft.com/en-us/windows/win32/menurc/wm-setcursor) ·
  [Qt Windows source](https://raw.githubusercontent.com/qt/qtbase/6.10/src/plugins/platforms/windows/qwindowscontext.cpp)
- **Acceptance.** In a restored Windows window, hover over each edge
  and corner and drag from each direction. Move into the window and
  verify the normal cursor returns. Repeat at 100% and 150% display
  scaling and confirm maximized and full-screen windows show no resize
  cursor.

## 9. Windows Unstaged Files can stop responding to input

- **Observed.** Scrolling and clicking sometimes stop working, especially
  in Git → Unstaged Files.
- **Confirmed.** [ProjectGitWidget.cpp](../../../../src/dockpipe-app/src/git/presentation/ProjectGitWidget.cpp)
  disabled both changed-file lists and folder trees during a Git command,
  including read-only comparisons. The source fix keeps them interactive,
  prioritizes the latest selection, and cancels obsolete local comparisons.
- **Acceptance.** While a slow comparison or refresh is in progress,
  scroll in list and folder views and click through several files. The
  latest file should open, any stale result should be dropped, and write
  actions should continue to require a current review.

## 10. Windows change previews take three to five seconds

- **Observed.** A click in the changes list sometimes takes three to five
  seconds before the diff appears. This was reported on Windows.
- **Source lead.** A [comparison](../../../../src/lib/infrastructure/workspacegit/git_review.go)
  revalidates the [whole workspace snapshot](../../../../src/lib/infrastructure/workspacegit/git_snapshot.go)
  before and after generating a patch. Each snapshot launches multiple Git
  processes and fingerprints changed content. The slow stage on Windows
  still needs measurement.
- **Baseline.** A Git Trace2 run on a one-file Linux fixture with the
  0.6.41 CLI counted eight Git processes for status and seventeen for
  one comparison. That establishes the amount of process work even
  on a small repository.
- **Source fix and measurement.** The snapshot runs two independent Git
  reads together at a time while preserving its before-and-after review
  checks. In seven alternating trials on a one-file Linux fixture, the
  median comparison dropped from 482 ms to 371 ms with 25 ms of simulated
  latency per Git process. Without injected latency it dropped from 26 ms
  to 22 ms. The snapshot and comparison responses matched the baseline.
  The Git package and CLI tests passed under the race detector, and the
  Windows x64 Git test binary cross-compiled. Native timing is pending.
- **Measurement fixture.** Run the matching desktop build's
  `project-git-test --measure-changes 2` and
  `project-git-test --measure-changes 300` with `DOCKPIPE_GIT_TEST_CLI`
  pointing to that build's CLI. The fixture emits selection-handler time,
  click-to-diff time, and whether the list stays enabled. Start a fresh test
  process for each cold sample set. Samples after the first recorded diff
  are repeated selections within the same workspace. Apply the same
  measurement fixture to the baseline and candidate desktop builds.
  In the Linux offscreen fixture, all eight selected diffs appeared and the
  list stayed enabled throughout. The candidate took 38–43 ms with four
  changes and 51–56 ms with 302 changes.
- **Acceptance.** Measure click-to-diff time before and after on the same
  Windows repository, with warm and cold runs and both small and large
  change lists. Measure CLI startup, snapshot validation, patch generation
  and UI rendering separately. Reduce the measured work while preserving
  stale-review protection and keeping input responsive.

## 11. Switching to Browser sometimes feels slow on Windows

- **Observed.** Selecting the Browser screen sometimes delays the page switch.
- **Source lead.** [MainWindow.cpp](../../../../src/dockpipe-app/src/shell/presentation/MainWindow.cpp)
  constructed Browser synchronously in the navigation handler. The source
  fix selects a lightweight loading view first and queues construction
  only while Browser remains selected. Cold and repeated switch times
  still need measurement on Windows.
- **Measurement fixture.** Run `remote-launcher-test --measure-browser`
  on the baseline and candidate in a native Windows desktop session with
  their matching Qt and browser runtime. Sample zero includes construction
  and loading a local loopback page. Samples one through seven measure
  switching back to the retained page. The fixture reports navigation-handler
  time, view availability, and completion of a renderer round trip.
  Seven alternating Linux offscreen runs compared synchronous and deferred
  construction in otherwise identical builds. The median first navigation
  handler returned in 44.6 ms before and 0.5 ms after. Median view availability
  was 52.9 ms before and 50.6 ms after, and the first renderer round trip took
  150.2 ms before and 148.6 ms after. Repeated renderer round trips were about
  17 ms on both paths. The Browser timing mode and full offscreen launcher
  suite also passed in a fresh build of the current checkout.
- **Acceptance.** Measure click-to-page and click-to-interactive on first
  and repeat switches. Make navigation respond promptly during startup,
  and reduce the measured initialization cost without losing tabs or
  warming unused browser instances during normal startup.

## 12. Windows shows the OS-owned remote security banner

- **Observed.** On a separate Windows work PC running the latest release
  available to the reporter, Settings → Security offered an Unlock
  button. Clicking it failed with an OS-owned storage error and printed
  raw command logs inline. The installed build has not been read back.
- **Source distinction.** Windows can run a paired worker. The banner
  reports local broker operator authority. The implementation in the
  reported release returned an unsupported-storage error for that role.
  Check the installed build and machine role when comparing the two cases.
- **Source fix.** Settings hides commands and policy controls when local
  authority is unavailable, explains where a paired worker's remote access
  is managed, and keeps logs behind Technical details. On Windows the
  unlock button names Windows Hello. A broker without idle detection
  shows that the countdown starts at unlock.
  The Security widget and full launcher tests passed offscreen. All
  strings in the Security widget and remote access monitor, as well as
  the Browser loading label and main-window unlock action, match Qt
  extraction across all shipping catalogs. The full catalog comparison
  still finds 47 source strings missing from other triage changes.
- **Authority transport.** The [Windows named pipe](../../../../src/lib/infrastructure/remote/security_transport_windows.go)
  uses a random address published in a private state file. Each side
  checks the other's Windows account and session. The broker retains
  the verified process identity for the exchange, and its private lock
  excludes a second authority. A fixture covers status, proof refusal
  while locked, fixture-authorized unlock, and relock through the pipe.
- **Native unlock implementation.** The Windows 11 broker stores authority
  state in the account's Local App Data known folder and prompts through
  [Windows Hello](https://learn.microsoft.com/en-us/windows/win32/api/userconsentverifierinterop/nf-userconsentverifierinterop-iuserconsentverifierinterop-requestverificationforwindowasync).
  It verifies that the broker and requester share the unlocked local console
  before opening the prompt and again before accepting its result. Cancellation
  or any result other than Verified denies access. Windows uses the existing
  fixed timeout from unlock. See the
  [remote access contract](../../../runtime/remote-nodes.md).
- **Background broker.** Windows uses the existing account-scoped Task
  Scheduler registration and packaged background launcher for the broker.
  The broker and worker keep separate task identities. A broker replacement
  uses the existing reviewed replace flow and waits for authority readiness.
- **Verification.** Focused Linux service, authority, IPC, and operator
  tests passed under the race detector. The Windows Hello, service task,
  launcher, and IPC tests cross-compiled on Windows x64 and ARM64 targets.
  The CLI and Windows background launcher built for both targets. The
  transport also cross-compiled for macOS ARM64. The installed Wine
  runtime lacked a DLL required to start the Go test binary. On November 25
  the paired Windows 11 qualification box reported unavailable and was
  absent from the live feature catalog. The alternate Windows VM worker was
  also unavailable. Its macOS host was online with Docker capabilities.
  The earlier local Windows VM had no running instance or retained disk in
  the recorded test location. Native verification of issues 8–12 is
  blocked pending an accessible Windows desktop session.
- **Follow-up after broker unlock.** On November 25 at 2:08 p.m. Toronto
  time, the broker still listed the Windows worker as paired, with no live
  monitoring snapshot or feature entry. A PipeLang Windows job had been
  queued since 2:00 a.m. and had not started on this broker. The most
  recent successful job for that worker was on November 24. This shows
  that the broker could not currently reach the worker for qualification.
  The November 25 recheck at 3:12 p.m. Toronto time also found no live
  Windows snapshot. The original five-issue goal remains blocked on native
  Windows evidence. Blue/green routing and bidirectional testing are
  separate work items in the onboarding task index.
- **Acceptance.** Record the installed version, local broker/worker roles
  and security-status result. A worker-only machine should receive
  role-appropriate guidance. On the broker, verify the real Windows Hello
  prompt, successful unlock and operator action, rejected or cancelled
  verification, lock and expiry, screen lock, sleep and restart, refusal from
  a different Windows account or session, and a background broker update
  through the installed desktop.
- **Windows authority requirements.** The broker and client need
  authenticated local IPC with Windows account and session identity.
  The policy and authority state need the OS user's access controls.
  The authority must accept only an OS-verified interactive unlock for its
  user, and fail closed on cancellation, a different account or session,
  ambiguous workstation lock or sleep state, and authority restart.

## 13. Unlock remote access dialog clips its text and buttons

- **Reported on all platforms.** The **Unlock remote access** dialog can
  cut off the end of the auto-lock explanation and the bottom of both
  **Cancel** and **Unlock remote access**. The November 25 screenshot
  shows the prompt over the Git review screen.
- **To reproduce.** Open the unlock prompt while remote access is
  auto-locked. Check whether the full explanation and both buttons fit.
- **Source fix.** The explanation wraps in a scrollable area sized to the
  screen. Both action buttons sit below that area. The prompt shows the full
  status text, including updates received while it is open.
- **Verification.** The Linux Qt remote access monitor test passed in the
  dark theme and at 150% scale in the light theme. It replaces the status
  with a long message while the dialog is open, checks that the text scrolls
  and both buttons stay within the dialog, and exercises cancel and unlock.
  Native Windows and macOS layout checks remain open.
- **Acceptance.** On Windows, macOS, and Linux, verify that the full
  explanation wraps and remains readable and that both buttons are fully
  visible and usable. Repeat with a longer status message, larger text or
  display scaling, and a smaller window. If the available height is tight,
  the text should remain reachable and the actions should stay accessible.

## Suggested order

1. On Windows, verify resize and Git input, then profile change previews
   and Browser navigation. Check the security banner against the
   installed build and machine role during the same session. Verify the
   unlock dialog layout on Windows, macOS, and Linux.
2. Verify remote workspace switching and Connection setup, then
   investigate the service update failure.
3. Verify the Files layout and notification placement, then qualify
   PipeLang on the host and on a remote workspace.
4. Verify the macOS permissions card and reproduce the Homebrew upgrade.
