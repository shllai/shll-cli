---
type: memory
description: "`internal/releases` — isolated direct GitHub Release engine: managed layout (`SHLL_HOME`/XDG), `/releases/latest` redirects (`LatestTag`), `v*-grid.*` prerelease API resolution (`LatestPrereleaseTag`), fail-closed SHA256 verification, pure-Go tar.gz extraction, atomic swaps, concurrency-4 pool, and `tmux`/`hexomux`/`hexokit-grid` specs."
---
# internal/releases

**Domain**: internal

Direct GitHub Release installation engine in `src/internal/releases/` (`layout.go`, `extract.go`, `releases.go`, `tmux.go`, `hexomux.go`, `hexokit_grid.go`). Isolates all direct-download `net/http` usage out of `src/cmd/shll/` (Constitution I / `TestCmdShllNoNetHTTP`) and derives installed state directly from on-disk symlinks with zero database or state cache (Constitution II).

## Managed layout (`layout.go`)

- **Root resolution**: `ManagedHomeWithEnv(env)` (with `ManagedHome()` delegating with `os.Getenv`) resolves `SHLL_HOME` if set and non-empty, else `${XDG_DATA_HOME}/shll`, else `${HOME}/.local/share/shll` (falling back to `os.UserHomeDir()`).
- **Directory structure**:
  - `bin/<cmd>` — relative symlinks pointing to `../libexec/<tool>/current/<bin>`.
  - `libexec/<tool>/<version>/` — extracted release bundle (`ToolVersionDir`, preserving multi-file bundles such as `tu`'s `vendor/` and `tu.default.conf`).
  - `libexec/<tool>/current` — relative symlink pointing to `<version>`.
- **Installed state**: `InstalledVersion(home, tool, primaryBin)` reads `libexec/<tool>/current` via `os.Readlink`, validates the version directory name, and verifies `primaryBin` exists inside it.
- **Atomic swap & cleanup**: `StagingDir` creates a `.staging-*` temp directory inside `libexec/<tool>/` (same filesystem as `current`, guaranteeing atomic `os.Rename` with zero `EXDEV`). `AtomicSwap` moves the staging dir to `ToolVersionDir`, atomically flips `libexec/<tool>/current` and every `bin/<cmd>` symlink via temp-symlink + `os.Rename`, and prunes older version directories. `RemoveManagedTool` removes `bin/` symlinks pointing into `libexec/<tool>/` and removes `libexec/<tool>/`; `RemoveEmptyManagedDirs` prunes empty `bin/`, `libexec/`, and `<home>` directories.

## Safe tarball extraction (`extract.go`)

`ExtractTarGz(tarGzPath, destDir, execBins)` extracts `.tar.gz` archives in pure Go (`compress/gzip` + `archive/tar`):

- Rejects absolute paths, `..` traversal segments, symlinks/hardlinks escaping `destDir`, symlink parent traversal, and unsupported device/FIFO entries.
- Caps individual extracted members (`maxExtractFileSize = 512 MiB`).
- Preserves nested bundle trees (`vendor/`, config files) and strips a single outer wrapper directory automatically when none of `execBins` appear at archive root.
- Ensures every declared executable in `execBins` is present and executable (`0o755`).

## Release resolution, verification, retries & pool (`releases.go`)

- **Redirect-only resolution (`LatestTag`, `ResolveRelease`, `ResolveAll`)**:
  - `LatestTag(ctx, repo)` sends `GET <downloadBaseURL>/shllai/<repo>/releases/latest` (`githubOwner = "shllai"`) with `CheckRedirect` returning `http.ErrUseLastResponse` and `User-Agent: shll` (zero GitHub REST API quota). Strictly requires a `3xx` status (`301`, `302`, `303`, `307`, `308`) with a same-host HTTP(S) `Location` header (resolved relative to the current request URL via `ResolveReference`). When `Location`'s path contains `/releases/tag/`, it treats the hop as terminal and extracts `<tag>` (non-empty, no whitespace padding, no `/`) without fetching the HTML release page. When a `3xx` `Location` points elsewhere on the same host (such as a GitHub repo-transfer or rename redirect to another `/releases/latest` URL), it follows up to `maxRedirectHops = 3` same-host redirects before failing closed. Rejects non-`3xx` responses, missing/unparseable `Location`, cross-host redirects, non-HTTP(S) schemes, malformed `/releases/tag/` paths, and hop-limit exhaustion with an error wrapping `ErrReleaseUnavailable` (6sn4).
  - `ResolveRelease(ctx, spec)` builds direct download URLs (`<downloadBaseURL>/shllai/<repo>/releases/download/<tag>/...`) immediately for pinned specs (`spec.Tag != ""`), resolves unpinned prerelease specs (`spec.PrereleaseMarker != ""`) via `LatestPrereleaseTag(ctx, spec.Repo, spec.PrereleaseMarker)`, and resolves stable unpinned specs exclusively via `LatestTag(ctx, spec.Repo)`, failing loudly with `ErrReleaseUnavailable` on error (no `versions.json` fallback, no `internal/versions` import). `PlatformVersionTarball(pattern, version)` substitutes `{version}`, `{os}`, and `{arch}` (while `PlatformTarball` substitutes `{os}` and `{arch}`). (i8rm)
- **Prerelease resolution (`LatestPrereleaseTag`)**: queries `GET <apiBaseURL>/repos/shllai/<repo>/releases?per_page=100` (`apiBaseDefault = "https://api.github.com"`, advancing `&page=2..5` up to `maxPrereleasePages = 5` only when full pages yield no match), sending `Accept: application/vnd.github+json`, `User-Agent: shll`, and optional `Authorization: Bearer <token>` when `GITHUB_TOKEN` or `GH_TOKEN` is set (never logged). Retries transient transport, HTTP 429, and HTTP 5xx errors with bounded exponential backoff, filters `!Draft && Prerelease && MatchesPrereleaseTag(tag, marker)`, selects the highest tag via `ComparePrereleaseTags`, and fails closed with `ErrReleaseUnavailable` when no matching prerelease exists or on HTTP/JSON/transport error. `SetTransportForTest(dlBase, client, sleep)` swaps both `downloadBaseURL` and `apiBaseURL` when `dlBase != ""`. (i8rm)
- **Fail-closed SHA256 verification (`VerifyAndInstall`)**: fetches `checksums.txt` (falling back to `SHA256SUMS`) from the release download URL. Missing digests, malformed lines, or constant-time digest mismatches fail closed without touching `libexec/` or `bin/` (checksum mismatches are never retried).
- **Timeouts & retries**: custom `http.Transport` enforces 30s dial/TLS/response-header timeouts; redirect/checksum fetches use 30s per-attempt timeouts; tarball downloads use 5m per-attempt body timeouts. Transient network errors, HTTP 429, and HTTP 5xx retry up to 3 times with exponential backoff (`500ms`, `1s`, `2s`); non-retryable responses (such as 404 or 200 on `/releases/latest`) never retry.
- **Worker pool**: `ResolveAll` and `InstallAll` execute with bounded concurrency (`defaultConcurrency = 4`) and return results indexed in deterministic input order.
- **Test seams**: `SetTransportForTest(dlBase, client, sleep)` and `SetPlatformForTest(goos, goarch)`.

## Managed `tmux >= 3.8` (`tmux.go`)

- Constants: `TmuxMinMajor = 3`, `TmuxMinMinor = 8`, `TmuxRepo = "tmux"`, `TmuxTarballPattern = "tmux-{version}-{os}-{arch}.tar.gz"`, `TmuxBinaryName = "tmux"`, `TmuxSourceSystem = "system"`, `TmuxSourceManaged = "shll-managed"`.
- `TmuxSpec()` returns the `ToolSpec` targeting `shllai/tmux` `/releases/latest` (`Tag: ""`) with dynamic `TarballPattern: "tmux-{version}-{os}-{arch}.tar.gz"` and no hardcoded fallback tag.
- `ParseTmuxVersion`, `MeetsTmuxFloor`, `TmuxVersionMeetsFloor`, and `TmuxSocketVersionMeetsFloor` parse `tmux -V` (`tmux 3.8a`, `tmux 3.8a-hk1`) and `display-message -p '#{version}'` (`3.5a`, `3.8a-hk1`, `next-3.9`) outputs against the `>= 3.8` floor.
- `CompareTmuxVersion(a, b)` compares `<major>.<minor><letter>[-hk<N>]` (stripping optional leading `v` or `next-`) numerically by major, minor, letter suffix, and optional `-hkN` patch integer (`0` when absent), ordering `3.8 < 3.8a < 3.8a-hk1 < 3.8a-hk2 < 3.8a-hk10 < 3.8b-hk1 < 3.9-hk1`.

## Managed `hexomux` (`hexomux.go`)

- Constants: `HexomuxRepo = "hexomux"`, `HexomuxTarballPattern = "hexomux-{version}-{os}-{arch}.tar.gz"`, `HexomuxBinaryName = "hexomux"`, `HexomuxDaemonName = "hexomuxd"`, `HexomuxSourceSystem = TmuxSourceSystem` (`"system"`), `HexomuxSourceManaged = TmuxSourceManaged` (`"shll-managed"`).
- `HexomuxSpec()` returns the `ToolSpec` targeting `shllai/hexomux` `/releases/latest` (`Tag: ""`) across `darwin/{amd64,arm64}` and `linux/{amd64,arm64}` with `TarballPattern: "hexomux-{version}-{os}-{arch}.tar.gz"`, declaring both `hexomux` and `hexomuxd` in `Binaries` and `Symlinks` (`bin/hexomux` and `bin/hexomuxd` pointing to `../libexec/hexomux/current/<bin>`).
- `HexomuxInstalled(home)` verifies `<home>/libexec/hexomux/current` resolves to a valid `<ver>`, both `hexomux` and `hexomuxd` exist as regular files under `<home>/libexec/hexomux/<ver>/`, and both `<home>/bin/hexomux` and `<home>/bin/hexomuxd` exist and resolve to regular files.

## Opt-in `hexokit-grid` canary (`hexokit_grid.go`)

- Constants: `HexokitGridBinaryName = "hexokit-grid"`, `HexokitGridAliasName = "xk-grid"`, `HexokitGridRepo = "hexokit"`, `HexokitGridPrereleaseMarker = "-grid."`, `HexokitGridTarballPattern = "hexokit-grid-{version}-{os}-{arch}.tar.gz"`, `HexokitGridSourceSystem = TmuxSourceSystem`, and `HexokitGridSourceManaged = TmuxSourceManaged`.
- `HexokitGridSpec()` returns the `ToolSpec` targeting `shllai/hexokit` prereleases (`PrereleaseMarker: "-grid."`, `Tag: ""`) across `darwin/{amd64,arm64}` and `linux/{amd64,arm64}`, declaring binary `hexokit-grid` and symlinks `bin/hexokit-grid` and `bin/xk-grid` pointing to `../libexec/hexokit-grid/current/hexokit-grid` (isolated from stable `hexokit`'s `bin/{hexokit,xk,rk,run-kit}` symlinks). (i8rm)
- `HexokitGridInstalled(home)` verifies `<home>/libexec/hexokit-grid/current` resolves to a valid `<ver>`, `<home>/libexec/hexokit-grid/<ver>/hexokit-grid` exists as a regular file, and both `<home>/bin/hexokit-grid` and `<home>/bin/xk-grid` exist and resolve to regular files.
- `MatchesPrereleaseTag(tag, marker)` requires leading `"v"`, non-empty core and suffix around `marker`, and no whitespace or `"/"`.
- `ComparePrereleaseTags(a, b, marker)` strips optional leading `"v"`, compares `major.minor.patch` cores numerically (lexicographic fallback for non-standard cores), and compares all-digit suffixes numerically (`v4.1.0-grid.10 > v4.1.0-grid.2`) with deterministic lexicographic fallback. (i8rm)

## Design Decisions

### Prerelease resolution via GitHub Releases API in `internal/releases`

**Decision**: Add `ToolSpec.PrereleaseMarker` and `LatestPrereleaseTag` inside `src/internal/releases/`, redirecting `apiBaseURL` alongside `downloadBaseURL` in `SetTransportForTest`.
**Why**: GitHub `/releases/latest` excludes `--prerelease --latest=false` canary tags (`v*-grid.*`). Keeping prerelease HTTP inside `internal/releases` preserves `TestCmdShllNoNetHTTP`, keeps all stable tools on zero-quota `/releases/latest` redirects, and lets offline `httptest.Server` tests serve both API and tarball downloads from one server.
**Rejected**: Querying GitHub API from `src/cmd/shll/` (violates `TestCmdShllNoNetHTTP`) or scraping HTML release pages (fragile).
*Introduced by*: 261229-i8rm-wire-hexokit-grid-canary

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

### Dual-binary completeness check for managed `hexomux`

**Decision**: `HexomuxInstalled(home)` requires both `hexomux` and `hexomuxd` under `<home>/libexec/hexomux/<ver>/` AND both `<home>/bin/hexomux` and `<home>/bin/hexomuxd` symlinks before reporting managed `hexomux` as completely installed.
**Why**: HexoKit's Grid engine requires both the `hexomux` client binary and the `hexomuxd` per-workspace daemon binary on `shll/bin/`. Checking only `hexomux` would miss a partial install or deleted `hexomuxd` symlink; checking both enables `shll install`/`shll update` to self-heal and `shll doctor` to report the fault.
**Rejected**: Checking only `InstalledVersion(home, "hexomux", "hexomux")` (misses a missing `hexomuxd` binary or symlink).
*Introduced by*: 261228-3bbb-wire-hexomux-managed-roster

### Isolate direct-release HTTP, extraction, and atomic layout in `internal/releases`

**Decision**: Keep all GitHub Release redirect resolution, HTTP retries, SHA256 verification, pure-Go tar extraction, atomic symlink swaps, and the concurrency-4 pool inside `src/internal/releases/`.
**Why**: Preserves `TestCmdShllNoNetHTTP` (zero `net/http` imports in non-test `src/cmd/shll/*.go`), enforces Constitution I subprocess isolation, and enables offline `httptest.Server` + `t.TempDir()` unit testing.
**Rejected**: Placing HTTP/download logic inside `src/cmd/shll/` (violates `TestCmdShllNoNetHTTP`) or shelling out to `curl`/`tar` from Go (adds external runtime tool dependencies and weakens checksum/atomic-swap control).
*Introduced by*: 261216-tc6j-direct-github-release-installer
