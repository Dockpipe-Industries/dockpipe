# List presentation

Use the Containers inventory as the reference for full-page lists. Put the heading and resource context first, then the supported search, filters and count. Keep the table and selected-item details in separate panes. At compact widths, display one pane at a time and keep the route back to the inventory visible. Retain the selected resource and active filters when the layout changes or when switching between Canvas and List.

Use `styleInventoryList` on stock item views. The `Inset` style supplies the border and alternating rows for a standalone list. `Inventory` uses the same headers and rows inside an existing card. `Embedded` uses tighter row and header spacing without another enclosing surface. Keep each view's existing selection mode, navigation, delegates, sorting, row actions and columns.

Use `InventoryStatusBadge` for a status column with text in the model's display role, or `paintInventoryStatusBadge` when a delegate already supplies the text or background. Preserve status labels in the accessibility model and use tooltips for long text. Keep success, warning and error text meaningful without its color.

| Surface | Presentation | Regression coverage |
| --- | --- | --- |
| Environments | Inset inventory and responsive inspector. Search covers the existing columns and reports the matching count. | `environments-page` checks filtering, no results, refresh and Canvas/List selection. |
| Containers, Networks and Volumes | Inventory tables inside the existing card and inspector layout. | `remote-launcher-apps` and `app-docker-remote-feature` cover existing inventory interactions. |
| Machines | Inset inventory with the existing access filter and selected-computer actions. | `remote-launcher` covers machine inventory and setup. |
| Workflow Runs and system processes | Inventory tables inside their existing cards. Run status uses the shared badge. | `execution-explorer` verifies the history and runtime views. |
| Files | Embedded tree with native file and directory actions. The Folders view keeps its icon cards. | `project-files` and file explorer tests cover navigation and actions. |
| Git | Embedded change, branch, stash, history, conflict and queue lists. The review editor keeps its specialized document layout. | `project-git`, `project-git-responsive` and `project-git-theme` cover the workspace and its layout. |
| Dashboard inventory widgets | Embedded tables with widget-level actions and compact spacing. | `dashboard-canvas-tools` verifies dashboard actions. |
| Workflow and app pickers, activity, package lists and access-policy selectors | Embedded lists with host-owned context and actions. | Use each host's existing feature fixtures. Exercise the picker or settings view after narrowing its parent. |
| Mobile resource, workflow and Git lists | Qt Quick owns row presentation and the platform's touch and navigation behavior. | Compare corresponding resource, workflow or Git tasks on the supported device. |

Use synthetic inventory with short and long names. Check compact and wide windows in both themes. Select a record, narrow the window, open details, refresh, and switch between Canvas and List. Filter to no results, clear the filter, then verify the retained selection. Record any platform or assistive technology that the test run could not cover.


## Rows inside a picker

Give the result list one surface and align row text to the same leading edge.
Use flat, full-width rows with straight separators where they help scanning.
Put the primary label on the first line and use supporting text for identifiers.
A selected row uses a subtle fill and a leading indicator, with the selection
also exposed through the native list. Preserve keyboard selection and the
compact touch target. Reserve the stronger button treatment for the footer
action that runs the selected workflow.
