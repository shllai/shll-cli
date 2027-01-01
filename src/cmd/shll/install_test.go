package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

const testTmuxVersion = "3.8a-hk1"
const testGmuxVersion = "0.1.4"
const testGridVersion = "0.1.0"

func installEnvDir(t *testing.T, shell, rcContent string) (func(string) string, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".zshrc"), []byte(rcContent), 0o644); err != nil {
		t.Fatalf("write rc: %v", err)
	}
	return envFunc(map[string]string{
		"SHELL":              shell,
		"ZDOTDIR":            dir,
		"HOME":               dir,
		"TMUX_TMPDIR":        dir,
		releases.EnvShllHome: filepath.Join(dir, "shll-home"),
	}), dir
}

func installWiredEnv(t *testing.T) func(string) string {
	t.Helper()
	env, _ := installWiredEnvDir(t)
	return env
}

func installWiredEnvDir(t *testing.T) (func(string) string, string) {
	t.Helper()
	env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n"+tNewBlockZsh)
	if err := os.MkdirAll(filepath.Join(dir, "shll-home"), 0o755); err != nil {
		t.Fatalf("mkdir shll-home: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shll-home", "env"), []byte(shllEnvFileContent), 0o644); err != nil {
		t.Fatalf("write shll/env: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".zshenv"), buildEnvBlock(), 0o644); err != nil {
		t.Fatalf("write zshenv: %v", err)
	}
	return env, dir
}

func installUnwiredEnv(t *testing.T) func(string) string {
	t.Helper()
	env, _ := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
	return env
}

const agentSetupNudgeGolden = "  -> shll setup agent    # optional, once per machine — wire agent harnesses (toolkit context + HexoKit dashboard hooks)\n"
const nextStepsAgentOnly = "\n" + nextStepsHeader + "\n" + agentSetupNudgeGolden

// makeToolTarGz builds an in-memory .tar.gz containing binaries (and optional
// extra files) and returns (bytes, sha256hex).
func makeToolTarGz(t *testing.T, files map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		mode := int64(0o755)
		if strings.Contains(name, ".") || strings.Contains(name, "/") {
			mode = 0o644
		}
		hdr := &tar.Header{
			Name: name,
			Mode: mode,
			Size: int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

type fakeAssetSpec struct {
	version string
	files   map[string]string
}

// startReleaseServer serves GitHub /releases/latest redirects, checksums.txt,
// and release asset downloads for the given repo -> fakeAssetSpec map (plus
// optional tmux release on repo "tmux").
func startReleaseServer(t *testing.T, assets map[string]fakeAssetSpec, tmuxAsset *fakeAssetSpec, failAsset string) *httptest.Server {
	t.Helper()
	tarCache := map[string][]byte{}
	digestCache := map[string]string{}
	repoTag := map[string]string{}
	repoTar := map[string]string{}

	register := func(repo, ver, tarName string, files map[string]string) {
		data, sum := makeToolTarGz(t, files)
		tarCache[tarName] = data
		digestCache[tarName] = sum
		repoTag[repo] = "v" + strings.TrimPrefix(ver, "v")
		repoTar[repo] = tarName
	}
	for _, tool := range Roster {
		if !tool.directManaged() {
			continue
		}
		if spec, ok := assets[tool.Repo]; ok {
			ver := strings.TrimPrefix(spec.version, "v")
			tarName := strings.NewReplacer("{version}", ver, "{os}", "linux", "{arch}", "amd64").Replace(tool.Tarball)
			register(tool.Repo, ver, tarName, spec.files)
		}
	}
	if spec, ok := assets["shll"]; ok {
		register(shllSelf.Repo, spec.version, "shll-linux-amd64.tar.gz", spec.files)
	}
	if spec, ok := assets[releases.GmuxRepo]; ok {
		ver := strings.TrimPrefix(spec.version, "v")
		tarName := "gmux-" + ver + "-linux-amd64.tar.gz"
		register(releases.GmuxRepo, ver, tarName, spec.files)
	}
	if tmuxAsset != nil {
		ver := strings.TrimPrefix(tmuxAsset.version, "v")
		tarName := "tmux-" + ver + "-linux-amd64.tar.gz"
		register(releases.TmuxRepo, ver, tarName, tmuxAsset.files)
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		// /shllai/<repo>/releases/latest
		if len(parts) == 4 && parts[0] == "shllai" && parts[2] == "releases" && parts[3] == "latest" {
			repo := parts[1]
			tag, ok := repoTag[repo]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Location", srv.URL+"/shllai/"+repo+"/releases/tag/"+tag)
			w.WriteHeader(http.StatusFound)
			return
		}
		// /shllai/<repo>/releases/download/<tag>/<file>
		if len(parts) == 6 && parts[0] == "shllai" && parts[2] == "releases" && parts[3] == "download" {
			repo, file := parts[1], parts[5]
			if file == "checksums.txt" {
				tarName, ok := repoTar[repo]
				if !ok {
					http.NotFound(w, r)
					return
				}
				fmt.Fprintf(w, "%s  %s\n", digestCache[tarName], tarName)
				return
			}
			if file == failAsset {
				http.NotFound(w, r)
				return
			}
			data, ok := tarCache[file]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	restore := releases.SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil })
	t.Cleanup(restore)
	restorePlat := releases.SetPlatformForTest("linux", "amd64")
	t.Cleanup(restorePlat)
	return srv
}

func defaultDirectAssets() map[string]fakeAssetSpec {
	return map[string]fakeAssetSpec{
		"hexokit": {version: "3.10.0", files: map[string]string{"hexokit": "hk"}},
		"grid":    {version: testGridVersion, files: map[string]string{"grid": "grid-bin"}},
		"fab-kit": {version: "2.34.0", files: map[string]string{"fab": "f", "fab-kit": "fk"}},
		"gig":     {version: "0.4.0", files: map[string]string{"gig": "g"}},
		"wt":      {version: "0.5.0", files: map[string]string{"wt": "w"}},
		"idea":    {version: "0.3.0", files: map[string]string{"idea": "i"}},
		"tu":      {version: "0.8.0", files: map[string]string{"tu": "t", "vendor/helper.sh": "h", "tu.default.conf": "c"}},
		"hop":     {version: "0.2.0", files: map[string]string{"hop": "p"}},
		"gmux":    {version: testGmuxVersion, files: map[string]string{"gmux": "gm", "gmuxd": "gmd"}},
	}
}

func seedManagedGmux(t *testing.T, home, ver string) {
	t.Helper()
	seedDirectInstall(t, home, releases.GmuxBinaryName, ver, map[string]string{
		releases.GmuxBinaryName: "gmux-" + ver,
		releases.GmuxDaemonName: "gmuxd-" + ver,
	}, releases.GmuxSpec().Symlinks)
}

func seedManagedGrid(t *testing.T, home, ver string) {
	t.Helper()
	seedDirectInstall(t, home, releases.GridBinaryName, ver, map[string]string{
		releases.GridBinaryName: "grid-" + ver,
	}, releases.GridSpec().Symlinks)
}

func installTmuxPathFake(t *testing.T, path string) {
	t.Helper()
	prev := proc.Path
	t.Cleanup(func() { proc.Path = prev })
	proc.Path = func(name string) string {
		if name == "tmux" {
			return path
		}
		return ""
	}
}

func TestInstall_DirectBrewFreeFreshInstall(t *testing.T) {
	startReleaseServer(t, defaultDirectAssets(), &fakeAssetSpec{
		version: testTmuxVersion,
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "")
	installTmuxPathFake(t, "") // no system tmux

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		// No brew on PATH at all.
		if req.Name == brewBinary {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if filepath.Base(req.Name) == hexokitToolName && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
			return rkDesktopStatusResult(false)
		}
		if filepath.Base(req.Name) == hexokitToolName && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "install" {
			return proc.Result{}
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound} // not yet installed on PATH
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, false, nil); err != nil {
		t.Fatalf("runInstall err = %v, stderr: %s", err, stderr.String())
	}

	// Verify zero brew invocations ever happened.
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary {
			t.Fatalf("direct install must not call brew, got: %+v", c)
		}
	}

	// Verify all 8 direct tools + tmux + gmux + symlinks exist under SHLL_HOME.
	for _, name := range []string{"tmux", "gmux", "gmuxd", "hexokit", "xk", "rk", "run-kit", "grid", "fab", "fab-kit", "gig", "wt", "idea", "tu", "hop"} {
		if _, err := os.Lstat(filepath.Join(releases.BinDir(home), name)); err != nil {
			t.Errorf("missing bin/%s symlink: %v", name, err)
		}
	}
	if ver, ok := releases.GmuxInstalled(home); !ok || ver != testGmuxVersion {
		t.Errorf("GmuxInstalled = (%q, %v), want (%q, true)", ver, ok, testGmuxVersion)
	}
	if ver, ok := releases.GridInstalled(home); !ok || ver != testGridVersion {
		t.Errorf("GridInstalled = (%q, %v), want (%q, true)", ver, ok, testGridVersion)
	}
	// Verify tu multi-file bundle preserved.
	if _, err := os.Stat(filepath.Join(home, "libexec", "tu", "current", "vendor", "helper.sh")); err != nil {
		t.Errorf("tu vendor bundle missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "libexec", "tu", "current", "tu.default.conf")); err != nil {
		t.Errorf("tu.default.conf missing: %v", err)
	}
	// Verify delegated hexokit-desktop install ran using <shll-home>/bin/hexokit.
	desktopCLI := filepath.Join(releases.BinDir(home), hexokitToolName)
	if !invocationsContain(f.recordedCalls(), desktopCLI, "desktop", "install") {
		t.Errorf("expected `%s desktop install`, calls: %+v", desktopCLI, f.recordedCalls())
	}
	// Verify agent-setup ran.
	if !invocationsContain(f.recordedCalls(), hexokitToolName, "agent", "setup", "--yes") {
		t.Errorf("expected `hexokit agent setup --yes`")
	}
	if !strings.Contains(stdout.String(), "Done — 11 of 11 tools succeeded") {
		t.Errorf("stdout missing summary tail:\n%s", stdout.String())
	}
}

func TestInstall_InstallsManagedTmuxUnconditionallyOverSystem38(t *testing.T) {
	startReleaseServer(t, defaultDirectAssets(), &fakeAssetSpec{
		version: testTmuxVersion,
		files:   map[string]string{"tmux": "tmux-hk1"},
	}, "")
	installTmuxPathFake(t, "/usr/bin/tmux")

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		if filepath.Base(req.Name) == hexokitToolName && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
			return rkDesktopStatusResult(true)
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
		t.Fatalf("runInstall err = %v, stderr: %s", err, stderr.String())
	}
	if ver, ok := releases.InstalledVersion(home, "tmux", "tmux"); !ok || ver != testTmuxVersion {
		t.Fatalf("managed tmux InstalledVersion = (%q, %v), want %q", ver, ok, testTmuxVersion)
	}
	if _, err := os.Lstat(filepath.Join(releases.BinDir(home), "tmux")); err != nil {
		t.Fatalf("missing bin/tmux symlink: %v", err)
	}

	// Re-run with managed tmux, gmux, and grid now installed: idempotent, all roster tools present.
	f2 := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
		}
		if filepath.Base(req.Name) == releases.GmuxBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("gmux version v" + testGmuxVersion + "\n")}
		}
		if filepath.Base(req.Name) == releases.GridBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("grid version v" + testGridVersion + "\n")}
		}
		if filepath.Base(req.Name) == hexokitToolName && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f2)
	stdout.Reset()
	stderr.Reset()
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
		t.Fatalf("second runInstall err = %v", err)
	}
	if !strings.Contains(stdout.String(), allInstalledMsg) {
		t.Errorf("second runInstall should be idempotent (%q), got:\n%s", allInstalledMsg, stdout.String())
	}
}

func TestInstall_AllAlreadyInstalled(t *testing.T) {
	t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))
	installTmuxPathFake(t, "/usr/bin/tmux")
	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
	seedManagedGmux(t, home, testGmuxVersion)
	seedManagedGrid(t, home, testGridVersion)
	seedDirectInstall(t, home, releases.GridDesktopName, "0.2.0", map[string]string{
		releases.GridDesktopAppImageBin: "appimage",
	}, []releases.SymlinkSpec{{LinkName: releases.GridDesktopName, TargetBin: releases.GridDesktopAppImageBin}})

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
		}
		if filepath.Base(req.Name) == releases.GmuxBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("gmux version v" + testGmuxVersion + "\n")}
		}
		if filepath.Base(req.Name) == releases.GridBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("grid version v" + testGridVersion + "\n")}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
		t.Fatalf("runInstall err = %v, want nil", err)
	}
	if got, want := stdout.String(), shllSelfInstallNote+"\nAll shll tools already installed.\n"+nextStepsAgentOnly; got != want {
		t.Fatalf("stdout = %q, want %q", got, want)
	}
}

func TestInstall_OneDownloadFailsContinuesOthers(t *testing.T) {
	// Fail brew-linux-amd64.tar.gz specifically.
	startReleaseServer(t, defaultDirectAssets(), &fakeAssetSpec{
		version: testTmuxVersion,
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "brew-linux-amd64.tar.gz")
	installTmuxPathFake(t, "/usr/bin/tmux")

	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	t0 := time.Unix(1000, 0)
	installFakeClock(t, t0, t0.Add(15*time.Second))

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		if filepath.Base(req.Name) == hexokitToolName && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
			return rkDesktopStatusResult(false)
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil)
	if !errors.Is(err, errSilent) {
		t.Fatalf("runInstall err = %v, want errSilent", err)
	}
	// fab-kit failed, the other 6 direct tools + tmux + hexokit-desktop succeeded.
	if _, err := os.Lstat(filepath.Join(releases.BinDir(home), "wt")); err != nil {
		t.Errorf("wt should be installed despite fab-kit failure: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(releases.BinDir(home), "fab-kit")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("fab-kit should not be linked after download failure")
	}
	if !strings.Contains(stdout.String(), "10 succeeded, 1 failed in 15s") {
		t.Errorf("stdout missing partial summary:\n%s", stdout.String())
	}
}

func TestInstall_DryRunPreviewAndNoWrites(t *testing.T) {
	installTmuxPathFake(t, "") // missing tmux
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(false)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)
	restorePlat := releases.SetPlatformForTest("linux", "amd64")
	defer restorePlat()

	env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
	home := filepath.Join(dir, "shll-home")

	var stdout, stderr bytes.Buffer
	if err := runInstall(context.Background(), env, &stdout, &stderr, true, false, false, false, nil); err != nil {
		t.Fatalf("runInstall --dry-run err = %v", err)
	}
	out := stdout.String()
	for _, want := range []string{
		"Would install 11 tools:",
		"tmux-<latest>-linux-amd64.tar.gz (shllai/tmux)",
		"gmux-<latest>-linux-amd64.tar.gz (shllai/gmux)",
		"grid-<latest>-linux-amd64.tar.gz (shllai/grid)",
		"hexokit-linux-amd64.tar.gz",
		"hexokit desktop install",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run preview missing %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dry-run must not create %s", home)
	}
	assertDryRunNoSetupWrites(t, f, dir)
}

func TestInstall_RejectsPositionalArgs(t *testing.T) {
	for _, args := range [][]string{{"hop", "wt"}, {"shll"}, {"hexokit-desktop"}, {"gmux"}, {"hexokit-grid"}, {"xk-grid"}, {"unknown"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := &fakeRunner{}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			cmd := newRootCmd()
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs(append([]string{"install"}, args...))
			if code := translateExit(cmd.Execute()); code != 1 {
				t.Fatalf("exit code = %d, want 1", code)
			}
			if !strings.Contains(stderr.String(), installToolNamesRejected) || stdout.Len() != 0 {
				t.Errorf("stdout = %q, stderr = %q", &stdout, &stderr)
			}
			if len(f.recordedCalls()) != 0 {
				t.Errorf("unexpected subprocess calls: %+v", f.recordedCalls())
			}
		})
	}

	for _, args := range [][]string{{"--all"}, {"gridd", "--all"}, {"grid-desktop", "--all"}, {"grid", "hop", "--all"}} {
		t.Run("all-misuse-"+strings.Join(args, "_"), func(t *testing.T) {
			f := &fakeRunner{}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			cmd := newRootCmd()
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs(append([]string{"install"}, args...))
			if code := translateExit(cmd.Execute()); code != usageExitCode {
				t.Fatalf("args=%v: exit code = %d, want %d", args, code, usageExitCode)
			}
			if len(f.recordedCalls()) != 0 {
				t.Errorf("unexpected subprocess calls: %+v", f.recordedCalls())
			}
		})
	}
}

func TestInstall_RkDesktopRefusalsSkipWithNote(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")
	cases := []struct {
		name      string
		refusal   string
		wantToken string
	}{
		{"macOS-only", "Error: rk desktop is macOS-only (the shell is packaged as a macOS .app)\n", desktopMacOnlyRefusalToken},
		{"headless-linux", "Error: xk desktop requires a graphical display on Linux (no DISPLAY or WAYLAND_DISPLAY set; pass --force to install anyway)\n", desktopHeadlessLinuxRefusalToken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env, dir := installWiredEnvDir(t)
			home := filepath.Join(dir, "shll-home")
			seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
			seedManagedGmux(t, home, testGmuxVersion)
			seedManagedGrid(t, home, testGridVersion)

			f := &fakeRunner{respond: func(req proc.Request) proc.Result {
				if filepath.Base(req.Name) == "tmux" {
					return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
				}
				if filepath.Base(req.Name) == releases.GmuxBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
					return proc.Result{Stdout: []byte("gmux version v" + testGmuxVersion + "\n")}
				}
				if filepath.Base(req.Name) == releases.GridBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
					return proc.Result{Stdout: []byte("grid version v" + testGridVersion + "\n")}
				}
				if isRkDesktopProbe(req) {
					return proc.Result{Stderr: []byte(tc.refusal), ExitCode: 1}
				}
				return proc.Result{}
			}}
			installFakeRunner(t, f)

			var stdout, stderr bytes.Buffer
			if err := runInstall(context.Background(), env, &stdout, &stderr, false, true /*noTrust*/, false, true, nil); err != nil {
				t.Fatalf("runInstall err = %v, want nil", err)
			}
			if !strings.Contains(stdout.String(), "hexokit-desktop") || !strings.Contains(stdout.String(), tc.wantToken) {
				t.Errorf("stdout missing refusal skip note (%s):\n%s", tc.wantToken, stdout.String())
			}
			if invocationsContain(f.recordedCalls(), hexokitToolName, "desktop", "install") {
				t.Fatal("`hexokit desktop install` must not run when refused")
			}
		})
	}
}

func TestInstall_NoTrustCompatibilityNoOp(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")
	env, dir := installWiredEnvDir(t)
	home := filepath.Join(dir, "shll-home")
	seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
	seedManagedGmux(t, home, testGmuxVersion)
	seedManagedGrid(t, home, testGridVersion)

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if filepath.Base(req.Name) == "tmux" {
			return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
		}
		if filepath.Base(req.Name) == releases.GmuxBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("gmux version v" + testGmuxVersion + "\n")}
		}
		if filepath.Base(req.Name) == releases.GridBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("grid version v" + testGridVersion + "\n")}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, true, false, true, nil); err != nil {
		t.Fatalf("runInstall --no-trust err = %v", err)
	}
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary {
			t.Fatalf("--no-trust must make no brew calls, got %+v", c)
		}
	}
}

func TestInstall_ProgressEmissionOrder(t *testing.T) {
	startReleaseServer(t, defaultDirectAssets(), &fakeAssetSpec{
		version: testTmuxVersion,
		files:   map[string]string{"tmux": "tmux-bin"},
	}, "")
	installTmuxPathFake(t, "")
	forceProgressTTY(t)
	installFakeClock(t)

	env, _ := installWiredEnvDir(t)
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if filepath.Base(req.Name) == hexokitToolName && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "status" {
			return rkDesktopStatusResult(true)
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
		t.Fatalf("runInstall err = %v, stderr: %s", err, stderr.String())
	}
	got := stderr.String()
	if !strings.HasPrefix(got, "\x1b]9;4;1;0\x07") || !strings.HasSuffix(got, "\x1b]9;4;1;100\x07\x1b]9;4;0;0\x07") {
		t.Errorf("unexpected OSC 9;4 sequence: %q", got)
	}
}

// --- post-install setup & nudge tests -----------------------------------------

func allInstalledHexokitState(hexokitOnPath bool) *fakeRunner {
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
		}
		if filepath.Base(req.Name) == releases.GmuxBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("gmux version v" + testGmuxVersion + "\n")}
		}
		if filepath.Base(req.Name) == releases.GridBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("grid version v" + testGridVersion + "\n")}
		}
		if (req.Name == "hexokit" || req.Name == "rk") && len(req.Args) == 1 && req.Args[0] == "--version" {
			if hexokitOnPath {
				return proc.Result{Stdout: []byte("hexokit 3.0.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}
		if isRkDesktopProbe(req) {
			return rkDesktopStatusResult(true)
		}
		return proc.Result{}
	}}
}

func assertDryRunNoSetupWrites(t *testing.T, f *fakeRunner, dir string) {
	t.Helper()
	rc, err := os.ReadFile(filepath.Join(dir, ".zshrc"))
	if err != nil {
		t.Fatalf("read rc: %v", err)
	}
	if got, want := string(rc), "export FOO=bar\n"; got != want {
		t.Fatalf("dry-run must not wire the rc file: got %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run must write no skill files under $HOME")
	}
	for _, c := range f.recordedCalls() {
		if c.Name == hexokitToolName && len(c.Args) > 0 && c.Args[0] == "agent" {
			t.Fatalf("dry-run must not invoke hexokit agent setup, got %+v", c)
		}
	}
}

func TestInstall_PostInstallSetupTests(t *testing.T) {
	installTmuxPathFake(t, "/usr/bin/tmux")

	t.Run("nudges shown when unwired and opted out", func(t *testing.T) {
		f := allInstalledHexokitState(false)
		installFakeRunner(t, f)
		env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		seedManagedGmux(t, home, testGmuxVersion)
		seedManagedGrid(t, home, testGridVersion)
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, true, true, nil); err != nil {
			t.Fatalf("runInstall err = %v", err)
		}
		out := stdout.String()
		if !strings.Contains(out, nextStepsHeader) || !strings.Contains(out, "shll setup shell") || !strings.Contains(out, "shll setup agent") {
			t.Fatalf("missing nudges: %q", out)
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if string(rc) != "export FOO=bar\n" {
			t.Fatalf("rc modified despite --no-shell-setup: %q", string(rc))
		}
	})

	t.Run("auto shell setup wires rc file", func(t *testing.T) {
		f := allInstalledHexokitState(false)
		installFakeRunner(t, f)
		env, dir := installEnvDir(t, "/bin/zsh", "export FOO=bar\n")
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		seedManagedGmux(t, home, testGmuxVersion)
		seedManagedGrid(t, home, testGridVersion)
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
			t.Fatalf("runInstall err = %v", err)
		}
		rc, _ := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if !strings.Contains(string(rc), openSentinel) || !strings.Contains(string(rc), `eval "$(shll shell-init zsh)"`) {
			t.Fatalf("rc not wired: %q", string(rc))
		}
		if !strings.Contains(stdout.String(), "exec $SHELL") {
			t.Fatalf("missing exec $SHELL reminder: %q", stdout.String())
		}
	})

	t.Run("auto agent setup places skills and delegates --yes", func(t *testing.T) {
		f := allInstalledHexokitState(true)
		installFakeRunner(t, f)
		forceClaudeGate(t, true)

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		seedManagedGmux(t, home, testGmuxVersion)
		seedManagedGrid(t, home, testGridVersion)
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, false, nil); err != nil {
			t.Fatalf("runInstall err = %v", err)
		}
		for _, rel := range []string{".agents/skills", ".claude/skills"} {
			p := filepath.Join(dir, rel, skillDirName, skillFileName)
			content, err := os.ReadFile(p)
			if err != nil || string(content) != agentSkillContent {
				t.Fatalf("skill at %s: err=%v", p, err)
			}
		}
		if !invocationsContain(f.recordedCalls(), hexokitToolName, "agent", "setup", "--yes") {
			t.Fatalf("expected `hexokit agent setup --yes`, calls: %+v", f.recordedCalls())
		}
	})

	t.Run("agent auto-run tears down before setup", func(t *testing.T) {
		f := teardownFake(hexokitHelpWithTeardown, 0, 0)
		installFakeRunner(t, f)
		var stdout, stderr bytes.Buffer
		runPostInstallSetup(context.Background(), installWiredEnv(t), &stdout, &stderr, false, false, false)
		want := []string{"agent --help", "agent teardown --yes", "agent setup --yes"}
		if got := hexokitCalls(f); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("hexokit calls = %q, want %q", got, want)
		}
	})

	t.Run("post-install setup upgrades pre-migration eval-only block", func(t *testing.T) {
		f := allInstalledHexokitState(false)
		installFakeRunner(t, f)
		preMigration := "export FOO=bar\n# >>> shll >>>\neval \"$(shll shell-init zsh)\"\n# <<< shll <<<\n"
		env, dir := installEnvDir(t, "/bin/zsh", preMigration)

		var stdout, stderr bytes.Buffer
		runPostInstallSetup(context.Background(), env, &stdout, &stderr, false, false, true)
		rc, err := os.ReadFile(filepath.Join(dir, ".zshrc"))
		if err != nil {
			t.Fatalf("read .zshrc: %v", err)
		}
		want := "export FOO=bar\n" + tNewBlockZsh
		if string(rc) != want {
			t.Fatalf("expected pre-migration block to be upgraded:\ngot:\n%q\nwant:\n%q", string(rc), want)
		}
		if !strings.Contains(stdout.String(), "exec $SHELL") {
			t.Fatalf("expected exec $SHELL reminder after upgrade:\n%s", stdout.String())
		}
	})

	t.Run("unresolved $SHELL warns and prints PATH + setup hints instead of silent skip", func(t *testing.T) {
		f := allInstalledHexokitState(false)
		installFakeRunner(t, f)
		env, dir := installEnvDir(t, "/bin/sh", "export FOO=bar\n")

		var stdout, stderr bytes.Buffer
		runPostInstallSetup(context.Background(), env, &stdout, &stderr, false, false, true)
		if !strings.Contains(stderr.String(), "$SHELL=\"/bin/sh\" is unsupported") {
			t.Fatalf("expected unresolved-$SHELL warning on stderr, got: %q", stderr.String())
		}
		wantBin := filepath.Join(dir, "shll-home", "bin")
		if !strings.Contains(stdout.String(), "export PATH=\""+wantBin+":$PATH\"") {
			t.Fatalf("expected export PATH hint in stdout, got: %q", stdout.String())
		}
		if !strings.Contains(stdout.String(), "shll setup shell") {
			t.Fatalf("expected shll setup shell nudge in stdout, got: %q", stdout.String())
		}
	})

	t.Run("corrupt sentinel block warns and prints setup nudge instead of silent skip", func(t *testing.T) {
		f := allInstalledHexokitState(false)
		installFakeRunner(t, f)
		env, _ := installEnvDir(t, "/bin/zsh", openSentinel+"\neval \"$(shll shell-init zsh)\"\n")

		var stdout, stderr bytes.Buffer
		runPostInstallSetup(context.Background(), env, &stdout, &stderr, false, false, true)
		if !strings.Contains(stderr.String(), "corrupted shll sentinel block") {
			t.Fatalf("expected corrupt-block warning on stderr, got: %q", stderr.String())
		}
		if !strings.Contains(stdout.String(), "shll setup shell") {
			t.Fatalf("expected shll setup shell nudge in stdout, got: %q", stdout.String())
		}
	})
}

func TestInstall_ProvisionsGridAndGmuxOnExistingInstallAndPreservesLegacy(t *testing.T) {
	t.Run("existing install provisions grid, gmux, and gmuxd unconditionally over system binaries without removing legacy", func(t *testing.T) {
		startReleaseServer(t, defaultDirectAssets(), &fakeAssetSpec{
			version: testTmuxVersion,
			files:   map[string]string{"tmux": "tmux-hk1"},
		}, "")

		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			switch name {
			case "tmux":
				return "/usr/bin/tmux"
			case "gmux":
				return "/usr/local/bin/gmux"
			case "grid":
				return "/usr/local/bin/grid"
			default:
				return ""
			}
		}

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		// Seed an existing complete stable install (without grid or gmux) PLUS legacy hexomux and hexokit-grid.
		seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		for _, tool := range Roster {
			if tool.directManaged() && tool.Name != gridToolName {
				spec := defaultDirectAssets()[tool.Repo]
				seedDirectInstall(t, home, tool.Name, spec.version, spec.files, tool.releaseSpec().Symlinks)
			}
		}
		seedDirectInstall(t, home, "hexomux", "0.1.3", map[string]string{"hexomux": "hm", "hexomuxd": "hmd"}, []releases.SymlinkSpec{
			{LinkName: "hexomux", TargetBin: "hexomux"},
			{LinkName: "hexomuxd", TargetBin: "hexomuxd"},
		})
		seedDirectInstall(t, home, "hexokit-grid", "4.1.0-grid.3", map[string]string{"hexokit-grid": "legacy-grid"}, []releases.SymlinkSpec{
			{LinkName: "hexokit-grid", TargetBin: "hexokit-grid"},
			{LinkName: "xk-grid", TargetBin: "hexokit-grid"},
		})

		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
				return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
			}
			if req.Name == "/usr/local/bin/gmux" && len(req.Args) == 1 && req.Args[0] == "--version" {
				return proc.Result{Stdout: []byte("gmux version v0.1.3\n")}
			}
			if req.Name == "/usr/local/bin/grid" && len(req.Args) == 1 && req.Args[0] == "--version" {
				return proc.Result{Stdout: []byte("grid version v0.0.9\n")}
			}
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
			t.Fatalf("runInstall err = %v, stderr: %s", err, stderr.String())
		}
		if ver, ok := releases.GmuxInstalled(home); !ok || ver != testGmuxVersion {
			t.Fatalf("GmuxInstalled = (%q, %v), want (%q, true)", ver, ok, testGmuxVersion)
		}
		if ver, ok := releases.GridInstalled(home); !ok || ver != testGridVersion {
			t.Fatalf("GridInstalled = (%q, %v), want (%q, true)", ver, ok, testGridVersion)
		}
		if !strings.Contains(stdout.String(), "installed gmux "+testGmuxVersion) ||
			!strings.Contains(stdout.String(), "installed grid "+testGridVersion) {
			t.Errorf("expected gmux + grid install output:\n%s", stdout.String())
		}
		// Retain stable hexokit + tmux, and do NOT automatically remove legacy hexomux or hexokit-grid.
		for _, retained := range []string{"hexokit", "xk", "tmux", "hexomux", "hexomuxd", "hexokit-grid", "xk-grid"} {
			if _, err := os.Lstat(filepath.Join(releases.BinDir(home), retained)); err != nil {
				t.Errorf("expected bin/%s to remain untouched: %v", retained, err)
			}
		}
	})

	t.Run("repairs partial managed gmux missing gmuxd and colliding foreign bin/grid", func(t *testing.T) {
		startReleaseServer(t, defaultDirectAssets(), &fakeAssetSpec{
			version: testTmuxVersion,
			files:   map[string]string{"tmux": "tmux-hk1"},
		}, "")
		installTmuxPathFake(t, "")

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		for _, tool := range Roster {
			if tool.directManaged() {
				spec := defaultDirectAssets()[tool.Repo]
				seedDirectInstall(t, home, tool.Name, spec.version, spec.files, tool.releaseSpec().Symlinks)
			}
		}
		seedManagedGmux(t, home, testGmuxVersion)
		// Break gmux by removing bin/gmuxd; break grid by replacing bin/grid with a foreign regular file.
		if err := os.Remove(filepath.Join(releases.BinDir(home), releases.GmuxDaemonName)); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(filepath.Join(releases.BinDir(home), releases.GridBinaryName))
		if err := os.WriteFile(filepath.Join(releases.BinDir(home), releases.GridBinaryName), []byte("foreign"), 0o755); err != nil {
			t.Fatal(err)
		}

		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
				return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
			}
			if filepath.Base(req.Name) == releases.GmuxBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
				return proc.Result{Stdout: []byte("gmux version v" + testGmuxVersion + "\n")}
			}
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, false, true, nil); err != nil {
			t.Fatalf("runInstall err = %v, stderr: %s", err, stderr.String())
		}
		if ver, ok := releases.GmuxInstalled(home); !ok || ver != testGmuxVersion {
			t.Fatalf("GmuxInstalled after repair = (%q, %v), want (%q, true)", ver, ok, testGmuxVersion)
		}
		if ver, ok := releases.GridInstalled(home); !ok || ver != testGridVersion {
			t.Fatalf("GridInstalled after collision repair = (%q, %v), want (%q, true)", ver, ok, testGridVersion)
		}
	})

	t.Run("missing grid release fails closed without blocking gmux or corrupting existing installs", func(t *testing.T) {
		assets := defaultDirectAssets()
		delete(assets, "grid")
		startReleaseServer(t, assets, &fakeAssetSpec{
			version: testTmuxVersion,
			files:   map[string]string{"tmux": "tmux-hk1"},
		}, "")
		installTmuxPathFake(t, "")

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		for _, tool := range Roster {
			if tool.directManaged() && tool.Name != gridToolName {
				spec := assets[tool.Repo]
				seedDirectInstall(t, home, tool.Name, spec.version, spec.files, tool.releaseSpec().Symlinks)
			}
		}

		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
				return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
			}
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		err := runInstall(context.Background(), env, &stdout, &stderr, false, false, true, true, nil)
		if !errors.Is(err, errSilent) {
			t.Fatalf("runInstall err = %v, want errSilent when grid release missing", err)
		}
		if ver, ok := releases.GmuxInstalled(home); !ok || ver != testGmuxVersion {
			t.Fatalf("gmux must still be installed when grid release is missing: (%q, %v)", ver, ok)
		}
		if ver, ok := releases.InstalledVersion(home, "hexokit", "hexokit"); !ok || ver != "3.10.0" {
			t.Fatalf("existing hexokit corrupted: (%q, %v)", ver, ok)
		}
		if !strings.Contains(stderr.String(), "shll install: grid:") {
			t.Errorf("expected grid error on stderr:\n%s", stderr.String())
		}
	})
}

func TestInstall_GridProfilesAndWholeSuiteAutoAdoption(t *testing.T) {
	t.Run("bare whole-suite auto-links gridd when archive ships matched pair", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["grid"] = fakeAssetSpec{
			version: "0.2.0",
			files: map[string]string{
				"grid":                         "grid-0.2.0",
				"gridd":                        "gridd-0.2.0",
				releases.GridCodeBridgeVSIX:    "vsix",
				releases.GridCodeBridgeVersion: "0.2.0\n",
			},
		}
		startReleaseServer(t, assets, &fakeAssetSpec{version: testTmuxVersion, files: map[string]string{"tmux": "tmux"}}, "")
		installTmuxPathFake(t, "")
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, true, true, nil); err != nil {
			t.Fatalf("runInstall err = %v, stderr=%s", err, stderr.String())
		}
		if ver, ok := releases.GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GriddInstalled = (%q, %v), want (0.2.0, true)", ver, ok)
		}
		if !releases.GridCodeBridgeInstalled(home, "0.2.0") {
			t.Fatal("code-bridge not installed")
		}
	})

	t.Run("shll install grid dry-run and live client isolation", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["grid"] = fakeAssetSpec{
			version: "0.2.0",
			files: map[string]string{
				"grid":                         "grid-0.2.0",
				"gridd":                        "gridd-0.2.0",
				releases.GridCodeBridgeVSIX:    "vsix",
				releases.GridCodeBridgeVersion: "0.2.0\n",
			},
		}
		startReleaseServer(t, assets, nil, "")
		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{Err: proc.ErrNotFound}
		}})

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")

		var stdout, stderr bytes.Buffer
		if err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{dryRun: true}, []string{"grid"}); err != nil {
			t.Fatalf("dry-run err = %v", err)
		}
		if !strings.Contains(stdout.String(), "grid-<latest>-linux-amd64.tar.gz") {
			t.Errorf("dry-run preview unexpected:\n%s", stdout.String())
		}
		if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
			// installWiredEnvDir creates shll-home/env; check libexec/grid does not exist.
			if _, gerr := os.Stat(releases.ToolLibexecDir(home, "grid")); !errors.Is(gerr, os.ErrNotExist) {
				t.Fatal("dry-run created libexec/grid")
			}
		}

		stdout.Reset()
		stderr.Reset()
		if err := runInstallWithOptions(context.Background(), env, &stdout, &stderr, installOptions{noShellSetup: true, noAgentSetup: true}, []string{"grid"}); err != nil {
			t.Fatalf("install grid err = %v, stderr=%s", err, stderr.String())
		}
		if ver, ok := releases.GridInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GridInstalled = (%q, %v), want (0.2.0, true)", ver, ok)
		}
		if releases.GriddLinkPresent(home) {
			t.Fatal("shll install grid must not create bin/gridd")
		}
		if _, ok := releases.GmuxInstalled(home); ok {
			t.Fatal("shll install grid must not install gmux")
		}
		if _, ok := releases.InstalledVersion(home, "tmux", "tmux"); ok {
			t.Fatal("shll install grid must not install tmux")
		}
	})
}

func startDesktopAwareReleaseServer(t *testing.T, osName, archName string, assets map[string]fakeAssetSpec, tmuxAsset *fakeAssetSpec, desktopAsset string, desktopBytes []byte, desktopSumHex string) *httptest.Server {
	t.Helper()
	tarCache := map[string][]byte{}
	digestCache := map[string]string{}
	repoTag := map[string]string{}
	repoTar := map[string]string{}

	register := func(repo, ver, tarName string, files map[string]string) {
		data, sum := makeToolTarGz(t, files)
		tarCache[tarName] = data
		digestCache[tarName] = sum
		repoTag[repo] = "v" + strings.TrimPrefix(ver, "v")
		repoTar[repo] = tarName
	}
	for _, tool := range Roster {
		if !tool.directManaged() {
			continue
		}
		if spec, ok := assets[tool.Repo]; ok {
			ver := strings.TrimPrefix(spec.version, "v")
			tarName := strings.NewReplacer("{version}", ver, "{os}", osName, "{arch}", archName).Replace(tool.Tarball)
			register(tool.Repo, ver, tarName, spec.files)
		}
	}
	if spec, ok := assets["shll"]; ok {
		register(shllSelf.Repo, spec.version, fmt.Sprintf("shll-%s-%s.tar.gz", osName, archName), spec.files)
	}
	if spec, ok := assets[releases.GmuxRepo]; ok {
		ver := strings.TrimPrefix(spec.version, "v")
		tarName := fmt.Sprintf("gmux-%s-%s-%s.tar.gz", ver, osName, archName)
		register(releases.GmuxRepo, ver, tarName, spec.files)
	}
	if tmuxAsset != nil {
		ver := strings.TrimPrefix(tmuxAsset.version, "v")
		tarName := fmt.Sprintf("tmux-%s-%s-%s.tar.gz", ver, osName, archName)
		register(releases.TmuxRepo, ver, tarName, tmuxAsset.files)
	}
	if desktopAsset != "" {
		tarCache[desktopAsset] = desktopBytes
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) == 4 && parts[0] == "shllai" && parts[2] == "releases" && parts[3] == "latest" {
			tag, ok := repoTag[parts[1]]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Location", srv.URL+"/shllai/"+parts[1]+"/releases/tag/"+tag)
			w.WriteHeader(http.StatusFound)
			return
		}
		if len(parts) == 6 && parts[0] == "shllai" && parts[2] == "releases" && parts[3] == "download" {
			repo, file := parts[1], parts[5]
			if file == "checksums.txt" {
				tarName, ok := repoTar[repo]
				if !ok {
					http.NotFound(w, r)
					return
				}
				fmt.Fprintf(w, "%s  %s\n", digestCache[tarName], tarName)
				if repo == releases.GridRepo && desktopAsset != "" && desktopSumHex != "" {
					fmt.Fprintf(w, "%s  %s\n", desktopSumHex, desktopAsset)
				}
				return
			}
			data, ok := tarCache[file]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	t.Cleanup(releases.SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }))
	t.Cleanup(releases.SetPlatformForTest(osName, archName))
	return srv
}

func TestInstall_WholeSuiteGridDesktop(t *testing.T) {
	t.Run("graphical Linux installs grid-desktop and is idempotent on re-run", func(t *testing.T) {
		deskBytes := []byte("#!/bin/sh\necho grid-desktop\n")
		sum := sha256.Sum256(deskBytes)
		deskHex := hex.EncodeToString(sum[:])
		deskAsset := "grid-desktop-" + testGridVersion + "-x86_64.AppImage"

		startDesktopAwareReleaseServer(t, "linux", "amd64", defaultDirectAssets(), &fakeAssetSpec{
			version: testTmuxVersion,
			files:   map[string]string{"tmux": "tmux"},
		}, deskAsset, deskBytes, deskHex)
		installTmuxPathFake(t, "")
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		baseEnv, dir := installWiredEnvDir(t)
		env := func(k string) string {
			if k == "DISPLAY" {
				return ":0"
			}
			return baseEnv(k)
		}
		home := filepath.Join(dir, "shll-home")

		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, true, true, nil); err != nil {
			t.Fatalf("runInstall err = %v, stderr=%s", err, stderr.String())
		}
		if ver, ok := releases.GridDesktopInstalled(home); !ok || ver != testGridVersion {
			t.Fatalf("GridDesktopInstalled = (%q, %v), want (%s, true)", ver, ok, testGridVersion)
		}
		if !strings.Contains(stdout.String(), "installed grid-desktop "+testGridVersion) {
			t.Errorf("expected installed grid-desktop output:\n%s", stdout.String())
		}

		// Re-run is idempotent: skips silently and prints All shll tools already installed.
		stdout.Reset()
		stderr.Reset()
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if filepath.Base(req.Name) == "tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
				return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
			}
			if filepath.Base(req.Name) == releases.GmuxBinaryName {
				return proc.Result{Stdout: []byte("gmux version v" + testGmuxVersion + "\n")}
			}
			if filepath.Base(req.Name) == releases.GridBinaryName {
				return proc.Result{Stdout: []byte("grid version v" + testGridVersion + "\n")}
			}
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			return proc.Result{Stdout: []byte(req.Name + " v1.0.0\n")}
		}})
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, true, true, nil); err != nil {
			t.Fatalf("re-run err = %v, stderr=%s", err, stderr.String())
		}
		if !strings.Contains(stdout.String(), allInstalledMsg) {
			t.Errorf("expected %q on idempotent re-run:\n%s", allInstalledMsg, stdout.String())
		}
	})

	t.Run("graphical Linux fails closed on checksum mismatch", func(t *testing.T) {
		deskBytes := []byte("corrupted-appimage")
		deskAsset := "grid-desktop-" + testGridVersion + "-x86_64.AppImage"
		startDesktopAwareReleaseServer(t, "linux", "amd64", defaultDirectAssets(), &fakeAssetSpec{
			version: testTmuxVersion,
			files:   map[string]string{"tmux": "tmux"},
		}, deskAsset, deskBytes, strings.Repeat("0", 64))
		installTmuxPathFake(t, "")
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		baseEnv, dir := installWiredEnvDir(t)
		env := func(k string) string {
			if k == "DISPLAY" {
				return ":0"
			}
			return baseEnv(k)
		}
		home := filepath.Join(dir, "shll-home")

		var stdout, stderr bytes.Buffer
		err := runInstall(context.Background(), env, &stdout, &stderr, false, false, true, true, nil)
		if !errors.Is(err, errSilent) {
			t.Fatalf("expected fail-closed errSilent on checksum mismatch, got %v", err)
		}
		if _, ok := releases.GridDesktopInstalled(home); ok {
			t.Fatal("grid-desktop must not be installed on checksum mismatch")
		}
		if !strings.Contains(stderr.String(), "shll install: grid-desktop:") {
			t.Errorf("expected grid-desktop error on stderr:\n%s", stderr.String())
		}
	})

	t.Run("headless Linux skips grid-desktop cleanly with note", func(t *testing.T) {
		startDesktopAwareReleaseServer(t, "linux", "amd64", defaultDirectAssets(), &fakeAssetSpec{
			version: testTmuxVersion,
			files:   map[string]string{"tmux": "tmux"},
		}, "", nil, "")
		installTmuxPathFake(t, "")
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, true, true, nil); err != nil {
			t.Fatalf("headless runInstall err = %v, stderr=%s", err, stderr.String())
		}
		if !strings.Contains(stdout.String(), "note: grid-desktop skipped") {
			t.Errorf("expected grid-desktop skip note:\n%s", stdout.String())
		}
		if _, ok := releases.GridDesktopInstalled(home); ok {
			t.Fatal("grid-desktop should not be installed on headless Linux")
		}
	})

	t.Run("macOS installs Grid.app and fails closed on codesign failure", func(t *testing.T) {
		dmgBytes := []byte("fake-dmg")
		sum := sha256.Sum256(dmgBytes)
		dmgHex := hex.EncodeToString(sum[:])
		dmgAsset := "grid-desktop-" + testGridVersion + "-arm64.dmg"

		startDesktopAwareReleaseServer(t, "darwin", "arm64", defaultDirectAssets(), &fakeAssetSpec{
			version: testTmuxVersion,
			files:   map[string]string{"tmux": "tmux"},
		}, dmgAsset, dmgBytes, dmgHex)
		installTmuxPathFake(t, "")
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		desktopDir := filepath.Join(t.TempDir(), "Applications")
		t.Cleanup(releases.SetDesktopDirForTest(desktopDir))
		mountPoint := filepath.Join(t.TempDir(), "Volumes", "Grid")
		codesignFail := false
		t.Cleanup(releases.SetDesktopRunnerForTest(func(_ context.Context, name string, args ...string) ([]byte, []byte, int, error) {
			switch name {
			case "hdiutil":
				if len(args) > 0 && args[0] == "attach" {
					plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>system-entities</key><array><dict><key>mount-point</key><string>%s</string></dict></array></dict></plist>`, mountPoint)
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
				plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleShortVersionString</key><string>%s</string></dict></plist>`, testGridVersion)
				if err := os.WriteFile(plistPath, []byte(plist), 0o644); err != nil {
					return nil, nil, 1, err
				}
				return nil, nil, 0, nil
			}
			return nil, nil, 1, errors.New("unexpected command")
		}))

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, false, false, true, true, nil); err != nil {
			t.Fatalf("macOS runInstall err = %v, stderr=%s", err, stderr.String())
		}
		if ver, ok := releases.GridDesktopInstalled(home); !ok || ver != testGridVersion {
			t.Fatalf("GridDesktopInstalled(darwin) = (%q, %v), want (%s, true)", ver, ok, testGridVersion)
		}

		// Codesign failure on a fresh install fails closed.
		_ = releases.RemoveGridDesktop(home)
		codesignFail = true
		stdout.Reset()
		stderr.Reset()
		err := runInstall(context.Background(), env, &stdout, &stderr, false, false, true, true, nil)
		if !errors.Is(err, errSilent) {
			t.Fatalf("expected fail-closed errSilent on codesign failure, got %v", err)
		}
		if _, ok := releases.GridDesktopInstalled(home); ok {
			t.Fatal("Grid.app must not be installed when codesign fails")
		}
	})
}
