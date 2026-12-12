# Dockpipe dialogs

Use [ContentDialog](src/shared-ui/presentation/ContentDialog.h) for a form or
confirmation whose size follows its content. Give the dialog one descriptive
title, pass the body and action row separately, and let the shared frame manage
overflow. A preview, editor or terminal can keep its own scroll area when
scrolling is part of that control's purpose. [Form patterns](FORM_PATTERNS.md)

Open a dialog with the owning window and the control that opened it. For new
nonblocking callers, connect the result before calling `openFor`. Start focus
on the first logical input, or on the safe dismiss action for destructive
confirmation. The shared frame restores the opener's focus after dismissal
when that control is still available.

| Pattern | Placement and behavior | Example |
| --- | --- | --- |
| Settings and data entry | Put the named fields and help in the body. Keep Save or Launch and Cancel in the action row. Preserve values when reflowing and while a recoverable error is shown. | [Terminal settings](src/terminal/presentation/TerminalSettingsDialog.cpp) and [workflow settings](src/catalog/presentation/WorkflowLaunchDialog.cpp) |
| Confirmation | Describe the action and specific item in the body. Use the action verb on the confirmation control, and keep Cancel or Close in the same row. | [Dependency changes and recovery](src/packages/presentation/DependencyChangeDialog.cpp) |
| Destructive confirmation | Show the affected scope or resource and the consequence. Start focus on Cancel and preserve the owning feature's permission checks. | The dashboard removal and file removal prompts |
| Multi-step setup | Show the current step and its required inputs. Keep Back and Continue in the action area when both are available. Restore the previously entered values when returning to a step. | Machine setup and pairing |
| Preview, progress and error | Keep actions visible while the body grows or scrolls. State whether dismissal stops a local wait or cancels an admitted operation. Preserve any confirmed result separately from the local dialog outcome. | [Remote workflow review](src/execution/presentation/RemoteRunDialog.cpp) |

The shared frame follows the app theme. Review the same title, intentional
primary action, focus indicator and scroll boundary in Light and Dark. At
compact width, stack long action labels where needed and use wrapped form
labels. [Light and dark reference controls](VISUAL_FOUNDATION.md#reproduce-the-reference)

## Entry points and migration status

| Surface | Entry points | Current handling |
| --- | --- | --- |
| Terminal settings | Terminal header or terminal context menu, including dashboard terminals | Shared content dialog with nonblocking open, one outer scroll region, a fixed Save/Cancel row, and an intrinsic terminal preview. |
| Remote workflow review | Run on a remote machine from Workflows or a dashboard workflow widget | Shared content dialog with asynchronous completion. Closing stops the local command or wait. A remote submission may already have been accepted, and its status belongs to Activity. |
| Workflow settings | App launch and configure, Workflows launch and context menu, package workflow actions | Shared frame and field rows with field validation. The shell captures and revalidates the target and saved context before it uses the asynchronous result. |
| Edit Context | Internal dialog class | Shared frame and field rows. No launcher entry point currently constructs this class. |
| General settings | Settings from the rail, compact navigation menu, and application menus | Own dialog with page scroll regions. Discovery path rows reuse the shared form field. |
| Environment setup and access | Add Environment, VM and container setup, network setup, policy review, access rules and Blue/green targets | The environment chooser, VM and container forms, network setup and blue/green target management use the shared frame. Access-rule and policy editors retain their own review and authorization contracts. |
| Machine and remote security | Machines management, pairing, settings, enrollment, broker backup, unlock and credential prompts | Feature-owned setup, approval and status dialogs. Hardware key and system-browser handoffs retain their own focus and result contracts. |
| Remote desktop | Connection and recovery, Settings, display handoffs | Settings uses the shared content frame and asynchronous completion with the opening target. Feature-owned recovery dialogs and the detached desktop retain their native viewports and focus. |
| Dashboard | Add widget, app and workflow pickers, onboarding, rename, removal, dashboard settings | Existing picker and confirmation layouts. Dashboard panes own their live content. |
| Packages | Packages and Marketplace, provider installation, dependency confirmation and recovery | Shared content frame, persistent actions, and inline progress. Package tables and command output retain intrinsic scrolling. |
| Files and Git | New/rename/remove, unsaved drafts, editor tool setup, staged actions, commit preview, conflicts, hosted review | PipeLang server setup and Git discard review use the shared frame. Other file and repository prompts are feature-owned. Editors, review diffs, and embedded hosted review retain intrinsic viewports. |
| Logs, inventory and embedded consoles | Workflow logs and remote jobs, context logs, Containers inventory, command/terminal windows | Existing windows and viewports. Keep intrinsic scrolling and live output behavior when changing their chrome. |
| Workflow picker | Browse Workflows from the editor and workspace navigation | Shared content dialog with a persistent action row and a responsive list and preview. The native file chooser returns asynchronously. |
| Generic app prompts | Workflow input/confirmation requests, help/about, warnings and progress notices | Workflow prompts use the shared frame and asynchronous completion. A response belongs to its exact prompt and process attempt. General app messages also include feature-owned prompts. |
| Platform prompts | File and folder selection, OS permissions, native security and external sign-in | Dockpipe owns the caller, title, and focus handoff. The platform or provider owns the chooser, permission sheet or authentication interaction. |

### Packages and dependency changes

Packages and Install remote-access provider use the shared content frame.
The Installed and Marketplace tables retain their own scrolling, and the
Details pane remains reachable at compact widths. The action row stays visible
as metadata and status wrap. Uninstall confirms the exact selected package
with initial focus on Cancel. The local command is only started after checking
that the same package remains eligible. Closing during an operation requests
cancellation and waits for its result before dismissing the window.
[Package manager](src/packages/presentation/PackageManagerDialog.cpp)

Dependency update and recovery uses the shared frame for the request and
operation controls, with an independently scrolling output viewer. The
selected request has to pass the existing review for the matching action.
Closing during a running operation keeps the dialog open until the CLI reports
the outcome, so its recovery information can be reviewed.
[Dependency change](src/packages/presentation/DependencyChangeDialog.cpp)

## Review

Open the same dialog in the desktop layout and a short owner window. Open a
secondary tab, enter a value, then resize or toggle a section. Tab through the
visible controls, verify the action row stays reachable, and dismiss with Escape
where available. Verify that focus returns to the opener and that cancellation
preserves the owning feature's data. The [content form test](tests/ContentFormDialogsTest.cpp)
exercises short windows, a larger font, failed Save, preserved edits, and focus
restoration. Physical touch, platform-native prompts and screen-reader speech
require native review.
