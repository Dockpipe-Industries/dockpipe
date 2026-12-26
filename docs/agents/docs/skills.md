# Dockpipe skills

The [dockpipe-skills package](https://github.com/Dockpipe-Industries/dockpipe-packages/tree/master/packages/dockpipe-skills) owns the portable `SKILL.md` files.
Use the target-independent IDs in [the routing index](../index.yaml) under
`skills.curated`. Verify local availability before invoking a skill.

## Discovery and export

Select an absolute `DOCKPIPE_BIN`. From a project with the compiled workflow
archive installed, list IDs without writing skill files. Leave
`DOCKPIPE_SKILLS_OUTPUT` unset for discovery.

```bash
"$DOCKPIPE_BIN" --package skills.export --workflow skills.export
```

From the packages source checkout, use `--package dockpipe-skills` instead.
For an explicit export, append `--var "DOCKPIPE_SKILLS_OUTPUT=$preview/skills"`
with `preview` set to a private temporary directory. The destination must be
new. Review the files before installation and keep backups outside discovery.
Documentation checks only need to compare IDs and links.

Use `dockpipe-pr-stacks` for dependent pull or merge requests and numbered titles.

## Lifecycle

New governed work uses two lifecycle roles:

- `dockpipe-objective-execution` owns the bounded outcome across implementation, explicitly
  authorized operations, evidence-based recovery, and verification. It respects repository and user
  boundaries without manufacturing single-use authority or blanket no-retry policy.
- `dockpipe-task-handoff` transports unchanged lifecycle state only when the user requests a fresh
  task. Context pressure is reported to the user; it never triggers automatic task creation.

Legacy gate records are admitted as evidence inside the active objective. Do not install or invoke
a second execution controller.
