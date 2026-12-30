package releases

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestManagedHome_Precedence(t *testing.T) {
	t.Setenv(EnvShllHome, "/tmp/custom-shll")
	t.Setenv(envXDGData, "/tmp/xdg-data")
	t.Setenv(envHome, "/tmp/home")

	got, err := ManagedHome()
	if err != nil {
		t.Fatalf("ManagedHome() err = %v", err)
	}
	if got != "/tmp/custom-shll" {
		t.Errorf("ManagedHome() = %q, want /tmp/custom-shll", got)
	}

	t.Setenv(EnvShllHome, "")
	got, err = ManagedHome()
	if err != nil {
		t.Fatalf("ManagedHome() err = %v", err)
	}
	if got != filepath.Join("/tmp/xdg-data", "shll") {
		t.Errorf("ManagedHome() = %q, want /tmp/xdg-data/shll", got)
	}

	t.Setenv(envXDGData, "")
	got, err = ManagedHome()
	if err != nil {
		t.Fatalf("ManagedHome() err = %v", err)
	}
	if got != filepath.Join("/tmp/home", ".local", "share", "shll") {
		t.Errorf("ManagedHome() = %q, want /tmp/home/.local/share/shll", got)
	}

	customEnv := func(vals map[string]string) func(string) string {
		return func(k string) string { return vals[k] }
	}
	got, err = ManagedHomeWithEnv(customEnv(map[string]string{
		EnvShllHome: "/tmp/env-shll",
		envXDGData:  "/tmp/xdg",
		envHome:     "/tmp/home",
	}))
	if err != nil || got != "/tmp/env-shll" {
		t.Errorf("ManagedHomeWithEnv(SHLL_HOME) = (%q, %v)", got, err)
	}
	got, err = ManagedHomeWithEnv(customEnv(map[string]string{
		envXDGData: "/tmp/env-xdg",
		envHome:    "/tmp/home",
	}))
	if err != nil || got != filepath.Join("/tmp/env-xdg", "shll") {
		t.Errorf("ManagedHomeWithEnv(XDG) = (%q, %v)", got, err)
	}
}

func TestAtomicSwap_And_InstalledVersion(t *testing.T) {
	home := t.TempDir()

	// Install v0.7.0 of tu with multi-file bundle (tu + vendor/ + tu.default.conf).
	stage1, err := StagingDir(home, "tu")
	if err != nil {
		t.Fatalf("StagingDir err = %v", err)
	}
	if err := os.WriteFile(filepath.Join(stage1, "tu"), []byte("v0.7.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stage1, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage1, "vendor", "dep.txt"), []byte("dep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage1, "tu.default.conf"), []byte("cfg"), 0o644); err != nil {
		t.Fatal(err)
	}

	symlinks := []SymlinkSpec{{LinkName: "tu", TargetBin: "tu"}}
	if err := AtomicSwap(home, "tu", "v0.7.0", stage1, symlinks); err != nil {
		t.Fatalf("AtomicSwap v0.7.0 err = %v", err)
	}

	ver, ok := InstalledVersion(home, "tu", "tu")
	if !ok || ver != "0.7.0" {
		t.Fatalf("InstalledVersion = (%q, %v), want (0.7.0, true)", ver, ok)
	}
	curTarget, err := os.Readlink(ToolCurrentLink(home, "tu"))
	if err != nil || curTarget != "0.7.0" {
		t.Fatalf("current symlink = (%q, %v), want 0.7.0", curTarget, err)
	}
	binTarget, err := os.Readlink(filepath.Join(BinDir(home), "tu"))
	if err != nil || binTarget != "../libexec/tu/current/tu" {
		t.Fatalf("bin/tu symlink = (%q, %v), want ../libexec/tu/current/tu", binTarget, err)
	}

	// Upgrade to v0.8.0 and verify old version dir (0.7.0) is pruned.
	stage2, err := StagingDir(home, "tu")
	if err != nil {
		t.Fatalf("StagingDir 2 err = %v", err)
	}
	if err := os.WriteFile(filepath.Join(stage2, "tu"), []byte("v0.8.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AtomicSwap(home, "tu", "0.8.0", stage2, symlinks); err != nil {
		t.Fatalf("AtomicSwap 0.8.0 err = %v", err)
	}

	ver, ok = InstalledVersion(home, "tu", "tu")
	if !ok || ver != "0.8.0" {
		t.Fatalf("InstalledVersion after upgrade = (%q, %v), want (0.8.0, true)", ver, ok)
	}
	if _, err := os.Stat(ToolVersionDir(home, "tu", "0.7.0")); !os.IsNotExist(err) {
		t.Errorf("old version dir 0.7.0 was not pruned; stat err = %v", err)
	}

	// Same-version reinstall succeeds cleanly.
	stage3, err := StagingDir(home, "tu")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage3, "tu"), []byte("v0.8.0-re"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AtomicSwap(home, "tu", "0.8.0", stage3, symlinks); err != nil {
		t.Fatalf("AtomicSwap same-version err = %v", err)
	}
	gotBin, err := os.ReadFile(filepath.Join(BinDir(home), "tu"))
	if err != nil || string(gotBin) != "v0.8.0-re" {
		t.Errorf("reinstalled bin/tu content = (%q, %v), want v0.8.0-re", string(gotBin), err)
	}
}

func TestRemoveManagedTool_PreservesUnrelatedBin(t *testing.T) {
	home := t.TempDir()
	stage, err := StagingDir(home, "hexokit")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "hexokit"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinks := []SymlinkSpec{
		{LinkName: "hexokit", TargetBin: "hexokit"},
		{LinkName: "xk", TargetBin: "hexokit"},
	}
	if err := AtomicSwap(home, "hexokit", "1.0.0", stage, symlinks); err != nil {
		t.Fatal(err)
	}

	// Place an unrelated symlink in bin/ that does NOT point to libexec/hexokit/.
	unrelated := filepath.Join(BinDir(home), "custom")
	if err := os.Symlink("/usr/bin/true", unrelated); err != nil {
		t.Fatal(err)
	}

	if err := RemoveManagedTool(home, "hexokit", []string{"hexokit", "xk", "custom"}); err != nil {
		t.Fatalf("RemoveManagedTool err = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(BinDir(home), "hexokit")); !os.IsNotExist(err) {
		t.Errorf("bin/hexokit should be removed, err = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(BinDir(home), "xk")); !os.IsNotExist(err) {
		t.Errorf("bin/xk should be removed, err = %v", err)
	}
	if _, err := os.Lstat(unrelated); err != nil {
		t.Errorf("unrelated bin/custom should be preserved, err = %v", err)
	}
	if _, err := os.Stat(ToolLibexecDir(home, "hexokit")); !os.IsNotExist(err) {
		t.Errorf("libexec/hexokit should be removed, err = %v", err)
	}
}

func TestRemoveManagedSymlink_SelectiveAndSafe(t *testing.T) {
	home := t.TempDir()
	binDir := BinDir(home)
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Managed dangling symlink to libexec/grid/current/gridd -> removed.
	managedLink := filepath.Join(binDir, "gridd")
	if err := os.Symlink("../libexec/grid/current/gridd", managedLink); err != nil {
		t.Fatal(err)
	}
	if err := RemoveManagedSymlink(home, "grid", "gridd"); err != nil {
		t.Fatalf("RemoveManagedSymlink err = %v", err)
	}
	if _, err := os.Lstat(managedLink); !os.IsNotExist(err) {
		t.Errorf("managed bin/gridd should be removed, err = %v", err)
	}

	// Missing symlink -> no error.
	if err := RemoveManagedSymlink(home, "grid", "gridd"); err != nil {
		t.Fatalf("RemoveManagedSymlink missing err = %v", err)
	}

	// Foreign regular file -> preserved.
	foreignFile := filepath.Join(binDir, "grid")
	if err := os.WriteFile(foreignFile, []byte("foreign"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RemoveManagedSymlink(home, "grid", "grid"); err != nil {
		t.Fatalf("RemoveManagedSymlink foreign file err = %v", err)
	}
	if b, err := os.ReadFile(foreignFile); err != nil || string(b) != "foreign" {
		t.Errorf("foreign regular file altered: (%q, %v)", string(b), err)
	}

	// Foreign symlink pointing elsewhere -> preserved.
	foreignLink := filepath.Join(binDir, "other")
	if err := os.Symlink("/usr/local/bin/other", foreignLink); err != nil {
		t.Fatal(err)
	}
	if err := RemoveManagedSymlink(home, "grid", "other"); err != nil {
		t.Fatalf("RemoveManagedSymlink foreign link err = %v", err)
	}
	if _, err := os.Lstat(foreignLink); err != nil {
		t.Errorf("foreign symlink should be preserved, err = %v", err)
	}
}

func TestAtomicSwap_InterruptedRollbackAndStaleCleanup(t *testing.T) {
	home := t.TempDir()
	symlinks := []SymlinkSpec{
		{LinkName: "grid", TargetBin: "grid"},
		{LinkName: "gridd", TargetBin: "gridd"},
	}

	seed := func(ver, tag string) {
		stage, err := StagingDir(home, "grid")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, "grid"), []byte("grid-"+tag), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, "gridd"), []byte("gridd-"+tag), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := AtomicSwap(home, "grid", ver, stage, symlinks); err != nil {
			t.Fatal(err)
		}
	}

	seed("0.1.0", "v0.1.0")

	t.Run("same-version reinstall restores backupDir when current flip fails", func(t *testing.T) {
		stage, err := StagingDir(home, "grid")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, "grid"), []byte("grid-new"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, "gridd"), []byte("gridd-new"), 0o755); err != nil {
			t.Fatal(err)
		}
		prevFn := atomicSymlinkFn
		atomicSymlinkFn = func(target, linkPath string) error {
			if filepath.Base(linkPath) == linkCurrent {
				return errors.New("injected current flip failure")
			}
			return prevFn(target, linkPath)
		}
		err = AtomicSwap(home, "grid", "0.1.0", stage, symlinks)
		atomicSymlinkFn = prevFn
		if err == nil {
			t.Fatal("expected AtomicSwap to fail")
		}
		_ = os.RemoveAll(stage)

		if b, rerr := os.ReadFile(filepath.Join(BinDir(home), "grid")); rerr != nil || string(b) != "grid-v0.1.0" {
			t.Fatalf("bin/grid corrupted after rollback: (%q, %v)", string(b), rerr)
		}
		if b, rerr := os.ReadFile(filepath.Join(BinDir(home), "gridd")); rerr != nil || string(b) != "gridd-v0.1.0" {
			t.Fatalf("bin/gridd corrupted after rollback: (%q, %v)", string(b), rerr)
		}
	})

	t.Run("upgrade rolls back current and preserves 0.1.0 when second bin symlink fails", func(t *testing.T) {
		stage, err := StagingDir(home, "grid")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, "grid"), []byte("grid-v0.2.0"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, "gridd"), []byte("gridd-v0.2.0"), 0o755); err != nil {
			t.Fatal(err)
		}
		prevFn := atomicSymlinkFn
		atomicSymlinkFn = func(target, linkPath string) error {
			if filepath.Base(linkPath) == "gridd" {
				return errors.New("injected bin/gridd failure")
			}
			return prevFn(target, linkPath)
		}
		err = AtomicSwap(home, "grid", "0.2.0", stage, symlinks)
		atomicSymlinkFn = prevFn
		if err == nil {
			t.Fatal("expected AtomicSwap to fail on bin/gridd")
		}
		_ = os.RemoveAll(stage)

		if cur, rerr := os.Readlink(ToolCurrentLink(home, "grid")); rerr != nil || cur != "0.1.0" {
			t.Fatalf("current = (%q, %v), want 0.1.0", cur, rerr)
		}
		if b, rerr := os.ReadFile(filepath.Join(BinDir(home), "grid")); rerr != nil || string(b) != "grid-v0.1.0" {
			t.Fatalf("bin/grid = (%q, %v), want grid-v0.1.0", string(b), rerr)
		}
		if b, rerr := os.ReadFile(filepath.Join(BinDir(home), "gridd")); rerr != nil || string(b) != "gridd-v0.1.0" {
			t.Fatalf("bin/gridd = (%q, %v), want gridd-v0.1.0", string(b), rerr)
		}
	})

	t.Run("next successful swap cleans stale temp entries in libexec and bin", func(t *testing.T) {
		toolDir := ToolLibexecDir(home, "grid")
		binDir := BinDir(home)
		staleLib := []string{
			filepath.Join(toolDir, ".staging-stale"),
			filepath.Join(toolDir, ".replacing-0.1.0-99"),
			filepath.Join(toolDir, ".download-stale.tar.gz"),
		}
		for _, p := range staleLib {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		staleTmpGrid := filepath.Join(binDir, ".tmp-grid-999-1")
		staleTmpGridd := filepath.Join(binDir, ".tmp-gridd-999-2")
		unrelated := filepath.Join(binDir, ".tmp-other-999-3")
		for _, p := range []string{staleTmpGrid, staleTmpGridd, unrelated} {
			if err := os.Symlink("broken", p); err != nil {
				t.Fatal(err)
			}
		}

		seed("0.2.0", "v0.2.0")

		for _, p := range append(staleLib, staleTmpGrid, staleTmpGridd) {
			if _, err := os.Lstat(p); !os.IsNotExist(err) {
				t.Errorf("stale entry %s was not cleaned up: %v", p, err)
			}
		}
		if _, err := os.Lstat(unrelated); err != nil {
			t.Errorf("unrelated tmp entry %s should not be removed: %v", unrelated, err)
		}
	})
}
