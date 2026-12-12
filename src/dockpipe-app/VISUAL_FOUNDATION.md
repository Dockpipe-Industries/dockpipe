# Dockpipe visual foundation

Dockpipe uses Qt Fusion and its application palette, with one shared stylesheet
and a light or dark color overlay. Use the palette for native text and controls,
and the shared styles for the roles below. The feature owns layout, input,
accessibility names and when to show a state. The resource files define how
those states look. [Shared stylesheet](resources/theme/dockpipe.qss) ·
[Light colors](resources/theme/dockpipe-light.qss) · [Dark colors](resources/theme/dockpipe-dark.qss)

## Surfaces and text

| Role | Light | Dark | Use |
| --- | --- | --- | --- |
| Page | `#f7f8fb` | `#191d24` | Workspace shell and dashboard background. Keep a page's existing themed backdrop when migrating its controls. |
| Panel | `#ffffff` | `#1b1f26` | A grouped region on a page. The shared frame has a 12 px radius and a `#d3d7de` / `#343841` border. |
| Raised dialog | `#fafbfd` | `#191f29` | A dialog with Dockpipe window chrome. The dialog theme supplies its background, edge and radius. |
| Raised menu | `#ffffff` | `#1d2530` | A popup with an opaque background over the page. |
| Selected list row | `rgba(13, 111, 209, 0.14)` | `rgba(31, 125, 217, 0.22)` | Selection over the list's own background. The row stays translucent. |
| Primary text | `#25344a` | `#e7ebf2` | Native `QPalette::WindowText` and `QPalette::Text` for body content. |
| Secondary text | `#2d2d2d` | `#c8c8c8` | The shared hint style for readable supporting text. |
| Muted placeholder | `#64758b` | `#a0a0a0` | Native `QPalette::PlaceholderText`. |
| Disabled native text | `#8993a1` | `#858e9c` | Native disabled text palette roles. Custom controls can have their own disabled colors. |

The Git and Files pages use their existing workspace surface of
`#f3f6fa` / `#10161e`. Keep the Git viewport and content transparency intact when
changing either page. An opaque fallback can expose Fusion gray when switching
theme or showing a previously hidden page. [Git theme check](tests/ProjectGitTest.cpp)

## Actions and feedback

| Role | Light | Dark | Use |
| --- | --- | --- | --- |
| Primary action | `#0d6fd1` fill, white text | `#1f7dd9` fill, white text | The main action for the current task. Hover fills are `#1b7fe3` / `#2b8cf0`. The pressed state shifts the content down by 1 px. |
| Primary disabled | `#e4e9f0` fill, `#8591a2` text | `#2b323d` fill, `#8b96a6` text | Keep the action legible when a prerequisite is missing or an operation is in progress. |
| Secondary action | White fill, `#1f1f1f` text, `#9a9a9a` edge | `#242b36` fill, `#ececec` text, `#363f4c` edge | Supporting actions such as Cancel or Browse. Hover fills are `#dedede` / `#4a4a4a`. Disabled actions use transparent fill and the corresponding disabled action text. |
| Field focus | `#0d6fd1` | `#2a82da` | The palette highlight supplies the focus border for shared text inputs. |
| Selector focus or open | `#237e69` | `#81d4bf` | The shared combo box uses a distinct border when focused or open. |
| Running | `#a5d6a7` fill, `#0a3d14` text | `rgba(46, 160, 67, 0.28)` fill, `#8ef0b0` text | Context badge. Keep the word Running visible. |
| Stopped | `#e6edf5` fill, `#3c526d` text | `#283341` fill, `#c4d1e0` text | Neutral context badge. |
| Failed | `#ffcdd2` fill, `#5c0000` text | `rgba(248, 81, 73, 0.22)` fill, `#ffb4ae` text | Error context badge. Pair it with a readable failure message where applicable. |
| Progress | `#307bbd` fill, `#e2e9f2` track | `#75b5ec` fill, `#303a48` track | System metric card. Give progress an accessible name. |

Containers already distinguishes a healthy resource, a running resource, a
paused resource and one that is restarting. Use its labels and scoped pill
styles for those states. The paused pill uses `#fff1d6` / `#8a5300` in light
and `rgba(245, 158, 11, 0.22)` / `#f6c56a` in dark. Match feedback to the
underlying state and keep the meaning available in text. [Containers styles](resources/theme/dockpipe-light.qss)

## Type, spacing and size

- The app selects an installed UI font and keeps a 10 pt base minimum. The
  shared section title is 14 px at weight 600, the app title is 22 px at weight
  600, and the shared hint is 12 px. Use Qt font metrics for dynamic text and
  allow labels to wrap where the task requires it. [Font selection](src/shared-ui/presentation/Theme.cpp)
- Shared text fields use a 1 px edge, an 8 px radius and 8 px vertical by 11 px
  horizontal padding. The standard button uses an 8 px radius and 5 px by
  12 px padding. Primary and secondary actions use 10 px vertical padding,
  with 18 px and 14 px horizontally, respectively.
- Start with the local layout spacing used by the reference component. Edit
  Context uses 8 logical px between a field and its browse action, 10 px
  between form rows and 14 px between its main regions. Layouts can grow
  with labels, localization and text size. [Edit Context](src/execution/presentation/EditContextDialog.cpp)
- Standard combo boxes use a 12 px chevron and a 28 px drop-down region.
  Preserve existing sizes for icons with dedicated styles. The icon size and
  the hit target are independent. Aim for 48 logical px in both dimensions on
  compact touch controls. [Adaptive presentation](ARCHITECTURE.md#adaptive-presentation)

## Apply a shared style

| Existing style or pattern | Shared equivalent |
| --- | --- |
| Assigning `primaryButton` or `secondaryButton` as the object name | Call `setDockpipeActionStyle` with `LauncherActionStyle::Primary` or `LauncherActionStyle::Secondary` during construction. Edit Context uses this for OK, Cancel and Browse. |
| A custom-colored background mimicking `surfacePanel` | Use a `QFrame` with `dockpipeSurface` set to `QStringLiteral("panel")` before its first show. |
| An ad hoc local stylesheet matching `hintText` | Give the `QLabel` the `dockpipeText` property with value `QStringLiteral("hint")`. |
| Copying metric progress geometry or package dialog button dimensions between theme files | Use the shared component selector in `dockpipe.qss`. Its color overlay supplies the light and dark colors. |
| Using hard-coded body text or focus colors in custom drawing | Read the appropriate widget palette role and color group, and update on palette changes if the view caches a render. |

Keep existing names where a test, accessibility integration or feature selector
uses them. Set a shared style property on the control itself before the first
polish. Scope a feature override to the widget type and the owning component
when the behavior or interaction calls for one. Qt gives IDs, properties and
pseudo-states different specificity, and stylesheet order breaks ties. Check
hover, pressed, disabled and dialog-default states when replacing an ID rule.

Keep ordinary backgrounds, borders and transparency scoped to the control that
paints them. A blanket `QWidget` background can fill transparent wrappers.
Generic descendant text rules can force Qt to restyle dashboard children every
time a live panel changes parents. Keep default text in the palette and retain
the theme switch order that clears the old stylesheet before applying new
palette roles. [Theme application](src/shared-ui/presentation/Theme.cpp)

## Typography and progress

Dockpipe uses Inter for desktop and mobile UI text. The desktop loads the regular,
medium, and semibold faces from the same licensed files as mobile and leaves
the system UI font available for scripts Inter does not cover. Use regular for
forms and descriptive text, medium for secondary actions, and semibold for
titles and primary actions. Respect the host text size and keep technical
editors on a monospace face. Windows and GNOME design guidance both favor a
small set of weights and a clear reading order.
[Font files and license](../dockpipe-mobile/resources/inter/LICENSE.txt) ·
[Windows typography](https://learn.microsoft.com/en-us/windows/apps/design/signature-experiences/typography) ·
[GNOME typography](https://developer.gnome.org/hig/guidelines/typography.html)

Use a six-logical-pixel track for progress. Place the action label and measured
value beside or above the track, where their contrast stays consistent at every
fill level. Prefer counts or units if they explain the work better than a
percentage. An indeterminate bar keeps the action label and omits the value.
Keep Cancel or Retry with its owning action and show it when it is available.
[GNOME progress patterns](https://developer.gnome.org/hig/patterns/feedback/progress-bars.html) ·
[Apple progress guidance](https://developer.apple.com/design/human-interface-guidelines/progress-indicators)

## Reproduce the reference

The [reference fixture](tests/VisualFoundationTest.cpp) uses the same form in
light and dark. It shows an Atlas workspace name, the focused target selector,
hint text, a Running badge, 64% progress, Cancel, Continue and a disabled Retry.
It exercises compact and wide widths and a larger base font in both themes.
Assertions cover themed paint, control parity, focus, the accessible selector
role, and action bounds.

From the repository root, run the focused suite against a configured and built
desktop target. Use the same supported Qt build and platform for the base and
the change under review.

```bash
python3 workflows/shared/launch.py workflows/ci/desktop-native/config.yml -- \
  --build /absolute/build/directory \
  --regex '^(visual-foundation|project-git-theme|dashboard-(page|performance|browser-performance))$'
```

For side-by-side evidence, export the fixture captures to a directory outside the
checkout. Open `light-wide.png` and `dark-wide.png` first, then compare the
compact and larger-text pairs. Substitute the actual test binary path for a
multi-configuration or Windows build.

```bash
capture_dir="$(mktemp -d)"
QT_QPA_PLATFORM=offscreen DOCKPIPE_VISUAL_CAPTURE_DIR="$capture_dir" \
  /absolute/build/directory/visual-foundation-test referenceControls
```

For shell, Containers and Git review, capture the same state in both builds
with the same platform, font, scale and window size. Let discovery finish, use
synthetic workspace and resource names, and keep the same focused control and
selection in both captures. Exercise a theme switch on a previously hidden
page, then verify its backdrop and the legibility of selected rows. Qt font
rasterization, native chrome and display scaling vary by platform. Compare
captures from the same platform and use the focused checks for coverage across
platforms.

Attach before and after evidence to changes that intentionally alter the
appearance. Identify the owning issue and the exact state the reviewer should
check. Run native dashboard qualification after shared selector or palette
changes so the existing 100 ms interaction and 20 s browser workload limits
remain enforced. [Dashboard performance](tests/DashboardPerformanceTest.cpp) ·
[Dashboard browser performance](tests/DashboardBrowserPerformanceTest.cpp)
