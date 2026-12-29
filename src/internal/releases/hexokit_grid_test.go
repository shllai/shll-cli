package releases

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
)

func TestHexokitGridSpec(t *testing.T) {
	spec := HexokitGridSpec()
	if spec.Name != HexokitGridBinaryName {
		t.Errorf("Name = %q, want %q", spec.Name, HexokitGridBinaryName)
	}
	if spec.Repo != HexokitGridRepo {
		t.Errorf("Repo = %q, want %q", spec.Repo, HexokitGridRepo)
	}
	if spec.PrereleaseMarker != HexokitGridPrereleaseMarker {
		t.Errorf("PrereleaseMarker = %q, want %q", spec.PrereleaseMarker, HexokitGridPrereleaseMarker)
	}
	if spec.Tag != "" {
		t.Errorf("Tag = %q, want empty", spec.Tag)
	}
	if spec.TarballPattern != HexokitGridTarballPattern {
		t.Errorf("TarballPattern = %q, want %q", spec.TarballPattern, HexokitGridTarballPattern)
	}
	if !slices.Equal(spec.Binaries, []string{HexokitGridBinaryName}) {
		t.Errorf("Binaries = %v, want [%s]", spec.Binaries, HexokitGridBinaryName)
	}
	wantLinks := []SymlinkSpec{
		{LinkName: HexokitGridBinaryName, TargetBin: HexokitGridBinaryName},
		{LinkName: HexokitGridAliasName, TargetBin: HexokitGridBinaryName},
	}
	if !slices.Equal(spec.Symlinks, wantLinks) {
		t.Errorf("Symlinks = %+v, want %+v", spec.Symlinks, wantLinks)
	}
}

func TestMatchesPrereleaseTag(t *testing.T) {
	cases := []struct {
		tag    string
		marker string
		want   bool
	}{
		{"v4.1.0-grid.1", "-grid.", true},
		{"v4.1.0-grid.10", "-grid.", true},
		{"v4.1.0-grid.rc1", "-grid.", true},
		{"v4.1.0", "-grid.", false},
		{"4.1.0-grid.1", "-grid.", false},
		{"v4.1.0-grid.", "-grid.", false},
		{"v-grid.1", "-grid.", false},
		{"v4.1.0-grid.1/bad", "-grid.", false},
		{"v4.1.0-grid.1 bad", "-grid.", false},
		{" v4.1.0-grid.1", "-grid.", false},
		{"", "-grid.", false},
		{"v4.1.0-grid.1", "", false},
	}
	for _, tc := range cases {
		if got := MatchesPrereleaseTag(tc.tag, tc.marker); got != tc.want {
			t.Errorf("MatchesPrereleaseTag(%q, %q) = %v, want %v", tc.tag, tc.marker, got, tc.want)
		}
	}
}

func TestComparePrereleaseTags(t *testing.T) {
	cases := []struct {
		a    string
		b    string
		want int
	}{
		{"v4.1.0-grid.10", "v4.1.0-grid.2", 1},
		{"v4.1.0-grid.2", "v4.1.0-grid.10", -1},
		{"v4.2.0-grid.1", "v4.1.0-grid.99", 1},
		{"v4.10.0-grid.1", "v4.2.0-grid.99", 1},
		{"v4.1.0-grid.2", "v4.1.0-grid.2", 0},
		{"4.1.0-grid.10", "v4.1.0-grid.2", 1},
		{"v4.1.0-grid.2", "4.1.0-grid.2", 0},
		{"v4.1.0-grid.02", "v4.1.0-grid.2", 0},
		{"v4.1.0-grid.b", "v4.1.0-grid.a", 1},
		{"v4.1.0-grid.1", "", 1},
		{"", "v4.1.0-grid.1", -1},
	}
	for _, tc := range cases {
		if got := ComparePrereleaseTags(tc.a, tc.b, HexokitGridPrereleaseMarker); got != tc.want {
			t.Errorf("ComparePrereleaseTags(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestLatestPrereleaseTag(t *testing.T) {
	t.Run("filters drafts, non-prereleases, and stable tags, selects highest numeric grid tag", func(t *testing.T) {
		var gotAccept, gotUA string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/repos/shllai/hexokit/releases" || r.URL.Query().Get("per_page") != "100" {
				http.NotFound(w, r)
				return
			}
			gotAccept = r.Header.Get("Accept")
			gotUA = r.Header.Get("User-Agent")
			_ = json.NewEncoder(w).Encode([]githubReleaseRecord{
				{TagName: "v4.0.26", Draft: false, Prerelease: false},
				{TagName: "v4.1.0-grid.99", Draft: true, Prerelease: true},
				{TagName: "v4.1.0-grid.88", Draft: false, Prerelease: false},
				{TagName: "v4.1.0-grid.2", Draft: false, Prerelease: true},
				{TagName: "v4.1.0-grid.10", Draft: false, Prerelease: true},
				{TagName: "v4.1.0-grid.9", Draft: false, Prerelease: true},
			})
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		tag, err := LatestPrereleaseTag(context.Background(), "hexokit", HexokitGridPrereleaseMarker)
		if err != nil {
			t.Fatalf("LatestPrereleaseTag err = %v", err)
		}
		if tag != "v4.1.0-grid.10" {
			t.Errorf("tag = %q, want v4.1.0-grid.10", tag)
		}
		if gotAccept != githubAcceptHeader {
			t.Errorf("Accept = %q, want %q", gotAccept, githubAcceptHeader)
		}
		if gotUA != userAgent {
			t.Errorf("User-Agent = %q, want %q", gotUA, userAgent)
		}
	})

	t.Run("paginates up to maxPrereleasePages when full pages have no match", func(t *testing.T) {
		var pages []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			page := r.URL.Query().Get("page")
			pages = append(pages, page)
			if page == "" {
				recs := make([]githubReleaseRecord, prereleasePerPage)
				for i := range recs {
					recs[i] = githubReleaseRecord{TagName: fmt.Sprintf("v4.0.%d", i), Prerelease: false}
				}
				_ = json.NewEncoder(w).Encode(recs)
				return
			}
			if page == "2" {
				_ = json.NewEncoder(w).Encode([]githubReleaseRecord{
					{TagName: "v4.1.0-grid.5", Prerelease: true},
				})
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		tag, err := LatestPrereleaseTag(context.Background(), "hexokit", HexokitGridPrereleaseMarker)
		if err != nil {
			t.Fatalf("LatestPrereleaseTag err = %v", err)
		}
		if tag != "v4.1.0-grid.5" {
			t.Errorf("tag = %q, want v4.1.0-grid.5", tag)
		}
		if !slices.Equal(pages, []string{"", "2"}) {
			t.Errorf("pages = %v, want [\"\" \"2\"]", pages)
		}
	})

	t.Run("forwards optional GITHUB_TOKEN or GH_TOKEN", func(t *testing.T) {
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			_ = json.NewEncoder(w).Encode([]githubReleaseRecord{
				{TagName: "v4.1.0-grid.1", Prerelease: true},
			})
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		t.Setenv("GITHUB_TOKEN", "tok-github-123")
		t.Setenv("GH_TOKEN", "tok-gh-456")
		if _, err := LatestPrereleaseTag(context.Background(), "hexokit", HexokitGridPrereleaseMarker); err != nil {
			t.Fatal(err)
		}
		if gotAuth != "Bearer tok-github-123" {
			t.Errorf("Authorization = %q, want Bearer tok-github-123", gotAuth)
		}

		t.Setenv("GITHUB_TOKEN", "")
		if _, err := LatestPrereleaseTag(context.Background(), "hexokit", HexokitGridPrereleaseMarker); err != nil {
			t.Fatal(err)
		}
		if gotAuth != "Bearer tok-gh-456" {
			t.Errorf("Authorization = %q, want Bearer tok-gh-456", gotAuth)
		}

		t.Setenv("GH_TOKEN", "")
		if _, err := LatestPrereleaseTag(context.Background(), "hexokit", HexokitGridPrereleaseMarker); err != nil {
			t.Fatal(err)
		}
		if gotAuth != "" {
			t.Errorf("Authorization = %q, want empty when no token set", gotAuth)
		}
	})

	t.Run("retries on 429 and 503 then succeeds", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch attempts.Add(1) {
			case 1:
				http.Error(w, "rate limit", http.StatusTooManyRequests)
			case 2:
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
			default:
				_ = json.NewEncoder(w).Encode([]githubReleaseRecord{
					{TagName: "v4.1.0-grid.3", Prerelease: true},
				})
			}
		}))
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		tag, err := LatestPrereleaseTag(context.Background(), "hexokit", HexokitGridPrereleaseMarker)
		if err != nil {
			t.Fatalf("LatestPrereleaseTag err = %v", err)
		}
		if tag != "v4.1.0-grid.3" || attempts.Load() != 3 {
			t.Errorf("tag=%q attempts=%d, want v4.1.0-grid.3 and 3", tag, attempts.Load())
		}
	})

	t.Run("fail closed errors wrap ErrReleaseUnavailable", func(t *testing.T) {
		cases := []struct {
			name    string
			handler http.HandlerFunc
		}{
			{"empty list", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[]")) }},
			{"draft only", func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode([]githubReleaseRecord{{TagName: "v4.1.0-grid.1", Draft: true, Prerelease: true}})
			}},
			{"404 status", http.NotFound},
			{"malformed JSON", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("{not-json")) }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(tc.handler)
				defer srv.Close()
				restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
				defer restore()

				_, err := LatestPrereleaseTag(context.Background(), "hexokit", HexokitGridPrereleaseMarker)
				if !errors.Is(err, ErrReleaseUnavailable) {
					t.Fatalf("err = %v, want ErrReleaseUnavailable", err)
				}
			})
		}
	})
}

func TestResolveRelease_HexokitGridAndStableIsolation(t *testing.T) {
	var apiHits, redirectHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/shllai/hexokit/releases":
			apiHits.Add(1)
			_ = json.NewEncoder(w).Encode([]githubReleaseRecord{
				{TagName: "v4.0.26", Prerelease: false},
				{TagName: "v4.1.0-grid.2", Prerelease: true},
				{TagName: "v4.1.0-grid.10", Prerelease: true},
			})
		case "/shllai/hexomux/releases/latest":
			redirectHits.Add(1)
			w.Header().Set("Location", srv.URL+"/shllai/hexomux/releases/tag/v0.1.3")
			w.WriteHeader(http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
	defer restore()

	for _, plat := range [][2]string{{"darwin", "arm64"}, {"darwin", "amd64"}, {"linux", "arm64"}, {"linux", "amd64"}} {
		t.Run(plat[0]+"/"+plat[1], func(t *testing.T) {
			restorePlat := SetPlatformForTest(plat[0], plat[1])
			defer restorePlat()

			rel, err := ResolveRelease(context.Background(), HexokitGridSpec())
			if err != nil {
				t.Fatalf("ResolveRelease(HexokitGridSpec) err = %v", err)
			}
			wantTar := fmt.Sprintf("hexokit-grid-4.1.0-grid.10-%s-%s.tar.gz", plat[0], plat[1])
			if rel.Tag != "v4.1.0-grid.10" || rel.Version != "4.1.0-grid.10" || rel.TarballName != wantTar {
				t.Errorf("resolved = %+v, want Tag=v4.1.0-grid.10 Version=4.1.0-grid.10 TarballName=%s", rel, wantTar)
			}
			wantChecksums := srv.URL + "/shllai/hexokit/releases/download/v4.1.0-grid.10/checksums.txt"
			if rel.ChecksumsURL != wantChecksums {
				t.Errorf("ChecksumsURL = %q, want %q", rel.ChecksumsURL, wantChecksums)
			}
		})
	}

	// Stable tools must continue using /releases/latest redirect (zero API quota).
	restorePlat := SetPlatformForTest("linux", "amd64")
	defer restorePlat()
	stableRel, err := ResolveRelease(context.Background(), HexomuxSpec())
	if err != nil {
		t.Fatalf("ResolveRelease(HexomuxSpec) err = %v", err)
	}
	if stableRel.Tag != "v0.1.3" || redirectHits.Load() != 1 {
		t.Errorf("stableRel=%+v redirectHits=%d", stableRel, redirectHits.Load())
	}
	if apiHits.Load() != 4 {
		t.Errorf("apiHits = %d, want 4 (only prerelease specs)", apiHits.Load())
	}
}

func TestVerifyAndInstall_HexokitGridAndStableCoexistence(t *testing.T) {
	tarBytes, hexDigest := buildTestTarGzBytes(t, []tarEntrySpec{
		{name: "hexokit-grid", body: "#!/bin/sh\necho hexokit-grid version v4.1.0-grid.10\n", mode: 0o755},
		{name: "xk-grid", typeflag: tar.TypeSymlink, linkname: "hexokit-grid"},
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/shllai/hexokit/releases":
			_ = json.NewEncoder(w).Encode([]githubReleaseRecord{
				{TagName: "v4.0.26", Prerelease: false},
				{TagName: "v4.1.0-grid.2", Prerelease: true},
				{TagName: "v4.1.0-grid.10", Prerelease: true},
			})
		case "/shllai/hexokit/releases/download/v4.1.0-grid.10/checksums.txt":
			fmt.Fprintf(w, "%s  hexokit-grid-4.1.0-grid.10-linux-amd64.tar.gz\n", hexDigest)
		case "/shllai/hexokit/releases/download/v4.1.0-grid.10/hexokit-grid-4.1.0-grid.10-linux-amd64.tar.gz":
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

	// Seed stable hexokit first alongside its symlinks to verify zero collision.
	stableStage, err := StagingDir(home, "hexokit")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stableStage, "hexokit"), []byte("stable-hexokit-4.0.26"), 0o755); err != nil {
		t.Fatal(err)
	}
	stableSymlinks := []SymlinkSpec{
		{LinkName: "hexokit", TargetBin: "hexokit"},
		{LinkName: "xk", TargetBin: "hexokit"},
		{LinkName: "rk", TargetBin: "hexokit"},
		{LinkName: "run-kit", TargetBin: "hexokit"},
	}
	if err := AtomicSwap(home, "hexokit", "4.0.26", stableStage, stableSymlinks); err != nil {
		t.Fatal(err)
	}

	// Seed prior canary 4.1.0-grid.2 to verify atomic upgrade and pruning.
	gridStage, err := StagingDir(home, HexokitGridBinaryName)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gridStage, HexokitGridBinaryName), []byte("grid-old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AtomicSwap(home, HexokitGridBinaryName, "4.1.0-grid.2", gridStage, HexokitGridSpec().Symlinks); err != nil {
		t.Fatal(err)
	}

	res := InstallAll(context.Background(), home, []InstallRequest{{Spec: HexokitGridSpec()}}, nil)
	if len(res) != 1 || res[0].Err != nil || res[0].Version != "4.1.0-grid.10" {
		t.Fatalf("InstallAll failed: %+v", res)
	}

	ver, ok := HexokitGridInstalled(home)
	if !ok || ver != "4.1.0-grid.10" {
		t.Fatalf("HexokitGridInstalled = (%q, %v), want (4.1.0-grid.10, true)", ver, ok)
	}
	if _, err := os.Stat(ToolVersionDir(home, HexokitGridBinaryName, "4.1.0-grid.2")); !os.IsNotExist(err) {
		t.Errorf("old canary version dir 4.1.0-grid.2 should be pruned")
	}

	// Verify canary symlinks and extracted xk-grid symlink.
	for _, name := range []string{HexokitGridBinaryName, HexokitGridAliasName} {
		target, err := os.Readlink(filepath.Join(BinDir(home), name))
		want := "../libexec/hexokit-grid/current/hexokit-grid"
		if err != nil || target != want {
			t.Errorf("bin/%s = (%q, %v), want %q", name, target, err, want)
		}
	}
	extractedAlias, err := os.Readlink(filepath.Join(ToolVersionDir(home, HexokitGridBinaryName, "4.1.0-grid.10"), "xk-grid"))
	if err != nil || extractedAlias != "hexokit-grid" {
		t.Errorf("extracted xk-grid symlink = (%q, %v), want hexokit-grid", extractedAlias, err)
	}

	// Verify stable hexokit and its symlinks remained untouched.
	if sVer, ok := InstalledVersion(home, "hexokit", "hexokit"); !ok || sVer != "4.0.26" {
		t.Errorf("stable hexokit InstalledVersion = (%q, %v), want (4.0.26, true)", sVer, ok)
	}
	for _, name := range []string{"hexokit", "xk", "rk", "run-kit"} {
		body, err := os.ReadFile(filepath.Join(BinDir(home), name))
		if err != nil || string(body) != "stable-hexokit-4.0.26" {
			t.Errorf("stable bin/%s altered: (%q, %v)", name, string(body), err)
		}
	}
}

func TestVerifyAndInstall_HexokitGridFailClosed(t *testing.T) {
	seedOld := func(t *testing.T, home string) {
		t.Helper()
		stage, err := StagingDir(home, HexokitGridBinaryName)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, HexokitGridBinaryName), []byte("grid-old"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := AtomicSwap(home, HexokitGridBinaryName, "4.1.0-grid.2", stage, HexokitGridSpec().Symlinks); err != nil {
			t.Fatal(err)
		}
	}
	assertUntouched := func(t *testing.T, home string) {
		t.Helper()
		if ver, ok := HexokitGridInstalled(home); !ok || ver != "4.1.0-grid.2" {
			t.Errorf("HexokitGridInstalled = (%q, %v), want (4.1.0-grid.2, true)", ver, ok)
		}
		got, err := os.ReadFile(filepath.Join(BinDir(home), HexokitGridBinaryName))
		if err != nil || string(got) != "grid-old" {
			t.Errorf("bin/hexokit-grid = (%q, %v), want grid-old", string(got), err)
		}
	}

	t.Run("checksum mismatch fails closed", func(t *testing.T) {
		tarBytes, _ := buildTestTarGzBytes(t, []tarEntrySpec{
			{name: "hexokit-grid", body: "grid-new", mode: 0o755},
		})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/checksums.txt":
				fmt.Fprintln(w, "0000000000000000000000000000000000000000000000000000000000000000  hexokit-grid-4.1.0-grid.10-linux-amd64.tar.gz")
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
		seedOld(t, home)

		_, err := VerifyAndInstall(context.Background(), home, HexokitGridSpec(), ResolvedRelease{
			Tool:         HexokitGridBinaryName,
			Repo:         HexokitGridRepo,
			Tag:          "v4.1.0-grid.10",
			Version:      "4.1.0-grid.10",
			TarballName:  "hexokit-grid-4.1.0-grid.10-linux-amd64.tar.gz",
			TarballURL:   srv.URL + "/tarball.tar.gz",
			ChecksumsURL: srv.URL + "/checksums.txt",
		})
		if !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
		assertUntouched(t, home)
	})

	t.Run("missing checksums fails closed", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()

		restore := SetTransportForTest(srv.URL, srv.Client(), noSleep)
		defer restore()

		home := t.TempDir()
		seedOld(t, home)

		_, err := VerifyAndInstall(context.Background(), home, HexokitGridSpec(), ResolvedRelease{
			Tool:          HexokitGridBinaryName,
			Repo:          HexokitGridRepo,
			Tag:           "v4.1.0-grid.10",
			Version:       "4.1.0-grid.10",
			TarballName:   "hexokit-grid-4.1.0-grid.10-linux-amd64.tar.gz",
			TarballURL:    srv.URL + "/tarball.tar.gz",
			ChecksumsURL:  srv.URL + "/checksums.txt",
			SHA256SUMSURL: srv.URL + "/SHA256SUMS",
		})
		if !errors.Is(err, ErrMissingDigest) {
			t.Fatalf("err = %v, want ErrMissingDigest", err)
		}
		assertUntouched(t, home)
	})
}

func TestHexokitGridInstalled_CompletenessCases(t *testing.T) {
	seed := func(t *testing.T) string {
		t.Helper()
		home := t.TempDir()
		stage, err := StagingDir(home, HexokitGridBinaryName)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, HexokitGridBinaryName), []byte("grid"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := AtomicSwap(home, HexokitGridBinaryName, "4.1.0-grid.2", stage, HexokitGridSpec().Symlinks); err != nil {
			t.Fatal(err)
		}
		return home
	}

	t.Run("complete", func(t *testing.T) {
		home := seed(t)
		ver, ok := HexokitGridInstalled(home)
		if !ok || ver != "4.1.0-grid.2" {
			t.Fatalf("got (%q, %v), want (4.1.0-grid.2, true)", ver, ok)
		}
	})

	t.Run("missing libexec binary", func(t *testing.T) {
		home := seed(t)
		if err := os.Remove(filepath.Join(ToolVersionDir(home, HexokitGridBinaryName, "4.1.0-grid.2"), HexokitGridBinaryName)); err != nil {
			t.Fatal(err)
		}
		if ver, ok := HexokitGridInstalled(home); ok || ver != "" {
			t.Fatalf("got (%q, %v), want ('', false)", ver, ok)
		}
	})

	t.Run("missing bin/hexokit-grid", func(t *testing.T) {
		home := seed(t)
		if err := os.Remove(filepath.Join(BinDir(home), HexokitGridBinaryName)); err != nil {
			t.Fatal(err)
		}
		if ver, ok := HexokitGridInstalled(home); ok || ver != "" {
			t.Fatalf("got (%q, %v), want ('', false)", ver, ok)
		}
	})

	t.Run("missing bin/xk-grid", func(t *testing.T) {
		home := seed(t)
		if err := os.Remove(filepath.Join(BinDir(home), HexokitGridAliasName)); err != nil {
			t.Fatal(err)
		}
		if ver, ok := HexokitGridInstalled(home); ok || ver != "" {
			t.Fatalf("got (%q, %v), want ('', false)", ver, ok)
		}
	})

	t.Run("absent", func(t *testing.T) {
		if ver, ok := HexokitGridInstalled(t.TempDir()); ok || ver != "" {
			t.Fatalf("got (%q, %v), want ('', false)", ver, ok)
		}
	})
}
