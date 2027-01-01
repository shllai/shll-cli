# Intake: Grid Desktop Whole-Suite Roster Parity

**Change**: 270101-j5dw-grid-desktop-roster-parity
**Created**: 2027-01-01

## Origin

Initiated via `/fab-discuss` when the user asked:

> Does "shll update" or "shll install" on MacOS not install the grid-desktop app? Can / Should we make it so?

Followed by explicit architectural direction:

> Option A. Essesntially, there are two suites we have - HexoKit (Hexokit app, Hexokit cli, HexoKit tmux) and Grid (grid cli, gridd, gmux, grid desktop app) - Both these should be treated equally. Thoughts?

And approval of all three concrete recommendations:
1. Promote `grid-desktop` into `Roster` (right after `grid`, symmetric with `hexokit-desktop` right after `hexokit`) while preserving the standalone Grid profile commands (`grid`, `gridd`, `grid-desktop`, `grid --all`).
2. Make bare `shll doctor` headless-safe for `grid-desktop` (returning `OK` with a skip note on headless Linux instead of `FAIL`, while keeping `FAIL` when explicitly targeting `shll doctor grid-desktop`).
3. Include macOS `/Applications/Grid.app` (as well as Linux `grid-desktop`) in bare `shll uninstall`'s confirmed removal plan via `releases.RemoveGridDesktop`.

## Why

Today `shll` treats HexoKit and Grid asymmetrically despite both being co-equal flagship suites shipped by `shllai`:

1. **Missing install on macOS & graphical Linux**: Bare `shll install` iterates `suiteTools()`, which excludes `GridProfiles` (`gridd`, `grid-desktop`). While `gridd` is auto-linked via `GridAutoSpec`, `grid-desktop` is never installed unless the user knows to run `shll install grid-desktop` or `shll install grid --all`. Meanwhile `hexokit-desktop` is installed automatically on macOS and graphical Linux.
2. **Stale update trap**: Bare `shll update` also walks `suiteTools()`, and `gridDesktopSelected` in `src/cmd/shll/update.go` is only populated inside `if !wholeRoster`. Even if a user explicitly installed `grid-desktop`, subsequent bare `shll update` runs silently leave `Grid.app` / `grid-desktop.AppImage` stale while updating `grid`, `gridd`, `gmux`, `hexokit`, and `hexokit-desktop`. Moreover, even targeted `shll update grid-desktop` currently omits `grid-desktop` from the `What changed:` digest.
3. **Roster / discovery / doctor / uninstall drift**: `shll list` and `shll check-updates` omit `grid-desktop` while showing `hexokit-desktop`; bare `shll doctor` omits `grid-desktop`; bare `shll uninstall` removes Linux `grid-desktop` under `$SHLL_HOME` (via a `directUninstallTarget` branch that misses `isDesktop: true` and macOS `/Applications/Grid.app`).

The installer plumbing (`releases.CheckGridDesktopPrereq`, `releases.ResolveGridDesktop`, `releases.InstallGridDesktop`, `releases.GridDesktopInstalled`, `releases.RemoveGridDesktop`) is already implemented and `shllai/grid` releases already publish signed macOS `.dmg`s, Linux `.AppImage`s, and `grid-desktop-checksums.txt`. Promoting `grid-desktop` to full Roster parity aligns all commands around the two-suite model without breaking standalone Grid profiles or headless Linux servers.

## What Changes

### 1. Promote `grid-desktop` into `Roster` (`src/cmd/shll/tools.go`)

- Move `grid-desktop` from `GridProfiles` into `Roster` immediately after `grid`, making `Roster` 10 entries:
  `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`, `grid`, `grid-desktop`, `hexokit`, `hexokit-desktop`.
- Populate `grid-desktop`'s `Tool` entry with:
  - `Name: releases.GridDesktopName` (`"grid-desktop"`)
  - `Repo: releases.GridRepo` (`"grid"`)
  - `Description: "Grid desktop app — packaged companion app for macOS (Grid.app) and graphical Linux (AppImage)"`
  - `SkillHint: "Grid desktop app"` (non-empty to satisfy `TestRosterSkillHints` and `agentSkillDescription()`)
  - No `Formula`, no `Tarball`, no `Probe` (it is a direct-release desktop artifact managed via `internal/releases` `InstallGridDesktop` / `GridDesktopInstalled`, not a tarball CLI or delegated sibling CLI).
- Keep `GridProfiles = []Tool{griddTool}` (only `gridd` remains outside `Roster` as an opt-in profile descriptor, since whole-suite `grid` auto-links `gridd` via `GridAutoSpec`).
- Preserve the exact derived `toolkitOrder()`:
  `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`, `hexokit-tmux`, `gmux`, `grid`, `gridd`, `grid-desktop`, `hexokit`, `hexokit-desktop`.
  In `toolkitOrder()`, inserting `tmuxTool` + `ManagedEngines` before `grid` and `GridProfiles` (`gridd`) immediately after `grid` naturally places `gridd` between `grid` and `grid-desktop` (which follows `grid` in `Roster`), keeping `toolkitOrder()`, `targetTools()`, and `validTargets()` completely unchanged.
- Because `suiteTools()` returns `toolkitTools(func(t Tool) bool { return !gridProfileHas(t.Name) })`, `suiteTools()` automatically includes `grid-desktop` right after `grid` (and excludes `gridd`).
- Keep `parseGridProfileArgs`, `validateAllFlag`, and `lookupManagedTool` accepting `grid`, `gridd`, `grid-desktop`, and `grid --all` unchanged so standalone Grid profile commands (`shll install/update/uninstall/doctor grid|gridd|grid-desktop|grid --all`) retain their exact isolated semantics.
- Keep `shll skill grid-desktop` rejecting immediately before any subprocess call (`skillDesktopUnsupportedFmt` + `errSilent`, never launching the GUI binary).
- In `src/cmd/shll/version.go`, update `probeToolVersion` / `toolInstalled` so that for `gridDesktopToolName` it probes statelessly via `releases.GridDesktopInstalled(home)` (never running `grid-desktop --version`, which would launch the Linux AppImage GUI). This guarantees `shll list`, `shll list --json`, and `shll skill` glossary probes report `grid-desktop` accurately and safely.

### 2. Whole-Suite `shll install` (`src/cmd/shll/install.go`)

- In bare whole-suite `runInstallWithOptions`:
  - When iterating `suiteTools()`, handle `t.Name == gridDesktopToolName` via `probeGridDesktopStatus(env, home)` and `releases.CheckGridDesktopPrereq(env)`:
    - If already installed (`deskSt.Installed`): skip silently (idempotent).
    - If absent and `CheckGridDesktopPrereq(env)` returns `releases.ErrDesktopHeadlessLinux` (or `ErrDesktopUnsupportedOS`): append a skip note (`fmt.Sprintf("note: %s skipped — %s", gridDesktopToolName, prereqErr)`) and continue without failing, matching `hexokit-desktop` and `shll install grid --all`.
    - Otherwise schedule `grid-desktop` for installation (include in `--dry-run` preview as `download grid-desktop (shllai/grid)` in toolkit position, and include in `total`).
  - Execute `releases.InstallGridDesktop(ctx, env, home, releases.ResolvedDesktopRelease{})` with header (`printToolHeader`), progress update, and `installed grid-desktop <version>` output (or stderr error + `anyFailed = true` on failure).
- Update `newInstallCmd()` `Long` help text to list `grid-desktop` in the whole-suite roster enumeration and document that `grid-desktop` is installed on macOS and graphical Linux and skipped cleanly with a note on headless Linux.
- Keep `runGridProfileInstall` (`grid`, `gridd`, `grid-desktop`, `grid --all`) unchanged.

### 3. Whole-Suite `shll update` & Update Digest (`src/cmd/shll/update.go`)

- In `runUpdateWithOptions`:
  - When `wholeRoster` is true, set `gridDesktopSelected = true` so bare `shll update` checks `grid-desktop` just like `hexokit-desktop`.
  - When `releases.CheckGridDesktopPrereq(env)` returns `releases.ErrDesktopHeadlessLinux` (or `ErrDesktopUnsupportedOS` under `wholeRoster`), if `wholeRoster || opts.all`, append `fmt.Sprintf("note: %s skipped — %s", gridDesktopToolName, prereqErr)` to `skipNotes` and continue cleanly (explicit `shll update grid-desktop` on headless Linux still fails fast with `errSilent`).
  - When `wholeRoster` or `gridDesktopSelected`, check `probeGridDesktopStatus(env, home)` and resolve `releases.ResolveGridDesktop(ctx)`: schedule swap when `!deskSt.Installed || changelog.CompareVer(desktopResolved.Version, desktopBeforeVer) > 0`.
  - After `releases.InstallGridDesktop` succeeds, record the change in `changes` for `printUpdateDigest`:
    - If `desktopBeforeVer == ""` (fresh install): append `versionChange{tool: gridDesktopToolName, new: changelog.NormalizeVer(res.Version)}`.
    - Else if `bump, changed := makeBump(gridDesktopToolName, releases.GridRepo, desktopBeforeVer, res.Version); changed`: append `bump`.
  - Ensure `--dry-run` previews `grid-desktop` in whole-suite mode when `desktopNeedsSwap` is true (and prints any headless skip note).
- Update `newUpdateCmd()` `Long` help text to document whole-suite `grid-desktop` handling (installed/updated on macOS and graphical Linux, skipped cleanly with a note on headless Linux).

### 4. Headless-Safe Bare `shll doctor` (`src/cmd/shll/doctor.go`)

- In `evaluateSuiteTool`, add a case for `tool.Name == gridDesktopToolName` calling `evaluateGridDesktopSuite(env, home)` (or a `allowHeadlessSkip bool` parameter on `evaluateGridDesktop`):
  - If `deskSt.Installed`: return `OK` with `Version`, `Source`, `OnPath: true`, `VersionOK: true` (identical to profile mode).
  - If `!deskSt.Installed` and `deskSt.RefusalNote != ""` (headless Linux / unsupported OS) **in whole-suite mode**: return `OK` (not `FAIL`, so bare `shll doctor` stays exit 0 on headless servers) with an explanatory note/suggestion (e.g., `Version: "skipped"` or `Suggestion: fmt.Sprintf("skipped (%s)", deskSt.RefusalNote)` — keeping `Status: markerOK` so `anyFail` is not tripped).
  - If `!deskSt.Installed` and eligible (macOS / graphical Linux): return `FAIL` with `Suggestion: suggestGridDesktopMissing` (`"run 'shll install grid-desktop'"`), setting `anyFail = true`.
  - Explicit profile `shll doctor grid-desktop` keeps existing `FAIL` behavior when absent (including headless Linux).
  - For `shll doctor grid --all`, align with whole-suite headless behavior (or keep `evaluateGridDesktop` explicit — confirm consistency with existing `grid_profiles_test.go`).

### 5. Whole-Suite `shll uninstall` (`src/cmd/shll/uninstall.go`)

- In `directUninstallTarget(home, t)` for `case gridDesktopToolName`:
  - Check `releases.GridDesktopInstalled(home)` (covers both macOS `/Applications/Grid.app` and Linux `$SHLL_HOME/libexec/grid-desktop/`): when installed, return `uninstallTarget{tool: t, version: ver, isDirect: true, isDesktop: true, previewCmd: fmt.Sprintf("remove %s", releases.GridDesktopPath(home))}, true`.
  - Fall back to checking `os.Stat(releases.ToolLibexecDir(home, releases.GridDesktopName))` for partial/broken Linux installs (setting `isDirect: true, isDesktop: true, previewCmd: fmt.Sprintf("remove %s", releases.ToolLibexecDir(home, releases.GridDesktopName))`).
  - Because `removeDirectTarget` already dispatches `target.isDesktop` to `releases.RemoveGridDesktop(home)`, bare `shll uninstall` will now include macOS `/Applications/Grid.app` (as well as Linux `grid-desktop`) in its confirmation plan and remove it cleanly when confirmed.
- Update `newUninstallCmd()` `Long` help text to reflect that bare `shll uninstall` removes managed `grid-desktop` on both macOS and Linux (and note quitting `Grid.app` first alongside `HexoKit.app`).

### 6. `shll check-updates`, `shll list`, `shll skill`, Standards & Docs

- `shll check-updates`: since `checkUpdateTargets()` iterates `suiteTools()`, `grid-desktop` is automatically included after `grid`; verify `resolveOneTarget` resolves `grid-desktop` via `probeInstalledVersionAny` (already stateless for `grid-desktop`) and `tgt.repo` (`"grid"`).
- `shll list`: automatically includes `grid-desktop` in table and `--json` via `Roster` and stateless `toolInstalled`; repo URL resolves to `https://github.com/shllai/grid`.
- Update `docs/site/standards/install-composition.md` and `src/cmd/shll/standards/install-composition.md` (and `docs/site/skill.md` / `src/cmd/shll/skill/skill.md` plus `README.md`) to reflect `grid-desktop` as a whole-suite `Roster` tool installed/updated alongside `hexokit-desktop` (with headless Linux skip) while keeping standalone Grid profiles documented.
- Update tests across `tools_test.go`, `install_test.go`, `update_test.go`, `doctor_test.go`, `uninstall_test.go`, `list_test.go`, `check_updates_test.go`, `grid_profiles_test.go`, `toolkit_order_test.go`, `skill_test.go`, `help_dump_test.go`, `standards_test.go`.

## Affected Memory

- `cli/commands`: (modify) Update `Roster` (10 entries including `grid-desktop`), `GridProfiles` (`gridd` only), `suiteTools()`, and Design Decisions replacing the earlier "keep `grid-desktop` out of `Roster`" rationale.
- `cli/install`: (modify) Document whole-suite `grid-desktop` install on macOS & graphical Linux and clean headless-Linux skip.
- `cli/update`: (modify) Document whole-suite `grid-desktop` install/upgrade, headless-Linux skip, and `What changed:` digest inclusion.
- `cli/doctor`: (modify) Document whole-suite `grid-desktop` check and headless-Linux `OK` skip behavior.
- `cli/list`: (modify) Update roster list/count to include `grid-desktop` with stateless probe and `shllai/grid` repo slug.
- `cli/uninstall`: (modify) Document bare `shll uninstall` removing `grid-desktop` on both macOS (`/Applications/Grid.app`) and Linux.
- `cli/check-updates`: (modify) Note `grid-desktop` inclusion in `suiteTools()` sweep.
- `cli/skill`: (modify) Update embedded skill summary for whole-suite `grid-desktop` behavior.
- `cli/standards-content`: (modify) Note `install-composition.md` update if tracked there.

## Impact

- `src/cmd/shll/tools.go` (`Roster`, `GridProfiles`, `suiteTools`, help/target helpers)
- `src/cmd/shll/version.go` (`probeToolVersion` / `toolInstalled` stateless `grid-desktop` handling)
- `src/cmd/shll/install.go` (whole-suite `grid-desktop` detection, preview, install, help text)
- `src/cmd/shll/update.go` (whole-suite `grid-desktop` selection, headless skip, digest recording, help text)
- `src/cmd/shll/doctor.go` (`evaluateSuiteTool` + headless-safe whole-suite `evaluateGridDesktop`)
- `src/cmd/shll/uninstall.go` (`directUninstallTarget` for `grid-desktop` on macOS + Linux, help text)
- `src/cmd/shll/check_updates.go` (verify `grid-desktop` resolution under `released` and `github` backends)
- `docs/site/standards/install-composition.md`, `src/cmd/shll/standards/install-composition.md`, `docs/site/skill.md`, `src/cmd/shll/skill/skill.md`, `README.md`
- Accompanying unit tests in `src/cmd/shll/*_test.go`

## Open Questions

None — all design decisions were resolved during discussion.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Treat HexoKit (`hexokit-tmux`, `hexokit`, `hexokit-desktop`) and Grid (`gmux`, `grid`, `gridd`, `grid-desktop`) as equal suites on bare `shll install` and `shll update` | Discussed — user explicitly chose Option A ("Both these should be treated equally") | S:95 R:80 A:95 D:95 |
| 2 | Certain | Promote `grid-desktop` into `Roster` immediately after `grid` (10 roster tools) while preserving `toolkitOrder()` and standalone Grid profiles (`grid`, `gridd`, `grid-desktop`, `grid --all`) | Discussed — user approved recommending `Roster` promotion; keeps `gridd` in `GridProfiles` and leaves `toolkitOrder()` identical | S:90 R:80 A:95 D:90 |
| 3 | Certain | Whole-suite `shll install` and `shll update` skip `grid-desktop` cleanly with a note on headless Linux (`ErrDesktopHeadlessLinux`) while failing fast on explicit `shll install/update grid-desktop` | Discussed — matches existing `hexokit-desktop` and `grid --all` headless behavior in `install.go`/`update.go` | S:90 R:90 A:95 D:95 |
| 4 | Certain | Bare `shll doctor` reports `grid-desktop` as `OK` (with headless skip note) on headless Linux and `FAIL` when absent on macOS / graphical Linux; explicit `shll doctor grid-desktop` keeps `FAIL` | Discussed — user approved headless-safe bare `doctor` recommendation so headless servers stay exit 0 | S:90 R:90 A:90 D:90 |
| 5 | Certain | Bare `shll uninstall` includes `grid-desktop` on both macOS (`/Applications/Grid.app`) and Linux (`$SHLL_HOME`) in the confirmed removal plan via `releases.RemoveGridDesktop` | Discussed — user approved including `/Applications/Grid.app` in bare `uninstall`'s confirmed plan | S:90 R:85 A:90 D:90 |
| 6 | Confident | `shll update` records `grid-desktop` installs and upgrades in the `What changed:` digest using `releases.GridRepo` (`"grid"`), matching `hexokit-desktop` | Strong codebase consistency signal — `hexokit-desktop` already appends to `changes` in `update.go`; omitting `grid-desktop` was an oversight | S:75 R:95 A:95 D:90 |
| 7 | Confident | `toolInstalled` / `probeToolVersion` in `version.go` handles `grid-desktop` statelessly via `releases.GridDesktopInstalled(home)` instead of spawning `grid-desktop --version` | Codebase invariant already enforced in `direct.go` (`probeInstalledVersionAny`) and `skill_test.go` (never launch GUI AppImage binary) | S:80 R:95 A:100 D:95 |
| 8 | Confident | Whole-suite `shll update` / `shll install` stays fail-closed on `InstallGridDesktop` SHA256 and macOS `codesign` verification (no silent skip on missing release assets) | Matches `InstallGridDesktop`'s security contract and Constitution Principle I; verified live `shllai/grid` `v0.1.8` publishes all macOS/Linux desktop assets and `grid-desktop-checksums.txt` | S:75 R:85 A:90 D:85 |

8 assumptions (5 certain, 3 confident, 0 tentative, 0 unresolved).
