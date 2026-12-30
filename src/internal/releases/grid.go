package releases

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// GridRepo is the GitHub repository under shllai hosting stable Grid releases.
	GridRepo = "grid"

	// GridTarballPattern is the release archive filename template for Grid.
	// Omits the leading 'v' in {version} (e.g. grid-0.1.0-linux-amd64.tar.gz).
	GridTarballPattern = "grid-{version}-{os}-{arch}.tar.gz"
	// GridBinaryName is the Grid CLI binary name at archive root.
	GridBinaryName = "grid"
	// GriddBinaryName is the headless Grid daemon binary name at archive root.
	GriddBinaryName = "gridd"
	// GridDesktopName is the packaged Grid desktop application target name.
	GridDesktopName = "grid-desktop"

	// GridCodeBridgeDir is the sibling directory shipped in matched-pair archives.
	GridCodeBridgeDir = "code-bridge"
	// GridCodeBridgeVSIX is the VS Code extension payload inside code-bridge/.
	GridCodeBridgeVSIX = "code-bridge/grid-code-bridge.vsix"
	// GridCodeBridgeVersion is the version marker file inside code-bridge/.
	GridCodeBridgeVersion = "code-bridge/VERSION"

	// GridSourceSystem and GridSourceManaged identify the Grid install origin.
	GridSourceSystem  = TmuxSourceSystem
	GridSourceManaged = TmuxSourceManaged
)

// GridSpec returns the default client release packaging spec for shll-managed
// Grid (`grid` at archive root, symlinked into `<shll-home>/bin/grid`).
func GridSpec() ToolSpec {
	return GridClientSpec()
}

// GridClientSpec returns the standalone client spec: requires root `grid`,
// extracts the archive (chmod'ing optional `gridd` if present), and symlinks
// ONLY `<shll-home>/bin/grid`.
func GridClientSpec() ToolSpec {
	return ToolSpec{
		Name:             GridBinaryName,
		Repo:             GridRepo,
		TarballPattern:   GridTarballPattern,
		Binaries:         []string{GridBinaryName},
		OptionalBinaries: []string{GriddBinaryName},
		Symlinks: []SymlinkSpec{
			{LinkName: GridBinaryName, TargetBin: GridBinaryName},
		},
	}
}

// GridServerSpec returns the matched-pair host spec: requires BOTH `grid` and
// `gridd` at archive root, validates `code-bridge/` completeness when present,
// and atomically symlinks BOTH `<home>/bin/grid` and `<home>/bin/gridd` to
// `../libexec/grid/current/{grid,gridd}`. Fails closed on legacy `grid`-only
// archives lacking `gridd`.
func GridServerSpec() ToolSpec {
	return ToolSpec{
		Name:           GridBinaryName,
		Repo:           GridRepo,
		TarballPattern: GridTarballPattern,
		Binaries:       []string{GridBinaryName, GriddBinaryName},
		Symlinks: []SymlinkSpec{
			{LinkName: GridBinaryName, TargetBin: GridBinaryName},
			{LinkName: GriddBinaryName, TargetBin: GriddBinaryName},
		},
		ValidateStaging: validateCodeBridgeStaging,
	}
}

// GridAutoSpec returns the whole-suite Grid spec. When requireGridd is true
// (e.g. `bin/gridd` is already present), it returns GridServerSpec() so a
// legacy `grid`-only archive fails closed rather than leaving `bin/gridd`
// dangling. When requireGridd is false, it automatically symlinks `bin/gridd`
// if the archive ships `gridd` while degrading cleanly on legacy `grid`-only
// archives.
func GridAutoSpec(requireGridd bool) ToolSpec {
	if requireGridd {
		return GridServerSpec()
	}
	return ToolSpec{
		Name:             GridBinaryName,
		Repo:             GridRepo,
		TarballPattern:   GridTarballPattern,
		Binaries:         []string{GridBinaryName},
		OptionalBinaries: []string{GriddBinaryName},
		Symlinks: []SymlinkSpec{
			{LinkName: GridBinaryName, TargetBin: GridBinaryName},
		},
		OptionalSymlinks: []SymlinkSpec{
			{LinkName: GriddBinaryName, TargetBin: GriddBinaryName},
		},
		ValidateStaging: validateCodeBridgeStaging,
	}
}

func validateCodeBridgeStaging(stagingDir string) error {
	cbDir := filepath.Join(stagingDir, GridCodeBridgeDir)
	info, err := os.Lstat(cbDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect %s: %w", GridCodeBridgeDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s must be a directory", GridCodeBridgeDir)
	}
	for _, rel := range []string{GridCodeBridgeVSIX, GridCodeBridgeVersion} {
		p := filepath.Join(stagingDir, filepath.FromSlash(rel))
		fInfo, statErr := os.Stat(p)
		if statErr != nil || !fInfo.Mode().IsRegular() || fInfo.Size() == 0 {
			return fmt.Errorf("incomplete %s payload: missing or empty %s", GridCodeBridgeDir, rel)
		}
	}
	return nil
}

// GridInstalled reports whether shll-managed Grid is completely installed under
// home: <home>/libexec/grid/current must resolve to a valid version directory
// <ver>, <home>/libexec/grid/<ver>/grid must exist as a regular file, and
// <home>/bin/grid must resolve to that exact managed file (rejecting foreign
// colliding files or symlinks).
func GridInstalled(home string) (string, bool) {
	ver, ok := InstalledVersion(home, GridBinaryName, GridBinaryName)
	if !ok {
		return "", false
	}
	verDir := filepath.Join(ToolLibexecDir(home, GridBinaryName), ver)
	libInfo, err := os.Stat(filepath.Join(verDir, GridBinaryName))
	if err != nil || !libInfo.Mode().IsRegular() {
		return "", false
	}
	binInfo, err := os.Stat(filepath.Join(BinDir(home), GridBinaryName))
	if err != nil || !binInfo.Mode().IsRegular() || !os.SameFile(libInfo, binInfo) {
		return "", false
	}
	return ver, true
}

// GriddInstalled reports whether the matched Grid + Gridd host pair is
// completely installed and aligned under home: GridInstalled must succeed at
// <ver>, <home>/libexec/grid/<ver>/gridd must exist as a regular file, and
// <home>/bin/gridd must resolve via os.SameFile to that exact managed file.
func GriddInstalled(home string) (string, bool) {
	ver, ok := GridInstalled(home)
	if !ok {
		return "", false
	}
	verDir := ToolVersionDir(home, GridBinaryName, ver)
	libInfo, err := os.Stat(filepath.Join(verDir, GriddBinaryName))
	if err != nil || !libInfo.Mode().IsRegular() {
		return "", false
	}
	binInfo, err := os.Stat(filepath.Join(BinDir(home), GriddBinaryName))
	if err != nil || !binInfo.Mode().IsRegular() || !os.SameFile(libInfo, binInfo) {
		return "", false
	}
	return ver, true
}

// GriddLinkPresent reports whether <home>/bin/gridd exists (including dangling
// or misaligned links) so callers never silently drop or break an installed
// server profile.
func GriddLinkPresent(home string) bool {
	if home == "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(BinDir(home), GriddBinaryName))
	return err == nil
}

// GridCodeBridgeInstalled reports whether both code-bridge/grid-code-bridge.vsix
// and code-bridge/VERSION exist as non-empty regular files under
// <home>/libexec/grid/<ver>/.
func GridCodeBridgeInstalled(home, ver string) bool {
	if home == "" {
		return false
	}
	norm := normalizeVersionDir(ver)
	if err := validateVersionDir(norm); err != nil {
		return false
	}
	verDir := ToolVersionDir(home, GridBinaryName, norm)
	for _, rel := range []string{GridCodeBridgeVSIX, GridCodeBridgeVersion} {
		info, err := os.Stat(filepath.Join(verDir, filepath.FromSlash(rel)))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return false
		}
	}
	return true
}

// LinkGriddAtCurrent atomically links <home>/bin/gridd -> ../libexec/grid/current/gridd
// when <home>/libexec/grid/current already holds a verified <ver> containing gridd,
// without disrupting the live bin/grid or libexec/grid/<ver>/ directory.
func LinkGriddAtCurrent(home string) error {
	ver, ok := GridInstalled(home)
	if !ok {
		return fmt.Errorf("grid is not installed under %s", home)
	}
	griddPath := filepath.Join(ToolVersionDir(home, GridBinaryName, ver), GriddBinaryName)
	info, err := os.Stat(griddPath)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("installed grid %s does not contain %s", ver, GriddBinaryName)
	}
	if info.Mode()&0o111 == 0 {
		if err := os.Chmod(griddPath, execFilePerm); err != nil {
			return fmt.Errorf("chmod %s: %w", GriddBinaryName, err)
		}
	}
	binDir := BinDir(home)
	if err := os.MkdirAll(binDir, dirPerm); err != nil {
		return fmt.Errorf("create bin dir: %w", err)
	}
	relTarget := filepath.ToSlash(filepath.Join("..", dirLibexec, GridBinaryName, linkCurrent, GriddBinaryName))
	linkPath := filepath.Join(binDir, GriddBinaryName)
	if err := atomicSymlinkFn(relTarget, linkPath); err != nil {
		return fmt.Errorf("link %s: %w", GriddBinaryName, err)
	}
	pruneStaleTmpLinks(binDir, []SymlinkSpec{{LinkName: GriddBinaryName, TargetBin: GriddBinaryName}})
	return nil
}
