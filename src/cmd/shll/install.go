package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

const (
	installToolNamesRejected = "shll install: tool names are not accepted (except Grid profiles: grid, gridd, grid-desktop, grid --all) — run 'shll install' for the whole toolkit"
	allGridInstalledMsg      = "All requested Grid components already installed."
)

const gmuxPreviewRepo = "shllai/" + releases.GmuxRepo

const tmuxPreviewVersionPlaceholder = "<latest>"

func newInstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "install [grid|gridd|grid-desktop]",
		Short: "install every shll tool that isn't already installed (or a Grid profile)",
		Long: `Install every roster tool that isn't already installed, or install an
independent Grid profile.

With no arguments, shll install iterates the roster (` + "`fab-kit`, `gig`, `wt`, `idea`, `tu`, `hop`, `gmux`, `grid`, `grid-desktop`, `hexokit`, `hexokit-desktop`" + `),
and installs ` + "`hexokit-tmux`" + `, the custom ` + "`shllai/tmux`" + ` build (` + "`libexec/tmux/<ver>/`" + ` + ` + "`bin/tmux`" + `), unconditionally
(so HexoKit's ` + "`hexokit_features`" + ` extensions and standalone ` + "`gmux`" + ` (` + "`gmux`" + ` + ` + "`gmuxd`" + `) are active even when stock system
` + "`tmux >= 3.8`" + `, ` + "`gmux`" + `, or ` + "`grid`" + ` is already on PATH; Grid-managed pinned ` + "`gmux`" + ` + ` + "`gmuxd`" + ` pairs are preserved untouched). Direct CLI tools are downloaded in parallel from GitHub Releases,
SHA256-verified (fail closed), and atomically swapped into ` + "`${XDG_DATA_HOME:-$HOME/.local/share}/shll/`" + `
with zero Homebrew or sudo required.

Independent Grid profiles:
  shll install grid           standalone Grid CLI only (no gridd, gmux, or tmux)
  shll install gridd          headless Grid server (matched grid + gridd + code-bridge + gmux)
  shll install grid-desktop   packaged Grid desktop app (no local CLI, daemon, gmux, or tmux)
  shll install grid --all     full Grid workstation (grid + gridd + gmux + grid-desktop)

grid-desktop is installed on macOS (/Applications/Grid.app) and graphical Linux
(AppImage), and hexokit-desktop delegates to ` + "`hexokit desktop install`" + `; both are
skipped cleanly with a note on unsupported platforms or headless Linux hosts
(no DISPLAY / WAYLAND_DISPLAY).

Tools that are already installed are skipped silently — the command is idempotent
and safe to re-run.

After the install outcome, shll install also wires the machine automatically:
` + "`shll setup shell`" + ` (rc-file integration) and ` + "`shll setup agent --yes`" + `.
Opt out with ` + "`--no-shell-setup`" + ` and/or ` + "`--no-agent-setup`" + `. Neither step runs under
` + "`--dry-run`" + `. After a fresh wire, restart your shell or run: exec $SHELL.

shll install does NOT upgrade already-installed tools. Use ` + "`shll update`" + `
for that.`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dryRun, _ := cmd.Flags().GetBool(dryRunFlag)
			noTrust, _ := cmd.Flags().GetBool(noTrustFlag)
			noShellSetup, _ := cmd.Flags().GetBool(noShellSetupFlag)
			noAgentSetup, _ := cmd.Flags().GetBool(noAgentSetupFlag)
			all, _ := cmd.Flags().GetBool(allFlag)
			return runInstallWithOptions(cmd.Context(), os.Getenv, cmd.OutOrStdout(), cmd.ErrOrStderr(), installOptions{
				dryRun:       dryRun,
				noTrust:      noTrust,
				noShellSetup: noShellSetup,
				noAgentSetup: noAgentSetup,
				all:          all,
			}, args)
		},
	}
	cmd.Flags().Bool(dryRunFlag, false, dryRunFlagUsage)
	cmd.Flags().Bool(noTrustFlag, false, noTrustFlagUsage)
	cmd.Flags().Bool(noShellSetupFlag, false, noShellSetupFlagUsage)
	cmd.Flags().Bool(noAgentSetupFlag, false, noAgentSetupFlagUsage)
	cmd.Flags().Bool(allFlag, false, allFlagUsage)
	return cmd
}

type installOptions struct {
	dryRun       bool
	noTrust      bool
	noShellSetup bool
	noAgentSetup bool
	all          bool
}

// noTrustFlag is retained as a compatibility no-op (direct downloads verify
// SHA256 digests instead of running Homebrew trust).
const noTrustFlag = "no-trust"

// noTrustFlagUsage is the cobra usage string for --no-trust.
const noTrustFlagUsage = "accepted for compatibility; has no effect (direct downloads verify SHA256 digests)"

// noShellSetupFlag is the bool flag on `shll install` that opts out of the automatic
// shell-setup step at the end of install.
const noShellSetupFlag = "no-shell-setup"

// noShellSetupFlagUsage is the cobra usage string for --no-shell-setup.
const noShellSetupFlagUsage = "skip the automatic shell-setup step at the end of install (wire your rc file yourself)"

// noAgentSetupFlag is the bool flag on `shll install` that opts out of the automatic
// agent-setup step at the end of install.
const noAgentSetupFlag = "no-agent-setup"

// noAgentSetupFlagUsage is the cobra usage string for --no-agent-setup.
const noAgentSetupFlagUsage = "skip the automatic agent-setup step at the end of install (wire agent harnesses yourself)"

// runInstall is the default-options implementation seam for `shll install`.
func runInstall(ctx context.Context, env func(string) string, stdout, stderr io.Writer, dryRun, noTrust, noShellSetup, noAgentSetup bool, args []string) error {
	return runInstallWithOptions(ctx, env, stdout, stderr, installOptions{
		dryRun:       dryRun,
		noTrust:      noTrust,
		noShellSetup: noShellSetup,
		noAgentSetup: noAgentSetup,
	}, args)
}

func runInstallWithOptions(ctx context.Context, env func(string) string, stdout, stderr io.Writer, opts installOptions, args []string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	_ = opts.noTrust // accepted compatibility no-op

	sel, err := parseGridProfileArgs("install", opts.all, args)
	if err != nil {
		var ec *errExitCode
		if errors.As(err, &ec) {
			return err
		}
		fmt.Fprintln(stderr, installToolNamesRejected)
		return errSilent
	}

	home, err := releases.ManagedHomeWithEnv(env)
	if err != nil {
		fmt.Fprintf(stderr, "shll install: %v\n", err)
		return errSilent
	}

	if sel.active {
		return runGridProfileInstall(ctx, env, home, stdout, stderr, opts, sel)
	}

	fmt.Fprintln(stdout, shllSelfInstallNote)

	griddRequired := releases.GriddLinkPresent(home)

	var directMissing []Tool
	var delegatedMissing []Tool
	var skipNotes []string
	hexokitMissing := false
	needGridDesktop := false

	for _, t := range suiteTools() {
		if t.Name == gridDesktopToolName {
			deskSt := probeGridDesktopStatus(env, home)
			if !deskSt.Installed {
				if deskSt.RefusalNote != "" {
					skipNotes = append(skipNotes, fmt.Sprintf(delegatedSkipRefusalFmt, gridDesktopToolName, deskSt.RefusalNote))
				} else {
					needGridDesktop = true
				}
			}
			continue
		}
		if t.delegated() {
			probe := delegatedInstallStateForHome(ctx, home, t)
			switch probe.state {
			case installAbsent:
				delegatedMissing = append(delegatedMissing, t)
			case installUnprobed:
				if hexokitMissing {
					// hexokit will be installed in the direct phase; re-probe after it lands.
					delegatedMissing = append(delegatedMissing, t)
				} else {
					skipNotes = append(skipNotes, probe.note)
				}
			case installRefused:
				skipNotes = append(skipNotes, probe.note)
			}
			continue
		}
		if t.Name == gmuxToolName {
			gmuxSt := probeGmuxStatusWithEnv(ctx, env, home)
			if gmuxSt.GridManaged && !gmuxSt.Managed {
				skipNotes = append(skipNotes, fmt.Sprintf(gmuxGridManagedSkipFmt, gmuxSt.BinPath, gmuxSt.GridManagedReason))
				continue
			}
			if !gmuxSt.Managed {
				directMissing = append(directMissing, t)
			}
			continue
		}
		if needsDirectInstall(ctx, env, home, t, griddRequired) {
			directMissing = append(directMissing, t)
			if t.Name == hexokitToolName {
				hexokitMissing = true
			}
		}
	}

	for _, note := range skipNotes {
		fmt.Fprintln(stdout, note)
	}

	if len(directMissing) == 0 && !needGridDesktop && len(delegatedMissing) == 0 {
		fmt.Fprintln(stdout, allInstalledMsg)
		if !opts.dryRun {
			runPostInstallSetup(ctx, env, stdout, stderr, colorEnabled(stdout), opts.noShellSetup, opts.noAgentSetup)
		}
		return nil
	}

	if opts.dryRun {
		rows := installDirectPreviewRows(directMissing, delegatedMissing, needGridDesktop)
		printInstallPreview(stdout, rows)
		return nil
	}

	color := colorEnabled(stdout)
	start := nowFunc()

	progress := newProgressReporter(stderr, env)
	defer progress.remove()

	reqs := make([]releases.InstallRequest, 0, len(directMissing))
	for _, t := range directMissing {
		reqs = append(reqs, releases.InstallRequest{Spec: installSpec(t, griddRequired)})
	}

	total := len(reqs) + len(delegatedMissing)
	if needGridDesktop {
		total++
	}
	succeeded, anyFailed := runDirectInstallBatch(ctx, home, reqs, total, progress, stdout, stderr, color)

	pos := len(reqs)
	if needGridDesktop {
		pos++
		if installGridDesktopStep(ctx, env, home, pos, total, progress, stdout, stderr, color) {
			succeeded++
		} else {
			anyFailed = true
		}
	}
	for _, t := range delegatedMissing {
		probe := delegatedInstallStateForHome(ctx, home, t)
		if probe.state != installAbsent {
			if pos > 0 {
				fmt.Fprintln(stdout)
			}
			fmt.Fprintln(stdout, probe.note)
			total--
			continue
		}
		pos++
		if pos > 1 {
			fmt.Fprintln(stdout)
		}
		printToolHeader(stdout, t.label(), pos, total, color)
		progress.set((pos - 1) * 100 / max(total, 1))
		argv := resolveDelegatedArgv(home, t.Install)
		code, runErr := runStreamedChild(ctx, stdout, stderr, argv...)
		if runErr != nil {
			fmt.Fprintf(stderr, "shll install: %s: %v\n", t.Name, runErr)
		}
		if runErr != nil || code != 0 {
			anyFailed = true
			progress.errorState(pos * 100 / max(total, 1))
			continue
		}
		succeeded++
	}

	if total > 0 {
		if anyFailed {
			progress.errorState(100)
		} else {
			progress.set(100)
		}
		fmt.Fprintln(stdout)
		printSummaryTail(stdout, succeeded, total, nowFunc().Sub(start), color)
	}

	runPostInstallSetup(ctx, env, stdout, stderr, color, opts.noShellSetup, opts.noAgentSetup)

	if anyFailed {
		return errSilent
	}
	return nil
}

// needsDirectInstall reports whether a directly downloaded suite tool is
// missing. Managed tmux and standalone gmux are required even when a system one
// exists (Grid-managed pinned gmux pairs are preserved untouched).
func needsDirectInstall(ctx context.Context, env func(string) string, home string, t Tool, griddRequired bool) bool {
	switch t.Name {
	case tmuxTool.Name:
		return !probeTmuxStatus(ctx, home).Managed
	case gmuxToolName:
		st := probeGmuxStatusWithEnv(ctx, env, home)
		return !st.Managed && !st.GridManaged
	case gridToolName:
		st := probeGridStatus(ctx, home)
		return !st.Managed || (griddRequired && !st.GriddManaged)
	default:
		return t.directManaged() && !isDirectToolInstalled(ctx, home, t)
	}
}

// installSpec is the release spec `shll install` downloads for a suite tool.
func installSpec(t Tool, griddRequired bool) releases.ToolSpec {
	switch t.Name {
	case tmuxTool.Name:
		return releases.TmuxSpec()
	case gmuxToolName:
		return releases.GmuxSpec()
	case gridToolName:
		return releases.GridAutoSpec(griddRequired)
	default:
		return t.releaseSpec()
	}
}

func runGridProfileInstall(ctx context.Context, env func(string) string, home string, stdout, stderr io.Writer, opts installOptions, sel gridProfileSelection) error {
	var reqs []releases.InstallRequest
	var preview []previewRow
	needLinkGridd := false
	needDesktop := false

	if sel.gridd {
		gmuxSt := probeGmuxStatusWithEnv(ctx, env, home)
		if gmuxSt.GridManaged && !gmuxSt.Managed {
			fmt.Fprintf(stdout, gmuxGridManagedSkipFmt+"\n", gmuxSt.BinPath, gmuxSt.GridManagedReason)
		} else if !gmuxSt.Managed {
			reqs = append(reqs, releases.InstallRequest{Spec: releases.GmuxSpec()})
			preview = append(preview, previewRow{
				label: releases.GmuxBinaryName,
				cmd:   fmt.Sprintf("download %s (%s)", releases.PlatformVersionTarball(releases.GmuxTarballPattern, tmuxPreviewVersionPlaceholder), gmuxPreviewRepo),
			})
		}
	}

	requireGridd := sel.gridd || releases.GriddLinkPresent(home)
	if sel.grid || sel.gridd {
		gridSt := probeGridStatus(ctx, home)
		if requireGridd {
			if gridSt.Managed && !gridSt.GriddManaged {
				griddLibPath := filepath.Join(releases.ToolVersionDir(home, releases.GridBinaryName, gridSt.ManagedVersion), releases.GriddBinaryName)
				if info, err := os.Stat(griddLibPath); err == nil && info.Mode().IsRegular() {
					needLinkGridd = true
					preview = append(preview, previewRow{
						label: griddToolName,
						cmd:   "link bin/gridd -> ../libexec/grid/current/gridd",
					})
				} else {
					reqs = append(reqs, releases.InstallRequest{Spec: releases.GridServerSpec()})
					preview = append(preview, previewRow{
						label: griddToolName,
						cmd:   fmt.Sprintf("download %s (shllai/%s)", releases.PlatformVersionTarball(releases.GridTarballPattern, tmuxPreviewVersionPlaceholder), releases.GridRepo),
					})
				}
			} else if !gridSt.Managed {
				reqs = append(reqs, releases.InstallRequest{Spec: releases.GridServerSpec()})
				label := gridToolName
				if sel.gridd {
					label = griddToolName
				}
				preview = append(preview, previewRow{
					label: label,
					cmd:   fmt.Sprintf("download %s (shllai/%s)", releases.PlatformVersionTarball(releases.GridTarballPattern, tmuxPreviewVersionPlaceholder), releases.GridRepo),
				})
			}
		} else if !gridSt.Managed {
			reqs = append(reqs, releases.InstallRequest{Spec: releases.GridClientSpec()})
			preview = append(preview, previewRow{
				label: gridToolName,
				cmd:   fmt.Sprintf("download %s (shllai/%s)", releases.PlatformVersionTarball(releases.GridTarballPattern, tmuxPreviewVersionPlaceholder), releases.GridRepo),
			})
		}
	}

	if sel.gridDesktop {
		deskSt := probeGridDesktopStatus(env, home)
		if !deskSt.Installed {
			if prereqErr := releases.CheckGridDesktopPrereq(env); prereqErr != nil {
				if sel.all && errors.Is(prereqErr, releases.ErrDesktopHeadlessLinux) {
					fmt.Fprintf(stdout, delegatedSkipRefusalFmt+"\n", gridDesktopToolName, prereqErr)
				} else {
					fmt.Fprintf(stderr, "shll install: %s: %v\n", gridDesktopToolName, prereqErr)
					return errSilent
				}
			} else {
				needDesktop = true
				preview = append(preview, previewRow{
					label: gridDesktopToolName,
					cmd:   fmt.Sprintf("download grid-desktop (shllai/%s)", releases.GridRepo),
				})
			}
		}
	}

	total := len(reqs)
	if needLinkGridd {
		total++
	}
	if needDesktop {
		total++
	}

	if total == 0 {
		fmt.Fprintln(stdout, allGridInstalledMsg)
		if !opts.dryRun {
			runGridProfilePostSetup(ctx, env, home, stdout, stderr, opts, sel)
		}
		return nil
	}

	if opts.dryRun {
		printInstallPreview(stdout, preview)
		return nil
	}

	color := colorEnabled(stdout)
	start := nowFunc()
	progress := newProgressReporter(stderr, env)
	defer progress.remove()

	succeeded := 0
	anyFailed := false
	pos := 0

	if len(reqs) > 0 {
		batchOK, batchFail := runDirectInstallBatchOffset(ctx, home, reqs, pos, total, progress, stdout, stderr, color)
		succeeded += batchOK
		if batchFail {
			anyFailed = true
		}
		pos += len(reqs)
	}

	if needLinkGridd {
		pos++
		if pos > 1 {
			fmt.Fprintln(stdout)
		}
		printToolHeader(stdout, griddToolName, pos, total, color)
		progress.set((pos - 1) * 100 / max(total, 1))
		if err := releases.LinkGriddAtCurrent(home); err != nil {
			anyFailed = true
			fmt.Fprintf(stderr, "shll install: %s: %v\n", griddToolName, err)
			progress.errorState(pos * 100 / max(total, 1))
		} else {
			succeeded++
			ver, _ := releases.GriddInstalled(home)
			fmt.Fprintf(stdout, "installed %s %s\n", griddToolName, ver)
			progress.set(pos * 100 / max(total, 1))
		}
	}

	if needDesktop {
		pos++
		if installGridDesktopStep(ctx, env, home, pos, total, progress, stdout, stderr, color) {
			succeeded++
		} else {
			anyFailed = true
		}
	}

	if total > 0 {
		if anyFailed {
			progress.errorState(100)
		} else {
			progress.set(100)
		}
		fmt.Fprintln(stdout)
		printSummaryTail(stdout, succeeded, total, nowFunc().Sub(start), color)
	}

	runGridProfilePostSetup(ctx, env, home, stdout, stderr, opts, sel)

	if anyFailed {
		return errSilent
	}
	return nil
}

func installGridDesktopStep(ctx context.Context, env func(string) string, home string, pos, total int, progress *progressReporter, stdout, stderr io.Writer, color bool) bool {
	if pos > 1 {
		fmt.Fprintln(stdout)
	}
	printToolHeader(stdout, gridDesktopToolName, pos, total, color)
	progress.set((pos - 1) * 100 / max(total, 1))
	res, deskErr := releases.InstallGridDesktop(ctx, env, home, releases.ResolvedDesktopRelease{})
	if deskErr != nil {
		fmt.Fprintf(stderr, "shll install: %s: %v\n", gridDesktopToolName, deskErr)
		progress.errorState(pos * 100 / max(total, 1))
		return false
	}
	fmt.Fprintf(stdout, "installed %s %s\n", gridDesktopToolName, res.Version)
	return true
}

func runGridProfilePostSetup(ctx context.Context, env func(string) string, home string, stdout, stderr io.Writer, opts installOptions, sel gridProfileSelection) {
	hasCLIBins := sel.grid || sel.gridd || isUnderDir(releases.GridDesktopPath(home), home)
	placed, _ := agentSkillPlacementState(env)
	hkTool, _ := rosterTool(hexokitToolName)
	hkPresent := isDirectToolInstalled(ctx, home, hkTool)
	agentRelevant := (sel.grid || sel.gridd) && (placed || hkPresent)

	if !hasCLIBins && !agentRelevant {
		return
	}
	runPostInstallSetupWithScope(ctx, env, stdout, stderr, colorEnabled(stdout), !hasCLIBins || opts.noShellSetup, opts.noAgentSetup, hasCLIBins, agentRelevant)
}

func runDirectInstallBatchOffset(ctx context.Context, home string, reqs []releases.InstallRequest, offset, total int, progress *progressReporter, stdout, stderr io.Writer, color bool) (succeeded int, anyFailed bool) {
	if len(reqs) == 0 {
		return 0, false
	}
	completed := offset
	var progMu sync.Mutex

	progress.set(completed * 100 / max(total, 1))
	results := releases.InstallAll(ctx, home, reqs, func(ev releases.InstallEvent) {
		if ev.Stage != "installed" && ev.Stage != "failed" {
			return
		}
		progMu.Lock()
		completed++
		pct := completed * 100 / max(total, 1)
		if ev.Stage == "failed" {
			progress.errorState(pct)
		} else {
			progress.set(pct)
		}
		progMu.Unlock()
	})

	for i, res := range results {
		pos := offset + i + 1
		if pos > 1 {
			fmt.Fprintln(stdout)
		}
		name := toolLabel(res.Name)
		printToolHeader(stdout, name, pos, total, color)
		if res.Err != nil {
			anyFailed = true
			fmt.Fprintf(stderr, "shll install: %s: %v\n", name, res.Err)
			continue
		}
		succeeded++
		fmt.Fprintf(stdout, "installed %s %s\n", name, res.Version)
	}
	return succeeded, anyFailed
}

func runDirectInstallBatch(ctx context.Context, home string, reqs []releases.InstallRequest, total int, progress *progressReporter, stdout, stderr io.Writer, color bool) (succeeded int, anyFailed bool) {
	return runDirectInstallBatchOffset(ctx, home, reqs, 0, total, progress, stdout, stderr, color)
}

func installDirectPreviewRows(directMissing, delegatedMissing []Tool, needGridDesktop bool) []previewRow {
	directMap := make(map[string]Tool, len(directMissing))
	for _, t := range directMissing {
		directMap[t.Name] = t
	}
	delegatedMap := make(map[string]Tool, len(delegatedMissing))
	for _, t := range delegatedMissing {
		delegatedMap[t.Name] = t
	}
	var rows []previewRow
	for _, t := range suiteTools() {
		if dt, ok := directMap[t.Name]; ok {
			cmd := "download " + releases.PlatformTarball(dt.Tarball)
			if strings.Contains(dt.Tarball, "{version}") {
				cmd = fmt.Sprintf("download %s (shllai/%s)", releases.PlatformVersionTarball(dt.Tarball, tmuxPreviewVersionPlaceholder), dt.Repo)
			}
			rows = append(rows, previewRow{
				label: dt.label(),
				cmd:   cmd,
			})
			continue
		}
		if t.Name == gridDesktopToolName && needGridDesktop {
			rows = append(rows, previewRow{
				label: gridDesktopToolName,
				cmd:   fmt.Sprintf("download grid-desktop (shllai/%s)", releases.GridRepo),
			})
			continue
		}
		if del, ok := delegatedMap[t.Name]; ok {
			rows = append(rows, previewRow{
				label: del.Name,
				cmd:   argvString(del.Install...),
			})
		}
	}
	return rows
}

// resolveDelegatedArgv prefers <home>/bin/<argv[0]> when that binary exists on
// disk (e.g. just installed in the direct phase when PATH hasn't been updated).
func resolveDelegatedArgv(home string, argv []string) []string {
	if len(argv) == 0 {
		return nil
	}
	out := append([]string(nil), argv...)
	if home != "" {
		candidate := filepath.Join(releases.BinDir(home), out[0])
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			out[0] = candidate
		}
	}
	return out
}

func delegatedInstallStateForHome(ctx context.Context, home string, t Tool) installProbe {
	argv := resolveDelegatedArgv(home, t.Probe.Argv)
	stdout, stderr, code, err := proc.RunCaptured(ctx, argv[0], argv[1:]...)
	if err != nil {
		return installProbe{state: installUnprobed, note: fmt.Sprintf(delegatedSkipPrereqFmt, t.Name, err)}
	}
	if code != 0 {
		detail := string(firstLine(stderr, stdout))
		if isDesktopRefusal(stderr) || isDesktopRefusal(stdout) {
			return installProbe{state: installRefused, note: fmt.Sprintf(delegatedSkipRefusalFmt, t.Name, detail)}
		}
		return installProbe{state: installUnprobed, note: fmt.Sprintf(delegatedSkipPrereqFmt, t.Name, detail)}
	}
	if version, installed := parseProbeStatusLine(string(stdout), t.Probe); installed {
		return installProbe{state: installPresent, version: normalizeVersion(version)}
	}
	return installProbe{state: installAbsent}
}

type installState int

const (
	installAbsent installState = iota
	installPresent
	installRefused
	installUnprobed
)

type installProbe struct {
	state   installState
	version string
	note    string
}

func installArgv(t Tool) []string {
	if t.brewManaged() {
		return []string{brewBinary, "install", t.Formula}
	}
	return t.Install
}

// firstLine returns the first non-empty line of the first non-empty byte slice.
func firstLine(blobs ...[]byte) []byte {
	for _, b := range blobs {
		for _, line := range strings.Split(string(b), "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				return []byte(trimmed)
			}
		}
	}
	return nil
}

const delegatedSkipRefusalFmt = "note: %s skipped — %s"
const delegatedSkipPrereqFmt = "note: %s skipped — prerequisite unavailable (%s)"
const allInstalledMsg = "All shll tools already installed."
const shllSelfInstallNote = "shll — already present / self-managed"

const (
	nextStepsHeader      = "Next steps:"
	shellSetupNudgeFmt   = "  %s shll setup shell    # wire shell integration into your rc file, then: exec $SHELL"
	agentSetupNudgeFmt   = "  %s shll setup agent    # optional, once per machine — wire agent harnesses (toolkit context + HexoKit dashboard hooks)"
	execShellReminderFmt = "  %s exec $SHELL         # load the just-wired shll integration into your current shell (or open a new terminal)"
)

const (
	shellSetupAutoRunWarn = "shll install: automatic shell setup failed (continuing)"
	agentSetupAutoRunWarn = "shll install: automatic agent setup failed (continuing)"
)

func runPostInstallSetup(ctx context.Context, env func(string) string, stdout, stderr io.Writer, color, noShellSetup, noAgentSetup bool) {
	runPostInstallSetupWithScope(ctx, env, stdout, stderr, color, noShellSetup, noAgentSetup, true, true)
}

func runPostInstallSetupWithScope(ctx context.Context, env func(string) string, stdout, stderr io.Writer, color, noShellSetup, noAgentSetup, shellRelevant, agentRelevant bool) {
	glyph := arrow(color)
	var lines []string

	// Step 1: shell wiring.
	if shellRelevant {
		w := resolveWiringFact(env)
		shellGateOpen := w.shellResolved && !w.corrupt && !w.wired
		switch {
		case noShellSetup:
			if shellGateOpen {
				lines = append(lines, fmt.Sprintf(shellSetupNudgeFmt, glyph))
			}
		case !w.shellResolved:
			fmt.Fprintf(stderr, updateShellSetupUnresolvedFmt+"\n", w.rawShell)
			if home, err := releases.ManagedHomeWithEnv(env); err == nil {
				lines = append(lines, fmt.Sprintf(updateExportPathHintFmt, glyph, releases.BinDir(home)))
			}
			lines = append(lines, fmt.Sprintf(shellSetupNudgeFmt, glyph))
		case w.corrupt:
			fmt.Fprintf(stderr, updateShellSetupCorruptFmt+"\n", w.rcPath)
			lines = append(lines, fmt.Sprintf(shellSetupNudgeFmt, glyph))
		case w.wired:
		default:
			shell, err := resolveShell(nil, env)
			if err == nil {
				err = runShellSetupDefaultWithEnv(env, shell, resolveRcFile(shell, env), false, stdout, stderr)
			}
			if err != nil {
				var ec *errExitCode
				if errors.As(err, &ec) && ec.msg != "" {
					fmt.Fprintln(stderr, ec.msg)
				}
				fmt.Fprintln(stderr, shellSetupAutoRunWarn)
				lines = append(lines, fmt.Sprintf(shellSetupNudgeFmt, glyph))
			} else {
				lines = append(lines, fmt.Sprintf(execShellReminderFmt, glyph))
			}
		}
	}

	// Step 2: agent wiring.
	if agentRelevant {
		switch {
		case noAgentSetup:
			lines = append(lines, fmt.Sprintf(agentSetupNudgeFmt, glyph))
		default:
			if err := runAgentSetup(ctx, env, stdout, stderr, false, false, true); err != nil {
				fmt.Fprintln(stderr, agentSetupAutoRunWarn)
				lines = append(lines, fmt.Sprintf(agentSetupNudgeFmt, glyph))
			}
		}
	}

	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, nextStepsHeader)
	for _, ln := range lines {
		fmt.Fprintln(stdout, ln)
	}
}
