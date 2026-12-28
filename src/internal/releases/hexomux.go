package releases

import (
	"os"
	"path/filepath"
)

const (
	// HexomuxRepo is the GitHub repository under shllai hosting hexomux releases.
	HexomuxRepo = "hexomux"

	// HexomuxTarballPattern is the release archive filename template for hexomux.
	HexomuxTarballPattern = "hexomux-{version}-{os}-{arch}.tar.gz"
	// HexomuxBinaryName is the hexomux client CLI binary name.
	HexomuxBinaryName = "hexomux"
	// HexomuxDaemonName is the hexomux per-workspace daemon companion binary name.
	HexomuxDaemonName = "hexomuxd"

	// HexomuxSourceSystem and HexomuxSourceManaged identify the hexomux install origin.
	HexomuxSourceSystem  = TmuxSourceSystem
	HexomuxSourceManaged = TmuxSourceManaged
)

// HexomuxSpec returns the release packaging spec for shll-managed hexomux
// (both the hexomux CLI and the hexomuxd daemon binaries).
func HexomuxSpec() ToolSpec {
	return ToolSpec{
		Name:           HexomuxBinaryName,
		Repo:           HexomuxRepo,
		TarballPattern: HexomuxTarballPattern,
		Binaries:       []string{HexomuxBinaryName, HexomuxDaemonName},
		Symlinks: []SymlinkSpec{
			{LinkName: HexomuxBinaryName, TargetBin: HexomuxBinaryName},
			{LinkName: HexomuxDaemonName, TargetBin: HexomuxDaemonName},
		},
	}
}

// HexomuxInstalled reports whether shll-managed hexomux is completely installed
// under home: <home>/libexec/hexomux/current must resolve to a valid version
// directory <ver>, both hexomux and hexomuxd must exist as regular files under
// <home>/libexec/hexomux/<ver>/, and both <home>/bin/hexomux and
// <home>/bin/hexomuxd must exist on disk and resolve to regular files.
func HexomuxInstalled(home string) (string, bool) {
	ver, ok := InstalledVersion(home, HexomuxBinaryName, HexomuxBinaryName)
	if !ok {
		return "", false
	}
	verDir := filepath.Join(ToolLibexecDir(home, HexomuxBinaryName), ver)
	binDir := BinDir(home)
	for _, bin := range []string{HexomuxBinaryName, HexomuxDaemonName} {
		libInfo, err := os.Stat(filepath.Join(verDir, bin))
		if err != nil || !libInfo.Mode().IsRegular() {
			return "", false
		}
		binInfo, err := os.Stat(filepath.Join(binDir, bin))
		if err != nil || !binInfo.Mode().IsRegular() {
			return "", false
		}
	}
	return ver, true
}
