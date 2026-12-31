# Plan: Reorder Roster and Rename Desktop

**Change**: 261231-0s8l-reorder-roster-rename-desktop
**Intake**: `intake.md`

## Requirements

### Roster: Canonical toolkit order

#### R1: Roster order
`Roster` in `src/cmd/shll/tools.go` SHALL be ordered exactly `fab-kit, gig, wt, idea, tu, hop, grid, hexokit, hexokit-desktop`. `hexokit-desktop` MUST directly follow `hexokit`. Membership of `Roster`, `ManagedEngines` and `GridProfiles` MUST NOT change, apart from the rename in R5.

- **GIVEN** the compiled binary
- **WHEN** `shll list`, `shll skill`, `shll shell-init zsh`, `shll telemetry status` or the generated agent skill description renders
- **THEN** tools appear in that order after `shll`
- **AND** bare `shll list` and bare `shll doctor` show no `gridd` or `grid-desktop` row

#### R2: One shared placement for engines and Grid profiles
The full order `fab-kit, gig, wt, idea, tu, hop, hexokit-tmux, gmux, grid, gridd, grid-desktop, hexokit, hexokit-desktop` SHALL be defined once in `tools.go`, derived from the `Roster`, engine and profile declarations. Commands MUST NOT each encode their own position for tmux, gmux, gridd or grid-desktop.

- **GIVEN** the shared definition
- **WHEN** a test compares it with the full order above
- **THEN** it matches exactly, and each surface's output is an ordered subset of it

#### R3: Read-only surfaces follow the order
`version`, `doctor` (bare and Grid profiles), `check-updates`, `changelog` (bare and named), `resolveTargets()` and `validTargets()` SHALL emit rows in the R2 order after `shll`, each keeping its own membership.

- **GIVEN** a full install
- **WHEN** `shll version` runs
- **THEN** rows are `shll, fab-kit, gig, wt, idea, tu, hop, hexokit-tmux, gmux, grid, gridd, grid-desktop, hexokit, hexokit-desktop`
- **GIVEN** a full install
- **WHEN** `shll doctor` or `shll check-updates` runs
- **THEN** the tmux and gmux rows sit directly before `grid`
- **GIVEN** an unknown target
- **WHEN** `shll update nope` runs
- **THEN** the valid-targets list follows the same relative order

#### R4: Mutating surfaces follow the order without behavior loss
`install` and `update` (runs and `--dry-run`) SHALL place tmux and gmux directly before `grid` and `hexokit` last among direct downloads, with `hexokit-desktop` after it. `uninstall` SHALL remove in the reverse of the R2 order, ending with `shll`. These MUST be preserved: shll self-update first with re-exec; parallel downloads; all swaps complete before any `PostUpdate` hook; `hexokit-desktop` installs in the same run that installs a missing `hexokit`; the tmux and hexokit major-version guard; targeted `shll update grid` staying isolated from gmux, tmux and gridd.

- **GIVEN** an empty managed home
- **WHEN** `shll install --dry-run` runs
- **THEN** rows are `fab-kit, gig, wt, idea, tu, hop, hexokit-tmux, gmux, grid, hexokit, hexokit-desktop`
- **GIVEN** a full install
- **WHEN** `shll uninstall --dry-run` runs
- **THEN** `hexokit` is first, `grid-desktop` (when managed) precedes `grid`, `gmux` precedes `hexokit-tmux`, `fab-kit` is the last roster tool, and `shll` is last

### Rename: rk-desktop to hexokit-desktop

#### R5: New name and commands
The roster entry SHALL be named `hexokit-desktop` with `Install` `hexokit desktop install`, `Update` `hexokit desktop update` and `Probe.Argv` `hexokit desktop status`. All user-visible text and JSON names SHALL use `hexokit-desktop` and `hexokit desktop …`. `Repo` stays `hexokit`.

- **GIVEN** any shll command output, help text or JSON
- **WHEN** it refers to the desktop app
- **THEN** it says `hexokit-desktop` or `hexokit desktop …`, never `rk-desktop` or `rk desktop`

#### R6: Old name resolves silently
`rk-desktop` SHALL keep resolving to `hexokit-desktop` wherever a tool name is accepted, with no notice. It MUST NOT appear in `validTargets()`, `probeNames()` or the agent skill description. The existing `rk` and `run-kit` notices are unchanged.

- **GIVEN** the app is installed
- **WHEN** `shll update rk-desktop --dry-run` runs
- **THEN** it targets `hexokit-desktop` and prints no `is now` line
- **AND** `shll update rk --dry-run` still prints `note: rk is now hexokit`

#### R7: Refusal detection keeps working
Both refusal tokens (`rk desktop is macOS-only`, `requires a graphical display on Linux`) SHALL still classify as a clean skip. Comments MUST state that the first comes only from older HexoKit versions.

- **GIVEN** a headless Linux host
- **WHEN** the probe returns `xk desktop requires a graphical display on Linux …`
- **THEN** `hexokit-desktop` is skipped with a note and the run does not fail

### tmux: hexokit-tmux display name

#### R8: Version shows our tmux
`shll version` SHALL print a `hexokit-tmux` row directly above `gmux`, showing the managed version in `doctor`'s format (no `v` prefix), or `not installed` when no managed tmux exists, regardless of system tmux. It MUST NOT start a tmux server.

- **GIVEN** managed tmux 3.8a-hk8
- **WHEN** `shll version` runs
- **THEN** the row reads `hexokit-tmux  3.8a-hk8`
- **GIVEN** only a system tmux
- **WHEN** `shll version` runs
- **THEN** the row reads `hexokit-tmux  not installed`

#### R9: Other surfaces name our tmux hexokit-tmux
`check-updates`, `install`, `update` and `uninstall` SHALL label the row `hexokit-tmux` in text and JSON names, including result lines such as `installed hexokit-tmux …`. `doctor` SHALL use `hexokit-tmux` when tmux is managed or absent, and `tmux` when it reports a system tmux.

- **GIVEN** a system tmux and no managed one
- **WHEN** `shll doctor --json` runs
- **THEN** the row's `tool` is `tmux`
- **AND** `shll check-updates --json` names its row `hexokit-tmux`

#### R10: tmux identity is unchanged
The binary, symlink, `libexec/tmux` directory, `shllai/tmux` repo, tarball names, `versions.json` key and the `formula` JSON field SHALL stay `tmux`. Prose about the tmux program SHALL stay as is. `hexokit-tmux` MUST NOT become a valid target.

- **GIVEN** a manifest keyed `tmux`
- **WHEN** `shll check-updates` resolves the row
- **THEN** it uses the manifest entry without a GitHub fallback request
- **GIVEN** managed tmux
- **WHEN** `shll uninstall --yes` runs
- **THEN** `libexec/tmux` and `bin/tmux` are removed

### Documentation and evidence

#### R11: Docs match behavior
README, `docs/site/`, the embedded copies under `src/cmd/shll/skill/` and `src/cmd/shll/standards/`, `fab/project/context.md`, `scripts/demo.sh` and `.agents/skills/bulk-shll-op/SKILL.md` SHALL use the new names and order. Embedded copies MUST equal their sources.

- **GIVEN** the finished change
- **WHEN** the repo is searched for `rk-desktop` and `rk desktop` outside `fab/changes`, `fab/plans`, `docs/memory` and changelog-style history
- **THEN** the only hits are the silent alias, the legacy refusal token, and their tests

#### R12: Demo evidence
A committed demo list under `docs/demos/` SHALL show the new order and names and run with `just demo <name> --before`.

- **GIVEN** the demo list
- **WHEN** `just demo toolkit-order --before` runs
- **THEN** it produces before and after transcripts showing the change

### Non-Goals

- Adding `gridd` or `grid-desktop` to `Roster`, bare `list` or bare `doctor`
- Changes in the hexokit, hop or website repos
- Making `tmux` or `hexokit-tmux` an update target

### Design Decisions

#### One derived toolkit order
**Decision**: Derive the full order in `tools.go` by placing tmux and `ManagedEngines` before the `grid` roster entry and `GridProfiles` after it.
**Why**: Engines and profiles stay outside `Roster`, while every command shares one order that cannot drift.
**Rejected**: Per-command ordering (drifts, which caused the scattered output); moving profiles into `Roster` (breaks headless `doctor` and server-only installs, see #164).
*Introduced by*: 261231-0s8l-reorder-roster-rename-desktop

#### Display name separate from tmux identity
**Decision**: Treat `hexokit-tmux` as a display label and keep `tmux` as the release, path and manifest identity.
**Why**: Users can tell our build from stock tmux, with no migration of installed files or the published manifest.
**Rejected**: Renaming the release spec (moves `libexec/tmux`, breaks existing installs and the `tmux` binary name).
*Introduced by*: 261231-0s8l-reorder-roster-rename-desktop

## Tasks

### Phase 1: Setup

- [x] T001 Reorder `Roster` in `src/cmd/shll/tools.go`, add the shared derived order (with a tmux display descriptor and named constant for `hexokit-tmux`), rewrite the order comments, and update `TestRosterOrder` plus a new shared-order test in `src/cmd/shll/tools_test.go` <!-- R1 R2 -->

### Phase 2: Core Implementation

- [x] T002 Rename the desktop entry, its argv, constants, helpers and all user-visible strings in `src/cmd/shll/*.go`; keep both refusal tokens with corrected comments <!-- R5 R7 -->
- [x] T003 Resolve `rk-desktop` silently in `resolveToolAlias` in `src/cmd/shll/tools.go`, with tests for no notice, no advertising, and unchanged `rk`/`run-kit` notices <!-- R6 -->
- [x] T004 Apply the shared order in `src/cmd/shll/version.go`, `doctor.go`, `check_updates.go`, `changelog.go`, and `resolveTargets`/`validTargets` in `tools.go`, with tests <!-- R3 -->
- [x] T005 Add the `hexokit-tmux` row to `src/cmd/shll/version.go` and its help text, with managed, system-only and absent tests <!-- R8 -->
- [x] T006 Apply the `hexokit-tmux` label in `src/cmd/shll/doctor.go` and `check_updates.go`, keeping the manifest key and `formula` field `tmux`, with text and JSON tests <!-- R9 R10 -->
- [x] T007 Apply the shared order and tmux label in `src/cmd/shll/install.go`, including previews and result lines, with tests <!-- R4 R9 -->
- [x] T008 Apply the shared order and tmux label in `src/cmd/shll/update.go`, preserving self-first re-exec, hooks and major guard, with tests <!-- R4 R9 -->
- [x] T009 Reverse the shared order and apply the tmux label in `src/cmd/shll/uninstall.go`, still removing `libexec/tmux` and `bin/tmux`, with tests <!-- R4 R9 R10 -->

### Phase 3: Integration & Edge Cases

- [x] T010 Update the remaining tests in `src/cmd/shll/`, `src/internal/` and `src/telemetry/` to the spec and run the full Go test suite, `gofmt` and `go vet` <!-- R1 R3 R4 R5 -->

### Phase 4: Polish

- [x] T011 Update `README.md`, `docs/site/install.md`, `workflows.md`, `skill.md`, `standards/update.md`, `standards/install-composition.md`, sync the embedded copies, and update `fab/project/context.md`, `scripts/demo.sh` and `.agents/skills/bulk-shll-op/SKILL.md` <!-- R11 --> <!-- rework: hexokit still first in standards/update.md, standards/shell-init.md, README lines 31 and 227, and --help lists -->
- [x] T012 Add `docs/demos/toolkit-order.demo` and run `just demo toolkit-order --before` <!-- R12 -->

## Execution Order

- T001 blocks T002–T009
- T006 depends on T004; T010 follows T002–T009

## Acceptance

### Functional Completeness

- [x] A-001 R1: `Roster` has the specified order and unchanged membership, pinned by `TestRosterOrder`
- [x] A-002 R2: The full order is defined once and derived from the declarations, with a test pinning it
- [x] A-003 R5: The desktop entry uses the new name and `hexokit desktop …` argv
- [x] A-004 R8: `version` prints the `hexokit-tmux` row as specified
- [x] A-005 R11: Docs, embedded copies, context, demo script and skill use the new names and order
- [x] A-006 R12: The demo list exists and produces before and after transcripts

### Behavioral Correctness

- [x] A-007 R3: `version`, `doctor`, `check-updates`, `changelog` and target lists follow the shared order
- [x] A-008 R4: `install`, `update` and `uninstall` follow the specified order, and every listed behavior is preserved
- [x] A-009 R9: tmux is labelled as specified on each surface in text and JSON

### Scenario Coverage

- [x] A-010 R6: Tests show `rk-desktop` resolves with no notice and is not advertised
- [x] A-011 R10: Tests show the manifest lookup still uses `tmux` and uninstall removes the `tmux` paths

### Edge Cases & Error Handling

- [x] A-012 R7: Both refusal tokens still produce a clean skip
- [x] A-013 R4: A missing `hexokit` and desktop app install in the same run
- [x] A-014 R9: A system-only tmux keeps the name `tmux` in `doctor`

### Code Quality

- [x] A-015 Pattern consistency: New code follows naming and structural patterns of surrounding code
- [x] A-016 No unnecessary duplication: Existing utilities reused where applicable
- [x] A-017 Subprocess calls go through `internal/proc`, never raw `os/exec`
- [x] A-018 No magic strings: new names and tokens are named constants
- [x] A-019 No god functions: new or changed functions stay focused
- [x] A-020 Sub-tool integration goes through the sub-tool's own CLI

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `runDirectInstallBatchOffset` `offset` parameter and the `runDirectInstallBatch` wrapper (`src/cmd/shll/install.go`) — the Grid profile run now downloads its batch first, so every caller passes offset 0 and one function is enough
- `checkTarget.isTmux`, `isGmux`, `isGrid` (`src/cmd/shll/check_updates.go`) — `checkTargetFor` now derives all three from `tool.Name`, so `resolveOneTarget` could switch on the name directly

## Deferred Findings

- scope — `src/cmd/shll/tools.go` (`hexokit-desktop` `Probe`/`Install`/`Update`) — on a machine whose only HexoKit binary is a legacy `rk` or `run-kit`, the desktop app now reports `not installed` and `shll install` skips it, where `rk desktop …` worked before

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Derive the full order around the `grid` roster entry | Keeps engines and profiles outside `Roster` with one source | S:75 R:85 A:90 D:80 |
| 2 | Confident | `uninstall` removes `grid-desktop` before `grid`, and `gmux` before tmux | Strict reverse of the agreed order | S:75 R:80 A:80 D:80 |
| 3 | Confident | Grid-profile runs put gmux before grid | Same order applied to profiles; not discussed separately | S:60 R:85 A:80 D:75 |
| 4 | Confident | `version` reads the managed tmux only and starts no server | The row is about our build; avoids `doctor`'s feature probe cost | S:65 R:85 A:80 D:75 |

4 assumptions (1 certain, 3 confident, 0 tentative).
