package main

import (
	"bufio"
	"bytes"
	"context"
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

// fakeGmuxdScript is a long-running gmuxd stand-in that announces when it is up,
// so startFakeGmuxd can wait for it.
const fakeGmuxdScript = "#!/bin/sh\necho ready\nexec sleep 30\n"

// startFakeGmuxd runs bin (seeded with fakeGmuxdScript) and returns once it is up.
// The wait matters: an update prunes the old version directory, and macOS SIGKILLs
// a process whose executable is deleted while it is still starting. The returned
// channel yields the exit error and is then closed.
func startFakeGmuxd(t *testing.T, bin string) (pid int, done <-chan error) {
	t.Helper()
	cmd := exec.Command(bin)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("gmuxd stand-in stdout: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start gmuxd stand-in: %v", err)
	}
	line, readErr := bufio.NewReader(stdout).ReadString('\n')

	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-exited
	})
	if readErr != nil || line != "ready\n" {
		t.Fatalf("gmuxd stand-in did not become ready: output %q, err %v", line, readErr)
	}
	return cmd.Process.Pid, exited
}

func TestUpdate_ManagedGmuxLifecycleAndDigest(t *testing.T) {
	setupRosterAtLatest := func(t *testing.T, home string, assets map[string]fakeAssetSpec) {
		t.Helper()
		seedDirectInstall(t, home, "shll", assets["shll"].version, assets["shll"].files, shllSelf.releaseSpec().Symlinks)
		seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux-hk1"}, releases.TmuxSpec().Symlinks)
		for _, tool := range Roster {
			if !tool.directManaged() {
				continue
			}
			spec := assets[tool.Repo]
			seedDirectInstall(t, home, tool.Name, spec.version, spec.files, tool.releaseSpec().Symlinks)
		}
	}

	t.Run("upgrades 0.1.3 to 0.1.4 with digest and skips agent-skill refresh and allow-major", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["shll"] = fakeAssetSpec{version: "0.9.0", files: map[string]string{"shll": "shll-new"}}
		assets["gmux"] = fakeAssetSpec{
			version: "0.1.4",
			files:   map[string]string{"gmux": "gmux-0.1.4", "gmuxd": "gmuxd-0.1.4"},
		}
		startReleaseServer(t, assets, &fakeAssetSpec{
			version: testTmuxVersion,
			files:   map[string]string{"tmux": "tmux-hk1"},
		}, "")
		installTmuxPathFake(t, "")

		clSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/repos/shllai/gmux/releases") {
				_, _ = w.Write([]byte(`[{"tag_name":"v0.1.4","name":"gmux v0.1.4","body":"* ship gmux and gmuxd identities"}]`))
				return
			}
			http.NotFound(w, r)
		}))
		defer clSrv.Close()
		restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
		defer restoreCL()

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		setupRosterAtLatest(t, home, assets)
		seedManagedGmux(t, home, "0.1.3")
		seedPlacedSkill(t, dir)

		managedTmux := filepath.Join(releases.BinDir(home), "tmux")
		managedGmux := filepath.Join(releases.BinDir(home), "gmux")
		managedGrid := filepath.Join(releases.BinDir(home), "grid")
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedTmux && slices.Equal(req.Args, []string{"-V"}) {
				return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
			}
			if req.Name == managedGmux && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("gmux version v0.1.3\n")}
			}
			if req.Name == managedGrid && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v" + testGridVersion + "\n")}
			}
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			if filepath.Base(req.Name) == hexokitToolName && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "update" {
				return proc.Result{}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdateWithOptions(context.Background(), env, &stdout, &stderr, updateOptions{allowMajor: false}, nil); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		if ver, ok := releases.GmuxInstalled(home); !ok || ver != "0.1.4" {
			t.Fatalf("GmuxInstalled = (%q, %v), want (0.1.4, true)", ver, ok)
		}
		if _, err := os.Stat(filepath.Join(releases.ToolLibexecDir(home, "gmux"), "0.1.3")); !os.IsNotExist(err) {
			t.Errorf("old gmux 0.1.3 dir should be pruned")
		}
		out := stdout.String()
		if !strings.Contains(out, "updated gmux 0.1.4") {
			t.Errorf("expected 'updated gmux 0.1.4' in stdout:\n%s", out)
		}
		if !strings.Contains(out, "What changed:") || !strings.Contains(out, "gmux 0.1.3 -> 0.1.4") {
			t.Errorf("expected gmux release digest in stdout:\n%s", out)
		}
		for _, c := range f.recordedCalls() {
			if filepath.Base(c.Name) == shllTargetToken && slices.Equal(c.Args, []string{setupSub, setupAgentLeaf, "--" + yesFlag}) {
				t.Errorf("gmux-only swap must skip agent skill refresh, got call %+v", c)
			}
		}

		// Second run at 0.1.4 skips swap cleanly.
		f2 := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedTmux && slices.Equal(req.Args, []string{"-V"}) {
				return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
			}
			if req.Name == managedGmux && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("gmux version v0.1.4\n")}
			}
			if req.Name == managedGrid && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v" + testGridVersion + "\n")}
			}
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			if filepath.Base(req.Name) == hexokitToolName && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "update" {
				return proc.Result{}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}}
		installFakeRunner(t, f2)
		stdout.Reset()
		stderr.Reset()
		if err := runUpdate(context.Background(), env, &stdout, &stderr, false, nil); err != nil {
			t.Fatalf("second runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		if strings.Contains(stdout.String(), "updated gmux") || strings.Contains(stdout.String(), "installed gmux") {
			t.Errorf("up-to-date gmux must not swap again:\n%s", stdout.String())
		}
	})

	t.Run("live-safe upgrade leaves running gmuxd process alive while swapping symlinks", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["shll"] = fakeAssetSpec{version: "0.9.0", files: map[string]string{"shll": "shll-new"}}
		assets["gmux"] = fakeAssetSpec{
			version: "0.1.4",
			files: map[string]string{
				"gmux":  "#!/bin/sh\necho gmux version v0.1.4\n",
				"gmuxd": "#!/bin/sh\necho gmuxd-0.1.4\n",
			},
		}
		startReleaseServer(t, assets, &fakeAssetSpec{
			version: testTmuxVersion,
			files:   map[string]string{"tmux": "tmux-hk1"},
		}, "")
		installTmuxPathFake(t, "")

		clSrv := httptest.NewServer(http.NotFoundHandler())
		defer clSrv.Close()
		restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
		defer restoreCL()

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		setupRosterAtLatest(t, home, assets)
		seedDirectInstall(t, home, releases.GmuxBinaryName, "0.1.3", map[string]string{
			releases.GmuxBinaryName: "#!/bin/sh\necho gmux version v0.1.3\n",
			releases.GmuxDaemonName: fakeGmuxdScript,
		}, releases.GmuxSpec().Symlinks)

		binDaemon := filepath.Join(releases.BinDir(home), releases.GmuxDaemonName)
		daemonPid, doneCh := startFakeGmuxd(t, binDaemon)

		if err := syscall.Kill(daemonPid, 0); err != nil {
			t.Fatalf("expected live gmuxd pid %d to be running before update: %v", daemonPid, err)
		}

		managedTmux := filepath.Join(releases.BinDir(home), "tmux")
		managedGmux := filepath.Join(releases.BinDir(home), "gmux")
		managedGrid := filepath.Join(releases.BinDir(home), "grid")
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedTmux && slices.Equal(req.Args, []string{"-V"}) {
				return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
			}
			if req.Name == managedGmux && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("gmux version v0.1.3\n")}
			}
			if req.Name == managedGrid && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v" + testGridVersion + "\n")}
			}
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			if filepath.Base(req.Name) == hexokitToolName && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "update" {
				return proc.Result{}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, false, nil); err != nil {
			t.Fatalf("runUpdate err = %v, stderr: %s", err, stderr.String())
		}

		select {
		case waitErr := <-doneCh:
			t.Fatalf("running gmuxd exited unexpectedly during shll update: %v", waitErr)
		default:
		}
		if err := syscall.Kill(daemonPid, 0); err != nil {
			t.Fatalf("running gmuxd pid %d died during shll update: %v", daemonPid, err)
		}

		if ver, ok := releases.GmuxInstalled(home); !ok || ver != "0.1.4" {
			t.Fatalf("GmuxInstalled = (%q, %v), want (0.1.4, true)", ver, ok)
		}
		curTarget, err := os.Readlink(releases.ToolCurrentLink(home, "gmux"))
		if err != nil || curTarget != "0.1.4" {
			t.Errorf("libexec/gmux/current = (%q, %v), want 0.1.4", curTarget, err)
		}
		newDaemonBytes, err := os.ReadFile(binDaemon)
		if err != nil || !strings.Contains(string(newDaemonBytes), "gmuxd-0.1.4") {
			t.Errorf("bin/gmuxd content = (%q, %v), want 0.1.4 binary", string(newDaemonBytes), err)
		}
		newCliBytes, err := os.ReadFile(managedGmux)
		if err != nil || !strings.Contains(string(newCliBytes), "v0.1.4") {
			t.Errorf("bin/gmux content = (%q, %v), want 0.1.4 binary", string(newCliBytes), err)
		}
	})
}

func TestUpdate_GridAndGmuxDefaultProvisioningAndTargetedCommands(t *testing.T) {
	t.Run("bare update on existing install provisions grid, gmux, and gmuxd without removing legacy", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["shll"] = fakeAssetSpec{version: "0.9.0", files: map[string]string{"shll": "shll-new"}}
		startReleaseServer(t, assets, &fakeAssetSpec{
			version: testTmuxVersion,
			files:   map[string]string{"tmux": "tmux-hk1"},
		}, "")
		installTmuxPathFake(t, "")

		clSrv := httptest.NewServer(http.NotFoundHandler())
		defer clSrv.Close()
		restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
		defer restoreCL()

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		// Seed complete existing stable install (WITHOUT grid or gmux) PLUS legacy hexomux/hexokit-grid.
		seedDirectInstall(t, home, "shll", "0.9.0", assets["shll"].files, shllSelf.releaseSpec().Symlinks)
		seedDirectInstall(t, home, "tmux", testTmuxVersion, map[string]string{"tmux": "tmux-hk1"}, releases.TmuxSpec().Symlinks)
		for _, tool := range Roster {
			if tool.directManaged() && tool.Name != gridToolName {
				spec := assets[tool.Repo]
				seedDirectInstall(t, home, tool.Name, spec.version, spec.files, tool.releaseSpec().Symlinks)
			}
		}
		seedDirectInstall(t, home, "hexomux", "0.1.3", map[string]string{"hexomux": "hm", "hexomuxd": "hmd"}, []releases.SymlinkSpec{
			{LinkName: "hexomux", TargetBin: "hexomux"},
			{LinkName: "hexomuxd", TargetBin: "hexomuxd"},
		})
		seedDirectInstall(t, home, "hexokit-grid", "4.1.0-grid.3", map[string]string{"hexokit-grid": "legacy"}, []releases.SymlinkSpec{
			{LinkName: "hexokit-grid", TargetBin: "hexokit-grid"},
			{LinkName: "xk-grid", TargetBin: "hexokit-grid"},
		})

		managedTmux := filepath.Join(releases.BinDir(home), "tmux")
		gridBin := filepath.Join(releases.BinDir(home), "grid")
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedTmux && slices.Equal(req.Args, []string{"-V"}) {
				return proc.Result{Stdout: []byte("tmux " + testTmuxVersion + "\n")}
			}
			if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--help"}) {
				return proc.Result{Stdout: []byte("Flags:\n  --post-swap  run post-swap\n")}
			}
			if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--post-swap"}) {
				return proc.Result{}
			}
			if isRkDesktopProbe(req) {
				return rkDesktopStatusResult(true)
			}
			if filepath.Base(req.Name) == hexokitToolName && len(req.Args) >= 2 && req.Args[0] == "desktop" && req.Args[1] == "update" {
				return proc.Result{}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, nil); err != nil {
			t.Fatalf("bare runUpdate err = %v, stderr: %s", err, stderr.String())
		}
		if ver, ok := releases.GridInstalled(home); !ok || ver != testGridVersion {
			t.Fatalf("GridInstalled = (%q, %v), want (%q, true)", ver, ok, testGridVersion)
		}
		if ver, ok := releases.GmuxInstalled(home); !ok || ver != testGmuxVersion {
			t.Fatalf("GmuxInstalled = (%q, %v), want (%q, true)", ver, ok, testGmuxVersion)
		}
		if !invocationsContain(f.recordedCalls(), gridBin, "update", "--post-swap") {
			t.Errorf("expected `%s update --post-swap`, calls: %+v", gridBin, f.recordedCalls())
		}
		// Retain stable hexokit + tmux and do NOT remove legacy hexomux/hexokit-grid.
		for _, retained := range []string{"hexokit", "xk", "tmux", "hexomux", "hexomuxd", "hexokit-grid", "xk-grid"} {
			if _, err := os.Lstat(filepath.Join(releases.BinDir(home), retained)); err != nil {
				t.Errorf("expected bin/%s preserved: %v", retained, err)
			}
		}
	})

	t.Run("targeted update grid upgrades grid client without pulling in gmux or gridd", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["grid"] = fakeAssetSpec{version: "0.2.0", files: map[string]string{"grid": "grid-0.2.0"}}
		startReleaseServer(t, assets, &fakeAssetSpec{version: testTmuxVersion, files: map[string]string{"tmux": "tmux"}}, "")

		clSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/repos/shllai/grid/releases") {
				_, _ = w.Write([]byte(`[{"tag_name":"v0.2.0","name":"v0.2.0","body":"* stable grid 0.2.0"}]`))
				return
			}
			http.NotFound(w, r)
		}))
		defer clSrv.Close()
		restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
		defer restoreCL()

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		hkTool, _ := rosterTool("hexokit")
		seedDirectInstall(t, home, "hexokit", "3.10.0", map[string]string{"hexokit": "hk"}, hkTool.releaseSpec().Symlinks)
		seedManagedGrid(t, home, "0.1.0")
		seedPlacedSkill(t, dir)

		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }

		gridBin := filepath.Join(releases.BinDir(home), "grid")
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == gridBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v0.1.0\n")}
			}
			if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--help"}) {
				return proc.Result{Stdout: []byte("Flags:\n  --post-swap  run post-swap\n")}
			}
			if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--post-swap"}) {
				return proc.Result{}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"grid"}); err != nil {
			t.Fatalf("runUpdate(grid) err = %v, stderr: %s", err, stderr.String())
		}
		if ver, ok := releases.GridInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GridInstalled = (%q, %v), want (0.2.0, true)", ver, ok)
		}
		if _, ok := releases.GmuxInstalled(home); ok {
			t.Fatalf("client-only update grid must not pull in gmux")
		}
		if releases.GriddLinkPresent(home) {
			t.Fatalf("client-only update grid must not create bin/gridd")
		}
		if !invocationsContain(f.recordedCalls(), gridBin, "update", "--post-swap") {
			t.Errorf("expected grid post-swap hook, calls: %+v", f.recordedCalls())
		}
		if !strings.Contains(stdout.String(), "grid 0.1.0 -> 0.2.0") || !strings.Contains(stdout.String(), "stable grid 0.2.0") {
			t.Errorf("expected grid release notes in digest:\n%s", stdout.String())
		}
		for _, c := range f.recordedCalls() {
			if filepath.Base(c.Name) == hexokitToolName || filepath.Base(c.Name) == "tmux" || c.Name == brewBinary {
				t.Errorf("targeted grid update must not invoke hexokit/tmux/brew: %+v", c)
			}
		}
	})

	t.Run("targeted update gridd upgrades matched grid+gridd pair and provisions missing gmux isolated from hexokit", func(t *testing.T) {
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

		clSrv := httptest.NewServer(http.NotFoundHandler())
		defer clSrv.Close()
		restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
		defer restoreCL()

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		hkTool, _ := rosterTool("hexokit")
		seedDirectInstall(t, home, "hexokit", "3.10.0", map[string]string{"hexokit": "hk"}, hkTool.releaseSpec().Symlinks)
		seedDirectInstall(t, home, releases.GridBinaryName, "0.1.0", map[string]string{
			releases.GridBinaryName:  "grid-0.1.0",
			releases.GriddBinaryName: "gridd-0.1.0",
		}, releases.GridServerSpec().Symlinks)

		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }

		gridBin := filepath.Join(releases.BinDir(home), "grid")
		griddBin := filepath.Join(releases.BinDir(home), "gridd")
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == gridBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v0.1.0\n")}
			}
			if req.Name == griddBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("gridd version v0.1.0\n")}
			}
			if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--help"}) {
				return proc.Result{Stdout: []byte("Flags:\n  --post-swap  run post-swap\n")}
			}
			if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--post-swap"}) {
				return proc.Result{}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}}
		installFakeRunner(t, f)

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"gridd"}); err != nil {
			t.Fatalf("runUpdate(gridd) err = %v, stderr: %s", err, stderr.String())
		}
		if ver, ok := releases.GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GriddInstalled = (%q, %v), want (0.2.0, true)", ver, ok)
		}
		if ver, ok := releases.GmuxInstalled(home); !ok || ver != testGmuxVersion {
			t.Fatalf("GmuxInstalled = (%q, %v), want (%q, true)", ver, ok, testGmuxVersion)
		}
		if !invocationsContain(f.recordedCalls(), gridBin, "update", "--post-swap") {
			t.Errorf("expected grid post-swap hook, calls: %+v", f.recordedCalls())
		}
		for _, c := range f.recordedCalls() {
			if filepath.Base(c.Name) == hexokitToolName || filepath.Base(c.Name) == "tmux" || c.Name == brewBinary {
				t.Errorf("targeted gridd update must not invoke hexokit/tmux/brew: %+v", c)
			}
		}
	})

	t.Run("targeted update gmux installs gmux and gmuxd standalone", func(t *testing.T) {
		assets := defaultDirectAssets()
		startReleaseServer(t, assets, &fakeAssetSpec{version: testTmuxVersion, files: map[string]string{"tmux": "tmux"}}, "")
		clSrv := httptest.NewServer(http.NotFoundHandler())
		defer clSrv.Close()
		restoreCL := changelog.SetTransportForTest(clSrv.URL, clSrv.Client())
		defer restoreCL()

		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }
		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{Err: proc.ErrNotFound}
		}})

		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"gmux"}); err != nil {
			t.Fatalf("runUpdate(gmux) err = %v, stderr: %s", err, stderr.String())
		}
		if ver, ok := releases.GmuxInstalled(home); !ok || ver != testGmuxVersion {
			t.Fatalf("GmuxInstalled = (%q, %v), want (%q, true)", ver, ok, testGmuxVersion)
		}
		if _, ok := releases.GridInstalled(home); ok {
			t.Errorf("targeted update gmux must not install grid")
		}
	})

	t.Run("missing grid release and bad checksum do not corrupt existing grid or gmux installations", func(t *testing.T) {
		env, dir := installWiredEnvDir(t)
		home := filepath.Join(dir, "shll-home")
		seedManagedGrid(t, home, "0.1.0")
		seedManagedGmux(t, home, "0.1.4")

		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }

		gridBin := filepath.Join(releases.BinDir(home), "grid")
		gmuxBin := filepath.Join(releases.BinDir(home), "gmux")
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == gridBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v0.1.0\n")}
			}
			if req.Name == gmuxBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("gmux version v0.1.4\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		// Case 1: missing grid release (404).
		var srv404 *httptest.Server
		srv404 = httptest.NewServer(http.NotFoundHandler())
		restore404 := releases.SetTransportForTest(srv404.URL, srv404.Client(), func(context.Context, time.Duration) error { return nil })
		restorePlat := releases.SetPlatformForTest("linux", "amd64")

		var stdout, stderr bytes.Buffer
		err := runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"grid"})
		srv404.Close()
		restore404()
		if !errors.Is(err, errSilent) {
			t.Fatalf("missing grid release err = %v, want errSilent", err)
		}
		if ver, ok := releases.GridInstalled(home); !ok || ver != "0.1.0" {
			t.Fatalf("existing grid corrupted on 404: (%q, %v)", ver, ok)
		}

		// Case 2: bad checksum for newer grid v0.2.0.
		badTar, _ := makeToolTarGz(t, map[string]string{"grid": "grid-tampered"})
		var srvBad *httptest.Server
		srvBad = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", srvBad.URL+"/shllai/grid/releases/tag/v0.2.0")
				w.WriteHeader(http.StatusFound)
			case "/shllai/grid/releases/download/v0.2.0/checksums.txt":
				fmt.Fprintf(w, "%064x  grid-0.2.0-linux-amd64.tar.gz\n", 9)
			case "/shllai/grid/releases/download/v0.2.0/grid-0.2.0-linux-amd64.tar.gz":
				_, _ = w.Write(badTar)
			default:
				http.NotFound(w, r)
			}
		}))
		restoreBad := releases.SetTransportForTest(srvBad.URL, srvBad.Client(), func(context.Context, time.Duration) error { return nil })

		stdout.Reset()
		stderr.Reset()
		err = runUpdate(context.Background(), withReexecEnv(env), &stdout, &stderr, false, []string{"grid"})
		srvBad.Close()
		restoreBad()
		restorePlat()
		if !errors.Is(err, errSilent) {
			t.Fatalf("bad checksum err = %v, want errSilent", err)
		}
		if !strings.Contains(stderr.String(), "checksum mismatch") {
			t.Errorf("expected checksum mismatch on stderr:\n%s", stderr.String())
		}
		if ver, ok := releases.GridInstalled(home); !ok || ver != "0.1.0" {
			t.Fatalf("existing grid corrupted on bad checksum: (%q, %v)", ver, ok)
		}
		if b, rerr := os.ReadFile(gridBin); rerr != nil || string(b) != "grid-0.1.0" {
			t.Fatalf("bin/grid content corrupted: %q err=%v", string(b), rerr)
		}
		if ver, ok := releases.GmuxInstalled(home); !ok || ver != "0.1.4" {
			t.Fatalf("existing gmux corrupted: (%q, %v)", ver, ok)
		}
	})
}
