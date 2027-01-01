---
type: memory
description: "`shll install` — Brew-free parallel GitHub Release install and repair into `${XDG_DATA_HOME:-$HOME/.local/share}/shll/` (whole-suite with matched `grid`+`gridd` auto-adoption, or independent `grid`/`gridd`/`grid-desktop`/`grid --all` profiles), `hexokit-tmux` and `gmux`, delegated `hexokit-desktop`, `--dry-run`, and automatic shell/agent setup."
---
# cli/install

`shll install [grid|gridd|grid-desktop]` installs or repairs the whole toolkit or an independent Grid profile directly from GitHub Releases without Homebrew or `sudo`.

- **Whole-suite (`shll install`)**: provisions `hexokit-tmux`, the custom `shllai/tmux` build (`<shll-home>/libexec/tmux/<ver>/` + `bin/tmux`), managed `shllai/gmux` (`<shll-home>/libexec/gmux/<ver>/` + `bin/gmux`, `bin/gmuxd`), `shllai/grid` (via `releases.GridAutoSpec(releases.GriddLinkPresent(home))`, auto-linking `bin/grid` + `bin/gridd` when the archive ships a matched pair and degrading cleanly to `bin/grid` on single-binary archives unless `bin/gridd` is already active), and `grid-desktop` (`releases.InstallGridDesktop` on macOS `/Applications/Grid.app` and graphical Linux AppImage, skipping cleanly with a note on headless Linux or unsupported OS), downloads and SHA256-verifies missing direct roster tools in parallel, delegates `hexokit-desktop` to `hexokit desktop install`, and runs post-install shell and agent wiring.
- **Independent Grid profiles**:
  - `shll install grid`: standalone client only (`GridClientSpec()`; `bin/grid`, no `bin/gridd`, `gmux`, `tmux`, or `grid-desktop`; keeps `gridd` aligned if `bin/gridd` is already present).
  - `shll install gridd`: headless server (`GridServerSpec()` matching `bin/grid` + `bin/gridd` + `code-bridge/`, failing closed on single-binary archives, or activating `bin/gridd` via `LinkGriddAtCurrent` when an aligned archive is already staged) plus managed `gmux`/`gmuxd`; never installs `tmux` or `grid-desktop`.
  - `shll install grid-desktop`: packaged desktop app (`InstallGridDesktop` — Linux AppImage or macOS `Grid.app`) without local `grid`, `gridd`, `gmux`, or `tmux`; fails fast on headless Linux.
  - `shll install grid --all`: full Grid workstation (`gridd` + `gmux` + `grid-desktop`, skipping `grid-desktop` cleanly with a note on headless Linux) without `tmux` or unrelated HexoKit tools.

Legacy `hexomux` / `hexokit-grid` installs are never automatically removed.

Source: `src/cmd/shll/install.go`, shared helpers in `src/cmd/shll/direct.go`, and the release engine in [`internal/releases`](/internal/releases.md).

## The `curl | sh` upstream entry point

The [bootstrap](/ci/install-bootstrap.md) downloads and verifies `shll` directly from GitHub Releases and finishes with a single `exec "$shll_home/bin/shll" update --setup "$@"` pass forwarding dash-prefixed flags such as `--no-agent-setup` and `--no-shell-setup`.

```sh
curl -fsSL https://shll.ai/install | sh
curl -fsSL https://shll.ai/install | sh -s -- --no-agent-setup
```

## Behavior contract

`runInstallWithOptions(ctx, env, stdout, stderr, opts, args)` (and default wrapper `runInstall`):

1. **Validate arguments and resolve root.** `parseGridProfileArgs("install", opts.all, args)` accepts zero args (whole suite) or Grid profiles (`grid`, `gridd`, `grid-desktop`, `grid --all`). `--all` without `grid` alone returns `errExitCode{code: usageExitCode}` (exit 2); any non-Grid positional argument fails before probing with `installToolNamesRejected` (`errSilent`, exit 1). `--no-trust` is accepted as a compatibility no-op. Resolves `<shll-home>` via `releases.ManagedHomeWithEnv(env)`.
2. **Whole-suite mode vs Grid-profile mode (`runGridProfileInstall`).**
   - Whole-suite prints `shll — already present / self-managed` (`shllSelfInstallNote`), then walks `suiteTools()` in [toolkit order](/cli/commands.md#the-toolkit-order) (`needsDirectInstall` / `installSpec`), probing each: `hexokit-tmux` and `gmux` are required even when system builds exist, `grid` uses `GridAutoSpec(releases.GriddLinkPresent(home))` (repairing missing or misaligned `gridd` when `bin/gridd` is present), `grid-desktop` checks `probeGridDesktopStatus(env, home)` (skipping silently when installed, emitting `note: grid-desktop skipped — <refusal>` on headless Linux or unsupported OS, or scheduling `InstallGridDesktop` when eligible), and `hexokit-desktop` uses `delegatedInstallStateForHome` (skipping macOS-only or headless Linux refusals). A missing `hexokit` still lets the desktop app install in the same run.
   - Grid-profile mode checks only the components in `gridProfileSelection`: `LinkGriddAtCurrent(home)` when `libexec/grid/<ver>/gridd` already exists on disk, `GridClientSpec()`/`GridServerSpec()` for `grid`/`gridd`, `GmuxSpec()` for `gridd`/`grid --all`, and `CheckGridDesktopPrereq(env)` + `InstallGridDesktop` for `grid-desktop`/`grid --all` (headless Linux skips `grid-desktop` with a note on `grid --all`, or fails with `errSilent` on explicit `grid-desktop`).
3. **Short-circuit when nothing is missing.** Whole-suite prints `All shll tools already installed.`; profile mode prints `All requested Grid components already installed.`. When `!dryRun`, runs post-install setup.
4. **Dry-run preview (`--dry-run`).** Prints `Would install N tools:` with aligned rows (`download <tarball>`, `(shllai/tmux)`, `(shllai/gmux)`, `(shllai/grid)`, `link bin/gridd -> ../libexec/grid/current/gridd`, `download grid-desktop (shllai/grid)`, `hexokit desktop install`) with zero disk, network, or setup writes. Whole-suite rows follow `suiteTools()` order (`fab-kit, gig, wt, idea, tu, hop, hexokit-tmux, gmux, grid, grid-desktop, hexokit, hexokit-desktop` — omitting `grid-desktop` on headless Linux with a skip note); headers, result and error lines name tmux `hexokit-tmux`. A Grid profile run lists `gmux`, then `grid`/`gridd`, then `grid-desktop`, and downloads its batch before linking `gridd` so `gmux` reports first.
5. **Parallel direct install + desktop + delegated phases.**
   - Direct requests execute concurrently via `runDirectInstallBatchOffset` wrapping `releases.InstallAll` (bounded concurrency 4, fail-closed SHA256 verification, atomic `rename(2)` swaps into `libexec/<tool>/current` and `bin/`).
   - Desktop installs (whole-suite and Grid profile) share `installGridDesktopStep` wrapping `releases.InstallGridDesktop`.
   - Whole-suite delegated tools re-probe after `hexokit` lands, then invoke `resolveDelegatedArgv(home, t.Install)` via `runStreamedChild`.
6. **Summary tail & post-install setup.** Prints `printSummaryTail`, then runs `runPostInstallSetup` (whole-suite) or `runGridProfilePostSetup` (for Grid profiles, running shell setup only when CLI binaries exist under `bin/` and running agent setup only when `grid`/`gridd` is selected and agent skills or `hexokit` are already present, honoring `--no-shell-setup` and `--no-agent-setup`). Returns `errSilent` (exit 1) if any component failed, else `nil`.

## Post-install auto-run (`runPostInstallSetup`)

1. **Shell wiring**: inspects `resolveWiringFact(env)`. Unless `--no-shell-setup` is passed:
   - Unresolved `$SHELL` (`!shellResolved`): emits a stderr warning and queues both an `export PATH=...` hint and the `shll setup shell` nudge (never silent).
   - Corrupt sentinel block (`corrupt`): emits a stderr warning naming the file and queues the `shll setup shell` nudge (never silent).
   - Unwired or outdated (`!wired`): invokes `runShellSetupDefault` in-process and queues an `exec $SHELL` reminder on success; failures warn and fall back to the `shll setup shell` nudge without failing `shll install`.
2. **Agent wiring**: unless `--no-agent-setup` is passed, invokes `runAgentSetup(ctx, env, stdout, stderr, false, false, true)` in-process (places `shll-toolkit` skills and delegates `hexokit agent teardown --yes` + `hexokit agent setup --yes`). Placement failures warn and fall back to the `shll setup agent` nudge without failing `shll install`.

## Design Decisions

### Parallel direct GitHub Release installs without Homebrew

**Decision**: `shll install` uses `releases.InstallAll` (concurrency 4, fail-closed SHA256 verification, atomic symlink swap) into `SHLL_HOME` / `${XDG_DATA_HOME:-$HOME/.local/share}/shll` and drops the `hasBrew` requirement.
**Why**: Eliminates `sudo`, Linuxbrew/CLT bootstraps, and sequential `brew install` stalls on fresh hosts while preserving atomic swaps and multi-file bundles such as `tu`.
**Rejected**: Keeping Homebrew as a prerequisite (breaks Brew-free containers and causes multi-minute stalls).
*Introduced by*: 261216-tc6j-direct-github-release-installer

### Recognize headless Linux `hexokit-desktop` refusal by token

**Decision**: `isDesktopRefusal` matches both `desktopMacOnlyRefusalToken` (`"rk desktop is macOS-only"`) and `desktopHeadlessLinuxRefusalToken` (`"requires a graphical display on Linux"`).
**Why**: Headless Linux hosts without `DISPLAY`/`WAYLAND_DISPLAY` skip `hexokit-desktop` cleanly with a note instead of downloading an unusable desktop shell or failing the suite install.
**Rejected**: Hardcoding `runtime.GOOS` or display-env checks in `shll` (coupling shll to upstream `hexokit desktop` eligibility rules).
*Introduced by*: 261216-tc6j-direct-github-release-installer

## Cross-references

- Managed layout, extraction, verification, and `tmux` spec: [`internal/releases`](/internal/releases.md).
- Roster & packaging metadata: [`cli/commands`](/cli/commands.md#hardcoded-tool-roster).
- Post-install wiring commands: [`cli/setup`](/cli/setup.md).
- Upstream curl bootstrap: [`ci/install-bootstrap`](/ci/install-bootstrap.md).
