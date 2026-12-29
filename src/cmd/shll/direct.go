package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/shllai/shll-cli/internal/changelog"
	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

const (
	postSwapFlag          = "--post-swap"
	brewCellarSegment     = "/Cellar/"
	legacyBrewCleanedFmt  = "note: uninstalled legacy Homebrew formula %s (now managed in %s)"
	legacyBrewCleanWarn   = "warning: could not uninstall legacy Homebrew formula %s (continuing)"
	postUpdateHookWarnFmt = "%s: post-update hook failed: %v (continuing)"
	postUpdateHookExitFmt = "%s: post-update hook exited %d (continuing)"

	tmuxProbeDirPattern = "shll-tmux-probe-*"
	tmuxProbeSockName   = "probe.sock"
	tmuxNullConfig      = "/dev/null"
	tmuxFeaturesFormat  = "#{hexokit_features}"
)

var tmuxProbeScrubEnv = []string{"TMUX=", "TMUX_PANE="}

// evalSymlinksFunc is a package-level seam for filepath.EvalSymlinks so tests
// can exercise Homebrew /Cellar/ path detection without creating /Cellar/ on disk.
var evalSymlinksFunc = filepath.EvalSymlinks

func isUnderDir(path, dir string) bool {
	if path == "" || dir == "" {
		return false
	}
	cleanPath := filepath.Clean(path)
	cleanDir := filepath.Clean(dir)
	return cleanPath == cleanDir || strings.HasPrefix(cleanPath, cleanDir+string(filepath.Separator))
}

// tmuxStatus captures the detected tmux installation and whether it satisfies
// the >= 3.8 floor.
type tmuxStatus struct {
	Installed       bool
	Managed         bool   // true when <home>/libexec/tmux/current/tmux is installed
	Version         string // active tmux version (managed preferred over system)
	ManagedVersion  string // version from managed libexec/tmux/current when Managed == true
	MeetsFloor      bool
	Source          string // releases.TmuxSourceManaged | releases.TmuxSourceSystem | ""
	BinPath         string
	HexokitFeatures []string // parsed comma-separated #{hexokit_features} (nil on stock tmux)
}

// probeTmuxStatus inspects shll-managed tmux (under home) first and falls back
// to non-managed PATH tmux when no managed tmux is installed.
func probeTmuxStatus(ctx context.Context, home string) tmuxStatus {
	if ctx == nil {
		ctx = context.Background()
	}

	if managedVer, ok := releases.InstalledVersion(home, releases.TmuxBinaryName, releases.TmuxBinaryName); ok {
		managedBin := filepath.Join(releases.BinDir(home), releases.TmuxBinaryName)
		ver, meets := probeTmuxBinaryVersion(ctx, managedBin, managedVer)
		if ver != "" {
			return tmuxStatus{
				Installed:       true,
				Managed:         true,
				Version:         ver,
				ManagedVersion:  managedVer,
				MeetsFloor:      meets,
				Source:          releases.TmuxSourceManaged,
				BinPath:         managedBin,
				HexokitFeatures: probeTmuxFeatures(ctx, managedBin),
			}
		}
	}

	if sysPath := proc.Path(releases.TmuxBinaryName); sysPath != "" && !isUnderDir(sysPath, home) {
		subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
		out, err := proc.Run(subCtx, sysPath, "-V")
		cancel()
		if err == nil {
			ver, meets := releases.TmuxVersionMeetsFloor(string(out))
			if ver != "" {
				return tmuxStatus{
					Installed:       true,
					Managed:         false,
					Version:         ver,
					MeetsFloor:      meets,
					Source:          releases.TmuxSourceSystem,
					BinPath:         sysPath,
					HexokitFeatures: probeTmuxFeatures(ctx, sysPath),
				}
			}
		}
	}

	return tmuxStatus{}
}

func probeTmuxBinaryVersion(ctx context.Context, binPath, fallbackVer string) (ver string, meets bool) {
	subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
	out, err := proc.Run(subCtx, binPath, "-V")
	cancel()
	if err == nil {
		ver, meets = releases.TmuxVersionMeetsFloor(string(out))
		if ver != "" {
			return ver, meets
		}
	} else if !errors.Is(err, proc.ErrNotFound) {
		return "", false
	}
	return releases.TmuxVersionMeetsFloor(releases.TmuxBinaryName + " " + fallbackVer)
}

// hexomuxStatus captures the detected hexomux installation (managed or system PATH).
type hexomuxStatus struct {
	Installed      bool   // true when hexomux is found (managed or system PATH)
	Managed        bool   // true when managed libexec/hexomux/current has hexomux + hexomuxd and both bin/ symlinks and VersionOK
	DaemonPresent  bool   // true when hexomuxd is present alongside managed hexomux
	VersionOK      bool   // true when `hexomux --version` exited 0 and normalized to non-empty version
	Version        string // normalized `hexomux --version` output (e.g. "v0.1.3")
	ManagedVersion string // version dir name from libexec/hexomux/current when managed layout exists
	Source         string // releases.HexomuxSourceManaged | releases.HexomuxSourceSystem | ""
	BinPath        string
}

// probeHexomuxStatus inspects shll-managed hexomux (under home) first and falls
// back to non-managed PATH hexomux when no managed hexomux binary is present.
func probeHexomuxStatus(ctx context.Context, home string) hexomuxStatus {
	if ctx == nil {
		ctx = context.Background()
	}

	if managedVer, ok := releases.InstalledVersion(home, releases.HexomuxBinaryName, releases.HexomuxBinaryName); ok {
		managedBin := filepath.Join(releases.BinDir(home), releases.HexomuxBinaryName)
		if info, err := os.Stat(managedBin); err == nil && info.Mode().IsRegular() {
			_, daemonOK := releases.HexomuxInstalled(home)
			ver, verOK := probeHexomuxVersion(ctx, managedBin)
			return hexomuxStatus{
				Installed:      true,
				Managed:        daemonOK && verOK,
				DaemonPresent:  daemonOK,
				VersionOK:      verOK,
				Version:        ver,
				ManagedVersion: managedVer,
				Source:         releases.HexomuxSourceManaged,
				BinPath:        managedBin,
			}
		}
	}

	if sysPath := proc.Path(releases.HexomuxBinaryName); sysPath != "" && !isUnderDir(sysPath, home) {
		ver, verOK := probeHexomuxVersion(ctx, sysPath)
		return hexomuxStatus{
			Installed: true,
			Managed:   false,
			VersionOK: verOK,
			Version:   ver,
			Source:    releases.HexomuxSourceSystem,
			BinPath:   sysPath,
		}
	}

	return hexomuxStatus{}
}

func probeHexomuxVersion(ctx context.Context, binPath string) (string, bool) {
	return probeNormalizedBinaryVersion(ctx, binPath)
}

func probeNormalizedBinaryVersion(ctx context.Context, binPath string) (string, bool) {
	out, err := probeVersionByName(ctx, binPath)
	if err != nil {
		return "", false
	}
	ver := normalizeVersion(string(out))
	if ver == "" {
		return "", false
	}
	return ver, true
}

// hexokitGridStatus captures the detected hexokit-grid canary installation
// (managed under SHLL_HOME or system PATH).
type hexokitGridStatus struct {
	Installed      bool   // true when hexokit-grid is found (managed or system PATH)
	Managed        bool   // true when managed libexec/hexokit-grid/current, bin/{hexokit-grid,xk-grid}, and VersionOK hold
	AliasPresent   bool   // true when bin/xk-grid symlink resolves alongside bin/hexokit-grid
	VersionOK      bool   // true when `--version` exited 0 and normalized to non-empty version
	Version        string // normalized `--version` output (e.g. "v4.1.0-grid.3")
	ManagedVersion string // version dir name from libexec/hexokit-grid/current when managed layout exists
	Source         string // releases.HexokitGridSourceManaged | releases.HexokitGridSourceSystem | ""
	BinPath        string
}

// probeHexokitGridStatus inspects shll-managed hexokit-grid (under home) first
// and falls back to non-managed PATH hexokit-grid / xk-grid when no managed
// hexokit-grid binary is present.
func probeHexokitGridStatus(ctx context.Context, home string) hexokitGridStatus {
	if ctx == nil {
		ctx = context.Background()
	}

	if managedVer, ok := releases.InstalledVersion(home, releases.HexokitGridBinaryName, releases.HexokitGridBinaryName); ok {
		managedBin := filepath.Join(releases.BinDir(home), releases.HexokitGridBinaryName)
		if info, err := os.Stat(managedBin); err == nil && info.Mode().IsRegular() {
			_, aliasOK := releases.HexokitGridInstalled(home)
			ver, verOK := probeNormalizedBinaryVersion(ctx, managedBin)
			return hexokitGridStatus{
				Installed:      true,
				Managed:        aliasOK && verOK,
				AliasPresent:   aliasOK,
				VersionOK:      verOK,
				Version:        ver,
				ManagedVersion: managedVer,
				Source:         releases.HexokitGridSourceManaged,
				BinPath:        managedBin,
			}
		}
	}

	for _, name := range []string{releases.HexokitGridBinaryName, releases.HexokitGridAliasName} {
		if sysPath := proc.Path(name); sysPath != "" && !isUnderDir(sysPath, home) {
			ver, verOK := probeNormalizedBinaryVersion(ctx, sysPath)
			return hexokitGridStatus{
				Installed: true,
				Managed:   false,
				VersionOK: verOK,
				Version:   ver,
				Source:    releases.HexokitGridSourceSystem,
				BinPath:   sysPath,
			}
		}
	}

	return hexokitGridStatus{}
}

// probeTmuxFeatures queries #{hexokit_features} on binPath using an isolated
// ephemeral socket inside a temporary directory so live tmux servers are never
// touched and no socket files remain in /tmp/tmux-<uid>/. Degrades to nil on
// error, timeout, or stock tmux (empty output).
func probeTmuxFeatures(ctx context.Context, binPath string) []string {
	if binPath == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tmpDir, err := os.MkdirTemp("", tmuxProbeDirPattern)
	if err != nil {
		return nil
	}
	defer os.RemoveAll(tmpDir)

	sockPath := filepath.Join(tmpDir, tmuxProbeSockName)
	subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()

	stdout, _, code, runErr := proc.RunCapturedEnv(
		subCtx,
		tmuxProbeScrubEnv,
		binPath,
		"-S", sockPath,
		"-f", tmuxNullConfig,
		"start-server", ";",
		"display-message", "-p", tmuxFeaturesFormat, ";",
		"kill-server",
	)
	if runErr != nil || code != 0 {
		return nil
	}
	return parseTmuxFeatures(string(stdout))
}

func parseTmuxFeatures(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var features []string
	for _, tok := range strings.Split(trimmed, ",") {
		if f := strings.TrimSpace(tok); f != "" {
			features = append(features, f)
		}
	}
	if len(features) == 0 {
		return nil
	}
	return features
}

// runPostUpdateHook executes a direct tool's PostUpdate hook after an atomic
// swap. For hexokit it probes `<shll-bin>/hexokit update --help` for
// `--post-swap`; when advertised it runs `hexokit update --post-swap`,
// otherwise it falls back to `hexokit daemon restart --if-running`.
func runPostUpdateHook(ctx context.Context, home string, stdout, stderr io.Writer, cmdPrefix string, t Tool) {
	if len(t.PostUpdate) == 0 {
		return
	}
	bin := t.PostUpdate[0]
	if home != "" {
		candidate := filepath.Join(releases.BinDir(home), bin)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			bin = candidate
		}
	}

	argv := append([]string{bin}, t.PostUpdate[1:]...)
	if t.Name == hexokitToolName || t.Name == hexokitGridToolName {
		helpCtx, cancel := context.WithTimeout(ctx, versionTimeout)
		out, err := proc.Run(helpCtx, bin, "update", "--help")
		cancel()
		if err == nil && strings.Contains(string(out), postSwapFlag) {
			argv = []string{bin, "update", postSwapFlag}
		} else {
			argv = []string{bin, "daemon", "restart", "--if-running"}
		}
	}

	code, err := runStreamedChildEnv(ctx, stdout, stderr, prependPathEnv(home), argv...)
	if err != nil {
		fmt.Fprintf(stderr, "%s: "+postUpdateHookWarnFmt+"\n", cmdPrefix, t.Name, err)
		return
	}
	if code != 0 {
		fmt.Fprintf(stderr, "%s: "+postUpdateHookExitFmt+"\n", cmdPrefix, t.Name, code)
	}
}

// cleanupLegacyBrewFormulas uninstalls any legacy Homebrew tap formulas for the
// given formula list when sahil87/tap is tapped. Best-effort: logs a migration
// note on success and warns on failure without failing the run. Returns the
// formulas that were successfully uninstalled.
func cleanupLegacyBrewFormulas(ctx context.Context, home string, stdout, stderr io.Writer, cmdPrefix string, formulas []string) []string {
	if len(formulas) == 0 || !hasLegacyBrewTap(ctx) {
		return nil
	}
	binDir := releases.BinDir(home)
	var uninstalled []string
	for _, formula := range formulas {
		if formula == "" {
			continue
		}
		installed, _ := probeInstalledVersion(ctx, formula)
		if !installed {
			continue
		}
		code, err := runStreamedChildEnv(ctx, stdout, stderr, brewQuietEnv, brewBinary, "uninstall", "--ignore-dependencies", formula)
		if err != nil || code != 0 {
			fmt.Fprintf(stderr, "%s: "+legacyBrewCleanWarn+"\n", cmdPrefix, formula)
			continue
		}
		fmt.Fprintf(stdout, legacyBrewCleanedFmt+"\n", formula, binDir)
		uninstalled = append(uninstalled, formula)
	}
	return uninstalled
}

// pathContainsDir reports whether dir appears as an entry in pathEnv (a
// filepath.ListSeparator-delimited PATH string).
func pathContainsDir(pathEnv, dir string) bool {
	if pathEnv == "" || dir == "" {
		return false
	}
	want := filepath.Clean(dir)
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry == "" {
			continue
		}
		if filepath.Clean(entry) == want {
			return true
		}
	}
	return false
}

// probeInstalledVersionAny resolves a tool's installed version across direct
// managed layout, PATH `--version` probe (or delegated Probe), and optional
// Homebrew fallback (only when sahil87/tap is tapped). If hasLegacyTap is nil,
// falls back to hasLegacyBrewTap(ctx). Used by Brew-free `check-updates` and
// `changelog`.
func probeInstalledVersionAny(ctx context.Context, home string, t Tool, hasLegacyTap func() bool) (installed bool, version string) {
	tapPresent := func() bool {
		if hasLegacyTap != nil {
			return hasLegacyTap()
		}
		return hasLegacyBrewTap(ctx)
	}
	if t.Probe != nil {
		return probeToolInstalledVersion(ctx, t)
	}
	if home != "" {
		if ver, ok := releases.InstalledVersion(home, t.Name, t.primaryBinary()); ok {
			return true, changelog.NormalizeVer(ver)
		}
	}
	if t.Name == shllTargetToken {
		if tapPresent() {
			if ok, ver := probeInstalledVersion(ctx, shllFormula); ok {
				return true, changelog.NormalizeVer(ver)
			}
		}
		if v := shllSelfVersion(); v != "" && !strings.EqualFold(v, "dev") {
			return true, changelog.NormalizeVer(v)
		}
		return false, ""
	}
	if out, err := probeToolVersion(ctx, t); err == nil {
		if v := normalizeVersion(string(out)); v != "" {
			return true, changelog.NormalizeVer(v)
		}
	}
	if t.brewManaged() && tapPresent() {
		if ok, ver := probeInstalledVersion(ctx, t.Formula); ok {
			return true, changelog.NormalizeVer(ver)
		}
	}
	return false, ""
}

// isDirectToolInstalled reports whether t is installed in <home>/libexec/ or
// runnable on PATH via `<tool> --version`.
func isDirectToolInstalled(ctx context.Context, home string, t Tool) bool {
	if home != "" {
		if _, ok := releases.InstalledVersion(home, t.Name, t.primaryBinary()); ok {
			return true
		}
	}
	return toolInstalled(ctx, t)
}

// isBrewCellarTool reports whether tool is NOT direct-managed under home and
// resolves on PATH to a Homebrew /Cellar/ path. Used by `shll doctor` to scope
// brew-trust warnings strictly to Homebrew-managed installs.
func isBrewCellarTool(home string, tool Tool) bool {
	if !tool.brewManaged() {
		return false
	}
	if home != "" {
		if _, ok := releases.InstalledVersion(home, tool.Name, tool.primaryBinary()); ok {
			return false
		}
	}
	for _, name := range tool.probeNames() {
		p := proc.Path(name)
		if p == "" {
			continue
		}
		resolved, err := evalSymlinksFunc(p)
		if err != nil {
			resolved = p
		}
		if strings.Contains(filepath.ToSlash(resolved), brewCellarSegment) {
			return true
		}
	}
	return false
}
