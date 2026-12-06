# Skills

Read when routing tasks to DorkPipe skills or rendering assistant-specific skill formats.

## Principle

Skill ids are target-independent. Codex and Claude are render targets/adapters, not Dockpipe concepts.

Use:

```yaml
skills:
  - dorkpipe-core-review
  - dorkpipe-objective-execution
  - dorkpipe-task-handoff
  - dorkpipe-token-optimization
```

Do not use target-specific skill routing keys. Keep routing neutral and let the renderer adapt the
skill for Codex, Claude, or another target.

For provider-specific behavior, use the renderer's section overrides described in
[DorkPipe Skills Renderer](https://github.com/Dockpipe-Industries/dorkpipe/tree/master/packages/dorkpipe/README.md#skills-renderer).
Keep shared instructions in one source; replace only the sections that differ for a target.

## Curated Skill IDs

- `dorkpipe-agentic-yaml`
- `dorkpipe-core-review`
- `dorkpipe-github-pr-stacks`
- `dorkpipe-objective-execution`
- `dorkpipe-package-authoring`
- `dorkpipe-task-handoff`
- `dorkpipe-token-optimization`
- `dorkpipe-yaml-workflows`

These are external DorkPipe-owned sources, not a claim that every host has them installed.
Inspect available skills or render them for the selected adapter when needed.

Use [the curated stack skill](https://github.com/Dockpipe-Industries/dorkpipe/tree/54eac1f8ce7a4793baa886096123561adfa12b75/packages/dorkpipe/resolvers/dorkpipe/assets/skills/dorkpipe-github-pr-stacks) for dependent GitHub PRs and their numbered titles.

## Render Commands

Select an absolute installed or built `DOCKPIPE_BIN` and install the external
DorkPipe package before rendering. Rendering can change host skill files; docs
routing validation should inspect paths and IDs without installing skills. Use
`--dry-run` when checking renderer behavior.

```bash
"$DOCKPIPE_BIN" --package dorkpipe --workflow skills.render -- --list
"$DOCKPIPE_BIN" --package dorkpipe --workflow skills.render -- --target codex
"$DOCKPIPE_BIN" --package dorkpipe --workflow skills.render -- --target claude --output /path/to/claude-skills
```

Codex default output:

```text
~/.codex/skills/<skill-name>/SKILL.md
```

Claude requires `--output` until a safe documented global install path is confirmed.

## Source Of Truth

Curated sources live in the [external DorkPipe skills tree](https://github.com/Dockpipe-Industries/dorkpipe/tree/master/packages/dorkpipe/resolvers/dorkpipe/assets/skills/).

New governed work uses two lifecycle roles:

- `dorkpipe-objective-execution` owns the bounded outcome across implementation, explicitly
  authorized operations, evidence-based recovery, and verification. It respects repository and user
  boundaries without manufacturing single-use authority or blanket no-retry policy.
- `dorkpipe-task-handoff` transports unchanged lifecycle state only when the user requests a fresh
  task. Context pressure is reported to the user; it never triggers automatic task creation.

Legacy gate records are admitted as evidence inside the active objective. Do not install or invoke
a second execution controller.
