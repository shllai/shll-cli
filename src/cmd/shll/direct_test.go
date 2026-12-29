package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

func TestProbeTmuxStatus_SystemAndManaged(t *testing.T) {
	home := t.TempDir()

	prevPath := proc.Path
	t.Cleanup(func() { proc.Path = prevPath })

	// Case 1: system tmux 3.8a on PATH.
	proc.Path = func(name string) string {
		if name == "tmux" {
			return "/usr/bin/tmux"
		}
		return ""
	}
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})
	st := probeTmuxStatus(context.Background(), home)
	if !st.Installed || !st.MeetsFloor || st.Managed || st.Version != "3.8a" || st.Source != releases.TmuxSourceSystem || len(st.HexokitFeatures) != 0 {
		t.Fatalf("system tmux >= 3.8 status = %+v", st)
	}

	// Case 2: system tmux 3.3a (< 3.8) and no managed tmux.
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.3a\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})
	st = probeTmuxStatus(context.Background(), home)
	if !st.Installed || st.MeetsFloor || st.Managed || st.Version != "3.3a" || st.Source != releases.TmuxSourceSystem {
		t.Fatalf("system tmux < 3.8 status = %+v", st)
	}

	// Case 3: managed tmux 3.8a-hk1 installed alongside stock system tmux 3.8a -> managed preferred.
	stage, err := releases.StagingDir(home, "tmux")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "tmux"), []byte("tmux"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := releases.AtomicSwap(home, "tmux", "3.8a-hk1", stage, releases.TmuxSpec().Symlinks); err != nil {
		t.Fatal(err)
	}
	managedBin := filepath.Join(releases.BinDir(home), "tmux")
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "/usr/bin/tmux" && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a\n")}
		}
		if req.Name == managedBin && len(req.Args) == 1 && req.Args[0] == "-V" {
			return proc.Result{Stdout: []byte("tmux 3.8a-hk1\n")}
		}
		if req.Name == managedBin && len(req.Args) >= 2 && req.Args[0] == "-S" {
			return proc.Result{Stdout: []byte("option-notify,no-target,no-pty\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})
	st = probeTmuxStatus(context.Background(), home)
	wantFeatures := []string{"option-notify", "no-target", "no-pty"}
	if !st.Installed || !st.MeetsFloor || !st.Managed || st.Version != "3.8a-hk1" || st.ManagedVersion != "3.8a-hk1" || st.Source != releases.TmuxSourceManaged || !slices.Equal(st.HexokitFeatures, wantFeatures) {
		t.Fatalf("managed tmux status = %+v", st)
	}
}

func TestProbeHexomuxStatus(t *testing.T) {
	seedHexomux := func(t *testing.T, home, ver string) {
		t.Helper()
		seedDirectInstall(t, home, releases.HexomuxBinaryName, ver, map[string]string{
			releases.HexomuxBinaryName: "hexomux-" + ver,
			releases.HexomuxDaemonName: "hexomuxd-" + ver,
		}, releases.HexomuxSpec().Symlinks)
	}

	t.Run("absent when neither managed nor on PATH", func(t *testing.T) {
		home := t.TempDir()
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }

		st := probeHexomuxStatus(context.Background(), home)
		if st != (hexomuxStatus{}) {
			t.Fatalf("got %+v, want zero hexomuxStatus", st)
		}
	})

	t.Run("system PATH hexomux fallback", func(t *testing.T) {
		home := t.TempDir()
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			if name == releases.HexomuxBinaryName {
				return "/usr/local/bin/hexomux"
			}
			return ""
		}
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == "/usr/local/bin/hexomux" && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("hexomux version v0.1.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeHexomuxStatus(context.Background(), home)
		if !st.Installed || st.Managed || !st.VersionOK || st.Version != "v0.1.0" || st.Source != releases.HexomuxSourceSystem || st.BinPath != "/usr/local/bin/hexomux" {
			t.Fatalf("system hexomux status = %+v", st)
		}
	})

	t.Run("managed preferred over system PATH", func(t *testing.T) {
		home := t.TempDir()
		seedHexomux(t, home, "0.1.3")
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			if name == releases.HexomuxBinaryName {
				return "/usr/local/bin/hexomux"
			}
			return ""
		}
		managedBin := filepath.Join(releases.BinDir(home), releases.HexomuxBinaryName)
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("hexomux version v0.1.3\n")}
			}
			if req.Name == "/usr/local/bin/hexomux" && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("hexomux version v0.1.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeHexomuxStatus(context.Background(), home)
		if !st.Installed || !st.Managed || !st.DaemonPresent || !st.VersionOK || st.Version != "v0.1.3" || st.ManagedVersion != "0.1.3" || st.Source != releases.HexomuxSourceManaged || st.BinPath != managedBin {
			t.Fatalf("managed hexomux status = %+v", st)
		}
	})

	t.Run("broken managed --version reports Installed but not VersionOK or Managed", func(t *testing.T) {
		home := t.TempDir()
		seedHexomux(t, home, "0.1.3")
		managedBin := filepath.Join(releases.BinDir(home), releases.HexomuxBinaryName)
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{ExitCode: 1, Err: os.ErrInvalid}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeHexomuxStatus(context.Background(), home)
		if !st.Installed || st.Managed || !st.DaemonPresent || st.VersionOK || st.Version != "" || st.ManagedVersion != "0.1.3" || st.Source != releases.HexomuxSourceManaged {
			t.Fatalf("broken managed hexomux status = %+v", st)
		}
	})

	t.Run("missing hexomuxd companion reports DaemonPresent=false and Managed=false", func(t *testing.T) {
		home := t.TempDir()
		seedHexomux(t, home, "0.1.3")
		if err := os.Remove(filepath.Join(releases.BinDir(home), releases.HexomuxDaemonName)); err != nil {
			t.Fatal(err)
		}
		managedBin := filepath.Join(releases.BinDir(home), releases.HexomuxBinaryName)
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("hexomux version v0.1.3\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeHexomuxStatus(context.Background(), home)
		if !st.Installed || st.Managed || st.DaemonPresent || !st.VersionOK || st.Version != "v0.1.3" || st.ManagedVersion != "0.1.3" || st.Source != releases.HexomuxSourceManaged {
			t.Fatalf("missing hexomuxd status = %+v", st)
		}
	})
}

func TestProbeTmuxFeatures(t *testing.T) {
	t.Run("parses features and cleans temp socket dir", func(t *testing.T) {
		var capturedSockDir string
		var capturedReq proc.Request
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			capturedReq = req
			if len(req.Args) >= 2 && req.Args[0] == "-S" {
				capturedSockDir = filepath.Dir(req.Args[1])
				if _, err := os.Stat(capturedSockDir); err != nil {
					t.Errorf("temp socket dir %q must exist during probe: %v", capturedSockDir, err)
				}
			}
			return proc.Result{Stdout: []byte("option-notify,no-target,no-pty\n")}
		}}
		installFakeRunner(t, f)

		got := probeTmuxFeatures(context.Background(), "/shll/bin/tmux")
		want := []string{"option-notify", "no-target", "no-pty"}
		if !slices.Equal(got, want) {
			t.Fatalf("probeTmuxFeatures = %v, want %v", got, want)
		}
		if capturedSockDir == "" {
			t.Fatal("expected -S <tmpDir>/probe.sock argument")
		}
		if _, err := os.Stat(capturedSockDir); !os.IsNotExist(err) {
			t.Errorf("temp socket dir %q was not cleaned up", capturedSockDir)
		}
		if !slices.Contains(capturedReq.Env, "TMUX=") || !slices.Contains(capturedReq.Env, "TMUX_PANE=") {
			t.Errorf("expected TMUX= and TMUX_PANE= in env, got %v", capturedReq.Env)
		}
		wantTail := []string{"-f", "/dev/null", "start-server", ";", "display-message", "-p", "#{hexokit_features}", ";", "kill-server"}
		if len(capturedReq.Args) < 2 || !slices.Equal(capturedReq.Args[2:], wantTail) {
			t.Errorf("args = %v, want suffix %v", capturedReq.Args, wantTail)
		}
	})

	t.Run("stock tmux empty output returns nil", func(t *testing.T) {
		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{Stdout: []byte("\n")}
		}})
		if got := probeTmuxFeatures(context.Background(), "/usr/bin/tmux"); got != nil {
			t.Fatalf("got %v, want nil", got)
		}
	})

	t.Run("non-zero exit or error returns nil", func(t *testing.T) {
		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{ExitCode: 1}
		}})
		if got := probeTmuxFeatures(context.Background(), "/usr/bin/tmux"); got != nil {
			t.Fatalf("got %v, want nil on non-zero exit", got)
		}

		installFakeRunner(t, &fakeRunner{respond: func(proc.Request) proc.Result {
			return proc.Result{Err: proc.ErrNotFound}
		}})
		if got := probeTmuxFeatures(context.Background(), "/usr/bin/tmux"); got != nil {
			t.Fatalf("got %v, want nil on error", got)
		}
	})
}

func TestRunPostUpdateHook_PostSwapAndFallback(t *testing.T) {
	home := t.TempDir()
	binDir := releases.BinDir(home)
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hkBin := filepath.Join(binDir, "hexokit")
	if err := os.WriteFile(hkBin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	hkTool, _ := rosterTool("hexokit")

	t.Run("advertises --post-swap", func(t *testing.T) {
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == hkBin && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--help" {
				return proc.Result{Stdout: []byte("Flags:\n  --post-swap  run post-swap actions\n")}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)
		var stdout, stderr bytes.Buffer
		runPostUpdateHook(context.Background(), home, &stdout, &stderr, "shll update", hkTool)
		if !invocationsContain(f.recordedCalls(), hkBin, "update", "--post-swap") {
			t.Errorf("expected `hexokit update --post-swap`, calls: %+v", f.recordedCalls())
		}
		assertCallHasPathPrefix(t, f.recordedCalls(), hkBin, []string{"update", "--post-swap"}, releases.BinDir(home))
		if stderr.Len() != 0 {
			t.Errorf("unexpected stderr: %q", stderr.String())
		}
	})

	t.Run("fallback to daemon restart", func(t *testing.T) {
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == hkBin && len(req.Args) == 2 && req.Args[0] == "update" && req.Args[1] == "--help" {
				return proc.Result{Stdout: []byte("Usage: hexokit update\n")}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)
		var stdout, stderr bytes.Buffer
		runPostUpdateHook(context.Background(), home, &stdout, &stderr, "shll update", hkTool)
		if !invocationsContain(f.recordedCalls(), hkBin, "daemon", "restart", "--if-running") {
			t.Errorf("expected `hexokit daemon restart --if-running`, calls: %+v", f.recordedCalls())
		}
		assertCallHasPathPrefix(t, f.recordedCalls(), hkBin, []string{"daemon", "restart", "--if-running"}, releases.BinDir(home))
	})
}

func assertCallHasPathPrefix(t *testing.T, calls []proc.Request, name string, wantArgs []string, wantDir string) {
	t.Helper()
	for _, c := range calls {
		if c.Name == name && slices.Equal(c.Args, wantArgs) {
			for _, kv := range c.Env {
				if strings.HasPrefix(kv, "PATH="+wantDir) {
					return
				}
			}
			t.Fatalf("%s %v env %v missing PATH=%s prefix", name, wantArgs, c.Env, wantDir)
		}
	}
	t.Fatalf("missing call %s %v", name, wantArgs)
}

func TestCleanupLegacyBrewFormulas(t *testing.T) {
	home := t.TempDir()
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name != brewBinary {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if len(req.Args) == 1 && req.Args[0] == "tap" {
			return proc.Result{Stdout: []byte(tapName + "\n")}
		}
		if len(req.Args) == 4 && req.Args[0] == "list" && req.Args[3] == formulaPrefix+"wt" {
			return proc.Result{Stdout: []byte("wt 0.4.0\n")}
		}
		if len(req.Args) == 4 && req.Args[0] == "list" && req.Args[3] == formulaPrefix+"hop" {
			return proc.Result{ExitCode: 1, Err: os.ErrNotExist}
		}
		if len(req.Args) == 3 && req.Args[0] == "uninstall" && req.Args[1] == "--ignore-dependencies" {
			if req.Args[2] == formulaPrefix+"gig" {
				return proc.Result{ExitCode: 1}
			}
			return proc.Result{}
		}
		if len(req.Args) == 4 && req.Args[0] == "list" && req.Args[3] == formulaPrefix+"gig" {
			return proc.Result{Stdout: []byte("gig 0.1.0\n")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	cleanupLegacyBrewFormulas(context.Background(), home, &stdout, &stderr, "shll update", []string{
		formulaPrefix + "wt",
		formulaPrefix + "hop",
		formulaPrefix + "gig",
	})
	if !invocationsContain(f.recordedCalls(), brewBinary, "uninstall", "--ignore-dependencies", formulaPrefix+"wt") {
		t.Errorf("expected brew uninstall --ignore-dependencies sahil87/tap/wt")
	}
	if invocationsContain(f.recordedCalls(), brewBinary, "uninstall", "--ignore-dependencies", formulaPrefix+"hop") {
		t.Errorf("hop was not brew-installed and should not be uninstalled")
	}
	if !strings.Contains(stdout.String(), "uninstalled legacy Homebrew formula sahil87/tap/wt") {
		t.Errorf("stdout missing migration note: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "warning: could not uninstall legacy Homebrew formula sahil87/tap/gig") {
		t.Errorf("stderr missing non-fatal warning for gig: %q", stderr.String())
	}
	for _, c := range f.recordedCalls() {
		if c.Name == brewBinary {
			assertBrewQuietEnv(t, c)
		}
	}
}

func TestCleanupLegacyBrewFormulas_NoTapFastPath(t *testing.T) {
	home := t.TempDir()
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && slices.Equal(req.Args, []string{"tap"}) {
			return proc.Result{Stdout: []byte("homebrew/cask\n")}
		}
		t.Errorf("unexpected call when sahil87/tap is absent: %s %v", req.Name, req.Args)
		return proc.Result{ExitCode: 1}
	}}
	installFakeRunner(t, f)

	var stdout, stderr bytes.Buffer
	got := cleanupLegacyBrewFormulas(context.Background(), home, &stdout, &stderr, "shll update", []string{
		formulaPrefix + "wt",
		formulaPrefix + "hop",
	})
	if len(got) != 0 {
		t.Fatalf("uninstalled = %v, want empty", got)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("expected silent fast-path, got stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	calls := f.recordedCalls()
	if len(calls) != 1 || calls[0].Name != brewBinary || !slices.Equal(calls[0].Args, []string{"tap"}) || calls[0].Transport != proc.TransportCaptureAll {
		t.Fatalf("calls = %+v, want single quiet brew tap probe", calls)
	}
	assertBrewQuietEnv(t, calls[0])
}

func TestProbeHexokitGridStatus(t *testing.T) {
	seedGrid := func(t *testing.T, home, ver string) {
		t.Helper()
		seedDirectInstall(t, home, releases.HexokitGridBinaryName, ver, map[string]string{
			releases.HexokitGridBinaryName: "grid-" + ver,
		}, releases.HexokitGridSpec().Symlinks)
	}

	t.Run("absent when neither managed nor on PATH", func(t *testing.T) {
		home := t.TempDir()
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }

		st := probeHexokitGridStatus(context.Background(), home)
		if st != (hexokitGridStatus{}) {
			t.Fatalf("got %+v, want zero hexokitGridStatus", st)
		}
	})

	t.Run("system PATH xk-grid fallback", func(t *testing.T) {
		home := t.TempDir()
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			if name == releases.HexokitGridAliasName {
				return "/usr/local/bin/xk-grid"
			}
			return ""
		}
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == "/usr/local/bin/xk-grid" && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("hexokit-grid version v4.1.0-grid.2\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeHexokitGridStatus(context.Background(), home)
		if !st.Installed || st.Managed || !st.VersionOK || st.Version != "v4.1.0-grid.2" || st.Source != releases.HexokitGridSourceSystem || st.BinPath != "/usr/local/bin/xk-grid" {
			t.Fatalf("system hexokit-grid status = %+v", st)
		}
	})

	t.Run("managed preferred over system PATH and isolated from stable hexokit", func(t *testing.T) {
		home := t.TempDir()
		seedGrid(t, home, "4.1.0-grid.3")
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			if name == releases.HexokitGridBinaryName {
				return "/usr/local/bin/hexokit-grid"
			}
			return ""
		}
		managedBin := filepath.Join(releases.BinDir(home), releases.HexokitGridBinaryName)
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("hexokit-grid version v4.1.0-grid.3\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}}
		installFakeRunner(t, f)

		st := probeHexokitGridStatus(context.Background(), home)
		if !st.Installed || !st.Managed || !st.AliasPresent || !st.VersionOK || st.Version != "v4.1.0-grid.3" || st.ManagedVersion != "4.1.0-grid.3" || st.Source != releases.HexokitGridSourceManaged || st.BinPath != managedBin {
			t.Fatalf("managed hexokit-grid status = %+v", st)
		}
		for _, c := range f.recordedCalls() {
			if filepath.Base(c.Name) == hexokitToolName {
				t.Errorf("probeHexokitGridStatus must not invoke stable hexokit: %+v", c)
			}
		}
	})

	t.Run("missing bin/xk-grid alias symlink reports AliasPresent=false and Managed=false", func(t *testing.T) {
		home := t.TempDir()
		seedGrid(t, home, "4.1.0-grid.3")
		if err := os.Remove(filepath.Join(releases.BinDir(home), releases.HexokitGridAliasName)); err != nil {
			t.Fatal(err)
		}
		managedBin := filepath.Join(releases.BinDir(home), releases.HexokitGridBinaryName)
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("hexokit-grid version v4.1.0-grid.3\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeHexokitGridStatus(context.Background(), home)
		if !st.Installed || st.Managed || st.AliasPresent || !st.VersionOK || st.Version != "v4.1.0-grid.3" || st.ManagedVersion != "4.1.0-grid.3" || st.Source != releases.HexokitGridSourceManaged {
			t.Fatalf("missing xk-grid status = %+v", st)
		}
	})
}

func TestRunPostUpdateHook_HexokitGridIsolated(t *testing.T) {
	home := t.TempDir()
	binDir := releases.BinDir(home)
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gridBin := filepath.Join(binDir, releases.HexokitGridBinaryName)
	if err := os.WriteFile(gridBin, []byte("grid"), 0o755); err != nil {
		t.Fatal(err)
	}
	gridTool, _ := canaryTool(releases.HexokitGridBinaryName)

	t.Run("advertises --post-swap", func(t *testing.T) {
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--help"}) {
				return proc.Result{Stdout: []byte("Flags:\n  --post-swap  run post-swap actions\n")}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)
		var stdout, stderr bytes.Buffer
		runPostUpdateHook(context.Background(), home, &stdout, &stderr, "shll update", gridTool)
		if !invocationsContain(f.recordedCalls(), gridBin, "update", "--post-swap") {
			t.Errorf("expected `hexokit-grid update --post-swap`, calls: %+v", f.recordedCalls())
		}
		for _, c := range f.recordedCalls() {
			if filepath.Base(c.Name) == hexokitToolName {
				t.Errorf("canary post-swap must not invoke stable hexokit: %+v", c)
			}
		}
	})

	t.Run("fallback to hexokit-grid daemon restart", func(t *testing.T) {
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--help"}) {
				return proc.Result{Stdout: []byte("Usage: hexokit-grid update\n")}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)
		var stdout, stderr bytes.Buffer
		runPostUpdateHook(context.Background(), home, &stdout, &stderr, "shll update", gridTool)
		if !invocationsContain(f.recordedCalls(), gridBin, "daemon", "restart", "--if-running") {
			t.Errorf("expected `hexokit-grid daemon restart --if-running`, calls: %+v", f.recordedCalls())
		}
	})
}
