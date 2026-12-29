# Intake: Wire hexokit-grid (xk-grid) Canary into shll-cli

**Change**: 261229-i8rm-wire-hexokit-grid-canary
**Created**: 2026-12-29

## Origin

> Linear issue SHL-123 (GR7b — Plan: The Grid Project, `a8be2eda5241`):
> Add opt-in / side-by-side `hexokit-grid` (`xk-grid`) canary management to `shllai/shll-cli` so users can install, update, probe, and uninstall `hexokit-grid` alongside stable `hexokit` with the usual `shll` update cycles.
> Target repo & branch: `shllai/shll-cli` (`main`). Starts after `SHL-105` (`hexomux` managed roster in `shll-cli`, PR #160) and `SHL-122` (`hexokit-grid` canary build & `v*-grid.*` prerelease pipeline, `shllai/hexokit` PR #1562).

Initiated as a one-shot `/fab-new` from the SHL-123 issue brief and direct upstream handoffs (`SHL-105`, `SHL-122`). Upstream contracts were verified directly against `shllai/hexokit` PR #1562 (`.github/workflows/release-grid.yml`, `app/backend/internal/buildid/buildid.go`, `app/backend/internal/buildid/prerelease.go`, and `app/backend/cmd/xk/upgrade.go`) and `shllai/shll-cli` HEAD (`4d65414`).

## Why

HexoKit's mixed-surface Grid UI ships on an isolated `channel=grid` canary identity (`hexokit-grid` / `xk-grid`, isolated `apphome`, port `6133`, daemon socket `rk-grid-daemon`, `HexoKit Grid.app`, and `v*-grid.*` GitHub Prereleases on `shllai/hexokit`) backed by the live `shllai/hexomux` runtime engine (now provisioned by `shll` via `SHL-105`).

Today, `shll` has no awareness of `hexokit-grid`:
1. Users evaluating the Grid canary cannot install it via `shll install hexokit-grid` alongside stable `hexokit` — `shll install` rejects all positional arguments and `internal/releases` only resolves `/releases/latest` redirects (which GitHub excludes `--prerelease --latest=false` tags from).
2. Once installed, `hexokit-grid` is invisible to `shll update`, `shll version`, `shll doctor`, and `shll uninstall hexokit-grid`, forcing manual downloads and ad-hoc cleanup.
3. Simply appending `hexokit-grid` to `Roster` would break default stable-only installs (`shll install` would force the canary onto every user), make `shll doctor` exit 1 on stable-only machines, violate `TestRosterOrder` / `TestRosterBrewManagedShape`, and risk overflowing the 1024-byte `agentSkillDescriptionMaxLen` cap in `agent_setup.go`.

Modeling `hexokit-grid` as an explicit **opt-in canary tool** alongside `Roster` — backed by prerelease resolution in `internal/releases` and atomic side-by-side symlinks under `${SHLL_HOME}/libexec/hexokit-grid/` — gives users first-class `shll` lifecycle management for Grid without perturbing default stable installs or colliding with stable `hexokit`.

## What Changes

### 1. Prerelease Resolution & Packaging Spec (`src/internal/releases/`)

Add `src/internal/releases/hexokit_grid.go` (mirroring `hexomux.go` and `tmux.go`) and extend `src/internal/releases/releases.go`:

- **Constants & spec (`hexokit_grid.go`)**:
  ```go
  const (
      HexokitGridBinaryName       = "hexokit-grid"
      HexokitGridAliasName        = "xk-grid"
      HexokitGridRepo             = "hexokit"
      HexokitGridPrereleaseMarker = "-grid."
      HexokitGridTarballPattern   = "hexokit-grid-{version}-{os}-{arch}.tar.gz"
      HexokitGridSourceSystem     = TmuxSourceSystem  // "system"
      HexokitGridSourceManaged    = TmuxSourceManaged // "shll-managed"
  )
  ```
  - `HexokitGridSpec() ToolSpec` returns:
    - `Name: HexokitGridBinaryName` (`"hexokit-grid"`)
    - `Repo: HexokitGridRepo` (`"hexokit"`)
    - `PrereleaseMarker: HexokitGridPrereleaseMarker` (`"-grid."`)
    - `TarballPattern: HexokitGridTarballPattern` (`"hexokit-grid-{version}-{os}-{arch}.tar.gz"`)
    - `Binaries: []string{HexokitGridBinaryName}`
    - `Symlinks`: `bin/hexokit-grid -> ../libexec/hexokit-grid/current/hexokit-grid` and `bin/xk-grid -> ../libexec/hexokit-grid/current/hexokit-grid` (never touching `hexokit`, `xk`, `rk`, or `run-kit`).
  - Note on tarball shape from `shllai/hexokit` `.github/workflows/release-grid.yml`: each archive `hexokit-grid-<ver>-<os>-<arch>.tar.gz` contains regular file `hexokit-grid` and relative symlink `xk-grid -> hexokit-grid` (already safely supported by `ExtractTarGz`'s `tar.TypeSymlink` handler), accompanied by `checksums.txt` (`sha256sum hexokit-grid-*.tar.gz > checksums.txt`).
  - `HexokitGridInstalled(home string) (string, bool)` mirrors `HexomuxInstalled(home)`: verifies `<home>/libexec/hexokit-grid/current` resolves to a valid `<ver>`, `<home>/libexec/hexokit-grid/<ver>/hexokit-grid` exists as a regular file, and both `<home>/bin/hexokit-grid` and `<home>/bin/xk-grid` exist and resolve to regular files.
  - Tag matching & ordering helpers (mirroring `shllai/hexokit` `internal/buildid/prerelease.go`):
    - `MatchesPrereleaseTag(tag, marker string) bool` — requires leading `"v"`, `strings.Cut(tag[1:], marker)` yielding non-empty core and non-empty suffix, and no whitespace or `/`.
    - `ComparePrereleaseTags(a, b, marker string) int` — parses `major.minor.patch` numerically (lexicographic fallback if non-standard) and compares the `-grid.<N>` suffix numerically when all-digits (so `v4.1.0-grid.10 > v4.1.0-grid.2`), with deterministic lexicographic fallback.
- **GitHub Prerelease resolution (`releases.go`)**:
  - Add `PrereleaseMarker string` to `ToolSpec`.
  - Add `apiBaseDefault = "https://api.github.com"`, package-level `apiBaseURL = apiBaseDefault`, `prereleasePerPage = 100`, `maxPrereleasePages = 5`.
  - Update `SetTransportForTest(dlBase, client, sleep)` so when `dlBase != ""`, `apiBaseURL` is also swapped to `strings.TrimRight(dlBase, "/")` (and restored in the returned closure), enabling a single `httptest.Server` to serve both `/repos/shllai/hexokit/releases` and `/shllai/hexokit/releases/download/<tag>/...` offline with zero breakage to existing tests.
  - Add `LatestPrereleaseTag(ctx context.Context, repo, marker string) (string, error)`:
    - Requests `GET <apiBaseURL>/repos/shllai/<repo>/releases?per_page=100` (advancing `&page=2..5` only if a full page of 100 had no matching prerelease; stops on first page with a match or short page).
    - Sends `Accept: application/vnd.github+json`, `User-Agent: shll`, and optional `Authorization: Bearer <token>` when `GITHUB_TOKEN` or `GH_TOKEN` is set in env (avoiding unauthenticated 60 req/hr rate limits when available; never logs tokens).
    - Retries transient errors / HTTP 429 / 5xx using bounded exponential backoff (`maxRetries = 3`, `baseBackoff = 500ms`), respecting `ctx` cancellation.
    - Decodes `[]struct{ TagName string; Draft bool; Prerelease bool }`, filters `!r.Draft && r.Prerelease && MatchesPrereleaseTag(r.TagName, marker)`, selects the highest tag via `ComparePrereleaseTags`, and fails closed with an error wrapping `ErrReleaseUnavailable` when none is found or on HTTP/JSON/transport error.
  - Update `ResolveRelease(ctx, spec)`: when `spec.Tag == ""` and `spec.PrereleaseMarker != ""`, resolve `tag` via `LatestPrereleaseTag(ctx, spec.Repo, spec.PrereleaseMarker)` instead of `LatestTag(ctx, spec.Repo)`; then construct `TarballName` via `PlatformVersionTarball(spec.TarballPattern, ver)` and direct download + checksum URLs via `directReleaseURLs`. All stable tools keep zero-API-quota `/releases/latest` redirects unchanged.
  - All `net/http` usage remains strictly inside `src/internal/releases/` (`TestCmdShllNoNetHTTP` continues to pass).

### 2. Canary Tool Entry & Probes (`src/cmd/shll/tools.go`, `src/cmd/shll/direct.go`)

- **`tools.go`**:
  - Add `PrereleaseMarker string` field to `Tool` and propagate it in `Tool.releaseSpec()`.
  - Define `hexokitGridToolName = releases.HexokitGridBinaryName` (`"hexokit-grid"`), `hexokitGridTool`, and `CanaryRoster = []Tool{hexokitGridTool}` (kept separate from `Roster` so `Roster` remains the exact 8-tool default stable suite):
    ```go
    var hexokitGridTool = Tool{
        Name:             hexokitGridToolName,
        Repo:             releases.HexokitGridRepo,
        Aliases:          []string{releases.HexokitGridAliasName},
        PrereleaseMarker: releases.HexokitGridPrereleaseMarker,
        Tarball:          releases.HexokitGridTarballPattern,
        Binaries:         []string{releases.HexokitGridBinaryName},
        Symlinks:         []string{releases.HexokitGridBinaryName, releases.HexokitGridAliasName},
        Update:           []string{hexokitGridToolName, "update"},
        PostUpdate:       []string{hexokitGridToolName, "update", postSwapFlag},
        Description:      "HexoKit Grid canary — opt-in mixed-surface Grid UI on hexomux (side-by-side with stable hexokit)",
    }
    var CanaryRoster = []Tool{hexokitGridTool}
    ```
  - Note: `hexokitGridTool.Formula` is empty (no Homebrew formula — `brewManaged()` is `false`, `directManaged()` is `true`).
  - Add `canaryTool(name string) (Tool, bool)` accepting either canonical canary `Name` (`hexokit-grid`) or non-legacy `Aliases` (`xk-grid`).
  - Update `resolveToolAlias(name)` to check `Roster` aliases, then `CanaryRoster` aliases (`xk-grid` → `hexokit-grid`, `isLegacy = false`), then `legacyAliases`.
  - Update `resolveTargets(args)` to recognize `CanaryRoster` tools (returning selected `Roster` tools in `Roster` order followed by selected `CanaryRoster` tools in `CanaryRoster` order) and `validTargets()` to append canonical `CanaryRoster` names (`hexokit-grid`, never alias `xk-grid`).
  - Update `skill.go`'s lookup helper to also find `CanaryRoster` tools if `shll skill hexokit-grid` / `shll skill xk-grid` is invoked.
- **`direct.go`**:
  - Add `hexokitGridStatus` and `probeHexokitGridStatus(ctx, home)` mirroring `probeHexomuxStatus`:
    - Checks managed `<home>/libexec/hexokit-grid/current` (`releases.InstalledVersion`) and `<home>/bin/hexokit-grid` regular-file existence; checks completeness via `releases.HexokitGridInstalled(home)` (setting `AliasPresent` for `bin/xk-grid`) and probes `<home>/bin/hexokit-grid --version` locally under `versionTimeout` (2s).
    - Falls back to non-managed PATH `hexokit-grid` or `xk-grid` (`!isUnderDir(sysPath, home)`) with `Source: releases.HexokitGridSourceSystem`.
  - Update `runPostUpdateHook`: treat `hexokitGridToolName` symmetrically with `hexokitToolName` — probe `<home>/bin/hexokit-grid update --help` for `--post-swap`; when advertised run `<home>/bin/hexokit-grid update --post-swap` (which in SHL-122 re-points grid's launcher, refreshes grid autostart, restarts `rk-grid-daemon` if running, and updates optional `HexoKit Grid.app` / Linux Grid desktop app and grid code-server), otherwise fall back to `<home>/bin/hexokit-grid daemon restart --if-running`. Never invokes `hexokit` or touches stable `rk-daemon`.

### 3. Opt-in Canary Install (`src/cmd/shll/install.go`)

- Bare `shll install` (zero args): unchanged — installs default stable `Roster` + managed `tmux` + managed `hexomux`; never installs `hexokit-grid`.
- `shll install hexokit-grid` (or alias `shll install xk-grid`, deduplicated if both passed):
  - Accepts only canary targets; any other positional argument (e.g. `shll install hop`, `shll install shll`, `shll install rk-desktop`, `shll install unknown`, or mixed `shll install hexokit-grid hop`) continues to fail with `installToolNamesRejected` and exit 1 (preserving `TestInstall_RejectsPositionalArgs`).
  - Probes managed `hexomux` (`probeHexomuxStatus(ctx, home).Managed`) and managed `hexokit-grid` (`probeHexokitGridStatus(ctx, home).Managed`).
  - Installs missing/incomplete managed `hexomux` (from `SHL-105`) and `hexokit-grid` (resolved from latest `v*-grid.*` prerelease, SHA-256 verified, atomically extracted to `libexec/hexokit-grid/<ver>/`, flipping `current` and symlinking `bin/hexokit-grid` + `bin/xk-grid`).
  - Supports `--dry-run` (shows preview rows for `hexomux` if needed + `hexokit-grid` prerelease download), `--no-shell-setup`, `--no-agent-setup`, `--no-trust`.
  - Idempotent: if both managed `hexomux` and managed `hexokit-grid` are already installed, prints `hexokit-grid already installed.` and returns 0 (still running post-install wiring unless `--dry-run`).
  - Does not install, upgrade, or restart stable `hexokit`.
  - Updates `install` command `Use` (`"install [hexokit-grid]"`) and `Long` help text to document the opt-in canary install.

### 4. Side-by-Side Update (`src/cmd/shll/update.go`)

- Bare `shll update`:
  - Runs the existing whole-roster update (`shll`, `Roster`, managed `tmux`, managed `hexomux`).
  - **When `hexokit-grid` is installed** (`probeHexokitGridStatus(ctx, home).Installed`), also appends `hexokit-grid` as a direct prerelease candidate (`isPrerelease: true`, `beforeVer` from managed/PATH version, `hasDirect: gridSt.Managed`).
  - **When `hexokit-grid` is NOT installed**, bare `shll update` skips it completely — zero GitHub Releases API calls on stable-only installs.
- Targeted `shll update hexokit-grid` (or `shll update xk-grid`):
  - Resolves `hexokit-grid` via `resolveTargets` (no legacy alias notice for `xk-grid`).
  - Ensures managed `hexomux` is present if missing/incomplete (`!probeHexomuxStatus(ctx, home).Managed`) by including `releases.HexomuxSpec()` in the direct candidates when absent.
  - Resolves latest `v*-grid.*` prerelease via `releases.ResolveAll`, compares versions using `releases.ComparePrereleaseTags(c.resolved.Version, c.beforeVer, c.tool.PrereleaseMarker) > 0` (or `!c.hasDirect`), downloads + verifies SHA-256 against `checksums.txt`, atomically swaps `libexec/hexokit-grid/<ver>/` + `current` + `bin/hexokit-grid` + `bin/xk-grid`, and runs `PostUpdate` (`hexokit-grid update --post-swap` — restarting `rk-grid-daemon` if running and updating optional Grid desktop app if installed).
  - Supports `--dry-run` (shows download version transition + `post-swap: hexokit-grid update --post-swap`).
- **Complete isolation from stable `hexokit`**:
  - `hexokit-grid` never triggers `hexokitMajorCrossing`, `--allow-major`, or `tmux` server cycling.
  - `hexokit-grid` never triggers legacy Homebrew cleanup (`Formula == ""`).
  - `hexokit-grid` never sets `agentToolSwapped` (keeps stable `hexokit` agent hooks untouched).
  - Updating `hexokit-grid` never invokes `hexokit` or signals `rk-daemon`; updating stable `hexokit` never invokes `hexokit-grid` or signals `rk-grid-daemon`.
  - In the update digest (`printUpdateDigest`), `hexokit-grid` transitions render as compare-URL / version-bump lines (skipping `changelog.FetchAll` on shared repo `hexokit` or filtering strictly to `-grid.` tags) so stable `hexokit` release notes never bleed into a canary update digest.

### 5. Version Reporting (`src/cmd/shll/version.go`)

- `runVersion` keeps its existing rows (`shll`, every `Roster` tool, `hexomux`).
- **When `hexokit-grid` is installed** (managed under `SHLL_HOME` or runnable on PATH as `hexokit-grid` / `xk-grid`), appends a `hexokit-grid\t<version>` row using bounded local `--version` probing (`versionTimeout = 2s` via `internal/proc`, normalized via `normalizeVersion`, e.g. `v4.1.0-grid.3`).
- **When `hexokit-grid` is NOT installed**, omits the row so default stable-only `shll version` output stays completely unchanged.

### 6. Doctor Verification (`src/cmd/shll/doctor.go`)

- `runDoctor` keeps its existing rows (`shll`, every `Roster` tool, `tmux`, `hexomux`).
- **When `hexokit-grid` is installed** (`probeHexokitGridStatus(ctx, home).Installed`), appends `evaluateHexokitGrid(ctx, home)`:
  - `VersionOK == false` → `FAIL` (`installed but 'hexokit-grid --version' failed — try 'shll update hexokit-grid' (or 'shll install hexokit-grid')`).
  - Managed layout present (`ManagedVersion != ""`) with missing `bin/xk-grid` alias symlink (`!AliasPresent`) → `FAIL` (`xk-grid alias symlink missing — run 'shll install hexokit-grid'`).
  - Otherwise `OK` with `Tool: "hexokit-grid"`, `Version: st.Version`, `Source: st.Source` (`"shll-managed"` or `"system"`), `OnPath: true`, `VersionOK: true`, `ShellInit: false`.
  - Never runs Homebrew `/Cellar/` trust or shell-init wiring checks against `hexokit-grid`.
  - Participates in `anyFail` (exit 1 on FAIL) and both text and `--json` outputs.
- **When `hexokit-grid` is NOT installed**, omits the row so stable-only `shll doctor` stays green (`exit 0`) and unchanged.

### 7. Canary & Full Uninstall (`src/cmd/shll/uninstall.go`)

- `shll uninstall hexokit-grid` (or alias `shll uninstall xk-grid`):
  - Removes ONLY `hexokit-grid` (`<home>/libexec/hexokit-grid/`, `<home>/bin/hexokit-grid`, `<home>/bin/xk-grid`) via `releases.RemoveManagedTool(home, "hexokit-grid", []string{"hexokit-grid", "xk-grid"})`.
  - Never touches stable `hexokit`, `bin/{hexokit,xk,rk,run-kit}`, managed `hexomux`, managed `tmux`, other roster tools, Homebrew formulas, or `shll` itself.
  - Supports `--dry-run`, `--yes` / `-y`, and interactive confirmation (`Proceed? [y/N] `, refusing on non-TTY without `--yes`).
  - When `hexokit-grid` is not installed under `SHLL_HOME`, prints `Nothing to uninstall.` and exits 0.
  - Prints canary-specific pre-removal guidance (`Before removal, run 'hexokit-grid daemon stop' if you want to stop the HexoKit Grid daemon.` and notes `HexoKit Grid.app` / `xk-grid desktop uninstall`) — omits `shllFarewellMsg`, `shellUnwireHint`, and `agentUnwireHint`.
- Non-canary positional arguments (e.g. `shll uninstall hop`, `shll uninstall shll`, `shll uninstall unknown`) continue to be rejected with `uninstallToolNamesRejected` before invoking `brew` (preserving `TestUninstall_RejectsPositionalArgsBeforeBrew`).
- Bare `shll uninstall` (whole toolkit removal):
  - Also collects `hexokit-grid` in `collectDirectUninstallTargets(home)` when installed under `SHLL_HOME` so whole-toolkit removal leaves no orphaned `libexec/hexokit-grid/` or `bin/{hexokit-grid,xk-grid}` behind.
- Updates `uninstall` command `Use` (`"uninstall [hexokit-grid]"`) and `Long` help text.

### 8. Standards & Tests

- Update `docs/site/standards/install-composition.md` to document opt-in side-by-side `hexokit-grid` (`xk-grid`) canary installation alongside stable `hexokit`, and sync `src/cmd/shll/standards/install-composition.md` via `scripts/sync-standards.sh` (`TestStandardsEmbedMatchesCanonical`).
- Unit & integration tests (offline `httptest.Server` + `t.TempDir()`, zero live network, `≤ 5 min`):
  - `src/internal/releases/hexokit_grid_test.go`: `v*-grid.*` tag matching & numeric comparison (`v4.1.0-grid.10 > v4.1.0-grid.2`), `LatestPrereleaseTag` filtering (ignores drafts, non-prereleases, stable `v4.x.y` tags, handles pagination, fails closed on empty/non-200/malformed JSON, forwards optional `GITHUB_TOKEN`), `ResolveRelease` + `VerifyAndInstall` fail-closed SHA-256 verification, extraction of `hexokit-grid` + `xk-grid` symlink, atomic `current` + `bin/hexokit-grid` + `bin/xk-grid` swap, `HexokitGridInstalled` completeness check, and coexistence with stable `hexokit` symlinks.
  - `src/cmd/shll/tools_test.go`, `direct_test.go`, `install_test.go`, `update_test.go`, `version_test.go`, `doctor_test.go`, `uninstall_test.go`:
    - `shll install hexokit-grid` and `shll install xk-grid` (ensures managed `hexomux` present, installs canary, `--dry-run`, idempotent re-run, bare `shll install` does NOT install `hexokit-grid`, non-canary args still rejected).
    - `shll update` (includes `hexokit-grid` when installed, skips when absent with zero API calls), `shll update hexokit-grid` / `xk-grid` (upgrades `v4.1.0-grid.2 -> v4.1.0-grid.10`, runs `hexokit-grid update --post-swap` without touching stable `hexokit`, does not trigger `--allow-major` or `tmux` cycling, ensures `hexomux` if missing, coexistence test verifying stable `hexokit` binaries/symlinks/daemon remain completely untouched).
    - `shll version` (omits `hexokit-grid` when absent, includes `hexokit-grid` row with normalized prerelease version when installed).
    - `shll doctor` (omits `hexokit-grid` when absent, reports `OK` with `shll-managed`/`system` source when healthy, `FAIL` on unreportable `--version` or missing `bin/xk-grid` symlink, both text and `--json`).
    - `shll uninstall hexokit-grid` / `xk-grid` (removes only `hexokit-grid` + `xk-grid`, leaves stable `hexokit` + `hexomux` + `shll` intact, honors `--dry-run`, `--yes`, non-TTY gate, and bare `shll uninstall` also cleans up `hexokit-grid` when present).
  - Verify `./scripts/test.sh` (including `TestCmdShllNoNetHTTP`, `TestRosterOrder`, `TestStandardsEmbedMatchesCanonical`, `TestAgentSetup_DescriptionWithinAgentSkillsCap`) and `node --test site/build.test.mjs`.

## Affected Memory

- `internal/releases`: (modify) Document `hexokit_grid.go` (`HexokitGridSpec`, `HexokitGridInstalled`, `MatchesPrereleaseTag`, `ComparePrereleaseTags`), `ToolSpec.PrereleaseMarker`, and `LatestPrereleaseTag` GitHub Releases API prerelease resolution.
- `cli/commands`: (modify) Document `CanaryRoster` / `hexokitGridTool` (`hexokit-grid` with non-legacy alias `xk-grid`), `resolveToolAlias`/`resolveTargets` canary handling, and isolation from default `Roster`.
- `cli/install`: (modify) Document opt-in `shll install hexokit-grid` (`xk-grid`) provisioning managed `hexomux` + canary without affecting default stable-only `shll install`.
- `cli/update`: (modify) Document side-by-side `hexokit-grid` updates in bare `shll update` (when installed) and targeted `shll update hexokit-grid`, prerelease comparison, `hexokit-grid update --post-swap`, and full isolation from stable `hexokit` / `--allow-major`.
- `cli/version`: (modify) Document conditional `hexokit-grid` row emitted when installed.
- `cli/doctor`: (modify) Document conditional `hexokit-grid` evaluation (version probe, `xk-grid` symlink check, `shll-managed`/`system` source, omitted when absent).
- `cli/uninstall`: (modify) Document targeted `shll uninstall hexokit-grid` (`xk-grid`) removing only the canary plus bare `shll uninstall` cleanup of `hexokit-grid`.
- `cli/standards-content`: (modify) Note the opt-in canary addition in `install-composition.md` if referenced.

## Impact

- `src/internal/releases/`: `hexokit_grid.go` (new), `hexokit_grid_test.go` (new), `releases.go`, `releases_test.go`.
- `src/cmd/shll/`: `tools.go`, `tools_test.go`, `direct.go`, `direct_test.go`, `install.go`, `install_test.go`, `update.go`, `update_test.go`, `version.go`, `version_test.go`, `doctor.go`, `doctor_test.go`, `uninstall.go`, `uninstall_test.go`, `skill.go` (canary lookup support).
- Standards & embedded copy: `docs/site/standards/install-composition.md`, `src/cmd/shll/standards/install-composition.md` (via `scripts/sync-standards.sh`).
- Zero new Go module dependencies; zero `net/http` imports in `src/cmd/shll/`; zero new top-level subcommands (Constitution VII satisfied without new subcommands); all subprocesses routed through `internal/proc` (Constitution I); stateless symlink-derived detection (Constitution II).

## Open Questions

None — upstream release packaging, prerelease tag format (`v*-grid.*`), tarball layout (`hexokit-grid` + `xk-grid` symlink + `checksums.txt`), and `hexokit-grid update --post-swap` behavior were verified directly against `shllai/hexokit` PR #1562 (`SHL-122`), and `shll-cli` managed runtime patterns were verified against `SHL-105` (PR #160).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Model `hexokit-grid` in a separate `CanaryRoster` (`hexokitGridTool`) alongside `Roster` rather than appending it to `Roster` | Issue brief requires opt-in side-by-side canary without forcing it onto default stable installs; keeping `Roster` unchanged preserves `TestRosterOrder`, `TestRosterBrewManagedShape`, `TestAgentSetup_DescriptionWithinAgentSkillsCap` (1024-byte cap), and stable-only default sweeps | S:90 R:85 A:95 D:90 |
| 2 | Certain | Resolve `v*-grid.*` prereleases via GitHub Releases API (`GET /repos/shllai/hexokit/releases?per_page=100`) inside `internal/releases` with `ToolSpec.PrereleaseMarker`, optional `GITHUB_TOKEN`/`GH_TOKEN`, numeric prerelease comparison, and `SetTransportForTest` redirecting `apiBaseURL` | GitHub `/releases/latest` excludes `--prerelease --latest=false` releases published by SHL-122; isolating HTTP inside `internal/releases` preserves `TestCmdShllNoNetHTTP` and leaves stable tools on zero-quota `/releases/latest` redirects | S:90 R:80 A:95 D:90 |
| 3 | Certain | Perform `hexokit-grid` updates via `internal/releases` atomic swap (`libexec/hexokit-grid/<ver>/` + `current` + `bin/hexokit-grid` + `bin/xk-grid`) followed by `hexokit-grid update --post-swap` (with `daemon restart --if-running` fallback) instead of letting `xk-grid update` overwrite `<old-ver>/` in place | Verified against SHL-122 `cmd/xk/upgrade.go`: `xk-grid update --post-swap` runs before `runUpdateGrid` and handles launcher re-point, autostart refresh, `rk-grid-daemon` restart, optional `HexoKit Grid.app` / Linux desktop update leg, and grid code-server leg while keeping `libexec/hexokit-grid/<ver>/` layout accurate | S:75 R:80 A:90 D:80 |
| 4 | Certain | Include `hexokit-grid` in `shll version`, `shll doctor`, and bare `shll update` only when installed, omitting it when absent | Directly matches SHL-123 scope ("When `hexokit-grid` is installed, include it in `shll update`, `shll version`, `shll doctor`, and `shll uninstall hexokit-grid`") and keeps stable-only `shll doctor` green (`exit 0`) with zero API calls on bare `shll update` | S:90 R:90 A:95 D:90 |
| 5 | Certain | Accept `hexokit-grid` / `xk-grid` as opt-in positional targets on `shll install` and `shll uninstall` while continuing to reject non-canary positional tool names; also clean up `hexokit-grid` during bare `shll uninstall` when present | Satisfies `shll install hexokit-grid` (ensuring managed `hexomux`) and `shll uninstall hexokit-grid` (isolated removal) while preserving Constitution V whole-suite semantics and existing arg-rejection tests | S:85 R:85 A:90 D:85 |
| 6 | Certain | Enforce strict isolation between `hexokit-grid` and stable `hexokit` during updates (`Formula: ""`, no `--allow-major`/`tmux` cycling, no agent-skill refresh, no cross-daemon signaling, and no stable `hexokit` release notes bleeding into canary digest) | Matches SHL-123 isolation invariant and prevents canary prereleases on shared repo `shllai/hexokit` from perturbing stable `hexokit` or `rk-daemon` | S:85 R:85 A:90 D:85 |
| 7 | Certain | Update `docs/site/standards/install-composition.md` and sync `src/cmd/shll/standards/install-composition.md` via `scripts/sync-standards.sh` | Constitution § Toolkit Standards requires keeping canonical standards and embedded copies in sync (`TestStandardsEmbedMatchesCanonical`) when install composition changes | S:70 R:90 A:85 D:80 |

7 assumptions (7 certain, 0 confident, 0 tentative, 0 unresolved).
