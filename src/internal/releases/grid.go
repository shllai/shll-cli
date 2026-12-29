package releases

import (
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

	// GridSourceSystem and GridSourceManaged identify the Grid install origin.
	GridSourceSystem  = TmuxSourceSystem
	GridSourceManaged = TmuxSourceManaged
)

// GridSpec returns the release packaging spec for shll-managed Grid (`grid` at
// archive root, symlinked into `<shll-home>/bin/grid`, strictly isolated from
// stable `hexokit` symlinks `hexokit`, `xk`, `rk`, `run-kit`).
func GridSpec() ToolSpec {
	return ToolSpec{
		Name:           GridBinaryName,
		Repo:           GridRepo,
		TarballPattern: GridTarballPattern,
		Binaries:       []string{GridBinaryName},
		Symlinks: []SymlinkSpec{
			{LinkName: GridBinaryName, TargetBin: GridBinaryName},
		},
	}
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
