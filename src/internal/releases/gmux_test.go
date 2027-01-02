package releases

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGmuxSpec_AndPlatformTarballs(t *testing.T) {
	spec := GmuxSpec()
	if spec.Name != GmuxBinaryName || spec.Repo != GmuxRepo {
		t.Fatalf("GmuxSpec Name/Repo = (%q, %q), want (%q, %q)", spec.Name, spec.Repo, GmuxBinaryName, GmuxRepo)
	}
	if spec.Tag != "" || spec.TarballPattern != GmuxTarballPattern {
		t.Fatalf("GmuxSpec Tag/Pattern = (%q, %q), want ('', %q)", spec.Tag, spec.TarballPattern, GmuxTarballPattern)
	}
	if len(spec.Binaries) != 2 || spec.Binaries[0] != "gmux" || spec.Binaries[1] != "gmuxd" {
		t.Fatalf("GmuxSpec Binaries = %v, want [gmux gmuxd]", spec.Binaries)
	}
	if len(spec.Symlinks) != 2 ||
		spec.Symlinks[0] != (SymlinkSpec{LinkName: "gmux", TargetBin: "gmux"}) ||
		spec.Symlinks[1] != (SymlinkSpec{LinkName: "gmuxd", TargetBin: "gmuxd"}) {
		t.Fatalf("GmuxSpec Symlinks = %+v", spec.Symlinks)
	}

	platforms := []struct{ goos, goarch, want string }{
		{"darwin", "amd64", "gmux-0.1.4-darwin-amd64.tar.gz"},
		{"darwin", "arm64", "gmux-0.1.4-darwin-arm64.tar.gz"},
		{"linux", "amd64", "gmux-0.1.4-linux-amd64.tar.gz"},
		{"linux", "arm64", "gmux-0.1.4-linux-arm64.tar.gz"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/shllai/gmux/releases/latest" {
			w.Header().Set("Location", "/shllai/gmux/releases/tag/v0.1.4")
			w.WriteHeader(http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Cleanup(SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }))

	for _, p := range platforms {
		restore := SetPlatformForTest(p.goos, p.goarch)
		rel, err := ResolveRelease(context.Background(), GmuxSpec())
		restore()
		if err != nil {
			t.Fatalf("ResolveRelease(%s/%s) err = %v", p.goos, p.goarch, err)
		}
		if rel.Tag != "v0.1.4" || rel.Version != "0.1.4" {
			t.Errorf("%s/%s tag/version = (%q, %q), want (v0.1.4, 0.1.4)", p.goos, p.goarch, rel.Tag, rel.Version)
		}
		if rel.TarballName != p.want {
			t.Errorf("%s/%s TarballName = %q, want %q", p.goos, p.goarch, rel.TarballName, p.want)
		}
		wantURL := srv.URL + "/shllai/gmux/releases/download/v0.1.4/" + p.want
		if rel.TarballURL != wantURL {
			t.Errorf("%s/%s TarballURL = %q, want %q", p.goos, p.goarch, rel.TarballURL, wantURL)
		}
		wantChecksums := srv.URL + "/shllai/gmux/releases/download/v0.1.4/checksums.txt"
		if rel.ChecksumsURL != wantChecksums {
			t.Errorf("%s/%s ChecksumsURL = %q, want %q", p.goos, p.goarch, rel.ChecksumsURL, wantChecksums)
		}
	}
}

func TestGmuxVerifyAndInstall_DualBinaryAndUpgrade(t *testing.T) {
	t.Cleanup(SetPlatformForTest("linux", "amd64"))

	tar1, hex1 := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "gmux", body: "#!/bin/sh\necho 'gmux version v0.1.3'\n", mode: 0o755},
		{name: "gmuxd", body: "#!/bin/sh\necho 'gmuxd version v0.1.3'\n", mode: 0o755},
	})
	tar2, hex2 := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "gmux", body: "#!/bin/sh\necho 'gmux version v0.1.4'\n", mode: 0o755},
		{name: "gmuxd", body: "#!/bin/sh\necho 'gmuxd version v0.1.4'\n", mode: 0o755},
	})

	latestTag := "v0.1.3"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shllai/gmux/releases/latest":
			w.Header().Set("Location", "/shllai/gmux/releases/tag/"+latestTag)
			w.WriteHeader(http.StatusFound)
		case "/shllai/gmux/releases/download/v0.1.3/checksums.txt":
			fmt.Fprintf(w, "%s  gmux-0.1.3-linux-amd64.tar.gz\n", hex1)
		case "/shllai/gmux/releases/download/v0.1.3/gmux-0.1.3-linux-amd64.tar.gz":
			_, _ = w.Write(tar1)
		case "/shllai/gmux/releases/download/v0.1.4/checksums.txt":
			fmt.Fprintf(w, "%s  gmux-0.1.4-linux-amd64.tar.gz\n", hex2)
		case "/shllai/gmux/releases/download/v0.1.4/gmux-0.1.4-linux-amd64.tar.gz":
			_, _ = w.Write(tar2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Cleanup(SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }))

	home := t.TempDir()

	// Fresh install v0.1.3.
	rel, err := ResolveRelease(context.Background(), GmuxSpec())
	if err != nil {
		t.Fatalf("ResolveRelease v0.1.3 err = %v", err)
	}
	res, err := VerifyAndInstall(context.Background(), home, GmuxSpec(), rel)
	if err != nil {
		t.Fatalf("VerifyAndInstall v0.1.3 err = %v", err)
	}
	if res.Name != "gmux" || res.Version != "0.1.3" {
		t.Fatalf("res = %+v, want gmux 0.1.3", res)
	}
	if ver, ok := GmuxInstalled(home); !ok || ver != "0.1.3" {
		t.Fatalf("GmuxInstalled = (%q, %v), want (0.1.3, true)", ver, ok)
	}
	for _, bin := range []string{"gmux", "gmuxd"} {
		target, err := os.Readlink(filepath.Join(BinDir(home), bin))
		if err != nil {
			t.Fatalf("Readlink bin/%s err = %v", bin, err)
		}
		if want := "../libexec/gmux/current/" + bin; target != want {
			t.Errorf("bin/%s -> %q, want %q", bin, target, want)
		}
	}

	// Atomic upgrade to v0.1.4 prunes old 0.1.3 dir and swaps both symlinks.
	latestTag = "v0.1.4"
	rel2, err := ResolveRelease(context.Background(), GmuxSpec())
	if err != nil {
		t.Fatalf("ResolveRelease v0.1.4 err = %v", err)
	}
	if _, err := VerifyAndInstall(context.Background(), home, GmuxSpec(), rel2); err != nil {
		t.Fatalf("VerifyAndInstall v0.1.4 err = %v", err)
	}
	if ver, ok := GmuxInstalled(home); !ok || ver != "0.1.4" {
		t.Fatalf("GmuxInstalled after upgrade = (%q, %v), want (0.1.4, true)", ver, ok)
	}
	if _, err := os.Stat(ToolVersionDir(home, "gmux", "0.1.3")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("old version dir 0.1.3 should be pruned, stat err = %v", err)
	}
	gotBody, err := os.ReadFile(filepath.Join(BinDir(home), "gmuxd"))
	if err != nil {
		t.Fatalf("read bin/gmuxd err = %v", err)
	}
	if string(gotBody) != "#!/bin/sh\necho 'gmuxd version v0.1.4'\n" {
		t.Errorf("bin/gmuxd content = %q", string(gotBody))
	}
}

func TestGmuxVerifyAndInstall_FailuresPreserveExistingInstall(t *testing.T) {
	t.Cleanup(SetPlatformForTest("linux", "amd64"))

	goodTar, goodHex := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "gmux", body: "gmux-v0.1.4", mode: 0o755},
		{name: "gmuxd", body: "gmuxd-v0.1.4", mode: 0o755},
	})
	missingDaemonTar, mdHex := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "gmux", body: "gmux-only", mode: 0o755},
	})

	mode := "good"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "good":
			switch r.URL.Path {
			case "/shllai/gmux/releases/latest":
				w.Header().Set("Location", "/shllai/gmux/releases/tag/v0.1.4")
				w.WriteHeader(http.StatusFound)
			case "/shllai/gmux/releases/download/v0.1.4/checksums.txt":
				fmt.Fprintf(w, "%s  gmux-0.1.4-linux-amd64.tar.gz\n", goodHex)
			case "/shllai/gmux/releases/download/v0.1.4/gmux-0.1.4-linux-amd64.tar.gz":
				_, _ = w.Write(goodTar)
			default:
				http.NotFound(w, r)
			}
		case "missing_release":
			http.NotFound(w, r)
		case "bad_checksum":
			switch r.URL.Path {
			case "/shllai/gmux/releases/latest":
				w.Header().Set("Location", "/shllai/gmux/releases/tag/v0.1.5")
				w.WriteHeader(http.StatusFound)
			case "/shllai/gmux/releases/download/v0.1.5/checksums.txt":
				fmt.Fprintf(w, "%064x  gmux-0.1.5-linux-amd64.tar.gz\n", 1)
			case "/shllai/gmux/releases/download/v0.1.5/gmux-0.1.5-linux-amd64.tar.gz":
				_, _ = w.Write(goodTar)
			default:
				http.NotFound(w, r)
			}
		case "missing_checksums":
			switch r.URL.Path {
			case "/shllai/gmux/releases/latest":
				w.Header().Set("Location", "/shllai/gmux/releases/tag/v0.1.5")
				w.WriteHeader(http.StatusFound)
			default:
				http.NotFound(w, r)
			}
		case "missing_daemon":
			switch r.URL.Path {
			case "/shllai/gmux/releases/latest":
				w.Header().Set("Location", "/shllai/gmux/releases/tag/v0.1.5")
				w.WriteHeader(http.StatusFound)
			case "/shllai/gmux/releases/download/v0.1.5/checksums.txt":
				fmt.Fprintf(w, "%s  gmux-0.1.5-linux-amd64.tar.gz\n", mdHex)
			case "/shllai/gmux/releases/download/v0.1.5/gmux-0.1.5-linux-amd64.tar.gz":
				_, _ = w.Write(missingDaemonTar)
			default:
				http.NotFound(w, r)
			}
		}
	}))
	defer srv.Close()
	t.Cleanup(SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }))

	home := t.TempDir()
	rel, err := ResolveRelease(context.Background(), GmuxSpec())
	if err != nil {
		t.Fatalf("seed ResolveRelease err = %v", err)
	}
	if _, err := VerifyAndInstall(context.Background(), home, GmuxSpec(), rel); err != nil {
		t.Fatalf("seed VerifyAndInstall err = %v", err)
	}

	assertUnchanged := func(t *testing.T) {
		t.Helper()
		ver, ok := GmuxInstalled(home)
		if !ok || ver != "0.1.4" {
			t.Fatalf("existing gmux install corrupted: GmuxInstalled = (%q, %v), want (0.1.4, true)", ver, ok)
		}
		if b, err := os.ReadFile(filepath.Join(BinDir(home), "gmux")); err != nil || string(b) != "gmux-v0.1.4" {
			t.Fatalf("bin/gmux corrupted: %q err=%v", string(b), err)
		}
		if b, err := os.ReadFile(filepath.Join(BinDir(home), "gmuxd")); err != nil || string(b) != "gmuxd-v0.1.4" {
			t.Fatalf("bin/gmuxd corrupted: %q err=%v", string(b), err)
		}
	}

	t.Run("missing release fails closed without corrupting existing install", func(t *testing.T) {
		mode = "missing_release"
		_, err := ResolveRelease(context.Background(), GmuxSpec())
		if !errors.Is(err, ErrReleaseUnavailable) {
			t.Fatalf("err = %v, want ErrReleaseUnavailable", err)
		}
		assertUnchanged(t)
	})

	t.Run("bad checksum fails closed without corrupting existing install", func(t *testing.T) {
		mode = "bad_checksum"
		rel, err := ResolveRelease(context.Background(), GmuxSpec())
		if err != nil {
			t.Fatalf("ResolveRelease err = %v", err)
		}
		_, err = VerifyAndInstall(context.Background(), home, GmuxSpec(), rel)
		if !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
		assertUnchanged(t)
	})

	t.Run("missing checksums fails closed without corrupting existing install", func(t *testing.T) {
		mode = "missing_checksums"
		rel, err := ResolveRelease(context.Background(), GmuxSpec())
		if err != nil {
			t.Fatalf("ResolveRelease err = %v", err)
		}
		_, err = VerifyAndInstall(context.Background(), home, GmuxSpec(), rel)
		if !errors.Is(err, ErrMissingDigest) {
			t.Fatalf("err = %v, want ErrMissingDigest", err)
		}
		assertUnchanged(t)
	})

	t.Run("archive missing gmuxd fails closed without corrupting existing install", func(t *testing.T) {
		mode = "missing_daemon"
		rel, err := ResolveRelease(context.Background(), GmuxSpec())
		if err != nil {
			t.Fatalf("ResolveRelease err = %v", err)
		}
		_, err = VerifyAndInstall(context.Background(), home, GmuxSpec(), rel)
		if err == nil {
			t.Fatal("expected extraction error when gmuxd missing")
		}
		assertUnchanged(t)
	})
}

func TestGmuxInstalled_PartialAndCollisionDetection(t *testing.T) {
	home := t.TempDir()
	verDir := ToolVersionDir(home, "gmux", "0.1.4")
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(BinDir(home), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "gmux"), []byte("cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "gmuxd"), []byte("daemon"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("0.1.4", ToolCurrentLink(home, "gmux")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../libexec/gmux/current/gmux", filepath.Join(BinDir(home), "gmux")); err != nil {
		t.Fatal(err)
	}

	// Missing bin/gmuxd symlink -> incomplete.
	if _, ok := GmuxInstalled(home); ok {
		t.Fatal("GmuxInstalled = true with missing bin/gmuxd symlink, want false")
	}

	// Foreign regular file at bin/gmuxd (collision) -> NOT managed.
	if err := os.WriteFile(filepath.Join(BinDir(home), "gmuxd"), []byte("foreign"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := GmuxInstalled(home); ok {
		t.Fatal("GmuxInstalled = true with foreign file at bin/gmuxd, want false")
	}

	// Proper bin/gmuxd symlink -> complete.
	_ = os.Remove(filepath.Join(BinDir(home), "gmuxd"))
	if err := os.Symlink("../libexec/gmux/current/gmuxd", filepath.Join(BinDir(home), "gmuxd")); err != nil {
		t.Fatal(err)
	}
	if ver, ok := GmuxInstalled(home); !ok || ver != "0.1.4" {
		t.Fatalf("GmuxInstalled = (%q, %v), want (0.1.4, true)", ver, ok)
	}

	// Removing libexec/gmux/0.1.4/gmuxd -> incomplete.
	if err := os.Remove(filepath.Join(verDir, "gmuxd")); err != nil {
		t.Fatal(err)
	}
	if _, ok := GmuxInstalled(home); ok {
		t.Fatal("GmuxInstalled = true with missing libexec gmuxd, want false")
	}
}

func TestClassifyGmuxPath_OwnershipRules(t *testing.T) {
	baseTmp := t.TempDir()
	homeDir := filepath.Join(baseTmp, "user-home")
	shllHome := filepath.Join(homeDir, ".local", "share", "shll")
	gridCache := filepath.Join(baseTmp, "custom-grid-cache")
	envMap := map[string]string{
		"HOME":                homeDir,
		"XDG_CACHE_HOME":      filepath.Join(homeDir, ".cache"),
		"XDG_DATA_HOME":       filepath.Join(homeDir, ".local", "share"),
		"GRID_GMUX_CACHE_DIR": gridCache,
	}
	env := func(k string) string { return envMap[k] }

	t.Run("GRID_GMUX_CACHE_DIR classified as grid-managed", func(t *testing.T) {
		p := filepath.Join(gridCache, "0.1.4", "bin", "gmux")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		own, reason := ClassifyGmuxPath(p, shllHome, env)
		if own != GmuxOwnershipGridManaged || reason == "" {
			t.Fatalf("ClassifyGmuxPath = (%q, %q), want (%q, non-empty)", own, reason, GmuxOwnershipGridManaged)
		}
	})

	t.Run("Grid.app and adjacent grid/gmux, grid/bin, grid/libexec paths classified as grid-managed", func(t *testing.T) {
		for _, p := range []string{
			"/Applications/Grid.app/Contents/Resources/bin/gmux",
			filepath.Join(baseTmp, "opt", "grid", "gmux", "0.1.4", "bin", "gmux"),
			filepath.Join(baseTmp, "opt", "grid", "bin", "gmux"),
			filepath.Join(baseTmp, "opt", "grid", "libexec", "gmux", "0.1.4", "gmux"),
			filepath.Join(homeDir, ".cache", "grid", "0.1.4", "gmux"),
			filepath.Join(homeDir, ".local", "share", "grid", "bin", "gmux"),
			filepath.Join(homeDir, "Library", "Caches", "grid", "0.1.4", "gmux"),
			filepath.Join(homeDir, "Library", "Application Support", "Grid", "bin", "gmux"),
		} {
			own, _ := ClassifyGmuxPath(p, shllHome, env)
			if own != GmuxOwnershipGridManaged {
				t.Errorf("ClassifyGmuxPath(%q) = %q, want %q", p, own, GmuxOwnershipGridManaged)
			}
		}
	})

	t.Run("sibling and ancestor .grid-managed / pinned-version.env markers classified as grid-managed", func(t *testing.T) {
		for _, marker := range []string{".grid-managed", "pinned-version.env"} {
			root := filepath.Join(baseTmp, "marker-"+marker)
			binDir := filepath.Join(root, "0.1.4", "bin")
			if err := os.MkdirAll(binDir, 0o755); err != nil {
				t.Fatal(err)
			}
			binPath := filepath.Join(binDir, "gmux")
			if err := os.WriteFile(binPath, []byte("bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, marker), []byte("GMUX_VERSION=0.1.4\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			own, reason := ClassifyGmuxPath(binPath, shllHome, env)
			if own != GmuxOwnershipGridManaged || reason == "" {
				t.Errorf("marker %s: ClassifyGmuxPath = (%q, %q), want grid-managed", marker, own, reason)
			}
		}
	})

	t.Run("shll/bin symlink pointing to Grid-managed binary fails closed as grid-managed", func(t *testing.T) {
		gridBin := filepath.Join(gridCache, "0.1.4", "bin", "gmux-target")
		if err := os.MkdirAll(filepath.Dir(gridBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(gridBin, []byte("grid-gmux"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(BinDir(shllHome), 0o755); err != nil {
			t.Fatal(err)
		}
		shllLink := filepath.Join(BinDir(shllHome), "gmux-grid-link")
		if err := os.Symlink(gridBin, shllLink); err != nil {
			t.Fatal(err)
		}
		own, _ := ClassifyGmuxPath(shllLink, shllHome, env)
		if own != GmuxOwnershipGridManaged {
			t.Fatalf("symlink from shll/bin to Grid = %q, want %q", own, GmuxOwnershipGridManaged)
		}
	})

	t.Run("shll/bin symlink pointing to foreign dev binary is unmanaged", func(t *testing.T) {
		devBin := filepath.Join(baseTmp, "dev-build", "target", "debug", "gmux")
		if err := os.MkdirAll(filepath.Dir(devBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(devBin, []byte("dev"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(BinDir(shllHome), 0o755); err != nil {
			t.Fatal(err)
		}
		shllLink := filepath.Join(BinDir(shllHome), "gmux-dev-link")
		if err := os.Symlink(devBin, shllLink); err != nil {
			t.Fatal(err)
		}
		own, _ := ClassifyGmuxPath(shllLink, shllHome, env)
		if own != GmuxOwnershipUnmanaged {
			t.Fatalf("symlink from shll/bin to foreign dev binary = %q, want %q", own, GmuxOwnershipUnmanaged)
		}
	})

	t.Run("canonical shll-managed libexec install and plain system binary", func(t *testing.T) {
		verDir := ToolVersionDir(shllHome, "gmux", "0.1.4")
		if err := os.MkdirAll(verDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(verDir, "gmux"), []byte("cli"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("0.1.4", ToolCurrentLink(shllHome, "gmux")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(BinDir(shllHome), 0o755); err != nil {
			t.Fatal(err)
		}
		shllBin := filepath.Join(BinDir(shllHome), "gmux")
		if err := os.Symlink("../libexec/gmux/current/gmux", shllBin); err != nil {
			t.Fatal(err)
		}
		if own, _ := ClassifyGmuxPath(shllBin, shllHome, env); own != GmuxOwnershipShllManaged {
			t.Errorf("shll-managed bin = %q, want %q", own, GmuxOwnershipShllManaged)
		}
		sysBin := filepath.Join(baseTmp, "usr-local-bin", "gmux")
		if err := os.MkdirAll(filepath.Dir(sysBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sysBin, []byte("sys"), 0o755); err != nil {
			t.Fatal(err)
		}
		if own, _ := ClassifyGmuxPath(sysBin, shllHome, env); own != GmuxOwnershipSystem {
			t.Errorf("system bin = %q, want %q", own, GmuxOwnershipSystem)
		}
	})
}
