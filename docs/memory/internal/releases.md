---
type: memory
description: "`internal/releases` — isolated direct GitHub Release engine: managed layout (`SHLL_HOME`/XDG), `/releases/latest` redirects (`LatestTag`), fail-closed SHA256 verification, pure-Go tar.gz extraction, atomic swaps, concurrency-4 pool, and `tmux`/`gmux`/`grid`/`grid-desktop` specs."
---
# internal/releases

**Domain**: internal

Direct GitHub Release installation engine in `src/internal/releases/` (`layout.go`, `extract.go`, `releases.go`, `tmux.go`, `gmux.go`, `grid.go`, `grid_desktop.go`). Isolates all direct-download `net/http` usage out of `src/cmd/shll/` (Constitution I / `TestCmdShllNoNetHTTP`) and derives installed state directly from on-disk symlinks and platform bundle paths with zero database or state cache (Constitution II).

## Managed layout (`layout.go`)

- **Root resolution**: `ManagedHomeWithEnv(env)` (with `ManagedHome()` delegating with `os.Getenv`) resolves `SHLL_HOME` if set and non-empty, else `${XDG_DATA_HOME}/shll`, else `${HOME}/.local/share/shll` (falling back to `os.UserHomeDir()`).
- **Directory structure**:
  - `bin/<cmd>` — relative symlinks pointing to `../libexec/<tool>/current/<bin>`.
  - `libexec/<tool>/<version>/` — extracted release bundle (`ToolVersionDir`, preserving multi-file bundles such as `tu`'s `vendor/` and `tu.default.conf`).
  - `libexec/<tool>/current` — relative symlink pointing to `<version>`.
- **Installed state**: `InstalledVersion(home, tool, primaryBin)` reads `libexec/<tool>/current` via `os.Readlink`, validates the version directory name, and verifies `primaryBin` exists inside it.
- **Atomic swap & cleanup**: `StagingDir` creates a `.staging-*` temp directory inside `libexec/<tool>/` (same filesystem as `current`, guaranteeing atomic `os.Rename` with zero `EXDEV`). `AtomicSwap` moves the staging dir to `ToolVersionDir`, atomically flips `libexec/<tool>/current` and every `bin/<cmd>` symlink via `atomicSymlinkFn` (temp-symlink + `os.Rename`), rolls back `backupDir` or the prior `current` target on any symlink failure before pruning, and defers `pruneOldVersions` plus `pruneStaleTmpLinks` (`.tmp-<link>-*` in `bin/`) until all symlinks succeed. `RemoveManagedSymlink(home, tool, linkName)` removes a single managed `bin/<linkName>` symlink pointing into `libexec/<tool>/` while preserving foreign files/links; `RemoveManagedTool` delegates to it for every declared symlink and removes `libexec/<tool>/`; `RemoveEmptyManagedDirs` prunes empty `bin/`, `libexec/`, and `<home>` directories.

## Safe tarball extraction (`extract.go`)

`ExtractTarGz(tarGzPath, destDir, execBins)` extracts `.tar.gz` archives in pure Go (`compress/gzip` + `archive/tar`):

- Rejects absolute paths, `..` traversal segments, symlinks/hardlinks escaping `destDir`, symlink parent traversal, and unsupported device/FIFO entries.
- Caps individual extracted members (`maxExtractFileSize = 512 MiB`).
- Preserves nested bundle trees (`vendor/`, config files) and strips a single outer wrapper directory automatically when none of `execBins` appear at archive root.
- Ensures every declared executable in `execBins` is present and executable (`0o755`).

## Release resolution, verification, retries & pool (`releases.go`)

- **Redirect-only resolution (`LatestTag`, `ResolveRelease`, `ResolveAll`)**:
  - `LatestTag(ctx, repo)` sends `GET <downloadBaseURL>/shllai/<repo>/releases/latest` (`githubOwner = "shllai"`) with `CheckRedirect` returning `http.ErrUseLastResponse` and `User-Agent: shll` (zero GitHub REST API quota). Strictly requires a `3xx` status (`301`, `302`, `303`, `307`, `308`) with a same-host HTTP(S) `Location` header (resolved relative to the current request URL via `ResolveReference`). When `Location`'s path contains `/releases/tag/`, it treats the hop as terminal and extracts `<tag>` (non-empty, no whitespace padding, no `/`) without fetching the HTML release page. When a `3xx` `Location` points elsewhere on the same host (such as a GitHub repo-transfer or rename redirect to another `/releases/latest` URL), it follows up to `maxRedirectHops = 3` same-host redirects before failing closed. Rejects non-`3xx` responses, missing/unparseable `Location`, cross-host redirects, non-HTTP(S) schemes, malformed `/releases/tag/` paths, and hop-limit exhaustion with an error wrapping `ErrReleaseUnavailable` (6sn4).
  - `ResolveRelease(ctx, spec)` builds direct download URLs (`<downloadBaseURL>/shllai/<repo>/releases/download/<tag>/...`) immediately for pinned specs (`spec.Tag != ""`) and resolves unpinned specs exclusively via `LatestTag(ctx, spec.Repo)` (zero GitHub REST API quota), stripping a single leading `v` from `<tag>` for `{version}` filename substitution and failing loudly with `ErrReleaseUnavailable` on error. `PlatformVersionTarball(pattern, version)` substitutes `{version}`, `{os}`, and `{arch}` (while `PlatformTarball` substitutes `{os}` and `{arch}`).
- **Fail-closed SHA256 verification (`VerifyAndInstall`, `resolveExpectedSHA256FromURLs`)**: `ToolSpec` supports `OptionalBinaries` (chmod `0755` if present), `OptionalSymlinks` (linked when `TargetBin` exists in staging), and `ValidateStaging` (post-extract hook before `AtomicSwap`). `resolveExpectedSHA256FromURLs(ctx, assetName, urls)` fetches candidate checksum manifests (`checksums.txt`, `SHA256SUMS`, or asset-specific checksums) using `http.StatusOK` and `path.Base`. Missing digests, malformed lines, or constant-time digest mismatches fail closed without touching `libexec/` or `bin/` (checksum mismatches are never retried).
- **Timeouts & retries**: custom `http.Transport` enforces 30s dial/TLS/response-header timeouts; redirect/checksum fetches use 30s per-attempt timeouts; tarball downloads use 5m per-attempt body timeouts. Transient network errors, HTTP 429, and HTTP 5xx retry up to 3 times with exponential backoff (`500ms`, `1s`, `2s`); non-retryable responses (such as 404 or 200 on `/releases/latest`) never retry.
- **Worker pool**: `ResolveAll` and `InstallAll` execute with bounded concurrency (`defaultConcurrency = 4`) and return results indexed in deterministic input order.
- **Test seams**: `SetTransportForTest(dlBase, client, sleep)` and `SetPlatformForTest(goos, goarch)`.

## Managed `tmux >= 3.8` (`tmux.go`)

- Constants: `TmuxMinMajor = 3`, `TmuxMinMinor = 8`, `TmuxRepo = "tmux"`, `TmuxTarballPattern = "tmux-{version}-{os}-{arch}.tar.gz"`, `TmuxBinaryName = "tmux"`, `TmuxSourceSystem = "system"`, `TmuxSourceManaged = "shll-managed"`.
- `TmuxSpec()` returns the `ToolSpec` targeting `shllai/tmux` `/releases/latest` (`Tag: ""`) with dynamic `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"` and no hardcoded fallback tag.
- `ParseTmuxVersion`, `MeetsTmuxFloor`, `TmuxVersionMeetsFloor`, and `TmuxSocketVersionMeetsFloor` parse `tmux -V` (`tmux 3.8a`, `tmux 3.8a-hk1`) and `display-message -p '#{version}'` (`3.5a`, `3.8a-hk1`, `next-3.9`) outputs against the `>= 3.8` floor.
- `CompareTmuxVersion(a, b)` compares `<major>.<minor><letter>[-hk<N>]` (stripping optional leading `v` or `next-`) numerically by major, minor, letter suffix, and optional `-hkN` patch integer (`0` when absent), ordering `3.8 < 3.8a < 3.8a-hk1 < 3.8a-hk2 < 3.8a-hk10 < 3.8b-hk1 < 3.9-hk1`.

## Managed `gmux` (`gmux.go`)

- Constants: `GmuxRepo = "gmux"`, `GmuxTarballPattern = "gmux-{version}-{os}-{arch}.tar.gz"` (leading `v` omitted in filenames), `GmuxBinaryName = "gmux"`, `GmuxDaemonName = "gmuxd"`, `GmuxSourceSystem = TmuxSourceSystem` (`"system"`), `GmuxSourceManaged = TmuxSourceManaged` (`"shll-managed"`).
- `GmuxSpec()` returns the `ToolSpec` targeting `shllai/gmux` `/releases/latest` (`Tag: ""`) across `darwin/{amd64,arm64}` and `linux/{amd64,arm64}`, declaring both `gmux` and `gmuxd` at archive root in `Binaries` and `Symlinks` (`bin/gmux` and `bin/gmuxd` pointing to `../libexec/gmux/current/<bin>`).
- `GmuxInstalled(home)` verifies `<home>/libexec/gmux/current` resolves to a valid `<ver>`, both `gmux` and `gmuxd` exist as regular files under `<home>/libexec/gmux/<ver>/`, and both `<home>/bin/gmux` and `<home>/bin/gmuxd` resolve to those exact managed files via `os.SameFile` (rejecting foreign colliding files or symlinks).

## Managed `grid` (`grid.go`)

- Constants: `GridBinaryName = "grid"`, `GriddBinaryName = "gridd"`, `GridDesktopName = "grid-desktop"`, `GridRepo = "grid"`, `GridTarballPattern = "grid-{version}-{os}-{arch}.tar.gz"` (leading `v` omitted in filenames), `GridCodeBridgeDir = "code-bridge"`, `GridCodeBridgeVSIX = "code-bridge/grid-code-bridge.vsix"`, `GridCodeBridgeVersion = "code-bridge/VERSION"`, `GridSourceSystem = TmuxSourceSystem`, and `GridSourceManaged = TmuxSourceManaged`.
- Profile specs:
  - `GridClientSpec()` (also returned by `GridSpec()`): requires root `grid`, chmods optional `gridd` when present, and symlinks only `bin/grid -> ../libexec/grid/current/grid` (compatible with both matched-pair and single-binary archives).
  - `GridServerSpec()`: requires both `grid` and `gridd` at archive root, validates `code-bridge/` completeness via `validateCodeBridgeStaging` (when `code-bridge/` is present, both `grid-code-bridge.vsix` and `VERSION` must be non-empty regular files), and symlinks both `bin/grid` and `bin/gridd` to `../libexec/grid/current/{grid,gridd}` (failing closed on `grid`-only archives).
  - `GridAutoSpec(requireGridd bool)`: returns `GridServerSpec()` when `requireGridd` is true, else uses `OptionalBinaries`/`OptionalSymlinks` + `validateCodeBridgeStaging` so matched-pair archives auto-link `bin/gridd` while `grid`-only archives install `bin/grid` cleanly.
- Stateless helpers:
  - `GridInstalled(home)` verifies `<home>/libexec/grid/current` resolves to a valid `<ver>`, `grid` exists as a regular file, and `<home>/bin/grid` resolves via `os.SameFile`.
  - `GriddInstalled(home)` verifies `GridInstalled(home)` at `<ver>`, `gridd` exists as a regular file under `<ver>`, and `<home>/bin/gridd` resolves via `os.SameFile` (proving host-pair alignment).
  - `GriddLinkPresent(home)` checks `<home>/bin/gridd` via `os.Lstat` (catching dangling or misaligned links).
  - `GridCodeBridgeInstalled(home, ver)` checks that both `code-bridge/grid-code-bridge.vsix` and `code-bridge/VERSION` exist as non-empty regular files under `<home>/libexec/grid/<ver>/`.
  - `LinkGriddAtCurrent(home)` atomically links `<home>/bin/gridd -> ../libexec/grid/current/gridd` when `libexec/grid/current` already holds a verified `<ver>` containing `gridd`.

## Packaged `grid-desktop` (`grid_desktop.go`)

- `GridDesktopAssetName(version)` maps `(goos, goarch)` to `grid-desktop-{version}-arm64.dmg` (`darwin/arm64`), `grid-desktop-{version}-x64.dmg` (`darwin/amd64`), `grid-desktop-{version}-x86_64.AppImage` (`linux/amd64`), or `grid-desktop-{version}-arm64.AppImage` (`linux/arm64`), returning `ErrDesktopUnsupportedOS` on unsupported platforms.
- `CheckGridDesktopPrereq(env)` returns `nil` on macOS and requires `DISPLAY`, `WAYLAND_DISPLAY`, or `XDG_CURRENT_DESKTOP` on Linux (returning `ErrDesktopHeadlessLinux` when all are unset).
- `ResolveGridDesktop(ctx)` resolves `LatestTag(ctx, GridRepo)` redirects and constructs `AssetURL` plus `ChecksumsURLs` (`checksums.txt`, `SHA256SUMS`, `grid-desktop-checksums.txt`).
- `InstallGridDesktop(ctx, env, home, resolved)` verifies prerequisites, resolves SHA256 via `resolveExpectedSHA256FromURLs`, downloads and verifies fail-closed before touching installed files:
  - Linux: stages `grid-desktop.AppImage` (`0755`) and swaps into `<home>/libexec/grid-desktop/<ver>/` + `current` + `<home>/bin/grid-desktop`.
  - macOS: mounts the verified `.dmg`, verifies `codesign --verify --deep --strict`, copies via `ditto`, and atomically swaps `<desktopAppDir>/Grid.app` (detaching in `defer`), all executed via the injectable `DesktopRunner` seam backed by `proc.RunCaptured`.
- `GridDesktopInstalled(home)` derives version statelessly from `libexec/grid-desktop/current` + `bin/grid-desktop` (Linux) or `<desktopAppDir>/Grid.app/Contents/Info.plist` `CFBundleShortVersionString` (macOS). `GridDesktopPath(home)` returns the platform path; `RemoveGridDesktop(home)` removes the managed desktop install without touching `grid`, `gridd`, or `gmux`.

## Design Decisions

### Fail-Closed SHA256 Verification for `grid-desktop` Assets

**Decision**: Resolve `grid-desktop` via `LatestTag(ctx, "grid")` redirects and verify downloaded `.dmg` / `.AppImage` files fail-closed against `checksums.txt` / `SHA256SUMS` / `grid-desktop-checksums.txt` through `resolveExpectedSHA256FromURLs`.
**Why**: Preserves zero GitHub REST API quota and enforces the same fail-closed verification bar as every other asset in `internal/releases` (especially on Linux where no `codesign` gate exists).
**Rejected**: Skipping SHA256 verification on desktop assets or adding GitHub REST API calls (60 req/hr unauthenticated rate limit).
*Introduced by*: 261230-okoh-grid-gridd-install-profiles

### Bounded same-host redirect following in `releases.LatestTag()`

**Decision**: Keep `http.ErrUseLastResponse` on the `LatestTag()` HTTP client and implement an explicit manual redirect loop that follows up to `maxRedirectHops = 3` same-host HTTP(S) redirects when `Location` does not yet contain `/releases/tag/`.
**Why**: GitHub repository transfers and renames return a `301`/`308` to another `github.com` `/releases/latest` URL before redirecting to `/releases/tag/<tag>`. Keeping `http.ErrUseLastResponse` avoids downloading the HTML release page and preserves zero REST API quota, while bounding same-host hops prevents repository renames or org transfers from breaking deployed `shll` binaries without opening cross-host SSRF or infinite-loop exposure.
**Rejected**: Enabling stdlib default redirect following (downloads the final HTML tag page, allows cross-host redirects by default, and loses fail-closed captive-portal detection); or changing only `githubOwner` without redirect resilience (leaves deployed binaries fragile to future repo renames or transfers).
*Introduced by*: 261218-6sn4-shllai-org-migration

### Redirect-only release resolution via GitHub `/releases/latest`

**Decision**: Resolve latest release tags exclusively via `GET https://github.com/shllai/<repo>/releases/latest` with `http.ErrUseLastResponse` and strict `/releases/tag/<tag>` parsing, verifying downloads fail-closed against `checksums.txt` / `SHA256SUMS` and failing loudly on redirect errors.
**Why**: Eliminates the 60 req/hr unauthenticated GitHub REST API rate limit and silent fallbacks to stale `shll.ai/versions.json` or hardcoded `tmux` versions; tarballs and `checksums.txt` live on `github.com`, so a manifest fallback cannot complete downloads when `github.com` is unreachable. GitHub's `prerelease` / `latest` release flag handles staged `shllai/tmux` promotions natively with zero shll special-casing.
**Rejected**: Falling back to `shll.ai/versions.json` with a warning (risks stale versions and requires adding `tmux` plus a non-semver exception to `site/lib.mjs`); keeping `api.github.com` as a secondary fallback (unnecessary code surface); pinning `tmux` in the `shll` binary (forces two `shll update` runs per tmux bump).
*Introduced by*: 261217-wno2-redirect-only-release-resolution

### Source managed `tmux` from `shllai/tmux` `/releases/latest`

**Decision**: Configure `TmuxSpec()` with `Repo: "tmux"`, `Tag: ""`, and `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"`.
**Why**: Allows `shll update` to pick up promoted `shllai/tmux` releases (`v3.8a-hk2`, `v3.9-hk1`) automatically via the same `/releases/latest` redirect path as every roster tool while pre-releases stay gated in `shllai/tmux`.
**Rejected**: Pinning `Tag` in the `shll` binary (prevents single-pass upgrades) or hosting `tmux-v*` builds inside `shllai/shll-cli` (duplicates the fork's release CI and pollutes `shllai/shll-cli` releases).
*Introduced by*: 261216-ey4d-shll-managed-custom-tmux

### Dual-binary completeness and collision check for managed `gmux` and `grid`

**Decision**: `GmuxInstalled(home)` requires both `gmux` and `gmuxd` under `<home>/libexec/gmux/<ver>/` AND both `<home>/bin/gmux` and `<home>/bin/gmuxd` resolving via `os.SameFile` to those exact managed binaries; `GridInstalled(home)` applies the same `os.SameFile` check for `<home>/bin/grid`.
**Why**: Grid requires both the `gmux` client binary and the `gmuxd` per-workspace daemon binary on `shll/bin/`, and foreign colliding files in `shll/bin/` must not masquerade as managed installs. Checking completeness and file identity enables `shll install`/`shll update` to self-heal and `shll doctor` to report the fault.
**Rejected**: Checking only `InstalledVersion` (misses a missing `gmuxd` binary or a foreign file collision in `shll/bin/`).

### Isolate direct-release HTTP, extraction, and atomic layout in `internal/releases`

**Decision**: Keep all GitHub Release redirect resolution, HTTP retries, SHA256 verification, pure-Go tar extraction, atomic symlink swaps, and the concurrency-4 pool inside `src/internal/releases/`.
**Why**: Preserves `TestCmdShllNoNetHTTP` (zero `net/http` imports in non-test `src/cmd/shll/*.go`), enforces Constitution I subprocess isolation, and enables offline `httptest.Server` + `t.TempDir()` unit testing.
**Rejected**: Placing HTTP/download logic inside `src/cmd/shll/` (violates `TestCmdShllNoNetHTTP`) or shelling out to `curl`/`tar` from Go (adds external runtime tool dependencies and weakens checksum/atomic-swap control).
*Introduced by*: 261216-tc6j-direct-github-release-installer
