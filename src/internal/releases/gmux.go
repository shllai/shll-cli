package releases

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// GmuxRepo is the GitHub repository under shllai hosting gmux releases.
	GmuxRepo = "gmux"

	// GmuxTarballPattern is the release archive filename template for gmux.
	// Omits the leading 'v' in {version} (e.g. gmux-0.1.4-linux-amd64.tar.gz).
	GmuxTarballPattern = "gmux-{version}-{os}-{arch}.tar.gz"
	// GmuxBinaryName is the gmux client CLI binary name.
	GmuxBinaryName = "gmux"
	// GmuxDaemonName is the gmux per-workspace daemon companion binary name.
	GmuxDaemonName = "gmuxd"

	// GmuxSourceSystem, GmuxSourceManaged, and GmuxSourceGridManaged identify
	// the gmux install origin.
	GmuxSourceSystem      = TmuxSourceSystem
	GmuxSourceManaged     = TmuxSourceManaged
	GmuxSourceGridManaged = "grid-managed"

	// EnvGridGmuxCacheDir is Grid's explicit pinned gmux cache directory override,
	// shared with shllai/gmux's standalone ownership classifier (SHL-261) and
	// Grid's scripts/ensure-pinned-gmux.sh.
	EnvGridGmuxCacheDir = "GRID_GMUX_CACHE_DIR"
	envXDGCache         = "XDG_CACHE_HOME"

	gridAppBundleComponent = "Grid.app"
	gridMarkerManaged      = ".grid-managed"
	gridMarkerPinnedEnv    = "pinned-version.env"
	gridMarkerSearchDepth  = 3
)

// GmuxOwnership classifies who owns a gmux or gmuxd executable path.
// Shared with shllai/gmux's standalone update ownership rules (SHL-261).
type GmuxOwnership string

const (
	// GmuxOwnershipGridManaged indicates Grid owns this version-locked gmux + gmuxd pair.
	GmuxOwnershipGridManaged GmuxOwnership = GmuxSourceGridManaged
	// GmuxOwnershipShllManaged indicates a standalone shll-managed install under SHLL_HOME.
	GmuxOwnershipShllManaged GmuxOwnership = GmuxSourceManaged
	// GmuxOwnershipSystem indicates a non-Grid, non-shll binary (e.g. /usr/local/bin/gmux).
	GmuxOwnershipSystem GmuxOwnership = GmuxSourceSystem
	// GmuxOwnershipUnmanaged indicates a symlink of uncertain ownership (e.g. shll/bin symlink
	// resolving outside shll to a foreign/dev binary).
	GmuxOwnershipUnmanaged GmuxOwnership = "unmanaged"
)

// GmuxSpec returns the release packaging spec for shll-managed gmux
// (both the gmux CLI and the gmuxd daemon binaries at archive root).
func GmuxSpec() ToolSpec {
	return ToolSpec{
		Name:           GmuxBinaryName,
		Repo:           GmuxRepo,
		TarballPattern: GmuxTarballPattern,
		Binaries:       []string{GmuxBinaryName, GmuxDaemonName},
		Symlinks: []SymlinkSpec{
			{LinkName: GmuxBinaryName, TargetBin: GmuxBinaryName},
			{LinkName: GmuxDaemonName, TargetBin: GmuxDaemonName},
		},
	}
}

// GmuxInstalled reports whether shll-managed gmux is completely installed under
// home: <home>/libexec/gmux/current must resolve to a valid version directory
// <ver>, both gmux and gmuxd must exist as regular files under
// <home>/libexec/gmux/<ver>/, and both <home>/bin/gmux and <home>/bin/gmuxd
// must resolve to those exact managed files (rejecting foreign colliding files
// or symlinks).
func GmuxInstalled(home string) (string, bool) {
	ver, ok := InstalledVersion(home, GmuxBinaryName, GmuxBinaryName)
	if !ok {
		return "", false
	}
	verDir := filepath.Join(ToolLibexecDir(home, GmuxBinaryName), ver)
	binDir := BinDir(home)
	for _, bin := range []string{GmuxBinaryName, GmuxDaemonName} {
		libInfo, err := os.Stat(filepath.Join(verDir, bin))
		if err != nil || !libInfo.Mode().IsRegular() {
			return "", false
		}
		binInfo, err := os.Stat(filepath.Join(binDir, bin))
		if err != nil || !binInfo.Mode().IsRegular() || !os.SameFile(libInfo, binInfo) {
			return "", false
		}
	}
	return ver, true
}

// GmuxGridManagedRoots returns the directory roots Grid uses for version-locked
// gmux + gmuxd pairs, mirroring shllai/gmux's UpdateEnv::grid_managed_roots.
func GmuxGridManagedRoots(env func(string) string) []string {
	if env == nil {
		env = os.Getenv
	}
	var roots []string
	if explicit := strings.TrimSpace(env(EnvGridGmuxCacheDir)); explicit != "" {
		roots = append(roots, filepath.Clean(explicit))
	}
	home := strings.TrimSpace(env(envHome))
	if cacheHome := strings.TrimSpace(env(envXDGCache)); cacheHome != "" {
		roots = append(roots, filepath.Join(filepath.Clean(cacheHome), "grid"))
	} else if home != "" {
		roots = append(roots, filepath.Join(filepath.Clean(home), ".cache", "grid"))
	}
	if dataHome := strings.TrimSpace(env(envXDGData)); dataHome != "" {
		roots = append(roots, filepath.Join(filepath.Clean(dataHome), "grid"))
	} else if home != "" {
		roots = append(roots, filepath.Join(filepath.Clean(home), ".local", "share", "grid"))
	}
	if home != "" {
		cleanHome := filepath.Clean(home)
		roots = append(roots,
			filepath.Join(cleanHome, "Library", "Caches", "grid"),
			filepath.Join(cleanHome, "Library", "Application Support", "Grid"),
		)
	}
	return roots
}

// ClassifyGmuxPath determines the ownership of a gmux/gmuxd binary path using
// the exact fail-closed precedence shared with shllai/gmux (SHL-261):
//  1. Grid-managed check FIRST across both raw path and canonical symlink target:
//     - under any GmuxGridManagedRoots(env) directory
//     - path contains "Grid.app"
//     - path contains adjacent components grid/gmux, grid/bin, or grid/libexec
//     - regular file ".grid-managed" or "pinned-version.env" in the binary's
//       directory or up to 2 ancestor directories
//  2. Standalone shll-managed check: canonical target must resolve inside
//     <shllHome>/libexec or <shllHome>/bin (or adjacent shll/libexec, shll/bin);
//     a symlink inside shll resolving outside shll is GmuxOwnershipUnmanaged.
//  3. Otherwise GmuxOwnershipSystem.
func ClassifyGmuxPath(binPath, shllHome string, env func(string) string) (GmuxOwnership, string) {
	if strings.TrimSpace(binPath) == "" {
		return GmuxOwnershipSystem, ""
	}
	if env == nil {
		env = os.Getenv
	}

	rawClean := filepath.Clean(binPath)
	resolved := rawClean
	if eval, err := filepath.EvalSymlinks(rawClean); err == nil && eval != "" {
		resolved = filepath.Clean(eval)
	}

	candidates := []string{rawClean}
	if resolved != rawClean {
		candidates = append(candidates, resolved)
	}

	// 1. Grid-managed ownership check (highest priority, fail-closed).
	for _, root := range GmuxGridManagedRoots(env) {
		canonRoot := root
		if eval, err := filepath.EvalSymlinks(root); err == nil && eval != "" {
			canonRoot = filepath.Clean(eval)
		}
		for _, cand := range candidates {
			if pathWithinDir(cand, root) || pathWithinDir(cand, canonRoot) {
				return GmuxOwnershipGridManaged, fmt.Sprintf("located under Grid directory %s", root)
			}
		}
	}

	for _, cand := range candidates {
		if pathHasComponent(cand, gridAppBundleComponent) {
			return GmuxOwnershipGridManaged, "bundled inside Grid.app"
		}
		if pathHasAdjacentComponents(cand, "grid", "gmux") ||
			pathHasAdjacentComponents(cand, "grid", "bin") ||
			pathHasAdjacentComponents(cand, "grid", "libexec") {
			return GmuxOwnershipGridManaged, fmt.Sprintf("located under Grid-managed path %s", cand)
		}
		if marker := findGridMarkerNear(cand); marker != "" {
			return GmuxOwnershipGridManaged, fmt.Sprintf("Grid ownership marker present at %s", marker)
		}
	}

	// 2. Standalone shll-managed check: canonical target must itself live inside shll.
	resolvedInShll := isShllManagedGmuxPath(resolved, shllHome)
	rawInShll := isShllManagedGmuxPath(rawClean, shllHome)
	if resolvedInShll {
		return GmuxOwnershipShllManaged, ""
	}
	if rawInShll && !resolvedInShll {
		return GmuxOwnershipUnmanaged, fmt.Sprintf("symlink %s resolves outside shll to %s (uncertain ownership)", rawClean, resolved)
	}

	// 3. Plain system/unmanaged PATH binary.
	return GmuxOwnershipSystem, ""
}

func isShllManagedGmuxPath(p, shllHome string) bool {
	if shllHome != "" {
		cleanHome := filepath.Clean(shllHome)
		bases := []string{cleanHome}
		if eval, err := filepath.EvalSymlinks(cleanHome); err == nil && eval != "" {
			evalClean := filepath.Clean(eval)
			if evalClean != cleanHome {
				bases = append(bases, evalClean)
			}
		}
		for _, base := range bases {
			if pathWithinDir(p, LibexecDir(base)) || pathWithinDir(p, BinDir(base)) {
				return true
			}
		}
	}
	return pathHasAdjacentComponents(p, "shll", "libexec") || pathHasAdjacentComponents(p, "shll", "bin")
}

func pathWithinDir(p, dir string) bool {
	if p == "" || dir == "" {
		return false
	}
	cp := filepath.Clean(p)
	cd := filepath.Clean(dir)
	return cp == cd || strings.HasPrefix(cp, cd+string(filepath.Separator))
}

func pathComponents(p string) []string {
	clean := filepath.ToSlash(filepath.Clean(p))
	var out []string
	for _, seg := range strings.Split(clean, "/") {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

func pathHasComponent(p, want string) bool {
	for _, seg := range pathComponents(p) {
		if seg == want {
			return true
		}
	}
	return false
}

func pathHasAdjacentComponents(p, first, second string) bool {
	segs := pathComponents(p)
	for i := 0; i+1 < len(segs); i++ {
		if segs[i] == first && segs[i+1] == second {
			return true
		}
	}
	return false
}

func findGridMarkerNear(binPath string) string {
	dir := filepath.Dir(binPath)
	for i := 0; i < gridMarkerSearchDepth; i++ {
		if dir == "" || dir == "." {
			break
		}
		for _, marker := range []string{gridMarkerManaged, gridMarkerPinnedEnv} {
			candidate := filepath.Join(dir, marker)
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
				return candidate
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}
