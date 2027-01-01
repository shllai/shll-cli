package main

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/shllai/shll-cli/internal/releases"
)

// formulaPrefix is the brew tap qualifier used for every roster formula. Named
// constant per code-quality.md (no magic strings).
const formulaPrefix = tapName + "/"

// tapName is the Homebrew tap itself — the argument to `brew trust --tap`.
// Distinct from formulaPrefix (`sahil87/tap/`, with the trailing slash used to
// build *formula* references like `sahil87/tap/shll`): the trust ceremony acts
// on the tap, not a formula, so it must NOT carry the trailing slash. Named
// constant per code-quality.md (no magic strings).
const tapName = "sahil87/tap"

// Tool describes one entry in the hardcoded HexoKit toolkit roster. The list is
// the source of truth for `shll update`, `shll shell-init`, and `shll version`
// (Constitution III — Tool Roster Source of Truth). Adding a new tool requires
// a shll release; no runtime discovery.
type Tool struct {
	// Name is the binary name (also used as the brew formula leaf and as the
	// label printed by `shll version`).
	Name string
	// Label is the name shll DISPLAYS when it differs from Name; Name stays the
	// on-disk and release identity. Set only for managed tmux. Read via label().
	Label string
	// Formula is the fully-qualified Homebrew formula name passed to brew.
	// EMPTY for a delegated (non-brew) tool — see the Install/Probe fields;
	// every brew-centric helper MUST branch on brewManaged() before using it.
	Formula string
	// ShellInit is the argv of the tool's shell-init invocation, with `<shell>`
	// substituted at composition time. An empty slice means the tool has no
	// shell integration — it is skipped during `shll shell-init`.
	//
	// Use the literal token `<shell>` to indicate where the user-supplied shell
	// name (zsh, bash) should be substituted at composition time. Every current
	// integrator (`wt`, `tu`, `hop`, `hexokit`) takes a shell argument; if a future tool
	// shipped a no-arg shell-init, its argv would simply omit the placeholder.
	ShellInit []string
	// Update is the argv of the tool's own update invocation (e.g. `{"wt",
	// "update"}`). `shll update` delegates to this rather than calling `brew
	// upgrade <formula>` directly, so each tool's post-upgrade side effects
	// (e.g. rk's daemon restart) are preserved (Constitution IV — Composition).
	// For a delegated (non-brew) tool this IS the update path (e.g. hexokit-desktop's
	// `{"hexokit", "desktop", "update"}`) — there is no brew fallback. An empty slice
	// on a BREW-MANAGED tool means the tool exposes no `update` subcommand —
	// `shll update` falls back to `brew upgrade <formula>` for it. Every current
	// roster tool ships an `update`, so all entries populate this field.
	Update []string
	// Skill is the argv of the tool's skill-bundle invocation (e.g. {"fab",
	// "skill"} for fab-kit, whose `skill` subcommand lives on the `fab` router
	// binary rather than the `fab-kit` binary). An empty slice means the
	// default `{Name, "skill"}` — only tools whose skill surface diverges from
	// their roster Name populate this field.
	Skill []string
	// Description is a one-line, human-readable summary of what the tool does,
	// printed by `shll list`. Single-sourced here so the roster cannot drift
	// from the managed set (Constitution III — Tool Roster Source of Truth).
	Description string
	// SkillHint is a short task-domain phrase ("git worktrees", "backlog ideas")
	// woven into the generated `shll setup agent` skill description, so an agent
	// matching on task vocabulary — not just tool names — triggers the toolkit
	// skill. Kept on the roster (not hand-written in agent_setup.go) so the skill
	// description cannot drift from the managed set (Constitution III). Required
	// for every roster entry — enforced by TestRosterSkillHints.
	SkillHint string
	// ProactiveHint is one or more complete sentences (prose, appended verbatim)
	// of extra per-tool trigger vocabulary for the generated `shll setup agent`
	// skill description: capabilities the AGENT should reach for UNPROMPTED
	// (without the user naming a tool), and request-routing instructions whose
	// trigger words would otherwise live only in a tool's own topic index (e.g.
	// hexokit's tutorial/onboarding routing). Empty for every tool except
	// hexokit (the sprawl guard: only vocabulary that cannot ride a SkillHint
	// clause earns description space; reactive tools stay behind the two-step
	// router because the user's words name them). Kept on the Roster
	// (Constitution III) so the description cannot drift from the managed set.
	// Optional-by-design — unlike SkillHint it is NOT required for every entry.
	ProactiveHint string
	// Repo is the github.com/shllai/<Repo> slug for the tool's source
	// repository. It defaults to Name for most tools, but is NOT always equal to
	// Name: shll lives in `shll-cli`, and hexokit-desktop ships in the `hexokit` repo
	// and has no repo of its own. The field stays explicit so `shll list` and
	// release fetches never emit a dead link when binary name and repo slug diverge.
	Repo string
	// Aliases are the tool's CURRENT, non-deprecated command aliases (e.g. `xk`
	// for hexokit). Distinct from LegacyNames: resolving an alias in target lists
	// (`shll update xk`, `shll skill xk`, `shll changelog xk`) emits NO legacy
	// rename notice. Aliases are also included in binary PATH probing and in the
	// generated `shll setup agent` skill description trigger vocabulary.
	Aliases []string
	// LegacyNames are the tool's PRIOR binary names, oldest alias first, retained
	// as binary-alias/display surfaces: the hexokit formula still installs `rk` as
	// an interchangeable command alias, and Homebrew keeps a `run-kit` link after
	// migrating the renamed formula. When `<Name> --version` returns
	// proc.ErrNotFound, probeToolVersion retries each alias/legacy name in order so
	// an install whose binary is on PATH only under an alternate name is shown as
	// installed by list/version/doctor; check-updates also looks a tool's manifest
	// row up under LegacyNames. Empty for every tool except hexokit ({"rk", "run-kit"}).
	LegacyNames []string
	// Install is the argv of the tool's delegated install invocation (e.g.
	// {"hexokit", "desktop", "install"}). Empty for brew-managed tools, whose install
	// path is `brew install <Formula>`. A non-empty Install marks the NON-BREW
	// (delegated) seam: such a tool carries NO Formula, is skipped by every
	// brew-centric helper (trust, `brew list`, `brew upgrade`, `brew uninstall`),
	// and MUST carry a Probe. Populated today only by hexokit-desktop; the seam is
	// field-driven so a future non-brew tool needs only a roster entry.
	Install []string
	// Probe describes how to detect a delegated (non-brew) tool's installed
	// state and version — the non-brew counterpart of the brew
	// `brew list --versions` probe and the `<tool> --version` PATH probe. Nil for
	// brew-managed tools. See ToolProbe.
	Probe *ToolProbe
	// Tarball is the platform tarball filename pattern for direct GitHub Release
	// downloads (e.g. "hexokit-{os}-{arch}.tar.gz" or "grid-{version}-{os}-{arch}.tar.gz").
	// Empty for delegated tools such as hexokit-desktop.
	Tarball string
	// Binaries lists the executable filenames expected inside the extracted
	// tarball root (e.g. {"fab", "fab-kit"}).
	Binaries []string
	// Symlinks lists the user-facing command symlinks created in <shll-home>/bin/
	// pointing into ../libexec/<Name>/current/<bin>.
	Symlinks []string
	// PostUpdate is the optional post-swap hook argv run after swapping a
	// direct-installed tool (e.g. {"hexokit", "update", "--post-swap"}).
	PostUpdate []string
}

// ToolProbe is the installed-state probe spec for a delegated (non-brew) roster
// tool. The probe runs Argv (via proc.RunCaptured — both streams captured so a
// platform-refusal message on either stream is detectable), then scans the
// output for a line starting with LinePrefix:
//
//   - the line's value equals AbsentValue → NOT installed;
//   - any other value → installed, and the value IS the installed version
//     (e.g. `Installed: v1.2.3` → `v1.2.3`);
//   - no matching line, a transport error, or a non-zero exit → not installed
//     (callers distinguish the failure detail only when they need it).
//
// hexokit-desktop's probe is {"hexokit", "desktop", "status"} with LinePrefix
// "Installed:" — hexokit's status output already distinguishes
// `Installed: not installed` from `Installed: v<X>`.
type ToolProbe struct {
	// Argv is the probe invocation (binary + args).
	Argv []string
	// LinePrefix selects the status line to parse (e.g. "Installed:").
	LinePrefix string
	// AbsentValue is the line value meaning "not installed" (e.g.
	// "not installed").
	AbsentValue string
}

// brewManaged reports whether the tool has a legacy Homebrew formula (Formula
// non-empty). Direct-only tools (such as grid and gmux) and delegated tools
// (hexokit-desktop) carry no Formula.
func (t Tool) brewManaged() bool { return t.Formula != "" }

// delegated reports whether the tool delegates install/update/probe through a
// sibling CLI (Probe non-nil — today hexokit-desktop via `hexokit desktop ...`).
func (t Tool) delegated() bool { return t.Probe != nil }

// directManaged reports whether the tool is installed and updated directly from
// GitHub Releases (Tarball non-empty). Delegated tools (hexokit-desktop) return false.
func (t Tool) directManaged() bool { return t.Tarball != "" }

// primaryBinary returns the tool's primary executable filename inside its
// libexec/<tool>/current/ directory.
func (t Tool) primaryBinary() string {
	if len(t.Binaries) > 0 {
		return t.Binaries[0]
	}
	return t.Name
}

// label returns the name shll shows for the tool: Label when set, else Name.
func (t Tool) label() string {
	if t.Label != "" {
		return t.Label
	}
	return t.Name
}

// toolLabel returns the display name for a canonical or release-spec tool name,
// for callers that only hold the name (e.g. releases.Result.Name).
func toolLabel(name string) string {
	if name == tmuxTool.Name {
		return tmuxTool.label()
	}
	return name
}

// probeNames returns all binary names for PATH probing and skill trigger
// vocabulary in precedence order: canonical Name, current Aliases, then
// LegacyNames.
func (t Tool) probeNames() []string {
	names := make([]string, 0, 1+len(t.Aliases)+len(t.LegacyNames))
	names = append(names, t.Name)
	names = append(names, t.Aliases...)
	names = append(names, t.LegacyNames...)
	return names
}

// releaseSpec converts the Tool packaging metadata into a releases.ToolSpec.
func (t Tool) releaseSpec() releases.ToolSpec {
	symlinks := make([]releases.SymlinkSpec, 0, len(t.Symlinks))
	primary := t.primaryBinary()
	for _, link := range t.Symlinks {
		target := primary
		if slices.Contains(t.Binaries, link) {
			target = link
		}
		symlinks = append(symlinks, releases.SymlinkSpec{
			LinkName:  link,
			TargetBin: target,
		})
	}
	return releases.ToolSpec{
		Name:           t.Name,
		Repo:           t.Repo,
		TarballPattern: t.Tarball,
		Binaries:       append([]string(nil), t.Binaries...),
		Symlinks:       symlinks,
	}
}

// hexokitDesktopToolName is the Roster name of the delegated desktop app entry.
const hexokitDesktopToolName = "hexokit-desktop"

// desktopMacOnlyRefusalToken is the stable substring of the unsupported-platform
// refusal ("rk desktop is macOS-only ..."). Only OLDER HexoKit versions emit it;
// it is kept so shll still skips cleanly against them.
// desktopHeadlessLinuxRefusalToken is the stable substring of HexoKit's headless
// Linux refusal ("xk desktop requires a graphical display on Linux ...").
// shll matches either token to classify a refusal (skip-with-note) cleanly.
const (
	desktopMacOnlyRefusalToken       = "rk desktop is macOS-only"
	desktopHeadlessLinuxRefusalToken = "requires a graphical display on Linux"
)

// isDesktopRefusal reports whether captured `hexokit desktop …` output (either
// stream) carries hexokit's platform or headless-Linux refusal.
func isDesktopRefusal(out []byte) bool {
	s := string(out)
	return strings.Contains(s, desktopMacOnlyRefusalToken) || strings.Contains(s, desktopHeadlessLinuxRefusalToken)
}

// githubOrgBase is the GitHub organization base URL for the HexoKit toolkit.
// A tool's source-repo URL is githubOrgBase + tool.Repo. Named constant per
// code-quality.md (no magic strings) so `shll list` never open-codes the URL.
const githubOrgBase = "https://github.com/shllai/"

// shellPlaceholder is the literal substituted with the requested shell at
// composition time inside ShellInit argv. Named constant so callers do not
// open-code the string.
const shellPlaceholder = "<shell>"

// legacyAliases maps a prior tool token to its current canonical Roster name.
// It is consulted by resolveToolAlias (after current Tool.Aliases and before
// rosterHas) so `shll update rk` and `shll update run-kit` keep working after
// the rk→run-kit→hexokit renames — muscle memory and existing scripts resolve
// to the canonical tool, and the caller prints a one-line notice. Aliases NEVER
// appear in the valid-targets error diagnostic (that lists canonical names
// only). Retire an entry when the alias is no longer worth carrying.
var legacyAliases = map[string]string{"rk": "hexokit", "run-kit": "hexokit"}

// retiredNames maps a former Roster name to its current one. Unlike
// legacyAliases these resolve SILENTLY, and unlike Aliases/LegacyNames they are
// not binary names, so they never reach probeNames, validTargets or the agent
// skill description.
var retiredNames = map[string]string{"rk-desktop": hexokitDesktopToolName}

// resolveToolAlias maps a current non-legacy alias (Tool.Aliases, e.g. `xk`)
// or a prior legacy alias (legacyAliases, e.g. `rk`, `run-kit`) to its
// canonical Roster tool name. isLegacy is true only for legacyAliases hits, so
// callers such as resolveTargets emit rename notices for legacy names while
// resolving current aliases and retiredNames silently.
func resolveToolAlias(name string) (canonical string, isLegacy bool, ok bool) {
	for _, t := range Roster {
		if slices.Contains(t.Aliases, name) {
			return t.Name, false, true
		}
	}
	if c, found := retiredNames[name]; found && rosterHas(c) {
		return c, false, true
	}
	if c, found := legacyAliases[name]; found && rosterHas(c) {
		return c, true, true
	}
	return "", false, false
}

// aliasNoticeFmt is the one-line notice printed (to stdout) when the user named a
// legacy alias token — e.g. `note: run-kit is now hexokit`. Takes (alias, canonical).
// Named per code-quality.md (no magic strings).
const aliasNoticeFmt = "note: %s is now %s"

// printAliasNotices writes one aliasNoticeFmt line per legacy alias the user
// passed (in the order resolveTargets recorded them). A nil/empty slice prints
// nothing. IO is the caller's concern (resolveTargets stays IO-free).
//
// resolveTargets already de-duplicates aliased at its source (set semantics) and
// only ever records genuine legacyAliases keys, but this printer is defensive on
// both counts so it stays correct for any caller: it skips a token absent from
// legacyAliases (which would otherwise print a malformed `note: X is now ` line
// with an empty canonical), and de-dupes so a repeated token is announced once.
func printAliasNotices(stdout io.Writer, aliased []string) {
	seen := make(map[string]bool, len(aliased))
	for _, a := range aliased {
		canonical, ok := legacyAliases[a]
		if !ok || seen[a] {
			continue
		}
		seen[a] = true
		fmt.Fprintf(stdout, aliasNoticeFmt+"\n", a, canonical)
	}
}

// Roster is the hardcoded HexoKit toolkit list. Order matters: the small tools
// lead, then the Grid suite (grid, grid-desktop), and HexoKit closes the list
// with its desktop app directly after it (hexokit-desktop delegates to hexokit's
// `hexokit desktop …` subcommands, so it MUST follow hexokit).
//
// Every roster-driven surface inherits this order from the single slice, and
// toolkitOrder derives the full order (with managed tmux, ManagedEngines and
// GridProfiles) from it — no surface hardcodes a second order. uninstall walks
// it in reverse. The order is output coherence, not correctness.
//
// grid-desktop is a direct-release desktop artifact managed via internal/releases
// (Grid.app on macOS, AppImage on graphical Linux, skipped cleanly on headless
// Linux). hexokit-desktop is the roster's DELEGATED (non-brew) entry: it carries
// no Formula — install/update delegate to `hexokit desktop install`/`hexokit desktop
// update` (Constitution III/IV — wrap, don't reinvent), and its installed-probe
// parses the `Installed:` line of `hexokit desktop status`. Its dependency on
// hexokit is expressed as a runtime probe + this roster adjacency only
// (install-composition standard, Policy A — no formula edge). The exact order is
// enforced by TestRosterOrder — a comment cannot fail CI, so the test guards
// against an accidental reorder.
var Roster = []Tool{
	{Name: "fab-kit", Formula: formulaPrefix + "fab-kit", Update: []string{"fab-kit", "update"}, Skill: []string{"fab", "skill"}, Repo: "fab-kit", Tarball: "brew-{os}-{arch}.tar.gz", Binaries: []string{"fab", "fab-kit"}, Symlinks: []string{"fab", "fab-kit"}, Description: "Spec-driven workspace & workflow toolkit (the `fab` CLI)", SkillHint: "spec-driven workflows"},
	{Name: "gig", Formula: formulaPrefix + "gig", Update: []string{"gig", "update"}, Repo: "gig", Tarball: "gig-{os}-{arch}.tar.gz", Binaries: []string{"gig"}, Symlinks: []string{"gig"}, Description: "Agent CLI roster — which agent CLI, model and effort plays each role, and how to start it", SkillHint: "agent CLI roles and presets"},
	{Name: "wt", Formula: formulaPrefix + "wt", ShellInit: []string{"wt", "shell-init", shellPlaceholder}, Update: []string{"wt", "update"}, Repo: "wt", Tarball: "wt-{os}-{arch}.tar.gz", Binaries: []string{"wt"}, Symlinks: []string{"wt"}, Description: "Git worktree management — create, list, open, delete worktrees", SkillHint: "git worktrees"},
	{Name: "idea", Formula: formulaPrefix + "idea", Update: []string{"idea", "update"}, Repo: "idea", Tarball: "idea-{os}-{arch}.tar.gz", Binaries: []string{"idea"}, Symlinks: []string{"idea"}, Description: "Backlog idea management from the terminal", SkillHint: "backlog ideas"},
	{Name: "tu", Formula: formulaPrefix + "tu", ShellInit: []string{"tu", "shell-init", shellPlaceholder}, Update: []string{"tu", "update"}, Repo: "tu", Tarball: "tu-go-{os}-{arch}.tar.gz", Binaries: []string{"tu"}, Symlinks: []string{"tu"}, Description: "Token-usage tracker for AI coding CLIs", SkillHint: "AI token-usage tracking"},
	{Name: "hop", Formula: formulaPrefix + "hop", ShellInit: []string{"hop", "shell-init", shellPlaceholder}, Update: []string{"hop", "update"}, Repo: "hop", Tarball: "hop-{os}-{arch}.tar.gz", Binaries: []string{"hop"}, Symlinks: []string{"hop"}, Description: "Fast directory/project jumping across worktrees", SkillHint: "directory/project jumping"},
	{Name: releases.GridBinaryName, Update: []string{releases.GridBinaryName, "update"}, Repo: releases.GridRepo, Tarball: releases.GridTarballPattern, Binaries: []string{releases.GridBinaryName}, Symlinks: []string{releases.GridBinaryName}, PostUpdate: []string{releases.GridBinaryName, "update", postSwapFlag}, Description: "Grid — mixed-surface workspace dashboard on gmux (side-by-side with HexoKit)", SkillHint: "grid workspaces"},
	gridDesktopTool,
	{Name: "hexokit", Formula: formulaPrefix + "hexokit", ShellInit: []string{"hexokit", "shell-init", shellPlaceholder}, Update: []string{"hexokit", "update"}, Repo: "hexokit", Aliases: []string{"xk"}, LegacyNames: []string{"rk", "run-kit"}, Tarball: "hexokit-{os}-{arch}.tar.gz", Binaries: []string{"hexokit"}, Symlinks: []string{"hexokit", "xk", "rk", "run-kit"}, PostUpdate: []string{"hexokit", "update", "--post-swap"}, Description: "HexoKit — tmux session manager with a web UI; can display web pages/HTML to the user, push notifications, and run VS Code palette commands in its code editor via `xk code exec` (`xk` short alias; `rk` stays as an alias)", SkillHint: "tmux sessions", ProactiveHint: "Use proactively to display visuals in a browser, to proxy a local http port, to push a notification, to run VS Code commands with `xk code exec`, or to drive/screenshot the host GUI (`gui`). When viewed remotely via HexoKit's web dashboard, before opening any file or local port in a browser, read `shll skill hexokit`; same before publishing an artifact or hosted page. For tutorial, tour, or onboarding, read `shll skill hexokit tutorial`; for saving/handing over context, scheduling/reminders, or restoring sessions, read `shll skill hexokit` + `context`/`cron`/`restore`."},
	{Name: hexokitDesktopToolName, Update: []string{hexokitToolName, "desktop", "update"}, Install: []string{hexokitToolName, "desktop", "install"}, Probe: &ToolProbe{Argv: []string{hexokitToolName, "desktop", "status"}, LinePrefix: "Installed:", AbsentValue: "not installed"}, Repo: "hexokit", Description: "HexoKit desktop viewer shell — companion app for macOS and graphical Linux, managed via `hexokit desktop install`/`hexokit desktop update`", SkillHint: "desktop viewer shell"},
}

// gridToolName is the canonical Roster name for stable shllai/grid.
const gridToolName = releases.GridBinaryName

// griddToolName is the Grid headless server profile name.
const griddToolName = releases.GriddBinaryName

// gridDesktopToolName is the packaged Grid desktop app profile name.
const gridDesktopToolName = releases.GridDesktopName

// allFlag is the boolean flag restricting `grid` operations to the full Grid
// workstation profile (`grid`, `gridd`, `gmux`, `grid-desktop`).
const (
	allFlag      = "all"
	allFlagUsage = "with 'grid', operate on the full Grid workstation (grid, gridd, gmux, and grid-desktop)"
)

// gmuxToolName is the canonical managed engine name for stable shllai/gmux.
const gmuxToolName = releases.GmuxBinaryName

var gmuxTool = Tool{
	Name:        releases.GmuxBinaryName,
	Repo:        releases.GmuxRepo,
	Tarball:     releases.GmuxTarballPattern,
	Binaries:    []string{releases.GmuxBinaryName, releases.GmuxDaemonName},
	Symlinks:    []string{releases.GmuxBinaryName, releases.GmuxDaemonName},
	Description: "gmux — standalone Rust terminal multiplexer (`gmux` + `gmuxd`)",
}

// ManagedEngines holds shll-managed runtime engines provisioned unconditionally
// outside Roster that also support targeted per-tool commands (`shll update gmux`,
// `shll changelog gmux`).
var ManagedEngines = []Tool{gmuxTool}

var (
	griddTool = Tool{
		Name:        griddToolName,
		Repo:        releases.GridRepo,
		Tarball:     releases.GridTarballPattern,
		Binaries:    []string{releases.GridBinaryName, releases.GriddBinaryName},
		Symlinks:    []string{releases.GridBinaryName, releases.GriddBinaryName},
		PostUpdate:  []string{releases.GridBinaryName, "update", postSwapFlag},
		Description: "gridd — headless Grid server daemon (`grid` + `gridd` + `code-bridge`)",
	}
	gridDesktopTool = Tool{
		Name:        gridDesktopToolName,
		Repo:        releases.GridRepo,
		Description: "Grid desktop app — packaged companion app for macOS (Grid.app) and graphical Linux (AppImage)",
		SkillHint:   "Grid desktop app",
	}
)

// GridProfiles holds the additional independent Grid install profile
// descriptor (`gridd`) outside the 10-tool Roster.
var GridProfiles = []Tool{griddTool}

// tmuxDisplayName is what shll calls its managed shllai/tmux build, so it is not
// mistaken for stock tmux. Display only: binary, paths, repo and manifest key
// stay releases.TmuxBinaryName.
const tmuxDisplayName = "hexokit-tmux"

// tmuxTool describes shll-managed tmux. It is not a Roster entry, a managed
// engine or a command target.
var tmuxTool = Tool{
	Name:    releases.TmuxBinaryName,
	Label:   tmuxDisplayName,
	Repo:    releases.TmuxRepo,
	Tarball: releases.TmuxTarballPattern,
}

// toolkitOrder is the one order every command shows the toolkit in (shll itself
// always comes first and is not included): the Roster, with ManagedEngines
// directly before grid, GridProfiles directly after grid, and managed tmux
// directly before hexokit so the Grid family and HexoKit family each stay
// grouped (engine → CLI → daemon → desktop). Commands take their own subset
// via toolkitTools and never place these entries themselves.
func toolkitOrder() []Tool {
	order := make([]Tool, 0, len(Roster)+len(ManagedEngines)+len(GridProfiles)+1)
	for _, t := range Roster {
		switch t.Name {
		case gridToolName:
			order = append(order, ManagedEngines...)
			order = append(order, t)
			order = append(order, GridProfiles...)
		case hexokitToolName:
			order = append(order, tmuxTool, t)
		default:
			order = append(order, t)
		}
	}
	return order
}

// toolkitTools returns the toolkitOrder entries keep accepts.
func toolkitTools(keep func(Tool) bool) []Tool {
	var out []Tool
	for _, t := range toolkitOrder() {
		if keep(t) {
			out = append(out, t)
		}
	}
	return out
}

// suiteTools is the whole-suite set in toolkit order: Roster, managed tmux and
// ManagedEngines — everything but the opt-in Grid profiles.
func suiteTools() []Tool {
	return toolkitTools(func(t Tool) bool { return !gridProfileHas(t.Name) })
}

// targetTools is every tool a user can name as a target, in toolkit order:
// Roster, ManagedEngines and GridProfiles. Managed tmux is not a target.
func targetTools() []Tool {
	return toolkitTools(func(t Tool) bool { return t.Name != tmuxTool.Name })
}

// toolkitRank is name's position in toolkitOrder, or -1 for shll itself, which
// therefore sorts first.
func toolkitRank(name string) int {
	return slices.IndexFunc(toolkitOrder(), func(t Tool) bool { return t.Name == name })
}

// shllTargetToken is the literal positional argument that selects shll itself as
// an upgrade target for `shll update <tool...>` (e.g. `shll update shll`). shll is
// intentionally NOT in Roster (Roster is the sub-tool list per Constitution III),
// so the self-target name is a named constant rather than a Tool.Name. It is a
// valid target for `update` only — never for `install` (you cannot brew-install
// the running orchestrator). Named per code-quality.md (no magic strings).
const shllTargetToken = "shll"

// shllRepoSlug is the GitHub repository slug for shll under the shllai org
// (github.com/shllai/shll-cli). Distinct from shllTargetToken ("shll"), which
// remains the CLI/target/binary name. Named per code-quality.md.
const shllRepoSlug = "shll-cli"

// shllSelfDescription is the manager-framing one-liner printed for the shll-self
// entry by every command that shows the toolkit. Named per code-quality.md (no
// magic strings).
const shllSelfDescription = "the manager for the HexoKit toolkit"

// shllSelf is the single shared descriptor representing shll ITSELF as a
// displayable entry — the one source of truth reused by every command that shows
// the toolkit as a family (`list`, `doctor`, `install`; `version`/`update`
// already lead with shll via their own self-handling). Each such command PREPENDS
// this descriptor, rendering shll FIRST, then the Roster
// (`shll, fab-kit, gig, wt, idea, tu, hop, grid, grid-desktop, hexokit, hexokit-desktop`).
//
// It reuses the Tool struct shape but is deliberately NOT a Roster entry: Roster
// is the *managed sub-tool* list (Constitution III — Tool Roster Source of Truth),
// and adding shll there would break the roster invariants guarded by
// TestRosterOrder and make install/update/shell-init try to
// operate on the running orchestrator itself (e.g. brew-install the live binary).
// Only Name, Description, and Repo are populated: shll has no managed Formula, no
// own ShellInit to compose (shell-init is the documented exception — its stdout is
// eval'd, Constitution V), and is self-upgraded via update.go's own path rather
// than a Roster Update argv.
//
// shll's version is NOT read from this descriptor; it comes from shllSelfVersion()
// (the package-level version var), never a `shll --version` self-subprocess.
var shllSelf = Tool{
	Name:        shllTargetToken,
	Description: shllSelfDescription,
	Repo:        shllRepoSlug,
	Tarball:     "shll-{os}-{arch}.tar.gz",
	Binaries:    []string{shllTargetToken},
	Symlinks:    []string{shllTargetToken},
}

// shllSelfVersion returns shll's own normalized version for the shll-self entry.
// It reads the package-level version var (set via -ldflags at build time) rather
// than spawning `shll --version` on the running binary: shll is always present (it
// is the running process), so a self-subprocess would be wasteful and circular.
// normalizeVersion gives the same display shape `shll version` uses for its first
// row, so the two surfaces agree.
func shllSelfVersion() string {
	return normalizeVersion(version)
}

// resolveTargets maps positional tool names to a work set, using Roster for
// the valid-name list. It performs NAME validation only — it does not consult
// brew (install-status is layered on by the caller after probing, where brew facts
// already exist), so it makes no subprocess calls and is trivially unit-testable.
//
// Valid targets are the Roster names, shllTargetToken, and the
// legacyAliases keys (e.g. `run-kit` → `hexokit`), which resolve to their canonical
// Roster tool. The args form a SET, not a sequence: selected Tools are returned in
// toolkit order regardless of the order they were supplied, and
// selfSelected reports whether shll itself was named (the caller processes it first,
// before the roster loop). aliased lists the legacy alias tokens the caller passed
// (in the order encountered) so the caller can print a one-line "note: run-kit is now
// hexokit" notice — resolveTargets stays IO-free and does no printing itself.
//
// On ANY unknown arg, it returns a non-nil error naming ALL unknown args (a better
// one-shot fix than reporting only the first) and listing the valid targets; the
// caller writes it to stderr and exits non-zero with no side effects. The error's
// valid-targets list shows CANONICAL names only — legacy aliases are accepted but
// never advertised. A zero-length args slice yields an empty selection,
// selfSelected=false, and no aliases (the caller keeps its whole-roster path).
func resolveTargets(args []string) (selected []Tool, selfSelected bool, aliased []string, err error) {
	// Validate every arg up front; collect unknowns so all are reported at once.
	var unknown []string
	wanted := make(map[string]bool, len(args))
	for _, a := range args {
		if a == shllTargetToken {
			selfSelected = true
			continue
		}
		// Current or legacy alias: resolve to the canonical Roster name. Only legacy
		// aliases are recorded in aliased for the rename notice (`note: rk is now
		// hexokit`); current non-legacy aliases (`xk`) resolve silently. Args form a
		// SET, so a repeated legacy alias token is recorded ONCE.
		if canonical, isLegacy, ok := resolveToolAlias(a); ok {
			if isLegacy && !wanted[canonical] {
				aliased = append(aliased, a)
			}
			wanted[canonical] = true
			continue
		}
		if rosterHas(a) || engineHas(a) || gridProfileHas(a) {
			wanted[a] = true
			continue
		}
		unknown = append(unknown, a)
	}
	if len(unknown) > 0 {
		return nil, false, nil, fmt.Errorf("unknown target%s %s (valid targets: %s)",
			plural(len(unknown)), quoteJoin(unknown), validTargets())
	}

	// Return the selected Tools in toolkit order so the subset is always
	// processed deterministically.
	selected = toolkitTools(func(t Tool) bool { return wanted[t.Name] })
	return selected, selfSelected, aliased, nil
}

// gridProfileHas reports whether name is an extra Grid profile descriptor.
func gridProfileHas(name string) bool {
	for _, t := range GridProfiles {
		if t.Name == name {
			return true
		}
	}
	return false
}

// gridProfileSelection captures the parsed Grid profile targets for
// install, update, uninstall, and doctor.
type gridProfileSelection struct {
	active      bool
	grid        bool
	gridd       bool
	gridDesktop bool
	all         bool
}

// validateAllFlag enforces that --all is paired exclusively with 'grid'.
// Violations return a usage error (exit 2) before any probes or side effects.
func validateAllFlag(cmdName string, all bool, args []string) error {
	if !all {
		return nil
	}
	if len(args) == 0 {
		return &errExitCode{
			code: usageExitCode,
			msg:  fmt.Sprintf("shll %s: --%s requires the 'grid' target (run 'shll %s grid --%s')", cmdName, allFlag, cmdName, allFlag),
		}
	}
	for _, a := range args {
		if a != gridToolName {
			return &errExitCode{
				code: usageExitCode,
				msg:  fmt.Sprintf("shll %s: --%s is only valid with 'grid' alone (got %q)", cmdName, allFlag, a),
			}
		}
	}
	return nil
}

// parseGridProfileArgs validates Grid profile arguments for profile-restricted
// commands (`install`, `uninstall`, `doctor`). Zero args without `--all` yields
// active=false (whole-suite mode). Non-Grid targets fail with an error.
func parseGridProfileArgs(cmdName string, all bool, args []string) (gridProfileSelection, error) {
	if err := validateAllFlag(cmdName, all, args); err != nil {
		return gridProfileSelection{}, err
	}
	if len(args) == 0 {
		return gridProfileSelection{}, nil
	}
	if all {
		return gridProfileSelection{
			active:      true,
			grid:        true,
			gridd:       true,
			gridDesktop: true,
			all:         true,
		}, nil
	}
	var sel gridProfileSelection
	var nonGrid []string
	for _, a := range args {
		switch a {
		case gridToolName:
			sel.grid = true
		case griddToolName:
			sel.gridd = true
		case gridDesktopToolName:
			sel.gridDesktop = true
		default:
			nonGrid = append(nonGrid, a)
		}
	}
	if len(nonGrid) > 0 {
		return gridProfileSelection{}, fmt.Errorf("non-grid target%s %s", plural(len(nonGrid)), quoteJoin(nonGrid))
	}
	sel.active = true
	return sel, nil
}

// engineHas reports whether name is a canonical ManagedEngines tool name.
func engineHas(name string) bool {
	for _, t := range ManagedEngines {
		if t.Name == name {
			return true
		}
	}
	return false
}

// lookupManagedTool returns the Tool matching canonical name across Roster,
// ManagedEngines, and GridProfiles.
func lookupManagedTool(name string) (Tool, bool) {
	if t, ok := rosterTool(name); ok {
		return t, true
	}
	for _, t := range ManagedEngines {
		if t.Name == name {
			return t, true
		}
	}
	for _, t := range GridProfiles {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// rosterHas reports whether name is a Roster tool name. Source of truth is the live
// Roster, so the valid-name list never drifts from the roster itself.
func rosterHas(name string) bool {
	_, ok := rosterTool(name)
	return ok
}

// rosterTool returns the Roster Tool with the given name and true, or the zero Tool
// and false when name is not a roster tool. Source of truth is the live Roster
// (Constitution III), so callers never hardcode a second Tool descriptor — e.g. the
// `shll install` nudge resolves the hexokit Tool this way for its post-run install
// probe, rather than open-coding a formula/name pair.
func rosterTool(name string) (Tool, bool) {
	for _, t := range Roster {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// validTargets returns the comma-separated list of valid target names for an error
// message: shll, then every target tool in toolkit order. Derived from the live
// slices so it stays in sync.
func validTargets() string {
	names := []string{shllTargetToken}
	for _, t := range targetTools() {
		names = append(names, t.Name)
	}
	return strings.Join(names, ", ")
}

// quoteJoin renders a list of names as quoted, comma-separated tokens (e.g.
// `"foo", "bar"`) for the unknown-target diagnostic.
func quoteJoin(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = fmt.Sprintf("%q", n)
	}
	return strings.Join(quoted, ", ")
}

// plural returns "s" when n != 1, for grammatical agreement in diagnostics.
func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
