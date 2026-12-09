# Operation feedback

Keep filesystem, Git, process, network and substantial data preparation on the owning asynchronous service or worker. Control admission and cancellation there. Use `OperationFeedback` in the initiating view. Start a ticket with the localized action status, set measured progress only when there is a known total, and finish with the reported outcome. Reset the ticket when the view or target changes. Keep duplicate submissions disabled while the operation is admitted.

## Status and errors

| Situation | Where to show it | Example |
| --- | --- | --- |
| The app is reading or preparing input | Show the short action status near the initiating control. The shared indicator appears for longer work. | Reading environment definitions or preparing a file tool. |
| The user can correct an input or recover in the current flow | Show the error near the field or action. Retain the draft, selection and focus. | A workflow input requires a value, or a prompt path cannot be opened. |
| The operation needs an immediate decision | Use the content dialog with a plain-language explanation, reachable actions and a safe dismissal target. Keep technical details available in the body. | Reviewing a remote workflow snapshot or confirming removal of an installed package. |
| A background operation fails or a foreground failure still needs attention after its initiating view closes | Publish a producer-owned item through Notifications. Use a stable ID for the target and condition. Update the item when its details change and clear it when the producer confirms recovery. | Refreshing Git or an environment inventory for a workspace. |
| The user cancels an operation | Mark the operation cancelled and restore its controls. Show Cancel only when there is a cancellation path. | Cancelling a local workflow, declining a prompt, or closing a terminal setup form. |

Show labels and outcomes in text so meaning survives without color. Keep a
measured percentage outside the thin progress track. Indeterminate work shows
only the action label and the indicator.
[Progress presentation](VISUAL_FOUNDATION.md#typography-and-progress)

The shared message and progress controls expose accessible names. Supported
Qt versions can announce the current visible message through platform
accessibility services. Notification announcements use the item’s title.
The inbox keeps its details available. Status changes stay separate from
keyboard focus.

## Verify an entry point

| Entry point | Owning path | Verification |
| --- | --- | --- |
| Environments manual refresh, activation and background inventory | `EnvironmentsPage` and `EnvironmentDefinitionsClient` | `environments-page` exercises delayed target replacement, foreground failure and background failure. |
| Git foreground actions and background status | `ProjectGitWidget` and `ProjectGitClient` | `project-git-async-feedback` exercises responsive navigation, failure identity, recovery and replacement. |
| File tools and language services | `FileToolsController`, `PipeLangEditorSession` and `PipeLangLanguageClient` | `file-tools` and `pipelang-editor` exercise stale preparation, editor dismissal and process cleanup. |
| Workflow editor CLI | `WorkflowEditorWidget` | `workflow-studio` closes the editor during active validation and verifies cleanup. |
| Workflow settings and interactive prompts | `WorkflowLaunchDialog`, `PromptDialog` and `SessionManager` | `qualification-workflow-launch`, `prompt-dialog` and `session-notification` check field feedback, safe dismissal and response ownership. |
| Notification grouping and detail dialogs | `NotificationBell` | `session-notification`, `content-dialog` and the native interaction walkthrough. |
| Package catalog and dependency changes | `PackageManagerDialog` and `DependencyChangeDialog` | `package-manager` and `dependency-change-dialog` check cancellation and recovery while dismissing. |

Use a delayed synthetic response to exercise input and navigation during work. Change the workspace or target before the result arrives, and verify the old result leaves the new view intact. Repeat a passive failure and recover it through the same producer. Inspect the inbox and verify the number of unresolved items follows the affected conditions. [Native keyboard and screen-reader walkthrough](INTERACTION_QUALIFICATION.md)

The native desktop app also includes platform file choosers, capture and embedding handoffs, browser helpers, and feature-owned confirmations. The [modal inventory](MODAL_INVENTORY.md) records their owners and migration status. Keep the host’s transport, permission and window lifecycle contracts when adding asynchronous cleanup. The command-line installation probe can wait for the CLI before opening any window. Docker snapshot collection and launching an installed desktop application use background workers.
