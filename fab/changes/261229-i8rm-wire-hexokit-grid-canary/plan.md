# Plan: Wire hexokit-grid (xk-grid) Canary into shll-cli

**Change**: 261229-i8rm-wire-hexokit-grid-canary
**Intake**: `intake.md`

## Requirements

### internal/releases: Prerelease Resolution & hexokit-grid Packaging

#### R1: `v*-grid.*` Prerelease Tag Matching, Ordering, and Packaging Spec
`src/internal/releases/hexokit_grid.go` SHALL define the packaging spec and completeness check for `hexokit-grid` (`xk-grid`):
- Export named constants `HexokitGridBinaryName = "hexokit-grid"`, `HexokitGridAliasName = "xk-grid"`, `HexokitGridRepo = "hexokit"`, `HexokitGridPrereleaseMarker = "-grid."`, `HexokitGridTarballPattern = "hexokit-grid-{version}-{os}-{arch}.tar.gz"`, `HexokitGridSourceSystem = TmuxSourceSystem`, and `HexokitGridSourceManaged = TmuxSourceManaged`.
- `HexokitGridSpec() ToolSpec` SHALL return `Name: HexokitGridBinaryName`, `Repo: HexokitGridRepo`, `PrereleaseMarker: HexokitGridPrereleaseMarker`, `TarballPattern: HexokitGridTarballPattern`, `Binaries: []string{HexokitGridBinaryName}`, and `Symlinks` for both `hexokit-grid -> hexokit-grid` and `xk-grid -> hexokit-grid` (never touching `hexokit`, `xk`, `rk`, or `run-kit`).
- `HexokitGridInstalled(home string) (string, bool)` SHALL verify that `<home>/libexec/hexokit-grid/current` resolves to a valid `<ver>`, `<home>/libexec/hexokit-grid/<ver>/hexokit-grid` exists as a regular file, and both `<home>/bin/hexokit-grid` and `<home>/bin/xk-grid` exist and resolve to regular files.
- `MatchesPrereleaseTag(tag, marker string) bool` SHALL match only tags beginning with `v` containing non-empty core and suffix around `marker` with no whitespace or `/`.
- `ComparePrereleaseTags(a, b, marker string) int` SHALL compare `major.minor.patch` numerically (with lexicographic fallback for non-standard cores) and then compare the suffix after `marker` numerically when both are all-digits (so `v4.1.0-grid.10 > v4.1.0-grid.2`), falling back deterministically to lexicographic comparison.

- **GIVEN** prerelease tags `v4.1.0-grid.2`, `v4.1.0-grid.10`, `v4.2.0-grid.1`, and non-grid tags `v4.1.0`, `4.1.0-grid.1`, `v4.1.0-grid.`, `v4.1.0-grid.1/bad`
- **WHEN** `MatchesPrereleaseTag(tag, "-grid.")` and `ComparePrereleaseTags(a, b, "-grid.")` are called
- **THEN** only the valid `v*-grid.*` tags match, and ordering yields `v4.1.0-grid.2 < v4.1.0-grid.10 < v4.2.0-grid.1`
- **AND** `HexokitGridInstalled(home)` returns `(ver, true)` only when `current`, `libexec/hexokit-grid/<ver>/hexokit-grid`, `bin/hexokit-grid`, and `bin/xk-grid` are all intact.

#### R2: GitHub Prerelease API Resolution and Fail-Closed SHA-256 Swap
`src/internal/releases/releases.go` SHALL extend `ToolSpec` with `PrereleaseMarker string` and add `LatestPrereleaseTag(ctx, repo, marker)`:
- `LatestPrereleaseTag` SHALL query `GET <apiBaseURL>/repos/shllai/<repo>/releases?per_page=100` (advancing up to `maxPrereleasePages = 5` pages only while full pages yield no match), send `Accept: application/vnd.github+json` and `User-Agent: shll`, attach `Authorization: Bearer <token>` when `GITHUB_TOKEN` or `GH_TOKEN` is set in env (never logging tokens), retry transient transport/429/5xx failures with bounded exponential backoff, filter `!r.Draft && r.Prerelease && MatchesPrereleaseTag(r.TagName, marker)`, select the highest tag via `ComparePrereleaseTags`, and fail closed with an error wrapping `ErrReleaseUnavailable` when no matching prerelease exists or on any HTTP/JSON/transport error.
- `ResolveRelease(ctx, spec)` SHALL call `LatestPrereleaseTag` when `spec.Tag == ""` and `spec.PrereleaseMarker != ""`, leaving all stable tools (`spec.PrereleaseMarker == ""`) on zero-quota `/releases/latest` redirects.
- `SetTransportForTest(dlBase, client, sleep)` SHALL redirect both `downloadBaseURL` and `apiBaseURL` when `dlBase != ""` and restore both in the returned closure.
- `VerifyAndInstall` SHALL verify `hexokit-grid-<ver>-<os>-<arch>.tar.gz` fail-closed against `checksums.txt`, extract `hexokit-grid` (and relative `xk-grid` symlink) into `<home>/libexec/hexokit-grid/<ver>/`, atomically flip `libexec/hexokit-grid/current`, and atomically symlink `bin/hexokit-grid` and `bin/xk-grid`.
- All `net/http` usage MUST remain strictly inside `src/internal/releases/` (`TestCmdShllNoNetHTTP`).

- **GIVEN** a mock GitHub server serving stable `v4.0.26`, draft `v4.1.0-grid.99`, and prereleases `v4.1.0-grid.2` and `v4.1.0-grid.10` with valid `checksums.txt` and tarball
- **WHEN** `ResolveRelease` and `VerifyAndInstall` run for `HexokitGridSpec()`
- **THEN** `v4.1.0-grid.10` is selected, verified against `checksums.txt`, extracted to `libexec/hexokit-grid/4.1.0-grid.10/`, and atomically symlinked at `bin/hexokit-grid` and `bin/xk-grid`
- **AND** a checksum mismatch or missing prerelease fails closed without modifying `libexec/` or `bin/`.

### cli: Canary Tool Entry, Probes & Post-Swap Isolation

#### R3: Opt-In `CanaryRoster` Entry and Target/Alias Resolution
`src/cmd/shll/tools.go` SHALL define `hexokitGridTool` (`Name: "hexokit-grid"`, `Repo: "hexokit"`, `Aliases: []string{"xk-grid"}`, `PrereleaseMarker: "-grid."`, `Tarball: releases.HexokitGridTarballPattern`, `Binaries: []string{"hexokit-grid"}`, `Symlinks: []string{"hexokit-grid", "xk-grid"}`, `Update: []string{"hexokit-grid", "update"}`, `PostUpdate: []string{"hexokit-grid", "update", "--post-swap"}`, empty `Formula`) inside `CanaryRoster = []Tool{hexokitGridTool}`, leaving `Roster` unchanged:
- `Tool.releaseSpec()` SHALL propagate `PrereleaseMarker`.
- `canaryTool(name)` SHALL match `hexokit-grid` or its non-legacy alias `xk-grid`.
- `resolveToolAlias(name)` SHALL resolve `xk-grid` → `hexokit-grid` with `isLegacy = false` (no rename notice).
- `resolveTargets(args)` SHALL accept `hexokit-grid` and `xk-grid` (returning selected `Roster` tools first, then selected `CanaryRoster` tools) and `validTargets()` SHALL include canonical `hexokit-grid` (never advertising alias `xk-grid`).
- `src/cmd/shll/skill.go` SHALL also resolve `CanaryRoster` tools when `shll skill hexokit-grid` or `shll skill xk-grid` is invoked.

- **GIVEN** default `Roster` and `CanaryRoster`
- **WHEN** `resolveTargets([]string{"xk-grid"})` and `resolveTargets([]string{"bogus"})` run
- **THEN** `xk-grid` resolves silently to `[hexokit-grid]` with empty `aliased`, `bogus` error lists `hexokit-grid` (and never `xk` or `xk-grid`), and `Roster` invariants (`TestRosterOrder`, `TestRosterBrewManagedShape`, `TestAgentSetup_DescriptionWithinAgentSkillsCap`) remain intact.

#### R4: Managed-First Canary Probe and Isolated Post-Swap Hook
`src/cmd/shll/direct.go` SHALL add `hexokitGridStatus` and `probeHexokitGridStatus(ctx, home)` (mirroring `probeHexomuxStatus`) and update `runPostUpdateHook`:
- `probeHexokitGridStatus` SHALL inspect managed `<home>/libexec/hexokit-grid/current` + `<home>/bin/hexokit-grid` first (checking `releases.HexokitGridInstalled(home)` for `AliasPresent` and running `<managedBin> --version` locally under `versionTimeout = 2s` via `internal/proc`), falling back to non-managed PATH `hexokit-grid` or `xk-grid` (`!isUnderDir(sysPath, home)`) with `Source: releases.HexokitGridSourceSystem`.
- `runPostUpdateHook` SHALL probe `<home>/bin/hexokit-grid update --help` for `--post-swap` when `t.Name == hexokitGridToolName` (symmetrically to `hexokitToolName`), invoking `<home>/bin/hexokit-grid update --post-swap` when advertised or `<home>/bin/hexokit-grid daemon restart --if-running` otherwise — never invoking stable `hexokit`.

- **GIVEN** both stable `hexokit` and canary `hexokit-grid` installed under `SHLL_HOME`
- **WHEN** `probeHexokitGridStatus` and `runPostUpdateHook` run for `hexokit-grid`
- **THEN** `probeHexokitGridStatus` reports `Source: "shll-managed"`, `AliasPresent`, and normalized version without probing stable `hexokit`
- **AND** `runPostUpdateHook` invokes only `<home>/bin/hexokit-grid update --post-swap` (or fallback `hexokit-grid daemon restart --if-running`).

### cli: Opt-In Install, Update, Version, Doctor & Uninstall

#### R5: Opt-In `shll install hexokit-grid` (Ensuring Managed `hexomux`)
`src/cmd/shll/install.go` SHALL support `shll install hexokit-grid` (and alias `xk-grid`) without affecting default bare `shll install`:
- Bare `shll install` (no args) SHALL install only the default stable suite (`Roster` + managed `tmux` + managed `hexomux`) and MUST NOT install `hexokit-grid`.
- `shll install hexokit-grid` (or `shll install xk-grid`, deduplicated when both passed) SHALL install managed `hexomux` if `!probeHexomuxStatus(ctx, home).Managed` and install `hexokit-grid` if `!probeHexokitGridStatus(ctx, home).Managed`, honoring `--dry-run`, `--no-shell-setup`, `--no-agent-setup`, and `--no-trust`, and returning idempotently (`hexokit-grid already installed.`) when both are already completely managed.
- Non-canary positional arguments (e.g. `hop`, `shll`, `rk-desktop`, `unknown`, or mixed `hexokit-grid hop`) SHALL continue to fail with `installToolNamesRejected` and exit 1 before any probe.

- **GIVEN** a host without `hexomux` or `hexokit-grid`
- **WHEN** `shll install hexokit-grid --no-shell-setup --no-agent-setup` runs
- **THEN** managed `hexomux` (`bin/hexomux`, `bin/hexomuxd`) and `hexokit-grid` (`bin/hexokit-grid`, `bin/xk-grid`) are installed and verified, while stable `hexokit` is not touched
- **AND** bare `shll install` on a fresh host does NOT download or install `hexokit-grid`.

#### R6: Isolated Side-by-Side `shll update` and `shll update hexokit-grid`
`src/cmd/shll/update.go` SHALL update `hexokit-grid` alongside stable `hexokit` while maintaining strict isolation:
- Bare `shll update` SHALL include `hexokit-grid` as a direct prerelease candidate ONLY when `probeHexokitGridStatus(ctx, home).Installed` is true; when absent, bare `shll update` makes zero GitHub Releases API calls for `hexokit-grid`.
- Targeted `shll update hexokit-grid` (or `xk-grid`) SHALL ensure managed `hexomux` is present if missing/incomplete, resolve the latest `v*-grid.*` prerelease, compare versions with `releases.ComparePrereleaseTags(resolved.Version, beforeVer, releases.HexokitGridPrereleaseMarker) > 0` (or `!hasDirect`), perform an atomic swap into `libexec/hexokit-grid/<ver>/`, and invoke `PostUpdate` (`hexokit-grid update --post-swap`).
- `hexokit-grid` MUST NOT trigger `hexokitMajorCrossing`, `--allow-major`, `tmux` server cycling, legacy Homebrew cleanup, or `isAgentRelevantTool` / `refreshPlacedAgentSkills`.
- In `printUpdateDigest`, `hexokit-grid` version transitions MUST NOT fetch stable `hexokit` release notes via `changelog.FetchAll` (rendering the version bump / compare link cleanly instead so stable notes never bleed into canary updates).

- **GIVEN** stable `hexokit v4.0.26` and canary `hexokit-grid v4.1.0-grid.2` installed side-by-side under `SHLL_HOME`, with `v4.1.0-grid.10` published as prerelease
- **WHEN** `shll update hexokit-grid` (or bare `shll update`) runs
- **THEN** `hexokit-grid` atomically swaps to `4.1.0-grid.10`, runs `hexokit-grid update --post-swap`, and leaves `bin/hexokit`, `bin/xk`, `bin/rk`, `libexec/hexokit/`, and stable `rk-daemon` completely untouched
- **AND** on a machine without `hexokit-grid`, bare `shll update` neither queries `/repos/shllai/hexokit/releases` nor installs `hexokit-grid`.

#### R7: Conditional `shll version` and `shll doctor` Reporting
`src/cmd/shll/version.go` and `src/cmd/shll/doctor.go` SHALL include `hexokit-grid` only when installed:
- `runVersion` SHALL append `hexokit-grid\t<version>` (probed locally under `versionTimeout = 2s` via `internal/proc`, normalized via `normalizeVersion`) when `hexokit-grid` is installed under `SHLL_HOME` or runnable on PATH (`hexokit-grid` / `xk-grid`), and SHALL omit the row when absent.
- `runDoctor` SHALL append `evaluateHexokitGrid(ctx, home)` only when `probeHexokitGridStatus(ctx, home).Installed` is true:
  - `!st.VersionOK` → `FAIL` (`installed but 'hexokit-grid --version' failed — try 'shll update hexokit-grid' (or 'shll install hexokit-grid')`)
  - `st.ManagedVersion != "" && !st.AliasPresent` → `FAIL` (`xk-grid alias symlink missing — run 'shll install hexokit-grid'`)
  - Otherwise → `OK` with `Version: st.Version`, `Source: st.Source` (`"shll-managed"` or `"system"`), `OnPath: true`, `VersionOK: true`, `ShellInit: false` (never checking brew trust or shell-init wiring).
- When `hexokit-grid` is absent, both `shll version` and `shll doctor` (text and `--json`) SHALL emit the exact existing rows and exit codes.

- **GIVEN** a healthy stable-only host vs a host with `hexokit-grid` installed
- **WHEN** `shll version` and `shll doctor` (text and `--json`) run
- **THEN** the stable-only host emits no `hexokit-grid` row and `shll doctor` exits 0
- **AND** the canary host emits the `hexokit-grid` row in `shll version` and `shll doctor` (`OK` when healthy, `FAIL` + exit 1 when `--version` fails or `bin/xk-grid` symlink is missing).

#### R8: Targeted `shll uninstall hexokit-grid` and Whole-Suite Cleanup
`src/cmd/shll/uninstall.go` SHALL support isolated canary removal and whole-suite cleanup:
- `shll uninstall hexokit-grid` (or alias `xk-grid`) SHALL remove ONLY `libexec/hexokit-grid/`, `bin/hexokit-grid`, and `bin/xk-grid`, leaving stable `hexokit`, `hexomux`, `tmux`, other roster tools, Homebrew formulas, and `shll` untouched.
- `shll uninstall hexokit-grid` SHALL honor `--dry-run`, `--yes` / `-y`, and the interactive/non-TTY confirmation gate, print `Nothing to uninstall.` when absent, and print canary-specific pre-removal guidance (`hexokit-grid daemon stop` and `HexoKit Grid.app` / `xk-grid desktop uninstall`) without `shllFarewellMsg`, `shellUnwireHint`, or `agentUnwireHint`.
- Non-canary positional arguments SHALL continue to fail with `uninstallToolNamesRejected` before invoking `brew`.
- Bare `shll uninstall` SHALL also collect and remove `hexokit-grid` when present under `SHLL_HOME`.

- **GIVEN** stable `hexokit`, `hexomux`, `shll`, and `hexokit-grid` installed under `SHLL_HOME`
- **WHEN** `shll uninstall hexokit-grid --yes` runs
- **THEN** `libexec/hexokit-grid/`, `bin/hexokit-grid`, and `bin/xk-grid` are removed, while `libexec/hexokit/`, `bin/hexokit`, `bin/xk`, `bin/hexomux`, `bin/hexomuxd`, and `bin/shll` remain intact
- **AND** bare `shll uninstall --yes` removes `hexokit-grid` along with the rest of the suite.

#### R9: Install-Composition Standard Alignment
`docs/site/standards/install-composition.md` SHALL document opt-in side-by-side `hexokit-grid` (`xk-grid`) canary management, and `scripts/sync-standards.sh` SHALL sync `src/cmd/shll/standards/install-composition.md` so `TestStandardsEmbedMatchesCanonical` passes.

- **GIVEN** updated `docs/site/standards/install-composition.md`
- **WHEN** `./scripts/sync-standards.sh` and `./scripts/test.sh` run
- **THEN** `TestStandardsEmbedMatchesCanonical` and `node --test site/build.test.mjs` pass.

### Non-Goals

- Forcing `hexokit-grid` onto default `shll install`, `shll list`, `shll shell-init`, `shll check-updates`, or `versions-policy.json` (opt-in canary stays side-by-side and out of stable-only manifests).
- Managing `HexoKit Grid.app` installation directly inside `shll` (desktop updates ride `hexokit-grid update --post-swap` and standalone `xk-grid desktop install/update/uninstall` per Constitution III/IV).
- Adding any new top-level subcommands (Constitution VII).

### Design Decisions

#### Separate `CanaryRoster` alongside `Roster`
**Decision**: Define `hexokitGridTool` in a dedicated `CanaryRoster` slice in `src/cmd/shll/tools.go` instead of adding it to `Roster`.
**Why**: Keeps `Roster` as the default stable suite (preserving `TestRosterOrder`, `TestRosterBrewManagedShape`, the 1024-byte `agentSkillDescriptionMaxLen` cap, and stable-only sweeps) while giving `hexokit-grid` first-class alias/target resolution and lifecycle wiring across `install`, `update`, `version`, `doctor`, and `uninstall`.
**Rejected**: Appending `hexokit-grid` to `Roster` with per-command `if t.OptIn` skips (risks regressions in every roster loop and violates existing roster contract tests).
*Introduced by*: 261229-i8rm-wire-hexokit-grid-canary

#### Prerelease resolution via GitHub Releases API in `internal/releases`
**Decision**: Add `ToolSpec.PrereleaseMarker` and `LatestPrereleaseTag` inside `src/internal/releases/`, redirecting `apiBaseURL` alongside `downloadBaseURL` in `SetTransportForTest`.
**Why**: GitHub `/releases/latest` excludes `--prerelease --latest=false` tags published by `shllai/hexokit` (`SHL-122`). Keeping prerelease HTTP inside `internal/releases` preserves `TestCmdShllNoNetHTTP`, keeps all stable tools on zero-quota redirects, and lets offline `httptest.Server` tests serve API + tarball downloads from one server.
**Rejected**: Querying GitHub API from `src/cmd/shll/` (violates `TestCmdShllNoNetHTTP`) or scraping HTML release pages (fragile and unnecessary).
*Introduced by*: 261229-i8rm-wire-hexokit-grid-canary

#### Atomic `shll` swap + `hexokit-grid update --post-swap` for canary upgrades
**Decision**: Upgrade `hexokit-grid` via `internal/releases` atomic swap (`libexec/hexokit-grid/<ver>/` + `current` + `bin/hexokit-grid` + `bin/xk-grid`) followed by `hexokit-grid update --post-swap` rather than delegating CLI binary replacement to `xk-grid update`.
**Why**: `xk-grid update` overwrites the resolved executable file in place (`libexec/hexokit-grid/<old-ver>/hexokit-grid`), which would desync `libexec/hexokit-grid/current` from the running version; `hexokit-grid update --post-swap` (verified in `SHL-122`) handles launcher re-point, autostart refresh, `rk-grid-daemon` restart, and optional `HexoKit Grid.app` / code-server updates cleanly without mutating `libexec/`.
**Rejected**: Delegating the entire CLI swap to `xk-grid update` (corrupts `SHLL_HOME/libexec/hexokit-grid/<ver>/` version-directory invariants).
*Introduced by*: 261229-i8rm-wire-hexokit-grid-canary

## Tasks

### Phase 1: Prerelease Resolution & Canary Spec (`internal/releases`)

- [x] T001 Create `src/internal/releases/hexokit_grid.go` with `HexokitGrid*` constants, `HexokitGridSpec()`, `HexokitGridInstalled(home)`, `MatchesPrereleaseTag`, and `ComparePrereleaseTags` <!-- R1 -->
- [x] T002 Extend `src/internal/releases/releases.go` with `ToolSpec.PrereleaseMarker`, `apiBaseURL` (+ `SetTransportForTest` swap/restore), `LatestPrereleaseTag(ctx, repo, marker)` (bounded retries, optional `GITHUB_TOKEN`/`GH_TOKEN`, bounded pagination, fail-closed `ErrReleaseUnavailable`), and `ResolveRelease` prerelease dispatch <!-- R2 -->
- [x] T003 Add comprehensive unit and offline `httptest.Server` integration tests in `src/internal/releases/hexokit_grid_test.go` covering tag matching, numeric ordering (`grid.10 > grid.2`), API filtering (drafts/stable/pagination/token/errors), fail-closed SHA-256 verification, tarball extraction (`hexokit-grid` + `xk-grid` symlink), atomic swap, `HexokitGridInstalled`, and coexistence with stable `hexokit` <!-- R1, R2 -->

### Phase 2: Canary Roster Entry, Probes & Hooks (`cmd/shll`)

- [x] T004 Update `src/cmd/shll/tools.go` (and `src/cmd/shll/skill.go` lookup) to add `Tool.PrereleaseMarker`, `hexokitGridTool`, `CanaryRoster`, `canaryTool`, and canary support in `resolveToolAlias`, `resolveTargets`, and `validTargets`, plus unit tests in `src/cmd/shll/tools_test.go` <!-- R3 --> <!-- rework: guard src/cmd/shll/changelog.go parseChangelogSpecs against CanaryRoster targets so shll changelog hexokit-grid / xk-grid does not silently run a whole-roster sweep -->
- [x] T005 Update `src/cmd/shll/direct.go` to add `hexokitGridStatus`, `probeHexokitGridStatus(ctx, home)`, and symmetric `hexokit-grid` `--post-swap` handling in `runPostUpdateHook`, plus unit tests in `src/cmd/shll/direct_test.go` <!-- R4 -->

### Phase 3: CLI Lifecycle Commands (`install`, `update`, `version`, `doctor`, `uninstall`)

- [x] T006 Update `src/cmd/shll/install.go` to support opt-in `shll install hexokit-grid` / `xk-grid` (ensuring managed `hexomux`, `--dry-run`, idempotency, preserving bare `shll install` and non-canary arg rejection) and add tests in `src/cmd/shll/install_test.go` <!-- R5 --> <!-- rework: extract shared releases.InstallAll progress/result helper used by both runInstall and runCanaryInstall; use "shllai/" + t.Repo in dry-run preview -->
- [x] T007 Update `src/cmd/shll/update.go` to include `hexokit-grid` in bare `shll update` only when installed, support `shll update hexokit-grid` / `xk-grid` with `ComparePrereleaseTags`, ensure managed `hexomux` if missing, run isolated `PostUpdate`, avoid `--allow-major`/`tmux`/brew/agent-skill/stable-changelog cross-talk, and add coexistence & update tests in `src/cmd/shll/update_test.go` <!-- R6 --> <!-- rework: extract hexokitGridUpdateCandidate helper to eliminate duplicate updateDirectTarget construction -->
- [x] T008 [P] Update `src/cmd/shll/version.go` and `src/cmd/shll/doctor.go` to conditionally include `hexokit-grid` when installed (omitted when absent; `doctor` checks `--version` + managed `xk-grid` symlink + `shll-managed`/`system` source in text and `--json`) and add tests in `src/cmd/shll/version_test.go` and `src/cmd/shll/doctor_test.go` <!-- R7 -->
- [x] T009 [P] Update `src/cmd/shll/uninstall.go` to support targeted `shll uninstall hexokit-grid` / `xk-grid` (isolated removal, canary hints, `--dry-run`/`--yes`/non-TTY gate, preserving non-canary arg rejection) and bare `shll uninstall` cleanup of `hexokit-grid`, and add tests in `src/cmd/shll/uninstall_test.go` <!-- R8 -->

### Phase 4: Standards & Full Verification

- [x] T010 Update `docs/site/standards/install-composition.md`, run `./scripts/sync-standards.sh` to sync `src/cmd/shll/standards/install-composition.md`, and verify `./scripts/test.sh` and `node --test site/build.test.mjs` pass cleanly <!-- R9 -->

## Execution Order

- T001 → T002 → T003 form the `internal/releases` foundation and unblock Phase 2.
- T004 and T005 unblock Phase 3 (`T006`, `T007`, `T008`, `T009`).
- T008 and T009 are independent once T004–T005 land.
- T010 runs last to sync standards and verify the full test suite.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `src/internal/releases/hexokit_grid.go` exports `HexokitGridSpec()`, `HexokitGridInstalled(home)`, `MatchesPrereleaseTag`, `ComparePrereleaseTags`, and named constants; `v4.1.0-grid.10 > v4.1.0-grid.2` holds numerically
- [x] A-002 R2: `LatestPrereleaseTag` resolves the highest non-draft `v*-grid.*` GitHub Prerelease on `shllai/hexokit`, `ResolveRelease` dispatches prerelease specs without altering `/releases/latest` redirect resolution for stable tools, and `VerifyAndInstall` SHA-256-verifies and atomically swaps `libexec/hexokit-grid/<ver>/`, `current`, `bin/hexokit-grid`, and `bin/xk-grid`
- [x] A-003 R3: `hexokitGridTool` lives in `CanaryRoster` (leaving `Roster` unchanged), `xk-grid` resolves silently as a non-legacy alias to `hexokit-grid`, and `validTargets()` lists canonical `hexokit-grid` without advertising aliases
- [x] A-004 R4: `probeHexokitGridStatus(ctx, home)` probes managed layout first (including `xk-grid` alias completeness and bounded local `--version`) before system PATH, and `runPostUpdateHook` runs `hexokit-grid update --post-swap` (with `daemon restart --if-running` fallback) isolated from stable `hexokit`
- [x] A-005 R5: `shll install hexokit-grid` (and `xk-grid`) ensures managed `hexomux` is present and installs `hexokit-grid` (including `--dry-run` and idempotency), while bare `shll install` never installs `hexokit-grid` and non-canary positional args still fail with `installToolNamesRejected`
- [x] A-006 R6: Bare `shll update` updates `hexokit-grid` only when installed (zero API calls when absent); `shll update hexokit-grid` upgrades across `v*-grid.*` prereleases via atomic swap + `hexokit-grid update --post-swap`, ensures `hexomux` if missing, and stays completely isolated from stable `hexokit`, `--allow-major`, `tmux` cycling, Homebrew cleanup, agent skills, and stable release-notes digests
- [x] A-007 R7: `shll version` and `shll doctor` (text and `--json`) include `hexokit-grid` when installed (reporting version, source, and failing on broken `--version` or missing managed `bin/xk-grid`) and omit it when absent so stable-only runs remain unchanged and exit 0
- [x] A-008 R8: `shll uninstall hexokit-grid` (and `xk-grid`) removes only `libexec/hexokit-grid/` and `bin/{hexokit-grid,xk-grid}` without touching stable `hexokit`, `hexomux`, or `shll`, honoring `--dry-run`/`--yes`/non-TTY confirmation, while bare `shll uninstall` also removes `hexokit-grid` when present and non-canary args remain rejected
- [x] A-009 R9: `docs/site/standards/install-composition.md` and synced `src/cmd/shll/standards/install-composition.md` document opt-in `hexokit-grid`, and `TestStandardsEmbedMatchesCanonical` + `node --test site/build.test.mjs` pass

### Behavioral Correctness

- [x] A-010 R5, R6, R8: Coexistence integration test proves stable `hexokit` (`libexec/hexokit/`, `bin/{hexokit,xk,rk,run-kit}`) and canary `hexokit-grid` (`libexec/hexokit-grid/`, `bin/{hexokit-grid,xk-grid}`) install, upgrade, probe, and uninstall side-by-side with zero symlink collision or cross-daemon invocation

### Scenario Coverage

- [x] A-011 R1, R2, R5, R6, R7, R8: `./scripts/test.sh` runs all Go unit and offline integration tests in under 5 minutes with zero failures and zero live network calls

### Edge Cases & Error Handling

- [x] A-012 R2: Checksum mismatch, missing `checksums.txt` entry, empty prerelease list, draft-only grid release, or non-200 GitHub API response fails closed with `ErrReleaseUnavailable` / `ErrChecksumMismatch` / `ErrMissingDigest` and leaves existing `libexec/hexokit-grid/` and `bin/` untouched
- [x] A-013 R7: `shll doctor` reports `FAIL` (exit 1) when managed `hexokit-grid` has a missing `bin/xk-grid` symlink or a failing/unreportable `hexokit-grid --version`
- [x] A-014 R5, R8: Non-canary positional arguments on `shll install` and `shll uninstall` (including mixed `hexokit-grid hop`) fail fast with exit 1 and zero side effects

### Code Quality

- [x] A-015 Pattern consistency: New code mirrors `hexomux.go`, `direct.go`, and existing command seams (`runInstall`, `runUpdateWithOptions`, `runVersion`, `runDoctor`, `runUninstall`) with named constants and no magic strings
- [x] A-016 No unnecessary duplication: Reuses `releases.AtomicSwap`, `releases.ExtractTarGz`, `releases.VerifyAndInstall`, `releases.RemoveManagedTool`, `probeVersionByName`, and `normalizeVersion`
- [x] A-017 Subprocess & HTTP isolation: All subprocess calls route through `internal/proc` (no direct `os/exec` in command code) and all `net/http` usage stays inside `src/internal/releases/` (`TestCmdShllNoNetHTTP` passes)
- [x] A-018 Roster & skill guards: `TestRosterOrder`, `TestRosterBrewManagedShape`, and `TestAgentSetup_DescriptionWithinAgentSkillsCap` continue to pass unchanged

### Security

- [x] A-019 R2: Fail-closed SHA-256 verification precedes extraction and swap; optional `GITHUB_TOKEN`/`GH_TOKEN` header is never logged or echoed; subprocesses use explicit argument slices with bounded contexts via `internal/proc`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/cmd/shll/direct.go:173` (`probeHexomuxVersion`) — now a 1-line forwarding wrapper to `probeNormalizedBinaryVersion` with only 3 internal callers (`direct.go:144`, `direct.go:159`, `check_updates.go:415`)
- `src/internal/releases/releases.go:732` (`getBytesWithRetry`) — now a 1-line forwarding wrapper to `getBytesWithHeadersRetry(..., nil)` with a single internal caller (`releases.go:612`)

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Keep `hexokit-grid` in `CanaryRoster` separate from `Roster` | Preserves default stable-only suite, `TestRosterOrder`, `TestRosterBrewManagedShape`, and the 1024-byte `agentSkillDescriptionMaxLen` cap | S:90 R:85 A:95 D:90 |
| 2 | Certain | Use `ToolSpec.PrereleaseMarker` + `LatestPrereleaseTag` via GitHub Releases API inside `internal/releases` | Required because GitHub `/releases/latest` excludes `--prerelease --latest=false` releases; keeps `TestCmdShllNoNetHTTP` green and stable tools on zero-quota redirects | S:90 R:80 A:95 D:90 |
| 3 | Certain | Use shll atomic swap + `hexokit-grid update --post-swap` instead of delegating CLI swap to `xk-grid update` | Keeps `libexec/hexokit-grid/<ver>/` and `current` consistent while still running grid's daemon restart, launcher re-point, autostart refresh, and optional desktop/code-server update legs | S:75 R:80 A:90 D:80 |
| 4 | Certain | Omit `hexokit-grid` from `shll version`, `shll doctor`, and bare `shll update` when not installed | Keeps stable-only `shll doctor` green (`exit 0`), existing tests unchanged, and zero GitHub API calls on stable-only `shll update` | S:90 R:90 A:95 D:90 |
| 5 | Certain | Skip `changelog.FetchAll` for `hexokit-grid` in `printUpdateDigest` (rendering version transition + compare link instead) | `hexokit-grid` shares repo `shllai/hexokit` with stable `hexokit`; skipping unfiltered `changelog.FetchAll` prevents stable `v4.x.y` notes from bleeding into canary upgrade digests | S:80 R:90 A:90 D:85 |

5 assumptions (5 certain, 0 confident, 0 tentative).
