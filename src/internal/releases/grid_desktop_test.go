package releases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestGridDesktopAssetName_AllPlatforms(t *testing.T) {
	cases := []struct {
		goos, goarch, ver, want string
	}{
		{"darwin", "arm64", "v0.2.0", "grid-desktop-0.2.0-arm64.dmg"},
		{"darwin", "amd64", "0.2.0", "grid-desktop-0.2.0-x64.dmg"},
		{"linux", "amd64", "v0.2.0", "grid-desktop-0.2.0-x86_64.AppImage"},
		{"linux", "arm64", "0.2.0", "grid-desktop-0.2.0-arm64.AppImage"},
	}
	for _, tc := range cases {
		restore := SetPlatformForTest(tc.goos, tc.goarch)
		got, err := GridDesktopAssetName(tc.ver)
		restore()
		if err != nil {
			t.Fatalf("GridDesktopAssetName(%s/%s) err = %v", tc.goos, tc.goarch, err)
		}
		if got != tc.want {
			t.Errorf("%s/%s = %q, want %q", tc.goos, tc.goarch, got, tc.want)
		}
	}

	restore := SetPlatformForTest("windows", "amd64")
	_, err := GridDesktopAssetName("0.2.0")
	restore()
	if !errors.Is(err, ErrDesktopUnsupportedOS) {
		t.Fatalf("windows err = %v, want ErrDesktopUnsupportedOS", err)
	}
}

func TestCheckGridDesktopPrereq(t *testing.T) {
	restoreLin := SetPlatformForTest("linux", "amd64")
	defer restoreLin()

	if err := CheckGridDesktopPrereq(func(string) string { return "" }); !errors.Is(err, ErrDesktopHeadlessLinux) {
		t.Fatalf("headless linux err = %v, want ErrDesktopHeadlessLinux", err)
	}
	for _, k := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_CURRENT_DESKTOP"} {
		err := CheckGridDesktopPrereq(func(name string) string {
			if name == k {
				return "1"
			}
			return ""
		})
		if err != nil {
			t.Errorf("linux with %s set err = %v, want nil", k, err)
		}
	}

	restoreMac := SetPlatformForTest("darwin", "arm64")
	defer restoreMac()
	if err := CheckGridDesktopPrereq(func(string) string { return "" }); err != nil {
		t.Fatalf("darwin err = %v, want nil", err)
	}
}

func TestInstallGridDesktop_LinuxLifecycleAndChecksums(t *testing.T) {
	t.Cleanup(SetPlatformForTest("linux", "amd64"))

	app1 := []byte("#!/bin/sh\necho appimage-0.1.0\n")
	sum1 := sha256.Sum256(app1)
	hex1 := hex.EncodeToString(sum1[:])

	app2 := []byte("#!/bin/sh\necho appimage-0.2.0\n")
	sum2 := sha256.Sum256(app2)
	hex2 := hex.EncodeToString(sum2[:])

	mode := "v1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "v1":
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.1.0")
				w.WriteHeader(http.StatusFound)
			case "/shllai/grid/releases/download/v0.1.0/checksums.txt":
				fmt.Fprintf(w, "%s  grid-desktop-0.1.0-x86_64.AppImage\n", hex1)
			case "/shllai/grid/releases/download/v0.1.0/grid-desktop-0.1.0-x86_64.AppImage":
				_, _ = w.Write(app1)
			default:
				http.NotFound(w, r)
			}
		case "v2_fallback_desktop_checksums":
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.2.0")
				w.WriteHeader(http.StatusFound)
			case "/shllai/grid/releases/download/v0.2.0/grid-desktop-checksums.txt":
				fmt.Fprintf(w, "%s  grid-desktop-0.2.0-x86_64.AppImage\n", hex2)
			case "/shllai/grid/releases/download/v0.2.0/grid-desktop-0.2.0-x86_64.AppImage":
				_, _ = w.Write(app2)
			default:
				http.NotFound(w, r)
			}
		case "missing_checksum":
			if r.URL.Path == "/shllai/grid/releases/latest" {
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.3.0")
				w.WriteHeader(http.StatusFound)
				return
			}
			http.NotFound(w, r)
		case "bad_checksum":
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.3.0")
				w.WriteHeader(http.StatusFound)
			case "/shllai/grid/releases/download/v0.3.0/checksums.txt":
				fmt.Fprintf(w, "%064x  grid-desktop-0.3.0-x86_64.AppImage\n", 7)
			case "/shllai/grid/releases/download/v0.3.0/grid-desktop-0.3.0-x86_64.AppImage":
				_, _ = w.Write(app2)
			default:
				http.NotFound(w, r)
			}
		}
	}))
	defer srv.Close()
	t.Cleanup(SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }))

	home := t.TempDir()
	graphicalEnv := func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	}

	// Headless fails fast before modifying disk.
	if _, err := InstallGridDesktop(context.Background(), func(string) string { return "" }, home, ResolvedDesktopRelease{}); !errors.Is(err, ErrDesktopHeadlessLinux) {
		t.Fatalf("headless install err = %v, want ErrDesktopHeadlessLinux", err)
	}

	// Fresh v0.1.0 install.
	res, err := InstallGridDesktop(context.Background(), graphicalEnv, home, ResolvedDesktopRelease{})
	if err != nil {
		t.Fatalf("InstallGridDesktop v0.1.0 err = %v", err)
	}
	if res.Name != GridDesktopName || res.Version != "0.1.0" {
		t.Fatalf("res = %+v, want grid-desktop 0.1.0", res)
	}
	if ver, ok := GridDesktopInstalled(home); !ok || ver != "0.1.0" {
		t.Fatalf("GridDesktopInstalled = (%q, %v), want (0.1.0, true)", ver, ok)
	}
	binLink := filepath.Join(BinDir(home), GridDesktopName)
	info, err := os.Stat(binLink)
	if err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("bin/grid-desktop not executable: %v mode=%v", err, info)
	}

	// Missing checksum fails closed and preserves 0.1.0.
	mode = "missing_checksum"
	if _, err := InstallGridDesktop(context.Background(), graphicalEnv, home, ResolvedDesktopRelease{}); !errors.Is(err, ErrMissingDigest) {
		t.Fatalf("missing checksum err = %v, want ErrMissingDigest", err)
	}
	if ver, ok := GridDesktopInstalled(home); !ok || ver != "0.1.0" {
		t.Fatalf("existing install corrupted after ErrMissingDigest: (%q, %v)", ver, ok)
	}

	// Bad checksum fails closed and preserves 0.1.0.
	mode = "bad_checksum"
	if _, err := InstallGridDesktop(context.Background(), graphicalEnv, home, ResolvedDesktopRelease{}); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("bad checksum err = %v, want ErrChecksumMismatch", err)
	}
	if ver, ok := GridDesktopInstalled(home); !ok || ver != "0.1.0" {
		t.Fatalf("existing install corrupted after ErrChecksumMismatch: (%q, %v)", ver, ok)
	}

	// Upgrade via grid-desktop-checksums.txt fallback.
	mode = "v2_fallback_desktop_checksums"
	if _, err := InstallGridDesktop(context.Background(), graphicalEnv, home, ResolvedDesktopRelease{}); err != nil {
		t.Fatalf("upgrade v0.2.0 err = %v", err)
	}
	if ver, ok := GridDesktopInstalled(home); !ok || ver != "0.2.0" {
		t.Fatalf("GridDesktopInstalled after upgrade = (%q, %v), want (0.2.0, true)", ver, ok)
	}

	// RemoveGridDesktop leaves unrelated grid/gmux untouched.
	stage, _ := StagingDir(home, GridBinaryName)
	_ = os.WriteFile(filepath.Join(stage, "grid"), []byte("grid"), 0o755)
	_ = AtomicSwap(home, GridBinaryName, "0.2.0", stage, []SymlinkSpec{{LinkName: "grid", TargetBin: "grid"}})

	if err := RemoveGridDesktop(home); err != nil {
		t.Fatalf("RemoveGridDesktop err = %v", err)
	}
	if _, ok := GridDesktopInstalled(home); ok {
		t.Fatal("GridDesktopInstalled = true after removal")
	}
	if ver, ok := GridInstalled(home); !ok || ver != "0.2.0" {
		t.Fatalf("RemoveGridDesktop altered grid install: (%q, %v)", ver, ok)
	}
}

func TestInstallGridDesktop_DarwinMockedProcRunner(t *testing.T) {
	t.Cleanup(SetPlatformForTest("darwin", "arm64"))

	dmgBytes := []byte("fake-dmg-contents")
	sum := sha256.Sum256(dmgBytes)
	dmgHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shllai/grid/releases/latest":
			w.Header().Set("Location", "/shllai/grid/releases/tag/v0.2.0")
			w.WriteHeader(http.StatusFound)
		case "/shllai/grid/releases/download/v0.2.0/checksums.txt":
			fmt.Fprintf(w, "%s  grid-desktop-0.2.0-arm64.dmg\n", dmgHex)
		case "/shllai/grid/releases/download/v0.2.0/grid-desktop-0.2.0-arm64.dmg":
			_, _ = w.Write(dmgBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Cleanup(SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }))

	desktopDir := filepath.Join(t.TempDir(), "Applications")
	t.Cleanup(SetDesktopDirForTest(desktopDir))
	mountPoint := filepath.Join(t.TempDir(), "Volumes", "Grid")

	var calls []string
	codesignFail := false
	t.Cleanup(SetDesktopRunnerForTest(func(_ context.Context, name string, args ...string) ([]byte, []byte, int, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch name {
		case "hdiutil":
			if len(args) > 0 && args[0] == "attach" {
				plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>system-entities</key><array><dict><key>mount-point</key><string>%s</string></dict></array></dict></plist>`, mountPoint)
				return []byte(plist), nil, 0, nil
			}
			return nil, nil, 0, nil
		case "codesign":
			if codesignFail {
				return nil, []byte("invalid signature"), 1, nil
			}
			return nil, nil, 0, nil
		case "ditto":
			dst := args[1]
			plistPath := filepath.Join(dst, "Contents", "Info.plist")
			if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
				return nil, nil, 1, err
			}
			plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleShortVersionString</key><string>0.2.0</string></dict></plist>`
			if err := os.WriteFile(plistPath, []byte(plist), 0o644); err != nil {
				return nil, nil, 1, err
			}
			return nil, nil, 0, nil
		}
		return nil, nil, 1, errors.New("unexpected command")
	}))

	home := t.TempDir()
	res, err := InstallGridDesktop(context.Background(), nil, home, ResolvedDesktopRelease{})
	if err != nil {
		t.Fatalf("InstallGridDesktop(darwin) err = %v", err)
	}
	if res.Version != "0.2.0" {
		t.Fatalf("res.Version = %q, want 0.2.0", res.Version)
	}
	if ver, ok := GridDesktopInstalled(home); !ok || ver != "0.2.0" {
		t.Fatalf("GridDesktopInstalled(darwin) = (%q, %v), want (0.2.0, true)", ver, ok)
	}
	if !slices.Contains(calls, "hdiutil detach "+mountPoint+" -quiet") {
		t.Errorf("expected hdiutil detach call, got: %v", calls)
	}

	// Codesign failure still detaches DMG and preserves existing Grid.app.
	calls = nil
	codesignFail = true
	if _, err := InstallGridDesktop(context.Background(), nil, home, ResolvedDesktopRelease{}); err == nil {
		t.Fatal("expected codesign failure")
	}
	if !slices.Contains(calls, "hdiutil detach "+mountPoint+" -quiet") {
		t.Errorf("expected hdiutil detach on codesign failure, got: %v", calls)
	}
	if ver, ok := GridDesktopInstalled(home); !ok || ver != "0.2.0" {
		t.Fatalf("existing Grid.app corrupted on codesign failure: (%q, %v)", ver, ok)
	}

	// RemoveGridDesktop removes Grid.app cleanly.
	if err := RemoveGridDesktop(home); err != nil {
		t.Fatalf("RemoveGridDesktop(darwin) err = %v", err)
	}
	if _, ok := GridDesktopInstalled(home); ok {
		t.Fatal("GridDesktopInstalled = true after RemoveGridDesktop")
	}
}
