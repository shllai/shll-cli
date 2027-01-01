---
type: memory
description: "`shll uninstall` — Brew-free removal of the whole toolkit or independent Grid profiles (`grid`, `gridd`, `grid-desktop`, `grid --all`) with stateless dependency retention, legacy `sahil87/tap/*` cleanup when `brew` is present, and confirmation/dry-run."
---
# cli/uninstall

`shll uninstall [grid|gridd|grid-desktop]` removes either the HexoKit toolkit as a whole or an independent Grid profile:

- **Whole-suite (`shll uninstall`)**: removes direct-installed roster tools (including `grid` + `bin/gridd`), `hexokit-tmux` (the managed tmux), managed `gmux` (`gmux`, `gmuxd`), managed `grid-desktop` on both macOS (`/Applications/Grid.app`) and Linux (`<shll-home>/libexec/grid-desktop/`), `shll` itself, and any remaining legacy `sahil87/tap/*` Homebrew formulas when `brew` is present.
- **Independent Grid profiles** (`--dry-run`, `--yes`/`-y`, `--all`, and non-TTY confirmation guard):
  - `shll uninstall grid`: removes `bin/grid` and `libexec/grid/` when `gridd` is absent; retains `grid` with `retainedGridNote` when `releases.GriddLinkPresent(home)` is true.
  - `shll uninstall gridd`: removes only the `bin/gridd` symlink via `releases.RemoveManagedSymlink(home, "grid", "gridd")`, retains `bin/grid` and `libexec/grid/` with `retainedGridCLINote` (gated on `griddPresent`, so absent `gridd` prints `Nothing to uninstall.`), and removes managed `gmux` only when `hasWholeSuiteToolsForGmux(home)` is false (retaining `gmux` with `retainedGmuxNote` when unrelated whole-suite tools are installed).
  - `shll uninstall grid-desktop`: removes only `grid-desktop` via `releases.RemoveGridDesktop`.
  - `shll uninstall grid --all`: removes `grid-desktop`, `bin/gridd`, `bin/grid`, `libexec/grid/`, and managed `gmux` (subject to the same `hasWholeSuiteToolsForGmux` retention check).

Legacy `hexomux` / `hexokit-grid` installs, user config (`~/.config/grid/`), state (`$XDG_STATE_HOME/grid/`), running `gmuxd` processes, and foreign files in `bin/` are never removed or signaled.

Source: `src/cmd/shll/uninstall.go`, removal helpers in `src/internal/releases/layout.go` and `grid_desktop.go`, and legacy Homebrew inventory helpers in `src/cmd/shll/brew.go`.

## Inventory and removal order

- `parseGridProfileArgs("uninstall", opts.all, args)` rejects `--all` without `grid` alone as usage exit `2` and fails fast on non-Grid positional arguments with `uninstallToolNamesRejected` (`errSilent`, exit 1).
- Resolves `<shll-home>` via `releases.ManagedHome()`. Whole-suite collects direct targets (`collectDirectUninstallTargets`) in reverse [toolkit order](/cli/commands.md#the-toolkit-order) (`directUninstallTarget`): `hexokit`, `hexokit-tmux` (`libexec/tmux`, `bin/tmux`), `grid-desktop` (via `releases.GridDesktopInstalled(home)` covering macOS `/Applications/Grid.app` and Linux `$SHLL_HOME`, plus partial Linux `ToolLibexecDir` fallback, with `isDesktop: true` and `previewCmd`), `grid` (cleaning `bin/grid` and `bin/gridd`), `gmux` (`bin/gmux`, `bin/gmuxd`), `hop`, `tu`, `idea`, `wt`, `gig`, `fab-kit`, then `shll` itself (checking both `libexec/<tool>` and `<home>/bin/shll`). Profile mode delegates `sel.gridDesktop` to the same `directUninstallTarget(home, gridDesktopTool)` helper in `runGridProfileUninstall`.
- Queries `installedTapFormulae(ctx, suiteFormulae())`, which runs a single quiet `checkLegacyBrewTap(ctx)` (`brew tap` via `proc.RunCapturedEnv` with `HOMEBREW_NO_AUTO_UPDATE=1`) before any per-formula probe: absent `brew` (`proc.ErrNotFound`) or an untapped `sahil87/tap` returns an empty inventory with zero `brew list` calls; when `sahil87/tap` is tapped, collects remaining `sahil87/tap/*` formulas in reverse `Roster` order with `shllFormula` last; the `hexokit-desktop` guidance line and the "not installed" lines follow the same reversed walk. In a mixed Homebrew and direct install, the direct targets (a direct `shll` included) are removed before the `brew uninstall` call, so the combined sequence is not strictly reverse. Unreadable Homebrew inventory (`brew tap` or `brew list` failure) aborts before any removal (`errSilent`, exit 1). (371o)
- `hexokit-desktop` is skipped with separate guidance (`Quit the desktop app first. On Linux, run 'hexokit desktop uninstall' before removing the suite. On macOS, move HexoKit.app to the Trash.`).
- When zero direct or Homebrew targets exist, prints `Nothing to uninstall.` and exits 0.

## Preview, confirmation, execution & verification

- `--dry-run` prints the removal preview (`remove <libexec>/<tool>` rows for direct targets and `brew uninstall <formulas...>` when Homebrew targets exist) and exits 0 without prompting or deleting.
- Live runs print `The following will be uninstalled:`, optional pre-removal hints (`hexokit daemon stop` when `hexokit` is targeted, `grid daemon stop` (`gridDaemonStopHint`) when `grid` or `gridd` is targeted, `shll setup shell --uninstall` when `shll` or any shell-init tool is targeted, and `shll setup agent --uninstall` (`agentUnwireHint`) when `shll` or `hexokit` is targeted), and `Proceed? [y/N] ` unless `--yes` is set (non-TTY stdin without `--yes` refuses with exit 1; declined answers print `Aborted — nothing was uninstalled.` and exit 0).
- Direct targets execute via `removeDirectTarget`: `releases.RemoveGridDesktop` for `isDesktop`, `releases.RemoveManagedSymlink` for `symlinkOnly` (`gridd`), and `releases.RemoveManagedTool` for full managed targets (plus any regular-file bootstrap `bin/shll`), followed by `releases.RemoveEmptyManagedDirs`.
- Legacy Homebrew targets (when present) run in one `brew uninstall <formulas...>` call (with `HOMEBREW_NO_AUTO_UPDATE=1`) and are verified afterward via `installedTapFormulae` (reporting retained kegs or failures to stderr). (371o)
- On success, prints `printSummaryTail` and, when `shll` was removed, prints the reinstall command (`curl -fsSL https://shll.ai/install | sh`) and manual rc-block removal instructions.

## Design Decisions

### Stateless On-Disk Profile Derivation and Conservative Uninstall Retention

**Decision**: Derive all installed Grid profiles exclusively from on-disk symlinks and bundle paths (`bin/grid`, `bin/gridd`, `libexec/grid/current`, `libexec/gmux/current`, `libexec/grid-desktop/current` or macOS `Grid.app/Contents/Info.plist`), retain `bin/grid` when `shll uninstall gridd` runs, retain `grid` when `shll uninstall grid` runs while `gridd` is active, and remove `gmux` on `shll uninstall gridd` / `grid --all` only when no unrelated whole-suite tool is installed (`hasWholeSuiteToolsForGmux`).
**Why**: Satisfies Constitution II (no database, no state file), makes `grid` + `gridd` host-pair alignment atomic via the single `libexec/grid/current` symlink, and guarantees incremental profile combinations (`grid` + `gridd` → `uninstall gridd`) preserve remaining profiles while `shll uninstall grid --all` provides clean full removal.
**Rejected**: Writing a `.profiles.json` state file (violates Constitution II and introduces state drift) or deleting `bin/grid` unconditionally on `uninstall gridd` (breaks standalone `grid` clients installed prior to `gridd`).
*Introduced by*: 261230-okoh-grid-gridd-install-profiles

## Cross-references

- Layout removal helpers: [`internal/releases`](/internal/releases.md).
- Toolkit order and `suiteFormulae`: [`cli/commands`](/cli/commands.md).
- Reinstall bootstrap: [`ci/install-bootstrap`](/ci/install-bootstrap.md).
