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

func TestProbeGmuxStatus(t *testing.T) {
	seedGmux := func(t *testing.T, home, ver string) {
		t.Helper()
		seedDirectInstall(t, home, releases.GmuxBinaryName, ver, map[string]string{
			releases.GmuxBinaryName: "gmux-" + ver,
			releases.GmuxDaemonName: "gmuxd-" + ver,
		}, releases.GmuxSpec().Symlinks)
	}

	t.Run("absent when neither managed nor on PATH", func(t *testing.T) {
		home := t.TempDir()
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }

		st := probeGmuxStatus(context.Background(), home)
		if st != (gmuxStatus{}) {
			t.Fatalf("got %+v, want zero gmuxStatus", st)
		}
	})

	t.Run("system PATH gmux fallback", func(t *testing.T) {
		home := t.TempDir()
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			if name == releases.GmuxBinaryName {
				return "/usr/local/bin/gmux"
			}
			return ""
		}
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == "/usr/local/bin/gmux" && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("gmux version v0.1.3\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeGmuxStatus(context.Background(), home)
		if !st.Installed || st.Managed || !st.VersionOK || st.Version != "v0.1.3" || st.Source != releases.GmuxSourceSystem || st.BinPath != "/usr/local/bin/gmux" {
			t.Fatalf("system gmux status = %+v", st)
		}
	})

	t.Run("managed preferred over system PATH and records PATH shadow collision", func(t *testing.T) {
		home := t.TempDir()
		seedGmux(t, home, "0.1.4")
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			if name == releases.GmuxBinaryName {
				return "/usr/local/bin/gmux"
			}
			return ""
		}
		managedBin := filepath.Join(releases.BinDir(home), releases.GmuxBinaryName)
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("gmux version v0.1.4\n")}
			}
			if req.Name == "/usr/local/bin/gmux" && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("gmux version v0.1.3\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeGmuxStatus(context.Background(), home)
		if !st.Installed || !st.Managed || !st.DaemonPresent || !st.VersionOK || st.Version != "v0.1.4" || st.ManagedVersion != "0.1.4" || st.Source != releases.GmuxSourceManaged || st.BinPath != managedBin || st.ShadowedBy != "/usr/local/bin/gmux" {
			t.Fatalf("managed gmux status = %+v", st)
		}
	})

	t.Run("broken managed --version reports Installed but not VersionOK or Managed", func(t *testing.T) {
		home := t.TempDir()
		seedGmux(t, home, "0.1.4")
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }
		managedBin := filepath.Join(releases.BinDir(home), releases.GmuxBinaryName)
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{ExitCode: 1, Err: os.ErrInvalid}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeGmuxStatus(context.Background(), home)
		if !st.Installed || st.Managed || !st.DaemonPresent || st.VersionOK || st.Version != "" || st.ManagedVersion != "0.1.4" || st.Source != releases.GmuxSourceManaged {
			t.Fatalf("broken managed gmux status = %+v", st)
		}
	})

	t.Run("missing gmuxd companion reports DaemonPresent=false and Managed=false", func(t *testing.T) {
		home := t.TempDir()
		seedGmux(t, home, "0.1.4")
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }
		if err := os.Remove(filepath.Join(releases.BinDir(home), releases.GmuxDaemonName)); err != nil {
			t.Fatal(err)
		}
		managedBin := filepath.Join(releases.BinDir(home), releases.GmuxBinaryName)
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("gmux version v0.1.4\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeGmuxStatus(context.Background(), home)
		if !st.Installed || st.Managed || st.DaemonPresent || !st.VersionOK || st.Version != "v0.1.4" || st.ManagedVersion != "0.1.4" || st.Source != releases.GmuxSourceManaged {
			t.Fatalf("missing gmuxd status = %+v", st)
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

func TestProbeGridStatus(t *testing.T) {
	seedGrid := func(t *testing.T, home, ver string) {
		t.Helper()
		seedDirectInstall(t, home, releases.GridBinaryName, ver, map[string]string{
			releases.GridBinaryName: "grid-" + ver,
		}, releases.GridSpec().Symlinks)
	}

	t.Run("absent when neither managed nor on PATH", func(t *testing.T) {
		home := t.TempDir()
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }

		st := probeGridStatus(context.Background(), home)
		if st != (gridStatus{}) {
			t.Fatalf("got %+v, want zero gridStatus", st)
		}
	})

	t.Run("system PATH grid fallback", func(t *testing.T) {
		home := t.TempDir()
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			if name == releases.GridBinaryName {
				return "/usr/local/bin/grid"
			}
			return ""
		}
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == "/usr/local/bin/grid" && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v0.1.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeGridStatus(context.Background(), home)
		if !st.Installed || st.Managed || !st.VersionOK || st.Version != "v0.1.0" || st.Source != releases.GridSourceSystem || st.BinPath != "/usr/local/bin/grid" {
			t.Fatalf("system grid status = %+v", st)
		}
	})

	t.Run("managed preferred over system PATH, records shadow collision, isolated from hexokit", func(t *testing.T) {
		home := t.TempDir()
		seedGrid(t, home, "0.1.0")
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			if name == releases.GridBinaryName {
				return "/usr/local/bin/grid"
			}
			return ""
		}
		managedBin := filepath.Join(releases.BinDir(home), releases.GridBinaryName)
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == managedBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v0.1.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}}
		installFakeRunner(t, f)

		st := probeGridStatus(context.Background(), home)
		if !st.Installed || !st.Managed || !st.LinkValid || !st.VersionOK || st.Version != "v0.1.0" || st.ManagedVersion != "0.1.0" || st.Source != releases.GridSourceManaged || st.BinPath != managedBin || st.ShadowedBy != "/usr/local/bin/grid" {
			t.Fatalf("managed grid status = %+v", st)
		}
		for _, c := range f.recordedCalls() {
			if filepath.Base(c.Name) == hexokitToolName {
				t.Errorf("probeGridStatus must not invoke stable hexokit: %+v", c)
			}
		}
	})

	t.Run("foreign file colliding at bin/grid reports LinkValid=false and Managed=false", func(t *testing.T) {
		home := t.TempDir()
		seedGrid(t, home, "0.1.0")
		_ = os.Remove(filepath.Join(releases.BinDir(home), releases.GridBinaryName))
		if err := os.WriteFile(filepath.Join(releases.BinDir(home), releases.GridBinaryName), []byte("foreign"), 0o755); err != nil {
			t.Fatal(err)
		}

		st := probeGridStatus(context.Background(), home)
		if !st.Installed || st.Managed || st.LinkValid || st.ManagedVersion != "0.1.0" {
			t.Fatalf("colliding bin/grid status = %+v", st)
		}
	})
}

func TestRunPostUpdateHook_GridIsolated(t *testing.T) {
	home := t.TempDir()
	binDir := releases.BinDir(home)
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	gridBin := filepath.Join(binDir, releases.GridBinaryName)
	if err := os.WriteFile(gridBin, []byte("grid"), 0o755); err != nil {
		t.Fatal(err)
	}
	gridTool, _ := rosterTool(releases.GridBinaryName)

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
			t.Errorf("expected `grid update --post-swap`, calls: %+v", f.recordedCalls())
		}
		for _, c := range f.recordedCalls() {
			if filepath.Base(c.Name) == hexokitToolName {
				t.Errorf("grid post-swap must not invoke stable hexokit: %+v", c)
			}
		}
	})

	t.Run("fallback to grid daemon restart", func(t *testing.T) {
		f := &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == gridBin && slices.Equal(req.Args, []string{"update", "--help"}) {
				return proc.Result{Stdout: []byte("Usage: grid update\n")}
			}
			return proc.Result{}
		}}
		installFakeRunner(t, f)
		var stdout, stderr bytes.Buffer
		runPostUpdateHook(context.Background(), home, &stdout, &stderr, "shll update", gridTool)
		if !invocationsContain(f.recordedCalls(), gridBin, "daemon", "restart", "--if-running") {
			t.Errorf("expected `grid daemon restart --if-running`, calls: %+v", f.recordedCalls())
		}
	})
}

func TestProbeGridStatus_GriddAlignmentAndCodeBridge(t *testing.T) {
	t.Run("matched pair with code-bridge reports aligned, managed, and shadowed", func(t *testing.T) {
		home := t.TempDir()
		seedDirectInstall(t, home, releases.GridBinaryName, "0.2.0", map[string]string{
			releases.GridBinaryName:                   "grid-0.2.0",
			releases.GriddBinaryName:                  "gridd-0.2.0",
			releases.GridCodeBridgeVSIX:               "vsix",
			releases.GridCodeBridgeVersion:            "0.2.0\n",
		}, releases.GridServerSpec().Symlinks)

		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(name string) string {
			if name == releases.GriddBinaryName {
				return "/usr/local/bin/gridd"
			}
			return ""
		}

		gridBin := filepath.Join(releases.BinDir(home), releases.GridBinaryName)
		griddBin := filepath.Join(releases.BinDir(home), releases.GriddBinaryName)
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == gridBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v0.2.0\n")}
			}
			if req.Name == griddBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("gridd version v0.2.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeGridStatus(context.Background(), home)
		if !st.GriddPresent || !st.GriddManaged || !st.GriddLinkValid || !st.GriddAligned || !st.GriddVersionOK || st.GriddVersion != "v0.2.0" || !st.CodeBridgePresent || st.GriddShadowedBy != "/usr/local/bin/gridd" {
			t.Fatalf("matched pair gridStatus = %+v", st)
		}
	})

	t.Run("misaligned bin/gridd symlink reports GriddPresent=true GriddAligned=false", func(t *testing.T) {
		home := t.TempDir()
		seedDirectInstall(t, home, releases.GridBinaryName, "0.2.0", map[string]string{
			releases.GridBinaryName: "grid-0.2.0",
		}, releases.GridClientSpec().Symlinks)
		if err := os.Symlink("../libexec/grid/0.1.0/gridd", filepath.Join(releases.BinDir(home), releases.GriddBinaryName)); err != nil {
			t.Fatal(err)
		}
		prevPath := proc.Path
		t.Cleanup(func() { proc.Path = prevPath })
		proc.Path = func(string) string { return "" }

		gridBin := filepath.Join(releases.BinDir(home), releases.GridBinaryName)
		installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
			if req.Name == gridBin && slices.Equal(req.Args, []string{"--version"}) {
				return proc.Result{Stdout: []byte("grid version v0.2.0\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}})

		st := probeGridStatus(context.Background(), home)
		if !st.GriddPresent || st.GriddAligned || st.GriddLinkValid || st.GriddManaged {
			t.Fatalf("misaligned gridd status = %+v", st)
		}
	})
}

func TestProbeGridDesktopStatus(t *testing.T) {
	t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))
	home := t.TempDir()

	// Headless absent -> RefusalNote set.
	st := probeGridDesktopStatus(func(string) string { return "" }, home)
	if st.Installed || st.RefusalNote == "" {
		t.Fatalf("headless absent = %+v", st)
	}

	// Graphical installed -> Installed=true, Managed=true, Version=v0.2.0.
	seedDirectInstall(t, home, releases.GridDesktopName, "0.2.0", map[string]string{
		releases.GridDesktopAppImageBin: "appimage",
	}, []releases.SymlinkSpec{{LinkName: releases.GridDesktopName, TargetBin: releases.GridDesktopAppImageBin}})
	st = probeGridDesktopStatus(func(k string) string {
		if k == "DISPLAY" {
			return ":0"
		}
		return ""
	}, home)
	if !st.Installed || !st.Managed || st.Version != "v0.2.0" || st.Source != releases.GridSourceManaged {
		t.Fatalf("installed gridDesktopStatus = %+v", st)
	}
}

func TestProbeInstalledVersionAny_GridDesktopAndGriddNoGuiLaunch(t *testing.T) {
	t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))
	home := t.TempDir()

	seedDirectInstall(t, home, releases.GridDesktopName, "0.2.0", map[string]string{
		releases.GridDesktopAppImageBin: "appimage",
	}, []releases.SymlinkSpec{{LinkName: releases.GridDesktopName, TargetBin: releases.GridDesktopAppImageBin}})
	seedDirectInstall(t, home, releases.GridBinaryName, "0.2.0", map[string]string{
		releases.GridBinaryName:  "grid-0.2.0",
		releases.GriddBinaryName: "gridd-0.2.0",
	}, releases.GridServerSpec().Symlinks)

	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == gridDesktopToolName {
			t.Errorf("probeInstalledVersionAny must never execute GUI binary %q", req.Name)
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	deskTool, ok := lookupManagedTool(gridDesktopToolName)
	if !ok {
		t.Fatal("grid-desktop missing from lookupManagedTool")
	}
	if installed, ver := probeInstalledVersionAny(context.Background(), home, deskTool, func() bool { return false }); !installed || ver != "0.2.0" {
		t.Fatalf("grid-desktop probeInstalledVersionAny = (%v, %q), want (true, 0.2.0)", installed, ver)
	}
	if len(f.recordedCalls()) != 0 {
		t.Errorf("grid-desktop probe spawned subprocesses: %+v", f.recordedCalls())
	}

	griddT, ok := lookupManagedTool(griddToolName)
	if !ok {
		t.Fatal("gridd missing from lookupManagedTool")
	}
	if installed, ver := probeInstalledVersionAny(context.Background(), home, griddT, func() bool { return false }); !installed || ver != "0.2.0" {
		t.Fatalf("gridd probeInstalledVersionAny = (%v, %q), want (true, 0.2.0)", installed, ver)
	}

	// Empty home reports absent for grid-desktop with zero subprocesses.
	emptyHome := t.TempDir()
	if installed, ver := probeInstalledVersionAny(context.Background(), emptyHome, deskTool, func() bool { return false }); installed || ver != "" {
		t.Fatalf("absent grid-desktop = (%v, %q), want (false, '')", installed, ver)
	}
	if len(f.recordedCalls()) != 0 {
		t.Errorf("absent grid-desktop probe spawned subprocesses: %+v", f.recordedCalls())
	}
}
