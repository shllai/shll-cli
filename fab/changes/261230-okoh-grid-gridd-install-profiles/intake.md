# Intake: Grid/Gridd Matched Pair and Independent Install Profiles

**Change**: 261230-okoh-grid-gridd-install-profiles
**Created**: 2026-12-30

## Origin

Initiated from Linear issue **SHL-176** (`G · Install and update the matched pair in shllai/shll-cli`) under the **Grid Client–Server Architecture** plan (`70174c527c42`), building directly on upstream **SHL-170** (`shllai/grid` PR #10, merged/candidate archive contract). One-shot invocation via `/fab-new` with full issue brief and upstream results supplied.

> ## Plan Goal
> Run one locally packaged Grid.app against multiple headless hosts. The CLI must see the same workspaces. Verify that upgrading or rolling back gridd preserves live agents, terminal identity and plan state on Linux and macOS.
>
> ## Issue Brief: SHL-176 — G · Install and update the matched pair in `shllai/shll-cli`
> - Kind: `build`
> - Repo: `shll-cli`
> - Issue URL: https://linear.app/shllai/issue/SHL-176/g-install-and-update-the-matched-pair-in-shllaishll-cli
>
> ## Outcome and acceptance checks
> Use candidate archive fixtures from A. Test install, inspection, update, interrupted swap and removal with old and new archives. Preserve stable executable paths and running gmux instances.
>
> ## Implementation notes
> Work only in shllai/shll-cli. Start in src/cmd/shll/tools.go and src/internal/releases. Consume the candidate archive contract from A without waiting for a public release. Test a matched grid/gridd pair and an older grid-only archive. Preserve stable hooks, existing gmux processes and unrelated toolkit installations.
>
> ## Independent install profiles
> Support these user-facing intents in shll. The command spellings are proposed. Follow toolkit conventions and document any adjustment.
>
> * `shll install grid` installs the standalone client only.
> * `shll install gridd` provisions the headless server, matching CLI for hooks and automation, and managed gmux. No desktop or frontend runtime is needed.
> * `shll install grid-desktop` installs the packaged app without installing a local Grid CLI or daemon.
> * `shll install grid --all` composes the full workstation.
>
> Use fixtures to verify each clean install, incremental combinations, update and removal. Neither client profile pulls in tmux, gmux or a local server. Updating a client must not require a remote upgrade. Keep the host pair aligned, retain dependencies still needed by another profile and preserve existing server installs, host configuration, hooks and live sessions. Document the artifact contract and exercise old archives without publishing a release.
>
> ## Evidence
> Use one PR against main in shllai/shll-cli. Follow the repository’s test and evidence rules using isolated fixtures. Record verification, limits and downstream handoff in the PR. Keep live workspaces untouched.

## Why

Grid is moving to a client–server architecture (Plan `70174c527c42`) where one locally packaged `Grid.app` or standalone `grid` CLI connects to one or more headless `gridd` hosts. Upstream SHL-170 (`shllai/grid` PR #10) split the server into a dedicated headless `gridd` binary and updated `grid-{version}-{os}-{arch}.tar.gz` to ship a matched pair (`grid`, `gridd`, `code-bridge/grid-code-bridge.vsix`, `code-bridge/VERSION`, `checksums.txt`).

Today `shll-cli` cannot install, inspect, update, or remove this split cleanly:

1. **Single-binary assumption in `internal/releases/grid.go`**: `GridSpec()` only knows root `grid` (`Binaries: ["grid"]`, `Symlinks: ["grid"]`). It neither exposes `bin/gridd`, nor validates `code-bridge/` sibling assets, nor detects `grid`/`gridd` version drift or dangling `bin/gridd` links.
2. **All-or-nothing install & uninstall**: `shll install` and `shll uninstall` reject all positional arguments (`installToolNamesRejected` / `uninstallToolNamesRejected`), making it impossible to install a standalone `grid` client, a headless `gridd` server, or a standalone `grid-desktop` app without pulling in the entire HexoKit suite (including `tmux`, `hexokit`, and unrelated CLIs).
3. **Hard-coded `gmux` coupling in `shll update grid`**: `update.go` currently pulls in managed `gmux` whenever `grid` is updated, violating the client-isolation requirement ("Neither client profile pulls in tmux, gmux or a local server").
4. **No standalone `grid-desktop` installer**: Unlike `rk-desktop` (which delegates to `rk desktop install`), `shll install grid-desktop` must install the packaged desktop app **without** installing a local `grid` CLI or daemon.
5. **No profile-scoped inspection or removal dependency retention**: A clean headless `gridd` host or standalone `grid` client cannot pass `shll doctor` (which checks all 9 Roster tools + `tmux` + `gmux`), and removing one profile must retain dependencies still needed by another profile while leaving `~/.config/grid/`, `$XDG_STATE_HOME/grid/`, running `gmuxd` instances, and unrelated toolkit installs untouched.

Addressing these in `internal/releases/` and `cmd/shll/` (statelessly, deriving all profile state from `<shll-home>` symlinks and installed files per Constitution II) enables safe rollouts across headless servers, laptops, and mixed-version clients without waiting for a public `shllai/grid` release.

## What Changes

### 1. Candidate & Release Archive Contract (`src/internal/releases/grid.go`, `layout.go`, `extract.go`, `releases.go`)

Consume the SHL-170 dual-binary archive contract while preserving backward compatibility with older `grid`-only archives:

- **Archive naming**: `grid-{version}-{os}-{arch}.tar.gz` (leading `v` omitted in `{version}`, e.g. `grid-0.2.0-linux-amd64.tar.gz`) paired with `checksums.txt` (`sha256sum` format; fallback `SHA256SUMS`).
- **New / matched-pair archive entries** (from `shllai/grid` `scripts/package-archive.sh`):
  ```text
  grid
  gridd
  code-bridge/grid-code-bridge.vsix
  code-bridge/VERSION
  ```
  `ExtractTarGz` already preserves subdirectories (`code-bridge/`), so `<shll-home>/bin/gridd -> ../libexec/grid/current/gridd` resolves `<exe-dir>/code-bridge/` to `<shll-home>/libexec/grid/<ver>/code-bridge/` directly (matching `shllai/grid`'s `internal/codebridge.Embedded()` sibling lookup).
- **Legacy `grid`-only archive entries** (pre-PR #10, e.g. `v0.1.0`):
  ```text
  grid
  ```
- **Constants & specs in `src/internal/releases/grid.go`**:
  - Add `GriddBinaryName = "gridd"`, `GridDesktopName = "grid-desktop"`, `GridCodeBridgeDir = "code-bridge"`, `GridCodeBridgeVSIX = "code-bridge/grid-code-bridge.vsix"`, `GridCodeBridgeVersion = "code-bridge/VERSION"`.
  - Provide profile-scoped spec builders:
    - `GridClientSpec()`: requires root `grid`, symlinks ONLY `bin/grid -> ../libexec/grid/current/grid`. Extracts the full archive (tolerating optional `gridd` and `code-bridge/*` in new archives as well as legacy `grid`-only archives), chmods `gridd` `0755` if present in the archive, and never creates `bin/gridd`.
    - `GridServerSpec()`: requires BOTH `grid` and `gridd` at archive root, symlinks BOTH `bin/grid -> ../libexec/grid/current/grid` and `bin/gridd -> ../libexec/grid/current/gridd` (atomically aligned via the single `libexec/grid/current` symlink). Fails closed before swapping if `gridd` is absent (e.g., an older `grid`-only archive) or if `code-bridge/` is partially present (if `code-bridge/` exists, both `code-bridge/grid-code-bridge.vsix` and `code-bridge/VERSION` must exist as non-empty regular files).
    - `GridAutoSpec(requireGridd bool)` / optional-symlink support on `ToolSpec` (e.g., `OptionalBinaries []string` / `OptionalSymlinks []SymlinkSpec` on `releases.ToolSpec`): used by whole-suite `shll install` / `shll update` so new matched-pair archives automatically symlink BOTH `bin/grid` and `bin/gridd`, legacy `grid`-only archives still install `bin/grid` cleanly when `gridd` was not previously active, and an active `bin/gridd` forces `requireGridd = true` (failing closed rather than leaving `bin/gridd` dangling).
- **Stateless inspection helpers in `src/internal/releases/grid.go`**:
  - `GridInstalled(home) (string, bool)` — verifies `libexec/grid/current -> <ver>`, `libexec/grid/<ver>/grid` regular file, and `bin/grid` resolves via `os.SameFile` to `libexec/grid/<ver>/grid`.
  - `GriddInstalled(home) (string, bool)` — verifies `libexec/grid/current -> <ver>`, `libexec/grid/<ver>/gridd` regular file, `bin/gridd` resolves via `os.SameFile` to `libexec/grid/<ver>/gridd`, AND `bin/grid` resolves via `os.SameFile` to `libexec/grid/<ver>/grid` (proving the host pair is aligned on the exact same `<ver>`).
  - `GriddLinkPresent(home) bool` — reports whether `<home>/bin/gridd` exists (via `os.Lstat`, catching dangling or misaligned links so callers never silently drop or break an installed server).
  - `GridCodeBridgeInstalled(home, ver) bool` — reports whether both `code-bridge/grid-code-bridge.vsix` and `code-bridge/VERSION` exist as regular files under `<home>/libexec/grid/<ver>/`.
  - `LinkGriddAtCurrent(home) error` — for incremental `shll install gridd` when `libexec/grid/current` already holds a verified `<ver>` containing `gridd`, atomically links `bin/gridd -> ../libexec/grid/current/gridd` without disrupting the live `bin/grid` directory.
  - `RemoveManagedSymlink(home, tool, linkName) error` — removes a single `<home>/bin/<linkName>` symlink only if its target points into `libexec/<tool>/` (preserving foreign binaries and leaving `libexec/<tool>/` and sibling links intact, used by `shll uninstall gridd`).
- **Interrupted-swap hardening (`src/internal/releases/layout.go`)**:
  - In `AtomicSwap`: if `atomicSymlink(ver, curLink)` fails after moving an existing same-version `versionDir` to `backupDir`, restore `backupDir` back to `versionDir` before returning the error so the prior working install stays completely intact.
  - Never call `pruneOldVersions` until `current` and every required `bin/` symlink have been atomically renamed.
  - In `pruneOldVersions` (and a companion `pruneStaleTmpLinks(binDir, linkNames)`): clean up leftover `.staging-*`, `.replacing-*`, `.download-*` entries under `libexec/<tool>/` and stale `.tmp-<link>-*` files under `bin/` left behind by an interrupted swap.
  - Add an unexported/test-seam swap hook (`atomicSymlinkFn` or similar) in `internal/releases` so tests deterministically simulate interrupted swaps at every boundary (download, checksum, extract, dir rename, `current` flip, `bin/` symlink) and verify both preservation of stable executable paths (`bin/grid`, `bin/gridd`) and clean convergence on retry.

### 2. Independent `grid-desktop` Direct Installer (`src/internal/releases/grid_desktop.go`)

Install, inspect, update, and remove the packaged `Grid.app` (macOS) / Linux AppImage directly from `shllai/grid` release assets without requiring or installing a local `grid` CLI, `gridd`, `gmux`, or `tmux`:

- **Artifact contract**:
  - Release tag resolved via `LatestTag(ctx, GridRepo)` (or pinned `Tag`) — zero GitHub REST API quota.
  - Platform asset filename templates (omitting leading `v` in `{version}`, matching `shllai/grid/.github/workflows/release.yml` and `app/backend/internal/desktop/release.go`):
    - `darwin/arm64`: `grid-desktop-{version}-arm64.dmg`
    - `darwin/amd64`: `grid-desktop-{version}-x64.dmg`
    - `linux/amd64`: `grid-desktop-{version}-x86_64.AppImage`
    - `linux/arm64`: `grid-desktop-{version}-arm64.AppImage`
  - **Fail-closed SHA256 verification**: look up the desktop asset's SHA256 digest in `checksums.txt` (falling back to `SHA256SUMS` and `grid-desktop-checksums.txt`) from the same release download base URL. Missing or mismatched digests fail closed (`ErrMissingDigest` / `ErrChecksumMismatch`) before touching any install path.
- **Linux installation & stateless detection**:
  - Layout: `<shll-home>/libexec/grid-desktop/<ver>/grid-desktop.AppImage` (mode `0755`), `<shll-home>/libexec/grid-desktop/current -> <ver>`, and `<shll-home>/bin/grid-desktop -> ../libexec/grid-desktop/current/grid-desktop.AppImage`.
  - Uses the same `StagingDir` + `AtomicSwap` + `RemoveManagedTool` primitives for atomic upgrades and clean removal.
  - Graphical-display check: inspects `DISPLAY`, `WAYLAND_DISPLAY`, `XDG_CURRENT_DESKTOP` via an env func. On headless Linux:
    - `shll install grid --all` / `shll update grid --all` skips `grid-desktop` cleanly with a note (`note: grid-desktop skipped — requires a graphical display on Linux`), mirroring `rk-desktop`.
    - Explicit `shll install grid-desktop` fails fast with an actionable headless-Linux refusal message.
- **macOS installation & stateless detection**:
  - Target bundle path: `<desktop-dir>/Grid.app` (default `/Applications`, overridable via package test seam `SetDesktopDirForTest` for isolated tests).
  - Mounts verified DMG via `hdiutil attach -nobrowse -readonly -plist` (always detaching in `defer`), verifies `codesign --verify --deep --strict` on the mounted `Grid.app`, stages copy via `ditto` into a sibling temp dir, and atomically swaps `<desktop-dir>/Grid.app`.
  - All external commands execute via an injectable `DesktopRunner` seam (defaulting to `internal/proc.RunCaptured` with bounded timeouts — Constitution I).
  - Installed version derived statelessly from `<desktop-dir>/Grid.app/Contents/Info.plist` (`CFBundleShortVersionString`).
- **Removal (`RemoveGridDesktop`)**:
  - Linux: `RemoveManagedTool(home, GridDesktopName, []string{GridDesktopName})` + `RemoveEmptyManagedDirs(home)`.
  - macOS: removes `<desktop-dir>/Grid.app` (refusing/warning cleanly if not present).
  - Never touches `libexec/grid/`, `libexec/gmux/`, or `bin/{grid,gridd,gmux,gmuxd}`.

### 3. Independent Install Profiles across CLI Commands (`src/cmd/shll/tools.go`, `install.go`, `update.go`, `uninstall.go`, `direct.go`)

Keep the hardcoded 9-tool `Roster` (`hexokit`, `rk-desktop`, `grid`, `fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`) and `ManagedEngines` (`gmux`) intact. Define Grid profile constants and descriptors in `src/cmd/shll/tools.go`:

- `gridToolName = releases.GridBinaryName` (`"grid"`)
- `griddToolName = releases.GriddBinaryName` (`"gridd"`)
- `gridDesktopToolName = releases.GridDesktopName` (`"grid-desktop"`)
- `allFlag = "all"` (boolean flag on `install`, `update`, `uninstall`, and `doctor`, valid **only** when the positional target is `grid`; rejected with usage exit code `2` when used with no args or any non-`grid` target).

Update `resolveTargets` / `validTargets` to accept `gridd` and `grid-desktop` alongside `shll`, `Roster`, and `ManagedEngines`.

#### Command matrix

| Intent | Command | What it provisions / acts on | Must NOT touch / pull in |
|---|---|---|---|
| Standalone Grid CLI | `shll install grid` | `libexec/grid/<ver>/` + `bin/grid` (works with both new matched-pair and legacy `grid`-only archives; if `bin/gridd` is already installed, keeps pair aligned and preserves `gridd` + `gmux`) | `bin/gridd` (when absent), `tmux`, `gmux`, `grid-desktop`, unrelated toolkit tools |
| Headless Grid server | `shll install gridd` | Matched `bin/grid` + `bin/gridd` + `code-bridge/` (fails closed on legacy `grid`-only archive) + managed `gmux` (`bin/gmux`, `bin/gmuxd`, live-safe) | `tmux`, `grid-desktop`, desktop/frontend runtime, unrelated toolkit tools |
| Standalone desktop app | `shll install grid-desktop` | Packaged `Grid.app` (macOS) or `grid-desktop.AppImage` (Linux) | `grid`, `gridd`, `gmux`, `tmux`, unrelated toolkit tools |
| Full Grid workstation | `shll install grid --all` | Matched `grid` + `gridd` + `code-bridge/`, managed `gmux` (`gmux` + `gmuxd`), and `grid-desktop` (clean skip note on headless Linux) | `tmux`, unrelated HexoKit toolkit tools (`hexokit`, `fab-kit`, `wt`, etc.) |
| Full HexoKit suite (existing) | `shll install` | Whole 9-tool `Roster` + managed `tmux` + managed `gmux` + `rk-desktop` (exposes matched `grid` + `gridd` when archive ships `gridd`; degrades to `grid`-only on legacy archive unless `gridd` already active) | Preserves unrelated/existing server configs and live `gmuxd` processes |

- **Argument validation on `shll install` and `shll uninstall`**:
  - Zero args (without `--all`): whole-suite behavior (unchanged).
  - Grid profile args (`grid`, `gridd`, `grid-desktop`, or `grid --all`, or combinations of Grid profiles such as `grid grid-desktop`): profile-scoped behavior.
  - Any other positional arg (e.g. `shll install hop`, `shll uninstall hop`, `shll install foo`): rejected before any probe with an actionable error noting that bare `shll install`/`shll uninstall` manages the whole suite and Grid profiles accept `grid`, `gridd`, `grid-desktop`, or `grid --all`.
  - `--all` with zero args or any target other than `grid`: usage error (exit 2).
- **Update behavior (`shll update`)**:
  - `shll update grid`:
    - **Remove** the unconditional `if gridSelected && !gmuxSelected { pull in gmux }` block in `update.go` when `bin/gridd` is NOT installed!
    - When client-only (`!releases.GriddLinkPresent(home)`): updates/installs ONLY `grid` client (works with both new and legacy `grid`-only archives; does NOT pull in `gmux`, `tmux`, `gridd`, or `grid-desktop`; does NOT require a remote server upgrade).
    - When `bin/gridd` IS installed (`releases.GriddLinkPresent(home)`): keeps the host pair aligned — uses `GridServerSpec()` so BOTH `bin/grid` and `bin/gridd` swap atomically to the same version (failing closed if the archive lacks `gridd`), runs `grid update --post-swap` (falling back to `grid daemon restart --if-running`), and preserves host config (`~/.config/grid/`), state (`$XDG_STATE_HOME/grid/`), hooks, and live `gmuxd` processes!
  - `shll update gridd`: updates matched `grid` + `gridd` pair (`GridServerSpec()`, failing closed on legacy `grid`-only archive) AND managed `gmux` (live-safe: swaps symlinks atomically, never signals or kills running `gmuxd` processes), runs post-swap hook. Never pulls in `tmux` or `grid-desktop`.
  - `shll update grid-desktop`: updates ONLY `grid-desktop` (no `grid`, no `gridd`, no `gmux`, no `tmux`, no remote server upgrade).
  - `shll update grid --all`: updates matched `grid` + `gridd` pair, managed `gmux`, and `grid-desktop` (clean skip note on headless Linux).
  - `shll update` (no args): existing whole-suite update, using `GridAutoSpec(releases.GriddLinkPresent(home))` so matched-pair archives keep `grid`+`gridd` aligned and legacy archives degrade cleanly unless `gridd` is already installed.
- **Removal & dependency retention (`shll uninstall`)**:
  - All profile-scoped removals obey Toolkit Principles №1 & №5: print removal plan + pre-removal hints, support `--dry-run`, require confirmation (`Proceed? [y/N]`) on TTY or `--yes`/`-y`, and refuse on non-TTY stdin without `--yes`.
  - `shll uninstall grid`:
    - When `releases.GriddLinkPresent(home)` is true: **retain `grid`** (do not delete `bin/grid` or `libexec/grid/`), print an explicit note (`note: retained grid — still required by gridd; run 'shll uninstall gridd' first or 'shll uninstall grid --all'`), and exit 0 with nothing removed.
    - When `gridd` is NOT installed: remove `bin/grid` and `libexec/grid/`. Retain `grid-desktop`, `gmux`, unrelated toolkit tools, `~/.config/grid/`, and `$XDG_STATE_HOME/grid/`.
  - `shll uninstall gridd`:
    - Print `Before removal, run 'grid daemon stop' if you want to stop the Grid daemon.` hint.
    - Remove `bin/gridd` symlink via `releases.RemoveManagedSymlink(home, "grid", "gridd")`.
    - **Retain `bin/grid` and `libexec/grid/`** with a clear note (`note: retained grid CLI — run 'shll uninstall grid' to remove it, or 'shll uninstall grid --all' to remove all Grid components`) so incremental `grid` + `gridd` installs never break the standalone client.
    - **Dependency-aware `gmux` removal**: remove managed `gmux` (`libexec/gmux/`, `bin/gmux`, `bin/gmuxd`) ONLY when no unrelated whole-suite toolkit tool is installed (e.g., `hexokit` is not direct-installed under `<home>/libexec/hexokit`); when whole-suite tools are present, retain `gmux` with a clear note (`note: retained gmux — still used by the installed toolkit suite`). Never signal or kill running `gmuxd` processes.
    - Never touch `grid-desktop`, `tmux`, `~/.config/grid/`, or `$XDG_STATE_HOME/grid/`.
  - `shll uninstall grid-desktop`:
    - Remove ONLY `grid-desktop` via `releases.RemoveGridDesktop`. Never touch `grid`, `gridd`, `gmux`, `tmux`, or unrelated toolkit tools.
  - `shll uninstall grid --all`:
    - Remove `grid-desktop` (if installed), `bin/gridd`, `bin/grid`, `libexec/grid/`, and managed `gmux` (subject to the same whole-suite retention guard when unrelated toolkit tools are installed). Preserve `~/.config/grid/`, `$XDG_STATE_HOME/grid/`, running `gmuxd` processes, `tmux`, and unrelated toolkit tools.
  - `shll uninstall` (no args): existing whole-suite removal, extended to include `gridd` in `grid`'s symlink cleanup list (`[]string{"grid", "gridd"}`) and remove managed `grid-desktop` when present under `<home>/libexec/grid-desktop`.
- **Post-install setup behavior for Grid profiles**:
  - `shll install grid`, `shll install gridd`, `shll install grid-desktop`, `shll install grid --all` honor `--no-shell-setup`, `--no-agent-setup`, `--dry-run`, and `--no-trust` (no-op). Shell setup runs when wiring is needed (unless `--no-shell-setup`), while agent setup runs only when relevant or opted in without pulling in HexoKit tools.

### 4. Inspection Surfaces (`src/cmd/shll/direct.go`, `doctor.go`, `version.go`, `check_updates.go`)

- **Extended `gridStatus` & `probeGridStatus(ctx, home)` (`direct.go`)**:
  - Inspect `grid` (`Installed`, `Managed`, `LinkValid`, `VersionOK`, `Version`, `ManagedVersion`, `ShadowedBy`) AND `gridd` (`GriddPresent`, `GriddManaged`, `GriddLinkValid`, `GriddVersionOK`, `GriddVersion`, `GriddAligned`, `GriddShadowedBy`, `CodeBridgePresent`).
  - Add `gridDesktopStatus` & `probeGridDesktopStatus(ctx, env, home)` inspecting Linux `libexec/grid-desktop/current` + `bin/grid-desktop` or macOS `Grid.app/Contents/Info.plist`.
- **`shll doctor [target...]` (`doctor.go`)**:
  - Bare `shll doctor` (no args): preserves existing whole-suite row set (`shll`, 9 `Roster` tools, `tmux`, `gmux`). Enriches `evaluateGrid` so when `bin/gridd` is present, it verifies `gridd` resolves to the exact same `libexec/grid/<ver>/gridd` (`GriddAligned`), `gridd --version` succeeds, `code-bridge/` assets are intact when present, and `gridd` is not shadowed on `PATH` (reporting `FAIL` on dangling/misaligned/broken `gridd`, `WARN` on `gridd` PATH shadow collision).
  - Profile-scoped `shll doctor`:
    - `shll doctor grid`: inspects `grid` row only (exits 0 on a healthy standalone client without `gridd`, `gmux`, or `tmux`).
    - `shll doctor gridd`: inspects `grid`, `gridd` (dedicated row verifying `GriddManaged`, `GriddAligned`, `GriddVersionOK`, `CodeBridgePresent`, `GriddShadowedBy`), and `gmux` (`gmux` + `gmuxd`) — exits 0 on a healthy headless server without `tmux` or `grid-desktop`!
    - `shll doctor grid-desktop`: inspects `grid-desktop` row only — exits 0 on a healthy packaged app without `grid`, `gridd`, `gmux`, or `tmux`!
    - `shll doctor grid --all`: inspects `grid`, `gridd`, `gmux`, and `grid-desktop`!
  - Works identically in aligned text and `--json` modes (any additive fields on `doctorResult` use `omitempty` per Toolkit Principle №2).
- **`shll version` (`version.go`)**:
  - Prints `gridd` and `grid-desktop` rows alongside `shll`, `Roster`, and `gmux` (showing `not installed` when absent).
- **`shll check-updates` (`check_updates.go`)**:
  - Preserves existing check-updates behavior for `grid` and `gmux`; when `gridd` is installed and misaligned or broken, treats managed `grid` as needing repair/update.

### 5. Documentation, Standards & Embedded Skill

- **`docs/site/standards/install-composition.md`** (and synced copy `src/cmd/shll/standards/install-composition.md` via `scripts/sync-standards.sh`):
  - Document the Grid candidate & release archive contract (`grid-{version}-{os}-{arch}.tar.gz` with `grid`, `gridd`, `code-bridge/grid-code-bridge.vsix`, `code-bridge/VERSION`, `checksums.txt`; legacy `grid`-only archive compatibility; `grid-desktop-{version}-{arch}.{dmg,AppImage}` + checksums).
  - Document the four independent Grid install profiles (`shll install grid`, `shll install gridd`, `shll install grid-desktop`, `shll install grid --all`) and matching `update`, `uninstall`, and `doctor` profile invocations, dependency retention rules, and live-`gmuxd` safety.
- **`src/cmd/shll/skill/skill.md`** and **`src/cmd/shll/root.go`**:
  - Update concise command summaries to advertise the four Grid install/update/uninstall/doctor profiles.

### 6. Isolated Fixture Tests & PR Evidence

- **Candidate & legacy archive fixture suites** (`src/internal/releases/grid_test.go`, `src/internal/releases/grid_desktop_test.go`, `src/cmd/shll/grid_profiles_test.go`, `src/cmd/shll/grid_gmux_test.go`):
  - Build offline `httptest.Server` fixtures matching SHL-170's exact archive layout (`grid`, `gridd`, `code-bridge/grid-code-bridge.vsix`, `code-bridge/VERSION`, `checksums.txt`), older `grid`-only archives (`grid`, `checksums.txt`), `gmux` (`gmux`, `gmuxd`, `checksums.txt`), and `grid-desktop` (`.AppImage` and `.dmg` + mocked macOS `hdiutil`/`codesign`/`ditto` runner) inside `t.TempDir()` / `SHLL_HOME`.
  - Exercise:
    1. All 4 clean installs (`grid`, `gridd`, `grid-desktop`, `grid --all`) and strict dependency boundaries (no `tmux`/`gmux`/`gridd` in client profiles; no `tmux`/`grid-desktop` in `gridd`; no unrelated toolkit tools in any Grid profile).
    2. Incremental combinations (`grid` → `gridd`, `grid` → `grid-desktop`, `grid-desktop` → `grid`, `gridd` → `grid-desktop`, `grid` → `grid --all`, coexistence with unrelated toolkit installs).
    3. Updates across old (`grid`-only) and new (matched-pair) archives: standalone client updates without remote upgrade or `gmux`/`gridd`; server pair updates keep `grid`+`gridd` aligned, preserve `~/.config/grid/`, `$XDG_STATE_HOME/grid/`, post-swap hooks, and live running `gmuxd` PIDs; legacy `grid`-only archive fails closed when `gridd` is active.
    4. Interrupted swaps (network error, checksum mismatch, missing `gridd`, injected mid-swap rename/symlink error, leftover `.staging-*`/`.tmp-*` files) verifying stable `bin/grid` and `bin/gridd` paths remain runnable and retry converges.
    5. Inspection (`shll doctor` bare & profile-scoped text + `--json`, `shll version`, `shll check-updates`) across healthy, missing, dangling, misaligned, and PATH-shadowed scenarios.
    6. Removal (`shll uninstall` bare & profile-scoped, `--dry-run`, `--yes`, non-TTY refusal) verifying dependency retention and zero impact on config/state/live `gmuxd`/unrelated tools.
- **PR Evidence**:
  - Add a `docs/demos/grid-profiles.demo` command list and capture `just demo grid-profiles --before` (plus `just demo standards --before` since `docs/site/standards/install-composition.md` changes), keeping live workspaces untouched.

## Affected Memory

- `internal/releases`: (modify) Document matched-pair `GridClientSpec`/`GridServerSpec`/`GridAutoSpec`, `GriddInstalled`/`GridCodeBridgeInstalled`/`RemoveManagedSymlink`, interrupted-swap rollback & stale temp cleanup, and the new `grid-desktop` direct installer (`grid_desktop.go`).
- `cli/commands`: (modify) Document Grid profile descriptors (`grid`, `gridd`, `grid-desktop`, `--all`), updated `resolveTargets`/`validTargets`, and `root.go` help summary.
- `cli/install`: (modify) Document independent Grid install profiles (`grid`, `gridd`, `grid-desktop`, `grid --all`), whole-suite matched-pair auto-adoption, and updated argument/flag validation.
- `cli/update`: (modify) Document client-only `shll update grid` decoupling from `gmux`, matched-pair alignment when `gridd` is installed, `shll update gridd` / `grid-desktop` / `grid --all`, and legacy `grid`-only archive fail-closed behavior.
- `cli/uninstall`: (modify) Document profile-scoped removal (`grid`, `gridd`, `grid-desktop`, `grid --all`), dependency retention rules (`grid` retained while `gridd` installed; `grid` retained on `uninstall gridd`; `gmux` retained when whole-suite needs it), and `gridd`/`grid-desktop` whole-suite cleanup.
- `cli/doctor`: (modify) Document `gridd` pair-alignment & `code-bridge/` inspection on `grid` row, `grid-desktop` inspection, and profile-scoped `shll doctor [grid|gridd|grid-desktop]` + `grid --all`.
- `cli/version`: (modify) Document `gridd` and `grid-desktop` rows in `shll version`.
- `cli/standards-content`: (modify) Document updates to `install-composition.md` (Grid archive contract and independent install profiles).
- `cli/skill`: (modify) Document updated `shll` self-skill summary for Grid install/update/uninstall/doctor profiles.

## Impact

- **Go packages modified**:
  - `src/internal/releases/`: `grid.go`, `grid_test.go`, `grid_desktop.go` *(new)*, `grid_desktop_test.go` *(new)*, `layout.go`, `layout_test.go`, `releases.go`, `extract.go`.
  - `src/cmd/shll/`: `tools.go`, `tools_test.go`, `direct.go`, `install.go`, `install_test.go`, `update.go`, `update_test.go`, `uninstall.go`, `uninstall_test.go`, `doctor.go`, `doctor_test.go`, `version.go`, `version_test.go`, `check_updates.go`, `root.go`, `grid_gmux_test.go`, `grid_profiles_test.go` *(new)*, `skill/skill.md`, `standards/install-composition.md`.
- **Docs & demos**:
  - `docs/site/standards/install-composition.md` (canonical standard, synced to `src/cmd/shll/standards/` via `scripts/sync-standards.sh`).
  - `docs/demos/grid-profiles.demo` *(new)* and `scripts/demo.sh` (add `gridd` to `FAKE_TOOLS` if needed for demo transcripts).
- **Dependencies**: Zero new Go module dependencies (pure stdlib + existing `cobra` + `internal/proc`).
- **Constitution & Standards constraints**:
  - All subprocess execution routed through `internal/proc` with context timeouts (Constitution I).
  - Zero `net/http` imports in `src/cmd/shll/` (`TestCmdShllNoNetHTTP`).
  - Zero database or state files; all profile state derived statelessly from disk (Constitution II).
  - `TestStandardsEmbedMatchesCanonical` and `help-dump` contract tests must pass.
  - Cross-platform builds on `darwin/{amd64,arm64}` and `linux/{amd64,arm64}`.

## Open Questions

- Upstream `shllai/grid` `.github/workflows/release.yml` currently generates `checksums.txt` only for `grid-*.tar.gz`, while uploading `grid-desktop-*.{dmg,AppImage}` separately. Candidate fixtures in `shll-cli` will include desktop asset digests in `checksums.txt` (or `grid-desktop-checksums.txt`) so `shll` enforces fail-closed SHA256 verification; downstream `shllai/grid` release packaging should append desktop asset checksums to `checksums.txt` (or `grid-desktop-checksums.txt`) before public release — record this explicitly in the PR handoff.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use the proposed profile spellings (`shll install`/`update`/`uninstall`/`doctor` with `grid`, `gridd`, `grid-desktop`, and `grid --all`) while preserving bare no-arg whole-suite behavior | Explicitly proposed in the SHL-176 issue brief and consistent with `shll` cobra target conventions; `--all` is restricted to `grid` (exit 2 otherwise) so bare commands stay unambiguous | S:85 R:85 A:85 D:85 |
| 2 | Certain | Derive all installed profile state statelessly from `<shll-home>` symlinks/directories (`bin/{grid,gridd,grid-desktop}`, `libexec/{grid,gmux,grid-desktop}/current`) and macOS `Grid.app/Contents/Info.plist` | Constitution Principle II prohibits state files or databases; symlinks into `libexec/grid/current` also make `grid`+`gridd` host-pair version alignment atomic by construction | S:80 R:85 A:95 D:90 |
| 3 | Confident | On `shll uninstall gridd`, remove `bin/gridd` and remove `gmux` only when no unrelated whole-suite tools are installed, while retaining `bin/grid` with a clear note; on `shll uninstall grid`, retain `grid` if `gridd` is installed; `shll uninstall grid --all` removes all Grid components | Without a state database, `install gridd` and `install grid`+`install gridd` produce identical on-disk layouts; conservative retention on `uninstall gridd` guarantees incremental combinations never break an existing `grid` client while `uninstall grid --all` provides clean full removal | S:70 R:75 A:70 D:65 |
| 4 | Confident | Enforce fail-closed SHA256 verification for `grid-desktop` via `checksums.txt` / `SHA256SUMS` / `grid-desktop-checksums.txt` using `/releases/latest` redirects (zero GitHub REST API quota) | Matches `internal/releases` security model and avoids API rate limits; candidate fixtures supply checksums and the PR handoff notes that `shllai/grid` release CI should publish desktop digests alongside tarballs | S:55 R:75 A:65 D:60 |
| 5 | Confident | Place Linux `grid-desktop` under `<shll-home>/libexec/grid-desktop/<ver>/grid-desktop.AppImage` + `<shll-home>/bin/grid-desktop`, and macOS `Grid.app` under `/Applications` (with test seam and mocked `hdiutil`/`codesign`/`ditto` via `internal/proc`) | Installs without requiring a local `grid` CLI, daemon, `sudo`, or FUSE extraction; conforms to `SHLL_HOME` isolation and Constitution I/II while remaining fully unit-testable on Linux CI | S:60 R:70 A:65 D:55 |
| 6 | Confident | Keep the 9-tool `Roster` unchanged and model `gridd` and `grid-desktop` as Grid profile descriptors outside `Roster` | Preserves `TestRosterOrder`, `shll list`, `shll setup agent` skill roster, and unrelated toolkit installations while allowing `install`, `update`, `uninstall`, `doctor`, and `version` to support every Grid profile cleanly | S:75 R:80 A:85 D:75 |
| 7 | Confident | Whole-suite `shll install` / `shll update` auto-links `bin/gridd` when the resolved archive contains `gridd` and degrades cleanly to `grid`-only on legacy archives (failing closed only if `bin/gridd` was already active) | Preserves full backward compatibility with currently published `v0.1.x` `grid`-only releases while automatically adopting matched pairs once dual-binary releases ship, never breaking an active `gridd` install | S:75 R:80 A:80 D:75 |
| 8 | Confident | Add `gridd` and `grid-desktop` rows to `shll version` and add profile-scoped `shll doctor [grid/gridd/grid-desktop]` + `grid --all` while keeping bare `shll doctor` backward-compatible | Provides exit-0 inspection for every standalone profile (client, headless server, desktop, workstation) and complete bug-report visibility in `shll version` without breaking existing whole-suite `doctor` consumers | S:70 R:80 A:80 D:70 |

8 assumptions (2 certain, 6 confident, 0 tentative, 0 unresolved).
