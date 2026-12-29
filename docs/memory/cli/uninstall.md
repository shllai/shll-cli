---
type: memory
description: "`shll uninstall [hexokit-grid]` — Brew-free removal of direct-installed tools (`libexec/` + `bin/` + managed `tmux`/`hexomux`/`hexokit-grid` + `shll`), isolated targeted `hexokit-grid` (`xk-grid`) canary removal, legacy `sahil87/tap/*` cleanup when `brew` is present, and confirmation/dry-run."
---
# cli/uninstall

`shll uninstall [hexokit-grid]` removes the HexoKit toolkit as a whole (bare invocation) or removes only the opt-in `hexokit-grid` (`xk-grid`) canary when targeted. Whole-suite removal deletes direct-installed roster tools, managed `tmux`, managed `hexomux` (`hexomux`, `hexomuxd`), any installed `hexokit-grid` canary under `<shll-home>`, `shll` itself, and any remaining legacy `sahil87/tap/*` Homebrew formulas when `brew` is present. Accepts `--yes` (`-y`) and `--dry-run`. (i8rm)

Source: `src/cmd/shll/uninstall.go`, removal helpers in `src/internal/releases/layout.go`, and legacy Homebrew inventory helpers in `src/cmd/shll/brew.go`.

## Inventory and removal order

- Non-canary positional arguments (including mixed `hexokit-grid hop`) fail before any probe with `shll uninstall: tool names are no longer accepted — the toolkit is removed as a whole; run 'shll uninstall'` (`errSilent`, exit 1). When every positional argument matches a `CanaryRoster` entry via `resolveCanaryTargets` (`hexokit-grid` or `xk-grid`, deduplicated), execution branches to `runCanaryUninstall` (below). (i8rm)
- Resolves `<shll-home>` via `releases.ManagedHome()`. Collects direct targets (`collectDirectUninstallTargets`) in reverse `Roster` order, followed by `CanaryRoster` (`collectDirectCanaryTarget` for `hexokit-grid`), managed `tmux`, managed `hexomux` (removing `libexec/hexomux/` and both `bin/hexomux` and `bin/hexomuxd` symlinks via `releases.RemoveManagedTool`), and `shll` itself (checking both `libexec/<tool>` and `<home>/bin/shll`). (3bbb, i8rm)
- Queries `installedTapFormulae(ctx, suiteFormulae())`, which runs a single quiet `checkLegacyBrewTap(ctx)` (`brew tap` via `proc.RunCapturedEnv` with `HOMEBREW_NO_AUTO_UPDATE=1`) before any per-formula probe: absent `brew` (`proc.ErrNotFound`) or an untapped `sahil87/tap` returns an empty inventory with zero `brew list` calls; when `sahil87/tap` is tapped, collects remaining `sahil87/tap/*` formulas in reverse roster order with `shllFormula` last. Unreadable Homebrew inventory (`brew tap` or `brew list` failure) aborts before any removal (`errSilent`, exit 1). (371o)
- `rk-desktop` is skipped with separate guidance (`Quit the desktop app first. On Linux, run 'rk desktop uninstall' before removing the suite. On macOS, move HexoKit.app to the Trash.`).
- When zero direct or Homebrew targets exist, prints `Nothing to uninstall.` and exits 0.

## Preview, confirmation, execution & verification

- `--dry-run` prints the removal preview (`remove <libexec>/<tool>` rows for direct targets and `brew uninstall <formulas...>` when Homebrew targets exist) and exits 0 without prompting or deleting.
- Live runs print `The following will be uninstalled:`, optional pre-removal hints (`hexokit daemon stop` when `hexokit` is targeted, `hexokit-grid daemon stop` and `HexoKit Grid.app` / `xk-grid desktop uninstall` desktop-shell guidance when `hexokit-grid` is targeted, `shll setup shell --uninstall` when `shll` or any shell-init tool is targeted, and `shll setup agent --uninstall` (`agentUnwireHint`) when `shll` or `hexokit` is targeted), and `Proceed? [y/N] ` unless `--yes` is set (non-TTY stdin without `--yes` refuses with exit 1; declined answers print `Aborted — nothing was uninstalled.` and exit 0). (i8rm)
- Direct targets are removed via `releases.RemoveManagedTool` (removing only `bin/` symlinks targeting `libexec/<tool>/`, then `libexec/<tool>/`, plus any regular-file bootstrap `bin/shll`), followed by `releases.RemoveEmptyManagedDirs`.
- Legacy Homebrew targets (when present) run in one `brew uninstall <formulas...>` call (with `HOMEBREW_NO_AUTO_UPDATE=1`) and are verified afterward via `installedTapFormulae` (reporting retained kegs or failures to stderr). (371o)
- On success, prints `printSummaryTail` and, when `shll` was removed, prints the reinstall command (`curl -fsSL https://shll.ai/install | sh`) and manual rc-block removal instructions.

## Targeted canary removal (`shll uninstall hexokit-grid`)

`runCanaryUninstall(stdin, stdout, stderr, dryRun, yes, canaryTools)` removes only the `hexokit-grid` canary (`libexec/hexokit-grid/`, `bin/hexokit-grid`, `bin/xk-grid`) without invoking `brew` or touching stable `hexokit`, `hexomux`, `tmux`, other roster tools, or `shll`:

- Collects installed or partial canary targets under `<shll-home>` via `collectDirectCanaryTarget` (checking `InstalledVersion`, `ToolLibexecDir`, or symlinks in `bin/` pointing into `libexec/hexokit-grid/`).
- Prints `Nothing to uninstall.` and exits 0 when `hexokit-grid` is absent under `<shll-home>`.
- Honors `--dry-run`, `--yes` / `-y`, and the interactive/non-TTY confirmation gate.
- Prints `hexokitGridDaemonStopHint` and `hexokitGridDesktopHint` (`xk-grid desktop uninstall` / `HexoKit Grid.app`) while omitting `shllFarewellMsg`, `shellUnwireHint`, and `agentUnwireHint`. (i8rm)

## Cross-references

- Layout removal helpers: [`internal/releases`](/internal/releases.md).
- Roster order and `suiteFormulae`: [`cli/commands`](/cli/commands.md).
- Reinstall bootstrap: [`ci/install-bootstrap`](/ci/install-bootstrap.md).
