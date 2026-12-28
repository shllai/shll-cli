# Plan: Wire hexomux into shll-cli managed roster

**Change**: 261228-3bbb-wire-hexomux-managed-roster
**Intake**: `intake.md`

## Requirements

### Internal Releases: Managed `hexomux` Packaging & Dual-Binary Layout

#### R1: Managed `hexomux` Release Spec (`internal/releases`)
`internal/releases` SHALL expose a `HexomuxSpec()` function and named constants (`HexomuxRepo = "hexomux"`, `HexomuxTarballPattern = "hexomux-{version}-{os}-{arch}.tar.gz"`, `HexomuxBinaryName = "hexomux"`, `HexomuxDaemonName = "hexomuxd"`, `HexomuxSourceSystem = TmuxSourceSystem`, `HexomuxSourceManaged = TmuxSourceManaged`) targeting `shllai/hexomux` GitHub Releases across `darwin/{amd64,arm64}` and `linux/{amd64,arm64}`, declaring both `hexomux` and `hexomuxd` in `Binaries` and `Symlinks`.

- **GIVEN** `releases.HexomuxSpec()` is resolved via `ResolveRelease` against a GitHub `/releases/latest` redirect to `/releases/tag/v0.1.3`
- **WHEN** the active platform is any of `darwin/amd64`, `darwin/arm64`, `linux/amd64`, or `linux/arm64`
- **THEN** `ResolvedRelease.TarballName` equals `hexomux-0.1.3-<os>-<arch>.tar.gz`
- **AND** `ChecksumsURL` points to `checksums.txt` at the same release download URL

#### R2: Fail-Closed SHA-256 Verification, Dual-Binary Extraction, and Atomic Swap
`VerifyAndInstall(ctx, home, HexomuxSpec(), rel)` SHALL verify the downloaded tarball's SHA-256 digest fail-closed against `checksums.txt` (falling back to `SHA256SUMS`), extract into a same-filesystem staging directory verifying both `hexomux` and `hexomuxd` are present and executable (`0o755`), move staging to `${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/libexec/hexomux/<ver>/`, atomically flip `libexec/hexomux/current -> <ver>`, and atomically symlink both `bin/hexomux -> ../libexec/hexomux/current/hexomux` and `bin/hexomuxd -> ../libexec/hexomux/current/hexomuxd`.

- **GIVEN** a valid `hexomux-0.1.3-<os>-<arch>.tar.gz` containing root-level `hexomux` and `hexomuxd` binaries and a matching `checksums.txt`
- **WHEN** `VerifyAndInstall` completes
- **THEN** `<home>/libexec/hexomux/current` points to `0.1.3`, both `<home>/libexec/hexomux/0.1.3/hexomux` and `hexomuxd` are executable (`0o755`), and both `<home>/bin/hexomux` and `<home>/bin/hexomuxd` resolve to `../libexec/hexomux/current/<bin>`
- **AND** if `checksums.txt` is missing, malformed, or mismatched, OR if `hexomuxd` is missing from the archive, `VerifyAndInstall` fails closed and leaves any prior `<home>/libexec/hexomux/current` and `<home>/bin/hexomux{,d}` untouched

#### R3: Dual-Binary Managed Completeness Check
`internal/releases` SHALL expose a helper (`HexomuxInstalled(home)` or `InstalledBinaries(home, tool, bins)`) that reports managed `hexomux` as completely installed ONLY when `<home>/libexec/hexomux/current` resolves to a valid version directory `<ver>`, BOTH `<home>/libexec/hexomux/<ver>/hexomux` and `hexomuxd` exist as regular files, and BOTH `<home>/bin/hexomux` and `<home>/bin/hexomuxd` exist on disk.

- **GIVEN** `<home>/libexec/hexomux/current` points to `0.1.3` with `hexomux` present
- **WHEN** `hexomuxd` is absent from `libexec/hexomux/0.1.3/` or `<home>/bin/hexomuxd` is missing
- **THEN** the managed completeness helper reports incomplete (`false`) so `shll install`/`shll update` repairs it and `shll doctor` reports `FAIL`

### CLI Probes & Subcommands

#### R4: Shared `hexomux` Status Probe (`src/cmd/shll/direct.go`)
`probeHexomuxStatus(ctx, home)` SHALL inspect `<home>/libexec/hexomux/current` first (preferring `shll-managed` over system `PATH`) and fall back to non-managed `PATH` `hexomux` (via `proc.Path`, excluding paths under `home`). Version probing SHALL invoke `<bin> --version` strictly through `internal/proc` (`proc.Run`) bounded by `versionTimeout` (2s, local) and normalize via `normalizeVersion`. `Managed` SHALL be `true` only when both `hexomux` and `hexomuxd` (plus both `bin/` symlinks) exist AND `hexomux --version` succeeds with a non-empty normalized version.

- **GIVEN** both managed `<home>/bin/hexomux` (`hexomux version v0.1.3`) with `hexomuxd` and a system `/usr/local/bin/hexomux` (`hexomux version v0.1.0`) exist
- **WHEN** `probeHexomuxStatus(ctx, home)` runs
- **THEN** it returns `Installed: true`, `Managed: true`, `DaemonPresent: true`, `VersionOK: true`, `Version: "v0.1.3"`, `ManagedVersion: "0.1.3"`, `Source: "shll-managed"`
- **AND** when no managed layout exists and `/usr/local/bin/hexomux` reports `hexomux version v0.1.0`, it returns `Installed: true`, `Managed: false`, `VersionOK: true`, `Version: "v0.1.0"`, `Source: "system"`

#### R5: `shll install` Unconditional Managed `hexomux` Provisioning
`shll install` SHALL probe `probeHexomuxStatus(ctx, home)` and download/install managed `shllai/hexomux` via `releases.HexomuxSpec()` whenever `!hexomuxSt.Managed` (even when a system `hexomux` exists on `PATH`, or when a partial managed install is missing `hexomuxd`). `--dry-run` SHALL preview `hexomux` as `download hexomux-<latest>-<os>-<arch>.tar.gz (shllai/hexomux)`. Re-running `shll install` when managed `hexomux` (+ `hexomuxd`) and all roster tools + managed `tmux` are installed SHALL be idempotent (`All shll tools already installed.`).

- **GIVEN** a host with no managed `hexomux` (either absent or system-only `hexomux` on `PATH`)
- **WHEN** `shll install` runs
- **THEN** it downloads, verifies, extracts, and symlinks both `<home>/bin/hexomux` and `<home>/bin/hexomuxd` in the parallel `InstallAll` pool
- **AND** `shll install --dry-run` prints the `hexomux` download preview row without touching disk

#### R6: `shll update` Live-Safe Managed `hexomux` Upgrades
On bare `shll update` (zero positional targets), `shll` SHALL include `hexomux` (`releases.HexomuxSpec()`) in the parallel `ResolveAll` / `InstallAll` sweep, scheduling a swap when `!hexomuxSt.Managed` or `changelog.CompareVer(resolved.Version, beforeVer) > 0` and skipping when already up to date. Swapping `hexomux` MUST NOT execute a `PostUpdate` hook, MUST NOT trigger `--allow-major`, MUST NOT churn agent-harness hooks (`isAgentRelevantTool("hexomux") == false`), and MUST NOT signal, stop, or kill running per-workspace `hexomuxd` processes mid-session. Upgrades/installs SHALL be recorded in `What changed:` digest changes. `validTargets()` SHALL remain scoped to `shll` + `Roster`.

- **GIVEN** a running `hexomuxd` child process started from `<home>/bin/hexomuxd` (pointing at managed version `0.1.0`) and a newer `shllai/hexomux` release `v0.1.3`
- **WHEN** `shll update` runs
- **THEN** `<home>/libexec/hexomux/current` flips atomically to `0.1.3`, both `<home>/bin/hexomux` and `<home>/bin/hexomuxd` resolve to `0.1.3`, and the already-running `0.1.0` `hexomuxd` process remains alive with zero signals sent
- **AND** running `shll update` again when `0.1.3` is already installed performs no swap

#### R7: `shll version` `hexomux` Row
`shll version` SHALL append a `hexomux` row after the `Roster` rows in its plain-text `tabwriter` output, probing `hexomux --version` via `probeVersionByName(ctx, releases.HexomuxBinaryName)` (bounded by `versionTimeout = 2s`, local, via `internal/proc`), normalizing output through `normalizeVersion` (`hexomux version v0.1.3` -> `v0.1.3`), and emitting `not installed` on missing binary, non-zero exit, timeout, or empty output.

- **GIVEN** `hexomux --version` outputs `hexomux version v0.1.3\n` within 2s
- **WHEN** `shll version` runs
- **THEN** stdout contains `len(Roster)+2` plain-text lines ending with `hexomux  v0.1.3` (column-aligned, no ANSI)
- **AND** when `hexomux` is missing or times out, the `hexomux` row prints `not installed` and exits `0`

#### R8: `shll doctor` `hexomux` Check
`shll doctor` SHALL append `evaluateHexomux(ctx, home)` after `evaluateTmux(ctx, home)` (row order: `shll`, `Roster...`, `tmux`, `hexomux`) in both aligned text and `--json` output, and include `hexomuxRes.Status == markerFail` in `anyFail` (exit 1 on FAIL):
- Missing (`!st.Installed`) -> `FAIL`, `suggestion: "run 'shll install'"`
- Present on `PATH`/managed but `--version` failed/timed out/empty (`!st.VersionOK`) -> `FAIL`, `on_path: true`, `version_ok: false`, `suggestion: "installed but 'hexomux --version' failed — try 'shll update' (or 'shll install')"` (named constant `suggestHexomuxUnreportable`, since `shll update` updates managed `hexomux` on a bare run rather than as a positional target)
- Managed layout present with working `hexomux --version` but `hexomuxd` missing (`!st.DaemonPresent`) -> `FAIL`, `on_path: true`, `version_ok: true`, `suggestion: "hexomuxd companion binary missing — run 'shll install'"`
- Healthy -> `OK`, `version: st.Version`, `source: "shll-managed"` or `"system"`, `on_path: true`, `version_ok: true`

- **GIVEN** managed `hexomux` (`v0.1.3`) and `hexomuxd` are installed under `<home>`
- **WHEN** `shll doctor` (text or `--json`) runs
- **THEN** the `hexomux` row is `OK` with version `v0.1.3` and source `shll-managed`, and total JSON items equal `len(Roster)+3`
- **AND** when `hexomux` is missing, unreportable, or missing `hexomuxd`, `shll doctor` marks the `hexomux` row `FAIL` with an actionable suggestion and exits non-zero

#### R9: Sibling Managed Surfaces (`uninstall`, `check-updates`, `versions-policy.json`, Standards)
Managed `shllai/hexomux` SHALL be wired consistently into every sibling managed-engine surface mirroring `shllai/tmux`:
- `shll uninstall`: `collectDirectUninstallTargets(home)` SHALL detect managed `libexec/hexomux/` and remove `libexec/hexomux/` plus both `bin/hexomux` and `bin/hexomuxd` symlinks via `releases.RemoveManagedTool`.
- `shll check-updates`: `checkUpdateTargets()` SHALL append a `hexomux` target after `tmux`, probing managed `hexomux` first (fallback to system `PATH` `hexomux --version` or `"none"`), resolving `latest` from `manifest.Tools["hexomux"]` (with `versions.LatestGitHubTag` fallback on `--source released` when absent from an older deployed manifest) or `versions.LatestGitHubTag` on `--source github`, reporting `update_available: true` when `!hexomuxManaged || changelog.CompareVer(latest, installed) > 0`, and computing `notable` via `versions.Notable` when managed (or `notify != "never"` when unmanaged).
- `versions-policy.json`: SHALL include `"hexomux": { "notify": "minor" }` and pass `node --test site/build.test.mjs`.
- `docs/site/standards/install-composition.md` (and synced `src/cmd/shll/standards/install-composition.md` via `./scripts/sync-standards.sh`): SHALL document managed `shllai/hexomux` alongside managed `shllai/tmux` so `TestStandardsEmbedMatchesCanonical` passes.

- **GIVEN** managed `hexomux` is installed under `<home>`
- **WHEN** `shll uninstall --yes` runs
- **THEN** `<home>/libexec/hexomux/`, `<home>/bin/hexomux`, and `<home>/bin/hexomuxd` are removed
- **AND** `shll check-updates` reports the `hexomux` row in both human table and `--json` output across `--source released` and `--source github`

### Non-Goals

- Adding `hexomux` to `Roster` (`[]Tool`) — `Roster` stays the 8 user-facing toolkit CLIs with `shll skill`/`SkillHint`/`shll list`/Homebrew tap lineage; `shllai/hexomux` is a managed runtime engine provisioned outside `Roster` like `shllai/tmux`.
- Adding a Homebrew tap formula (`sahil87/tap/hexomux`) — `shllai/hexomux` is distributed exclusively via direct GitHub Releases.
- Adding a `hexomux` daemon restart/cycle hook on upgrade — live per-workspace `hexomuxd` processes MUST stay untouched across `shll update`.

### Design Decisions

#### Provision `shllai/hexomux` outside `Roster` via `internal/releases/hexomux.go`
**Decision**: Model `shllai/hexomux` as a managed runtime dependency outside `Roster` via `releases.HexomuxSpec()` (mirroring `releases.TmuxSpec()`), while surfacing it explicitly in `shll install`, `shll update`, `shll version`, `shll doctor`, `shll uninstall`, and `shll check-updates`.
**Why**: `Roster` entries are user-facing toolkit tools required to carry `SkillHint`s in `shll setup agent`, `shll skill` entries, `shll list` rows, and legacy Homebrew formulas (`TestRosterOrder`, `TestShllSelf_NotInRoster`, `TestRosterSkillHints`). `shllai/hexomux` is an underlying multiplexer engine with two binaries (`hexomux` + `hexomuxd`), no Homebrew formula, and no `skill` subcommand — mirroring managed `shllai/tmux` reuses the exact direct-release engine without polluting user-facing skill/list surfaces.
**Rejected**: Adding `hexomux` to `Roster` (would require fake `SkillHint`/`Formula` fields, leak an internal engine into `shll list` and `shll setup agent`, and break `TestRosterOrder`/`TestShllSelf_NotInRoster`).
*Introduced by*: 261228-3bbb-wire-hexomux-managed-roster

#### Dual-binary completeness check for managed `hexomux`
**Decision**: Require both `hexomux` and `hexomuxd` under `<home>/libexec/hexomux/<ver>/` AND both `<home>/bin/hexomux` and `<home>/bin/hexomuxd` symlinks (plus passing `hexomux --version`) before considering managed `hexomux` healthy/complete.
**Why**: HexoKit needs both the `hexomux` client binary and the `hexomuxd` per-workspace daemon binary on `shll/bin/`. Checking only `hexomux` would miss a partial install or broken `hexomuxd` symlink; checking both lets `shll install`/`shll update` self-heal and `shll doctor` flag the exact fault.
**Rejected**: Checking only `InstalledVersion(home, "hexomux", "hexomux")` (misses a missing `hexomuxd` binary or symlink).
*Introduced by*: 261228-3bbb-wire-hexomux-managed-roster

## Tasks

### Phase 1: Setup & Release Spec

- [x] T001 Create `src/internal/releases/hexomux.go` with `HexomuxSpec()`, constants, and dual-binary completeness helper (`HexomuxInstalled`), plus `src/internal/releases/hexomux_test.go` covering 4-platform spec/resolution, fail-closed SHA-256 verification, dual-binary extraction (including missing `hexomuxd` failure), and atomic dual-symlink swap <!-- R1, R2, R3 -->

### Phase 2: Core Implementation

- [x] T002 Add `hexomuxStatus` and `probeHexomuxStatus(ctx, home)` in `src/cmd/shll/direct.go` (managed-first with dual-binary + `hexomux --version` check via `internal/proc`, system `PATH` fallback) and unit tests in `src/cmd/shll/direct_test.go` <!-- R3, R4 --> <!-- rework: reuse probeVersionByName(ctx, binPath) in probeHexomuxVersion instead of duplicating versionTimeout + proc.Run -->
- [x] T003 Wire managed `shllai/hexomux` into `src/cmd/shll/install.go` (unconditional install when `!hexomuxSt.Managed`, `--dry-run` preview, `Long` help) and update/add tests in `src/cmd/shll/install_test.go` <!-- R5 --> <!-- rework: restore "hexokit" in TestInstall_DirectBrewFreeFreshInstall symlink loop -->
- [x] T004 Wire managed `shllai/hexomux` into `src/cmd/shll/update.go` (bare `shll update` parallel resolution/swap, SemVer comparison, live-safe no-kill/no-`PostUpdate`/no-`--allow-major`, `What changed:` digest, `isAgentRelevantTool` exclusion, `Long` help) and add unit + real-process live-safe upgrade integration tests in `src/cmd/shll/update_test.go` <!-- R6 --> <!-- rework: remove unused isHexomux field from updateDirectTarget -->
- [x] T005 [P] Add `hexomux` row to `shll version` in `src/cmd/shll/version.go` (`hexomux --version` bounded by `versionTimeout`, `normalizeVersion`, `not installed` fallback) and update/add tests in `src/cmd/shll/version_test.go` <!-- R7 -->
- [x] T006 [P] Add `evaluateHexomux(ctx, home)` to `shll doctor` in `src/cmd/shll/doctor.go` (text + `--json`, `anyFail`, `Long` help) and update/add tests in `src/cmd/shll/doctor_test.go` <!-- R8 -->

### Phase 3: Integration & Sibling Managed Surfaces

- [x] T007 [P] Wire managed `hexomux` removal (`libexec/hexomux/` + `bin/hexomux` + `bin/hexomuxd`) into `src/cmd/shll/uninstall.go` (`collectDirectUninstallTargets`, `Long` help) and add tests in `src/cmd/shll/uninstall_test.go` <!-- R9 --> <!-- rework: drop redundant HexomuxInstalled branch in collectDirectUninstallTargets -->
- [x] T008 [P] Wire managed `hexomux` target into `src/cmd/shll/check_updates.go` (`checkUpdateTargets`, `resolveHexomuxTarget`, `rowUpdateAvailable`, `rowNotable`) and update/add tests in `src/cmd/shll/check_updates_test.go` <!-- R9 --> <!-- rework: extract shared helper for resolveTmuxTarget and resolveHexomuxTarget manifest/GitHub-fallback resolution switch -->
- [x] T009 [P] Add `"hexomux": { "notify": "minor" }` to `versions-policy.json` and update `site/build.test.mjs`; update `docs/site/standards/install-composition.md` to document managed `shllai/hexomux` and run `./scripts/sync-standards.sh` to sync `src/cmd/shll/standards/install-composition.md` <!-- R9 -->

### Phase 4: Verification

- [x] T010 Run full test suites (`./scripts/test.sh` and `node --test site/build.test.mjs`), verify `TestCmdShllNoNetHTTP`, `TestRosterOrder`, `TestStandardsEmbedMatchesCanonical`, and all existing/new tests pass cleanly <!-- R1, R2, R3, R4, R5, R6, R7, R8, R9 --> <!-- rework: re-verify full test suite after rework fixes -->

## Execution Order

- T001 blocks T002–T008 (introduces `releases.HexomuxSpec`, constants, and `HexomuxInstalled`).
- T002 blocks T003, T004, T006 (introduces `probeHexomuxStatus`).
- T005, T006, T007, T008, T009 are independent once T001–T002 are complete.
- T010 runs last to verify the entire Go + Node test suites.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `src/internal/releases/hexomux.go` defines `HexomuxSpec()` and named constants targeting `shllai/hexomux` with `hexomux-{version}-{os}-{arch}.tar.gz` and dual binaries/symlinks (`hexomux`, `hexomuxd`) across `darwin/{amd64,arm64}` and `linux/{amd64,arm64}`
- [x] A-002 R2: `VerifyAndInstall` with `HexomuxSpec()` verifies SHA-256 against `checksums.txt`, extracts both binaries into `<home>/libexec/hexomux/<ver>/`, flips `libexec/hexomux/current`, and atomically symlinks both `bin/hexomux` and `bin/hexomuxd`
- [x] A-003 R3: `HexomuxInstalled` returns `true` only when `libexec/hexomux/current` resolves to a valid `<ver>` containing both `hexomux` and `hexomuxd` files and both `bin/hexomux` and `bin/hexomuxd` exist
- [x] A-004 R4: `probeHexomuxStatus` probes managed `hexomux` first (`shll-managed`) and falls back to non-managed `PATH` (`system`), invoking `<bin> --version` strictly through `internal/proc` under `versionTimeout`
- [x] A-005 R5: `shll install` installs managed `shllai/hexomux` unconditionally when `!hexomuxSt.Managed` (including over system `hexomux` or missing `hexomuxd`), previews it under `--dry-run`, and is idempotent on re-run
- [x] A-006 R6: Bare `shll update` installs/upgrades managed `shllai/hexomux` when missing or newer, skips when current, records changes in `What changed:`, excludes `hexomux` from `isAgentRelevantTool`, keeps `validTargets()` unchanged, and never kills/signals running `hexomuxd` processes
- [x] A-007 R7: `shll version` prints a `hexomux` row via `hexomux --version` (bounded by 2s `versionTimeout`), normalized (`vX.Y.Z`) or `not installed` on failure/timeout
- [x] A-008 R8: `shll doctor` appends `evaluateHexomux` after `evaluateTmux` in text and `--json` (`len(Roster)+3` items), reporting `OK` with `source` when healthy and `FAIL` (exit 1) when missing, unreportable, or missing `hexomuxd`
- [x] A-009 R9: `shll uninstall` removes `libexec/hexomux/` and both `bin/hexomux` and `bin/hexomuxd`; `shll check-updates` surfaces `hexomux` on both `--source released` and `--source github`; `versions-policy.json` includes `hexomux`; `docs/site/standards/install-composition.md` and `src/cmd/shll/standards/install-composition.md` are updated and byte-identical

### Scenario Coverage

- [x] A-010 R2: Unit test verifies fail-closed checksum mismatch, missing `checksums.txt`, and missing `hexomuxd` in archive leave prior managed `hexomux` install untouched
- [x] A-011 R6: Integration test spawns a live child process from `<home>/bin/hexomuxd` (`0.1.0`), runs `shll update` to swap to `0.1.3`, and confirms the running process remains alive while `bin/hexomux` and `bin/hexomuxd` point to `0.1.3`
- [x] A-012 R7: Unit tests verify `shll version` normalizes `hexomux version v0.1.3` to `v0.1.3` and prints `not installed` when `hexomux` is absent or exceeds `versionTimeout`
- [x] A-013 R8: Unit tests verify `shll doctor` (text and `--json`) for managed OK, system OK, missing FAIL, unreportable FAIL, and missing `hexomuxd` FAIL

### Edge Cases & Error Handling

- [x] A-014 R3: Partial managed install (e.g., `bin/hexomux` present but `hexomuxd` binary or symlink removed) is detected as incomplete by `probeHexomuxStatus`, repaired by `shll install`/`shll update`, and flagged `FAIL` by `shll doctor`
- [x] A-015 R9: `shll check-updates --source released` falls back cleanly to `versions.LatestGitHubTag` when an older deployed `versions.json` lacks a `"hexomux"` entry, and degrades per-tool without failing the exit code if that fallback fails

### Code Quality

- [x] A-016 Pattern consistency: New code mirrors managed `shllai/tmux` conventions (`internal/releases/tmux.go`, `direct.go`, `doctor.go`, `check_updates.go`) and surrounding Go style
- [x] A-017 No unnecessary duplication: Existing `internal/releases` download/verification/extraction/atomic-swap and `version.go` `probeVersionByName`/`normalizeVersion` helpers are reused
- [x] A-018 Named constants: All repo slugs, binary names, tarball patterns, source labels, and suggestion format strings live in named constants (no magic strings or numbers)
- [x] A-019 Focused functions: New functions stay small and readable without god functions (>50 lines without clear reason)
- [x] A-020 Subprocess & HTTP isolation: All subprocess calls in `src/cmd/shll/` route through `internal/proc` (no raw `os/exec`) and zero `net/http` imports appear in non-test `src/cmd/shll/*.go` (`TestCmdShllNoNetHTTP` passes)
- [x] A-021 Full test suites green: `./scripts/test.sh` and `node --test site/build.test.mjs` pass with zero failures

### Security

- [x] A-022 R2: Checksum verification fails closed (constant-time SHA-256 comparison before extraction/swap), archive extraction blocks path traversal and escaping symlinks, and no shell strings are used in subprocess invocations (Constitution I)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Reuse `releases.TmuxSourceManaged` / `TmuxSourceSystem` values (`"shll-managed"`, `"system"`) for `HexomuxSourceManaged` / `HexomuxSourceSystem` | Keeps `shll doctor` text and `--json` `source` vocabulary uniform across managed engines with zero schema drift. | S:85 R:95 A:95 D:95 |
| 2 | Confident | In `shll doctor`, when `hexomux` is unreportable (`hexomux --version` fails/times out), use named constant `suggestHexomuxUnreportable` (`"installed but 'hexomux --version' failed — try 'shll update' (or 'shll install')"`) | Since `validTargets()` does not include `hexomux`, pointing to `'shll update' (or 'shll install')` ensures the suggestion is directly runnable instead of failing with an unknown-target error. | S:70 R:90 A:85 D:75 |

2 assumptions (1 certain, 1 confident, 0 tentative).
