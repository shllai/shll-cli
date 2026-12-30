package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/shllai/shll-cli/internal/changelog"
	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

type gridFixtureArchive struct {
	version        string
	tarBytes       []byte
	tarHex         string
	desktopBytes   []byte
	desktopHex     string
	desktopAsset   string
	omitDesktopSum bool
}

func startGridProfileFixtureServer(t *testing.T, gridMode *string, archives map[string]gridFixtureArchive, gmuxVer string) *httptest.Server {
	t.Helper()

	gmuxTar, gmuxHex := makeToolTarGz(t, map[string]string{
		"gmux":  "#!/bin/sh\necho gmux version v" + gmuxVer + "\n",
		"gmuxd": "#!/bin/sh\necho gmuxd-" + gmuxVer + "\n",
	})
	gmuxTarName := fmt.Sprintf("gmux-%s-linux-amd64.tar.gz", gmuxVer)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) < 4 || parts[0] != "shllai" {
			http.NotFound(w, r)
			return
		}
		repo := parts[1]
		switch {
		case repo == releases.GmuxRepo && len(parts) == 4 && parts[2] == "releases" && parts[3] == "latest":
			w.Header().Set("Location", srv.URL+"/shllai/gmux/releases/tag/v"+gmuxVer)
			w.WriteHeader(http.StatusFound)
		case repo == releases.GmuxRepo && len(parts) == 6 && parts[2] == "releases" && parts[3] == "download":
			switch parts[5] {
			case "checksums.txt":
				fmt.Fprintf(w, "%s  %s\n", gmuxHex, gmuxTarName)
			case gmuxTarName:
				_, _ = w.Write(gmuxTar)
			default:
				http.NotFound(w, r)
			}
		case repo == releases.GridRepo && len(parts) == 4 && parts[2] == "releases" && parts[3] == "latest":
			arch, ok := archives[*gridMode]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Location", srv.URL+"/shllai/grid/releases/tag/v"+arch.version)
			w.WriteHeader(http.StatusFound)
		case repo == releases.GridRepo && len(parts) == 6 && parts[2] == "releases" && parts[3] == "download":
			tagVer := strings.TrimPrefix(parts[4], "v")
			var arch gridFixtureArchive
			found := false
			for _, a := range archives {
				if a.version == tagVer {
					arch = a
					found = true
					break
				}
			}
			if !found {
				http.NotFound(w, r)
				return
			}
			tarName := fmt.Sprintf("grid-%s-linux-amd64.tar.gz", arch.version)
			switch parts[5] {
			case "checksums.txt":
				fmt.Fprintf(w, "%s  %s\n", arch.tarHex, tarName)
				if !arch.omitDesktopSum && arch.desktopAsset != "" && arch.desktopHex != "" {
					fmt.Fprintf(w, "%s  %s\n", arch.desktopHex, arch.desktopAsset)
				}
			case tarName:
				_, _ = w.Write(arch.tarBytes)
			case arch.desktopAsset:
				_, _ = w.Write(arch.desktopBytes)
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	restore := releases.SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil })
	t.Cleanup(restore)

	clSrv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(clSrv.Close)
	t.Cleanup(changelog.SetTransportForTest(clSrv.URL, clSrv.Client()))

	return srv
}

func makeCandidateGridArchive(t *testing.T, ver, desktopAsset string) gridFixtureArchive {
	t.Helper()
	tarBytes, tarHex := makeToolTarGz(t, map[string]string{
		"grid":                         "#!/bin/sh\necho grid version v" + ver + "\n",
		"gridd":                        "#!/bin/sh\necho gridd version v" + ver + "\n",
		releases.GridCodeBridgeVSIX:    "vsix-payload-" + ver,
		releases.GridCodeBridgeVersion: ver + "\n",
	})
	deskBytes := []byte("#!/bin/sh\necho grid-desktop-" + ver + "\n")
	sum := sha256.Sum256(deskBytes)
	return gridFixtureArchive{
		version:      ver,
		tarBytes:     tarBytes,
		tarHex:       tarHex,
		desktopBytes: deskBytes,
		desktopHex:   hex.EncodeToString(sum[:]),
		desktopAsset: desktopAsset,
	}
}

func makeLegacyGridArchive(t *testing.T, ver string) gridFixtureArchive {
	t.Helper()
	tarBytes, tarHex := makeToolTarGz(t, map[string]string{
		"grid": "#!/bin/sh\necho grid version v" + ver + "\n",
	})
	return gridFixtureArchive{
		version:  ver,
		tarBytes: tarBytes,
		tarHex:   tarHex,
	}
}

func gridProfileEnv(t *testing.T, dir string, display string) func(string) string {
	t.Helper()
	home := filepath.Join(dir, "shll-home")
	cfgHome := filepath.Join(dir, "config")
	stateHome := filepath.Join(dir, "state")
	return envFunc(map[string]string{
		"HOME":               dir,
		"SHELL":              "/bin/zsh",
		"ZDOTDIR":            dir,
		"XDG_CONFIG_HOME":    cfgHome,
		"XDG_STATE_HOME":     stateHome,
		"DISPLAY":            display,
		releases.EnvShllHome: home,
	})
}

func TestGridProfiles_AllFourCleanInstallsAndIsolation(t *testing.T) {
	t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))

	mode := "candidate"
	archives := map[string]gridFixtureArchive{
		"candidate": makeCandidateGridArchive(t, "0.2.0", "grid-desktop-0.2.0-x86_64.AppImage"),
	}
	startGridProfileFixtureServer(t, &mode, archives, "0.1.4")

	t.Run("1_shll_install_grid_client_only", func(t *testing.T) {
		dir := t.TempDir()
		env := gridProfileEnv(t, dir, "")
		home := filepath.Join(dir, "shll-home")
		t.Setenv(releases.EnvShllHome, home)

		gridBin := filepath.Join(releases.BinDir(home), "grid")
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			if name == "grid" {
				return gridBin
			}
			return ""
		}
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == gridBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v0.2.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		var stdout, stderr bytes.Buffer
		err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true}, []string{"grid"})
		if err != nil {
			t.Fatalf("install grid err = %v, stderr=%s", err, stderr.String())
		}
		if ver, ok := releases.GridInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GridInstalled = (%q, %v)", ver, ok)
		}
		if releases.GriddLinkPresent(home) {
			t.Fatal("install grid must not create bin/gridd")
		}
		if _, ok := releases.GmuxInstalled(home); ok {
			t.Fatal("install grid must not install gmux")
		}
		if _, ok := releases.InstalledVersion(home, "tmux", "tmux"); ok {
			t.Fatal("install grid must not install tmux")
		}
		if _, ok := releases.GridDesktopInstalled(home); ok {
			t.Fatal("install grid must not install grid-desktop")
		}
		if _, ok := releases.InstalledVersion(home, "hop", "hop"); ok {
			t.Fatal("install grid must not install unrelated toolkit tools")
		}

		// Profile-scoped doctor grid exits 0.
		stdout.Reset()
		if err := runDoctorWithArgs(context.Background(), false, false, env, &stdout, &stderr, []string{"grid"}); err != nil {
			t.Fatalf("doctor grid err = %v\n%s", err, stdout.String())
		}
	})

	t.Run("2_shll_install_gridd_headless_server", func(t *testing.T) {
		dir := t.TempDir()
		env := gridProfileEnv(t, dir, "") // headless (no DISPLAY)
		home := filepath.Join(dir, "shll-home")
		t.Setenv(releases.EnvShllHome, home)

		gridBin := filepath.Join(releases.BinDir(home), "grid")
		griddBin := filepath.Join(releases.BinDir(home), "gridd")
		gmuxBin := filepath.Join(releases.BinDir(home), "gmux")
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			switch name {
			case "grid":
				return gridBin
			case "gridd":
				return griddBin
			case "gmux":
				return gmuxBin
			}
			return ""
		}
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			switch req.Name {
			case gridBin:
				return proc.Result{Stdout: []byte("grid version v0.2.0\n")}
			case griddBin:
				return proc.Result{Stdout: []byte("gridd version v0.2.0\n")}
			case gmuxBin:
				return proc.Result{Stdout: []byte("gmux version v0.1.4\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		var stdout, stderr bytes.Buffer
		err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true}, []string{"gridd"})
		if err != nil {
			t.Fatalf("install gridd err = %v, stderr=%s", err, stderr.String())
		}
		if ver, ok := releases.GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GriddInstalled = (%q, %v)", ver, ok)
		}
		if !releases.GridCodeBridgeInstalled(home, "0.2.0") {
			t.Fatal("code-bridge not installed")
		}
		if ver, ok := releases.GmuxInstalled(home); !ok || ver != "0.1.4" {
			t.Fatalf("GmuxInstalled = (%q, %v)", ver, ok)
		}
		if _, ok := releases.InstalledVersion(home, "tmux", "tmux"); ok {
			t.Fatal("install gridd must not install tmux")
		}
		if _, ok := releases.GridDesktopInstalled(home); ok {
			t.Fatal("install gridd must not install grid-desktop")
		}

		// Headless doctor gridd exits 0 without tmux or grid-desktop.
		stdout.Reset()
		if err := runDoctorWithArgs(context.Background(), true, false, env, &stdout, &stderr, []string{"gridd"}); err != nil {
			t.Fatalf("doctor gridd err = %v\n%s", err, stdout.String())
		}
		var results []doctorResult
		if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
			t.Fatal(err)
		}
		if len(results) != 3 {
			t.Fatalf("doctor gridd rows = %d, want 3", len(results))
		}
	})

	t.Run("3_shll_install_grid_desktop_standalone", func(t *testing.T) {
		dir := t.TempDir()
		home := filepath.Join(dir, "shll-home")
		t.Setenv(releases.EnvShllHome, home)

		// Headless Linux fails fast on explicit grid-desktop.
		var stdout, stderr bytes.Buffer
		err := runInstallWithOptions(context.Background(), gridProfileEnv(t, dir, ""), &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true}, []string{"grid-desktop"})
		if !errors.Is(err, errSilent) || !strings.Contains(stderr.String(), "graphical display") {
			t.Fatalf("headless grid-desktop err=%v stderr=%q", err, stderr.String())
		}

		// Graphical Linux installs only grid-desktop.
		stdout.Reset()
		stderr.Reset()
		env := gridProfileEnv(t, dir, ":0")
		if err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true}, []string{"grid-desktop"}); err != nil {
			t.Fatalf("install grid-desktop err = %v, stderr=%s", err, stderr.String())
		}
		if ver, ok := releases.GridDesktopInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GridDesktopInstalled = (%q, %v)", ver, ok)
		}
		if _, ok := releases.GridInstalled(home); ok {
			t.Fatal("install grid-desktop must not install grid CLI")
		}
		if releases.GriddLinkPresent(home) {
			t.Fatal("install grid-desktop must not install gridd")
		}
		if _, ok := releases.GmuxInstalled(home); ok {
			t.Fatal("install grid-desktop must not install gmux")
		}

		stdout.Reset()
		if err := runDoctorWithArgs(context.Background(), false, false, env, &stdout, &stderr, []string{"grid-desktop"}); err != nil {
			t.Fatalf("doctor grid-desktop err = %v\n%s", err, stdout.String())
		}
	})

	t.Run("4_shll_install_grid_all_workstation_and_headless_skip", func(t *testing.T) {
		// Headless Linux: skips grid-desktop cleanly with note.
		dirHeadless := t.TempDir()
		homeHeadless := filepath.Join(dirHeadless, "shll-home")
		var stdout, stderr bytes.Buffer
		err := runInstallWithOptions(context.Background(), gridProfileEnv(t, dirHeadless, ""), &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true, all: true}, []string{"grid"})
		if err != nil {
			t.Fatalf("headless grid --all err = %v, stderr=%s", err, stderr.String())
		}
		if !strings.Contains(stdout.String(), "grid-desktop skipped") {
			t.Errorf("expected grid-desktop skip note:\n%s", stdout.String())
		}
		if _, ok := releases.GriddInstalled(homeHeadless); !ok {
			t.Fatal("gridd should be installed on headless grid --all")
		}
		if _, ok := releases.GmuxInstalled(homeHeadless); !ok {
			t.Fatal("gmux should be installed on headless grid --all")
		}

		// Graphical Linux: installs full Grid workstation (4 rows in doctor grid --all).
		dir := t.TempDir()
		env := gridProfileEnv(t, dir, ":0")
		home := filepath.Join(dir, "shll-home")
		t.Setenv(releases.EnvShllHome, home)

		gridBin := filepath.Join(releases.BinDir(home), "grid")
		griddBin := filepath.Join(releases.BinDir(home), "gridd")
		gmuxBin := filepath.Join(releases.BinDir(home), "gmux")
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			switch name {
			case "grid":
				return gridBin
			case "gridd":
				return griddBin
			case "gmux":
				return gmuxBin
			}
			return ""
		}
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			switch req.Name {
			case gridBin:
				return proc.Result{Stdout: []byte("grid version v0.2.0\n")}
			case griddBin:
				return proc.Result{Stdout: []byte("gridd version v0.2.0\n")}
			case gmuxBin:
				return proc.Result{Stdout: []byte("gmux version v0.1.4\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		stdout.Reset()
		stderr.Reset()
		if err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true, all: true}, []string{"grid"}); err != nil {
			t.Fatalf("graphical grid --all err = %v, stderr=%s", err, stderr.String())
		}
		if _, ok := releases.GriddInstalled(home); !ok {
			t.Fatal("gridd missing")
		}
		if _, ok := releases.GmuxInstalled(home); !ok {
			t.Fatal("gmux missing")
		}
		if _, ok := releases.GridDesktopInstalled(home); !ok {
			t.Fatal("grid-desktop missing")
		}
		if _, ok := releases.InstalledVersion(home, "tmux", "tmux"); ok {
			t.Fatal("grid --all must not pull in tmux")
		}

		stdout.Reset()
		if err := runDoctorWithArgs(context.Background(), true, true, env, &stdout, &stderr, []string{"grid"}); err != nil {
			t.Fatalf("doctor grid --all err = %v\n%s", err, stderr.String())
		}
		var results []doctorResult
		if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
			t.Fatal(err)
		}
		if len(results) != 4 {
			t.Fatalf("doctor grid --all rows = %d, want 4 (grid, gridd, gmux, grid-desktop)", len(results))
		}
	})
}

func TestGridProfiles_IncrementalUpdatesInterruptedSwapsAndLiveGmuxd(t *testing.T) {
	t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))

	mode := "v010_legacy"
	archives := map[string]gridFixtureArchive{
		"v010_legacy":    makeLegacyGridArchive(t, "0.1.0"),
		"v020_candidate": makeCandidateGridArchive(t, "0.2.0", "grid-desktop-0.2.0-x86_64.AppImage"),
		"v030_candidate": makeCandidateGridArchive(t, "0.3.0", "grid-desktop-0.3.0-x86_64.AppImage"),
		"v040_legacy":    makeLegacyGridArchive(t, "0.4.0"),
	}
	startGridProfileFixtureServer(t, &mode, archives, "0.1.5")

	dir := t.TempDir()
	env := gridProfileEnv(t, dir, ":0")
	home := filepath.Join(dir, "shll-home")
	t.Setenv(releases.EnvShllHome, home)

	// Seed unrelated toolkit tool (hop) and user config/state dirs.
	hopTool, _ := rosterTool("hop")
	seedDirectInstall(t, home, "hop", "0.2.0", map[string]string{"hop": "hop-0.2.0"}, hopTool.releaseSpec().Symlinks)
	gridCfgFile := filepath.Join(dir, ".config", "grid", "config.toml")
	gridStateFile := filepath.Join(dir, "state", "grid", "hooks.db")
	for _, f := range []string{gridCfgFile, gridStateFile} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("preserve-me\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	gridBin := filepath.Join(releases.BinDir(home), "grid")
	griddBin := filepath.Join(releases.BinDir(home), "gridd")
	gmuxBin := filepath.Join(releases.BinDir(home), "gmux")
	prevPath := proc.Path
	t.Cleanup(func() { proc.Path = prevPath })
	proc.Path = func(name string) string {
		switch name {
		case "grid":
			return gridBin
		case "gridd":
			return griddBin
		case "gmux":
			return gmuxBin
		}
		return ""
	}
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--help"}) {
			return proc.Result{Stdout: []byte("Flags:\n  --post-swap\n")}
		}
		if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--post-swap"}) {
			return proc.Result{}
		}
		if req.Name == gridBin && slices.Equal(req.Args, []string{"--version"}) {
			out, err := os.ReadFile(gridBin)
			if err == nil && strings.Contains(string(out), "0.3.0") {
				return proc.Result{Stdout: []byte("grid version v0.3.0\n")}
			}
			if err == nil && strings.Contains(string(out), "0.2.0") {
				return proc.Result{Stdout: []byte("grid version v0.2.0\n")}
			}
			return proc.Result{Stdout: []byte("grid version v0.1.0\n")}
		}
		if req.Name == griddBin && slices.Equal(req.Args, []string{"--version"}) {
			out, err := os.ReadFile(griddBin)
			if err == nil && strings.Contains(string(out), "0.3.0") {
				return proc.Result{Stdout: []byte("gridd version v0.3.0\n")}
			}
			return proc.Result{Stdout: []byte("gridd version v0.2.0\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	// Step 1: Install standalone client from legacy 0.1.0 archive.
	var stdout, stderr bytes.Buffer
	if err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true}, []string{"grid"}); err != nil {
		t.Fatalf("install legacy grid err = %v, stderr=%s", err, stderr.String())
	}
	if ver, ok := releases.GridInstalled(home); !ok || ver != "0.1.0" {
		t.Fatalf("GridInstalled = (%q, %v), want 0.1.0", ver, ok)
	}

	// Step 2: Client update to candidate 0.2.0 stays client-only (no gridd, no gmux).
	mode = "v020_candidate"
	stdout.Reset()
	stderr.Reset()
	if err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{noShellSetup: true, noAgentSetup: true}, []string{"grid"}); err != nil {
		t.Fatalf("update grid 0.2.0 err = %v, stderr=%s", err, stderr.String())
	}
	if ver, ok := releases.GridInstalled(home); !ok || ver != "0.2.0" {
		t.Fatalf("GridInstalled = (%q, %v), want 0.2.0", ver, ok)
	}
	if releases.GriddLinkPresent(home) {
		t.Fatal("client update must not create bin/gridd")
	}
	if _, ok := releases.GmuxInstalled(home); ok {
		t.Fatal("client update must not pull in gmux")
	}

	// Step 3: Incremental `shll install gridd` activates bin/gridd from 0.2.0 and installs gmux.
	stdout.Reset()
	stderr.Reset()
	if err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true}, []string{"gridd"}); err != nil {
		t.Fatalf("incremental install gridd err = %v, stderr=%s", err, stderr.String())
	}
	if ver, ok := releases.GriddInstalled(home); !ok || ver != "0.2.0" {
		t.Fatalf("GriddInstalled = (%q, %v), want 0.2.0", ver, ok)
	}
	if ver, ok := releases.GmuxInstalled(home); !ok || ver != "0.1.5" {
		t.Fatalf("GmuxInstalled = (%q, %v), want 0.1.5", ver, ok)
	}

	// Step 4: Start a live running gmuxd process and simulate an interrupted update (404),
	// then a legacy archive fail-closed update (0.4.0), then converge to 0.3.0.
	// Replace bin/gmuxd temporarily with a sleep script via seeded 0.1.4 so update upgrades gmux -> 0.1.5 live-safely.
	seedDirectInstall(t, home, releases.GmuxBinaryName, "0.1.4", map[string]string{
		releases.GmuxBinaryName: "#!/bin/sh\necho gmux version v0.1.4\n",
		releases.GmuxDaemonName: "#!/bin/sh\nexec sleep 30\n",
	}, releases.GmuxSpec().Symlinks)
	daemonCmd := exec.Command(filepath.Join(releases.BinDir(home), releases.GmuxDaemonName))
	if err := daemonCmd.Start(); err != nil {
		t.Fatalf("start gmuxd: %v", err)
	}
	doneCh := make(chan error, 1)
	go func() { doneCh <- daemonCmd.Wait() }()
	t.Cleanup(func() {
		if daemonCmd.Process != nil {
			_ = daemonCmd.Process.Kill()
		}
		<-doneCh
	})

	// Interrupted download (404) preserves 0.2.0 grid + gridd.
	mode = "missing"
	stdout.Reset()
	stderr.Reset()
	if err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{noShellSetup: true, noAgentSetup: true}, []string{"gridd"}); !errors.Is(err, errSilent) {
		t.Fatalf("404 update gridd err = %v, want errSilent", err)
	}
	if ver, ok := releases.GriddInstalled(home); !ok || ver != "0.2.0" {
		t.Fatalf("0.2.0 pair corrupted after 404: (%q, %v)", ver, ok)
	}

	// Legacy 0.4.0 archive missing gridd fails closed and preserves 0.2.0 pair.
	mode = "v040_legacy"
	stdout.Reset()
	stderr.Reset()
	if err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{noShellSetup: true, noAgentSetup: true}, []string{"grid"}); !errors.Is(err, errSilent) {
		t.Fatalf("legacy archive with active gridd err = %v, want errSilent", err)
	}
	if ver, ok := releases.GriddInstalled(home); !ok || ver != "0.2.0" {
		t.Fatalf("0.2.0 pair corrupted after legacy fail-closed: (%q, %v)", ver, ok)
	}

	// Seed stale temp entries and retry with v030_candidate -> converges cleanly, live gmuxd survives!
	_ = os.MkdirAll(filepath.Join(releases.ToolLibexecDir(home, "grid"), ".staging-interrupted"), 0o755)
	_ = os.Symlink("stale", filepath.Join(releases.BinDir(home), ".tmp-gridd-99-1"))
	mode = "v030_candidate"
	stdout.Reset()
	stderr.Reset()
	if err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{noShellSetup: true, noAgentSetup: true}, []string{"gridd"}); err != nil {
		t.Fatalf("converge update gridd 0.3.0 err = %v, stderr=%s", err, stderr.String())
	}
	if ver, ok := releases.GriddInstalled(home); !ok || ver != "0.3.0" {
		t.Fatalf("GriddInstalled = (%q, %v), want 0.3.0", ver, ok)
	}
	if ver, ok := releases.GmuxInstalled(home); !ok || ver != "0.1.5" {
		t.Fatalf("GmuxInstalled = (%q, %v), want 0.1.5", ver, ok)
	}
	if _, err := os.Lstat(filepath.Join(releases.BinDir(home), ".tmp-gridd-99-1")); !os.IsNotExist(err) {
		t.Errorf("stale .tmp-gridd-* was not cleaned up: %v", err)
	}
	if err := syscall.Kill(daemonCmd.Process.Pid, 0); err != nil {
		t.Fatalf("live gmuxd pid %d died during update: %v", daemonCmd.Process.Pid, err)
	}

	// Verify shll version reports gridd v0.3.0.
	stdout.Reset()
	if err := runVersion(context.Background(), &stdout); err != nil {
		t.Fatalf("runVersion err = %v", err)
	}
	if !strings.Contains(stdout.String(), "gridd") || !strings.Contains(stdout.String(), "v0.3.0") {
		t.Errorf("version output missing gridd v0.3.0:\n%s", stdout.String())
	}

	// Step 5: Remove gridd -> retains grid CLI + preserves config/state + hop + live gmuxd.
	stdout.Reset()
	stderr.Reset()
	if err := runUninstallWithOptions(context.Background(), strings.NewReader(""), &stdout, &stderr, uninstallOptions{yes: true}, []string{"gridd"}); err != nil {
		t.Fatalf("uninstall gridd err = %v, stderr=%s", err, stderr.String())
	}
	if releases.GriddLinkPresent(home) {
		t.Fatal("bin/gridd should be removed")
	}
	if ver, ok := releases.GridInstalled(home); !ok || ver != "0.3.0" {
		t.Fatalf("grid CLI should be retained: (%q, %v)", ver, ok)
	}
	if ver, ok := releases.InstalledVersion(home, "hop", "hop"); !ok || ver != "0.2.0" {
		t.Fatalf("unrelated hop altered: (%q, %v)", ver, ok)
	}
	for _, f := range []string{gridCfgFile, gridStateFile} {
		if b, rerr := os.ReadFile(f); rerr != nil || string(b) != "preserve-me\n" {
			t.Fatalf("config/state file %s corrupted: (%q, %v)", f, string(b), rerr)
		}
	}
	if err := syscall.Kill(daemonCmd.Process.Pid, 0); err != nil {
		t.Fatalf("live gmuxd pid %d died during uninstall: %v", daemonCmd.Process.Pid, err)
	}
}

func TestGridProfiles_DesktopCombinationsUpdatesAndFullRemoval(t *testing.T) {
	t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))

	mode := "v020"
	archives := map[string]gridFixtureArchive{
		"v020": makeCandidateGridArchive(t, "0.2.0", "grid-desktop-0.2.0-x86_64.AppImage"),
		"v030": makeCandidateGridArchive(t, "0.3.0", "grid-desktop-0.3.0-x86_64.AppImage"),
	}
	startGridProfileFixtureServer(t, &mode, archives, "0.1.5")

	dir := t.TempDir()
	env := gridProfileEnv(t, dir, ":0")
	home := filepath.Join(dir, "shll-home")
	t.Setenv(releases.EnvShllHome, home)

	hopTool, _ := rosterTool("hop")
	seedDirectInstall(t, home, "hop", "0.2.0", map[string]string{"hop": "hop-0.2.0"}, hopTool.releaseSpec().Symlinks)
	gridCfgFile := filepath.Join(dir, ".config", "grid", "config.toml")
	if err := os.MkdirAll(filepath.Dir(gridCfgFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gridCfgFile, []byte("keep=true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
		return proc.Result{Err: proc.ErrNotFound}
	}})

	// 1. Install grid-desktop -> then grid client -> neither pulls in gridd or gmux.
	var stdout, stderr bytes.Buffer
	if err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true}, []string{"grid-desktop"}); err != nil {
		t.Fatalf("install grid-desktop err = %v, stderr=%s", err, stderr.String())
	}
	if err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true}, []string{"grid"}); err != nil {
		t.Fatalf("install grid after desktop err = %v, stderr=%s", err, stderr.String())
	}
	if releases.GriddLinkPresent(home) {
		t.Fatal("grid-desktop + grid must not pull in gridd")
	}
	if _, ok := releases.GmuxInstalled(home); ok {
		t.Fatal("grid-desktop + grid must not pull in gmux")
	}

	// 2. Update grid-desktop standalone to 0.3.0 -> grid stays at 0.2.0.
	mode = "v030"
	stdout.Reset()
	stderr.Reset()
	if err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{noShellSetup: true, noAgentSetup: true}, []string{"grid-desktop"}); err != nil {
		t.Fatalf("update grid-desktop err = %v, stderr=%s", err, stderr.String())
	}
	if ver, ok := releases.GridDesktopInstalled(home); !ok || ver != "0.3.0" {
		t.Fatalf("GridDesktopInstalled = (%q, %v), want 0.3.0", ver, ok)
	}
	if ver, ok := releases.GridInstalled(home); !ok || ver != "0.2.0" {
		t.Fatalf("grid CLI should stay at 0.2.0: (%q, %v)", ver, ok)
	}

	// 3. Expand incrementally via `grid --all`, then uninstall grid-desktop alone, then uninstall grid --all.
	if err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true, all: true}, []string{"grid"}); err != nil {
		t.Fatalf("install grid --all err = %v, stderr=%s", err, stderr.String())
	}
	if _, ok := releases.GriddInstalled(home); !ok {
		t.Fatal("grid --all should activate gridd")
	}
	if _, ok := releases.GmuxInstalled(home); !ok {
		t.Fatal("grid --all should install gmux")
	}

	// Uninstall grid-desktop alone -> grid, gridd, gmux remain intact.
	if err := runUninstallWithOptions(context.Background(), strings.NewReader(""), &stdout, &stderr, uninstallOptions{yes: true}, []string{"grid-desktop"}); err != nil {
		t.Fatalf("uninstall grid-desktop err = %v, stderr=%s", err, stderr.String())
	}
	if _, ok := releases.GridDesktopInstalled(home); ok {
		t.Fatal("grid-desktop should be removed")
	}
	if _, ok := releases.GriddInstalled(home); !ok {
		t.Fatal("gridd should stay intact after uninstall grid-desktop")
	}

	// Uninstall grid --all -> removes grid + gridd + gmux while preserving hop + ~/.config/grid.
	if err := runUninstallWithOptions(context.Background(), strings.NewReader(""), &stdout, &stderr, uninstallOptions{yes: true, all: true}, []string{"grid"}); err != nil {
		t.Fatalf("uninstall grid --all err = %v, stderr=%s", err, stderr.String())
	}
	if _, ok := releases.GridInstalled(home); ok || releases.GriddLinkPresent(home) {
		t.Fatal("grid and gridd should be removed")
	}
	if _, ok := releases.GmuxInstalled(home); !ok {
		t.Fatal("gmux should be retained when unrelated whole-suite toolkit tools (hop) are installed")
	}
	if ver, ok := releases.InstalledVersion(home, "hop", "hop"); !ok || ver != "0.2.0" {
		t.Fatalf("unrelated hop altered: (%q, %v)", ver, ok)
	}
	if b, rerr := os.ReadFile(gridCfgFile); rerr != nil || string(b) != "keep=true\n" {
		t.Fatalf("grid config altered: (%q, %v)", string(b), rerr)
	}
}
