package releases

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// HexokitGridBinaryName is the hexokit-grid canary CLI binary name.
	HexokitGridBinaryName = "hexokit-grid"
	// HexokitGridAliasName is the short command alias symlink for hexokit-grid.
	HexokitGridAliasName = "xk-grid"
	// HexokitGridRepo is the GitHub repository under shllai hosting hexokit-grid prereleases.
	HexokitGridRepo = "hexokit"
	// HexokitGridPrereleaseMarker identifies Grid canary prerelease tags (v*-grid.*).
	HexokitGridPrereleaseMarker = "-grid."
	// HexokitGridTarballPattern is the release archive filename template for hexokit-grid.
	HexokitGridTarballPattern = "hexokit-grid-{version}-{os}-{arch}.tar.gz"

	// HexokitGridSourceSystem and HexokitGridSourceManaged identify the hexokit-grid install origin.
	HexokitGridSourceSystem  = TmuxSourceSystem
	HexokitGridSourceManaged = TmuxSourceManaged
)

// HexokitGridSpec returns the release packaging spec for shll-managed hexokit-grid.
// Its symlinks (bin/hexokit-grid and bin/xk-grid) are strictly isolated from stable
// hexokit's bin/{hexokit,xk,rk,run-kit} symlinks.
func HexokitGridSpec() ToolSpec {
	return ToolSpec{
		Name:             HexokitGridBinaryName,
		Repo:             HexokitGridRepo,
		PrereleaseMarker: HexokitGridPrereleaseMarker,
		TarballPattern:   HexokitGridTarballPattern,
		Binaries:         []string{HexokitGridBinaryName},
		Symlinks: []SymlinkSpec{
			{LinkName: HexokitGridBinaryName, TargetBin: HexokitGridBinaryName},
			{LinkName: HexokitGridAliasName, TargetBin: HexokitGridBinaryName},
		},
	}
}

// HexokitGridInstalled reports whether shll-managed hexokit-grid is completely
// installed under home: <home>/libexec/hexokit-grid/current must resolve to a
// valid version directory <ver>, <home>/libexec/hexokit-grid/<ver>/hexokit-grid
// must exist as a regular file, and both <home>/bin/hexokit-grid and
// <home>/bin/xk-grid must exist and resolve to regular files.
func HexokitGridInstalled(home string) (string, bool) {
	ver, ok := InstalledVersion(home, HexokitGridBinaryName, HexokitGridBinaryName)
	if !ok {
		return "", false
	}
	verDir := filepath.Join(ToolLibexecDir(home, HexokitGridBinaryName), ver)
	libInfo, err := os.Stat(filepath.Join(verDir, HexokitGridBinaryName))
	if err != nil || !libInfo.Mode().IsRegular() {
		return "", false
	}
	binDir := BinDir(home)
	for _, name := range []string{HexokitGridBinaryName, HexokitGridAliasName} {
		binInfo, err := os.Stat(filepath.Join(binDir, name))
		if err != nil || !binInfo.Mode().IsRegular() {
			return "", false
		}
	}
	return ver, true
}

// MatchesPrereleaseTag reports whether tag is a valid prerelease tag matching
// marker (e.g. "v4.1.0-grid.2" for marker "-grid."): requires a leading "v",
// non-empty core and suffix around marker, and no whitespace or "/".
func MatchesPrereleaseTag(tag, marker string) bool {
	if marker == "" || !strings.HasPrefix(tag, "v") {
		return false
	}
	if strings.ContainsAny(tag, " \t\r\n/") {
		return false
	}
	core, suffix, ok := strings.Cut(tag[1:], marker)
	return ok && core != "" && suffix != ""
}

// ComparePrereleaseTags compares two prerelease tags/versions around marker
// (e.g. "v4.1.0-grid.10" vs "v4.1.0-grid.2" with marker "-grid."). Leading "v"
// is optional and ignored. Standard major.minor.patch cores are compared
// numerically (with lexicographic fallback for non-standard cores), and
// all-digit suffixes after marker are compared numerically (with deterministic
// lexicographic fallback). Returns -1, 0, or +1.
func ComparePrereleaseTags(a, b, marker string) int {
	ta := strings.TrimPrefix(strings.TrimSpace(a), "v")
	tb := strings.TrimPrefix(strings.TrimSpace(b), "v")
	if ta == tb {
		return 0
	}
	if marker != "" {
		coreA, sufA, okA := strings.Cut(ta, marker)
		coreB, sufB, okB := strings.Cut(tb, marker)
		if okA && okB && coreA != "" && coreB != "" && sufA != "" && sufB != "" {
			if cmp := comparePrereleaseCore(coreA, coreB); cmp != 0 {
				return cmp
			}
			return comparePrereleaseSuffix(sufA, sufB)
		}
	}
	return strings.Compare(ta, tb)
}

func comparePrereleaseCore(a, b string) int {
	majA, minA, patA, okA := parseThreePartVersion(a)
	majB, minB, patB, okB := parseThreePartVersion(b)
	if okA && okB {
		if majA != majB {
			return cmpInt(majA, majB)
		}
		if minA != minB {
			return cmpInt(minA, minB)
		}
		return cmpInt(patA, patB)
	}
	return strings.Compare(a, b)
}

func parseThreePartVersion(s string) (major, minor, patch int, ok bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	if !isAllDigits(parts[0]) || !isAllDigits(parts[1]) || !isAllDigits(parts[2]) {
		return 0, 0, 0, false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return maj, min, pat, true
}

func comparePrereleaseSuffix(a, b string) int {
	if isAllDigits(a) && isAllDigits(b) {
		na := strings.TrimLeft(a, "0")
		nb := strings.TrimLeft(b, "0")
		if len(na) != len(nb) {
			return cmpInt(len(na), len(nb))
		}
		return strings.Compare(na, nb)
	}
	return strings.Compare(a, b)
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
