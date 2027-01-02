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

	gmuxGridManagedSkipFmt = "note: gmux skipped — managed by Grid at %s (%s); leaving Grid's pinned gmux + gmuxd pair untouched (upgrade through Grid)"
	gmuxGridShadowNoteFmt  = "note: Grid-managed %s at %s precedes %s on PATH — standalone gmux in %s stays independent while Grid's pinned gmux + gmuxd pair remains untouched"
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

// gmuxStatus captures the detected gmux installation (standalone shll-managed,
// Grid-managed, or system PATH).
type gmuxStatus struct {
	Installed            bool   // true when gmux is found (managed, Grid-managed, or system PATH)
	Managed              bool   // true when managed libexec/gmux/current has gmux + gmuxd, both bin/ symlinks match, and VersionOK
	GridManaged          bool   // true when active gmux/gmuxd is owned by Grid and no standalone shll-managed pair owns it
	GridManagedReason    string // human-readable ownership reason from releases.ClassifyGmuxPath
	DaemonPresent        bool   // true when gmuxd binary and matching bin/gmuxd symlink are present alongside managed gmux
	VersionOK            bool   // true when `gmux --version` exited 0 and normalized to non-empty version
	Version              string // normalized `gmux --version` output (e.g. "v0.1.4")
	ManagedVersion       string // version dir name from libexec/gmux/current when managed layout exists
	Source               string // releases.GmuxSourceManaged | releases.GmuxSourceGridManaged | releases.GmuxSourceSystem | ""
	BinPath              string
	ShadowedBy           string // non-empty when managed gmux exists but another gmux precedes shll/bin on PATH
	ShadowedByGrid       bool   // true when ShadowedBy classifies as Grid-managed
	DaemonShadowedBy     string // non-empty when managed gmuxd exists but another gmuxd precedes shll/bin on PATH
	DaemonShadowedByGrid bool   // true when DaemonShadowedBy classifies as Grid-managed
}

// probeGmuxStatus inspects shll-managed gmux (under home) first and falls back
// to non-managed PATH gmux using os.Getenv.
func probeGmuxStatus(ctx context.Context, home string) gmuxStatus {
	return probeGmuxStatusWithEnv(ctx, os.Getenv, home)
}

// probeGmuxStatusWithEnv inspects shll-managed gmux (under home) first, applies
// the shared SHL-261 standalone ownership rules against env, and falls back to
// Grid-managed or system PATH gmux when no standalone shll-managed install is
// present.
func probeGmuxStatusWithEnv(ctx context.Context, env func(string) string, home string) gmuxStatus {
	if ctx == nil {
		ctx = context.Background()
	}
	if env == nil {
		env = os.Getenv
	}

	// Fail-closed: if <home>/bin/gmux or <home>/bin/gmuxd exists and resolves
	// into a Grid-managed path (e.g. symlink to Grid.app or GRID_GMUX_CACHE_DIR,
	// or SHLL_HOME inside a Grid root), classify as Grid-managed so shll never
	// modifies or unlinks Grid's version-locked pair.
	if home != "" {
		for _, binName := range []string{releases.GmuxBinaryName, releases.GmuxDaemonName} {
			candidate := filepath.Join(releases.BinDir(home), binName)
			if _, err := os.Lstat(candidate); err != nil {
				continue
			}
			if own, reason := releases.ClassifyGmuxPath(candidate, home, env); own == releases.GmuxOwnershipGridManaged {
				ver, verOK := probeGmuxVersion(ctx, filepath.Join(releases.BinDir(home), releases.GmuxBinaryName))
				return gmuxStatus{
					Installed:         true,
					Managed:           false,
					GridManaged:       true,
					GridManagedReason: reason,
					VersionOK:         verOK,
					Version:           ver,
					Source:            releases.GmuxSourceGridManaged,
					BinPath:           candidate,
				}
			}
		}
	}

	if managedVer, ok := releases.InstalledVersion(home, releases.GmuxBinaryName, releases.GmuxBinaryName); ok {
		managedBin := filepath.Join(releases.BinDir(home), releases.GmuxBinaryName)
		libBin := filepath.Join(releases.ToolLibexecDir(home, releases.GmuxBinaryName), managedVer, releases.GmuxBinaryName)
		if own, reason := releases.ClassifyGmuxPath(libBin, home, env); own == releases.GmuxOwnershipGridManaged {
			ver, verOK := probeGmuxVersion(ctx, libBin)
			return gmuxStatus{
				Installed:         true,
				Managed:           false,
				GridManaged:       true,
				GridManagedReason: reason,
				VersionOK:         verOK,
				Version:           ver,
				Source:            releases.GmuxSourceGridManaged,
				BinPath:           libBin,
			}
		}
		binInfo, binErr := os.Stat(managedBin)
		libInfo, libErr := os.Stat(libBin)
		if binErr == nil && binInfo.Mode().IsRegular() && libErr == nil && os.SameFile(libInfo, binInfo) {
			_, daemonOK := releases.GmuxInstalled(home)
			ver, verOK := probeGmuxVersion(ctx, managedBin)
			shadow := ""
			shadowedByGrid := false
			gridReason := ""
			if p := proc.Path(releases.GmuxBinaryName); p != "" && !isUnderDir(p, home) {
				shadow = p
				if own, reason := releases.ClassifyGmuxPath(p, home, env); own == releases.GmuxOwnershipGridManaged {
					shadowedByGrid = true
					gridReason = reason
				}
			}
			daemonShadow := ""
			daemonShadowedByGrid := false
			if p := proc.Path(releases.GmuxDaemonName); p != "" && !isUnderDir(p, home) {
				daemonShadow = p
				if own, reason := releases.ClassifyGmuxPath(p, home, env); own == releases.GmuxOwnershipGridManaged {
					daemonShadowedByGrid = true
					if gridReason == "" {
						gridReason = reason
					}
				}
			}
			return gmuxStatus{
				Installed:            true,
				Managed:              daemonOK && verOK,
				GridManagedReason:    gridReason,
				DaemonPresent:        daemonOK,
				VersionOK:            verOK,
				Version:              ver,
				ManagedVersion:       managedVer,
				Source:               releases.GmuxSourceManaged,
				BinPath:              managedBin,
				ShadowedBy:           shadow,
				ShadowedByGrid:       shadowedByGrid,
				DaemonShadowedBy:     daemonShadow,
				DaemonShadowedByGrid: daemonShadowedByGrid,
			}
		}
		// Managed libexec exists, but bin/gmux is missing or colliding with a foreign file.
		return gmuxStatus{
			Installed:      true,
			Managed:        false,
			DaemonPresent:  false,
			VersionOK:      false,
			ManagedVersion: managedVer,
			Source:         releases.GmuxSourceManaged,
			BinPath:        managedBin,
		}
	}

	if sysPath := proc.Path(releases.GmuxBinaryName); sysPath != "" && !isUnderDir(sysPath, home) {
		ver, verOK := probeGmuxVersion(ctx, sysPath)
		if own, reason := releases.ClassifyGmuxPath(sysPath, home, env); own == releases.GmuxOwnershipGridManaged {
			return gmuxStatus{
				Installed:         true,
				Managed:           false,
				GridManaged:       true,
				GridManagedReason: reason,
				VersionOK:         verOK,
				Version:           ver,
				Source:            releases.GmuxSourceGridManaged,
				BinPath:           sysPath,
			}
		}
		if dPath := proc.Path(releases.GmuxDaemonName); dPath != "" && !isUnderDir(dPath, home) {
			if own, reason := releases.ClassifyGmuxPath(dPath, home, env); own == releases.GmuxOwnershipGridManaged {
				return gmuxStatus{
					Installed:         true,
					Managed:           false,
					GridManaged:       true,
					GridManagedReason: reason,
					VersionOK:         verOK,
					Version:           ver,
					Source:            releases.GmuxSourceGridManaged,
					BinPath:           dPath,
				}
			}
		}
		return gmuxStatus{
			Installed: true,
			Managed:   false,
			VersionOK: verOK,
			Version:   ver,
			Source:    releases.GmuxSourceSystem,
			BinPath:   sysPath,
		}
	}

	if dPath := proc.Path(releases.GmuxDaemonName); dPath != "" && !isUnderDir(dPath, home) {
		if own, reason := releases.ClassifyGmuxPath(dPath, home, env); own == releases.GmuxOwnershipGridManaged {
			return gmuxStatus{
				Installed:         false,
				Managed:           false,
				GridManaged:       true,
				GridManagedReason: reason,
				Source:            releases.GmuxSourceGridManaged,
				BinPath:           dPath,
			}
		}
	}

	return gmuxStatus{}
}

func probeGmuxVersion(ctx context.Context, binPath string) (string, bool) {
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

// gridStatus captures the detected stable Grid + Gridd installation (managed
// under SHLL_HOME or system PATH).
type gridStatus struct {
	Installed         bool   // true when grid is found (managed or system PATH)
	Managed           bool   // true when managed libexec/grid/current, matching bin/grid symlink, and VersionOK hold
	LinkValid         bool   // true when bin/grid resolves to libexec/grid/<ver>/grid
	VersionOK         bool   // true when `grid --version` exited 0 and normalized to non-empty version
	Version           string // normalized `grid --version` output (e.g. "v0.1.0")
	ManagedVersion    string // version dir name from libexec/grid/current when managed layout exists
	Source            string // releases.GridSourceManaged | releases.GridSourceSystem | ""
	BinPath           string
	ShadowedBy        string // non-empty when managed grid exists but another grid precedes shll/bin on PATH
	GriddPresent      bool   // true when bin/gridd exists (via Lstat) or system PATH gridd is found
	GriddManaged      bool   // true when GriddAligned && GriddVersionOK
	GriddLinkValid    bool   // true when bin/gridd resolves to libexec/grid/<ver>/gridd
	GriddAligned      bool   // true when bin/grid and bin/gridd both resolve to libexec/grid/<ver>/
	GriddVersionOK    bool   // true when `gridd --version` exited 0 and normalized to non-empty version
	GriddVersion      string // normalized `gridd --version` output
	GriddBinPath      string
	GriddShadowedBy   string // non-empty when managed gridd exists but another gridd precedes shll/bin on PATH
	CodeBridgePresent bool   // true when code-bridge/{grid-code-bridge.vsix,VERSION} exist under libexec/grid/<ver>/
}

// probeGridStatus inspects shll-managed grid/gridd (under home) first and falls
// back to non-managed PATH grid when no managed grid layout is present.
func probeGridStatus(ctx context.Context, home string) gridStatus {
	if ctx == nil {
		ctx = context.Background()
	}

	griddLink := releases.GriddLinkPresent(home)
	griddBin := filepath.Join(releases.BinDir(home), releases.GriddBinaryName)

	if managedVer, ok := releases.InstalledVersion(home, releases.GridBinaryName, releases.GridBinaryName); ok {
		managedBin := filepath.Join(releases.BinDir(home), releases.GridBinaryName)
		_, linkOK := releases.GridInstalled(home)
		codeBridge := releases.GridCodeBridgeInstalled(home, managedVer)
		if linkOK {
			ver, verOK := probeNormalizedBinaryVersion(ctx, managedBin)
			shadow := ""
			if p := proc.Path(releases.GridBinaryName); p != "" && !isUnderDir(p, home) {
				shadow = p
			}
			st := gridStatus{
				Installed:         true,
				Managed:           verOK,
				LinkValid:         true,
				VersionOK:         verOK,
				Version:           ver,
				ManagedVersion:    managedVer,
				Source:            releases.GridSourceManaged,
				BinPath:           managedBin,
				ShadowedBy:        shadow,
				GriddPresent:      griddLink,
				CodeBridgePresent: codeBridge,
			}
			if griddLink {
				_, aligned := releases.GriddInstalled(home)
				st.GriddLinkValid = aligned
				st.GriddAligned = aligned
				st.GriddBinPath = griddBin
				if p := proc.Path(releases.GriddBinaryName); p != "" && !isUnderDir(p, home) {
					st.GriddShadowedBy = p
				}
				if aligned {
					gVer, gVerOK := probeNormalizedBinaryVersion(ctx, griddBin)
					st.GriddVersion = gVer
					st.GriddVersionOK = gVerOK
					st.GriddManaged = gVerOK
				} else if info, statErr := os.Stat(griddBin); statErr == nil && info.Mode().IsRegular() {
					gVer, gVerOK := probeNormalizedBinaryVersion(ctx, griddBin)
					st.GriddVersion = gVer
					st.GriddVersionOK = gVerOK
				}
			}
			return st
		}
		// Managed libexec exists, but bin/grid is missing or colliding with a foreign file.
		st := gridStatus{
			Installed:         true,
			Managed:           false,
			LinkValid:         false,
			VersionOK:         false,
			ManagedVersion:    managedVer,
			Source:            releases.GridSourceManaged,
			BinPath:           managedBin,
			GriddPresent:      griddLink,
			CodeBridgePresent: codeBridge,
		}
		if griddLink {
			st.GriddBinPath = griddBin
		}
		return st
	}

	if sysPath := proc.Path(releases.GridBinaryName); sysPath != "" && !isUnderDir(sysPath, home) {
		ver, verOK := probeNormalizedBinaryVersion(ctx, sysPath)
		st := gridStatus{
			Installed: true,
			Managed:   false,
			VersionOK: verOK,
			Version:   ver,
			Source:    releases.GridSourceSystem,
			BinPath:   sysPath,
		}
		if griddLink {
			st.GriddPresent = true
			st.GriddBinPath = griddBin
		} else if sysGridd := proc.Path(releases.GriddBinaryName); sysGridd != "" && !isUnderDir(sysGridd, home) {
			gVer, gVerOK := probeNormalizedBinaryVersion(ctx, sysGridd)
			st.GriddPresent = true
			st.GriddVersion = gVer
			st.GriddVersionOK = gVerOK
			st.GriddBinPath = sysGridd
		}
		return st
	}

	if griddLink {
		return gridStatus{
			GriddPresent: true,
			GriddBinPath: griddBin,
		}
	}

	return gridStatus{}
}

// gridDesktopStatus captures the detected packaged Grid desktop app state
// (statelessly derived from disk).
type gridDesktopStatus struct {
	Installed   bool
	Managed     bool
	Version     string
	Source      string
	RefusalNote string
	BinPath     string
}

func probeGridDesktopStatus(env func(string) string, home string) gridDesktopStatus {
	if ver, ok := releases.GridDesktopInstalled(home); ok {
		return gridDesktopStatus{
			Installed: true,
			Managed:   true,
			Version:   normalizeVersion(ver),
			Source:    releases.GridSourceManaged,
			BinPath:   releases.GridDesktopPath(home),
		}
	}
	st := gridDesktopStatus{}
	if err := releases.CheckGridDesktopPrereq(env); err != nil {
		st.RefusalNote = err.Error()
	}
	return st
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
	if t.Name == hexokitToolName || t.Name == gridToolName {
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
	if t.Name == gridDesktopToolName {
		if ver, ok := releases.GridDesktopInstalled(home); ok {
			return true, changelog.NormalizeVer(ver)
		}
		return false, ""
	}
	if t.Name == griddToolName {
		if ver, ok := releases.GriddInstalled(home); ok {
			return true, changelog.NormalizeVer(ver)
		}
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
