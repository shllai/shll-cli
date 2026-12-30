# Plan: Grid/Gridd Matched Pair and Independent Install Profiles

**Change**: 261230-okoh-grid-gridd-install-profiles
**Intake**: `intake.md`

## Requirements

### internal/releases: Grid Archive Contract & Swap Integrity

#### R1: Matched-Pair and Legacy Grid Archive Packaging
`src/internal/releases/grid.go` and `src/internal/releases/releases.go` SHALL support both the SHL-170 dual-binary archive layout (`grid`, `gridd`, `code-bridge/grid-code-bridge.vsix`, `code-bridge/VERSION` + `checksums.txt`) and older single-binary `grid`-only archives (`grid` + `checksums.txt`), exposing profile-scoped specs (`GridClientSpec`, `GridServerSpec`, `GridAutoSpec(requireGridd bool)`) and stateless inspection helpers (`GridInstalled`, `GriddInstalled`, `GriddLinkPresent`, `GridCodeBridgeInstalled`, `LinkGriddAtCurrent`, `RemoveManagedSymlink`).

- **GIVEN** a candidate or release tarball `grid-{version}-{os}-{arch}.tar.gz` containing `grid`, `gridd`, `code-bridge/grid-code-bridge.vsix`, and `code-bridge/VERSION` with a matching `checksums.txt`
- **WHEN** installed with `GridServerSpec()`
- **THEN** `<home>/libexec/grid/<ver>/` contains executable `grid` and `gridd` plus `code-bridge/{grid-code-bridge.vsix,VERSION}`
- **AND** `<home>/bin/grid` and `<home>/bin/gridd` both symlink to `../libexec/grid/current/{grid,gridd}` and `GriddInstalled(home)` returns `(<ver>, true)`

- **GIVEN** the same dual-binary archive OR an older `grid`-only archive containing only `grid`
- **WHEN** installed with `GridClientSpec()`
- **THEN** `<home>/bin/grid` symlinks to `../libexec/grid/current/grid` and `<home>/bin/gridd` is NOT created

- **GIVEN** an older `grid`-only archive missing `gridd`
- **WHEN** installed with `GridServerSpec()` (or `GridAutoSpec(true)` when `bin/gridd` is already active)
- **THEN** `VerifyAndInstall` SHALL fail closed before touching `libexec/grid/current` or `bin/`, preserving the prior working installation untouched

- **GIVEN** an archive whose `code-bridge/` directory is incomplete (missing `grid-code-bridge.vsix` or `VERSION` when `code-bridge/` is present)
- **WHEN** verified under `GridServerSpec()`
- **THEN** `VerifyAndInstall` SHALL fail closed before swapping `current`

#### R2: Interrupted-Swap Safety and Stale Artifact Cleanup
`src/internal/releases/layout.go` SHALL preserve stable executable paths (`bin/grid`, `bin/gridd`) across any mid-flight download, checksum, extraction, rename, or symlink failure, restoring a same-version `backupDir` if flipping `current` fails, deferring `pruneOldVersions` until all required symlinks succeed, and cleaning stale `.staging-*`, `.replacing-*`, `.download-*`, and `.tmp-*` entries on the next successful swap.

- **GIVEN** an active matched `grid`/`gridd` installation at version `0.1.0`
- **WHEN** an upgrade to `0.2.0` fails during download, checksum verification, extraction, directory rename, `current` symlink flip, or `bin/` symlink creation
- **THEN** `<home>/bin/grid` and `<home>/bin/gridd` MUST continue resolving cleanly to version `0.1.0`
- **AND** a subsequent retry with a valid `0.2.0` archive MUST converge cleanly to `0.2.0` and prune stale temp directories/files

- **GIVEN** a standalone `grid` client already installed at `0.2.0` whose `<home>/libexec/grid/0.2.0/gridd` already exists
- **WHEN** `LinkGriddAtCurrent(home)` is invoked for incremental `gridd` activation
- **THEN** `<home>/bin/gridd` is atomically linked to `../libexec/grid/current/gridd` without disrupting the live `<home>/libexec/grid/0.2.0/` directory

#### R3: Independent `grid-desktop` Direct Installer
`src/internal/releases/grid_desktop.go` SHALL resolve, fail-closed SHA256-verify, install, inspect, update, and remove packaged `Grid.app` (macOS `grid-desktop-{version}-{arm64,x64}.dmg`) and Linux AppImage (`grid-desktop-{version}-{x86_64,arm64}.AppImage`) directly from `shllai/grid` release URLs via `/releases/latest` redirects without installing or requiring a local `grid` CLI, `gridd`, `gmux`, or `tmux`.

- **GIVEN** an offline fixture server serving `grid-desktop-{version}-{arch}.{AppImage,dmg}` and its SHA256 digest in `checksums.txt` (or `SHA256SUMS` / `grid-desktop-checksums.txt`)
- **WHEN** `InstallGridDesktop` runs on graphical Linux (or macOS via mocked `internal/proc` `hdiutil`/`codesign`/`ditto` runner)
- **THEN** Linux installs `<home>/libexec/grid-desktop/<ver>/grid-desktop.AppImage` (`0755`) + `current` + `<home>/bin/grid-desktop` and macOS swaps `<desktop-dir>/Grid.app` after `codesign --verify --deep --strict`
- **AND** `GridDesktopInstalled` derives the installed version statelessly from disk (`libexec/grid-desktop/current` on Linux, `Grid.app/Contents/Info.plist` on macOS)

- **GIVEN** a release whose checksums omit or mismatch the desktop asset
- **WHEN** `InstallGridDesktop` runs
- **THEN** it SHALL fail closed with `ErrMissingDigest` or `ErrChecksumMismatch` before modifying any installed files

- **GIVEN** a headless Linux environment (`DISPLAY`, `WAYLAND_DISPLAY`, and `XDG_CURRENT_DESKTOP` all unset)
- **WHEN** `InstallGridDesktop` checks display availability
- **THEN** it SHALL return a typed headless-Linux refusal error (`ErrDesktopHeadlessLinux`) so `grid --all` skips cleanly with a note while explicit `shll install grid-desktop` reports an actionable refusal

### cli: Independent Grid Install Profiles & Lifecycle

#### R4: Grid Profile Descriptors and Argument Validation
`src/cmd/shll/tools.go` SHALL keep the 9-tool `Roster` and `ManagedEngines` (`gmux`) intact while defining canonical Grid profile constants (`gridToolName`, `griddToolName`, `gridDesktopToolName`, `allFlag`), extending `resolveTargets`/`validTargets` to accept `gridd` and `grid-desktop`, and providing a shared profile-argument validator that accepts `grid`, `gridd`, `grid-desktop`, and `grid --all` while rejecting `--all` without `grid` (exit 2) and rejecting non-Grid positional targets on `install`/`uninstall`.

- **GIVEN** `shll install`, `shll update`, `shll uninstall`, or `shll doctor`
- **WHEN** invoked with `--all` without `grid` (e.g., `--all` alone, `gridd --all`, `grid-desktop --all`, or `grid hop --all`)
- **THEN** the command SHALL exit with usage code `2` before any network or disk side effects

- **GIVEN** `shll install hop` or `shll uninstall hop`
- **WHEN** executed
- **THEN** the command SHALL fail fast before any probe with an actionable error naming bare `shll install`/`shll uninstall` and the supported Grid profiles (`grid`, `gridd`, `grid-desktop`, `grid --all`)

#### R5: Independent `shll install` Profiles and Whole-Suite Auto-Adoption
`src/cmd/shll/install.go` SHALL support `shll install grid`, `shll install gridd`, `shll install grid-desktop`, `shll install grid --all`, and existing bare `shll install` (whole suite), honoring `--dry-run`, `--no-shell-setup`, `--no-agent-setup`, and `--no-trust`.

- **GIVEN** a clean `<shll-home>`
- **WHEN** `shll install grid` runs
- **THEN** only `bin/grid` and `libexec/grid/<ver>/` are provisioned; `bin/gridd`, `tmux`, `gmux`, `gmuxd`, `grid-desktop`, and unrelated toolkit tools MUST NOT be installed

- **GIVEN** a clean `<shll-home>`
- **WHEN** `shll install gridd` runs
- **THEN** the matched `grid` + `gridd` pair (with `code-bridge/`) and managed `gmux` (`bin/gmux`, `bin/gmuxd`) are provisioned; `tmux`, `grid-desktop`, and unrelated toolkit tools MUST NOT be installed

- **GIVEN** a clean `<shll-home>`
- **WHEN** `shll install grid-desktop` runs on a graphical host
- **THEN** only `grid-desktop` is provisioned; `grid`, `gridd`, `gmux`, `gmuxd`, `tmux`, and unrelated toolkit tools MUST NOT be installed

- **GIVEN** a clean `<shll-home>`
- **WHEN** `shll install grid --all` runs
- **THEN** matched `grid` + `gridd` + `code-bridge/`, managed `gmux`, and `grid-desktop` (skipped with a note on headless Linux) are provisioned; `tmux` and unrelated HexoKit toolkit tools MUST NOT be installed

- **GIVEN** an existing `shll install` (no args) run
- **WHEN** the resolved `shllai/grid` archive ships `gridd`
- **THEN** bare `shll install` provisions the matched `grid` + `gridd` pair alongside the rest of the suite; when serving a legacy `grid`-only archive (and `gridd` is not already active), it installs `grid` cleanly without failing

#### R6: Independent `shll update` Profiles and Host-Pair Alignment
`src/cmd/shll/update.go` and `src/cmd/shll/direct.go` SHALL decouple client-only `shll update grid` from `gmux`, keep `grid` and `gridd` atomically aligned whenever `gridd` is installed on the host, support `shll update gridd`, `shll update grid-desktop`, and `shll update grid --all`, preserve stable post-swap hooks (`grid update --post-swap` / `grid daemon restart --if-running`), preserve `~/.config/grid/`, `$XDG_STATE_HOME/grid/`, and live running `gmuxd` processes, and never require a remote server upgrade when updating a client profile.

- **GIVEN** a client-only `grid` install (`bin/grid` present, `bin/gridd` absent)
- **WHEN** `shll update grid` runs against a newer archive (matched-pair or legacy `grid`-only)
- **THEN** only `bin/grid` / `libexec/grid/` is updated; `bin/gridd`, `gmux`, `tmux`, and `grid-desktop` MUST NOT be installed

- **GIVEN** a host with `bin/gridd` active (from `shll install gridd`, `grid --all`, or whole-suite) and a live running `gmuxd` process
- **WHEN** `shll update grid` or `shll update gridd` runs against a newer matched-pair archive
- **THEN** `bin/grid` and `bin/gridd` both swap atomically to the new version, `shll update gridd` also updates managed `gmux` live-safely without signaling or killing the running `gmuxd` PID, and the post-swap hook runs

- **GIVEN** a host with `bin/gridd` active
- **WHEN** `shll update grid`, `shll update gridd`, or bare `shll update` resolves a legacy `grid`-only archive lacking `gridd`
- **THEN** the update SHALL fail closed before swapping `libexec/grid/current`, preserving both `bin/grid` and `bin/gridd` at the previous version

- **GIVEN** a standalone `grid-desktop` install
- **WHEN** `shll update grid-desktop` runs
- **THEN** only `grid-desktop` updates; no `grid`, `gridd`, `gmux`, or `tmux` binary is installed or required

#### R7: Independent `shll uninstall` Profiles and Stateless Dependency Retention
`src/cmd/shll/uninstall.go` SHALL support `shll uninstall grid`, `shll uninstall gridd`, `shll uninstall grid-desktop`, `shll uninstall grid --all`, and existing bare `shll uninstall`, enforcing confirmation / `--yes` / `--dry-run` / non-TTY refusal, stateless dependency retention across overlapping profiles, and complete preservation of `~/.config/grid/`, `$XDG_STATE_HOME/grid/`, running `gmuxd` processes, and unrelated toolkit installations.

- **GIVEN** a host with `gridd` installed (`bin/gridd` present)
- **WHEN** `shll uninstall grid --yes` runs
- **THEN** `bin/grid` and `libexec/grid/` MUST be retained with an explicit note explaining that `grid` is still required by `gridd` (pointing to `shll uninstall gridd` or `shll uninstall grid --all`)

- **GIVEN** a host with `gridd` installed (either standalone or incremental after `shll install grid`)
- **WHEN** `shll uninstall gridd --yes` runs
- **THEN** `bin/gridd` is removed, `bin/grid` + `libexec/grid/` are retained with a clear note, and managed `gmux` is removed ONLY when no unrelated whole-suite tool (e.g. `hexokit`) is direct-installed (retained with a note otherwise); running `gmuxd` processes are never signaled or killed

- **GIVEN** a host with `grid-desktop` installed alongside `grid` / `gridd` / `gmux`
- **WHEN** `shll uninstall grid-desktop --yes` runs
- **THEN** only `grid-desktop` is removed; `grid`, `gridd`, `gmux`, and unrelated toolkit tools stay intact

- **GIVEN** a host with `grid`, `gridd`, `gmux`, and `grid-desktop` installed alongside unrelated toolkit tools (e.g. `hop`, `wt`) and user config/state dirs
- **WHEN** `shll uninstall grid --all --yes` runs
- **THEN** `grid-desktop`, `bin/gridd`, `bin/grid`, `libexec/grid/`, and managed `gmux` (when no whole-suite tool requires it) are removed while `~/.config/grid/`, `$XDG_STATE_HOME/grid/`, running `gmuxd`, `tmux`, and unrelated toolkit tools remain intact

#### R8: Inspection Surfaces (`shll doctor`, `shll version`, `shll check-updates`)
`src/cmd/shll/direct.go`, `doctor.go`, `version.go`, and `check_updates.go` SHALL inspect `grid`, `gridd` (symlink identity, `--version`, pair alignment with `grid`, `code-bridge/` presence, `PATH` shadow collision), and `grid-desktop`, supporting profile-scoped `shll doctor [grid|gridd|grid-desktop]` and `shll doctor grid --all` (text and `--json`) alongside backward-compatible bare `shll doctor`, plus `gridd` and `grid-desktop` rows in `shll version`.

- **GIVEN** a clean standalone `shll install grid` host (no `gridd`, `gmux`, `tmux`, or other toolkit tools)
- **WHEN** `shll doctor grid` (or `shll doctor grid --json`) runs
- **THEN** it checks only `grid`, reports `OK`, and exits `0`

- **GIVEN** a clean headless `shll install gridd` host (no `tmux`, `grid-desktop`, or other toolkit tools)
- **WHEN** `shll doctor gridd` runs
- **THEN** it checks `grid`, `gridd` (aligned with `grid` + `gridd --version` + `code-bridge/`), and `gmux` (`gmux` + `gmuxd`), reports `OK`, and exits `0`

- **GIVEN** a host where `bin/gridd` is dangling, points to a different version than `bin/grid`, or fails `gridd --version`
- **WHEN** `shll doctor` or `shll doctor gridd` runs
- **THEN** it reports `FAIL` with an actionable suggestion (`run 'shll install gridd'` or `try 'shll update gridd'`) and exits `1`

- **GIVEN** a clean `shll install grid-desktop` host
- **WHEN** `shll doctor grid-desktop` runs
- **THEN** it checks only `grid-desktop`, reports `OK`, and exits `0`

- **GIVEN** any host
- **WHEN** `shll version` runs
- **THEN** it includes `gridd` and `grid-desktop` rows alongside `shll`, `Roster`, and `gmux`, displaying `not installed` when absent

### docs: Standards, Skill & Demo Evidence

#### R9: Document Artifact Contract, Independent Profiles, and PR Evidence
`docs/site/standards/install-composition.md` (synced to `src/cmd/shll/standards/install-composition.md` via `scripts/sync-standards.sh`), `src/cmd/shll/skill/skill.md`, `src/cmd/shll/root.go`, and `docs/demos/grid-profiles.demo` (plus `scripts/demo.sh` `FAKE_TOOLS` if needed) SHALL document the dual-binary candidate/release archive contract, legacy `grid`-only archive compatibility, desktop artifact checksum requirement, and the four independent Grid profiles across `install`/`update`/`uninstall`/`doctor`.

- **GIVEN** the updated canonical `docs/site/standards/install-composition.md`
- **WHEN** `scripts/sync-standards.sh` and `go test ./...` run
- **THEN** `TestStandardsEmbedMatchesCanonical` and `help-dump` conformance tests pass

- **GIVEN** `docs/demos/grid-profiles.demo`
- **WHEN** `just demo grid-profiles --before` runs in the isolated rig
- **THEN** it produces clean Before/After CLI transcripts demonstrating the new profile commands, help, dry-run/validation, and inspection surfaces without touching live workspaces

### Non-Goals

- Modifying `shllai/grid` or publishing a public GitHub release — all work stays strictly within `shllai/shll-cli` using offline candidate/legacy archive fixtures.
- Supporting Windows (`grid-desktop-*.exe`) — out of scope per Constitution Cross-Platform Behavior (`darwin/{amd64,arm64}` and `linux/{amd64,arm64}` only).
- Adding a local state database or profile-tracking manifest file — prohibited by Constitution Principle II.
- Adding per-tool `shll install <other-tool>` / `shll uninstall <other-tool>` for non-Grid toolkit tools — bare `shll install`/`uninstall` remains whole-suite for the rest of the HexoKit roster.

### Design Decisions

#### Stateless On-Disk Profile Derivation and Conservative Uninstall Retention
**Decision**: Derive all installed Grid profiles exclusively from on-disk symlinks and bundle paths (`bin/grid`, `bin/gridd`, `libexec/grid/current`, `libexec/gmux/current`, `libexec/grid-desktop/current` or macOS `Grid.app/Contents/Info.plist`), retain `bin/grid` when `shll uninstall gridd` runs, retain `grid` when `shll uninstall grid` runs while `gridd` is installed, and remove `gmux` on `shll uninstall gridd` / `grid --all` only when no unrelated whole-suite tool is installed.
**Why**: Satisfies Constitution II (no database, no state file), makes `grid` + `gridd` host-pair alignment atomic via the single `libexec/grid/current` symlink, and guarantees incremental profile combinations (`grid` + `gridd` → uninstall `gridd`) never break a remaining profile while `shll uninstall grid --all` offers clean full Grid removal.
**Rejected**: Writing a `.profiles.json` state file (violates Constitution II and introduces state drift if binaries are manually touched) or unconditionally deleting `bin/grid` on `uninstall gridd` (breaks users who installed `grid` client independently before adding `gridd`).
*Introduced by*: 261230-okoh-grid-gridd-install-profiles

#### Keep 9-Tool `Roster` Unchanged with Grid Profile Descriptors Alongside
**Decision**: Keep `Roster` at its exact 9 entries (`hexokit`, `rk-desktop`, `grid`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`) and model `gridd` and `grid-desktop` as Grid profile descriptors in `tools.go` (accepted by `resolveTargets`, `install`, `update`, `uninstall`, `doctor`, and `version`).
**Why**: Preserves `TestRosterOrder`, `shll list`, `shll setup agent` skill placement, and unrelated toolkit commands without treating `gridd` or `grid-desktop` as standalone HexoKit suite tools required on every host.
**Rejected**: Adding `gridd` and `grid-desktop` to `Roster` (would break headless hosts on bare `shll doctor`, bloat `shll list` and agent skill triggers, and force desktop installs onto server-only hosts).
*Introduced by*: 261230-okoh-grid-gridd-install-profiles

#### Fail-Closed SHA256 Verification for `grid-desktop` Assets
**Decision**: Resolve `grid-desktop` via `LatestTag(ctx, "grid")` redirects and verify downloaded `.dmg` / `.AppImage` files fail-closed against `checksums.txt` (falling back to `SHA256SUMS` and `grid-desktop-checksums.txt`).
**Why**: Preserves zero GitHub REST API quota, enforces the same fail-closed verification bar as every other asset in `internal/releases`, and documents the checksum expectation for `shllai/grid` release CI in the artifact contract and PR handoff.
**Rejected**: Skipping SHA256 verification on desktop assets (weakens security boundary, especially on Linux where no `codesign` gate exists) or adding GitHub REST API calls (re-introduces the 60 req/hr unauthenticated rate limit).
*Introduced by*: 261230-okoh-grid-gridd-install-profiles

## Tasks

### Phase 1: Setup & Archive Primitives

- [x] T001 Extend `src/internal/releases/layout.go` with `RemoveManagedSymlink(home, tool, linkName)`, rollback of `backupDir` if `atomicSymlink(ver, curLink)` fails in `AtomicSwap`, stale `.tmp-*` symlink cleanup in `BinDir`, and a package-internal `atomicSymlinkFn` seam for deterministic interrupted-swap tests; add unit tests in `src/internal/releases/layout_test.go` <!-- R2 -->
- [x] T002 Extend `src/internal/releases/releases.go` and `src/internal/releases/grid.go` with optional-binary/optional-symlink handling on `ToolSpec`, SHL-170 constants (`GriddBinaryName`, `GridDesktopName`, `GridCodeBridgeDir`, `GridCodeBridgeVSIX`, `GridCodeBridgeVersion`), `GridClientSpec()`, `GridServerSpec()`, `GridAutoSpec(requireGridd bool)`, `code-bridge/` completeness validation, and stateless helpers (`GriddInstalled`, `GriddLinkPresent`, `GridCodeBridgeInstalled`, `LinkGriddAtCurrent`); add candidate + legacy archive and interrupted-swap unit tests in `src/internal/releases/grid_test.go` <!-- R1 -->
- [x] T003 [P] Implement `src/internal/releases/grid_desktop.go` with `GridDesktopAssetName`, fail-closed SHA256 verification (`checksums.txt` / `SHA256SUMS` / `grid-desktop-checksums.txt`), Linux managed AppImage install/inspect/remove (`libexec/grid-desktop/<ver>/grid-desktop.AppImage` + `bin/grid-desktop`, graphical display check with `ErrDesktopHeadlessLinux`), and macOS `Grid.app` install/inspect/remove (`Info.plist` + injectable `DesktopRunner` seam wired to `internal/proc` for `hdiutil`/`codesign`/`ditto`); add offline unit tests in `src/internal/releases/grid_desktop_test.go` <!-- R3 --> <!-- rework: deduplicate resolveDesktopExpectedSHA256 via shared resolveExpectedSHA256FromURLs in releases.go -->

### Phase 2: Core Implementation

- [x] T004 Update `src/cmd/shll/tools.go` (and `src/cmd/shll/tools_test.go`) to define Grid profile constants (`griddToolName`, `gridDesktopToolName`, `allFlag`), parse/validate Grid profile invocations (`parseGridProfileArgs`), and accept `gridd` and `grid-desktop` in `resolveTargets` and `validTargets` while preserving the 9-tool `Roster` <!-- R4 -->
- [x] T005 Update `src/cmd/shll/direct.go` to extend `gridStatus` and `probeGridStatus` with `gridd` presence, alignment, symlink validity, `--version`, `PATH` shadow collision, and `code-bridge/` checks, plus add `gridDesktopStatus` and `probeGridDesktopStatus` <!-- R8 --> <!-- rework: handle grid-desktop and gridd statelessly in probeInstalledVersionAny and prevent skill.go from launching grid-desktop GUI AppImage -->
- [x] T006 Update `src/cmd/shll/install.go` (and `src/cmd/shll/install_test.go`) to add `--all` flag and support `shll install grid`, `shll install gridd`, `shll install grid-desktop`, and `shll install grid --all` (with `--dry-run`, `--no-shell-setup`, `--no-agent-setup`), plus auto-adopt matched `grid`+`gridd` on bare whole-suite `shll install` while degrading gracefully on legacy `grid`-only archives <!-- R5 -->
- [x] T007 Update `src/cmd/shll/update.go` (and `src/cmd/shll/update_test.go`) to add `--all` flag, decouple standalone `shll update grid` from `gmux`, keep `grid`+`gridd` atomically aligned whenever `gridd` is active (failing closed on legacy `grid`-only archives), support `shll update gridd`, `shll update grid-desktop`, and `shll update grid --all`, and preserve post-swap hooks and live `gmuxd` processes <!-- R6 -->
- [x] T008 Update `src/cmd/shll/uninstall.go` (and `src/cmd/shll/uninstall_test.go`) to add `--all` flag and support `shll uninstall grid`, `shll uninstall gridd`, `shll uninstall grid-desktop`, and `shll uninstall grid --all` with stateless dependency retention, confirmation / `--dry-run` / `--yes` / non-TTY guard, and whole-suite cleanup of `bin/gridd` and managed `grid-desktop` <!-- R7 --> <!-- rework: gate grid CLI retention note on griddPresent when gridd is absent -->

### Phase 3: Integration, Edge Cases & Fixture Verification

- [x] T009 Update `src/cmd/shll/doctor.go`, `src/cmd/shll/version.go`, `src/cmd/shll/check_updates.go` (and `doctor_test.go`, `version_test.go`, `check_updates_test.go`) to enrich bare `shll doctor`'s `grid` row with `gridd` pair-alignment/`code-bridge/`/shadow checks, add profile-scoped `shll doctor [grid|gridd|grid-desktop]` and `shll doctor grid --all` (text + `--json`), and add `gridd` and `grid-desktop` rows to `shll version` <!-- R8 --> <!-- rework: fix griddVersion fallback on broken PATH binary and clean unused imports in version_test.go -->
- [x] T010 Write end-to-end offline fixture test suite in `src/cmd/shll/grid_profiles_test.go` (and update `src/cmd/shll/grid_gmux_test.go`) covering candidate matched-pair archives, legacy `grid`-only archives, all 4 clean installs, incremental combinations, updates, interrupted swaps with retry recovery, inspection (`doctor`/`version`), removal with dependency retention, live running `gmuxd` PID preservation, `~/.config/grid` + `$XDG_STATE_HOME/grid` preservation, and unrelated toolkit isolation <!-- R1, R2, R3, R5, R6, R7, R8 -->

### Phase 4: Polish & Documentation

- [x] T011 [P] Update `docs/site/standards/install-composition.md`, run `scripts/sync-standards.sh` to sync `src/cmd/shll/standards/install-composition.md`, and update `src/cmd/shll/skill/skill.md` and `src/cmd/shll/root.go` help text to document the Grid archive contract and independent profiles <!-- R9 -->
- [x] T012 [P] Add `docs/demos/grid-profiles.demo` (and update `scripts/demo.sh` `FAKE_TOOLS` with `gridd` if needed), run full Go test suite (`go test -race ./...` and cross-platform compile checks for `darwin/{amd64,arm64}` and `linux/{amd64,arm64}`), and verify `just demo grid-profiles --before` and `just demo standards --before` <!-- R9 -->

## Execution Order

- T001 blocks T002 (`GridServerSpec` and `LinkGriddAtCurrent` depend on hardened `AtomicSwap` and `RemoveManagedSymlink`)
- T002 and T003 can run in parallel once T001 finishes, and both block T005–T009
- T004 and T005 block T006, T007, T008, and T009
- T006, T007, T008, and T009 block T010
- T011 and T012 run after core CLI surfaces stabilize

## Acceptance

### Functional Completeness

- [x] A-001 R1: `GridClientSpec`, `GridServerSpec`, `GridAutoSpec`, `GriddInstalled`, `GriddLinkPresent`, `GridCodeBridgeInstalled`, `LinkGriddAtCurrent`, and `RemoveManagedSymlink` are implemented and handle both SHL-170 dual-binary archives (`grid`, `gridd`, `code-bridge/{grid-code-bridge.vsix,VERSION}`) and legacy `grid`-only archives
- [x] A-002 R2: `AtomicSwap` restores `backupDir` on `current` flip failure, defers `pruneOldVersions` until all symlinks succeed, and cleans stale `.staging-*`/`.replacing-*`/`.download-*`/`.tmp-*` files on retry
- [x] A-003 R3: `grid_desktop.go` resolves, fail-closed SHA256-verifies, installs, inspects, updates, and removes `grid-desktop` on Linux (managed AppImage layout + display check) and macOS (`Grid.app` + `Info.plist` + `internal/proc` runner seam) with zero local `grid`/`gridd`/`gmux`/`tmux` dependencies
- [x] A-004 R4: `tools.go` preserves the 9-tool `Roster` and `TestRosterOrder`, accepts `gridd` and `grid-desktop` in `resolveTargets`/`validTargets`, and validates Grid profiles + `--all` flag consistently
- [x] A-005 R5: `shll install grid`, `shll install gridd`, `shll install grid-desktop`, `shll install grid --all`, and bare `shll install` each provision their exact required components and nothing outside their profile boundary
- [x] A-006 R6: `shll update grid` (client-only vs aligned with active `gridd`), `shll update gridd`, `shll update grid-desktop`, `shll update grid --all`, and bare `shll update` obey client isolation, host-pair alignment, legacy fail-closed guard, stable post-swap hooks, and live-`gmuxd` safety
- [x] A-007 R7: `shll uninstall grid`, `shll uninstall gridd`, `shll uninstall grid-desktop`, `shll uninstall grid --all`, and bare `shll uninstall` enforce confirmation/`--dry-run`/`--yes`/non-TTY guard and stateless dependency retention
- [x] A-008 R8: `shll doctor` (bare and profile-scoped `grid`, `gridd`, `grid-desktop`, `grid --all`, text + `--json`), `shll version`, and `shll check-updates` accurately inspect healthy, missing, dangling, misaligned, and shadowed states
- [x] A-009 R9: `docs/site/standards/install-composition.md`, synced `src/cmd/shll/standards/install-composition.md`, `src/cmd/shll/skill/skill.md`, `src/cmd/shll/root.go`, and `docs/demos/grid-profiles.demo` document the archive contract and independent profiles

### Behavioral Correctness

- [x] A-010 R6: Client-only `shll update grid` no longer pulls in `gmux`, `tmux`, or `gridd` (previous unconditional `gridSelected && !gmuxSelected` coupling removed for client-only hosts)
- [x] A-011 R5: Positional arguments on `shll install` and `shll uninstall` accept Grid profiles (`grid`, `gridd`, `grid-desktop`, `grid --all`) while still rejecting non-Grid tool names before any probe
- [x] A-012 R8: Bare `shll doctor` preserves its whole-suite row set while validating `gridd` alignment and `code-bridge/` when `bin/gridd` is active; profile-scoped `shll doctor` exits `0` on clean single-profile hosts
- [x] A-013 R9: `TestStandardsEmbedMatchesCanonical` and `help-dump` conformance tests pass after standard and CLI flag updates

### Scenario Coverage

- [x] A-014 R5: Offline fixture tests verify all 4 clean installs (`grid`, `gridd`, `grid-desktop`, `grid --all`) and verify neither client profile pulls in `tmux`, `gmux`, or a local server
- [x] A-015 R5: Offline fixture tests verify incremental profile combinations (`grid` → `gridd`, `grid` → `grid-desktop`, `grid-desktop` → `grid`, `gridd` → `grid-desktop`, `grid` → `grid --all`) and coexistence with unrelated toolkit installations
- [x] A-016 R6: Offline fixture tests verify updates across old (`grid`-only) and new (matched-pair) archives, including client update without remote upgrade, host-pair alignment, and live running `gmuxd` PID survival
- [x] A-017 R2: Offline fixture tests simulate interrupted swaps (download, checksum, missing `gridd`, injected symlink/rename failure, stale temp files) and verify prior stable executable paths survive and retry converges
- [x] A-018 R7: Offline fixture tests verify removal with dependency retention (`uninstall grid` retains when `gridd` present; `uninstall gridd` retains `grid` and retains `gmux` when whole-suite present; `uninstall grid-desktop` leaves CLI/daemon intact; `uninstall grid --all` cleans all Grid components while preserving `~/.config/grid`, `$XDG_STATE_HOME/grid`, live `gmuxd`, and unrelated tools)
- [x] A-019 R8: Offline fixture tests verify `shll doctor` (bare and profile-scoped, text + `--json`) and `shll version` across healthy, dangling, misaligned, and PATH-shadowed setups

### Edge Cases & Error Handling

- [x] A-020 R1: Installing or updating `gridd` (or updating `grid` when `bin/gridd` is active) against a legacy `grid`-only archive fails closed without modifying `libexec/grid/current` or `bin/`
- [x] A-021 R3: Headless Linux skips `grid-desktop` cleanly with a note during `grid --all` and fails with an actionable message on explicit `shll install grid-desktop`
- [x] A-022 R4: Passing `--all` without `grid` (e.g. `shll install --all`, `shll update gridd --all`, `shll uninstall --all`, `shll doctor --all`) exits with usage code `2`
- [x] A-023 R7: Profile-scoped `shll uninstall` refuses on non-TTY stdin without `--yes` and makes zero disk mutations under `--dry-run`

### Code Quality

- [x] A-024 Pattern consistency: New code follows existing `internal/releases` and `cmd/shll` naming, error-sentinel (`errSilent`/`errExitCode`), and tabwriter/JSON patterns
- [x] A-025 No unnecessary duplication: Shared Grid profile parsing, symlink helpers, and checksum/download primitives are reused across `install`, `update`, `uninstall`, and `doctor`
- [x] A-026 Focused functions & named constants: No magic strings/timeouts/paths; functions stay concise and readable per `fab/project/code-quality.md`
- [x] A-027 Cross-platform compilation: `GOOS={darwin,linux} GOARCH={amd64,arm64} go build ./cmd/shll` succeeds cleanly and `go test -race ./...` passes from `src/`
- [x] A-028 Stateless design: Zero state files or databases are created; all profile state is re-derived from `<shll-home>` and platform bundle paths (Constitution II)

### Security

- [x] A-029 R3: All subprocesses (including macOS `hdiutil`/`codesign`/`ditto` in `grid_desktop.go`) route through `internal/proc` with explicit argument slices and context timeouts — zero shell strings and zero raw `os/exec` in `src/cmd/shll/` (Constitution I)
- [x] A-030 R1: All `net/http` usage remains strictly isolated inside `src/internal/releases/` (`TestCmdShllNoNetHTTP` passes)
- [x] A-031 R3: Both tarballs and `grid-desktop` assets enforce fail-closed SHA256 verification before any extraction or filesystem swap

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/internal/releases/grid.go:38` (`GridSpec`) — now delegates to `GridClientSpec()` with zero production call sites (only called by existing unit tests in `grid_test.go`, `direct_test.go`, and `install_test.go`); removable once tests reference `GridClientSpec()`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use `shll install`/`update`/`uninstall`/`doctor` with `grid`, `gridd`, `grid-desktop`, and `grid --all`, keeping bare no-arg whole-suite behavior intact | Matches SHL-176 brief and cobra target conventions; `--all` restricted to `grid` (exit 2 otherwise) | S:85 R:85 A:85 D:85 |
| 2 | Certain | Derive all profile state statelessly from `<shll-home>` symlinks/directories and macOS `Grid.app/Contents/Info.plist` | Required by Constitution II; `libexec/grid/current` guarantees atomic `grid`+`gridd` host-pair version alignment | S:80 R:85 A:95 D:90 |
| 3 | Confident | Retain `bin/grid` on `shll uninstall gridd`, retain `grid` on `shll uninstall grid` when `gridd` is active, and remove `gmux` only when no unrelated whole-suite tool (e.g. `hexokit`) is direct-installed | Statelessly preserves incremental combinations (`grid` + `gridd` → uninstall `gridd`) while `shll uninstall grid --all` cleanly removes all Grid components | S:70 R:75 A:70 D:65 |
| 4 | Confident | Enforce fail-closed SHA256 verification for `grid-desktop` against `checksums.txt` / `SHA256SUMS` / `grid-desktop-checksums.txt` using `/releases/latest` redirects | Keeps zero GitHub REST API quota and consistent fail-closed security; downstream `shllai/grid` CI checksum requirement documented in artifact contract and PR handoff | S:55 R:75 A:65 D:60 |
| 5 | Confident | Install Linux `grid-desktop` under `<shll-home>/libexec/grid-desktop/<ver>/grid-desktop.AppImage` + `<shll-home>/bin/grid-desktop`, and macOS `Grid.app` under `/Applications` with test seam + `internal/proc` runner | Works without local `grid` CLI, daemon, `sudo`, or FUSE while conforming to `SHLL_HOME` isolation and Linux CI testability | S:60 R:70 A:65 D:55 |
| 6 | Confident | Keep 9-tool `Roster` unchanged and model `gridd` / `grid-desktop` as Grid profile descriptors outside `Roster` | Preserves `TestRosterOrder`, `shll list`, and `shll setup agent` while supporting all Grid profiles across lifecycle and inspection commands | S:75 R:80 A:85 D:75 |
| 7 | Confident | Whole-suite `shll install`/`update` auto-links `bin/gridd` when the archive ships `gridd` and degrades to `grid`-only on legacy archives (failing closed only if `bin/gridd` is already active) | Maintains full backward compatibility with published `v0.1.x` `grid`-only releases while adopting matched pairs automatically | S:75 R:80 A:80 D:75 |
| 8 | Confident | Add `gridd` and `grid-desktop` rows to `shll version` and profile-scoped `shll doctor [grid/gridd/grid-desktop]` + `grid --all` | Enables exit-0 inspection for every standalone profile and complete version visibility without breaking bare `shll doctor` | S:70 R:80 A:80 D:70 |

8 assumptions (2 certain, 6 confident, 0 tentative).
