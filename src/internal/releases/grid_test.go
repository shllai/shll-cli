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

func TestGridSpec_AndPlatformTarballs(t *testing.T) {
	spec := GridSpec()
	if spec.Name != GridBinaryName || spec.Repo != GridRepo {
		t.Fatalf("GridSpec Name/Repo = (%q, %q), want (%q, %q)", spec.Name, spec.Repo, GridBinaryName, GridRepo)
	}
	if spec.Tag != "" || spec.TarballPattern != GridTarballPattern {
		t.Fatalf("GridSpec Tag/Pattern = (%q, %q), want ('', %q)", spec.Tag, spec.TarballPattern, GridTarballPattern)
	}
	if len(spec.Binaries) != 1 || spec.Binaries[0] != "grid" {
		t.Fatalf("GridSpec Binaries = %v, want [grid]", spec.Binaries)
	}
	if len(spec.Symlinks) != 1 || spec.Symlinks[0] != (SymlinkSpec{LinkName: "grid", TargetBin: "grid"}) {
		t.Fatalf("GridSpec Symlinks = %+v, want [{grid grid}]", spec.Symlinks)
	}

	// Verify leading 'v' in tag is omitted in tarball filenames across all 4 platforms.
	platforms := []struct{ goos, goarch, want string }{
		{"darwin", "amd64", "grid-0.1.0-darwin-amd64.tar.gz"},
		{"darwin", "arm64", "grid-0.1.0-darwin-arm64.tar.gz"},
		{"linux", "amd64", "grid-0.1.0-linux-amd64.tar.gz"},
		{"linux", "arm64", "grid-0.1.0-linux-arm64.tar.gz"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/shllai/grid/releases/latest" {
			w.Header().Set("Location", "/shllai/grid/releases/tag/v0.1.0")
			w.WriteHeader(http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Cleanup(SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }))

	for _, p := range platforms {
		restore := SetPlatformForTest(p.goos, p.goarch)
		rel, err := ResolveRelease(context.Background(), GridSpec())
		restore()
		if err != nil {
			t.Fatalf("ResolveRelease(%s/%s) err = %v", p.goos, p.goarch, err)
		}
		if rel.Tag != "v0.1.0" || rel.Version != "0.1.0" {
			t.Errorf("%s/%s tag/version = (%q, %q), want (v0.1.0, 0.1.0)", p.goos, p.goarch, rel.Tag, rel.Version)
		}
		if rel.TarballName != p.want {
			t.Errorf("%s/%s TarballName = %q, want %q", p.goos, p.goarch, rel.TarballName, p.want)
		}
		wantURL := srv.URL + "/shllai/grid/releases/download/v0.1.0/" + p.want
		if rel.TarballURL != wantURL {
			t.Errorf("%s/%s TarballURL = %q, want %q", p.goos, p.goarch, rel.TarballURL, wantURL)
		}
		wantChecksums := srv.URL + "/shllai/grid/releases/download/v0.1.0/checksums.txt"
		if rel.ChecksumsURL != wantChecksums {
			t.Errorf("%s/%s ChecksumsURL = %q, want %q", p.goos, p.goarch, rel.ChecksumsURL, wantChecksums)
		}
	}
}

func TestGridVerifyAndInstall_RootBinaryAndUpgrade(t *testing.T) {
	t.Cleanup(SetPlatformForTest("linux", "amd64"))

	tar1, hex1 := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "grid", body: "#!/bin/sh\necho 'grid version v0.1.0'\n", mode: 0o755},
	})
	tar2, hex2 := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "grid", body: "#!/bin/sh\necho 'grid version v0.2.0'\n", mode: 0o755},
	})

	latestTag := "v0.1.0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shllai/grid/releases/latest":
			w.Header().Set("Location", "/shllai/grid/releases/tag/"+latestTag)
			w.WriteHeader(http.StatusFound)
		case "/shllai/grid/releases/download/v0.1.0/checksums.txt":
			fmt.Fprintf(w, "%s  grid-0.1.0-linux-amd64.tar.gz\n", hex1)
		case "/shllai/grid/releases/download/v0.1.0/grid-0.1.0-linux-amd64.tar.gz":
			_, _ = w.Write(tar1)
		case "/shllai/grid/releases/download/v0.2.0/checksums.txt":
			fmt.Fprintf(w, "%s  grid-0.2.0-linux-amd64.tar.gz\n", hex2)
		case "/shllai/grid/releases/download/v0.2.0/grid-0.2.0-linux-amd64.tar.gz":
			_, _ = w.Write(tar2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Cleanup(SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }))

	home := t.TempDir()

	// Fresh install v0.1.0.
	rel, err := ResolveRelease(context.Background(), GridSpec())
	if err != nil {
		t.Fatalf("ResolveRelease v0.1.0 err = %v", err)
	}
	res, err := VerifyAndInstall(context.Background(), home, GridSpec(), rel)
	if err != nil {
		t.Fatalf("VerifyAndInstall v0.1.0 err = %v", err)
	}
	if res.Name != "grid" || res.Version != "0.1.0" {
		t.Fatalf("res = %+v, want grid 0.1.0", res)
	}
	if ver, ok := GridInstalled(home); !ok || ver != "0.1.0" {
		t.Fatalf("GridInstalled = (%q, %v), want (0.1.0, true)", ver, ok)
	}
	target, err := os.Readlink(filepath.Join(BinDir(home), "grid"))
	if err != nil {
		t.Fatalf("Readlink bin/grid err = %v", err)
	}
	if want := "../libexec/grid/current/grid"; target != want {
		t.Errorf("bin/grid -> %q, want %q", target, want)
	}

	// Atomic upgrade to v0.2.0 prunes old 0.1.0 dir.
	latestTag = "v0.2.0"
	rel2, err := ResolveRelease(context.Background(), GridSpec())
	if err != nil {
		t.Fatalf("ResolveRelease v0.2.0 err = %v", err)
	}
	if _, err := VerifyAndInstall(context.Background(), home, GridSpec(), rel2); err != nil {
		t.Fatalf("VerifyAndInstall v0.2.0 err = %v", err)
	}
	if ver, ok := GridInstalled(home); !ok || ver != "0.2.0" {
		t.Fatalf("GridInstalled after upgrade = (%q, %v), want (0.2.0, true)", ver, ok)
	}
	if _, err := os.Stat(ToolVersionDir(home, "grid", "0.1.0")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("old version dir 0.1.0 should be pruned, stat err = %v", err)
	}
	gotBody, err := os.ReadFile(filepath.Join(BinDir(home), "grid"))
	if err != nil {
		t.Fatalf("read bin/grid err = %v", err)
	}
	if string(gotBody) != "#!/bin/sh\necho 'grid version v0.2.0'\n" {
		t.Errorf("bin/grid content = %q", string(gotBody))
	}
}

func TestGridVerifyAndInstall_FailuresPreserveExistingInstall(t *testing.T) {
	t.Cleanup(SetPlatformForTest("linux", "amd64"))

	goodTar, goodHex := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "grid", body: "grid-v0.1.0", mode: 0o755},
	})
	wrongBinTar, wbHex := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "not-grid", body: "wrong", mode: 0o755},
	})

	mode := "good"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "good":
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.1.0")
				w.WriteHeader(http.StatusFound)
			case "/shllai/grid/releases/download/v0.1.0/checksums.txt":
				fmt.Fprintf(w, "%s  grid-0.1.0-linux-amd64.tar.gz\n", goodHex)
			case "/shllai/grid/releases/download/v0.1.0/grid-0.1.0-linux-amd64.tar.gz":
				_, _ = w.Write(goodTar)
			default:
				http.NotFound(w, r)
			}
		case "missing_release":
			http.NotFound(w, r)
		case "bad_checksum":
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.2.0")
				w.WriteHeader(http.StatusFound)
			case "/shllai/grid/releases/download/v0.2.0/checksums.txt":
				fmt.Fprintf(w, "%064x  grid-0.2.0-linux-amd64.tar.gz\n", 2)
			case "/shllai/grid/releases/download/v0.2.0/grid-0.2.0-linux-amd64.tar.gz":
				_, _ = w.Write(goodTar)
			default:
				http.NotFound(w, r)
			}
		case "missing_checksums":
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.2.0")
				w.WriteHeader(http.StatusFound)
			default:
				http.NotFound(w, r)
			}
		case "wrong_binary":
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.2.0")
				w.WriteHeader(http.StatusFound)
			case "/shllai/grid/releases/download/v0.2.0/checksums.txt":
				fmt.Fprintf(w, "%s  grid-0.2.0-linux-amd64.tar.gz\n", wbHex)
			case "/shllai/grid/releases/download/v0.2.0/grid-0.2.0-linux-amd64.tar.gz":
				_, _ = w.Write(wrongBinTar)
			default:
				http.NotFound(w, r)
			}
		}
	}))
	defer srv.Close()
	t.Cleanup(SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }))

	home := t.TempDir()
	rel, err := ResolveRelease(context.Background(), GridSpec())
	if err != nil {
		t.Fatalf("seed ResolveRelease err = %v", err)
	}
	if _, err := VerifyAndInstall(context.Background(), home, GridSpec(), rel); err != nil {
		t.Fatalf("seed VerifyAndInstall err = %v", err)
	}

	assertUnchanged := func(t *testing.T) {
		t.Helper()
		ver, ok := GridInstalled(home)
		if !ok || ver != "0.1.0" {
			t.Fatalf("existing grid install corrupted: GridInstalled = (%q, %v), want (0.1.0, true)", ver, ok)
		}
		if b, err := os.ReadFile(filepath.Join(BinDir(home), "grid")); err != nil || string(b) != "grid-v0.1.0" {
			t.Fatalf("bin/grid corrupted: %q err=%v", string(b), err)
		}
	}

	t.Run("missing release fails closed without corrupting existing install", func(t *testing.T) {
		mode = "missing_release"
		_, err := ResolveRelease(context.Background(), GridSpec())
		if !errors.Is(err, ErrReleaseUnavailable) {
			t.Fatalf("err = %v, want ErrReleaseUnavailable", err)
		}
		assertUnchanged(t)
	})

	t.Run("bad checksum fails closed without corrupting existing install", func(t *testing.T) {
		mode = "bad_checksum"
		rel, err := ResolveRelease(context.Background(), GridSpec())
		if err != nil {
			t.Fatalf("ResolveRelease err = %v", err)
		}
		_, err = VerifyAndInstall(context.Background(), home, GridSpec(), rel)
		if !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
		assertUnchanged(t)
	})

	t.Run("missing checksums fails closed without corrupting existing install", func(t *testing.T) {
		mode = "missing_checksums"
		rel, err := ResolveRelease(context.Background(), GridSpec())
		if err != nil {
			t.Fatalf("ResolveRelease err = %v", err)
		}
		_, err = VerifyAndInstall(context.Background(), home, GridSpec(), rel)
		if !errors.Is(err, ErrMissingDigest) {
			t.Fatalf("err = %v, want ErrMissingDigest", err)
		}
		assertUnchanged(t)
	})

	t.Run("archive missing root grid binary fails closed without corrupting existing install", func(t *testing.T) {
		mode = "wrong_binary"
		rel, err := ResolveRelease(context.Background(), GridSpec())
		if err != nil {
			t.Fatalf("ResolveRelease err = %v", err)
		}
		_, err = VerifyAndInstall(context.Background(), home, GridSpec(), rel)
		if err == nil {
			t.Fatal("expected extraction error when root grid binary missing")
		}
		assertUnchanged(t)
	})
}

func TestGridInstalled_PartialAndCollisionDetection(t *testing.T) {
	home := t.TempDir()
	verDir := ToolVersionDir(home, "grid", "0.1.0")
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(BinDir(home), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "grid"), []byte("grid-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("0.1.0", ToolCurrentLink(home, "grid")); err != nil {
		t.Fatal(err)
	}

	// Missing bin/grid symlink -> incomplete.
	if _, ok := GridInstalled(home); ok {
		t.Fatal("GridInstalled = true with missing bin/grid symlink, want false")
	}

	// Foreign regular file at bin/grid (collision) -> NOT managed.
	if err := os.WriteFile(filepath.Join(BinDir(home), "grid"), []byte("foreign-grid"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := GridInstalled(home); ok {
		t.Fatal("GridInstalled = true with foreign file at bin/grid, want false")
	}

	// RemoveManagedTool must NOT delete foreign bin/grid file.
	if err := RemoveManagedTool(home, "grid", []string{"grid"}); err != nil {
		t.Fatalf("RemoveManagedTool err = %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(BinDir(home), "grid")); err != nil || string(b) != "foreign-grid" {
		t.Fatalf("RemoveManagedTool modified foreign bin/grid: %q err=%v", string(b), err)
	}

	// Recreate proper managed layout + symlink -> complete.
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "grid"), []byte("grid-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("0.1.0", ToolCurrentLink(home, "grid")); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(BinDir(home), "grid"))
	if err := os.Symlink("../libexec/grid/current/grid", filepath.Join(BinDir(home), "grid")); err != nil {
		t.Fatal(err)
	}
	if ver, ok := GridInstalled(home); !ok || ver != "0.1.0" {
		t.Fatalf("GridInstalled = (%q, %v), want (0.1.0, true)", ver, ok)
	}
}

func TestGridProfiles_CandidateLegacyAndIncompleteArchives(t *testing.T) {
	t.Cleanup(SetPlatformForTest("linux", "amd64"))

	candidateTar, candidateHex := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "grid", body: "grid-0.2.0", mode: 0o755},
		{name: "gridd", body: "gridd-0.2.0", mode: 0o644}, // verify OptionalBinaries / Binaries chmods to 0755
		{name: "code-bridge/grid-code-bridge.vsix", body: "vsix-bytes", mode: 0o644},
		{name: "code-bridge/VERSION", body: "0.2.0\n", mode: 0o644},
	})
	legacyTar, legacyHex := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "grid", body: "grid-0.1.0", mode: 0o755},
	})
	incompleteCBTar, incompleteCBHex := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "grid", body: "grid-0.3.0", mode: 0o755},
		{name: "gridd", body: "gridd-0.3.0", mode: 0o755},
		{name: "code-bridge/grid-code-bridge.vsix", body: "vsix-bytes", mode: 0o644},
		// missing code-bridge/VERSION
	})

	mode := "candidate"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "candidate":
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.2.0")
				w.WriteHeader(http.StatusFound)
			case "/shllai/grid/releases/download/v0.2.0/checksums.txt":
				fmt.Fprintf(w, "%s  grid-0.2.0-linux-amd64.tar.gz\n", candidateHex)
			case "/shllai/grid/releases/download/v0.2.0/grid-0.2.0-linux-amd64.tar.gz":
				_, _ = w.Write(candidateTar)
			default:
				http.NotFound(w, r)
			}
		case "legacy":
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.1.0")
				w.WriteHeader(http.StatusFound)
			case "/shllai/grid/releases/download/v0.1.0/checksums.txt":
				fmt.Fprintf(w, "%s  grid-0.1.0-linux-amd64.tar.gz\n", legacyHex)
			case "/shllai/grid/releases/download/v0.1.0/grid-0.1.0-linux-amd64.tar.gz":
				_, _ = w.Write(legacyTar)
			default:
				http.NotFound(w, r)
			}
		case "incomplete_cb":
			switch r.URL.Path {
			case "/shllai/grid/releases/latest":
				w.Header().Set("Location", "/shllai/grid/releases/tag/v0.3.0")
				w.WriteHeader(http.StatusFound)
			case "/shllai/grid/releases/download/v0.3.0/checksums.txt":
				fmt.Fprintf(w, "%s  grid-0.3.0-linux-amd64.tar.gz\n", incompleteCBHex)
			case "/shllai/grid/releases/download/v0.3.0/grid-0.3.0-linux-amd64.tar.gz":
				_, _ = w.Write(incompleteCBTar)
			default:
				http.NotFound(w, r)
			}
		}
	}))
	defer srv.Close()
	t.Cleanup(SetTransportForTest(srv.URL, srv.Client(), func(context.Context, time.Duration) error { return nil }))

	t.Run("GridClientSpec on candidate archive installs only bin/grid and skips bin/gridd", func(t *testing.T) {
		mode = "candidate"
		home := t.TempDir()
		rel, err := ResolveRelease(context.Background(), GridClientSpec())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyAndInstall(context.Background(), home, GridClientSpec(), rel); err != nil {
			t.Fatalf("VerifyAndInstall(GridClientSpec) err = %v", err)
		}
		if ver, ok := GridInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GridInstalled = (%q, %v), want (0.2.0, true)", ver, ok)
		}
		if GriddLinkPresent(home) {
			t.Fatal("GridClientSpec must not create bin/gridd")
		}
		if _, ok := GriddInstalled(home); ok {
			t.Fatal("GriddInstalled = true, want false")
		}

		// Incremental LinkGriddAtCurrent activates gridd from libexec/grid/0.2.0/gridd.
		if err := LinkGriddAtCurrent(home); err != nil {
			t.Fatalf("LinkGriddAtCurrent err = %v", err)
		}
		if ver, ok := GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GriddInstalled after LinkGriddAtCurrent = (%q, %v), want (0.2.0, true)", ver, ok)
		}
		if !GridCodeBridgeInstalled(home, "0.2.0") {
			t.Fatal("GridCodeBridgeInstalled(0.2.0) = false, want true")
		}
	})

	t.Run("GridServerSpec installs matched pair and fails closed on legacy or incomplete code-bridge", func(t *testing.T) {
		mode = "candidate"
		home := t.TempDir()
		rel, err := ResolveRelease(context.Background(), GridServerSpec())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyAndInstall(context.Background(), home, GridServerSpec(), rel); err != nil {
			t.Fatalf("VerifyAndInstall(GridServerSpec) err = %v", err)
		}
		if ver, ok := GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GriddInstalled = (%q, %v), want (0.2.0, true)", ver, ok)
		}
		if !GridCodeBridgeInstalled(home, "v0.2.0") {
			t.Fatal("GridCodeBridgeInstalled = false, want true")
		}

		// Legacy grid-only archive fails closed and preserves 0.2.0.
		mode = "legacy"
		relLegacy, err := ResolveRelease(context.Background(), GridServerSpec())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyAndInstall(context.Background(), home, GridServerSpec(), relLegacy); err == nil {
			t.Fatal("expected error installing legacy grid-only archive with GridServerSpec")
		}
		if ver, ok := GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("prior 0.2.0 install corrupted: (%q, %v)", ver, ok)
		}

		// Incomplete code-bridge/ fails closed and preserves 0.2.0.
		mode = "incomplete_cb"
		relCB, err := ResolveRelease(context.Background(), GridServerSpec())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyAndInstall(context.Background(), home, GridServerSpec(), relCB); err == nil {
			t.Fatal("expected error on incomplete code-bridge/")
		}
		if ver, ok := GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("prior 0.2.0 install corrupted after incomplete code-bridge: (%q, %v)", ver, ok)
		}
	})

	t.Run("GridAutoSpec adapts when gridd absent and fails closed when requireGridd=true", func(t *testing.T) {
		mode = "legacy"
		home := t.TempDir()
		relLegacy, err := ResolveRelease(context.Background(), GridAutoSpec(false))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyAndInstall(context.Background(), home, GridAutoSpec(false), relLegacy); err != nil {
			t.Fatalf("GridAutoSpec(false) on legacy archive err = %v", err)
		}
		if ver, ok := GridInstalled(home); !ok || ver != "0.1.0" {
			t.Fatalf("GridInstalled = (%q, %v), want (0.1.0, true)", ver, ok)
		}
		if GriddLinkPresent(home) {
			t.Fatal("legacy archive must not create bin/gridd")
		}
		if err := LinkGriddAtCurrent(home); err == nil {
			t.Fatal("LinkGriddAtCurrent on legacy archive should fail when gridd absent")
		}

		// Upgrade via GridAutoSpec(false) with candidate archive auto-links gridd.
		mode = "candidate"
		relCand, err := ResolveRelease(context.Background(), GridAutoSpec(false))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyAndInstall(context.Background(), home, GridAutoSpec(false), relCand); err != nil {
			t.Fatalf("GridAutoSpec(false) on candidate archive err = %v", err)
		}
		if ver, ok := GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GriddInstalled = (%q, %v), want (0.2.0, true)", ver, ok)
		}

		// Now that gridd is active, GridAutoSpec(true) fails closed on legacy.
		mode = "legacy"
		relLegacy2, err := ResolveRelease(context.Background(), GridAutoSpec(true))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyAndInstall(context.Background(), home, GridAutoSpec(true), relLegacy2); err == nil {
			t.Fatal("GridAutoSpec(true) must fail closed on legacy archive")
		}
		if ver, ok := GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("prior 0.2.0 install corrupted: (%q, %v)", ver, ok)
		}
	})

	t.Run("interrupted swap during GridServerSpec preserves prior version and retry converges", func(t *testing.T) {
		mode = "candidate"
		home := t.TempDir()
		rel1, err := ResolveRelease(context.Background(), GridServerSpec())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyAndInstall(context.Background(), home, GridServerSpec(), rel1); err != nil {
			t.Fatal(err)
		}

		// Inject failure when flipping current during same-version or next swap.
		prevFn := atomicSymlinkFn
		atomicSymlinkFn = func(target, linkPath string) error {
			if filepath.Base(linkPath) == GriddBinaryName {
				return errors.New("injected bin/gridd link error")
			}
			return prevFn(target, linkPath)
		}
		_, err = VerifyAndInstall(context.Background(), home, GridServerSpec(), rel1)
		atomicSymlinkFn = prevFn
		if err == nil {
			t.Fatal("expected injected failure")
		}
		if ver, ok := GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GriddInstalled after interrupted swap = (%q, %v), want (0.2.0, true)", ver, ok)
		}
		// Retry converges cleanly.
		if _, err := VerifyAndInstall(context.Background(), home, GridServerSpec(), rel1); err != nil {
			t.Fatalf("retry VerifyAndInstall err = %v", err)
		}
		if ver, ok := GriddInstalled(home); !ok || ver != "0.2.0" {
			t.Fatalf("GriddInstalled after retry = (%q, %v), want (0.2.0, true)", ver, ok)
		}
	})
}
