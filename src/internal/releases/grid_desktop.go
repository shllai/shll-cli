package releases

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shllai/shll-cli/internal/proc"
)

const (
	// GridDesktopAppName is the macOS application bundle directory name.
	GridDesktopAppName = "Grid.app"
	// GridDesktopAppImageBin is the stored Linux AppImage filename inside libexec/grid-desktop/<ver>/.
	GridDesktopAppImageBin = "grid-desktop.AppImage"
	// GridDesktopChecksumsAsset is the optional desktop-specific checksums asset name.
	GridDesktopChecksumsAsset = "grid-desktop-checksums.txt"
	// GridDesktopDefaultMacDir is the default macOS Applications directory.
	GridDesktopDefaultMacDir = "/Applications"

	desktopCmdTimeout   = 2 * time.Minute
	desktopProbeTimeout = 10 * time.Second
)

var (
	// ErrDesktopHeadlessLinux is returned when Linux lacks a graphical display session.
	ErrDesktopHeadlessLinux = errors.New("grid-desktop requires a graphical display on Linux (set DISPLAY or WAYLAND_DISPLAY)")
	// ErrDesktopUnsupportedOS is returned on platforms outside macOS and Linux.
	ErrDesktopUnsupportedOS = errors.New("grid-desktop is supported only on macOS and Linux")
)

// DesktopRunner abstracts external command execution (hdiutil/codesign/ditto)
// via internal/proc so macOS installer logic is testable without real macOS tools.
type DesktopRunner func(ctx context.Context, name string, args ...string) (stdout, stderr []byte, exitCode int, err error)

var (
	desktopRunner DesktopRunner = defaultDesktopRunner
	desktopAppDir               = GridDesktopDefaultMacDir
)

func defaultDesktopRunner(ctx context.Context, name string, args ...string) ([]byte, []byte, int, error) {
	return proc.RunCaptured(ctx, name, args...)
}

// SetDesktopRunnerForTest swaps the macOS desktop command runner for tests and
// returns a restore closure. Not for production use.
func SetDesktopRunnerForTest(fn DesktopRunner) (restore func()) {
	prev := desktopRunner
	if fn != nil {
		desktopRunner = fn
	}
	return func() {
		desktopRunner = prev
	}
}

// SetDesktopDirForTest swaps the macOS desktop application parent directory
// (default /Applications) for tests and returns a restore closure.
func SetDesktopDirForTest(dir string) (restore func()) {
	prev := desktopAppDir
	if dir != "" {
		desktopAppDir = dir
	}
	return func() {
		desktopAppDir = prev
	}
}

// GridDesktopAssetName returns the platform-specific desktop installer asset
// filename for version (leading 'v' omitted), matching shllai/grid releases.
func GridDesktopAssetName(version string) (string, error) {
	ver := normalizeVersionDir(version)
	if err := validateVersionDir(ver); err != nil {
		return "", err
	}
	switch goosFunc() {
	case "darwin":
		switch goarchFunc() {
		case "arm64":
			return fmt.Sprintf("grid-desktop-%s-arm64.dmg", ver), nil
		case "amd64":
			return fmt.Sprintf("grid-desktop-%s-x64.dmg", ver), nil
		}
	case "linux":
		switch goarchFunc() {
		case "amd64":
			return fmt.Sprintf("grid-desktop-%s-x86_64.AppImage", ver), nil
		case "arm64":
			return fmt.Sprintf("grid-desktop-%s-arm64.AppImage", ver), nil
		}
	}
	return "", fmt.Errorf("%w (%s/%s)", ErrDesktopUnsupportedOS, goosFunc(), goarchFunc())
}

// CheckGridDesktopPrereq verifies host prerequisites for grid-desktop without
// mutating disk or hitting the network.
func CheckGridDesktopPrereq(env func(string) string) error {
	switch goosFunc() {
	case "darwin":
		return nil
	case "linux":
		if env == nil {
			env = os.Getenv
		}
		if strings.TrimSpace(env("DISPLAY")) == "" &&
			strings.TrimSpace(env("WAYLAND_DISPLAY")) == "" &&
			strings.TrimSpace(env("XDG_CURRENT_DESKTOP")) == "" {
			return ErrDesktopHeadlessLinux
		}
		return nil
	default:
		return fmt.Errorf("%w (%s/%s)", ErrDesktopUnsupportedOS, goosFunc(), goarchFunc())
	}
}

// ResolvedDesktopRelease holds resolved download and checksum URLs for grid-desktop.
type ResolvedDesktopRelease struct {
	Tag           string
	Version       string
	AssetName     string
	AssetURL      string
	ChecksumsURLs []string
}

// ResolveGridDesktop resolves the latest shllai/grid release tag and builds
// direct download + checksum URLs for the active platform's grid-desktop asset.
func ResolveGridDesktop(ctx context.Context) (ResolvedDesktopRelease, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	tag, err := LatestTag(ctx, GridRepo)
	if err != nil {
		return ResolvedDesktopRelease{}, err
	}
	ver := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	assetName, err := GridDesktopAssetName(ver)
	if err != nil {
		return ResolvedDesktopRelease{}, err
	}
	base := fmt.Sprintf("%s/%s/%s/releases/download/%s", downloadBaseURL, githubOwner, GridRepo, tag)
	return ResolvedDesktopRelease{
		Tag:       tag,
		Version:   ver,
		AssetName: assetName,
		AssetURL:  base + "/" + assetName,
		ChecksumsURLs: []string{
			base + "/" + checksumsAssetName,
			base + "/" + sha256SumsAssetName,
			base + "/" + GridDesktopChecksumsAsset,
		},
	}, nil
}

// GridDesktopPath returns the user-facing path for the installed desktop app
// on the active platform (<home>/bin/grid-desktop on Linux, <desktopAppDir>/Grid.app on macOS).
func GridDesktopPath(home string) string {
	switch goosFunc() {
	case "linux":
		return filepath.Join(BinDir(home), GridDesktopName)
	case "darwin":
		return filepath.Join(desktopAppDir, GridDesktopAppName)
	default:
		return ""
	}
}

// GridDesktopInstalled derives the installed grid-desktop version statelessly
// from disk (<home>/libexec/grid-desktop/current on Linux, or
// <desktopAppDir>/Grid.app/Contents/Info.plist on macOS).
func GridDesktopInstalled(home string) (string, bool) {
	switch goosFunc() {
	case "linux":
		ver, ok := InstalledVersion(home, GridDesktopName, GridDesktopAppImageBin)
		if !ok {
			return "", false
		}
		libInfo, err := os.Stat(filepath.Join(ToolVersionDir(home, GridDesktopName, ver), GridDesktopAppImageBin))
		if err != nil || !libInfo.Mode().IsRegular() {
			return "", false
		}
		binInfo, err := os.Stat(filepath.Join(BinDir(home), GridDesktopName))
		if err != nil || !binInfo.Mode().IsRegular() || !os.SameFile(libInfo, binInfo) {
			return "", false
		}
		return ver, true
	case "darwin":
		plistPath := filepath.Join(desktopAppDir, GridDesktopAppName, "Contents", "Info.plist")
		data, err := os.ReadFile(plistPath)
		if err != nil {
			return "", false
		}
		ver := parsePlistStringValue(data, "CFBundleShortVersionString")
		if ver == "" {
			return "", false
		}
		return normalizeVersionDir(ver), true
	default:
		return "", false
	}
}

// InstallGridDesktop verifies prerequisites, resolves SHA256 checksums fail-closed,
// downloads and verifies the desktop artifact, and installs it atomically.
func InstallGridDesktop(ctx context.Context, env func(string) string, home string, resolved ResolvedDesktopRelease) (InstallResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := CheckGridDesktopPrereq(env); err != nil {
		return InstallResult{}, err
	}
	if resolved.AssetURL == "" || resolved.AssetName == "" {
		var err error
		resolved, err = ResolveGridDesktop(ctx)
		if err != nil {
			return InstallResult{}, err
		}
	}

	expectedHex, err := resolveDesktopExpectedSHA256(ctx, resolved)
	if err != nil {
		return InstallResult{}, err
	}

	switch goosFunc() {
	case "linux":
		return installGridDesktopLinux(ctx, home, resolved, expectedHex)
	case "darwin":
		return installGridDesktopDarwin(ctx, resolved, expectedHex)
	default:
		return InstallResult{}, fmt.Errorf("%w (%s/%s)", ErrDesktopUnsupportedOS, goosFunc(), goarchFunc())
	}
}

func resolveDesktopExpectedSHA256(ctx context.Context, resolved ResolvedDesktopRelease) (string, error) {
	var errs []string
	for _, u := range resolved.ChecksumsURLs {
		if u == "" {
			continue
		}
		body, status, err := getBytesWithRetry(ctx, u, resolveRequestTimeout)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", filepath.Base(u), err))
			continue
		}
		if status != 200 {
			errs = append(errs, fmt.Sprintf("%s: status %d", filepath.Base(u), status))
			continue
		}
		digest, found, parseErr := lookupChecksum(string(body), resolved.AssetName)
		if parseErr != nil {
			return "", fmt.Errorf("%w: malformed checksum in %s for %s: %v",
				ErrMissingDigest, filepath.Base(u), resolved.AssetName, parseErr)
		}
		if found {
			return digest, nil
		}
		errs = append(errs, fmt.Sprintf("%s: missing entry for %s", filepath.Base(u), resolved.AssetName))
	}
	if len(errs) == 0 {
		return "", fmt.Errorf("%w for %s", ErrMissingDigest, resolved.AssetName)
	}
	return "", fmt.Errorf("%w for %s (%s)", ErrMissingDigest, resolved.AssetName, strings.Join(errs, "; "))
}

func installGridDesktopLinux(ctx context.Context, home string, resolved ResolvedDesktopRelease, expectedHex string) (InstallResult, error) {
	stagingDir, err := StagingDir(home, GridDesktopName)
	if err != nil {
		return InstallResult{}, err
	}
	swapped := false
	defer func() {
		if !swapped {
			_ = os.RemoveAll(stagingDir)
		}
	}()

	toolDir := ToolLibexecDir(home, GridDesktopName)
	dlFile, err := os.CreateTemp(toolDir, ".download-*.AppImage")
	if err != nil {
		return InstallResult{}, fmt.Errorf("create temp download file: %w", err)
	}
	dlPath := dlFile.Name()
	_ = dlFile.Close()
	defer os.Remove(dlPath)

	actualHex, err := downloadWithRetryAndHash(ctx, resolved.AssetURL, dlPath)
	if err != nil {
		return InstallResult{}, err
	}
	if subtle.ConstantTimeCompare([]byte(actualHex), []byte(expectedHex)) != 1 {
		return InstallResult{}, fmt.Errorf("%w for %s (%s): got %s, want %s",
			ErrChecksumMismatch, GridDesktopName, resolved.AssetName, actualHex, expectedHex)
	}

	stagedAppImage := filepath.Join(stagingDir, GridDesktopAppImageBin)
	if err := moveOrCopyExec(dlPath, stagedAppImage); err != nil {
		return InstallResult{}, fmt.Errorf("stage %s: %w", GridDesktopAppImageBin, err)
	}

	symlinks := []SymlinkSpec{{LinkName: GridDesktopName, TargetBin: GridDesktopAppImageBin}}
	if err := AtomicSwap(home, GridDesktopName, resolved.Version, stagingDir, symlinks); err != nil {
		return InstallResult{}, fmt.Errorf("swap %s: %w", GridDesktopName, err)
	}
	swapped = true
	return InstallResult{Name: GridDesktopName, Version: resolved.Version}, nil
}

func moveOrCopyExec(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return os.Chmod(dst, execFilePerm)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, execFilePerm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Chmod(dst, execFilePerm)
}

func installGridDesktopDarwin(ctx context.Context, resolved ResolvedDesktopRelease, expectedHex string) (InstallResult, error) {
	if err := os.MkdirAll(desktopAppDir, dirPerm); err != nil {
		return InstallResult{}, fmt.Errorf("create desktop dir: %w", err)
	}

	dlFile, err := os.CreateTemp("", ".shll-grid-desktop-*.dmg")
	if err != nil {
		return InstallResult{}, fmt.Errorf("create temp dmg file: %w", err)
	}
	dmgPath := dlFile.Name()
	_ = dlFile.Close()
	defer os.Remove(dmgPath)

	actualHex, err := downloadWithRetryAndHash(ctx, resolved.AssetURL, dmgPath)
	if err != nil {
		return InstallResult{}, err
	}
	if subtle.ConstantTimeCompare([]byte(actualHex), []byte(expectedHex)) != 1 {
		return InstallResult{}, fmt.Errorf("%w for %s (%s): got %s, want %s",
			ErrChecksumMismatch, GridDesktopName, resolved.AssetName, actualHex, expectedHex)
	}

	attachCtx, cancelAttach := context.WithTimeout(ctx, desktopCmdTimeout)
	stdout, stderr, code, err := desktopRunner(attachCtx, "hdiutil", "attach", "-nobrowse", "-readonly", "-plist", dmgPath)
	cancelAttach()
	if err != nil || code != 0 {
		return InstallResult{}, fmt.Errorf("mount %s: %v (%s)", resolved.AssetName, err, strings.TrimSpace(string(stderr)))
	}
	mountPoint := parsePlistStringValue(stdout, "mount-point")
	if mountPoint == "" {
		return InstallResult{}, fmt.Errorf("mount %s: could not determine mount-point from hdiutil plist", resolved.AssetName)
	}
	defer func() {
		detachCtx, cancelDetach := context.WithTimeout(context.Background(), desktopProbeTimeout)
		_, _, _, _ = desktopRunner(detachCtx, "hdiutil", "detach", mountPoint, "-quiet")
		cancelDetach()
	}()

	mountedApp := filepath.Join(mountPoint, GridDesktopAppName)
	verifyCtx, cancelVerify := context.WithTimeout(ctx, desktopCmdTimeout)
	_, vStderr, vCode, vErr := desktopRunner(verifyCtx, "codesign", "--verify", "--deep", "--strict", mountedApp)
	cancelVerify()
	if vErr != nil || vCode != 0 {
		return InstallResult{}, fmt.Errorf("verify codesign for %s: %v (%s)", GridDesktopAppName, vErr, strings.TrimSpace(string(vStderr)))
	}

	stageDir, err := os.MkdirTemp(desktopAppDir, ".grid-desktop-stage-*")
	if err != nil {
		return InstallResult{}, fmt.Errorf("create desktop staging dir: %w", err)
	}
	defer os.RemoveAll(stageDir)

	stagedApp := filepath.Join(stageDir, GridDesktopAppName)
	dittoCtx, cancelDitto := context.WithTimeout(ctx, desktopCmdTimeout)
	_, dStderr, dCode, dErr := desktopRunner(dittoCtx, "ditto", mountedApp, stagedApp)
	cancelDitto()
	if dErr != nil || dCode != 0 {
		return InstallResult{}, fmt.Errorf("copy %s: %v (%s)", GridDesktopAppName, dErr, strings.TrimSpace(string(dStderr)))
	}

	destApp := filepath.Join(desktopAppDir, GridDesktopAppName)
	backupApp := filepath.Join(stageDir, "backup-"+GridDesktopAppName)
	hadBackup := false
	if _, statErr := os.Lstat(destApp); statErr == nil {
		if err := os.Rename(destApp, backupApp); err != nil {
			return InstallResult{}, fmt.Errorf("move existing %s aside: %w", GridDesktopAppName, err)
		}
		hadBackup = true
	}
	if err := os.Rename(stagedApp, destApp); err != nil {
		if hadBackup {
			_ = os.Rename(backupApp, destApp)
		}
		return InstallResult{}, fmt.Errorf("install %s: %w", GridDesktopAppName, err)
	}

	return InstallResult{Name: GridDesktopName, Version: resolved.Version}, nil
}

// RemoveGridDesktop removes the managed grid-desktop installation for the active
// platform without touching grid, gridd, gmux, or user config/state.
func RemoveGridDesktop(home string) error {
	switch goosFunc() {
	case "linux":
		if err := RemoveManagedTool(home, GridDesktopName, []string{GridDesktopName}); err != nil {
			return err
		}
		RemoveEmptyManagedDirs(home)
		return nil
	case "darwin":
		destApp := filepath.Join(desktopAppDir, GridDesktopAppName)
		if err := os.RemoveAll(destApp); err != nil {
			return fmt.Errorf("remove %s: %w", destApp, err)
		}
		return nil
	default:
		return fmt.Errorf("%w (%s/%s)", ErrDesktopUnsupportedOS, goosFunc(), goarchFunc())
	}
}

// parsePlistStringValue extracts the <string> value immediately following
// <key>targetKey</key> in an Apple XML plist document.
func parsePlistStringValue(data []byte, targetKey string) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var inKey, wantNextString bool
	var keyText strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "key":
				inKey = true
				keyText.Reset()
			case "string":
				if wantNextString {
					var val string
					if dec.DecodeElement(&val, &t) == nil {
						return strings.TrimSpace(val)
					}
					return ""
				}
			default:
				wantNextString = false
			}
		case xml.CharData:
			if inKey {
				keyText.Write(t)
			}
		case xml.EndElement:
			if t.Name.Local == "key" && inKey {
				inKey = false
				wantNextString = strings.TrimSpace(keyText.String()) == targetKey
			}
		}
	}
}
