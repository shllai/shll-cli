# Plan: Grid Desktop Whole-Suite Roster Parity

**Change**: 270101-j5dw-grid-desktop-roster-parity
**Intake**: `intake.md`

## Requirements

### CLI: Roster & Discovery (`tools.go`, `version.go`, `list.go`, `check_updates.go`)

#### R1: Promote `grid-desktop` into `Roster` While Preserving Toolkit Order and Grid Profiles
`Roster` in `src/cmd/shll/tools.go` MUST contain 10 entries in order: `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`, `grid`, `grid-desktop`, `hexokit`, `hexokit-desktop`, with `grid-desktop` carrying `Name: releases.GridDesktopName`, `Repo: releases.GridRepo`, a non-empty `Description`, and a non-empty `SkillHint`, and NO `Formula`, `Tarball`, or `Probe`. `GridProfiles` MUST contain only `griddTool`. `toolkitOrder()` MUST preserve the exact derived order `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`, `hexokit-tmux`, `gmux`, `grid`, `gridd`, `grid-desktop`, `hexokit`, `hexokit-desktop`, so `suiteTools()` includes `grid-desktop` right after `grid` while excluding `gridd`. `parseGridProfileArgs`, `validateAllFlag`, `resolveTargets`, `validTargets`, and `lookupManagedTool` MUST continue accepting `grid`, `gridd`, `grid-desktop`, and `grid --all`.

- **GIVEN** the live `Roster`, `GridProfiles`, `toolkitOrder()`, and `suiteTools()` in `src/cmd/shll/tools.go`
- **WHEN** `shll list`, `shll list --json`, `shll version`, `shll check-updates`, or `shll setup agent` inspects the toolkit
- **THEN** `grid-desktop` appears in `Roster` and `suiteTools()` immediately after `grid` with repo URL `https://github.com/shllai/grid`
- **AND** `toolkitOrder()` and `validTargets()` remain unchanged and standalone Grid profile arguments (`grid`, `gridd`, `grid-desktop`, `grid --all`) continue to parse identically

#### R2: Stateless `grid-desktop` Probing Without Launching the GUI Binary
`probeToolVersion` and `toolInstalled` in `src/cmd/shll/version.go` MUST probe `grid-desktop` statelessly via `releases.GridDesktopInstalled(home)` (returning a synthetic `grid-desktop version <ver>\n` line when installed and an error when absent) and MUST NEVER execute `grid-desktop --version` or spawn the GUI binary. `shll skill grid-desktop` MUST continue rejecting before spawning any subprocess.

- **GIVEN** a host with or without `grid-desktop` installed (macOS `/Applications/Grid.app` or Linux `<shll-home>/libexec/grid-desktop/current`)
- **WHEN** `shll list`, `shll list --json`, `shll skill`, or `shll check-updates` probes `grid-desktop`
- **THEN** install status and version are derived solely from `releases.GridDesktopInstalled(home)`
- **AND** zero `grid-desktop` subprocesses are spawned

### CLI: Whole-Suite `install` & `update`

#### R3: Whole-Suite `shll install` Installs `grid-desktop` With Headless-Linux Skip
Bare `shll install` (no arguments) in `src/cmd/shll/install.go` MUST check `grid-desktop` via `probeGridDesktopStatus(env, home)` and `releases.CheckGridDesktopPrereq(env)`:
- When already installed, skip silently (idempotent).
- When absent and `CheckGridDesktopPrereq(env)` returns `releases.ErrDesktopHeadlessLinux` or `releases.ErrDesktopUnsupportedOS`, emit `note: grid-desktop skipped — <err>` and continue without failing.
- When absent and eligible (macOS or graphical Linux), preview `download grid-desktop (shllai/grid)` under `--dry-run` and install via `releases.InstallGridDesktop(ctx, env, home, releases.ResolvedDesktopRelease{})` during live runs, printing a tool header, updating progress, and printing `installed grid-desktop <version>` (or surfacing the error and returning `errSilent` on failure).
Standalone profile commands (`shll install grid|gridd|grid-desktop|grid --all`) MUST retain their exact existing behavior.

- **GIVEN** a macOS or graphical Linux host where `grid-desktop` is absent
- **WHEN** the user runs bare `shll install` (or `shll install --dry-run`)
- **THEN** `--dry-run` previews `grid-desktop` download in toolkit order and live `shll install` installs `grid-desktop` via `releases.InstallGridDesktop`
- **GIVEN** a headless Linux host (`DISPLAY`, `WAYLAND_DISPLAY`, `XDG_CURRENT_DESKTOP` all unset)
- **WHEN** the user runs bare `shll install`
- **THEN** `grid-desktop` is skipped cleanly with `note: grid-desktop skipped — ...` and `shll install` still succeeds

#### R4: Whole-Suite `shll update` Installs/Updates `grid-desktop` and Records It in Digest
Bare `shll update` (no arguments) in `src/cmd/shll/update.go` MUST enable `grid-desktop` selection (`gridDesktopSelected = true` when `wholeRoster` is true):
- On headless Linux (`ErrDesktopHeadlessLinux`) or unsupported OS (`ErrDesktopUnsupportedOS`) under `wholeRoster` (or `opts.all` for headless Linux), emit `note: grid-desktop skipped — <err>` and continue cleanly; explicit `shll update grid-desktop` on headless Linux MUST continue failing fast with `errSilent`.
- When eligible, resolve latest via `releases.ResolveGridDesktop(ctx)`, compare against `probeGridDesktopStatus(env, home)`, install if absent or update if `changelog.CompareVer(resolved.Version, beforeVer) > 0`, preview under `--dry-run`, and execute `releases.InstallGridDesktop`.
- Whenever `releases.InstallGridDesktop` succeeds (in bare `shll update`, `shll update grid-desktop`, or `shll update grid --all`), append the install or version bump (`releases.GridRepo`) to `changes` so `What changed:` includes `grid-desktop` alongside `hexokit-desktop`.

- **GIVEN** a macOS or graphical Linux host with `grid-desktop` absent or at an older version
- **WHEN** the user runs bare `shll update`
- **THEN** `shll update` installs or upgrades `grid-desktop` via `releases.InstallGridDesktop` and includes `grid-desktop` in the `What changed:` digest
- **GIVEN** a headless Linux host
- **WHEN** the user runs bare `shll update`
- **THEN** `grid-desktop` is skipped with `note: grid-desktop skipped — ...` and bare `shll update` succeeds

### CLI: Headless-Safe `doctor` & Full-Platform `uninstall`

#### R5: Bare `shll doctor` Evaluates `grid-desktop` and Stays Headless-Safe
In `src/cmd/shll/doctor.go`, `evaluateSuiteTool` MUST evaluate `grid-desktop` via a whole-suite check:
- When `probeGridDesktopStatus(env, home).Installed` is true, return `OK` with `Version`, `Source`, `OnPath: true`, `VersionOK: true`.
- When not installed and `st.RefusalNote != ""` (headless Linux / unsupported OS) in whole-suite mode, return `Status: markerOK` with `Suggestion: fmt.Sprintf("skipped (%s)", st.RefusalNote)` so bare `shll doctor` does NOT fail or exit 1 on headless Linux servers.
- When not installed and eligible (macOS / graphical Linux), return `Status: markerFail` with `Suggestion: suggestGridDesktopMissing` (`"run 'shll install grid-desktop'"`), tripping `anyFail`.
Explicit `shll doctor grid-desktop` MUST retain its existing `FAIL` behavior when absent (including headless Linux).

- **GIVEN** a macOS or graphical Linux host where `grid-desktop` is missing
- **WHEN** the user runs bare `shll doctor`
- **THEN** `grid-desktop` reports `FAIL` with suggestion `run 'shll install grid-desktop'` and `shll doctor` exits 1
- **GIVEN** a headless Linux host where `grid-desktop` is not installed
- **WHEN** the user runs bare `shll doctor`
- **THEN** `grid-desktop` reports `OK` with a headless skip note and does not cause bare `shll doctor` to exit 1
- **WHEN** the user runs explicit `shll doctor grid-desktop` on that headless Linux host
- **THEN** `grid-desktop` still reports `FAIL` and exits 1

#### R6: Bare `shll uninstall` Removes `grid-desktop` on Both macOS and Linux
In `src/cmd/shll/uninstall.go`, `directUninstallTarget(home, t)` for `gridDesktopToolName` MUST detect `grid-desktop` via `releases.GridDesktopInstalled(home)` (covering both macOS `/Applications/Grid.app` and Linux `$SHLL_HOME/libexec/grid-desktop/`), with fallback to `os.Stat(releases.ToolLibexecDir(home, releases.GridDesktopName))` for partial Linux installs, returning an `uninstallTarget` with `isDirect: true`, `isDesktop: true`, and `previewCmd: fmt.Sprintf("remove %s", ...)` so `removeDirectTarget` invokes `releases.RemoveGridDesktop(home)`.

- **GIVEN** a macOS host with `/Applications/Grid.app` (or a Linux host with managed `grid-desktop`) installed
- **WHEN** the user runs bare `shll uninstall --dry-run` or `shll uninstall --yes`
- **THEN** `grid-desktop` appears in the removal preview/plan (`remove <GridDesktopPath>`) and `shll uninstall --yes` removes it via `releases.RemoveGridDesktop(home)`

### Docs & Standards Alignment

#### R7: Update CLI Help Text, Standards, Skill Bundle, and README
Command `Long` help strings (`install.go`, `update.go`, `uninstall.go`), `docs/site/standards/install-composition.md`, `src/cmd/shll/standards/install-composition.md`, `docs/site/skill.md`, `src/cmd/shll/skill/skill.md`, and `README.md` MUST be updated consistently to document `grid-desktop` as a whole-suite `Roster` entry treated equally with `hexokit-desktop` (installed/updated on macOS & graphical Linux, skipped with a note on headless Linux, removed on bare `uninstall`, while keeping standalone Grid profiles documented), and embedded/site drift guards (`standards_test.go`, `skill_test.go`, `help_dump_test.go`) MUST pass.

- **GIVEN** the updated CLI help strings, standards documents, embedded skill bundle, and `README.md`
- **WHEN** `go test ./...` runs inside `src/`
- **THEN** all embedded standards, skill drift, help-dump, and CLI behavior tests pass

### Design Decisions

#### Promote `grid-desktop` to `Roster` for Two-Suite Parity
**Decision**: Move `grid-desktop` from `GridProfiles` into `Roster` immediately after `grid` (10 entries), keeping only `gridd` in `GridProfiles`, while preserving `toolkitOrder()`, standalone Grid profile arguments (`grid`, `gridd`, `grid-desktop`, `grid --all`), and headless-safe behavior across `install`, `update`, and `doctor`.
**Why**: HexoKit (`hexokit-tmux`, `hexokit`, `hexokit-desktop`) and Grid (`gmux`, `grid`, `gridd`, `grid-desktop`) are co-equal flagship suites; promoting `grid-desktop` eliminates the asymmetric omission on bare `install`/`update`/`list`/`check-updates`/`doctor`/`uninstall` and fixes the stale-update trap where bare `shll update` ignored an already-installed `Grid.app`.
**Rejected**: Keeping `grid-desktop` opt-in only (leaves macOS users without `Grid.app` after bare `shll install` and leaves `Grid.app` stale on bare `shll update`), or update-if-installed-only (still asymmetric with `hexokit-desktop` on fresh macOS installs).
*Introduced by*: 270101-j5dw-grid-desktop-roster-parity

#### Headless-Safe Whole-Suite `doctor` Row for `grid-desktop`
**Decision**: Have bare `shll doctor` report `grid-desktop` as `OK` with a `skipped (...)` note when `probeGridDesktopStatus` reports a platform/headless refusal (`RefusalNote != ""`), while keeping explicit `shll doctor grid-desktop` returning `FAIL`.
**Why**: Bare `shll install` and `shll update` intentionally skip `grid-desktop` on headless Linux hosts; treating that expected skip as `OK` prevents bare `shll doctor` from breaking CI and headless servers with exit 1 while preserving strict verification when the user explicitly asks `shll doctor grid-desktop`.
**Rejected**: Returning `FAIL` on bare `shll doctor` on headless Linux (the original concern that had kept `grid-desktop` out of `Roster`).
*Introduced by*: 270101-j5dw-grid-desktop-roster-parity

## Tasks

### Phase 1: Roster & Probing Foundation

- [x] T001 Promote `grid-desktop` into `Roster` right after `grid`, remove it from `GridProfiles` (keeping `griddTool`), and verify `toolkitOrder()`, `suiteTools()`, `targetTools()`, `validTargets()`, and `parseGridProfileArgs()` in `src/cmd/shll/tools.go` <!-- R1 -->
- [x] T002 Add stateless `grid-desktop` handling in `probeToolVersion` / `toolInstalled` in `src/cmd/shll/version.go` (using `releases.GridDesktopInstalled(home)` without spawning subprocesses) and verify `src/cmd/shll/list.go` and `src/cmd/shll/check_updates.go` work cleanly with `grid-desktop` in `Roster` / `suiteTools()` <!-- R2 -->

### Phase 2: Whole-Suite Install, Update, Doctor, and Uninstall

- [x] T003 Wire `grid-desktop` into bare whole-suite `runInstallWithOptions` (detection, headless/unsupported skip note, `--dry-run` preview, `releases.InstallGridDesktop` execution, progress/headers, and help text) in `src/cmd/shll/install.go` <!-- R3 -->
- [x] T004 Wire `grid-desktop` into bare whole-suite `runUpdateWithOptions` (set `gridDesktopSelected = true` on `wholeRoster`, skip cleanly with note on headless/unsupported hosts under `wholeRoster`, preview under `--dry-run`, record `grid-desktop` installs/bumps in `changes` for `What changed:` digest, and update help text) in `src/cmd/shll/update.go` <!-- R4 -->
- [x] T005 Wire `grid-desktop` into `evaluateSuiteTool` in `src/cmd/shll/doctor.go` with headless-safe whole-suite evaluation (`OK` with skip note when `st.RefusalNote != ""`, `FAIL` when absent on eligible macOS/graphical-Linux hosts) while keeping explicit `shll doctor grid-desktop` behavior intact <!-- R5 -->
- [x] T006 Update `directUninstallTarget` and help text in `src/cmd/shll/uninstall.go` so bare `shll uninstall` detects `grid-desktop` via `releases.GridDesktopInstalled(home)` (plus partial Linux `ToolLibexecDir` fallback) with `isDesktop: true` and `previewCmd` on both macOS and Linux <!-- R6 -->

### Phase 3: Standards, Embedded Skill, and README Alignment

- [x] T007 [P] Update `docs/site/standards/install-composition.md`, `src/cmd/shll/standards/install-composition.md`, `docs/site/skill.md`, `src/cmd/shll/skill/skill.md`, and `README.md` to reflect `grid-desktop` whole-suite Roster parity alongside `hexokit-desktop` <!-- R7 -->

### Phase 4: Test Coverage & Verification

- [x] T008 Update existing unit tests affected by the 10-tool `Roster` and whole-suite `grid-desktop` inclusion (`src/cmd/shll/tools_test.go`, `src/cmd/shll/list_test.go`, `src/cmd/shll/check_updates_test.go`, `src/cmd/shll/toolkit_order_test.go`, `src/cmd/shll/skill_test.go`, `src/cmd/shll/help_dump_test.go`, `src/cmd/shll/standards_test.go`) <!-- R1 -->
- [x] T009 Add and update behavior tests for whole-suite `grid-desktop` across `src/cmd/shll/install_test.go`, `src/cmd/shll/update_test.go`, `src/cmd/shll/doctor_test.go`, `src/cmd/shll/uninstall_test.go`, and `src/cmd/shll/grid_profiles_test.go` covering macOS & graphical Linux install/update/digest/doctor/uninstall, headless Linux skip behavior, stateless no-GUI-launch probing, and unchanged standalone Grid profiles, then run `go test ./...` inside `src/` <!-- R3 -->

## Execution Order

- T001 blocks T002–T006 and T008–T009.
- T002–T006 can proceed after T001 (T003, T004, T005, T006 touch disjoint command files).
- T007 is independent of Go code edits and can run in parallel with Phase 2.
- T008–T009 verify all changes together once Phase 1–3 complete.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `Roster` contains 10 entries in exact order (`fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`, `grid`, `grid-desktop`, `hexokit`, `hexokit-desktop`), `GridProfiles` contains only `gridd`, `toolkitOrder()` and `validTargets()` remain unchanged, and `suiteTools()` includes `grid-desktop` right after `grid`.
- [x] A-002 R2: `probeToolVersion` / `toolInstalled` detect `grid-desktop` statelessly via `releases.GridDesktopInstalled(home)` with zero `grid-desktop` subprocess invocations across `shll list`, `shll list --json`, `shll check-updates`, and `shll skill`.
- [x] A-003 R3: Bare `shll install` installs `grid-desktop` via `releases.InstallGridDesktop` on macOS and graphical Linux, previews it under `--dry-run`, skips silently when already installed, and skips cleanly with a note on headless Linux without failing.
- [x] A-004 R4: Bare `shll update` installs or updates `grid-desktop` via `releases.ResolveGridDesktop` + `releases.InstallGridDesktop` on macOS and graphical Linux, previews under `--dry-run`, skips cleanly with a note on headless Linux, and records `grid-desktop` installs/upgrades in the `What changed:` digest.
- [x] A-005 R5: Bare `shll doctor` includes `grid-desktop` (`OK` when installed, `FAIL` when absent on macOS/graphical Linux, `OK` with skip note on headless Linux so exit code remains 0), while explicit `shll doctor grid-desktop` still reports `FAIL` when absent on headless Linux.
- [x] A-006 R6: Bare `shll uninstall` includes `grid-desktop` in the removal plan (`isDesktop: true`) and removes it via `releases.RemoveGridDesktop(home)` on both macOS (`/Applications/Grid.app`) and Linux (`$SHLL_HOME`).
- [x] A-007 R7: CLI help text, `docs/site/standards/install-composition.md`, `src/cmd/shll/standards/install-composition.md`, `docs/site/skill.md`, `src/cmd/shll/skill/skill.md`, and `README.md` are updated consistently and pass embedded/site drift checks.

### Behavioral Correctness

- [x] A-008 R1: Standalone Grid profile commands (`shll install|update|uninstall|doctor` with `grid`, `gridd`, `grid-desktop`, `grid --all`) preserve their exact isolation, dependency-retention, and `--all` usage-exit-2 contracts.
- [x] A-009 R4: Targeted `shll update grid-desktop` on headless Linux still fails fast with `errSilent` (only whole-suite `shll update` and `grid --all` skip cleanly with a note).

### Scenario Coverage

- [x] A-010 R3: Automated tests exercise bare `shll install` and bare `shll update` with `grid-desktop` on graphical/macOS mocks (install, upgrade, idempotent up-to-date, `--dry-run`, digest output) and headless Linux (clean skip note, exit 0), plus bare `shll doctor` (headless OK vs graphical FAIL) and bare `shll uninstall` (macOS `Grid.app` + Linux AppImage removal).

### Edge Cases & Error Handling

- [x] A-011 R2: `shll list` and `shll skill` never spawn `grid-desktop` even when `grid-desktop` is absent or present on Linux/macOS; `shll check-updates` handles `grid-desktop` under both `--source github` and `--source released` cleanly.
- [x] A-012 R3: `InstallGridDesktop` remains fail-closed on SHA256 mismatch, missing checksum, or macOS `codesign` failure during whole-suite `shll install` and `shll update`, surfacing the error to stderr and returning non-zero (`errSilent`).

### Code Quality

- [x] A-013 Pattern consistency: Changes follow existing `src/cmd/shll/` conventions (named constants per `fab/project/code-quality.md`, no magic strings, no raw `os/exec`, reusing `probeGridDesktopStatus`, `releases.InstallGridDesktop`, `releases.GridDesktopInstalled`, and `releases.RemoveGridDesktop`).
- [x] A-014 Full test suite: `go test ./...` in `src/` passes cleanly with zero failures.

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/cmd/shll/version.go:80-81,130-135` (`gridDesktopVersion` and `case gridDesktopToolName` in `versionCell`) — redundant now that `probeToolVersionWithName` handles `grid-desktop` statelessly via `releases.GridDesktopInstalled(home)` and `toolVersion` produces the same normalized version or `notInstalledLabel`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Keep `gridd` in `GridProfiles` while promoting only `grid-desktop` to `Roster` | Whole-suite `grid` already auto-links `gridd` via `GridAutoSpec`, whereas `grid-desktop` is a separate artifact needing explicit Roster membership symmetric with `hexokit-desktop` | S:90 R:85 A:95 D:95 |
| 2 | Confident | On headless Linux, bare `shll doctor` renders `grid-desktop` with `Status: markerOK` and `Suggestion: fmt.Sprintf("skipped (%s)", st.RefusalNote)` | Keeps bare `shll doctor` exit 0 on headless servers while visibly explaining why `grid-desktop` is absent; explicit `shll doctor grid-desktop` remains `FAIL` | S:85 R:90 A:90 D:85 |
| 3 | Confident | In `shll check-updates --source released`, `grid-desktop` resolves through `resolveOneTarget` / `manifestEntry` (with fallback to `grid` or standard `not in manifest` behavior matching `hexokit-desktop`) | Matches `hexokit-desktop`'s existing `check-updates` path without inventing special-case manifest coupling | S:75 R:95 A:90 D:85 |

3 assumptions (1 certain, 2 confident, 0 tentative).
