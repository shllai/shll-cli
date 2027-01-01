package main

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

// previewOrder returns the labels of a dry-run preview's indented rows, in
// order, listing a repeated label (a tool's post-swap row) once.
func previewOrder(out string) []string {
	var labels []string
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, previewIndent) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) > 0 && !slices.Contains(labels, fields[0]) {
			labels = append(labels, fields[0])
		}
	}
	return labels
}

// nothingOnPathFake answers as a bare machine: only the delegated desktop probe
// succeeds (reporting absent).
func nothingOnPathFake() *fakeRunner {
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		if filepath.Base(req.Name) == hexokitToolName && len(req.Args) == 2 && req.Args[0] == "desktop" {
			return proc.Result{Stdout: []byte("Installed: not installed\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}}
}

func TestMutatingCommandsFollowToolkitOrder(t *testing.T) {
	// Toolkit order without the opt-in Grid profiles (headless skips grid-desktop).
	suite := []string{"fab-kit", "gig", "wt", "idea", "tu", "hop", "gmux", "grid", "hexokit-tmux", "hexokit", "hexokit-desktop"}
	suiteWithDesktop := []string{"fab-kit", "gig", "wt", "idea", "tu", "hop", "gmux", "grid", "grid-desktop", "hexokit-tmux", "hexokit", "hexokit-desktop"}

	t.Run("install preview", func(t *testing.T) {
		installTmuxPathFake(t, "")
		installFakeRunner(t, nothingOnPathFake())
		env, _ := installWiredEnvDir(t)
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, true, false, false, false, nil); err != nil {
			t.Fatalf("runInstall --dry-run err = %v, stderr: %s", err, stderr.String())
		}
		if got := previewOrder(stdout.String()); !slices.Equal(got, suite) {
			t.Errorf("install preview order = %v, want %v", got, suite)
		}
	})

	t.Run("install preview graphical includes grid-desktop in toolkit order", func(t *testing.T) {
		t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))
		installTmuxPathFake(t, "")
		installFakeRunner(t, nothingOnPathFake())
		baseEnv, _ := installWiredEnvDir(t)
		env := func(k string) string {
			if k == "DISPLAY" {
				return ":0"
			}
			return baseEnv(k)
		}
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, true, false, false, false, nil); err != nil {
			t.Fatalf("runInstall --dry-run err = %v, stderr: %s", err, stderr.String())
		}
		if got := previewOrder(stdout.String()); !slices.Equal(got, suiteWithDesktop) {
			t.Errorf("install preview order = %v, want %v\n%s", got, suiteWithDesktop, stdout.String())
		}
	})

	t.Run("update preview", func(t *testing.T) {
		assets := defaultDirectAssets()
		assets["shll"] = fakeAssetSpec{version: "0.9.0", files: map[string]string{"shll": "shll"}}
		startReleaseServer(t, assets, &fakeAssetSpec{version: testTmuxVersion, files: map[string]string{"tmux": "tmux"}}, "")
		installTmuxPathFake(t, "")
		installFakeRunner(t, nothingOnPathFake())
		env, _ := installWiredEnvDir(t)
		var stdout, stderr bytes.Buffer
		if err := runUpdate(context.Background(), env, &stdout, &stderr, true, nil); err != nil {
			t.Fatalf("runUpdate --dry-run err = %v, stderr: %s", err, stderr.String())
		}
		got := previewOrder(stdout.String())
		want := append([]string{"shll"}, suite...)
		if len(got) > 0 {
			got[0] = strings.TrimSuffix(got[0], " (self)")
		}
		if !slices.Equal(got, want) {
			t.Errorf("update preview order = %v, want %v\n%s", got, want, stdout.String())
		}
	})

	t.Run("update preview graphical includes grid-desktop in toolkit order", func(t *testing.T) {
		t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))
		mode := "v020"
		archives := map[string]gridFixtureArchive{
			"v020": makeCandidateGridArchive(t, "0.2.0", "grid-desktop-0.2.0-x86_64.AppImage"),
		}
		startGridProfileFixtureServer(t, &mode, archives, testGmuxVersion)
		installTmuxPathFake(t, "")
		installFakeRunner(t, nothingOnPathFake())
		baseEnv, _ := installWiredEnvDir(t)
		env := func(k string) string {
			if k == "DISPLAY" {
				return ":0"
			}
			return baseEnv(k)
		}
		var stdout, stderr bytes.Buffer
		_ = runUpdate(context.Background(), env, &stdout, &stderr, true, nil)
		got := previewOrder(stdout.String())
		want := []string{"gmux", "grid", "grid-desktop", "hexokit-desktop"}
		if !slices.Equal(got, want) {
			t.Errorf("graphical update preview order = %v, want %v\n%s", got, want, stdout.String())
		}
	})

	t.Run("targeted gridd puts gmux before grid", func(t *testing.T) {
		startReleaseServer(t, defaultDirectAssets(), nil, "")
		installFakeRunner(t, nothingOnPathFake())
		env, _ := installWiredEnvDir(t)
		var stdout, stderr bytes.Buffer
		_ = runUpdate(context.Background(), env, &stdout, &stderr, true, []string{"gridd", "fab-kit"})
		if got, want := previewOrder(stdout.String()), []string{"fab-kit", "gmux", "gridd"}; !slices.Equal(got, want) {
			t.Errorf("order = %v, want %v\n%s\n%s", got, want, stdout.String(), stderr.String())
		}
	})

	t.Run("uninstall preview is the reverse", func(t *testing.T) {
		t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))
		home := t.TempDir()
		t.Setenv(releases.EnvShllHome, home)
		for _, tool := range append(toolkitOrder(), shllSelf) {
			if tool.delegated() || tool.Name == griddToolName || tool.Name == gridDesktopToolName {
				continue
			}
			bin := tool.primaryBinary()
			seedDirectInstall(t, home, tool.Name, "1.0.0", map[string]string{bin: "x"}, []releases.SymlinkSpec{{LinkName: bin, TargetBin: bin}})
		}
		seedDirectInstall(t, home, releases.GridDesktopName, "1.0.0", map[string]string{releases.GridDesktopAppImageBin: "x"},
			[]releases.SymlinkSpec{{LinkName: releases.GridDesktopName, TargetBin: releases.GridDesktopAppImageBin}})
		installFakeRunner(t, nothingOnPathFake())
		var stdout, stderr bytes.Buffer
		if err := runUninstall(context.Background(), strings.NewReader(""), &stdout, &stderr, true, false, nil); err != nil {
			t.Fatalf("runUninstall --dry-run err = %v, stderr: %s", err, stderr.String())
		}
		want := []string{"hexokit", "hexokit-tmux", "grid-desktop", "grid", "gmux", "hop", "tu", "idea", "wt", "gig", "fab-kit", "shll"}
		var got []string
		for _, label := range previewOrder(stdout.String()) {
			if slices.Contains(want, label) {
				got = append(got, label)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("uninstall order = %v, want %v\n%s", got, want, stdout.String())
		}
	})
}

// A targeted hexokit major update pulls managed tmux in after the fact; it must
// still be listed before hexokit.
func TestUpdate_MajorCrossingListsTmuxBeforeHexokit(t *testing.T) {
	startReleaseServer(t, map[string]fakeAssetSpec{"hexokit": {version: "4.0.0", files: map[string]string{"hexokit": "hk"}}},
		&fakeAssetSpec{version: testTmuxVersion, files: map[string]string{"tmux": "tmux"}}, "")
	installTmuxPathFake(t, "")
	installFakeRunner(t, nothingOnPathFake())
	env, dir := installWiredEnvDir(t)
	seedDirectInstall(t, filepath.Join(dir, "shll-home"), "hexokit", "3.9.0", map[string]string{"hexokit": "hk"},
		[]releases.SymlinkSpec{{LinkName: "hexokit", TargetBin: "hexokit"}})

	var stdout, stderr bytes.Buffer
	if err := runUpdate(context.Background(), env, &stdout, &stderr, true, []string{"hexokit"}); err != nil {
		t.Fatalf("runUpdate --dry-run err = %v, stderr: %s", err, stderr.String())
	}
	if got, want := previewOrder(stdout.String()), []string{"hexokit-tmux", "hexokit"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v\n%s", got, want, stdout.String())
	}
}

func TestGridProfileRunsPutGmuxBeforeGrid(t *testing.T) {
	t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))
	installFakeRunner(t, nothingOnPathFake())

	t.Run("install gridd preview", func(t *testing.T) {
		env, _ := installWiredEnvDir(t)
		var stdout, stderr bytes.Buffer
		if err := runInstall(context.Background(), env, &stdout, &stderr, true, false, false, false, []string{"gridd"}); err != nil {
			t.Fatalf("install gridd --dry-run err = %v, stderr: %s", err, stderr.String())
		}
		if got, want := previewOrder(stdout.String()), []string{"gmux", "gridd"}; !slices.Equal(got, want) {
			t.Errorf("order = %v, want %v\n%s", got, want, stdout.String())
		}
	})

	t.Run("doctor gridd", func(t *testing.T) {
		env, _ := installWiredEnvDir(t)
		var stdout, stderr bytes.Buffer
		_ = runDoctorWithArgs(context.Background(), false, false, env, &stdout, &stderr, []string{"gridd"})
		var got []string
		for _, line := range strings.Split(stdout.String(), "\n") {
			if fields := strings.Fields(line); len(fields) > 1 && (fields[1] == markerOK || fields[1] == markerWarn || fields[1] == markerFail) {
				got = append(got, fields[0])
			}
		}
		if want := []string{"gmux", "grid", "gridd"}; !slices.Equal(got, want) {
			t.Errorf("order = %v, want %v\n%s", got, want, stdout.String())
		}
	})
}
