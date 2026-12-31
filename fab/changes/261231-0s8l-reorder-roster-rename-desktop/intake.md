# Intake: Reorder Roster and Rename Desktop

**Change**: 261231-0s8l-reorder-roster-rename-desktop
**Created**: 2026-12-31

## Origin

Conversational, from a `/fab-discuss` session. The user pasted `shll version` output, in which `grid` sat third while `gridd` and `grid-desktop` were at the bottom, and asked:

> 1) You can bring all "grid"s together
> 2) Is it possible rename rk-dekstop to hexokit-desktop

Follow-up decisions, in the user's words:

> Then bring grid, gridd, grid-desktop below gmux (after the roster). And bring hexokit and hexokit-desktop below them. What other commands in shll can follow this order?

> no need to print "rk-dekstop is not hexokit-desktop" [...] The text should say "hexokit desktop ...".

> if its our version of tmux, I would rather show it - but call it hexokit-tmux in the lists

The user approved the full command-by-command order and the rename plan ("Order: ok", "Rename: ok"), and approved a separate hop PR for the zsh completion bug described under Impact.

## Why

1. **Related tools are scattered.** `grid` is a `Roster` entry, while `gridd` and `grid-desktop` are `GridProfiles` appended at the end of `version`, so one product appears in two places. Engines (`tmux`, `gmux`) go last in `version`/`doctor`/`check-updates` but first in `install`/`update`.
2. **`rk-desktop` is a leftover name.** HexoKit itself already ships the app as `hexokit-desktop` (release assets, npm package name, Linux launcher and `~/.local/bin/hexokit-desktop`). shll is the only place still using the old one. It also breaks the `grid` / `grid-desktop` naming parallel.
3. **The managed tmux is hidden or ambiguous.** `version` omits it. `doctor` and `check-updates` call it `tmux`, which reads as stock tmux although it is the `shllai/tmux` build.

Reordering the `Roster` slice is preferred over special-casing `version`, because almost every surface already inherits its order from that slice. Moving `gridd`/`grid-desktop` into `Roster` was considered and rejected: change `261230-okoh` (#164) rejected it because it would break bare `shll doctor` on headless hosts and force desktop installs onto server-only hosts.

## What Changes

### 1. One toolkit order

Canonical order wherever a row is shown:

```
shll
fab-kit
gig
wt
idea
tu
hop
hexokit-tmux
gmux
grid
gridd
grid-desktop
hexokit
hexokit-desktop
```

- `Roster` (`src/cmd/shll/tools.go`) is reordered to exactly `fab-kit, gig, wt, idea, tu, hop, grid, hexokit, hexokit-desktop`. `hexokit-desktop` MUST stay directly after `hexokit`, since it delegates to hexokit's CLI. `TestRosterOrder` pins the new order. Rewrite the `Roster` doc comment, which currently explains an importance-descending order.
- `tmux`/`gmux` go directly before `grid`, and `gridd`, `grid-desktop` directly after `grid`. This placement MUST come from one shared definition in `tools.go`, not a second hardcoded list per command. Each surface keeps its own membership; only relative position is shared.
- `Roster`, `ManagedEngines` and `GridProfiles` keep their current membership. Bare `shll list` and bare `shll doctor` do not gain `gridd` or `grid-desktop` rows.

Per surface:

| Surface | Change |
|---|---|
| `list`, `skill`, `shell-init`, `setup agent` description, `telemetry status` | Follow the reordered `Roster` with no extra code |
| `version` | Rows in canonical order, including the new tmux row |
| `doctor`, `check-updates` | tmux and gmux rows move from the end to just before `grid` |
| `doctor gridd`, `doctor grid --all` | gmux row precedes grid, gridd, grid-desktop |
| `changelog` | Bare and named specs: gmux before `grid`; named `gridd`/`grid-desktop` after `grid` |
| `validTargets()`, `resolveTargets()` | Same relative order in the error text and in the returned selection |
| `install`, `update` (runs and `--dry-run` previews) | tmux and gmux move from the start to just before `grid`; `hexokit` last of the direct downloads; `hexokit-desktop` runs after it in the delegated phase, as today |
| `uninstall` | Reverse of the canonical order: `hexokit` first, `shll` last |

Behavior to preserve: `shll` self-update still happens first and re-execs; direct downloads still run in parallel; every binary is swapped before any `PostUpdate` hook runs; `hexokitMissing` / `hexokitInDirect` still let the desktop app install after a missing hexokit lands in the same run; the tmux major-version guard is unaffected. With `hexokit` last, its post-swap hook runs after the other tools' hooks.

### 2. `rk-desktop` becomes `hexokit-desktop`

- Roster entry: `Name: "hexokit-desktop"`, with `Install`, `Update` and `Probe.Argv` using the `hexokit` binary: `hexokit desktop install`, `hexokit desktop update`, `hexokit desktop status`. `Repo` stays `hexokit`.
- Every user-visible string changes from `rk desktop …` to `hexokit desktop …`: descriptions, `--help` text, `desktopUninstallGuidance`, doctor suggestions, dry-run previews.
- JSON names change with it (`list`, `doctor`, `check-updates`). The `formula` field in `check-updates --json`, which falls back to the name for this tool, becomes `hexokit-desktop` as well.
- **Old name:** `rk-desktop` still resolves wherever a tool name is accepted (`update`, `changelog`, `skill`), **silently**, with no `note: … is now …` line. It MUST NOT appear in `validTargets()`, in the agent skill description, or in `probeNames()`. `legacyAliases` prints a notice and `Tool.Aliases`/`LegacyNames` feed the skill description, so neither fits as-is; resolve it inside `resolveToolAlias` with `isLegacy=false`. The existing `rk` and `run-kit` notices for hexokit are unchanged.
- **Refusal matching:** keep both tokens in `isRkDesktopRefusal`. `requires a graphical display on Linux` matches current HexoKit. `rk desktop is macOS-only` is only emitted by older HexoKit versions; correct the comment that says current HexoKit emits it. Rename identifiers such as `rkBinary` and `isRkDesktopRefusal` to match.

### 3. shll-managed tmux is `hexokit-tmux`

- `version` gains a `hexokit-tmux` row above `gmux`. It shows the managed version (for example `3.8a-hk8`, without a `v` prefix, matching `doctor`), or `not installed` when no managed tmux exists, even if a system tmux is on `PATH`.
- `doctor`: `hexokit-tmux` when the reported tmux is shll-managed, or when none is installed (the suggested fix installs ours). A system tmux keeps the row name `tmux`, because it is not our build.
- `check-updates`: always `hexokit-tmux`, because the row's latest version is always our build and a stable name is safer for JSON consumers.
- `install`, `update`, `uninstall`: headers, previews and result lines say `hexokit-tmux`; these only ever act on our build. `install` prints `res.Name` from the release spec, so it needs the display name mapped.
- JSON names match the text names.
- **Unchanged:** the `tmux` binary, symlink, `libexec/tmux` directory, `shllai/tmux` repo, tarball names, the `versions.json` key `tmux` (so the manifest lookup must not use the display name), the `formula` JSON field, and prose or errors about the tmux program itself (such as the `>= 3.8` floor and major-version guard). `hexokit-tmux` does not become an `update` target; `tmux` is not one today.

### 4. Tests, docs and evidence

- Update tests to the new spec: about 18 test files mention these names or the order. Add tests for the shared ordering, the `version` tmux row (managed, system only, absent), the silent `rk-desktop` target, its absence from advertised lists, and the manifest lookup for tmux.
- Docs: `README.md`, `docs/site/install.md`, `docs/site/workflows.md`, `docs/site/skill.md`, `docs/site/standards/update.md`, `docs/site/standards/install-composition.md`, the embedded copies in `src/cmd/shll/skill/` and `src/cmd/shll/standards/`, `fab/project/context.md`, `scripts/demo.sh` (`FAKE_TOOLS`), and `.agents/skills/bulk-shll-op/SKILL.md`. Check them against `docs/site/standards/` as the constitution requires.
- PR evidence: add a demo command list for the reordered, renamed output and run it with `--before`.

## Affected Memory

- `cli/commands`: (modify) Roster order and rationale, desktop entry, alias resolution, shared ordering
- `cli/version`: (modify) row order, tmux row, desktop name
- `cli/doctor`: (modify) row order, tmux naming, desktop name
- `cli/check-updates`: (modify) row order, tmux naming, desktop name
- `cli/changelog`: (modify) spec order
- `cli/list`: (modify) row order, desktop name
- `cli/install`: (modify) walk and preview order, desktop and tmux names
- `cli/update`: (modify) walk and preview order, desktop and tmux names, silent old name
- `cli/uninstall`: (modify) removal order, desktop and tmux names
- `cli/shell-init`: (modify) composition order
- `cli/skill`: (modify) listing order, desktop name
- `cli/standards-content`: (modify) desktop name in two standards
- `ci/demo`: (modify) fake tool name
- `operator/bulk-op-commands`: (modify) desktop name

## Impact

- **Code:** `src/cmd/shll/` (`tools.go`, `version.go`, `doctor.go`, `check_updates.go`, `changelog.go`, `install.go`, `update.go`, `uninstall.go`, help text elsewhere). `src/internal/releases` keeps `tmux` as its identity.
- **Breaking for scripts:** JSON consumers matching `rk-desktop` or `tmux` by name must update.
- **HexoKit repo:** no change needed. Its non-test code never uses `rk-desktop`, it sorts `check-updates` rows by name itself, and `hexokit desktop …` already works. Its own messages say `xk desktop …` in line with the rest of its help text and stay as they are.
- **hop dependency:** hop's zsh `shell-init` calls `compdef` without loading `compinit`. Today `hexokit` comes first in `shell-init` and loads it. In the new order `tu` does, so the full suite works (tested), but without `tu` and without `compinit` in `.zshrc`, hop prints `command not found: compdef`. A separate hop PR adds the guard and should be merged and released before this change ships.
- **Not checked:** `shllai/hexokit-website` was not searched for the old name.

## Open Questions

None blocking.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Canonical order as listed, applied to every command | Discussed — user specified the order and approved the per-command table | S:95 R:75 A:90 D:95 |
| 2 | Certain | Reorder the `Roster` slice rather than special-case `version` | Discussed — presented and approved; existing single-source rule | S:85 R:75 A:95 D:85 |
| 3 | Certain | `gridd` and `grid-desktop` stay outside `Roster` | Recorded decision from #164; user did not ask for new `list`/`doctor` rows | S:80 R:75 A:95 D:85 |
| 4 | Certain | Rename to `hexokit-desktop` including JSON, with `hexokit desktop …` text and calls | Discussed — user approved with the JSON break stated | S:95 R:60 A:90 D:95 |
| 5 | Certain | `rk-desktop` keeps resolving silently and is not advertised | Discussed — user said no notice; silent resolution was stated and approved | S:85 R:85 A:85 D:80 |
| 6 | Certain | No HexoKit repo changes | Discussed — repo checked, reported and approved | S:85 R:90 A:85 D:85 |
| 7 | Certain | Managed tmux is shown as `hexokit-tmux`; binary, paths, repo and manifest key stay `tmux` | User asked for the name "in the lists"; the rest is identity, not display | S:85 R:75 A:85 D:80 |
| 8 | Confident | A system tmux keeps the name `tmux` in `doctor`; `version` shows `hexokit-tmux  not installed` in that case | Follows "if its our version"; matches how other missing tools render | S:60 R:85 A:75 D:60 |
| 9 | Confident | tmux JSON names change too, and `check-updates` always says `hexokit-tmux` | Keeps text and JSON aligned; HexoKit has no non-test code matching `tmux` in this report | S:50 R:65 A:75 D:60 |
| 10 | Confident | `hexokit-tmux` does not become an `update` target | `tmux` is not one today; not requested | S:50 R:90 A:80 D:70 |
| 11 | Confident | Ship after the hop fix is released | Discussed — user approved the separate hop PR | S:75 R:70 A:75 D:75 |

11 assumptions (7 certain, 4 confident, 0 tentative, 0 unresolved).
