package releases

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestHexomuxSpec(t *testing.T) {
	spec := HexomuxSpec()
	if spec.Name != HexomuxBinaryName {
		t.Errorf("Name = %q, want %q", spec.Name, HexomuxBinaryName)
	}
	if spec.Repo != HexomuxRepo {
		t.Errorf("Repo = %q, want %q", spec.Repo, HexomuxRepo)
	}
	if spec.Tag != "" {
		t.Errorf("Tag = %q, want empty (uses /releases/latest)", spec.Tag)
	}
	if spec.TarballPattern != HexomuxTarballPattern {
		t.Errorf("TarballPattern = %q, want %q", spec.TarballPattern, HexomuxTarballPattern)
	}
	wantBins := []string{"hexomux", "hexomuxd"}
	if !slices.Equal(spec.Binaries, wantBins) {
		t.Errorf("Binaries = %v, want %v", spec.Binaries, wantBins)
	}
	wantLinks := []SymlinkSpec{
		{LinkName: "hexomux", TargetBin: "hexomux"},
		{LinkName: "hexomuxd", TargetBin: "hexomuxd"},
	}
	if !slices.Equal(spec.Symlinks, wantLinks) {
		t.Errorf("Symlinks = %+v, want %+v", spec.Symlinks, wantLinks)
	}
}

func TestResolveRelease_HexomuxAllPlatforms(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/shllai/hexomux/releases/latest" {
			w.Header().Set("Location", srv.URL+"/shllai/hexomux/releases/tag/v0.1.3")
			w.WriteHeader(http.StatusFound)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
	defer restore()

	platforms := [][2]string{
		{"darwin", "amd64"},
		{"darwin", "arm64"},
		{"linux", "amd64"},
		{"linux", "arm64"},
	}
	for _, p := range platforms {
		t.Run(p[0]+"/"+p[1], func(t *testing.T) {
			restorePlat := SetPlatformForTest(p[0], p[1])
			defer restorePlat()

			rel, err := ResolveRelease(context.Background(), HexomuxSpec())
			if err != nil {
				t.Fatalf("ResolveRelease err = %v", err)
			}
			wantTar := fmt.Sprintf("hexomux-0.1.3-%s-%s.tar.gz", p[0], p[1])
			if rel.Tag != "v0.1.3" || rel.Version != "0.1.3" || rel.TarballName != wantTar {
				t.Errorf("resolved = %+v, want Tag=v0.1.3 Version=0.1.3 TarballName=%s", rel, wantTar)
			}
			wantChecksums := srv.URL + "/shllai/hexomux/releases/download/v0.1.3/checksums.txt"
			if rel.ChecksumsURL != wantChecksums {
				t.Errorf("ChecksumsURL = %q, want %q", rel.ChecksumsURL, wantChecksums)
			}
			wantTarURL := srv.URL + "/shllai/hexomux/releases/download/v0.1.3/" + wantTar
			if rel.TarballURL != wantTarURL {
				t.Errorf("TarballURL = %q, want %q", rel.TarballURL, wantTarURL)
			}
		})
	}
}

func TestVerifyAndInstall_HexomuxDualBinaryAndSwap(t *testing.T) {
	tarBytes, hexDigest := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "hexomux", body: "#!/bin/sh\necho hexomux version v0.1.3\n", mode: 0o755},
		{name: "hexomuxd", body: "#!/bin/sh\necho hexomuxd\n", mode: 0o755},
	})

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shllai/hexomux/releases/latest":
			w.Header().Set("Location", srv.URL+"/shllai/hexomux/releases/tag/v0.1.3")
			w.WriteHeader(http.StatusFound)
		case "/shllai/hexomux/releases/download/v0.1.3/checksums.txt":
			fmt.Fprintf(w, "%s  hexomux-0.1.3-linux-amd64.tar.gz\n", hexDigest)
		case "/shllai/hexomux/releases/download/v0.1.3/hexomux-0.1.3-linux-amd64.tar.gz":
			_, _ = w.Write(tarBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
	defer restore()
	restorePlat := SetPlatformForTest("linux", "amd64")
	defer restorePlat()

	home := t.TempDir()
	res := InstallAll(context.Background(), home, []InstallRequest{{Spec: HexomuxSpec()}}, nil)
	if len(res) != 1 || res[0].Err != nil || res[0].Version != "0.1.3" {
		t.Fatalf("InstallAll failed: %+v", res)
	}

	ver, ok := HexomuxInstalled(home)
	if !ok || ver != "0.1.3" {
		t.Fatalf("HexomuxInstalled = (%q, %v), want (0.1.3, true)", ver, ok)
	}

	curTarget, err := os.Readlink(ToolCurrentLink(home, "hexomux"))
	if err != nil || curTarget != "0.1.3" {
		t.Errorf("current symlink = (%q, %v), want 0.1.3", curTarget, err)
	}
	for _, bin := range []string{"hexomux", "hexomuxd"} {
		linkTarget, err := os.Readlink(filepath.Join(BinDir(home), bin))
		wantTarget := "../libexec/hexomux/current/" + bin
		if err != nil || linkTarget != wantTarget {
			t.Errorf("bin/%s symlink = (%q, %v), want %q", bin, linkTarget, err, wantTarget)
		}
		info, err := os.Stat(filepath.Join(ToolVersionDir(home, "hexomux", "0.1.3"), bin))
		if err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("libexec/hexomux/0.1.3/%s stat = (%v, %v), want mode 0755", bin, info, err)
		}
	}
}

func TestVerifyAndInstall_HexomuxFailClosedCases(t *testing.T) {
	seedOldHexomux := func(t *testing.T, home string) {
		t.Helper()
		stage, err := StagingDir(home, "hexomux")
		if err != nil {
			t.Fatal(err)
		}
		for _, bin := range []string{"hexomux", "hexomuxd"} {
			if err := os.WriteFile(filepath.Join(stage, bin), []byte(bin+"-0.1.0"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := AtomicSwap(home, "hexomux", "0.1.0", stage, HexomuxSpec().Symlinks); err != nil {
			t.Fatal(err)
		}
	}

	assertUntouched := func(t *testing.T, home string) {
		t.Helper()
		ver, ok := HexomuxInstalled(home)
		if !ok || ver != "0.1.0" {
			t.Errorf("existing install altered: HexomuxInstalled = (%q, %v), want (0.1.0, true)", ver, ok)
		}
		got, err := os.ReadFile(filepath.Join(BinDir(home), "hexomuxd"))
		if err != nil || string(got) != "hexomuxd-0.1.0" {
			t.Errorf("bin/hexomuxd = (%q, %v), want hexomuxd-0.1.0", string(got), err)
		}
	}

	t.Run("checksum mismatch leaves prior install untouched", func(t *testing.T) {
		tarBytes, _ := buildTestTarGzBytes(t, []tarEntrySpec{
			{name: "hexomux", body: "new", mode: 0o755},
			{name: "hexomuxd", body: "newd", mode: 0o755},
		})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/checksums.txt":
				fmt.Fprintln(w, "0000000000000000000000000000000000000000000000000000000000000000  hexomux-0.1.3-linux-amd64.tar.gz")
			case "/tarball.tar.gz":
				_, _ = w.Write(tarBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		home := t.TempDir()
		seedOldHexomux(t, home)

		_, err := VerifyAndInstall(context.Background(), home, HexomuxSpec(), ResolvedRelease{
			Tool:         "hexomux",
			Repo:         "hexomux",
			Tag:          "v0.1.3",
			Version:      "0.1.3",
			TarballName:  "hexomux-0.1.3-linux-amd64.tar.gz",
			TarballURL:   srv.URL + "/tarball.tar.gz",
			ChecksumsURL: srv.URL + "/checksums.txt",
		})
		if !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
		assertUntouched(t, home)
	})

	t.Run("missing checksums.txt fails closed", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		home := t.TempDir()
		seedOldHexomux(t, home)

		_, err := VerifyAndInstall(context.Background(), home, HexomuxSpec(), ResolvedRelease{
			Tool:          "hexomux",
			Repo:          "hexomux",
			Tag:           "v0.1.3",
			Version:       "0.1.3",
			TarballName:   "hexomux-0.1.3-linux-amd64.tar.gz",
			TarballURL:    srv.URL + "/tarball.tar.gz",
			ChecksumsURL:  srv.URL + "/checksums.txt",
			SHA256SUMSURL: srv.URL + "/SHA256SUMS",
		})
		if !errors.Is(err, ErrMissingDigest) {
			t.Fatalf("err = %v, want ErrMissingDigest", err)
		}
		assertUntouched(t, home)
	})

	t.Run("archive missing hexomuxd fails closed before swap", func(t *testing.T) {
		tarBytes, hexDigest := buildTestTarGzBytes(t, []tarEntrySpec{
			{name: "hexomux", body: "new-only-cli", mode: 0o755},
		})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/checksums.txt":
				fmt.Fprintf(w, "%s  hexomux-0.1.3-linux-amd64.tar.gz\n", hexDigest)
			case "/tarball.tar.gz":
				_, _ = w.Write(tarBytes)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		home := t.TempDir()
		seedOldHexomux(t, home)

		_, err := VerifyAndInstall(context.Background(), home, HexomuxSpec(), ResolvedRelease{
			Tool:         "hexomux",
			Repo:         "hexomux",
			Tag:          "v0.1.3",
			Version:      "0.1.3",
			TarballName:  "hexomux-0.1.3-linux-amd64.tar.gz",
			TarballURL:   srv.URL + "/tarball.tar.gz",
			ChecksumsURL: srv.URL + "/checksums.txt",
		})
		if err == nil {
			t.Fatal("expected error when hexomuxd is missing from archive")
		}
		assertUntouched(t, home)
	})
}

func TestHexomuxInstalled_CompletenessCases(t *testing.T) {
	seed := func(t *testing.T) string {
		t.Helper()
		home := t.TempDir()
		stage, err := StagingDir(home, "hexomux")
		if err != nil {
			t.Fatal(err)
		}
		for _, bin := range []string{"hexomux", "hexomuxd"} {
			if err := os.WriteFile(filepath.Join(stage, bin), []byte(bin), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := AtomicSwap(home, "hexomux", "0.1.3", stage, HexomuxSpec().Symlinks); err != nil {
			t.Fatal(err)
		}
		return home
	}

	t.Run("complete", func(t *testing.T) {
		home := seed(t)
		ver, ok := HexomuxInstalled(home)
		if !ok || ver != "0.1.3" {
			t.Fatalf("got (%q, %v), want (0.1.3, true)", ver, ok)
		}
	})

	t.Run("missing libexec hexomuxd", func(t *testing.T) {
		home := seed(t)
		if err := os.Remove(filepath.Join(ToolVersionDir(home, "hexomux", "0.1.3"), "hexomuxd")); err != nil {
			t.Fatal(err)
		}
		if ver, ok := HexomuxInstalled(home); ok || ver != "" {
			t.Fatalf("got (%q, %v), want ('', false)", ver, ok)
		}
	})

	t.Run("missing bin hexomuxd symlink", func(t *testing.T) {
		home := seed(t)
		if err := os.Remove(filepath.Join(BinDir(home), "hexomuxd")); err != nil {
			t.Fatal(err)
		}
		if ver, ok := HexomuxInstalled(home); ok || ver != "" {
			t.Fatalf("got (%q, %v), want ('', false)", ver, ok)
		}
	})

	t.Run("missing bin hexomux symlink", func(t *testing.T) {
		home := seed(t)
		if err := os.Remove(filepath.Join(BinDir(home), "hexomux")); err != nil {
			t.Fatal(err)
		}
		if ver, ok := HexomuxInstalled(home); ok || ver != "" {
			t.Fatalf("got (%q, %v), want ('', false)", ver, ok)
		}
	})

	t.Run("absent", func(t *testing.T) {
		if ver, ok := HexomuxInstalled(t.TempDir()); ok || ver != "" {
			t.Fatalf("got (%q, %v), want ('', false)", ver, ok)
		}
	})
}
