package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

// installKey is the key a fake builder's installed-map uses for a tool: its
// Formula for brew-managed tools, its Name for delegated (formula-less) tools.
func installKey(t Tool) string {
	if t.brewManaged() {
		return t.Formula
	}
	return t.Name
}

// versionFake constructs a fakeRunner that simulates per-tool installation and
// version output. For a tool whose installKey is absent from installedFormulas,
// the fake returns proc.ErrNotFound from `<tool> --version`, mirroring real
// exec.LookPath behavior when the binary is missing from PATH. The delegated
// (non-brew) hexokit-desktop entry has no formula: its simulated install state keys
// on its Name, and its probe (`hexokit desktop status`) answers with an `Installed:`
// line or the absent value.
func versionFake(installedFormulas map[string]bool, versions map[string]string) *fakeRunner {
	formulaByName := map[string]string{}
	var delegated *Tool
	for _, t := range Roster {
		if t.delegated() {
			t := t
			delegated = &t
		} else {
			formulaByName[t.Name] = installKey(t)
		}
	}
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		// Simulate ErrNotFound for tools whose key isn't installed.
		if key, ok := formulaByName[req.Name]; ok && !installedFormulas[key] {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if req.Name == releases.GmuxBinaryName && !installedFormulas[releases.GmuxBinaryName] {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if req.Name == releases.GriddBinaryName && !installedFormulas[releases.GriddBinaryName] {
			return proc.Result{Err: proc.ErrNotFound}
		}
		// Delegated probe: `hexokit desktop status`. rk itself stays on the simulated
		// PATH; the hexokit-desktop install state drives the `Installed:` line.
		if delegated != nil && req.Name == delegated.Probe.Argv[0] && strings.Join(req.Args, " ") == strings.Join(delegated.Probe.Argv[1:], " ") {
			if installedFormulas[delegated.Name] {
				return proc.Result{Stdout: []byte(delegated.Probe.LinePrefix + " v0.1.0\n")}
			}
			return proc.Result{Stdout: []byte(delegated.Probe.LinePrefix + " " + delegated.Probe.AbsentValue + "\n")}
		}
		// Match per-tool --version invocations: req.Name is the tool name,
		// args[0] is "--version".
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			if v, ok := versions[req.Name]; ok {
				return proc.Result{Stdout: []byte(v)}
			}
		}
		return proc.Result{}
	}}
}

func TestVersion_AllInstalled(t *testing.T) {
	t.Cleanup(releases.SetPlatformForTest("linux", "amd64"))
	home := t.TempDir()
	t.Setenv(releases.EnvShllHome, home)
	seedDirectInstall(t, home, releases.GridDesktopName, "0.2.0", map[string]string{
		releases.GridDesktopAppImageBin: "appimage",
	}, []releases.SymlinkSpec{{LinkName: releases.GridDesktopName, TargetBin: releases.GridDesktopAppImageBin}})

	installed := map[string]bool{}
	versions := map[string]string{}
	for _, tool := range Roster {
		installed[installKey(tool)] = true
		versions[tool.Name] = tool.Name + " v0.1.0\n"
	}
	installed[releases.GmuxBinaryName] = true
	versions[releases.GmuxBinaryName] = "gmux version v0.1.4\n"
	installed[releases.GriddBinaryName] = true
	versions[releases.GriddBinaryName] = "gridd version v0.2.0\n"
	installFakeRunner(t, versionFake(installed, versions))

	prevVer := version
	version = "v9.9.9"
	t.Cleanup(func() { version = prevVer })

	var stdout bytes.Buffer
	if err := runVersion(context.Background(), &stdout); err != nil {
		t.Fatalf("runVersion err = %v", err)
	}
	out := stdout.String()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	want := [][2]string{
		{"shll", "v9.9.9"},
		{"fab-kit", "v0.1.0"},
		{"gig", "v0.1.0"},
		{"wt", "v0.1.0"},
		{"idea", "v0.1.0"},
		{"tu", "v0.1.0"},
		{"hop", "v0.1.0"},
		{"hexokit-tmux", notInstalledLabel},
		{"gmux", "v0.1.4"},
		{"grid", "v0.1.0"},
		{"gridd", "v0.2.0"},
		{"grid-desktop", "v0.2.0"},
		{"hexokit", "v0.1.0"},
		{"hexokit-desktop", "v0.1.0"},
	}
	if len(lines) != len(want) {
		t.Fatalf("line count = %d, want %d. output:\n%s", len(lines), len(want), out)
	}
	for i, row := range want {
		// Exactly name + normalized version: no redundant `<tool> ` prefix.
		if got := strings.Join(strings.Fields(lines[i]), " "); got != row[0]+" "+row[1] {
			t.Errorf("line %d = %q, want %q %q", i, lines[i], row[0], row[1])
		}
	}
}

func TestVersion_SomeMissing(t *testing.T) {
	installed := map[string]bool{
		formulaPrefix + "hop": true,
		formulaPrefix + "wt":  true,
	}
	versions := map[string]string{
		"hop": "hop v0.1.0\n",
		"wt":  "wt v0.2.0\n",
	}
	installFakeRunner(t, versionFake(installed, versions))

	var stdout bytes.Buffer
	if err := runVersion(context.Background(), &stdout); err != nil {
		t.Fatalf("runVersion err = %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, notInstalledLabel) {
		t.Fatalf("expected %q somewhere in output, got:\n%s", notInstalledLabel, out)
	}
	// Idea is uninstalled — its row must say not installed.
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "idea") && !strings.Contains(line, notInstalledLabel) {
			t.Fatalf("idea row = %q, want %q", line, notInstalledLabel)
		}
	}
}

func TestVersion_LdflagsInjection(t *testing.T) {
	installFakeRunner(t, versionFake(nil, nil))
	prevVer := version
	version = "v1.2.3-test"
	t.Cleanup(func() { version = prevVer })

	var stdout bytes.Buffer
	if err := runVersion(context.Background(), &stdout); err != nil {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(stdout.String(), "v1.2.3-test") {
		t.Fatalf("output missing injected version, got:\n%s", stdout.String())
	}
}

func TestVersion_DefaultDev(t *testing.T) {
	installFakeRunner(t, versionFake(nil, nil))
	// Confirm `dev` is the default value of `version`. The package var starts
	// as "dev" — this test asserts that no init code clobbers it.
	if version != "dev" {
		t.Skipf("version was already overridden in this test run (= %q)", version)
	}
	var stdout bytes.Buffer
	if err := runVersion(context.Background(), &stdout); err != nil {
		t.Fatalf("err = %v", err)
	}
	first := strings.SplitN(stdout.String(), "\n", 2)[0]
	if !strings.Contains(first, "dev") {
		t.Fatalf("first row = %q, want to contain `dev`", first)
	}
}

func TestVersion_NoANSI(t *testing.T) {
	installed := map[string]bool{}
	versions := map[string]string{}
	for _, tool := range Roster {
		installed[installKey(tool)] = true
		versions[tool.Name] = tool.Name + " v0.1.0\n"
	}
	installFakeRunner(t, versionFake(installed, versions))
	var stdout bytes.Buffer
	if err := runVersion(context.Background(), &stdout); err != nil {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(stdout.String(), "\x1b[") {
		t.Fatalf("output contains ANSI escape, got:\n%s", stdout.String())
	}
}

func TestVersion_TimeoutHandling(t *testing.T) {
	// Simulate a hung tool by making the fake runner sleep past versionTimeout
	// when --version is invoked for hop. The captured-context (with timeout)
	// is honored by the fake — we manually return a deadline error.
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == brewBinary && len(req.Args) >= 4 && req.Args[0] == "list" {
			return proc.Result{} // installed
		}
		if req.Name == "hop" && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: context.DeadlineExceeded}
		}
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte(req.Name + " v0.1.0\n")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	start := time.Now()
	var stdout bytes.Buffer
	if err := runVersion(context.Background(), &stdout); err != nil {
		t.Fatalf("err = %v", err)
	}
	elapsed := time.Since(start)
	// Sanity: even though we simulate the timeout error, the test itself must
	// finish quickly — this also verifies we did not actually wait for the
	// real timeout in the synthetic fake.
	if elapsed > versionTimeout {
		t.Fatalf("test elapsed = %s, expected fast (fake returned immediately)", elapsed)
	}
	for _, line := range strings.Split(stdout.String(), "\n") {
		if strings.HasPrefix(line, "hop") && !strings.Contains(line, notInstalledLabel) {
			t.Fatalf("hop row = %q, want %q for timeout", line, notInstalledLabel)
		}
	}
}

// --- root --version flag: toolkit `version` standard conformance (5ys1) -------

// TestRootVersionFlag_VersionStandardConformance pins the producer-side
// contract of `shll --version` against the toolkit `version` standard
// (docs/site/standards/version.md, "Verifying conformance"): exit 0, version
// written to stdout on the first non-empty line, matching the published shape
// — the RECOMMENDED canonical `<tool> version vX.Y.Z` — with nothing on
// stderr and no banner above the version. Assertions reuse the repo's own
// normalizeVersion (versionTokenRE/versionPrefixRE) so the test pins "shll
// parses its own output", not a hand-rolled regex.
//
// Clauses 3-4 of the standard (respond within 2 seconds, no network I/O on
// the version path) carry no in-process assertion: the path is a purely
// local read of the ldflags-injected package var via cobra's built-in
// version flag — there is no subprocess or I/O seam to fake. Those clauses
// are structural; this test protects them indirectly by pinning that the
// single-line template output comes straight from root.Version.
func TestRootVersionFlag_VersionStandardConformance(t *testing.T) {
	cases := []struct {
		name          string // subtest name
		version       string // value wired into root.Version (main.go seam)
		wantFirstLine string // exact first non-empty stdout line
		wantParsed    string // normalizeVersion round-trip of the output
	}{
		// Release builds inject the v-prefixed git tag verbatim.
		{"stamped", "v1.2.3", "shll version v1.2.3", "v1.2.3"},
		// Unstamped builds keep the `dev` default — the first line still
		// satisfies the `<word> version <rest>` prefix shape (versionPrefixRE),
		// so dev builds stay parseable, not just release builds.
		{"dev_default", "dev", "shll version dev", "dev"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := newRootCmd()
			root.Version = tc.version // mirrors main.go: rootCmd.Version = version
			var stdout, stderr bytes.Buffer
			root.SetOut(&stdout)
			root.SetErr(&stderr)
			root.SetArgs([]string{"--version"})

			// Clause: MUST support --version and exit 0. A nil Execute error
			// maps to exit 0 through translateExit (main.go).
			if err := root.Execute(); err != nil {
				t.Fatalf("Execute(--version) err = %v, want nil (exit 0)", err)
			}

			// Clause: version token on the first non-empty line, no banner /
			// copyright / update-check line above it, in the RECOMMENDED
			// canonical shape `<tool> version vX.Y.Z`.
			firstLine := ""
			for _, line := range strings.Split(stdout.String(), "\n") {
				if trimmed := strings.TrimSpace(line); trimmed != "" {
					firstLine = trimmed
					break
				}
			}
			if firstLine != tc.wantFirstLine {
				t.Errorf("first non-empty line = %q, want %q", firstLine, tc.wantFirstLine)
			}

			// Clause: matches the published shape — shll's own parse
			// (versionTokenRE / versionPrefixRE via normalizeVersion) extracts
			// the version from the output.
			if got := normalizeVersion(stdout.String()); got != tc.wantParsed {
				t.Errorf("normalizeVersion(output) = %q, want %q", got, tc.wantParsed)
			}

			// Clause: the version is written to stdout (stdout is data);
			// nothing lands on stderr.
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}

// --- legacy-name PATH-probe fallback (rk→run-kit, change 9bak) ----------------

// hexokitTool returns the live hexokit roster entry (LegacyNames {"rk", "run-kit"}).
func hexokitTool(t *testing.T) Tool {
	t.Helper()
	for _, tool := range Roster {
		if tool.Name == "hexokit" {
			return tool
		}
	}
	t.Fatal("hexokit not found in Roster")
	return Tool{}
}

func TestProbeToolVersion_LegacyNameFallbackOnErrNotFound(t *testing.T) {
	// The primary `run-kit --version` is ErrNotFound (binary not on PATH under the
	// new name), but the legacy `rk` binary IS present → the fallback finds it and
	// returns its output. Display name stays run-kit (the caller uses tool.Name).
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if (req.Name == "hexokit" || req.Name == "xk") && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if req.Name == "rk" && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("rk v2.5.13\n")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	rk := hexokitTool(t)
	out, err := probeToolVersion(context.Background(), rk)
	if err != nil {
		t.Fatalf("probeToolVersion err = %v, want nil (legacy fallback should succeed)", err)
	}
	if !strings.Contains(string(out), "2.5.13") {
		t.Fatalf("probe output = %q, want the legacy `rk` binary's version", string(out))
	}
	// toolInstalled sees it installed; toolVersion normalizes it — both with the
	// run-kit display identity.
	if !toolInstalled(context.Background(), rk) {
		t.Error("toolInstalled = false, want true via the legacy fallback")
	}
	if got := toolVersion(context.Background(), rk); got != "v2.5.13" {
		t.Errorf("toolVersion = %q, want v2.5.13", got)
	}
}

func TestProbeToolVersion_NoFallbackOnNonErrNotFound(t *testing.T) {
	// A present-but-broken run-kit (`--version` exits non-zero — NOT ErrNotFound)
	// must NOT silently defer to the legacy `rk` binary. The primary error is
	// returned; `rk` is never probed.
	rkProbed := false
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == "hexokit" && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: errors.New("hexokit: boom")}
		}
		if req.Name == "rk" && len(req.Args) == 1 && req.Args[0] == "--version" {
			rkProbed = true
			return proc.Result{Stdout: []byte("rk v2.5.13\n")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	rk := hexokitTool(t)
	if _, err := probeToolVersion(context.Background(), rk); err == nil {
		t.Fatal("probeToolVersion err = nil, want the primary non-ErrNotFound error (no fallback)")
	}
	if rkProbed {
		t.Fatal("the legacy `rk` binary must NOT be probed on a non-ErrNotFound primary error")
	}
	if toolInstalled(context.Background(), rk) {
		t.Error("toolInstalled = true, want false (present-but-broken hexokit is not installed via fallback)")
	}
}

// --- delegated (non-brew) probe seam (hexokit-desktop) ----------------------------

// rkDesktopTool returns the live hexokit-desktop roster entry (the delegated,
// formula-less tool carrying the `hexokit desktop status` Probe spec).
func rkDesktopTool(t *testing.T) Tool {
	t.Helper()
	tool, ok := rosterTool("hexokit-desktop")
	if !ok {
		t.Fatal("hexokit-desktop not found in Roster")
	}
	return tool
}

// rkDesktopFake builds a fakeRunner whose `hexokit desktop status` answers with the
// given stdout and exit code.
func rkDesktopFake(t *testing.T, tool Tool, statusOut string, statusCode int) *fakeRunner {
	t.Helper()
	return &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == tool.Probe.Argv[0] && strings.Join(req.Args, " ") == strings.Join(tool.Probe.Argv[1:], " ") {
			return proc.Result{Stdout: []byte(statusOut), ExitCode: statusCode}
		}
		return proc.Result{}
	}}
}

func TestProbeToolVersion_DelegatedInstalled(t *testing.T) {
	tool := rkDesktopTool(t)
	installFakeRunner(t, rkDesktopFake(t, tool, "Run Kit Desktop\nInstalled: v1.2.3\nLatest: v1.2.3\n", 0))

	if !toolInstalled(context.Background(), tool) {
		t.Error("toolInstalled = false, want true (`Installed: v1.2.3`)")
	}
	if got := toolVersion(context.Background(), tool); got != "v1.2.3" {
		t.Errorf("toolVersion = %q, want v1.2.3 (parsed from the Installed: line)", got)
	}
}

func TestProbeToolVersion_DelegatedAbsent(t *testing.T) {
	tool := rkDesktopTool(t)
	installFakeRunner(t, rkDesktopFake(t, tool, "Installed: not installed\n", 0))

	if toolInstalled(context.Background(), tool) {
		t.Error("toolInstalled = true, want false (`Installed: not installed`)")
	}
	if got := toolVersion(context.Background(), tool); got != notInstalledLabel {
		t.Errorf("toolVersion = %q, want %q", got, notInstalledLabel)
	}
}

func TestProbeToolVersion_DelegatedRefusalIsNotInstalled(t *testing.T) {
	// An unsupported-platform refusal (non-zero exit + the errDesktopMacOnly
	// message) collapses to not-installed on the display surfaces — never a
	// crash, never a panic.
	tool := rkDesktopTool(t)
	installFakeRunner(t, rkDesktopFake(t, tool, "Error: rk desktop is macOS-only (the shell is packaged as a macOS .app)\n", 1))

	if toolInstalled(context.Background(), tool) {
		t.Error("toolInstalled = true, want false (platform refusal)")
	}
	if got := toolVersion(context.Background(), tool); got != notInstalledLabel {
		t.Errorf("toolVersion = %q, want %q", got, notInstalledLabel)
	}
}

func TestVersion_RkDesktopRow(t *testing.T) {
	// End-to-end through runVersion: the hexokit-desktop row reads its installed
	// version from the `hexokit desktop status` Installed: line, in roster position.
	tool := rkDesktopTool(t)
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == tool.Probe.Argv[0] && strings.Join(req.Args, " ") == strings.Join(tool.Probe.Argv[1:], " ") {
			return proc.Result{Stdout: []byte("Installed: v3.1.4\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})

	var stdout bytes.Buffer
	if err := runVersion(context.Background(), &stdout); err != nil {
		t.Fatalf("runVersion err = %v", err)
	}
	for _, line := range strings.Split(stdout.String(), "\n") {
		if strings.HasPrefix(line, "hexokit-desktop") && !strings.Contains(line, "v3.1.4") {
			t.Fatalf("hexokit-desktop row = %q, want to contain v3.1.4", line)
		}
	}
	if !strings.Contains(stdout.String(), "hexokit-desktop") {
		t.Fatalf("output missing the hexokit-desktop row, got:\n%s", stdout.String())
	}
}

// --- normalizeVersion unit tests ---------------------------------------------

func TestNormalizeVersion_NamePrefixedBare(t *testing.T) {
	got := normalizeVersion("fab-kit version 1.9.4\n")
	if got != "v1.9.4" {
		t.Fatalf("got %q, want %q", got, "v1.9.4")
	}
}

func TestNormalizeVersion_NamePrefixedV(t *testing.T) {
	got := normalizeVersion("hop version v0.1.5\n")
	if got != "v0.1.5" {
		t.Fatalf("got %q, want %q (no doubling)", got, "v0.1.5")
	}
}

func TestNormalizeVersion_Bare(t *testing.T) {
	got := normalizeVersion("0.4.10\n")
	if got != "v0.4.10" {
		t.Fatalf("got %q, want %q", got, "v0.4.10")
	}
}

func TestNormalizeVersion_BareDev(t *testing.T) {
	got := normalizeVersion("dev")
	if got != "dev" {
		t.Fatalf("got %q, want %q", got, "dev")
	}
}

func TestNormalizeVersion_NamePrefixedDev(t *testing.T) {
	got := normalizeVersion("shll version dev\n")
	if got != "dev" {
		t.Fatalf("got %q, want %q (prefix-strip)", got, "dev")
	}
}

func TestNormalizeVersion_Unparseable(t *testing.T) {
	got := normalizeVersion("some unparseable banner")
	if got != "some unparseable banner" {
		t.Fatalf("got %q, want raw passthrough", got)
	}
}

func TestNormalizeVersion_Empty(t *testing.T) {
	if got := normalizeVersion(""); got != "" {
		t.Fatalf("empty: got %q, want \"\"", got)
	}
	if got := normalizeVersion("\n\n  \n"); got != "" {
		t.Fatalf("whitespace-only: got %q, want \"\"", got)
	}
}

func TestNormalizeVersion_FirstLineOnly(t *testing.T) {
	got := normalizeVersion("MyTool — the swiss army knife\n0.4.10\n")
	if got != "MyTool — the swiss army knife" {
		t.Fatalf("got %q, want first line verbatim (line 2 must NOT be searched)", got)
	}
}

func TestNormalizeVersion_BlankLeadingLines(t *testing.T) {
	got := normalizeVersion("\n\nfab-kit version 1.9.4\n")
	if got != "v1.9.4" {
		t.Fatalf("got %q, want %q", got, "v1.9.4")
	}
}

func TestNormalizeVersion_PermissiveSemVer(t *testing.T) {
	if got := normalizeVersion("mytool version 1.2"); got != "v1.2" {
		t.Fatalf("2-component: got %q, want %q", got, "v1.2")
	}
	if got := normalizeVersion("mytool version 1.2.3-rc1+build.42"); got != "v1.2.3-rc1+build.42" {
		t.Fatalf("rich suffix: got %q, want %q", got, "v1.2.3-rc1+build.42")
	}
}

func TestNormalizeVersion_CaseInsensitiveVersionWord(t *testing.T) {
	// The version-token regex matches `1.0` first; the prefix-strip path is
	// not exercised here. This test confirms the version-token branch wins
	// when both could apply.
	got := normalizeVersion("MyTool Version 1.0")
	if got != "v1.0" {
		t.Fatalf("got %q, want %q", got, "v1.0")
	}
}

func TestNormalizeVersion_PrefixStripCase(t *testing.T) {
	// `dev` has no version-shaped token, so the prefix-strip fallback runs.
	// The literal word `Version` is capitalized — the regex MUST match it
	// case-insensitively.
	got := normalizeVersion("shll Version dev")
	if got != "dev" {
		t.Fatalf("got %q, want %q (case-insensitive prefix-strip)", got, "dev")
	}
}

// --- multi-name legacy chain (hexokit → rk → run-kit, change guq7) ------------

func TestProbeToolVersion_LegacyChainReachesRunKit(t *testing.T) {
	// Neither `hexokit` nor `rk` is on PATH, but `run-kit` is — the chain walks both
	// legacy names in order and reports run-kit's version under the hexokit identity.
	var probed []string
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			probed = append(probed, req.Name)
			if req.Name == "run-kit" {
				return proc.Result{Stdout: []byte("run-kit version v3.20.21\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	tool := hexokitTool(t)
	if got := toolVersion(context.Background(), tool); got != "v3.20.21" {
		t.Errorf("toolVersion = %q, want v3.20.21 via the run-kit legacy name", got)
	}
	if got := strings.Join(probed, ","); got != "hexokit,xk,rk,run-kit" {
		t.Errorf("probe order = %q, want hexokit,xk,rk,run-kit", got)
	}
}

func TestProbeToolVersion_AliasXkFallbackOnErrNotFound(t *testing.T) {
	var probed []string
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if len(req.Args) == 1 && req.Args[0] == "--version" {
			probed = append(probed, req.Name)
			if req.Name == "xk" {
				return proc.Result{Stdout: []byte("hexokit version v4.0.10\n")}
			}
			return proc.Result{Err: proc.ErrNotFound}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	tool := hexokitTool(t)
	if got := toolVersion(context.Background(), tool); got != "v4.0.10" {
		t.Errorf("toolVersion = %q, want v4.0.10 via the xk alias", got)
	}
	if got := strings.Join(probed, ","); got != "hexokit,xk" {
		t.Errorf("probe order = %q, want hexokit,xk", got)
	}
}

func TestProbeToolVersion_LegacyChainStopsAtBrokenIntermediate(t *testing.T) {
	// `hexokit` and `xk` are missing, `rk` is present-but-broken (non-ErrNotFound):
	// the chain stops at rk's error and never tries run-kit.
	hexokitProbed := false
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		if len(req.Args) != 1 || req.Args[0] != "--version" {
			return proc.Result{}
		}
		switch req.Name {
		case "hexokit", "xk":
			return proc.Result{Err: proc.ErrNotFound}
		case "rk":
			return proc.Result{Err: errors.New("rk: boom")}
		case "run-kit":
			hexokitProbed = true
			return proc.Result{Stdout: []byte("run-kit version v3.20.21\n")}
		}
		return proc.Result{}
	}}
	installFakeRunner(t, f)

	_, err := probeToolVersion(context.Background(), hexokitTool(t))
	if err == nil || errors.Is(err, proc.ErrNotFound) {
		t.Fatalf("probeToolVersion err = %v, want rk's non-ErrNotFound error", err)
	}
	if hexokitProbed {
		t.Fatal("run-kit must NOT be probed after a present-but-broken rk")
	}
}

func TestProbeToolVersion_AllNamesMissingIsErrNotFound(t *testing.T) {
	f := &fakeRunner{respond: func(req proc.Request) proc.Result {
		return proc.Result{Err: proc.ErrNotFound}
	}}
	installFakeRunner(t, f)

	if _, err := probeToolVersion(context.Background(), hexokitTool(t)); !errors.Is(err, proc.ErrNotFound) {
		t.Fatalf("probeToolVersion err = %v, want proc.ErrNotFound when every name is missing", err)
	}
}

func TestVersion_GmuxAndGridRowCases(t *testing.T) {
	cases := []struct {
		name string
		bin  string
		res  proc.Result
		want string
	}{
		{
			name: "conformant gmux version v0.1.4",
			bin:  releases.GmuxBinaryName,
			res:  proc.Result{Stdout: []byte("gmux version v0.1.4\n")},
			want: "v0.1.4",
		},
		{
			name: "missing gmux",
			bin:  releases.GmuxBinaryName,
			res:  proc.Result{Err: proc.ErrNotFound},
			want: notInstalledLabel,
		},
		{
			name: "gmux timeout",
			bin:  releases.GmuxBinaryName,
			res:  proc.Result{Err: context.DeadlineExceeded},
			want: notInstalledLabel,
		},
		{
			name: "gmux empty output",
			bin:  releases.GmuxBinaryName,
			res:  proc.Result{Stdout: []byte("  \n")},
			want: notInstalledLabel,
		},
		{
			name: "conformant grid version v0.1.0",
			bin:  releases.GridBinaryName,
			res:  proc.Result{Stdout: []byte("grid version v0.1.0\n")},
			want: "v0.1.0",
		},
		{
			name: "missing grid",
			bin:  releases.GridBinaryName,
			res:  proc.Result{Err: proc.ErrNotFound},
			want: notInstalledLabel,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
				if req.Name == tc.bin && len(req.Args) == 1 && req.Args[0] == "--version" {
					return tc.res
				}
				return proc.Result{Err: proc.ErrNotFound}
			}})

			var stdout bytes.Buffer
			if err := runVersion(context.Background(), &stdout); err != nil {
				t.Fatalf("runVersion err = %v", err)
			}
			var gotLine string
			for _, line := range strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n") {
				if strings.HasPrefix(line, tc.bin+" ") || strings.HasPrefix(line, tc.bin+"\t") {
					gotLine = line
					break
				}
			}
			if gotLine == "" || !strings.Contains(gotLine, tc.want) {
				t.Fatalf("%s line = %q, want to contain %q\nfull output:\n%s", tc.bin, gotLine, tc.want, stdout.String())
			}
			if strings.Contains(stdout.String(), "hexomux") || strings.Contains(stdout.String(), "hexokit-grid") {
				t.Errorf("version output must not contain legacy hexomux or hexokit-grid:\n%s", stdout.String())
			}
		})
	}
}

func TestVersion_GriddBrokenVsFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv(releases.EnvShllHome, home)
	seedDirectInstall(t, home, releases.GridBinaryName, "0.2.0", map[string]string{
		releases.GridBinaryName:  "grid-0.2.0",
		releases.GriddBinaryName: "gridd-0.2.0",
	}, releases.GridServerSpec().Symlinks)

	// 1. Broken `gridd` on PATH (non-ErrNotFound failure) -> reports `not installed` without falling back.
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == releases.GriddBinaryName && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Err: errors.New("exit status 1")}
		}
		if strings.HasSuffix(req.Name, "/"+releases.GriddBinaryName) {
			t.Errorf("broken PATH gridd must not fall back to %s", req.Name)
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})
	if got := griddVersion(context.Background(), home); got != notInstalledLabel {
		t.Errorf("broken gridd = %q, want %q", got, notInstalledLabel)
	}

	// 2. Missing from PATH (ErrNotFound) falls back to <home>/bin/gridd --version.
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if req.Name == releases.GriddBinaryName {
			return proc.Result{Err: proc.ErrNotFound}
		}
		if strings.HasSuffix(req.Name, "/bin/"+releases.GriddBinaryName) && len(req.Args) == 1 && req.Args[0] == "--version" {
			return proc.Result{Stdout: []byte("gridd version v0.2.0\n")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})
	if got := griddVersion(context.Background(), home); got != "v0.2.0" {
		t.Errorf("fallback gridd = %q, want v0.2.0", got)
	}

	// 3. Broken <home>/bin/gridd also reports not installed.
	installFakeRunner(t, &fakeRunner{respond: func(req proc.Request) proc.Result {
		if strings.HasSuffix(req.Name, "/bin/"+releases.GriddBinaryName) {
			return proc.Result{Err: errors.New("exit status 2")}
		}
		return proc.Result{Err: proc.ErrNotFound}
	}})
	if got := griddVersion(context.Background(), home); got != notInstalledLabel {
		t.Errorf("broken managed gridd = %q, want %q", got, notInstalledLabel)
	}
}

func TestVersion_HexokitTmuxRow(t *testing.T) {
	const systemTmux = "/usr/bin/tmux"
	tmuxRow := func(t *testing.T) string {
		t.Helper()
		var stdout bytes.Buffer
		if err := runVersion(context.Background(), &stdout); err != nil {
			t.Fatalf("runVersion err = %v", err)
		}
		for _, line := range strings.Split(stdout.String(), "\n") {
			if strings.HasPrefix(line, tmuxDisplayName) {
				return strings.Join(strings.Fields(line), " ")
			}
		}
		t.Fatalf("no %s row:\n%s", tmuxDisplayName, stdout.String())
		return ""
	}
	// Every tmux call must be a plain `-V`, which starts no server.
	fake := func(t *testing.T) *fakeRunner {
		return &fakeRunner{respond: func(req proc.Request) proc.Result {
			if filepath.Base(req.Name) != releases.TmuxBinaryName {
				return proc.Result{Err: proc.ErrNotFound}
			}
			if len(req.Args) != 1 || req.Args[0] != "-V" {
				t.Errorf("unexpected tmux call: %+v", req)
			}
			if req.Name == systemTmux {
				return proc.Result{Stdout: []byte("tmux 3.9\n")}
			}
			return proc.Result{Stdout: []byte("tmux 3.8a-hk8\n")}
		}}
	}

	t.Run("managed", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv(releases.EnvShllHome, home)
		seedDirectInstall(t, home, "tmux", "3.8a-hk8", map[string]string{"tmux": "tmux"}, releases.TmuxSpec().Symlinks)
		installTmuxPathFake(t, systemTmux)
		installFakeRunner(t, fake(t))
		if got, want := tmuxRow(t), tmuxDisplayName+" 3.8a-hk8"; got != want {
			t.Errorf("row = %q, want %q", got, want)
		}
	})
	for _, tc := range []struct{ name, sysPath string }{{"system only", systemTmux}, {"absent", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(releases.EnvShllHome, t.TempDir())
			installTmuxPathFake(t, tc.sysPath)
			installFakeRunner(t, fake(t))
			if got, want := tmuxRow(t), tmuxDisplayName+" "+notInstalledLabel; got != want {
				t.Errorf("row = %q, want %q", got, want)
			}
		})
	}
}
