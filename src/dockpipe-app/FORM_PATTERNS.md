# Dockpipe forms

Use a visible label to name each editable field. The shared
`FormField` pairs its label with the editor and places wrapping help and
validation beneath it. Help can explain units, examples, defaults or the effect
of leaving a field blank. Use placeholder text for short examples that can
disappear as the person types. Keep read-only and disabled values in their
native control state so assistive technology can report the difference.
[Shared form field](src/shared-ui/presentation/FormField.h)

Use the compact row layout below 600 logical pixels. It puts the label over the
field and stacks a Browse action beneath its editor. Keep label, field and
action in keyboard order. Use an accessible name that identifies what Browse
opens when a form has more than one picker. [Adaptive presentation](ARCHITECTURE.md#adaptive-presentation)

Use primary styling for the action that commits the current form and secondary
styling for Cancel and Browse. Use the action label that describes the result,
such as Launch or Save. Leave permissions, destructive confirmations, and
persistence with the owning feature.

## Workflow settings

The workflow settings form places its title in the dialog frame and scrolls its
content only when it exceeds the available height. Launch and Cancel stay
outside the scroll region. Input labels come from the catalog, with type,
default and other guidance beneath the field. Secret defaults stay masked in
the editor and out of help text.

The form displays and checks `required=true` when explicitly declared in the
input's existing catalog attributes. An explicit `required=false` displays
the optional state. Other inputs keep their existing meaning, including
explicitly cleared values. These are workflow dialog checks. Execution and
permissions continue to follow the workflow's existing contracts.

When validation finds an empty required value, the dialog displays the error
next to the field and includes it in the field's accessible description. It
opens the field's tab if needed, scrolls to it, and moves keyboard focus there.
Correcting the field clears the message. Other entries remain intact, including
values in another tab or previously visited workflow route.
[Workflow settings form](src/catalog/presentation/WorkflowLaunchDialog.cpp)

## Entry points and form ownership

| Surface | Entry points and handling |
| --- | --- |
| Workflow settings | Apps launch or configure, the Workflows launch command or context menu, and package-contributed workflow actions use `WorkflowLaunchDialog`. The dialog uses the shared frame and field rows. The launch callers read confirmed values from the asynchronous completion. |
| Settings discovery paths | Settings → Packages & paths uses shared optional field rows for the repository fallback and global data root. Save, theme preview, cancellation, and package installation stay with Settings. |
| Edit Context | The context editor owns workflow and resolver choices, environment entries and OK/Cancel behavior. |
| Environment editors | Environments owns its type picker, managed resource forms, network setup, and access matrix. These form flows have distinct permissions and cancellation contracts. |
| Machine setup and remote runs | Machine pairing and remote workflow launch own enrollment, acknowledgements, and target grants. Keep their feature-specific state and restrictions when adopting shared fields. |
| OS file and directory pickers | Dockpipe supplies the owner, title and starting value. The platform owns the chooser and returns the selection or cancellation. A cancellation leaves the field value intact. |

## Review

Exercise a long field label and multiline help at a 390 px owner width and
14 pt base font. Submit with an empty required field on another tab and check
that the dialog moves both the active tab and keyboard focus to that field.
Fill in the field, resize, then submit by keyboard. Compare the other field
values before and after. Also test explicit clears, routed inputs, and masked
values with the [workflow launch qualification](tests/QualificationWorkflowLaunchTest.cpp).
