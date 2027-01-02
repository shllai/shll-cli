# shll skill

The agent skill bundle for **shll** — the meta-CLI that installs, updates, wires, and inspects the [HexoKit toolkit](https://hexokit.com/toolkit/) (`fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`, `gmux`, `grid`, `grid-desktop`, `hexokit`, `hexokit-desktop`, plus managed `hexokit-tmux`). shll is stateless and composes each tool's own CLI; it never replaces them.

## When to use shll

Reach for shll when the task spans the *whole toolkit* rather than one tool:

- Get a machine from bare to a fully installed, shell-wired toolkit.
- Upgrade everything, or check what an upgrade would bring.
- Ask "is the toolkit healthy?" or "which versions am I running?"
- Discover the toolkit: list the tools, read a tool's own skill bundle, or wire agent harnesses with toolkit context.

For a single tool's own operations (`wt` worktrees, `hop` jumping, `fab` workflows), drive that tool directly and load `shll skill <tool>` first.

## Capabilities map

One line each, keyed to the subcommand:

- `shll install [grid|gridd|grid-desktop]` — install or repair the whole roster (including `gmux`, `grid` + auto-linked `gridd` when shipped, and `grid-desktop` on macOS/graphical Linux) directly from GitHub Releases (parallel, fail-closed SHA256 verification into `${XDG_DATA_HOME:-$HOME/.local/share}/shll/`, zero Homebrew/sudo), provision `hexokit-tmux` (the custom `shllai/tmux` build), preserve Grid-managed pinned `gmux` + `gmuxd` pairs untouched, delegate `hexokit-desktop` to `hexokit desktop install`, skip both desktop apps cleanly with a note on headless Linux, and run shell + agent setup. Or install an isolated Grid profile: `grid` (CLI only), `gridd` (headless server + matched `grid` + `gmux`, no `tmux`/`grid-desktop`), `grid-desktop` (packaged app only), or `grid --all` (full Grid workstation). `--dry-run`, `--no-shell-setup`, `--no-agent-setup`, `--no-trust` (no-op).
- `shll update [tool...]` — resolve latest GitHub Releases in parallel (`/releases/latest` redirects), SHA256-verify and atomically swap binaries + managed `shllai/tmux`, live-safe standalone `shllai/gmux`, and `grid-desktop` (skipped cleanly on headless Linux in whole-suite runs), self-reexec after upgrading shll, install missing tools, run post-swap hooks (`hexokit update --post-swap`, `grid update --post-swap`), clean up legacy Homebrew formulas, and rerun `shll setup agent --yes` when skills are placed. Direct `shll update gmux`, delegated `gmux update`, and bulk `shll update` share `gmux`'s standalone ownership rules and leave Grid-managed pinned `gmux` + `gmuxd` pairs untouched (including when Grid shadows standalone `gmux` on `PATH`). Client-only `shll update grid` stays isolated from `gmux`/`gridd` (keeping `gridd` aligned if active); `gridd`, `grid-desktop`, and `grid --all` update their respective profiles. `--dry-run`, `--allow-major`, `--setup`.
- `shll check-updates` — read-only "is anything outdated?" check: installed vs latest for shll + every roster tool (including `gmux`, `grid`, and `grid-desktop`) + managed `hexokit-tmux`. `--source released` (default, shll.ai versions manifest with notify policy) or `--source github` (release tags); `--json` for the machine contract. Never updates.
- `shll uninstall [grid|gridd|grid-desktop]` — remove the whole managed toolkit (including `gmux`, `grid-desktop` on macOS `/Applications/Grid.app` and Linux, plus any legacy `sahil87/tap/*` Homebrew formulas), or remove a Grid profile (`grid`, `gridd`, `grid-desktop`, `grid --all`) with stateless dependency retention (`grid` retained while `gridd` active; `gridd` removal retains `grid` CLI and retains `gmux` when whole-suite tools need it). Requires confirmation or `--yes`; `--dry-run` previews. Quit `Grid.app` and the HexoKit desktop app first (HexoKit desktop is managed separately — Linux: `hexokit desktop uninstall`; macOS: move `HexoKit.app` to the Trash).
- `shll changelog [tool[@old..new]...]` — GitHub release notes; no range = installed→latest ("what would an update bring?"). Supports every roster tool (including `gmux` and `grid`), `gridd`, and `shll`.
- `shll shell-init <shell>` — emit one eval-safe shell-init blob composing every installed tool's shell-init. Stdout is meant to be `eval`'d.
- `shll setup` — wire this machine: both halves (shell integration, then agent harnesses), idempotent. `--yes` forwards to the hexokit delegation.
- `shll setup shell [shell]` — maintain the 1-line `# >>> shll path >>>` login-PATH block (`.zshenv` / `.profile` / `.bash_profile`) and the 1-line `# >>> shll >>>` `eval "$(shll shell-init …)"` block (`.zshrc` / `.bashrc` / `.bash_profile`). Idempotent; `--print` / `--uninstall` / `--rc-file`.
- `shll setup agent` — place the `shll-toolkit` Agent Skill at the global skill paths (`~/.agents/skills/` unconditionally; `~/.claude/skills/` when `claude` is on PATH), then delegate HexoKit's dashboard hooks: `hexokit agent teardown` (when supported), then `hexokit agent setup`. Idempotent (overwrite); `--print` / `--uninstall` / `--yes`.
- `shll skill [tool] [topic]` — bare: one-line glossary of installed roster tools (including `gmux` and `grid`). `shll skill <tool>`: that tool's full agent skill bundle (this page is `shll skill shll`; e.g. `shll skill grid`, `shll skill gmux`). `shll skill <tool> <topic>`: one of that tool's topic pages, delegated to `<tool> skill <topic>` byte-for-byte. `shll skill <tool> topics`: list that tool's topic names, one per line (empty if it ships none).
- `shll version` — one paste-friendly version row per tool (for bug reports).
- `shll list` — the roster with install status, descriptions, repo links (`--json`).
- `shll doctor [grid|gridd|grid-desktop]` — read-only health check: installed, runnable, managed `tmux` + `hexokit_features`, `gmux` (+ `gmuxd`, source `shll-managed`, `grid-managed`, or `system`), `grid` (+ `gridd` alignment & `code-bridge/`), `grid-desktop` (checked statelessly; headless Linux reports `OK` with a skip note in whole-suite mode), PATH shadow collisions, shell-wired, agent skill freshness; or scope to `grid`, `gridd`, `grid-desktop`, or `grid --all` (`--json`; any FAIL → exit 1). The tmux row is named `hexokit-tmux` for the shll-managed build or when none is installed, and `tmux` for a system one.
- `shll standards [name]` — read the toolkit's binding producer-facing CLI standards (`--json` list; `<name>` prints the doc).
- `shll telemetry status|enable|disable|flush` — anonymous usage telemetry for every tool on this machine. `status` (`--json`) prints whether it is on, the install ID and the exact body sent for each installed tool; it sends nothing. `flush` sends the uses the tools recorded today; the tools start it themselves in the background (`flush --detach`), so you rarely run it. `DO_NOT_TRACK=1` also turns recording and sending off.

## Composition patterns

- shll downloads direct CLI releases from GitHub Releases into `SHLL_HOME` (`${XDG_DATA_HOME:-$HOME/.local/share}/shll`) with fail-closed SHA256 verification and atomic swaps; legacy `sahil87/tap/*` Homebrew formulas are cleaned up only when Homebrew is present and still tapped.
- shll shells out to each tool's own CLI for per-tool behavior — `shll shell-init` concatenates `<tool> shell-init`, `shll skill <tool>` passes through `<tool> skill` byte-for-byte, `hexokit-desktop` delegates to `hexokit desktop status|install|update`, and post-swap side effects delegate to `hexokit update --post-swap`.
- `shll setup agent` delegates HexoKit's hook wiring to `hexokit agent teardown` (when supported) and then `hexokit agent setup`; the per-tool CLIs keep working standalone.
- `shll changelog` fetches release notes from the public GitHub API (unauthenticated).

## Output & exit-code contracts

- stdout is data, stderr is diagnostics. `--json` is available on `list`, `doctor`, `check-updates`, `telemetry status`, and the bare `standards` list.
- Exit codes follow the toolkit convention: `0` success, `1` operational failure, `2` usage error. Non-Grid tool names passed to `install` or `uninstall` exit `1`; `--all` without `grid` alone exits `2`.
- `shll shell-init` output is always eval-safe — safe to pipe straight into a live shell — regardless of which tools are installed.
- `shll doctor` is worst-check-wins: any FAIL → exit 1, so it is scriptable in CI.
- Fetch-degrading commands (`shll changelog`) still exit 0 when a release feed is unavailable.

## Gotchas

- **Two-step skill discovery.** `shll skill` alone is a *glossary* (one line per tool), not a dump of every bundle — call `shll skill <tool>` for the tool you actually need. Loading all bundles at once wastes context. A large-scope tool's core bundle lists topic pages; enumerate them with `shll skill <tool> topics` (one name per line, empty when the tool ships none) and reach one with `shll skill <tool> <topic>` (e.g. `shll skill xk display`), which fails with the tool's own unknown-topic error (its exit code and stderr propagated) when the topic is wrong.
- **`xk` is a non-legacy alias for `hexokit`.** `shll skill xk`, `shll update xk`, and `shll changelog xk` resolve cleanly to `hexokit` with no deprecation notice (`rk` and `run-kit` remain accepted as legacy aliases).
- **`shll skill <tool>` needs the tool installed and recent.** A missing tool or a version that predates its `skill` subcommand prints a one-line notice to stderr and exits 1. Run `shll update <tool>` to install or upgrade it.
- **Grid vs standalone `gmux` addressing and ownership.** Grid workflows (`grid workspace|page|tab`, `grid term`, `grid present`; `shll skill grid`) address tabs via public Tab IDs (`tab_<12>`) or canonical HTTPS Tab URLs (`https://<fqdn>[:port]/tab_<12>`) — never raw local `gmux` terminal IDs. Standalone `gmux` workflows (`shll skill gmux`) drive a local `gmuxd` socket (`--socket` / `GMUX_SOCKET`) using local numeric terminal IDs and `--incarnation`. Standalone `shll update gmux` / `gmux update` and bulk `shll update` leave Grid-managed pinned `gmux` + `gmuxd` pairs (`GRID_GMUX_CACHE_DIR`, `Grid.app`, `grid/gmux`, `.grid-managed`, `pinned-version.env`) untouched even when Grid shadows standalone `gmux` on `PATH`.
- **Managed `SHLL_HOME`, custom `shllai/tmux`, and `shllai/grid` + `shllai/gmux`.** `shll install` and `shll update` install under `${SHLL_HOME:-${XDG_DATA_HOME:-$HOME/.local/share}/shll}` with zero Homebrew or `sudo` needed, and provision custom `shllai/tmux`, `shllai/grid`, and standalone `shllai/gmux` (`gmux` + `gmuxd`) even on existing installs or when plain system binaries are on PATH (while preserving Grid-managed pinned `gmux` pairs). Major HexoKit or `< 3.8` tmux upgrades require `--allow-major`; `gmux` upgrades are live-safe and never kill running `gmuxd` processes. Prior legacy `hexomux` / `hexokit-grid` installs are never automatically removed.
- **shll is stateless.** Every invocation re-derives facts (installed versions, latest releases) live — there is no cache to clear or config to seed (except anonymous telemetry state under `shll telemetry`).
