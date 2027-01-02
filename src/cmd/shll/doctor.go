package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/shllai/shll-cli/internal/proc"
	"github.com/shllai/shll-cli/internal/releases"
)

// Marker labels printed for each tool's worst-applicable check. Plain ASCII so
// they render identically on a non-TTY and inside `--json`. Named constants per
// code-quality.md (no magic strings).
const (
	markerOK   = "OK"
	markerWarn = "WARN"
	markerFail = "FAIL"
)

// versionState classifies the outcome of the per-tool `--version` probe into the
// three cases doctor distinguishes (version.go's toolVersion collapses the latter
// two into a single "not installed" label; doctor needs them apart so it can tell
// "not installed" from "stale brew link").
type versionState int

const (
	// versionMissing — binary not on PATH (proc.ErrNotFound). Drives FAIL.
	versionMissing versionState = iota
	// versionUnreportable — binary on PATH but `--version` errored, timed out, or
	// produced an empty normalized string (the stale-link case). Drives FAIL.
	versionUnreportable
	// versionOK — binary on PATH and reported a non-empty normalized version.
	versionOK
)

// suggestionFmt* are the actionable hints printed on each non-OK line and carried
// in the JSON `suggestion` field. Named format strings per code-quality.md — the
// exact wording is part of the user contract, so it lives in one place.
const (
	// A missing brew-managed tool can be repaired by the suite installer.
	suggestMissing = "run 'shll install'"
	// suggestUnreportableFmt takes (tool name, tool name).
	suggestUnreportableFmt = "installed but '%s --version' failed — try 'shll update %s' (or 'shll install')"
	// suggestTmuxBelowFloorFmt takes the installed tmux version.
	suggestTmuxBelowFloorFmt = "tmux %s is below 3.8 — run 'shll install'"
	// suggestGmuxUnreportable is printed when gmux is present on PATH or
	// in managed layout but `gmux --version` fails, times out, or prints no
	// version token.
	suggestGmuxUnreportable = "installed but 'gmux --version' failed — try 'shll update gmux' (or 'shll install')"
	// suggestGmuxDaemonMissing is printed when managed gmux is present but
	// its companion gmuxd binary or bin/gmuxd symlink is missing/colliding.
	suggestGmuxDaemonMissing = "gmuxd companion binary missing — run 'shll install'"
	// suggestGridUnreportable is printed when grid is present on PATH or in
	// managed layout but `grid --version` fails.
	suggestGridUnreportable = "installed but 'grid --version' failed — try 'shll update grid' (or 'shll install')"
	// suggestGridLinkBroken is printed when managed libexec/grid exists but
	// bin/grid is missing or collides with a non-managed file.
	suggestGridLinkBroken = "managed grid symlink missing or broken — run 'shll install'"
	// suggestGriddMissing is printed when gridd is not installed.
	suggestGriddMissing = "run 'shll install gridd'"
	// suggestGriddMisaligned is printed when bin/gridd is dangling or misaligned with grid.
	suggestGriddMisaligned = "gridd is dangling or misaligned with grid — run 'shll install gridd'"
	// suggestGriddUnreportable is printed when `gridd --version` fails.
	suggestGriddUnreportable = "installed but 'gridd --version' failed — try 'shll update gridd'"
	// suggestCodeBridgeIncomplete is printed when code-bridge/ has missing or empty files.
	suggestCodeBridgeIncomplete = "incomplete code-bridge/ assets — try 'shll update gridd'"
	// suggestGridDesktopMissing is printed when grid-desktop is not installed.
	suggestGridDesktopMissing = "run 'shll install grid-desktop'"
	// suggestPathCollisionFmt takes (shadowing path, binary name, shll bin dir).
	suggestPathCollisionFmt = "shadowed on PATH by %s (%s) — ensure %s precedes it on PATH (run 'shll setup shell')"
	// suggestGridPathCollisionFmt takes (shadowing Grid path, binary name, shll bin dir).
	suggestGridPathCollisionFmt = "shadowed on PATH by Grid-managed %s (%s) — standalone gmux stays independent; ensure %s precedes it on PATH if you want standalone gmux first (run 'shll setup shell')"
	// suggestDelegatedMissingFmt is the install hint for a delegated (non-brew)
	// tool whose probe reports absent — there is no formula to brew-install, so
	// the suggestion names the tool's delegated install argv (e.g. `hexokit desktop
	// install`). Takes the argv joined as a command line.
	suggestDelegatedMissingFmt = "run '%s'"
	// suggestDelegatedUnreportableFmt is the delegated counterpart of
	// suggestUnreportableFmt: the probe ran but reported no installed version
	// (a broken app / a probe the platform refused mid-check). Takes the tool's
	// probe argv joined as a command line.
	suggestDelegatedUnreportableFmt = "'%s' reported no installed version — try reinstalling it"
	// suggestNotWired is fixed text (no interpolation).
	suggestNotWired = "not wired — run 'shll setup shell' then 'exec $SHELL'"
	// suggestShellUnresolvableFmt takes the raw $SHELL value.
	suggestShellUnresolvableFmt = "cannot verify shell wiring — $SHELL is %q; pass a supported shell environment or run 'shll setup shell zsh'"
	// suggestCorruptBlock is fixed text for a corrupted shll block (open sentinel
	// without a matching close). doctor must NOT tell the user to run
	// `shll setup shell` here, because it refuses to modify a corrupted
	// block (exit 2) — the actionable fix is manual cleanup first.
	suggestCorruptBlock = "shll block in your rc file is corrupted (unclosed sentinel) — fix or remove it manually, then run 'shll setup shell'"
	// suggestNotTrustedFmt takes the tool's formula (e.g. "sahil87/tap/hop"). An
	// installed-but-untrusted tool still runs today, but its next `brew upgrade`
	// (via `shll update` or plain brew) is refused on Homebrew 6.0+, so doctor
	// WARNs with an actionable fix.
	suggestNotTrustedFmt = "formula not trusted — run 'shll install' (or 'brew trust --formula %s'); future upgrades will fail without it"
	// suggestSkillStale is fixed text for the shll-row agent-skill check: a placed
	// SKILL.md whose bytes differ from this binary's canonical content (typically a
	// placement from an older shll). The skill still loads, but describes a stale
	// toolkit — WARN, not FAIL. Absent placement is OK silently (agent-setup is
	// opt-in; doctor never nags a user who never opted in).
	suggestSkillStale = "placed agent skill is stale — run 'shll setup agent'"

	doctorHexokitFeaturesFmt = "%s (hexokit_features: %s)"
)

// doctorResult is the typed per-tool record. It is the single source for BOTH the
// text and JSON renderings (Design Decision: text + JSON derive from one struct so
// they cannot drift). The JSON tags fix the machine-readable field contract.
type doctorResult struct {
	Tool              string   `json:"tool"`
	Status            string   `json:"status"`
	Version           string   `json:"version"`
	Source            string   `json:"source,omitempty"`
	HexokitFeatures   []string `json:"hexokit_features,omitempty"`
	GriddAligned      *bool    `json:"gridd_aligned,omitempty"`
	CodeBridgePresent *bool    `json:"code_bridge_present,omitempty"`
	OnPath            bool     `json:"on_path"`
	VersionOK         bool     `json:"version_ok"`
	ShellInit         bool     `json:"shell_init"`
	Wired             bool     `json:"wired"`
	Suggestion        string   `json:"suggestion"`
}

func boolPtr(v bool) *bool { return &v }

func newDoctorCmd() *cobra.Command {
	var jsonOut bool
	var all bool
	cmd := &cobra.Command{
		Use:   "doctor [grid|gridd|grid-desktop]",
		Short: "verify every shll tool (or a Grid profile) is installed, runnable, and wired",
		Long: `Verify the HexoKit toolkit (or an independent Grid profile) is correctly
installed and wired. For every roster tool, doctor checks that (1) the binary
is on PATH, (2) it reports a version, (3) for legacy Homebrew /Cellar/ installs
only, whether its formula is trusted (direct GitHub Release installs verify
SHA256 digests and skip brew trust), and (4) — for tools that ship shell
integration (wt, tu, hop, hexokit) — shll's composed shell-init eval block is
present in your rc file. hexokit-desktop is checked through ` + "`hexokit desktop status`" + `,
and grid-desktop is checked statelessly on macOS (/Applications/Grid.app) and
graphical Linux (skipped cleanly as OK on headless Linux in whole-suite mode).
doctor also checks that tmux >= 3.8, grid (+ gridd alignment when active), and
gmux (+ gmuxd when managed) are available (reporting version, source: system,
shll-managed, or grid-managed, PATH shadow collisions, and hexokit_features when supported).

Profile-scoped invocations exit 0 when that standalone profile is healthy:
  shll doctor grid           inspect standalone Grid CLI only
  shll doctor gridd          inspect grid, gridd alignment + code-bridge, and gmux
  shll doctor grid-desktop   inspect packaged Grid desktop app only
  shll doctor grid --all     inspect grid, gridd, gmux, and grid-desktop

Each tool gets one line with an OK / WARN / FAIL marker; non-OK lines carry an
actionable suggestion. A missing or non-running binary is FAIL; an installed tool
that simply isn't wired into your shell — or whose formula isn't trusted — is
WARN (it still works when invoked directly). doctor exits non-zero if ANY tool is
FAIL, so it is scriptable in CI.

The leading shll row additionally checks any agent skill placed by
'shll setup agent': a placed skill whose content is stale (from an older shll) is
WARN with a refresh pointer. No placement means no check — agent setup is opt-in.

The trust sub-check queries 'brew trust --json=v1' read-only; if your Homebrew is
too old to ship 'brew trust' (where trust isn't required anyway), it is skipped
silently. doctor is strictly read-only — it never installs, upgrades, trusts, or
edits your rc file.

Use --json to emit a machine-readable array (one object per tool) instead of the
aligned text table; the same checks and the same exit contract apply.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDoctorWithArgs(cmd.Context(), jsonOut, all, os.Getenv, cmd.OutOrStdout(), cmd.ErrOrStderr(), args)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit a machine-readable JSON array instead of the aligned text table")
	cmd.Flags().BoolVar(&all, allFlag, false, allFlagUsage)
	return cmd
}

// runDoctor is the default whole-suite seam preserved for existing tests.
func runDoctor(ctx context.Context, jsonOut bool, env func(string) string, stdout, stderr io.Writer) error {
	return runDoctorWithArgs(ctx, jsonOut, false, env, stdout, stderr, nil)
}

func runDoctorWithArgs(ctx context.Context, jsonOut, all bool, env func(string) string, stdout, stderr io.Writer, args []string) error {
	if ctx == nil {
		ctx = context.Background()
	}

	sel, err := parseGridProfileArgs("doctor", all, args)
	if err != nil {
		var ec *errExitCode
		if errors.As(err, &ec) {
			return err
		}
		return &errExitCode{
			code: usageExitCode,
			msg:  fmt.Sprintf("shll doctor: unsupported target (%v; valid Grid profiles: grid, gridd, grid-desktop, grid --all; omit args for full toolkit)", err),
		}
	}

	home, _ := releases.ManagedHomeWithEnv(env)
	if sel.active {
		return runGridProfileDoctor(ctx, jsonOut, env, home, stdout, stderr, sel)
	}

	fact := resolveWiringFact(env)
	trust := resolveTrustFact(ctx)

	results := []doctorResult{shllDoctorResult(env)}
	anyFail := false
	for _, tool := range suiteTools() {
		res := evaluateSuiteTool(ctx, env, home, tool, fact, trust)
		if res.Status == markerFail {
			anyFail = true
		}
		results = append(results, res)
	}

	return emitDoctorResults(stdout, stderr, jsonOut, results, anyFail)
}

// evaluateSuiteTool picks the check for one whole-suite row.
func evaluateSuiteTool(ctx context.Context, env func(string) string, home string, tool Tool, fact wiringFact, trust trustFact) doctorResult {
	switch {
	case tool.Name == tmuxTool.Name:
		return evaluateTmux(ctx, home)
	case tool.Name == gmuxToolName:
		return evaluateGmux(ctx, env, home)
	case tool.delegated():
		return evaluateDelegatedTool(ctx, tool)
	case tool.Name == gridToolName:
		return evaluateGrid(ctx, home)
	case tool.Name == gridDesktopToolName:
		return evaluateGridDesktop(env, home, true)
	default:
		return evaluateTool(ctx, home, tool, fact, trust)
	}
}

func runGridProfileDoctor(ctx context.Context, jsonOut bool, env func(string) string, home string, stdout, stderr io.Writer, sel gridProfileSelection) error {
	var results []doctorResult
	anyFail := false
	appendRes := func(r doctorResult) {
		if r.Status == markerFail {
			anyFail = true
		}
		results = append(results, r)
	}

	// Toolkit order: gmux, grid, gridd, grid-desktop.
	if sel.gridd {
		appendRes(evaluateGmux(ctx, env, home))
	}
	if sel.grid || sel.gridd {
		appendRes(evaluateGrid(ctx, home))
	}
	if sel.gridd {
		appendRes(evaluateGridd(ctx, home))
	}
	if sel.gridDesktop {
		appendRes(evaluateGridDesktop(env, home, sel.all))
	}
	return emitDoctorResults(stdout, stderr, jsonOut, results, anyFail)
}

func emitDoctorResults(stdout, stderr io.Writer, jsonOut bool, results []doctorResult, anyFail bool) error {
	var renderErr error
	if jsonOut {
		renderErr = renderDoctorJSON(stdout, results)
	} else {
		renderErr = renderDoctorText(stdout, results)
	}
	if renderErr != nil {
		fmt.Fprintf(stderr, "shll doctor: %v\n", renderErr)
		return errSilent
	}
	if anyFail {
		return errSilent
	}
	return nil
}

// wiringFact captures the single shll-block rc-file fact, resolved once per run.
// shellResolved is false when $SHELL is unset/unsupported (no rc path to read) —
// in which case wiring degrades to WARN for shell-init tools. rawShell is the
// unresolved $SHELL value, carried for the explanatory suggestion.
type wiringFact struct {
	shellResolved bool
	// wired is true only when BOTH the interactive rc file holds the canonical
	// 2-line `# >>> shll >>>` PATH+eval block (with no lingering legacy sentinel
	// or old multi-line PATH surgery) AND the login PATH file (~/.zshenv or
	// ~/.profile / ~/.bash_profile / ~/.bash_login) holds the canonical
	// `# >>> shll path >>>` block.
	wired bool
	// outdatedWiring is true when !wired && !corrupt and either file already
	// contains an older/incomplete shll wiring (a pre-migration eval-only
	// `# >>> shll >>>` block missing shllPathLine, a verbose `_shll_bin`/
	// `_rk_shims` block, a `# >>> shll >>>` block missing the companion
	// `# >>> shll path >>>` block, a legacy `# >>> shll shell-init >>>` block,
	// or a bare top-level `eval "$(shll shell-init ...)"` line) that needs
	// upgrading.
	outdatedWiring bool
	// corrupt is true when either file holds an shll block with an opening
	// sentinel but no matching close (partial signal). shell setup refuses to
	// touch such a block, so doctor surfaces a distinct WARN rather than the
	// plain "not wired, run shll setup shell" hint that would mislead.
	corrupt  bool
	rawShell string
	shell    string
	rcPath   string
}

// resolveWiringFact computes the shared wiring fact: resolve the shell from $SHELL,
// derive the interactive rc path and login PATH file, read them, and report
// whether shll's canonical two-file wiring (`# >>> shll path >>>` + 1-line
// `# >>> shll >>>` eval) is present. It is strictly READ-ONLY (os.ReadFile only);
// doctor never writes to any file. A missing/unreadable rc file is treated as
// "not wired" (shellResolved stays true — the shell resolved fine, the wiring
// simply isn't there yet).
func resolveWiringFact(env func(string) string) wiringFact {
	shell, err := resolveShell([]string{}, env)
	if err != nil {
		return wiringFact{shellResolved: false, rawShell: env("SHELL")}
	}
	rcPath := resolveRcFile(shell, env)
	content, readErr := os.ReadFile(rcPath)
	if readErr != nil {
		// No rc file (or unreadable) → no wiring detected, but the shell resolved,
		// so this is a plain "not wired" rather than the unresolvable-shell case.
		return wiringFact{shellResolved: true, wired: false, shell: shell, rcPath: rcPath}
	}
	m, newOK, _, legacyOK, _, rcLegacyPathOK, partial := locateAllBlocks(content)
	if partial {
		// Open-without-close sentinel — shell setup would refuse to modify it, so
		// "not wired, run shll setup shell" would send the user down a dead end.
		return wiringFact{shellResolved: true, corrupt: true, shell: shell, rcPath: rcPath}
	}
	envFileWired := false
	if envPath, envErr := shllEnvPath(env); envErr == nil {
		if envBytes, rErr := os.ReadFile(envPath); rErr == nil && string(envBytes) == shllEnvFileContent {
			envFileWired = true
		}
	}
	pathFile := resolvePathFileFromDir(shell, filepath.Dir(rcPath))
	pathWired := true
	var pathPresent bool
	if filepath.Clean(pathFile) != filepath.Clean(rcPath) {
		pathWired = false
		if pathContent, pErr := os.ReadFile(pathFile); pErr == nil {
			pm, pok, _, pLegacyOK, _, pLegacyPathOK, pPartial := locateAllBlocks(pathContent)
			if pPartial {
				return wiringFact{shellResolved: true, corrupt: true, shell: shell, rcPath: pathFile}
			}
			pathPresent = pok || pLegacyOK || pLegacyPathOK
			pathWired = pok && !pLegacyOK && !pLegacyPathOK && pm.hasPathLine
		}
	}
	wired := envFileWired && newOK && !legacyOK && !rcLegacyPathOK && m.exactEval && pathWired
	_, _, hasBareEval := findBareEvalLine(content)
	outdated := !wired && (newOK || legacyOK || rcLegacyPathOK || hasBareEval || pathPresent)
	return wiringFact{
		shellResolved:  true,
		wired:          wired,
		outdatedWiring: outdated,
		shell:          shell,
		rcPath:         rcPath,
	}
}

// trustFact pairs the shared trust state with its availability. Doctor skips
// the trust check when Homebrew cannot report its trust state.
type trustFact struct {
	brewTrustState
	available bool
}

// resolveTrustFact queries Homebrew's trust state once. It is gated by
// brewTrustAvailable (the same capability probe `shll install` uses) so a pre-6.0
// brew lacking `brew trust` yields available=false and the trust sub-check is
// skipped. The query itself (`brew trust --json=v1`, via brewTrustList) is
// strictly read-only and routes through internal/proc — doctor NEVER reads
// ~/.homebrew/trust.json directly (Constitution III).
func resolveTrustFact(ctx context.Context) trustFact {
	if !brewTrustAvailable(ctx) {
		return trustFact{}
	}
	state, ok := brewTrustList(ctx)
	return trustFact{brewTrustState: state, available: ok}
}

// evaluateTool composes the per-tool checks into a doctorResult with the
// worst-applicable marker (FAIL > WARN > OK) and the matching suggestion.
func evaluateTool(ctx context.Context, home string, tool Tool, fact wiringFact, trust trustFact) doctorResult {
	res := doctorResult{
		Tool:      tool.Name,
		ShellInit: len(tool.ShellInit) > 0,
	}

	version, state := probeVersion(ctx, tool)
	res.OnPath = state != versionMissing
	res.VersionOK = state == versionOK
	if state == versionOK {
		res.Version = version
	}

	switch state {
	case versionMissing:
		res.Status = markerFail
		res.Suggestion = suggestMissing
		return res
	case versionUnreportable:
		res.Status = markerFail
		res.Suggestion = fmt.Sprintf(suggestUnreportableFmt, tool.Name, tool.Name)
		return res
	}

	// Scope brew-trust warnings strictly to legacy Homebrew /Cellar/ installs.
	if trust.available && isBrewCellarTool(home, tool) && !trust.trusts(tool.Formula) {
		res.Status = markerWarn
		res.Suggestion = fmt.Sprintf(suggestNotTrustedFmt, tool.Formula)
		return res
	}

	if !res.ShellInit {
		// Non-shell-init tool: no wiring check applies — OK.
		res.Status = markerOK
		return res
	}

	// Shell-init tool: the wiring check applies.
	if !fact.shellResolved {
		res.Status = markerWarn
		res.Suggestion = fmt.Sprintf(suggestShellUnresolvableFmt, fact.rawShell)
		return res
	}
	if fact.corrupt {
		// Corrupted shll block — distinct from plain "not wired": shell setup
		// would refuse to repair it, so the suggestion points at manual cleanup.
		res.Status = markerWarn
		res.Suggestion = suggestCorruptBlock
		return res
	}
	if !fact.wired {
		res.Status = markerWarn
		res.Suggestion = suggestNotWired
		return res
	}
	res.Wired = true
	res.Status = markerOK
	return res
}

// shllDoctorResult builds the shll-first record for `shll doctor`. It is NOT
// produced by evaluateTool: shll is the running process, so its binary is
// definitionally on PATH and its version is read from the package var
// (shllSelfVersion) rather than probed via a `shll --version` self-subprocess.
// shll ships no shell-init (ShellInit:false), so no wiring check applies — like
// idea/fab-kit/gig.
//
// The one check the row carries is the agent-skill placement (shll owns the
// placed SKILL.md): a placed skill whose bytes differ from this binary's
// canonical content is WARN with an `shll setup agent` pointer; an absent
// placement is OK silently (agent setup is opt-in), and an unreadable target is
// never reported stale (Constitution V — agentSkillPlacementState's contract).
// The row can thus at worst WARN, and the caller deliberately keeps it out of
// the anyFail tally so it cannot perturb the exit-1-on-any-FAIL contract. Both
// the text and --json renderers consume it through the normal results walk.
func shllDoctorResult(env func(string) string) doctorResult {
	res := doctorResult{
		Tool:      shllSelf.Name,
		Status:    markerOK,
		Version:   shllSelfVersion(),
		OnPath:    true,
		VersionOK: true,
		ShellInit: false,
		Wired:     false,
	}
	if placed, stale := agentSkillPlacementState(env); placed && stale {
		res.Status = markerWarn
		res.Suggestion = suggestSkillStale
	}
	return res
}

// evaluateDelegatedTool composes the doctor row for a delegated (non-brew)
// roster tool (hexokit-desktop). The Probe spec is the only check: installed +
// version → OK; absent (the probe's absent value) → FAIL with the delegated
// install hint; an unanswerable probe (prerequisite binary missing, transport
// error, or a non-zero exit incl. an unsupported-platform refusal) → FAIL with
// the same delegated install hint (the install command prints the fuller
// explanation); an unreportable probe (clean exit but no parseable status
// line) → FAIL with the unreportable hint. No trust sub-check (no formula — the whole tap-trust
// concern is brew's) and no wiring check (ShellInit is empty by construction,
// so the row reports shell_init:false like idea/fab-kit/gig). The exit-code
// contract is unchanged: a FAIL here sets anyFail in the caller exactly like a
// brew tool's.
func evaluateDelegatedTool(ctx context.Context, tool Tool) doctorResult {
	res := doctorResult{Tool: tool.Name, ShellInit: false}
	subCtx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	stdout, _, code, err := proc.RunCaptured(subCtx, tool.Probe.Argv[0], tool.Probe.Argv[1:]...)
	if err != nil || code != 0 {
		// The probe itself could not answer: prerequisite binary missing
		// (proc.ErrNotFound), transport error, or a non-zero exit (incl. an
		// unsupported-platform refusal — the platform simply cannot have the
		// app, so the actionable hint is the delegated install command, which
		// prints the fuller explanation).
		res.Status = markerFail
		res.Suggestion = fmt.Sprintf(suggestDelegatedMissingFmt, argvString(tool.Install...))
		return res
	}
	value, installed := parseProbeStatusLine(string(stdout), tool.Probe)
	switch {
	case installed:
		res.OnPath = true
		res.VersionOK = true
		res.Version = normalizeVersion(value)
		res.Status = markerOK
		return res
	case value == tool.Probe.AbsentValue:
		// The probe answered cleanly: the app is absent → the install hint.
		res.Status = markerFail
		res.Suggestion = fmt.Sprintf(suggestDelegatedMissingFmt, argvString(tool.Install...))
		return res
	default:
		res.Status = markerFail
		res.Suggestion = fmt.Sprintf(suggestDelegatedUnreportableFmt, argvString(tool.Probe.Argv...))
		return res
	}
}

// probeVersion runs the shared `<tool> --version` probe (bounded by versionTimeout,
// via probeToolVersion) and classifies the outcome into the three-way versionState.
// It reuses version.go's probeToolVersion so the probe invocation AND the
// ErrNotFound-only LEGACY-NAME FALLBACK live in exactly one place (version.go); the
// only thing doctor adds here is the three-way classification, because it keeps
// missing and unreportable apart (toolVersion folds both into notInstalledLabel).
//
// The legacy-name fallback (retry each `<tool.LegacyNames[i]> --version` while the
// previous name is proc.ErrNotFound only) is inherited from probeToolVersion — an
// install whose binary is on PATH only as `rk` or `run-kit` reports a version rather
// than FAILing, while a present-but-broken `hexokit` (non-zero exit / timeout) stays
// unreportable and does NOT defer to `rk`. Constitution I: subprocess execution routes through
// proc (inside probeToolVersion).
func probeVersion(ctx context.Context, tool Tool) (string, versionState) {
	out, err := probeToolVersion(ctx, tool)
	if err != nil {
		if errors.Is(err, proc.ErrNotFound) {
			return "", versionMissing
		}
		return "", versionUnreportable
	}
	v := normalizeVersion(string(out))
	if v == "" {
		return "", versionUnreportable
	}
	return v, versionOK
}

// renderDoctorText prints one tabwriter-aligned line per tool in toolkit order,
// followed by a problem-count summary tail when any tool is non-OK. The OK marker
// MAY be colored green on a real TTY (ui.go's colorEnabled — doctor is
// human-facing, not eval'd, so the shell-init eval-safety exception does not
// apply); markers are plain ASCII otherwise.
func evaluateTmux(ctx context.Context, home string) doctorResult {
	st := probeTmuxStatus(ctx, home)
	if !st.Installed {
		return doctorResult{
			Tool:       tmuxTool.label(),
			Status:     markerFail,
			Suggestion: suggestMissing,
		}
	}
	// A system tmux is not our build, so it keeps its own name.
	name := tmuxTool.label()
	if !st.Managed {
		name = tmuxTool.Name
	}
	if !st.MeetsFloor {
		return doctorResult{
			Tool:            name,
			Status:          markerFail,
			Version:         st.Version,
			Source:          st.Source,
			HexokitFeatures: st.HexokitFeatures,
			OnPath:          true,
			VersionOK:       true,
			Suggestion:      fmt.Sprintf(suggestTmuxBelowFloorFmt, st.Version),
		}
	}
	return doctorResult{
		Tool:            name,
		Status:          markerOK,
		Version:         st.Version,
		Source:          st.Source,
		HexokitFeatures: st.HexokitFeatures,
		OnPath:          true,
		VersionOK:       true,
	}
}

func hasPartialCodeBridge(home, ver string) bool {
	if home == "" || ver == "" {
		return false
	}
	cbDir := filepath.Join(releases.ToolVersionDir(home, releases.GridBinaryName, ver), releases.GridCodeBridgeDir)
	if _, err := os.Lstat(cbDir); errors.Is(err, os.ErrNotExist) {
		return false
	}
	return !releases.GridCodeBridgeInstalled(home, ver)
}

func evaluateGrid(ctx context.Context, home string) doctorResult {
	st := probeGridStatus(ctx, home)
	if !st.Installed {
		return doctorResult{
			Tool:       releases.GridBinaryName,
			Status:     markerFail,
			Suggestion: suggestMissing,
		}
	}
	if st.ManagedVersion != "" && !st.LinkValid {
		return doctorResult{
			Tool:       releases.GridBinaryName,
			Status:     markerFail,
			Source:     st.Source,
			OnPath:     false,
			VersionOK:  false,
			Suggestion: suggestGridLinkBroken,
		}
	}
	if !st.VersionOK {
		return doctorResult{
			Tool:       releases.GridBinaryName,
			Status:     markerFail,
			Source:     st.Source,
			OnPath:     true,
			VersionOK:  false,
			Suggestion: suggestGridUnreportable,
		}
	}
	if st.Managed && st.GriddPresent {
		if !st.GriddAligned {
			return doctorResult{
				Tool:         releases.GridBinaryName,
				Status:       markerFail,
				Version:      st.Version,
				Source:       st.Source,
				GriddAligned: boolPtr(false),
				OnPath:       true,
				VersionOK:    true,
				Suggestion:   suggestGriddMisaligned,
			}
		}
		if !st.GriddVersionOK {
			return doctorResult{
				Tool:         releases.GridBinaryName,
				Status:       markerFail,
				Version:      st.Version,
				Source:       st.Source,
				GriddAligned: boolPtr(true),
				OnPath:       true,
				VersionOK:    true,
				Suggestion:   suggestGriddUnreportable,
			}
		}
		if hasPartialCodeBridge(home, st.ManagedVersion) {
			return doctorResult{
				Tool:              releases.GridBinaryName,
				Status:            markerFail,
				Version:           st.Version,
				Source:            st.Source,
				GriddAligned:      boolPtr(true),
				CodeBridgePresent: boolPtr(false),
				OnPath:            true,
				VersionOK:         true,
				Suggestion:        suggestCodeBridgeIncomplete,
			}
		}
	}
	if st.Managed && st.ShadowedBy != "" {
		return doctorResult{
			Tool:       releases.GridBinaryName,
			Status:     markerWarn,
			Version:    st.Version,
			Source:     st.Source,
			OnPath:     true,
			VersionOK:  true,
			Suggestion: fmt.Sprintf(suggestPathCollisionFmt, st.ShadowedBy, releases.GridBinaryName, releases.BinDir(home)),
		}
	}
	if st.Managed && st.GriddPresent && st.GriddShadowedBy != "" {
		return doctorResult{
			Tool:              releases.GridBinaryName,
			Status:            markerWarn,
			Version:           st.Version,
			Source:            st.Source,
			GriddAligned:      boolPtr(true),
			CodeBridgePresent: boolPtr(st.CodeBridgePresent),
			OnPath:            true,
			VersionOK:         true,
			Suggestion:        fmt.Sprintf(suggestPathCollisionFmt, st.GriddShadowedBy, releases.GriddBinaryName, releases.BinDir(home)),
		}
	}
	res := doctorResult{
		Tool:      releases.GridBinaryName,
		Status:    markerOK,
		Version:   st.Version,
		Source:    st.Source,
		OnPath:    true,
		VersionOK: true,
	}
	if st.Managed && st.GriddPresent {
		res.GriddAligned = boolPtr(true)
		res.CodeBridgePresent = boolPtr(st.CodeBridgePresent)
	}
	return res
}

func evaluateGridd(ctx context.Context, home string) doctorResult {
	st := probeGridStatus(ctx, home)
	if !st.GriddPresent {
		return doctorResult{
			Tool:       releases.GriddBinaryName,
			Status:     markerFail,
			Suggestion: suggestGriddMissing,
		}
	}
	if !st.GriddAligned {
		return doctorResult{
			Tool:         releases.GriddBinaryName,
			Status:       markerFail,
			Version:      st.GriddVersion,
			Source:       st.Source,
			GriddAligned: boolPtr(false),
			OnPath:       st.GriddVersionOK,
			VersionOK:    st.GriddVersionOK,
			Suggestion:   suggestGriddMisaligned,
		}
	}
	if !st.GriddVersionOK {
		return doctorResult{
			Tool:         releases.GriddBinaryName,
			Status:       markerFail,
			Source:       st.Source,
			GriddAligned: boolPtr(true),
			OnPath:       true,
			VersionOK:    false,
			Suggestion:   suggestGriddUnreportable,
		}
	}
	if hasPartialCodeBridge(home, st.ManagedVersion) {
		return doctorResult{
			Tool:              releases.GriddBinaryName,
			Status:            markerFail,
			Version:           st.GriddVersion,
			Source:            st.Source,
			GriddAligned:      boolPtr(true),
			CodeBridgePresent: boolPtr(false),
			OnPath:            true,
			VersionOK:         true,
			Suggestion:        suggestCodeBridgeIncomplete,
		}
	}
	if st.GriddShadowedBy != "" {
		return doctorResult{
			Tool:              releases.GriddBinaryName,
			Status:            markerWarn,
			Version:           st.GriddVersion,
			Source:            st.Source,
			GriddAligned:      boolPtr(true),
			CodeBridgePresent: boolPtr(st.CodeBridgePresent),
			OnPath:            true,
			VersionOK:         true,
			Suggestion:        fmt.Sprintf(suggestPathCollisionFmt, st.GriddShadowedBy, releases.GriddBinaryName, releases.BinDir(home)),
		}
	}
	return doctorResult{
		Tool:              releases.GriddBinaryName,
		Status:            markerOK,
		Version:           st.GriddVersion,
		Source:            st.Source,
		GriddAligned:      boolPtr(true),
		CodeBridgePresent: boolPtr(st.CodeBridgePresent),
		OnPath:            true,
		VersionOK:         true,
	}
}

func evaluateGridDesktop(env func(string) string, home string, allowHeadlessSkip bool) doctorResult {
	st := probeGridDesktopStatus(env, home)
	if !st.Installed {
		if allowHeadlessSkip && st.RefusalNote != "" {
			return doctorResult{
				Tool:       releases.GridDesktopName,
				Status:     markerOK,
				Suggestion: fmt.Sprintf("skipped (%s)", st.RefusalNote),
			}
		}
		sug := suggestGridDesktopMissing
		if st.RefusalNote != "" {
			sug = fmt.Sprintf("not installed (%s)", st.RefusalNote)
		}
		return doctorResult{
			Tool:       releases.GridDesktopName,
			Status:     markerFail,
			Suggestion: sug,
		}
	}
	return doctorResult{
		Tool:      releases.GridDesktopName,
		Status:    markerOK,
		Version:   st.Version,
		Source:    st.Source,
		OnPath:    true,
		VersionOK: true,
	}
}

func evaluateGmux(ctx context.Context, env func(string) string, home string) doctorResult {
	st := probeGmuxStatusWithEnv(ctx, env, home)
	if !st.Installed {
		return doctorResult{
			Tool:       releases.GmuxBinaryName,
			Status:     markerFail,
			Suggestion: suggestMissing,
		}
	}
	if !st.VersionOK {
		return doctorResult{
			Tool:       releases.GmuxBinaryName,
			Status:     markerFail,
			Source:     st.Source,
			OnPath:     true,
			VersionOK:  false,
			Suggestion: suggestGmuxUnreportable,
		}
	}
	if st.ManagedVersion != "" && !st.DaemonPresent {
		return doctorResult{
			Tool:       releases.GmuxBinaryName,
			Status:     markerFail,
			Version:    st.Version,
			Source:     st.Source,
			OnPath:     true,
			VersionOK:  true,
			Suggestion: suggestGmuxDaemonMissing,
		}
	}
	if st.Managed && st.ShadowedBy != "" {
		sugFmt := suggestPathCollisionFmt
		if st.ShadowedByGrid {
			sugFmt = suggestGridPathCollisionFmt
		}
		return doctorResult{
			Tool:       releases.GmuxBinaryName,
			Status:     markerWarn,
			Version:    st.Version,
			Source:     st.Source,
			OnPath:     true,
			VersionOK:  true,
			Suggestion: fmt.Sprintf(sugFmt, st.ShadowedBy, releases.GmuxBinaryName, releases.BinDir(home)),
		}
	}
	if st.Managed && st.DaemonShadowedBy != "" {
		sugFmt := suggestPathCollisionFmt
		if st.DaemonShadowedByGrid {
			sugFmt = suggestGridPathCollisionFmt
		}
		return doctorResult{
			Tool:       releases.GmuxBinaryName,
			Status:     markerWarn,
			Version:    st.Version,
			Source:     st.Source,
			OnPath:     true,
			VersionOK:  true,
			Suggestion: fmt.Sprintf(sugFmt, st.DaemonShadowedBy, releases.GmuxDaemonName, releases.BinDir(home)),
		}
	}
	return doctorResult{
		Tool:      releases.GmuxBinaryName,
		Status:    markerOK,
		Version:   st.Version,
		Source:    st.Source,
		OnPath:    true,
		VersionOK: true,
	}
}

func renderDoctorText(stdout io.Writer, results []doctorResult) error {
	color := colorEnabled(stdout)
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	problems := 0
	for _, r := range results {
		if r.Status != markerOK {
			problems++
		}
		detail := r.Suggestion
		if r.Status == markerOK {
			if r.ShellInit && r.Wired {
				detail = "wired"
			} else if r.Source != "" {
				if len(r.HexokitFeatures) > 0 {
					detail = fmt.Sprintf(doctorHexokitFeaturesFmt, r.Source, strings.Join(r.HexokitFeatures, ","))
				} else {
					detail = r.Source
				}
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.Tool, markerGlyph(r.Status, color), r.Version, detail)
	}
	// Propagate Flush errors (e.g. broken pipe when piping to `head`) — mirrors
	// runVersion's Flush handling so a write failure surfaces as exit 1 rather
	// than being silently swallowed under a success return.
	if err := w.Flush(); err != nil {
		return err
	}
	if problems > 0 {
		// Denominator is len(results) — every rendered row, including the
		// prepended shll row, which is checkable since the agent-skill staleness
		// check landed (it can WARN and so increment `problems`). Excluding it
		// (the old len(Roster) denominator) could mis-report "7 of 6".
		if _, err := fmt.Fprintf(stdout, "\n%d of %d tools have problems. Run the suggested commands above, then re-run shll doctor.\n", problems, len(results)); err != nil {
			return err
		}
	}
	return nil
}

// markerGlyph renders a status marker, optionally colorizing the OK marker green
// on a TTY. WARN/FAIL are left plain in both modes — the wording carries the
// signal and there is no green-equivalent affordance for them in ui.go's palette.
func markerGlyph(status string, color bool) string {
	if color && status == markerOK {
		return ansiGreen + markerOK + ansiReset
	}
	return status
}

// renderDoctorJSON marshals the results to a JSON array (typed-struct marshal, no
// hand-built strings) with a trailing newline and no ANSI color, regardless of
// TTY — machine consumers must get clean JSON.
func renderDoctorJSON(stdout io.Writer, results []doctorResult) error {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(results)
}
