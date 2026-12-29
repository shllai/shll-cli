package releases

import (
	"os"
	"path/filepath"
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

	// GmuxSourceSystem and GmuxSourceManaged identify the gmux install origin.
	GmuxSourceSystem  = TmuxSourceSystem
	GmuxSourceManaged = TmuxSourceManaged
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
