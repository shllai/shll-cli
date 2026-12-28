# Intake: Wire hexomux into shll-cli managed roster

**Change**: 261228-3bbb-wire-hexomux-managed-roster
**Created**: 2026-12-28

## Origin

> Issue Brief: SHL-105 — GR6 · Wire hexomux into shll-cli managed roster (shll install/update/version/doctor)
>
> Deploy `shllai/hexomux` (`hexomux` + `hexomuxd`) to end-user machines via `shll install` and `shll update` once `SHL-102` (`GR5` adoption gate) is approved and `grid` is ready to promote to `main`.
>
> Scope (per `shll standards install-composition`, `version`, `update`):
> - **Managed Roster Entry:** Add `shllai/hexomux` to `shll-cli` (mirroring managed `shllai/tmux`), downloading `hexomux-<ver>-<os>-<arch>.tar.gz` across `darwin/{amd64,arm64}` and `linux/{amd64,arm64}` from GitHub Releases.
> - **Fail-Closed Verification & Atomic Swap:** Verify SHA-256 against `checksums.txt`, extract to `${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/libexec/hexomux/<ver>/`, flip `libexec/hexomux/current`, and atomically symlink both `bin/hexomux` and `bin/hexomuxd` into `shll/bin/`.
> - **Live-Safe Upgrades:** Swapping the symlink on `shll update` MUST NOT kill running per-workspace `hexomuxd` processes mid-session (matching managed `tmux` safety).
> - **Version & Doctor Probes:** Surface `hexomux` in `shll version` and `shll doctor` via `hexomux --version` (already conformant: `hexomux version vX.Y.Z` on line 1, <2s, local).
>
> Acceptance:
> - Unit & integration tests in `shllai/shll-cli` verify download/checksum verification, dual-binary symlink swap (`hexomux` + `hexomuxd`), `shll version`, `shll doctor`, and graceful live-upgrade behavior.
> - One PR to `shllai/shll-cli` targeting `main`.

Initiated via `/fab-new` (one-shot against Linear issue `SHL-105`, Plan: The Grid Project `a8be2eda5241`).

Live release metadata for `shllai/hexomux` (`v0.1.3`) was inspected directly to confirm packaging details:
- Latest tag: `v0.1.3` (standard SemVer tag with leading `v`)
- Release assets: `checksums.txt`, `hexomux-0.1.3-darwin-amd64.tar.gz`, `hexomux-0.1.3-darwin-arm64.tar.gz`, `hexomux-0.1.3-linux-amd64.tar.gz`, `hexomux-0.1.3-linux-arm64.tar.gz`
- Archive contents: root-level executable binaries `hexomux` and `hexomuxd` (`-rwxr-xr-x`, no outer wrapper directory)

## Why

HexoKit's mixed-surface Grid UI runs directly on top of the Rust `shllai/hexomux` engine (`hexomux` CLI + `hexomuxd` per-workspace daemon). Today `shll-cli` provisions the 8 user-facing toolkit tools (`Roster`) plus managed custom `shllai/tmux`, but has zero awareness of `shllai/hexomux`.

Without wiring `shllai/hexomux` into `shll-cli`:
1. End-user installs (`curl -fsSL https://shll.ai/install | sh` / `shll install`) and upgrades (`shll update`) do not deploy or update `hexomux` and `hexomuxd` into `shll/bin/`.
2. Operators and bug reports cannot see `hexomux` health or version in `shll version`, `shll doctor`, or `shll check-updates`.
3. `shll uninstall` would leave managed `libexec/hexomux/` and `bin/hexomux{,d}` orphaned.

Provisioning `shllai/hexomux` as a managed runtime engine outside `Roster` — mirroring `shllai/tmux` (`internal/releases/tmux.go`) — is the right architectural fit over adding it to `Roster` (`[]Tool`): `Roster` holds user-facing toolkit CLIs that carry `SkillHint`s in `shll setup agent`, `shll skill` bundles, `shll list` rows, legacy Homebrew tap formulas (`sahil87/tap/*`), and `<tool> update` self-delegation. `shllai/hexomux` is an underlying multiplexer engine with no Homebrew formula and no `hexomux skill` surface, so mirroring `shllai/tmux` keeps `Roster` invariants (`len(Roster) == 8`, `TestRosterOrder`, `TestRosterSkillHints`, `TestShllSelf_NotInRoster`) clean while reusing the exact fail-closed `internal/releases` download, SHA-256 verification, pure-Go extraction, and atomic symlink swap engine.

## What Changes

### 1. Managed `hexomux` packaging spec in `internal/releases`

Add `src/internal/releases/hexomux.go` (and `src/internal/releases/hexomux_test.go`), mirroring `src/internal/releases/tmux.go`:

```go
package releases

const (
	// HexomuxRepo is the GitHub repository under shllai hosting hexomux releases.
	HexomuxRepo = "hexomux"

	HexomuxTarballPattern = "hexomux-{version}-{os}-{arch}.tar.gz"
	HexomuxBinaryName     = "hexomux"
	HexomuxDaemonName     = "hexomuxd"

	HexomuxSourceSystem  = TmuxSourceSystem
	HexomuxSourceManaged = TmuxSourceManaged
)

// HexomuxSpec returns the release packaging spec for shll-managed hexomux
// (both the hexomux CLI and the hexomuxd daemon binaries).
func HexomuxSpec() ToolSpec {
	return ToolSpec{
		Name:           HexomuxBinaryName,
		Repo:           HexomuxRepo,
		TarballPattern: HexomuxTarballPattern,
		Binaries:       []string{HexomuxBinaryName, HexomuxDaemonName},
		Symlinks: []SymlinkSpec{
			{LinkName: HexomuxBinaryName, TargetBin: HexomuxBinaryName},
			{LinkName: HexomuxDaemonName, TargetBin: HexomuxDaemonName},
		},
	}
}
```

- `ResolveRelease(ctx, HexomuxSpec())` resolves `GET https://github.com/shllai/hexomux/releases/latest` (zero GitHub REST API quota, bounded same-host redirect), strips leading `v` (`v0.1.3` -> `0.1.3`), and constructs `hexomux-0.1.3-{os}-{arch}.tar.gz` plus `checksums.txt` / `SHA256SUMS` URLs across `darwin/{amd64,arm64}` and `linux/{amd64,arm64}`.
- `VerifyAndInstall` fails closed on missing/malformed/mismatched SHA-256 digests without mutating `libexec/hexomux/` or `bin/`.
- `ExtractTarGz` validates both `hexomux` and `hexomuxd` are present and executable (`0o755`) inside staging.
- `AtomicSwap` moves staging to `${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}/libexec/hexomux/<ver>/`, flips `libexec/hexomux/current -> <ver>`, atomically symlinks both `bin/hexomux -> ../libexec/hexomux/current/hexomux` and `bin/hexomuxd -> ../libexec/hexomux/current/hexomuxd`, and prunes older version directories.
- Add a small helper (e.g. `InstalledBinaries(home, tool string, bins []string) (string, bool)` in `src/internal/releases/layout.go` or `HexomuxInstalled(home string) (string, bool)` in `hexomux.go`) that checks `libexec/hexomux/current` resolves to `<ver>` AND verifies both `hexomux` and `hexomuxd` exist inside `libexec/hexomux/<ver>/` (not directories) AND both `bin/hexomux` and `bin/hexomuxd` exist on disk.

### 2. Shared `hexomux` probe in `src/cmd/shll/direct.go`

Add `hexomuxStatus` and `probeHexomuxStatus(ctx context.Context, home string) hexomuxStatus` alongside `probeTmuxStatus`:

```go
type hexomuxStatus struct {
	Installed      bool   // true when hexomux is found (managed or system PATH)
	Managed        bool   // true when managed libexec/hexomux/current has hexomux + hexomuxd and both bin/ symlinks
	DaemonPresent  bool   // true when hexomuxd is present alongside managed hexomux (or n/a for system)
	VersionOK      bool   // true when `hexomux --version` exited 0 and normalized to non-empty version
	Version        string // normalized `hexomux --version` output (e.g. "v0.1.3")
	ManagedVersion string // version dir name from libexec/hexomux/current when managed layout exists
	Source         string // releases.HexomuxSourceManaged | releases.HexomuxSourceSystem | ""
	BinPath        string
}
```

Behavior:
- Checks managed layout under `home` first (`releases.InstalledVersion(home, "hexomux", "hexomux")`):
  - Checks whether `hexomuxd` exists in `libexec/hexomux/<ver>/hexomuxd` and both `bin/hexomux` and `bin/hexomuxd` exist (`daemonOK`).
  - Probes `<home>/bin/hexomux --version` via `proc.Run` under `versionTimeout` (2s, purely local, Constitution I) and normalizes via `normalizeVersion` (conformant `hexomux version vX.Y.Z` -> `vX.Y.Z`).
  - `Managed` is `true` only when managed layout has both binaries + both `bin/` symlinks AND `VersionOK` (so a missing `hexomuxd` or broken binary triggers repair on `shll install`/`shll update` and `FAIL` on `shll doctor`).
- Falls back to non-managed `PATH` `hexomux` via `proc.Path(releases.HexomuxBinaryName)` (ignoring paths under `home` via `isUnderDir`):
  - Runs `<sysPath> --version` via `proc.Run` under `versionTimeout` (2s) and normalizes via `normalizeVersion`.
  - Sets `Installed: true, Managed: false, Source: releases.HexomuxSourceSystem, BinPath: sysPath, VersionOK: ver != "", Version: ver`.
- Never spawns `hexomuxd`, never touches workspace sockets, never calls `os/exec` directly (all subprocess calls route through `internal/proc`).

### 3. `shll install` (`src/cmd/shll/install.go`)

- Probe `hexomuxSt := probeHexomuxStatus(ctx, home)` and compute `needsHexomux := !hexomuxSt.Managed`.
- Include `releases.InstallRequest{Spec: releases.HexomuxSpec()}` in `reqs` whenever `needsHexomux` (installing managed `shllai/hexomux` unconditionally into `libexec/hexomux/<ver>/` + `bin/hexomux` + `bin/hexomuxd`, even if a system `hexomux` exists on `PATH`, mirroring `shllai/tmux`).
- Include `hexomux` in `directCount` and `--dry-run` preview (`installDirectPreviewRows`) with label `"hexomux"` and preview command:
  `download hexomux-<latest>-<os>-<arch>.tar.gz (shllai/hexomux)`
- Update `newInstallCmd().Long` help text to note managed `shllai/hexomux` (`libexec/hexomux/<ver>/`, `bin/hexomux`, `bin/hexomuxd`) alongside managed `shllai/tmux`.

### 4. `shll update` (`src/cmd/shll/update.go`) — live-safe upgrades

- On whole-roster `shll update` (zero positional args), append `hexomux` to `directCandidates` alongside `tmux`:
  ```go
  hexomuxSt := probeHexomuxStatus(ctx, home)
  directCandidates = append(directCandidates, updateDirectTarget{
      tool:      Tool{Name: releases.HexomuxBinaryName, Repo: releases.HexomuxRepo},
      spec:      releases.HexomuxSpec(),
      label:     releases.HexomuxBinaryName,
      beforeVer: changelog.NormalizeVer(hexomuxSt.ManagedVersion),
      hasDirect: hexomuxSt.Managed,
      isHexomux: true,
  })
  ```
- Schedule swap when `!c.hasDirect || changelog.CompareVer(c.resolved.Version, c.beforeVer) > 0` (standard SemVer comparison; skips swap when already at latest and both binaries/symlinks are intact).
- **Live-safe upgrade guarantee:**
  - `hexomux` carries NO `PostUpdate` hook, does NOT trigger `--allow-major`, and NEVER kills, signals, or restarts running per-workspace `hexomuxd` processes mid-session.
  - `releases.AtomicSwap` atomically replaces `libexec/hexomux/current` and both `bin/hexomux` / `bin/hexomuxd` via temp-symlink + `rename(2)`; on Unix, running `hexomuxd` processes continue executing undisturbed from their mapped inode while new workspace spawns pick up the updated `bin/hexomuxd`.
- Keep `isAgentRelevantTool("hexomux") == false` so a `hexomux`-only upgrade does not churn agent harness hooks (mirroring `tmux`).
- Record `hexomux` upgrades/installs in `changes` so the `What changed:` digest includes `shllai/hexomux` release notes (clean SemVer tags work directly with `changelog.FetchAll`).
- Update `newUpdateCmd().Long` help text to note managed `shllai/hexomux` alongside managed `shllai/tmux` (preserving `Valid targets are shll, hexokit, rk-desktop, fab-kit, gig, wt, idea, tu, hop.` pinned by `TestLongHelp_RosterListsIncludeGig`).

### 5. `shll version` (`src/cmd/shll/version.go`)

- Append a `hexomux` row after the `Roster` loop in `runVersion`:
  ```go
  fmt.Fprintf(w, "%s\t%s\n", releases.HexomuxBinaryName, hexomuxVersion(ctx))
  ```
- `hexomuxVersion(ctx)` invokes `probeVersionByName(ctx, releases.HexomuxBinaryName)` (`hexomux --version` bounded by `versionTimeout = 2s`, purely local via `internal/proc`), passes stdout through `normalizeVersion` (`hexomux version v0.1.3` -> `v0.1.3`), and returns `notInstalledLabel` (`"not installed"`) on any error, timeout, or empty normalized result.
- Output stays plain-text, column-aligned via `tabwriter`, no colors, no JSON.
- Update `newVersionCmd().Long` if needed to mention `hexomux` alongside roster tools.

### 6. `shll doctor` (`src/cmd/shll/doctor.go`)

- Append `evaluateHexomux(ctx, home)` after `evaluateTmux(ctx, home)` (row order: `shll`, `Roster...`, `tmux`, `hexomux`), folding `hexomuxRes.Status == markerFail` into `anyFail` so missing or broken `hexomux` fails `shll doctor` with exit 1:
  - Missing (`!st.Installed`): `Status: markerFail`, `Suggestion: suggestMissing` (`"run 'shll install'"`).
  - Present on PATH/managed but `--version` failed/timed out/empty (`!st.VersionOK`): `Status: markerFail`, `OnPath: true`, `VersionOK: false`, `Source: st.Source`, `Suggestion: fmt.Sprintf(suggestUnreportableFmt, releases.HexomuxBinaryName, releases.HexomuxBinaryName)`.
  - Managed layout present (`st.ManagedVersion != ""`) with working `hexomux --version` but `hexomuxd` missing (`!st.DaemonPresent`): `Status: markerFail`, `Version: st.Version`, `Source: st.Source`, `OnPath: true`, `VersionOK: true`, `Suggestion: suggestHexomuxDaemonMissing` (`"hexomuxd companion binary missing — run 'shll install'"`).
  - Healthy (`st.Installed && st.VersionOK` and, when managed, `st.DaemonPresent`): `Status: markerOK`, `Version: st.Version`, `Source: st.Source` (`"shll-managed"` or `"system"`), `OnPath: true`, `VersionOK: true`.
- Both text output (`hexomux  OK  v0.1.3  shll-managed`) and `--json` output derive from `doctorResult`, and the problem-count tail denominator stays `len(results)` (`len(Roster)+3`).
- Update `newDoctorCmd().Long` to mention `hexomux`.

### 7. Sibling managed surfaces (`uninstall`, `check-updates`, `versions-policy.json`, standards)

- **`shll uninstall` (`src/cmd/shll/uninstall.go`):** In `collectDirectUninstallTargets(home)`, detect `libexec/hexomux/` (via `InstalledVersion` or `os.Stat(ToolLibexecDir)`) and schedule removal of `libexec/hexomux/` and both `bin/hexomux` + `bin/hexomuxd` symlinks via `releases.RemoveManagedTool`. Update `newUninstallCmd().Long`.
- **`shll check-updates` (`src/cmd/shll/check_updates.go`):** Append a `hexomux` target after `tmux` in `checkUpdateTargets()` (`name: "hexomux"`, `formulaLeaf: "hexomux"`, `repo: "hexomux"`, `isHexomux: true`). Probe managed `hexomux` (`hexomuxManaged: true`) before system `PATH` `hexomux --version` or `"none"` (`hexomuxManaged: false`). On `--source released`, look up `manifest.Tools["hexomux"]` with fallback to `versions.LatestGitHubTag(ctx, releases.HexomuxRepo)` (`notify: "minor"`) for older deployed manifests; on `--source github`, use `versions.LatestGitHubTag`. Report `update_available: true` whenever `!hexomuxManaged || changelog.CompareVer(latest, installed) > 0`, and `notable` using `versions.Notable` when managed (or `notify != "never"` when unmanaged).
- **`versions-policy.json` & `site/build.test.mjs`:** Add `"hexomux": { "notify": "minor" }` to `versions-policy.json` (standard SemVer passes `site/lib.mjs` `isValidSemver` with no validator changes) and update `site/build.test.mjs` fixture `SAMPLE_RELEASES` + assertions.
- **Standards (`docs/site/standards/install-composition.md` + `src/cmd/shll/standards/install-composition.md`):** Document managed `shllai/hexomux` (`libexec/hexomux/<ver>/`, `bin/hexomux`, `bin/hexomuxd`, live-safe symlink swaps) alongside managed `shllai/tmux`, and run `./scripts/sync-standards.sh` so the embedded copy stays byte-identical.

### 8. Tests

- `src/internal/releases/hexomux_test.go` + `releases_test.go`: verify `HexomuxSpec()` across all 4 platforms (`darwin/{amd64,arm64}`, `linux/{amd64,arm64}`), `/releases/latest` redirect resolution, fail-closed SHA-256 verification (missing/mismatched `checksums.txt` leaves existing install untouched), dual-binary extraction (`hexomux` + `hexomuxd`, missing `hexomuxd` fails closed), and atomic dual-symlink swap (`libexec/hexomux/current`, `bin/hexomux`, `bin/hexomuxd`).
- `src/cmd/shll/direct_test.go`: `probeHexomuxStatus` cases (absent, system `PATH`, managed preferred over system, broken `--version`, missing `hexomuxd` companion).
- `src/cmd/shll/install_test.go`: fresh install deploys `hexomux` + `hexomuxd`, unconditional managed install over system `hexomux`, idempotent re-run, `--dry-run` preview includes `hexomux`, partial install missing `hexomuxd` gets repaired.
- `src/cmd/shll/update_test.go`: whole-roster `shll update` installs missing `hexomux`, upgrades `hexomux` when newer release exists, skips when up to date, does not trigger `--allow-major` or agent-hook churn, AND a **live-safe upgrade integration test** that launches a real child process from `libexec/hexomux/0.1.0/hexomuxd` (via `bin/hexomuxd`), runs `shll update` swapping `0.1.0 -> 0.1.3`, and asserts the running process remains alive (zero signal sent) while `bin/hexomux` and `bin/hexomuxd` now resolve to `0.1.3`.
- `src/cmd/shll/version_test.go`: `shll version` includes `hexomux` row (conformant `hexomux version v0.1.3` -> `v0.1.3`, missing -> `not installed`, timeout -> `not installed`).
- `src/cmd/shll/doctor_test.go`: `shll doctor` text + `--json` for managed `hexomux` OK, system `hexomux` OK, missing `hexomux` FAIL (exit 1), unreportable `hexomux --version` FAIL, missing `hexomuxd` companion FAIL, and updated row-count assertions (`len(Roster)+3`).
- `src/cmd/shll/uninstall_test.go`: removes `libexec/hexomux/` and both `bin/hexomux` and `bin/hexomuxd` symlinks.
- `src/cmd/shll/check_updates_test.go`: `hexomux` row on `--source released` (present in manifest and fallback when absent) and `--source github`, unmanaged vs up-to-date vs behind.
- `site/build.test.mjs`: `node --test site/build.test.mjs` passes with `hexomux` in `versions-policy.json`.

## Affected Memory

- `internal/releases`: (modify) Document `hexomux.go` (`HexomuxSpec`, dual-binary `hexomux` + `hexomuxd` layout and install-completeness helper).
- `cli/commands`: (modify) Note managed `shllai/hexomux` provisioned outside `Roster` via `releases.HexomuxSpec()` and `probeHexomuxStatus` in `direct.go`.
- `cli/install`: (modify) Document unconditional managed `shllai/hexomux` install (`libexec/hexomux/<ver>/`, `bin/hexomux`, `bin/hexomuxd`) and dry-run preview.
- `cli/update`: (modify) Document managed `shllai/hexomux` install/upgrade on bare `shll update`, live-safe upgrade invariant (never kills running `hexomuxd`), and digest/agent-refresh scoping.
- `cli/version`: (modify) Document the `hexomux` row (`hexomux --version`, bounded by `versionTimeout`, plain-text table now `len(Roster)+2` rows).
- `cli/doctor`: (modify) Document `evaluateHexomux` row (managed-first with `hexomuxd` companion check, system fallback, `len(Roster)+3` rows).
- `cli/uninstall`: (modify) Document managed `hexomux` removal (`libexec/hexomux/` + `bin/hexomux` + `bin/hexomuxd`).
- `cli/check-updates`: (modify) Document managed `hexomux` sweep target and manifest/GitHub resolution.
- `ci/pages-plumbing`: (modify) Note `hexomux` entry in `versions-policy.json`.

## Impact

- **Go packages**: `src/internal/releases/` (`hexomux.go`, `layout.go`, tests), `src/cmd/shll/` (`direct.go`, `install.go`, `update.go`, `version.go`, `doctor.go`, `uninstall.go`, `check_updates.go`, plus corresponding `*_test.go`).
- **Site / Pages manifest**: `versions-policy.json`, `site/build.test.mjs`.
- **Standards**: `docs/site/standards/install-composition.md`, synced to `src/cmd/shll/standards/install-composition.md` via `./scripts/sync-standards.sh`.
- **PR Evidence**: CLI help/output changes (`version`, `doctor`, `install`, `update`, `standards`) — verify with `just test`, `node --test site/build.test.mjs`, and `just demo` per `fab/project/context.md`.
- **External contract invariants**: `Roster` length/order unchanged (`TestRosterOrder`, `TestShllSelf_NotInRoster`, `TestRosterSkillHints`), `TestCmdShllNoNetHTTP` preserved (zero `net/http` imports in `src/cmd/shll/`), Constitution I (`internal/proc` only) & II (no persistent state) upheld.

## Open Questions

None — all requirements, packaging details, and existing repo patterns are verified directly against `shll-cli` source and the live `shllai/hexomux` GitHub Release.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Provision `shllai/hexomux` outside `Roster` via `internal/releases/hexomux.go` (`releases.HexomuxSpec()`), mirroring managed `shllai/tmux` | Issue explicitly specifies "mirroring managed `shllai/tmux`"; `Roster` is strictly the 8 user-facing toolkit CLIs with `SkillHint`, `shll skill`, `shll list`, and legacy Homebrew formulas (`TestRosterOrder`, `TestShllSelf_NotInRoster`, `TestRosterSkillHints`). | S:90 R:80 A:95 D:90 |
| 2 | Certain | Use tarball pattern `hexomux-{version}-{os}-{arch}.tar.gz` with root-level `hexomux` and `hexomuxd` binaries verified via `checksums.txt` | Explicitly stated in SHL-105 scope and verified directly against live `shllai/hexomux` GitHub Release `v0.1.3` across all 4 `darwin`/`linux` × `amd64`/`arm64` targets. | S:95 R:90 A:100 D:100 |
| 3 | Certain | Live-safe upgrades: no `PostUpdate` hook, no `--allow-major` refusal guard, and never signal or kill running `hexomuxd` processes on `shll update` | Explicitly mandated by SHL-105; `releases.AtomicSwap` atomically flips `current` and `bin/hexomux{,d}` symlinks via `rename(2)`, leaving mapped running `hexomuxd` processes alive on Unix. | S:95 R:90 A:95 D:95 |
| 4 | Certain | Append `hexomux` after `Roster` in `shll version` (via `hexomux --version`, 2s timeout) and after `tmux` in `shll doctor` (managed-first, `shll-managed` or `system` source in text and `--json`) | Matches SHL-105 requirements and existing `shll doctor` ordering where managed engines follow `Roster`, reusing `probeVersionByName`/`normalizeVersion` and `doctorResult`. | S:80 R:85 A:85 D:80 |
| 5 | Certain | Treat managed `hexomux` as complete only when both `hexomux` and `hexomuxd` exist in `libexec/hexomux/<ver>/` and both `bin/hexomux` and `bin/hexomuxd` exist | Ensures dual-binary symlink swap integrity: a missing `hexomuxd` companion is repaired by `shll install`/`shll update` and flagged `FAIL` by `shll doctor`. | S:75 R:85 A:90 D:80 |
| 6 | Confident | Wire `hexomux` into sibling managed surfaces (`shll uninstall`, `shll check-updates`, `versions-policy.json`, and `docs/site/standards/install-composition.md` synced to `src/cmd/shll/standards/`) | Follows exact managed-`tmux` precedent across the repo so uninstall leaves no orphans, `check-updates` tracks `hexomux` updates, and standards stay truthful; easily adjusted per surface if desired. | S:70 R:80 A:85 D:75 |
| 7 | Confident | Keep `validTargets()` (`resolveTargets`) scoped to `shll` + `Roster` (bare `shll update` updates `hexomux`, mirroring `tmux`), record `hexomux` bumps in `What changed:` digest via SemVer `changelog.CompareVer`, and keep `isAgentRelevantTool("hexomux") == false` | Preserves `TestLongHelp_RosterListsIncludeGig` and `tmux` precedent while taking advantage of `hexomux`'s clean SemVer tags for update comparison/digest without unnecessary agent-hook churn. | S:65 R:85 A:80 D:70 |

7 assumptions (5 certain, 2 confident, 0 tentative, 0 unresolved).
