package entrypoint

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// resetAnchorDir prepares a generated-script directory for a fresh boot: create it if
// absent, then clear its CONTENTS — never the dir itself.
//
// Both generated dirs (~/.yolo/bin/block and ~/.yolo/bin/launch) live under ONE bind-mount
// ANCHOR, mounted from <ws>/.yolo/home/yolo-bin while their parent /home/agent
// is mounted read-only. os.RemoveAll(dir) tries to unlink the anchor top-down, fails EROFS
// on the read-only parent, and leaves every stale child in place — so unblocking a tool
// (dropping curl from blocked_tools) or dropping a pack never took effect on the next
// fresh launch. ClearContents recurses into the children so stale entries ARE removed,
// matching the mount-anchor invariant codified in fsx.go. MkdirAll first so a first-ever
// run (no dir yet, e.g. macos-user) still gets an empty dir.
func resetAnchorDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return ClearContents(dir)
}

// GenerateShims clears the contents of SHIM_DIR and writes one
// blocking/filtering shim per entry in YOLO_BLOCK_CONFIG.
// An absent/empty/unparseable config leaves an empty SHIM_DIR.
// The shim body is the frozen argv-filter contract: message/suggestion text +
// exit code 127. See ShimContent for the exact grammar.
//
// BlockDir (~/.yolo/bin/block) is the BLOCKER dir and is ordered FIRST on PATH — ahead of
// the lazy installers in ~/.yolo/bin/launch, which are SECOND since B2. Interception must
// outrank installation. See Env.LaunchDir.
func GenerateShims(e *Env) error {
	if err := resetAnchorDir(e.BlockDir()); err != nil {
		return err
	}
	if err := generateBlockers(e); err != nil {
		return err
	}
	// The block dir's second writer, AFTER the blockers so a refusal for the same name is
	// already on disk and wins (interceptshims.go).
	if err := GenerateIntercepts(e); err != nil {
		return err
	}
	return generateClaudeSecurityAdapter(e)
}

// generateBlockers writes one blocking/filtering shim per YOLO_BLOCK_CONFIG entry.
//
// The scripts come from RenderBlockers, the one writer the jail, macos-user's bootstrap (which
// is this function on another Env) and `yolo host --` all render through; this function owns
// only what is the jail's: where the entries come from, the PATH a replacement must be on, the
// directory the real grep and find live in, and the block dir the files land in.
func generateBlockers(e *Env) error {
	blockJSON := e.Getenv("YOLO_BLOCK_CONFIG")
	if blockJSON == "" {
		return nil
	}
	decoded, err := jsonx.Decode([]byte(blockJSON))
	if err != nil {
		// Unparseable config -> no shims.
		return nil
	}
	config, ok := decoded.([]any)
	if !ok {
		// A non-list config never occurs in real YOLO_BLOCK_CONFIG (always a
		// JSON array), so we decline to act on it.
		return nil
	}
	agent := agentPath(e)
	scripts := RenderBlockers(config, BlockerRender{
		LookPath: func(bin string) string { return lookPathIn(agent, bin) },
		RealBin:  func(name string) (string, bool) { return jailRealBin(e, agent, name) },
		NoReplacement: func(name, repl string) {
			e.warn("not blocking " + name + ": its replacement " + repl +
				" is not on PATH in this jail, and a block with no working alternative " +
				"removes the capability instead of redirecting it (add " + repl +
				" with `yolo config add install.nix <package> --project` to restore the block)")
		},
		Warn:      e.warn,
		Workspace: e.WorkspaceDir(),
	})
	for _, s := range scripts {
		if err := writeExecutable(filepath.Join(e.BlockDir(), s.Name), s.Content); err != nil {
			return err
		}
	}
	return nil
}

// jailRealBin is the program a jail's filter shim or guard passes an allowed call on to. grep
// and find are the shim bin dir's, as they always were. Any other name (a guard's mv or rm) is
// the shim bin dir's when it is there, else the first on the agent's PATH outside yolo's own
// bin dirs: macOS keeps mv and rm in /bin while its shim bin dir is /usr/bin. Nothing found
// skips the entry with a line, since a guard with nothing behind it would break the tool.
func jailRealBin(e *Env, agent, name string) (string, bool) {
	p := e.ShimBinPath() + "/" + name
	if name == "grep" || name == "find" || isExecutableFile(p) {
		return p, true
	}
	block, launch := filepath.Clean(e.BlockDir()), filepath.Clean(e.LaunchDir())
	var dirs []string
	for _, d := range strings.Split(agent, ":") {
		if c := filepath.Clean(d); d != "" && c != block && c != launch {
			dirs = append(dirs, d)
		}
	}
	if found := lookPathIn(strings.Join(dirs, ":"), name); found != "" {
		return found, true
	}
	e.warn("not guarding " + name + ": there is no " + name + " on this jail's PATH to pass " +
		"allowed calls on to; add it with `yolo config add install.nix coreutils --project`")
	return "", false
}

// BlockerScript is one blocked tool's generated script: the file name it is written under in a
// block dir, and its body.
type BlockerScript struct {
	Name    string
	Content string
}

// BlockerRender is what RenderBlockers needs from the place the scripts are for.
type BlockerRender struct {
	// LookPath finds a binary on the PATH the agent will have, "" when it is not there. It
	// answers the `replacement` rule.
	LookPath func(bin string) string
	// RealBin names the real `grep` or `find` a filter shim (or an allowed invocation) execs,
	// asked for those two names only. ok=false skips the entry: the caller found no real binary
	// to pass the allowed invocations to, and has said so itself.
	RealBin func(name string) (path string, ok bool)
	// Behind, when set, names the program behind every OTHER blocked name — where that name
	// resolves on the agent's PATH without the block dir, "" when nothing does — and is what the
	// shim runs under YOLO_BYPASS_SHIMS=1 (or, with "", says nothing is installed there and exits
	// 127). It changes only what the hatch does: such an entry stays an unconditional block, its
	// block_flags and allow_flags read exactly as without it.
	//
	// Nil keeps the script every jail has written: past the refusal it runs nothing, so the hatch
	// exits 0 having done nothing. `yolo host --` sets it (HE-D12,
	// docs/reference/host-agent-environment.md); the jail's boot does not yet, which HE-D12 states.
	Behind func(name string) string
	// NoReplacement is told of an entry skipped because its replacement is not on that PATH.
	// The words are the caller's: the next step differs (a jail adds the replacement to
	// `packages`, a host launch installs it or names its folder in `host_path`).
	NoReplacement func(name, replacement string)
	// Warn receives every other line: the malformed flag patterns an entry carried.
	Warn func(string)
	// Workspace is the workspace a guard entry (one with `guard`, guardshim.go) protects, at
	// the spelling the agent's shell sees: /workspace in a container jail, the real path under
	// macos-user, the launch directory for `yolo host --`. Empty skips every guard, with a line.
	Workspace string
}

// RenderBlockers renders the normalized blocked-tool list (YOLO_BLOCK_CONFIG's shape:
// config.NormalizeBlockedToolsWith's output) into one script per entry, in list order. It
// writes nothing; every decision about an entry is here, so a jail and a host launch cannot
// disagree about what one entry blocks.
//
// A later entry for a name an earlier one already rendered replaces it, as a second write of the
// same file in the block dir always did.
func RenderBlockers(entries []any, r BlockerRender) []BlockerScript {
	var out []BlockerScript
	index := map[string]int{}
	for _, item := range entries {
		s, ok := renderBlocker(item, r)
		if !ok {
			continue
		}
		if i, seen := index[s.Name]; seen {
			out[i] = s
			continue
		}
		index[s.Name] = len(out)
		out = append(out, s)
	}
	return out
}

// renderBlocker is RenderBlockers for one entry; ok=false writes nothing for it.
func renderBlocker(item any, r BlockerRender) (BlockerScript, bool) {
	warn := r.Warn
	if warn == nil {
		warn = func(string) {}
	}
	cfg, ok := item.(*jsonx.OrderedMap)
	if !ok {
		// Non-object entry: real configs are arrays of objects; skip
		// defensively.
		return BlockerScript{}, false
	}
	name, ok := stringValue(cfg, "name")
	if !ok || name == "" {
		return BlockerScript{}, false // a nameless entry has no shim to write
	}
	if !packdecl.ValidBinName(name) {
		// The shim is FILED at filepath.Join(BlockDir, name), and this list arrives
		// from the assembled config whose workspace half is agent-editable — a name
		// carrying ".." would write an executable outside the anchor into the jail's
		// persistent home. ValidateConfig refuses it upstream; this is the
		// writer-side half.
		return BlockerScript{}, false
	}
	// Default message when the entry supplies none.
	msg := "Error: tool " + name + " is blocked in this project."
	if v, present := cfg.Get("message"); present {
		if s, isStr := v.(string); isStr {
			msg = s
		}
	}
	if guard, _ := stringValue(cfg, "guard"); guard != "" {
		return renderGuard(name, guard, r, warn)
	}
	sug := ""
	if v, present := cfg.Get("suggestion"); present {
		if s, isStr := v.(string); isStr {
			sug = s
		}
	}
	// A BLOCKER WHOSE REPLACEMENT IS ABSENT IS JUST BREAKAGE. The default
	// entries block `grep -r` and `find` and tell the agent to use `rg` and
	// `fd` — which is sound advice on the container backends, where the image
	// BAKES both, and false on macos-user, which bakes nothing: there the tool
	// comes from `packages:` or not at all. Measured 2026-09-04 on a real Mac
	// launch whose `packages:` held only `just` and `fzf`: the shims were
	// generated, `grep -r` exited 127, and the suggestion named a binary that
	// did not exist. That is worse than not blocking — the agent loses the
	// capability AND is sent somewhere empty.
	//
	// So a blocker declaring a `replacement` is generated only when that binary
	// is on the PATH the agent will actually have. An entry with no
	// `replacement` always generates, which is every custom entry a user has
	// ever written: the gate is opt-in by declaration, so no existing config
	// changes behaviour.
	if repl, present := stringValue(cfg, "replacement"); present && repl != "" &&
		(r.LookPath == nil || r.LookPath(repl) == "") {
		if r.NoReplacement != nil {
			r.NoReplacement(name, repl)
		}
		return BlockerScript{}, false
	}
	realBin := ""
	if name == "grep" || name == "find" {
		p, ok := "", false
		if r.RealBin != nil {
			p, ok = r.RealBin(name)
		}
		if !ok {
			return BlockerScript{}, false
		}
		// Quoted, because a host launch's real grep can live in a folder whose name a shell
		// would split. shquote.Quote leaves a plain path bare, so the jail's `/bin/grep` is
		// byte-for-byte what it was.
		realBin = shquote.Quote(p)
	}
	var hatch []string
	if realBin == "" && r.Behind != nil {
		hatch = bypassHatch(name, r.Behind(name))
	}
	blockFlags := stringList(cfg, "block_flags")
	allowFlags := stringList(cfg, "allow_flags")
	// ShimContent drops a flag pattern carrying shell syntax (see its docstring:
	// a `case` glob cannot be quoted, so it is validated). Saying so here is the
	// half ShimContent cannot do — it has no Env — and a rule that silently
	// evaporates is a rule the author will keep believing in.
	for _, key := range []struct {
		name string
		pats []string
	}{{"block_flags", blockFlags}, {"allow_flags", allowFlags}} {
		if _, dropped := safeCasePatterns(key.pats); len(dropped) > 0 {
			warn("ignoring " + strconv.Itoa(len(dropped)) + " malformed " + key.name +
				" pattern(s) on blocked tool " + name + " (" + strings.Join(dropped, ", ") +
				"): a flag pattern may only carry letters, digits and -_.,:=+@%/^!?*[] — " +
				"anything else would be spliced into the shim as shell syntax")
		}
	}
	return BlockerScript{Name: name, Content: ShimContent(msg, sug, realBin, hatch, blockFlags, allowFlags)}, true
}

// bypassHatch is what an unconditional block with no real grep or find runs under
// YOLO_BYPASS_SHIMS=1: the program behind it, quoted (a host's can sit in a folder a shell would
// split), or, with nothing behind it, the intercept's own answer for that case
// (InterceptShimContent): say so, and exit 127 as a shell does for a command it cannot find.
func bypassHatch(name, behind string) []string {
	if behind != "" {
		return []string{"exec " + shquote.Quote(behind) + ` "$@"`}
	}
	return []string{
		echoStderr("", "YOLO_BYPASS_SHIMS is set, and no "+name+" is installed behind this block, "+
			"so there is nothing to run"),
		"exit 127",
	}
}

// echoStderr renders one `echo <literal> >&2` line at the given indent, with the
// literal shquote'd into a single bare argv word.
//
// One function for all six echo splices on purpose: the injection it closes was six
// copies of the same `echo "`+v+`"` expression, and a fix applied to five of them
// would have left the sixth exploitable with the test suite green.
func echoStderr(indent, text string) string {
	return indent + "echo " + shquote.Quote(text) + " >&2"
}

// caseGlobSafe reports whether r may appear in a generated `case` pattern.
//
// An ALLOWLIST, because the interesting characters here are the ones nobody has
// thought of yet: the emitted pattern sits between `      ` and `)` in a case arm, so
// any rune that can end the pattern list (`)`), end the arm (`;`), or start a command
// (`$`, backtick, `&`, newline, a quote) turns the rest of the value into script.
//
// The set is "what a command-line flag pattern is made of" plus the four glob
// metacharacters the shipped rules use: `-*[rR]*` needs `*`, `[` and `]`, and `?`
// comes with them. `|` is EXCLUDED although it is harmless in a pattern, because the
// generator uses it as the pattern SEPARATOR — a value carrying one would silently
// become two rules.
func caseGlobSafe(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("-_.,:=+@%/^!?*[]", r)
}

// safeCasePatterns splits patterns into those safe to splice into a `case` arm and
// those dropped for carrying shell syntax. Order is preserved; nil in, nil out.
//
// Per-PATTERN, not per-entry: a blocked-tool entry whose second flag is malformed
// keeps blocking on its first. Dropping the whole entry would answer an injection
// attempt by removing the guardrail, which is the wrong direction.
func safeCasePatterns(patterns []string) (kept, dropped []string) {
	for _, p := range patterns {
		if p == "" || strings.IndexFunc(p, func(r rune) bool { return !caseGlobSafe(r) }) >= 0 {
			dropped = append(dropped, p)
			continue
		}
		kept = append(kept, p)
	}
	return kept, dropped
}

// ShimContent renders the shim script body. Two flavors:
//   - Filter shim (blockFlags non-empty AND realBin set): inspect argv against
//     the glob patterns and only exit 127 when one matches, else exec the real
//     binary. Long-option exact matches (--foo) come first, then a `--*` skip
//     so unrelated long options pass, then the short patterns.
//   - Unconditional block: exit 127 with the message (and exec realBin after,
//     only if realBin is set). With no realBin, hatch is what a YOLO_BYPASS_SHIMS=1
//     run reaches past the refusal instead (bypassHatch), and nil is nothing at all.
//
// THE FROZEN CONTRACT IS WHAT THE SHIM DOES, NOT HOW ITS LITERALS ARE QUOTED. This
// docstring used to read "msg/sug are embedded verbatim inside `echo \"...\"` — no
// shell escaping (the frozen contract)", and that sentence described a SHELL
// INJECTION: a message of `oops"; touch /pwn; echo "done` closed the echo and the
// `touch` ran (demonstrated 2026-09-03, fixed 2026-09-05). Every value here arrives
// from YOLO_BLOCK_CONFIG, whose workspace half is agent-editable, and on the
// macos-user backend these shims are generated into the `_yolojail` HOST account's
// home to be run as that account — the one call site that leaves a container.
//
// The two kinds of value take two different treatments, because they are two
// different things in shell:
//
//   - msg/sug are STRING LITERALS. They take shquote.Quote and land as a WHOLE ARGV
//     WORD after `echo` — the bare position the splice contract on
//     npmLauncherTemplate requires, since a Quote'd value cannot go inside `"…"`
//     (the emitted single quotes would become data). "Suggestion: " is prepended in
//     Go BEFORE quoting rather than left in the template, because a sentinel must
//     not appear mid-word. The bytes reaching stderr are unchanged.
//   - blockFlags/allowFlags are GLOB PATTERNS in a `case` arm. Quoting them is not
//     available: it would make the shipped `-*[rR]*` literal and silently unblock
//     `grep -rn`. They are VALIDATED instead — safeCasePatterns drops anything
//     outside the glob vocabulary, the same writer-side shape the `name` field
//     already has. GenerateShims warns about what it dropped.
//
// The emitted grammar is otherwise untouched: same lines, same order, same `>&2`,
// same exit 127.
func ShimContent(msg, sug, realBin string, hatch []string, blockFlags, allowFlags []string) string {
	// The dropped lists are discarded HERE and reported THERE: GenerateShims calls
	// safeCasePatterns a second time purely to warn about what this call will drop,
	// naming the tool and the patterns (see its loop over block_flags/allow_flags).
	// ShimContent has no Env and so cannot report; duplicating the validation is the
	// price of keeping the content generator pure.
	blockFlags, _ = safeCasePatterns(blockFlags)
	allowFlags, _ = safeCasePatterns(allowFlags)
	var lines []string
	// ALLOW WINS OVER BLOCK, and it is scanned FIRST because a single allowed flag
	// exempts the whole invocation — `find -maxdepth 1 …` is one command, not a
	// sequence of args each judged alone. Scanning for it up front also means the
	// block loop below never has to know about exceptions.
	//
	// EXTENSION POINT, WIRED AND UNUSED (2026-09-04). No shipped entry sets
	// allow_flags; it exists because the shape of the next rule is already visible —
	// "block find UNLESS it carries a depth limit" — and `block_flags` alone cannot
	// express it, since it matches on PRESENCE and there is no negated form. Adding
	// the mechanism now and changing no behaviour is deliberate: the refactor that
	// moved these rules into a pack is not the place to also change which rules there
	// are (extension-point-principle.md — design the extension point when you build
	// the first instance, wire the one edge you need).
	allowScan := func() []string {
		if len(allowFlags) == 0 {
			return nil
		}
		return []string{
			`  for arg in "$@"; do`,
			`    case "$arg" in`,
			"      " + strings.Join(allowFlags, "|") + ") exec " + realBin + ` "$@" ;;`,
			"    esac",
			"  done",
		}
	}
	if len(blockFlags) > 0 && realBin != "" {
		var longExact, shortPatterns []string
		for _, p := range blockFlags {
			if strings.HasPrefix(p, "--") {
				longExact = append(longExact, p)
			} else {
				shortPatterns = append(shortPatterns, p)
			}
		}
		lines = append(lines, "#!/bin/sh")
		lines = append(lines, `if [ -z "$YOLO_BYPASS_SHIMS" ]; then`)
		lines = append(lines, allowScan()...)
		lines = append(lines, `  for arg in "$@"; do`)
		lines = append(lines, `    case "$arg" in`)
		if len(longExact) > 0 {
			lines = append(lines, "      "+strings.Join(longExact, "|")+")")
			lines = append(lines, echoStderr("        ", msg))
			if sug != "" {
				lines = append(lines, echoStderr("        ", "Suggestion: "+sug))
			}
			lines = append(lines, "        exit 127")
			lines = append(lines, "        ;;")
		}
		lines = append(lines, "      --*)")
		lines = append(lines, "        : ;;")
		if len(shortPatterns) > 0 {
			lines = append(lines, "      "+strings.Join(shortPatterns, "|")+")")
			lines = append(lines, echoStderr("        ", msg))
			if sug != "" {
				lines = append(lines, echoStderr("        ", "Suggestion: "+sug))
			}
			lines = append(lines, "        exit 127")
			lines = append(lines, "        ;;")
		}
		lines = append(lines, "    esac")
		lines = append(lines, "  done")
		lines = append(lines, "fi")
		lines = append(lines, "exec "+realBin+` "$@"`)
		lines = append(lines, "")
	} else {
		lines = append(lines, "#!/bin/sh")
		lines = append(lines, `if [ -z "$YOLO_BYPASS_SHIMS" ]; then`)
		if realBin != "" {
			// An always-block entry with exceptions: "refuse, unless the invocation
			// carries one of these". This is the arm `find` would use to become
			// "blocked unless depth-limited" — see OQ-GR-1.
			lines = append(lines, allowScan()...)
		}
		lines = append(lines, echoStderr("  ", msg))
		if sug != "" {
			lines = append(lines, echoStderr("  ", "Suggestion: "+sug))
		}
		lines = append(lines, "  exit 127")
		lines = append(lines, "fi")
		if realBin != "" {
			lines = append(lines, "exec "+realBin+` "$@"`)
		} else {
			lines = append(lines, hatch...)
		}
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

// GenerateAgentLaunchers writes one lazy install-and-update launcher per pack `program`
// contribution into the LAUNCH dir (~/.yolo/bin/launch), which is ordered SECOND on PATH
// since B2 — ahead of the install prefixes, so the launcher mediates every invocation.
// npm vs native launcher body is driven by the pack's install declaration.
//
// EVERY program contribution, not the first: a pack declaring `shellcheck` and `shfmt`
// gets two launchers. The loop is nested (packs × their installs) because
// InstallContributions is plural — it used to return on the first match, so the second
// binary of any two-tool pack silently never installed while the host path reported both.
//
// It no longer skips a name a blocked-tool shim owns, and that is the point of the split
// rather than an omission. The two dirs cannot collide, so a tool that is BOTH blocked and
// declared as a pack `program` gets a blocker in ~/.yolo/bin/block (first on PATH) and a
// launcher in ~/.yolo/bin/launch (second) — and the blocker wins by position, which is the
// correct outcome and is why the two dirs stay in that order under B2. Previously the launcher was simply never written, so a config that later
// unblocked the tool left it with no installer until the next boot.
//
// This is also the FIRST generator to write into the launcher dir, so it owns the
// contents-only reset (the same contract GenerateShims has for the shim dir); the
// package-manager launchers below are additive and must run after it.
func GenerateAgentLaunchers(e *Env) error {
	launcherDir := e.LaunchDir()
	if err := resetAnchorDir(launcherDir); err != nil {
		return err
	}
	// The floor-pending records are this generation's and no other's (writeFloorPending), so
	// they are cleared with the launchers they belong to.
	if err := resetAnchorDir(e.FloorPendingDir()); err != nil {
		return err
	}
	// The bound launchers' own dir is this generation's too (PrivateClientDir).
	if err := resetAnchorDir(e.PrivateClientDir()); err != nil {
		return err
	}
	stampDir := filepath.Join(e.Home, ".cache", "yolo-agent-stamps")
	// B2's generation-time collision check, computed ONCE for the whole loop: the probe
	// path and the declared mise set are the same for every pack. See launchercollision.go
	// for why the scope is what it is — a wider one turns evergreen off silently.
	probePath, miseBins := imageProbePath(e), declaredMiseBins(e)
	// The host's fork decisions (ForkBuildsEnv), read ONCE, like the capture store: every source
	// launcher bakes its own bin's.
	forks := forkDeliveries(e)
	// And its patched-extension decisions (PatchedTreesEnv): the launchers of a pack that owns a
	// tree with nothing to serve stop before exec (PPX-D18).
	trees := patchedTrees(e)

	// The keeper's bound private HTTP clients (PrivateHTTPClientsEnv), read ONCE: a bound bin's
	// launcher starts only the shipped bootstrap, never its ordinary installer.
	privateClients, err := privateClientBindings(e)
	if err != nil {
		return err
	}

	packs, err := LoadJailPacks(e)
	if err != nil {
		return err
	}
	// The yolo-INSTALLED MCP server set, computed ONCE for the same reason the probe
	// path is: it is jail-global, not per-pack. §3.5 phrases the scope per agent ("an agent
	// whose config names that server"), and in this tree that narrowing is the identity —
	// YOLO_MCP_SERVERS is one composed table, and every agent's surface renders from it. See serverrefresh.go's header for where a
	// per-agent set would enter if that ever changes.
	servers := ServerRefreshSpecs(e, packs)
	// A SERVER TAKES ITS AGENT'S TRIGGER (§3.5, OQ-PD12a): the program a pack's `mcp` server runs
	// is installed and refreshed by every agent's launcher before that agent execs, so its own
	// launcher, which the agent starts at connect time, moves nothing on its own invocation and
	// refreshes no servers. A program the refresh does not carry keeps its own trigger.
	serverBins := map[string]bool{}
	for _, inst := range packMCPServerPrograms(e, packs) {
		serverBins[inst.Bin] = true
	}
	for _, p := range packs {
		// HonoredInstalls refuses NOTHING, and the discarded second return is always nil.
		// It used to apply an origin gate per contribution — a fetched pack kept its npm
		// install and lost only its curl-piped installer — and OQ-TP9
		// (docs/reference/trust-paths.md, 2026-09-04) deleted that, because `npm install -g`
		// from the same fetched tree runs `postinstall` ungated: the set refused one path
		// to arbitrary in-jail execution while permitting another. So there is no staging-
		// time refusal to have been reported either; what replaced the gate is disclosure
		// at launch (packload.FootprintOf, run.notePackHostAccess).
		//
		// What survives is the per-contribution SHAPE, and the loop below still depends on
		// it: one launcher per `program`, npm and installer alike. A caller that collapsed
		// this slice to one decision per pack would drop launchers a pack asked for —
		// TestBothInstallShapesGetALauncher (launcherdir_test.go) is that pin.
		installs, _ := p.HonoredInstalls()
		gate := treeGateFor(trees, p.Name)
		// When the user wants this pack's pre-launch refresh run (OQ-PD30): keyed by the pack,
		// as UPDATES_ENABLED is, so every program of one pack refreshes on one timing.
		timing := agentUpdatesRefreshTiming(e, p.Name)
		for i := range installs {
			inst := &installs[i]
			inst.Gate = gate
			inst.RefreshTiming = timing
			if !packdecl.ValidBinName(inst.Bin) {
				// The launcher is FILED at filepath.Join(LaunchDir, bin); a traversal
				// bin would write outside the anchor into the jail's persistent home.
				// LoadJailPacks makes the manifest refusal fatal before this can run —
				// this is defense-in-depth for a caller that bypasses the loader.
				continue
			}
			inst.VersionCompatibility, err = selectedProgramCompatibility(p, inst)
			if err != nil {
				return err
			}
			// A BOUND PRIVATE CLIENT IS DECIDED FIRST, before the shadow and platform declines
			// below: a bound bin is written as its bootstrap or fails the boot, and is never left
			// to a mise tool or image binary of the same name (the private route never falls back).
			if binding, bound := privateClients[inst.Bin]; bound {
				launcherPath := filepath.Join(launcherDir, inst.Bin)
				if pathExists(launcherPath) {
					continue
				}
				// The bootstrap starts the verified entrypoint with the caller's arguments only: a
				// bin with launch flags is refused rather than started without them.
				for _, autonomy := range []bool{true, false} {
					if flags := packload.LaunchFlagsFor(packs, autonomy)[inst.Bin]; len(flags) > 0 {
						return fmt.Errorf("private HTTP client %s: its packs declare launch flags for it (%s), which its private bootstrap does not carry; remove them or the client's env contribution naming the front, then stop the jail and rerun yolo", inst.Bin, strings.Join(flags, " "))
					}
				}
				// A blocked name stays blocked: the private dir goes ahead of the block dir after
				// activation, so a bound bin that is also a blocked tool is refused, not bypassed.
				if pathExists(filepath.Join(e.BlockDir(), inst.Bin)) {
					return fmt.Errorf("private HTTP client %s is also a blocked tool in this jail; unblock it or remove the client's env contribution naming the front, then stop the jail and rerun yolo", inst.Bin)
				}
				for _, path := range []string{launcherPath, filepath.Join(e.PrivateClientDir(), inst.Bin)} {
					if err := writeExecutable(path, privateClientLauncher(binding)); err != nil {
						return err
					}
				}
				continue
			}
			// B2: no launcher for a name the image (or a declared mise tool) already
			// provides. Under the pre-B2 PATH this was unrepresentable — the launch dir
			// sat after /bin — and this check is what replaces that position with a
			// decision. It WARNS rather than staying silent: a pack asked for a program
			// and did not get a launcher, which is exactly the kind of omission that
			// otherwise gets discovered as a tool mysteriously running the wrong version.
			if why := launcherShadows(inst.Bin, probePath, miseBins); why != "" {
				e.warn("pack " + p.Name + ": no launcher for " + inst.Bin + " — " + why +
					", and a lazy installer must never shadow it (drop the `program`'s \"via\" " +
					"if asserting the binary is present is what you meant)")
				continue
			}
			// The PLATFORM axis of the same question, asked second on purpose
			// (launchercollision.go carries the order's reasoning). A launcher for a program
			// whose vendor publishes no build here installs nothing and can only fail: it
			// used to be written anyway, so an arm64 Linux jail selecting `omp` met the
			// vendor's own `unsupported platform linux-arm64` refusal the first time the
			// agent was used, on a fact the manifest could have stated. runtime.GOOS/GOARCH
			// is the jail's own platform because this binary IS the jail's — nothing here
			// may take it from the environment, or a wrong answer becomes configurable.
			if why := inst.UnpublishedReason(runtime.GOOS, runtime.GOARCH); why != "" {
				e.warn("pack " + p.Name + ": no launcher for " + inst.Bin + " — " + why)
				continue
			}
			launcherPath := filepath.Join(launcherDir, inst.Bin)
			if pathExists(launcherPath) {
				// Two packs claiming one bin name. The footprint check refuses this on the
				// host (`program` is CombineExclusive by bin); first-writer-wins keeps the
				// jail deterministic if it ever gets here anyway. It also covers a pack
				// that repeats one bin across two of its OWN contributions.
				continue
			}
			updates, launcherSet := agentUpdatesAllows(e, p.Name), servers
			if serverBins[inst.Bin] {
				updates, launcherSet = false, launcherServers{}
			}
			sandboxNative := e.Getenv("YOLO_DARWIN_WORKSPACE") != ""
			sandboxContext := ""
			if sandboxNative {
				sandboxContext = e.Getenv(paths.MacosUserTmpdirContextEnv)
			}
			var launcher string
			switch inst.Kind {
			case "npm":
				segments := npmAgentLauncherSegmentsWithTmpdir(p.Name, inst, stampDir, receiptsFile(e),
					updates, launcherSet, launchFlagsFor(e, packs, inst.Bin), sandboxContext, sandboxNative, func(token string) string {
						return e.programCaptureShell(inst.Bin, inst.Package, token)
					})
				prefix := nodeExecPrefix(inst.NodeFloor)
				launcher = strings.Join(segments, prefix)
				// AR-L5: a declared floor nothing met at generation leaves the render's segments
				// behind, for the provisioning stage to join with the interpreter it installs.
				if inst.NodeFloor != "" && prefix == "" {
					if err := writeFloorPending(e, inst.Bin, inst.NodeFloor, segments); err != nil {
						return err
					}
				}
			case "native":
				launcher = nativeAgentLauncherWithTmpdir(p.Name, inst, stampDir, receiptsFile(e), capturesDir(e),
					updates, launcherSet, launchFlagsFor(e, packs, inst.Bin), sandboxContext, sandboxNative)
			case packdecl.InstallKindSource:
				// A FORK's program (docs/reference/forked-programs-as-packs.md): built from source
				// in a sealed capture jail on the host, and materialized here from the store key
				// the host handed over (forklauncher.go). The base's upstream delivery is NOT a
				// fallback, because a jail that ran the upstream program under the fork's name
				// would be the wrong program looking like the right one.
				segments := sourceAgentLauncherSegmentsWithTmpdir(inst, sourceDeliveryFor(forks, inst, p.Name), stampDir,
					forkKeyDir(e), receiptsFile(e), capturesDir(e), updates, launcherSet,
					launchFlagsFor(e, packs, inst.Bin), sandboxContext, sandboxNative)
				prefix := nodeExecPrefix(inst.NodeFloor)
				launcher = strings.Join(segments, prefix)
				// AR-L5, as for an npm launcher: a floor nothing met at generation is joined in by
				// the provisioning stage once it has installed an interpreter.
				if inst.NodeFloor != "" && prefix == "" {
					if err := writeFloorPending(e, inst.Bin, inst.NodeFloor, segments); err != nil {
						return err
					}
				}
			case packdecl.InstallKindBrew:
				// A HOMEBREW TAP program (docs/design/private-tap-programs.md PT-D5): the host
				// fetched and verified the binary and delivered it read-only (bind mount at
				// /run/yolo/tap-programs/<bin> on containers, or staged copy under
				// YOLO_TAP_PROGRAMS_DIR on macos-user). The launcher never fetches (PT-P4).
				var brewFlags []string
				if inj := launchFlagsFor(e, packs, inst.Bin); inj != nil {
					brewFlags = inj.Flags
				}
				launcher = brewTapLauncher(inst, brewFlags)
			default:
				// UNREACHABLE from the boot path: LoadJailPacks reads manifests tolerantly,
				// and DecodeTolerant drops a `program` whose `via` this build does not know
				// before it can reach here (program-delivery.md §6.2). This branch is
				// defense-in-depth for a hand-built Install value, and it warns rather than
				// dropping silently — a declared binary with no launcher and no message is
				// the failure mode the plural-installs bug already cost once.
				e.warn(fmt.Sprintf(
					"yolo-entrypoint: pack %s: no launcher for %q — unknown install kind %q",
					p.Name, inst.Bin, inst.Kind))
				continue
			}
			if err := writeExecutable(launcherPath, launcher); err != nil {
				return err
			}
		}
	}
	return privateLaunchersWritten(launcherDir, e.PrivateClientDir(), privateClients)
}

// npmAgentLauncher renders the npm lazy-install launcher for one `program via npm`
// contribution.
//
// The declared package string is split here rather than in the shell, because the template
// needs both halves in DIFFERENT places (see npmspec.go): the name indexes node_modules
// and is the only thing `npm view` accepts, while the install spec is the name plus
// whatever selector the pack asked for. Splitting it in bash would mean re-deriving npm's
// scoped-package rule in a launcher that has to keep working when the pack author gets it
// slightly wrong.
//
// EVERY VALUE IS shquote'd — see the splice contract on npmLauncherTemplate. `flags` takes
// Join rather than Quote because it is a LIST that must reach npm as several argv words;
// Join quotes each word and leaves only the separating spaces splittable, which is the one
// place in these templates where word splitting is intended rather than tolerated. The
// trailing space is the template's, not the value's: the sentinel is glued to
// `--prefer-online`, so an empty list must render nothing at all.
//
// __YOLO_PINNED__ IS THE ONE QUOTING CALL NO TEST CAN KILL, and that is a property of the
// value rather than a gap: `pinned` is the string "0" or "1", decided three lines up from a
// bool, so Quote is the identity on every input it can ever receive. It is quoted anyway so
// the contract has no exemptions for a reader to memorize; a mutation run will report it as
// a survivor, and that report is correct.
//
// pack is the name of the pack that declares inst, which the launcher's line for an install that
// lands nowhere names (packOwnerLine).
func npmAgentLauncher(pack string, inst *packdecl.Install, stampDir, receiptsPath string,
	updates bool, servers launcherServers, flags *packload.LaunchInjection) string {
	return strings.Join(npmAgentLauncherSegments(pack, inst, stampDir, receiptsPath, updates, servers, flags),
		nodeExecPrefix(inst.NodeFloor))
}

// npmAgentLauncherSegments is npmAgentLauncher split at every place the exec prefix goes, so
// joining the segments with a prefix IS the launcher rendered with it, byte for byte. It exists
// for AR-L5 (docs/reference/agent-program-runtimes.md): a launcher whose declared floor resolved to
// nothing at generation keeps these segments (writeFloorPending), and the provisioning stage joins
// them with the interpreter it has just installed (RegenerateFloorLaunchers), so every other byte
// of the regenerated launcher is the one the boot rendered.
//
// The split point is a token no value can hold: random per render, so a pack value that happens
// to spell the template's sentinel cannot become a place the interpreter is spliced.
func npmAgentLauncherSegments(pack string, inst *packdecl.Install, stampDir, receiptsPath string,
	updates bool, servers launcherServers, flags *packload.LaunchInjection, prepared ...func(string) string) []string {
	return npmAgentLauncherSegmentsWithTmpdir(pack, inst, stampDir, receiptsPath, updates, servers, flags, "", false, prepared...)
}

func npmAgentLauncherSegmentsWithTmpdir(pack string, inst *packdecl.Install, stampDir, receiptsPath string,
	updates bool, servers launcherServers, flags *packload.LaunchInjection, sandboxContext string, sandboxNative bool,
	prepared ...func(string) string) []string {
	token := execPrefixToken()
	binName := inst.Bin
	pkgName, pkgVersion := splitNpmSpec(inst.Package)
	pinned := "0"
	if npmSpecIsPinned(pkgVersion) {
		pinned = "1"
	}
	extraFlags := shquote.Join(inst.Flags)
	if extraFlags != "" {
		extraFlags += " "
	}
	captureInstall := ""
	if len(prepared) > 0 {
		captureInstall = prepared[0](token)
	}
	// launchFlagSplices rides on the END of every pair list rather than being spelled out
	// three times: DP-B44's two sentinels are the same in all three templates, and a
	// carrier that forgot one would drop a pack's flags silently.
	r := strings.NewReplacer(append([]string{
		"__YOLO_BIN__", shquote.Quote(binName),
		"__YOLO_PACK__", shquote.Quote(pack),
		"__YOLO_PKG__", shquote.Quote(pkgName),
		"__YOLO_SPEC__", shquote.Quote(npmInstallSpec(pkgName, pkgVersion)),
		"__YOLO_CAPTURE_INSTALL__", captureInstall,
		"__YOLO_PINNED__", shquote.Quote(pinned),
		"__YOLO_STAMP_DIR__", shquote.Quote(stampDir),
		"__YOLO_EXTRA__", extraFlags,
		"__YOLO_UPDATES_ENABLED__", shquote.Quote(boolFlag(updates)),
		"__YOLO_HAS_UPDATE_VERB__", shquote.Quote(boolFlag(len(inst.UpdateVerb) > 0)),
		// Join for the same reason `flags` above takes it: a LIST that must reach the
		// program as several argv words, landing in the bare `UPDATE_VERB=(…)`.
		"__YOLO_UPDATE_VERB__", shquote.Join(inst.UpdateVerb),
		"__YOLO_RECEIPTS_FILE__", shquote.Quote(receiptsPath),
		"__YOLO_RECEIPT_HEAD__", shquote.Quote(receiptPrefix("npm", binName, inst.Package)),
		// The BAKED server set (§3.5's transitive half). ENABLED is the "is there any
		// yolo-installed server at all" bit, so a jail with none carries no refresh call.
		"__YOLO_SERVERS_ENABLED__", shquote.Quote(boolFlag(!servers.empty())),
		"__YOLO_SERVERS_NPM__", shquote.Quote(servers.npm),
		// THE RESOLVED INTERPRETER, as an exec PREFIX rather than a variable, and that shape is
		// what keeps the no-floor case byte-identical: an empty prefix leaves the line exactly
		// `exec "$REAL_BIN" …` (docs/reference/agent-program-runtimes.md, "The launcher", which makes
		// byte-identity a test rather than an intention).
		//
		// A declared floor that resolves to NOTHING also renders empty here. The refusal for that
		// case is the launch's ("The refusal", same doc), not this generator's — a content generator that refused
		// would refuse during `yolo check`, which is an observe verb.
		//
		// Spliced as the split token here; npmAgentLauncher joins the segments with the prefix.
		"__YOLO_EXEC_PREFIX__", token,
		// The gate a patched extension this agent loads puts on it (patchedtrees.go, PPX-D18).
		"__YOLO_TREE_GATE__", shquote.Quote(inst.Gate),
	}, append(append(append(append(launchFlagSplices(flags), useInstalledSplices(binName, pack)...), refreshSplices(inst.Refresh, inst.RefreshTiming)...), modelMenuSplices(inst.ModelMenu)...), startupSplicesWithTmpdir(inst, true, sandboxContext, sandboxNative)...)...)...)
	return strings.Split(r.Replace(npmLauncherTemplate), token)
}

// nodeExecPrefix renders the resolved interpreter as a shell-quoted word plus one space, or "".
//
// Quoted for the splice contract every other value here obeys: the path lands in a BARE argv
// position, so a directory with a space in it must not become two words. The trailing space is part
// of the value rather than the template, because the template must read `exec "$REAL_BIN"` unchanged
// when there is no prefix — putting the space in the template would leave `exec  "$REAL_BIN"` and
// break the byte-identity the no-floor case is pinned on.
func nodeExecPrefix(floor string) string {
	return execPrefixFor(ResolveNodeForFloor(floor))
}

// execPrefixFor is nodeExecPrefix for an interpreter already resolved: "" for none.
func execPrefixFor(node string) string {
	if node == "" {
		return ""
	}
	return shquote.Quote(node) + " "
}

// nativeAgentLauncher renders the installer-URL launcher for one `program via native`
// contribution. Same splice contract as npmAgentLauncher: every value is shquote'd and
// lands in a bare position.
//
// THE URL IS THE SHARPEST ONE. It used to be spliced raw onto curl's argv
// (`curl -fsSL __YOLO_URL__ -o "$script"`), so an `installerUrl` carrying a space, a `;` or
// a `$(…)` was shell source rather than an argument — the values are post-approval (a human
// accepted the pack), which made this hardening rather than a live hole, and is not a reason
// to leave one generator quoting and another not.
// capturesPath is the in-jail install-capture store, EMPTY when this jail has none.
//
// BAKED INTO THE LAUNCHER, never read from the environment by the generated script, for
// exactly receiptsFile's reason turned around: the value IS a container env var here (the
// run pipeline emits `-e YOLO_CAPTURES_DIR=/ctx/captures` beside the `:ro` bind), but
// macos-user execs its launchers under `env -i`, so a `${YOLO_CAPTURES_DIR:-}` in the
// template would read empty in one backend and populated in another for reasons the script
// cannot see. Reading it HERE, once, at generation time, makes the launcher's copy the same
// fact the boot had.
//
// A non-absolute value is dropped with a warning rather than spliced. It can only arrive
// from a host that emitted a malformed `-e`, and a relative store path would make the
// launcher's `[ -d "$CAPTURES_DIR" ]` test resolve against whatever directory the agent
// happened to be in.
func capturesDir(e *Env) string {
	dir := e.Getenv(CapturesDirEnv)
	if dir == "" {
		return ""
	}
	if !filepath.IsAbs(dir) {
		e.warn(fmt.Sprintf("yolo-entrypoint: %s=%q is not an absolute path — no launcher "+
			"will materialize from the capture store", CapturesDirEnv, dir))
		return ""
	}
	return dir
}

func nativeAgentLauncher(pack string, inst *packdecl.Install, stampDir, receiptsPath, capturesPath string,
	updates bool, servers launcherServers, flags *packload.LaunchInjection) string {
	return nativeAgentLauncherWithTmpdir(pack, inst, stampDir, receiptsPath, capturesPath, updates, servers, flags, "", false)
}

func nativeAgentLauncherWithTmpdir(pack string, inst *packdecl.Install, stampDir, receiptsPath, capturesPath string,
	updates bool, servers launcherServers, flags *packload.LaunchInjection, sandboxContext string, sandboxNative bool) string {
	binName := inst.Bin
	installerURL := inst.InstallerURL
	updateProbe := inst.UpdateProbeURL
	if updateProbe == "" {
		updateProbe = installerURL
	}
	r := strings.NewReplacer(append([]string{
		"__YOLO_UPDATE_PROBE__", shquote.Quote(updateProbe),
		"__YOLO_BIN__", shquote.Quote(binName),
		"__YOLO_URL__", shquote.Quote(installerURL),
		// The declaring pack, named by the line for an install that lands nowhere (packOwnerLine).
		"__YOLO_PACK__", shquote.Quote(pack),
		"__YOLO_STAMP_DIR__", shquote.Quote(stampDir),
		"__YOLO_RECEIPTS_FILE__", shquote.Quote(receiptsPath),
		"__YOLO_CAPTURES_DIR__", shquote.Quote(capturesPath),
		"__YOLO_UPDATES_ENABLED__", shquote.Quote(boolFlag(updates)),
		"__YOLO_HAS_UPDATE_VERB__", shquote.Quote(boolFlag(len(inst.UpdateVerb) > 0)),
		// Join, not Quote: the verb is a LIST that must reach the program as several argv
		// words, and Join quotes each word so only the separating spaces stay splittable —
		// the same one place in these templates where word splitting is intended, and the
		// same treatment npmAgentLauncher gives `flags`. It lands inside `UPDATE_VERB=(…)`,
		// which is a bare position: nothing here is inside quotes.
		"__YOLO_UPDATE_VERB__", shquote.Join(inst.UpdateVerb),
		// The installer's environment, a LIST of argv words for env(1) inside
		// `INSTALLER_ENV=(…)`, for the verb's reason. installerEnvWords carries the one shell
		// expansion these splices make on purpose.
		"__YOLO_HAS_INSTALLER_ENV__", shquote.Quote(boolFlag(len(inst.InstallerEnv) > 0)),
		"__YOLO_INSTALLER_ENV__", installerEnvWords(inst.InstallerEnv),
		// Where the version prune looks: the pack's declaration, or the default layout.
		"__YOLO_VERSIONS_DIR__", shquote.Quote(inst.VersionsDirOrDefault()),
		"__YOLO_RECEIPT_HEAD__", shquote.Quote(receiptPrefix("installer", binName, installerURL)),
		// The BAKED server set (§3.5's transitive half). ENABLED is the "is there any
		// yolo-installed server at all" bit, so a jail with none carries no refresh call.
		"__YOLO_SERVERS_ENABLED__", shquote.Quote(boolFlag(!servers.empty())),
		"__YOLO_SERVERS_NPM__", shquote.Quote(servers.npm),
		// The pre-launch refresh (prelaunchrefresh.go) is shared with the npm template, where
		// this sentinel is the resolved node interpreter. A native program is exec'd directly,
		// so here it renders nothing.
		"__YOLO_EXEC_PREFIX__", "",
		// The gate a patched extension this agent loads puts on it (patchedtrees.go, PPX-D18).
		"__YOLO_TREE_GATE__", shquote.Quote(inst.Gate),
		"__YOLO_COMPATIBILITY__", nativeCompatibilityShell(inst.VersionCompatibility, sandboxContext, sandboxNative),
	}, append(append(append(append(launchFlagSplices(flags), useInstalledSplices(binName, pack)...), refreshSplices(inst.Refresh, inst.RefreshTiming)...), modelMenuSplices(inst.ModelMenu)...), startupSplicesWithTmpdir(inst, false, sandboxContext, sandboxNative)...)...)...)
	return r.Replace(nativeLauncherTemplate)
}

// installerEnvWords renders a program's installer_env as the words of the native launcher's
// INSTALLER_ENV array: one `NAME=value` argv word per variable, for env(1), in name order so a
// launcher stays a pure function of its declaration. "" for none.
//
// A literal value is quoted whole. A HOME-RELATIVE one (packdecl.InstallerEnvHomePath) is the
// quoted `NAME=`, then "$HOME", then the quoted rest, so it is still ONE word and its only
// expansion is the home. That is the one deliberate departure from the splice contract (every
// other sentinel is a pure literal), and the reason is the variable's whole job: copilot's
// PREFIX must name the directory REAL_BIN="$HOME/.local/bin/$BIN" is in, and expanding it from
// the launcher's own $HOME at run time makes the two agree by construction, where baking the
// generator's home would make them agree only while the two homes do.
func installerEnvWords(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	names := make([]string, 0, len(env))
	for k := range env {
		names = append(names, k)
	}
	sort.Strings(names)
	words := make([]string, 0, len(names))
	for _, k := range names {
		rest, home := packdecl.InstallerEnvHomePath(env[k])
		if !home {
			words = append(words, shquote.Quote(k+"="+env[k]))
			continue
		}
		w := shquote.Quote(k+"=") + `"$HOME"`
		if rest != "" {
			w += shquote.Quote(rest)
		}
		words = append(words, w)
	}
	return strings.Join(words, " ")
}

// NativeCaptureLauncher is the native launcher a HOST capture runs (docs/reference/host-agent-environment.md
// HP-D18): this file's own launcher for inst, rendered for a capture's staging home, so a capture on
// the host installs exactly what a capture jail's would. Its stamps go under home, as a boot's go
// under the jail's; receiptsPath is where its install receipt lands. It has no capture store to
// materialize from — the act is what fills the store, and a capture jail's launcher has none either
// (capturesDir is empty there) — no MCP servers and no launch flags, and its agent_updates branch is
// moot: the capture runs it with InstallOnlyEnv, which installs and stops.
//
// ONE LAUNCHER, NOT GenerateAgentLaunchers: that generator writes a jail's whole set, and its
// collision check (launcherShadows) asks whether the image's /bin or /usr/bin already provides the
// name. Run on a host it would ask the HOST's, where a copy of the agent the user installed by hand
// would suppress the very launcher the capture has to run.
func NativeCaptureLauncher(pack string, inst packdecl.Install, home, receiptsPath string) string {
	return nativeAgentLauncher(pack, &inst, filepath.Join(home, ".cache", "yolo-agent-stamps"), receiptsPath, "",
		false, launcherServers{}, nil)
}

// boolFlag renders a Go bool as the "1"/"0" a generated launcher tests with `[ "$X" = "1" ]`.
//
// Deliberately not `true`/`false`: the templates already spell every other switch that way
// (PINNED, YOLO_PACK_UPDATE, YOLO_INSTALL_ONLY), and one variable answering a different
// vocabulary is how a `[ "$X" = "1" ]` comes to silently mean "off" for the value someone
// reached for to mean "on".
func boolFlag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// GeneratePackageManagerLaunchers writes lazy npm launchers for package managers not
// pre-installed via mise (pnpm) into the LAUNCHER dir. Every spliced value is shlex.quote'd
// (see the splice contract on npmLauncherTemplate) so a $HOME with shell metacharacters
// doesn't break the launcher. This generator quoted its stamp dir — through a
// `__YOLO_STAMP_DIR_LIT__` sentinel whose `_LIT_` suffix marked it as the exception — while
// the other two spliced the same value raw. The suffix is gone with the exception it named.
//
// It writes a gap receipt for the same reason the agent launchers do: this is an install
// yolo itself runs, and "every install yolo runs leaves one line" (§10 step one) is a claim
// about the SET. pnpm was the one member missing from it — a program installed at first use,
// from the registry, with no record anywhere that it happened.
//
// MkdirAll-only (no clear): GenerateAgentLaunchers owns the dir reset and runs first, so
// clearing here would delete the launchers it just wrote.
func GeneratePackageManagerLaunchers(e *Env) error {
	launcherDir := e.LaunchDir()
	if err := os.MkdirAll(launcherDir, 0o755); err != nil {
		return err
	}
	stampDir := filepath.Join(e.Home, ".cache", "yolo-package-manager-stamps")

	// The packs are read for ONE reason: a pack may declare `launch` flags for a name it
	// does not install, and pnpm is a name core installs. A carrier that dropped those
	// flags would be the partial injector OQ-DP7 forbids — the flags would reach
	// `yolo -- pnpm` and the interactive prompt and vanish from a script.
	packs, err := LoadJailPacks(e)
	if err != nil {
		return err
	}

	// The only lazily-installed package manager is pnpm. The package string goes through
	// the same split as a pack's, so `pnpm` still renders `pnpm@latest` byte-for-byte
	// while a future entry that names a version would be honoured instead of corrupted —
	// this list is the second site that hardcoded `@latest`, and leaving one behind is how
	// the next reader concludes the rule is inconsistent rather than fixed.
	probePath, miseBins := imageProbePath(e), declaredMiseBins(e)
	for _, pm := range []struct{ bin, pkg string }{{"pnpm", "pnpm"}} {
		// THE SAME CHECK, AND THIS IS THE CASE IT WAS WRITTEN FOR. `pnpm` is generated
		// unconditionally from the hardcoded list above — not gated on mise — so once B2
		// moves the launch dir ahead of the mise shims, an ungated launcher would shadow a
		// `mise_tools`-declared pnpm: an agent-class mechanism overriding a PROJECT
		// dependency, which is what P6 forbids. It is the one place the two dependency
		// classes contend for a name (§3.5).
		if why := launcherShadows(pm.bin, probePath, miseBins); why != "" {
			e.warn("no lazy installer for " + pm.bin + " — " + why +
				", and an agent-class launcher must not shadow a project dependency")
			continue
		}
		launcherPath := filepath.Join(launcherDir, pm.bin)
		if pathExists(launcherPath) {
			continue // a pack already claimed this bin name
		}
		body := pkgManagerLauncher(pm.bin, pm.pkg, stampDir, receiptsFile(e),
			launchFlagsFor(e, packs, pm.bin))
		if err := writeExecutable(launcherPath, body); err != nil {
			return err
		}
	}
	return nil
}

// pkgManagerLauncher renders one package-manager launcher body.
//
// It is split out of GeneratePackageManagerLaunchers for the same reason npmAgentLauncher
// and nativeAgentLauncher are separate from GenerateAgentLaunchers, and for one more: the
// bin and package above are a HARDCODED list, so `shquote.Quote("pnpm")` is byte-identical
// to no quoting at all and a test driving the generator could never tell the two apart. A
// seam that takes bin and pkg as arguments is what makes the splice contract measurable on
// those two sentinels — see TestPkgManagerLauncherQuotesItsBinAndSpec. The production call
// site stays pinned by every test that reads the emitted pnpm launcher.
func pkgManagerLauncher(bin, pkg, stampDir, receiptsPath string,
	flags *packload.LaunchInjection) string {
	pkgName, pkgVersion := splitNpmSpec(pkg)
	r := strings.NewReplacer(append([]string{
		"__YOLO_BIN__", shquote.Quote(bin),
		"__YOLO_SPEC__", shquote.Quote(npmInstallSpec(pkgName, pkgVersion)),
		"__YOLO_STAMP_DIR__", shquote.Quote(stampDir),
		"__YOLO_RECEIPTS_FILE__", shquote.Quote(receiptsPath),
		// kind "npm" because the RESOLVER is npm — the receipt names the mechanism that
		// did the install, not the declaration's origin. pnpm is declared by that list
		// rather than by a pack, and a reader comparing receipts to bytes has no use for
		// that distinction; a reader looking for "which resolver do I ask about this
		// package" has every use for the kind.
		"__YOLO_RECEIPT_HEAD__", shquote.Quote(receiptPrefix("npm", bin, pkg)),
	}, launchFlagSplices(flags)...)...)
	return r.Replace(pkgManagerLauncherTemplate)
}

// installFailedLine is the last line an agent launcher (npm or native) prints when its first-use
// install left nothing to run. It used to end at "⚠ <name> not available", which reports the
// failure and stops (docs/reference/happy-path-principle.md, rule 6). Neither launcher throttles
// its cold install (the stamp throttles updates only), so the next run retries it, and the line
// says so. The pnpm launcher does throttle a failed install, and says something else
// (pkgManagerLauncherTemplate). An install that REPORTED SUCCESS and left nothing to run is not a
// failed one, and gets _say_misplaced instead (misplacedShellFn).
const installFailedLine = `echo "  ⚠ $BIN not available: its install failed, above. Run $BIN again to retry the install." >&2`

// IssuesURL is where a fault that is yolo's own, or a pack yolo ships, is reported: the
// launchers name it, and so do `yolo check`'s notes for a yolo bug (check.issuesURL, which a test
// pins to go.mod's module path).
const IssuesURL = "https://github.com/mschulkind-oss/yolo-jail/issues"

// misplacedShellFn is `_say_misplaced REPORTED OWNER`, every launcher's last word when its install
// REPORTED SUCCESS and left no $BIN at $REAL_BIN: npm, or the vendor's installer, exited 0, and
// the program is not where the launcher runs it from (a package whose bin is named otherwise, an
// installer that writes to another prefix). Those launchers used to print installFailedLine,
// "its install failed, above. Run <name> again", which was false and sent the user round a loop:
// the next run installs the same way. REPORTED says what reported success; OWNER says who can act
// (packOwnerLine, yoloOwnerLine), since only the install's author can (rung 4 of
// docs/reference/happy-path-principle.md). It reads the template's BIN and REAL_BIN.
const misplacedShellFn = `
# _say_misplaced REPORTED OWNER: the install reported success and left nothing to run here.
_say_misplaced() {
    echo "  ⚠ $BIN not available: $1, but there is no $BIN at $REAL_BIN, where this launcher runs it from." >&2
    echo "    $2" >&2
}
`

// packOwnerLine is _say_misplaced's OWNER for a pack's program: the pack's install puts it
// somewhere else, which its author fixes, or yolo for a pack it ships. The jail cannot tell which
// a pack is (packsurfaces.go keeps it ignorant), so the line names both. It reads PACK and BIN.
const packOwnerLine = `Pack $PACK's install for $BIN does not put it there: tell that pack's author, or, if yolo ` +
	`ships pack $PACK, report it at ` + IssuesURL + `.`

// yoloOwnerLine is _say_misplaced's OWNER for a program yolo itself declares (pnpm).
const yoloOwnerLine = `yolo's install for $BIN does not put it there: report it at ` + IssuesURL + `.`

// npmMisplacedCall and installerMisplacedCall are the agent launchers' _say_misplaced calls, one
// per template, each spliced at every end of that launcher: the launch path's last line, the
// update mode `yolo pack update` runs (YOLO_PACK_UPDATE=1), and, for the native launcher, the
// install-only mode `yolo capture` runs (InstallOnlyEnv). The update mode used to exit 0 on the
// npm path for an install that left nothing to run, and with no word on the installer path, so
// `yolo pack update` reported a refresh that had delivered nothing; install-only said a bare
// "⚠ <name> not available".
const (
	npmMisplacedCall       = `_say_misplaced "npm reported installing $SPEC" "` + packOwnerLine + `"`
	installerMisplacedCall = `_say_misplaced "its installer, $URL, reported success" "` + packOwnerLine + `"`
)

// checkClaimDeclShell is the declarations both launcher templates share for the per-jail-start
// check claim (docs/reference/launcher-update-per-jail-start.md).
const checkClaimDeclShell = `# THE CHECK IS ONCE PER JAIL START, not once an hour (docs/reference/launcher-update-per-jail-start.md).
# JAIL_START_FILE holds the id the boot's write_jail_start wrote; the check is CLAIMED by creating
# CHECK_DIR/<bin>.<id> with noclobber (O_EXCL), so the creator checks and every other invocation of
# this start runs the installed version at once. Read with "$(<file)": a bash builtin that works
# under env -i and in bash 3.2, so no environment variable carries the id.
JAIL_START_FILE="$HOME/.local/state/yolo/jail-start"
CHECK_DIR="$HOME/.local/state/yolo/launch-checks"
CHECK_MARKER=""       # the marker THIS invocation claimed; empty when it claimed none
CHECK_GARBAGE=604800  # seconds after which another start's marker is garbage (collected, decides nothing)`

// lockShellFns are the exclusive claim every launcher lock is built on: the install-prefix lock
// (`_take_lock`, both templates) and the pre-launch refresh lock (`_take_refresh_lock`).
//
// WHY AN O_EXCL FILE AND NOT mkdir. uutils coreutils' mkdir (ubuntu-26.04 CI, recorded
// 2026-11-14) succeeds on a racing create, so "mkdir succeeded" is not ownership there, while
// GNU's hides it. The claim is `( set -o noclobber; printf TOKEN > LOCK )`: the SHELL opens the
// path with O_CREAT|O_EXCL itself, no coreutils program is involved, so it is exclusive
// wherever the shell is (GNU, uutils, busybox, bash 3.2 on macOS), and writes the owner token in
// the same open. The subshell keeps noclobber off every other redirection.
//
// STALE RECOVERY IS EXCLUSIVE TOO. A lock older than the stale age (a held one is kept young by
// its holder's heartbeat) is reaped by the one waiter that wins a second O_EXCL claim, named for
// the stale instance (LOCK.reap.TOKEN.MTIME), which re-checks that the instance is still the
// stale one before removing it. So two waiters never both remove-then-create. A reap claim older
// than the stale age belongs to a reaper that died and is removed.
//
// A lock written by an earlier version is a DIRECTORY (holding an owner file, for the refresh
// lock). It is busy while young and removed when stale (rmdir is atomic and fails on a file),
// then claimed like any other.
//
// _lock_try LOCK TOKEN STALE returns 0 when LOCK is now this caller's, 1 when another holds it,
// and 2 when it cannot be taken at all (the lock's parent is missing or refuses the write).
const lockShellFns = `
_lock_claim() {
    ( set -o noclobber; printf '%s\n' "$2" > "$1" ) 2>/dev/null
}

# _lock_owner prints the lock's owner token, or nothing, read by the shell alone (no cat).
_lock_owner() {
    local owner="" f="$1"
    if [ -d "$f" ]; then f="$f/.yolo-lock-owner"; fi
    { owner=$(<"$f"); } 2>/dev/null || owner=""
    printf '%s' "$owner"
}

_lock_try() {
    local lock="$1" token="$2" stale="$3" mt age seen reap rc=1
    if _lock_claim "$lock" "$token"; then return 0; fi
    [ -e "$lock" ] || return 2
    mt=$(_stamp_mtime "$lock")
    age=$(( $(date +%s) - mt ))
    [ "$age" -gt "$stale" ] || return 1
    if [ -d "$lock" ]; then
        rm -f "$lock/.yolo-lock-owner" 2>/dev/null || true
        rmdir "$lock" 2>/dev/null || return 1
        _lock_claim "$lock" "$token" && return 0
        return 1
    fi
    seen=$(_lock_owner "$lock")
    reap="$lock.reap.${seen:-none}.$mt"
    if ! _lock_claim "$reap" "$token"; then
        if [ -f "$reap" ] && [ "$(( $(date +%s) - $(_stamp_mtime "$reap") ))" -gt "$stale" ]; then rm -f "$reap" 2>/dev/null || true; fi
        return 1
    fi
    if [ "$(_lock_owner "$lock")" = "$seen" ] &&
        [ "$(( $(date +%s) - $(_stamp_mtime "$lock") ))" -gt "$stale" ]; then
        rm -f "$lock" 2>/dev/null || true
        if _lock_claim "$lock" "$token"; then rc=0; fi
    fi
    rm -f "$reap" 2>/dev/null || true
    return "$rc"
}
`

// checkClaimShellFns are the claim's helpers both launcher templates share: the garbage rule, the
// release, and the shield's cleanup that releases on a signal alone.
const checkClaimShellFns = `# _collect_check_garbage drops this bin's markers of OTHER starts older than CHECK_GARBAGE. It is
# garbage collection and decides nothing: a marker it keeps or loses changes no verdict.
_collect_check_garbage() {
    local f
    for f in "$CHECK_DIR/$BIN".*; do
        { [ "$f" != "$1" ] && [ -f "$f" ]; } || continue
        if [ "$(( $(date +%s) - $(_stamp_mtime "$f") ))" -gt "$CHECK_GARBAGE" ]; then rm -f "$f" 2>/dev/null || true; fi
    done
}

# _release_check gives the claimed marker back, so the next invocation of this start can check:
# a launch that ended without a verdict (a held lock, a SIGTERM or SIGHUP mid-act).
_release_check() {
    if [ -n "$CHECK_MARKER" ]; then rm -f "$CHECK_MARKER" 2>/dev/null || true; fi
}

# _record_cold_install_check: a cold install that left the program installed installed the LATEST,
# so it records this start's marker (when the boot wrote the record and agent_updates lets the pack
# move) and the next invocation of the start does not check. It never mints a record.
_record_cold_install_check() {
    [ -x "$REAL_BIN" ] && [ "$UPDATES_ENABLED" = "1" ] && [ -f "$JAIL_START_FILE" ] || return 0
    local id=""
    id=$(<"$JAIL_START_FILE") || id=""
    if [ -n "$id" ] && mkdir -p "$CHECK_DIR" 2>/dev/null; then : >> "$CHECK_DIR/$BIN.$id" 2>/dev/null || true; fi
    return 0
}

# _drop_lock_signalled is _shielded's cleanup for the act: the lock always, the claim only when a
# SIGTERM or SIGHUP ended the launcher (_YOLO_SIGNALLED), since the same cleanup runs on a normal end.
_drop_lock_signalled() {
    _drop_lock
    if [ "$_YOLO_SIGNALLED" = 1 ]; then _release_check; fi
}`

// stampMtimeFn is the `_stamp_mtime` helper every launcher template embeds, and it exists
// because `stat -c %Y` is GNU-only.
//
// THE BUG IT FIXES WAS NOT A MISSING NUMBER, IT WAS A DEFEATED THROTTLE. macos-user runs
// these generated launchers NATIVELY on the host (RunDarwinBootstrap calls the same three
// generators the container's boot path does), where BSD stat rejects `-c` and the old
// `|| echo 0` swallowed it. The stamp's mtime then read as epoch 0, so every
// `$(date +%s) - 0` age was ~56 years — permanently past any age bound and
// permanently `-lt RETRY_INTERVAL`. Every launch polled the registry (npm agent), ran a
// self-update (native agent), or re-attempted a failed install (package manager): the
// exact per-invocation network traffic all three throttles exist to prevent, silently, on
// the one backend with no image to hide it.
//
// GNU first, then BSD, then 0. The order matters: the container is Linux and is the common
// case, so it takes the first branch and pays no extra process. `date -r` is deliberately
// NOT used as the BSD arm — GNU `date -r` means "read the format from a file" rather than
// "use the file's mtime", so a coreutils host would answer a different question rather than
// fail over. The final `echo 0` is kept for a genuinely absent stamp, which is the one case
// where "infinitely old" is the right answer; every CALLER guards `-f "$STAMP"` first, so it
// no longer doubles as an error path.
const stampMtimeFn = `
# Portable stamp mtime in epoch seconds: GNU stat, then BSD stat, then 0.
_stamp_mtime() {
    stat -c %Y "$1" 2>/dev/null || stat -f %m "$1" 2>/dev/null || echo 0
}
`

// receiptsFile is where every install yolo itself runs appends its gap receipt
// (docs/reference/program-delivery/receipts-and-removal.md, OQ-PD1's "yolo-written receipts only
// where no native lock exists"). One JSON line per install: the npm and installer agent
// launchers and the pnpm package-manager launcher. (The bootstrap's MCP-preset arm, kind
// mcp-npm, went with the `mcp_presets` key; a receipts log from before then still holds it.)
//
// THE WORKSPACE OWNS THE REALIZATION, NOT THE DECLARATION, and the file is filed with the
// former on purpose. Packs are USER scope by ruling (OQ-PD1: "ecosystem-native lockfiles at
// the declaration's home … user for `packs`"), so the workspace under which an install ran
// is not where its declaration lives and cannot be read as the pin. What IS per-workspace is
// the thing the receipt describes: `<ws>/.yolo/home/{npm-global,local}` are the binds the
// npm prefix and ~/.local/bin resolve to, so the BYTES a receipt names exist in this
// workspace and in no other. That makes this a workspace-scope observation log beside the
// realization (§10 step one, verbatim), and the user-scope pin OQ-PD1 names —
// `packs.lock.json`, which already exists and is empty — arrives with the fifth step, where
// obeying starts. Nothing here is consulted by an install.
//
// THAT ATTRIBUTION WAS KNOWN-COARSE ON macos-user UNTIL THE HOME-TIER LAYOUT, and is not any
// more. The paragraph here said there is one sandbox home for the whole machine, so
// ~/.npm-global and ~/.local/bin are shared by every workspace and a second workspace's
// launcher would find a program already installed and write nothing about it. Both install
// prefixes are now symlinks into <workspace>/.yolo/home
// (entrypoint.DeriveDarwinHomeLayout), so each workspace installs into its own and the
// receipt means on this backend what it means everywhere else: this workspace has it.
//
// IT IS BAKED AT GENERATION TIME, not read from the environment by the generated script,
// and neither runtime leaves that a choice: YOLO_WORKSPACE is a HOST-side launcher input
// that is absent inside a live container, and macos-user execs its launchers under
// `env -i`. A `${YOLO_WORKSPACE:-/workspace}` in the template would therefore have written
// every macos-user jail's receipts to a container path that does not exist there, silently,
// which is the same class of defect the stat -c bug in stampMtimeFn was.
func receiptsFile(e *Env) string {
	return filepath.Join(e.WorkspaceDir(), ".yolo", "receipts.jsonl")
}

// receiptPrefix renders the head of a receipt line: the fields a GENERATOR already knows —
// schema version, resolver kind, binary name, and the pack's declaration verbatim.
//
// encoding/json does the escaping, at generation time, so a declaration carrying a quote or
// a backslash cannot produce a line no reader can parse. The shell downstream interpolates
// only constrained values (a spec, a version, a hex digest, an integer, an act, a date).
//
// bin and declared are omitted when empty, which was the bootstrap MCP arm's case: it walked
// its package list at run time, so it rendered the constant half here and appended the
// declaration from the shell (_yolo_head) under the same scrubbing.
//
// NO `path` FIELD FROM A LIST KIND, and that is what the kind is for. The three list kinds —
// mcp-npm, written by the bootstrap's MCP-preset arm until the `mcp_presets` key retired, and
// lsp-npm and lsp-go, written by the LSP recipe loop until it was deleted — each installed
// through one resolver into the one directory it owns, so the kind IMPLIES the prefix. A
// receipts log from before those deletions still holds them. The three launcher funnels are the
// opposite case and DO carry it: each installs one program and has $REAL_BIN in hand, and
// for the installer kind the landing path is the only identity there is (§6.3).
func receiptPrefix(kind, bin, declared string) string {
	var b strings.Builder
	b.WriteString(`{"schema":1,"kind":`)
	b.WriteString(jsonStringLiteral(kind))
	if bin != "" {
		b.WriteString(`,"bin":`)
		b.WriteString(jsonStringLiteral(bin))
	}
	if declared != "" {
		b.WriteString(`,"declared":`)
		b.WriteString(jsonStringLiteral(declared))
	}
	return b.String()
}

// jsonStringLiteral renders s as a JSON string, quotes included.
func jsonStringLiteral(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

// receiptShellFns is the receipt writer every generated installer embeds, spliced the same
// way stampMtimeFn is. A SHARED CONST rather than a sourced ~/.yolo-receipts.sh: a new
// generated file needs its own mount surface, its own anchor reset and its own golden
// entry, none of which a helper three templates share has any business costing.
//
// THE APPEND CANNOT FAIL ITS CALLER, and that is a requirement rather than caution. Two of
// the three templates run under `set -euo pipefail`, and the npm launcher's _do_install
// STATUS is load-bearing at three call sites — it is the only signal `yolo pack update`
// gets. So the whole body is a group on the left of `|| true` (which suspends errexit for
// everything inside it) and the function ends in an UNCONDITIONAL `return 0`. A receipt
// records; it never gates (program-delivery.md §9 R1) — it has no outcome of its own to
// report, and nothing of anyone else's to relay either.
//
// It used to end `return "$_yr_rc"`, with `_yr_rc` read from `$?` on the first line, and
// that read the wrong thing: at function entry `$?` is not the caller's status but whatever
// the last command substitution in THIS call's own arguments left behind — and every call
// site passes at least one (`"$(_installed_version)"`, `"$(_yolo_head …)"`). The
// cannot-fail property therefore held only because those helpers happen to end in
// `return 0`; a resolver added later that reported "I could not tell" with a non-zero
// status would have killed its caller under errexit, two frames from anything that mentions
// receipts. `return 0` makes the property structural instead of incidental.
//
// It mkdir -p's its own parent because macos-user stages no <ws>/.yolo for it.
//
// GNU/BSD portability is the same trap stampMtimeFn documents, and the digest is where it
// bites: `sha256sum` is GNU coreutils, `shasum -a 256` is the BSD/perl spelling, `openssl
// dgst` is the last resort — and the three print the digest in three different columns
// (bare, bare, after an "SHA2-256(path)=" prefix). The hex is therefore FOUND by shape, not
// indexed by field, or a macOS run would record a filename as a digest.
const receiptShellFns = `
# --- gap receipts (docs/reference/program-delivery/receipts-and-removal.md) ---------------------------
_yolo_scrub() {
    printf '%s' "${1:-}" | tr -cd '[:print:]' | tr -d '\\"' | cut -c 1-200
}

_yolo_sha256() {
    local out tok
    out=$(sha256sum "$1" 2>/dev/null) ||
        out=$(shasum -a 256 "$1" 2>/dev/null) ||
        out=$(openssl dgst -sha256 "$1" 2>/dev/null) ||
        return 0
    for tok in $out; do
        if [ ${#tok} -eq 64 ] && [ -z "${tok//[0-9a-f]/}" ]; then
            printf '%s\n' "$tok"
            return 0
        fi
    done
    return 0
}

# BSD wc pads its count with leading spaces; GNU does not.
_yolo_bytes() {
    local n
    n=$(wc -c < "$1" 2>/dev/null) || return 0
    n="${n//[!0-9]/}"
    if [ -n "$n" ]; then printf '%s\n' "$n"; fi
    return 0
}

# _yolo_head appends the bin/declared pair for a receipt whose identity is only known at
# run time. $1 is the constant half, rendered in Go.
_yolo_head() {
    local h="$1"
    if [ -n "${2:-}" ]; then h="$h,\"bin\":\"$(_yolo_scrub "$2")\""; fi
    if [ -n "${3:-}" ]; then h="$h,\"declared\":\"$(_yolo_scrub "$3")\""; fi
    printf '%s' "$h"
}

# _yolo_receipt <head> <spec> <resolved> <file-to-digest> <act> [landing-path]
# Every argument but <head> may be empty; an empty one omits its field. <landing-path> is
# §6's fourth tuple member and is passed only by the three launcher funnels, which have the
# path in hand; see receiptPrefix for why the bootstrap's arms leave it out.
_yolo_receipt() {
    {
        local line dig sz
        line="$1"
        if [ -n "${2:-}" ]; then line="$line,\"spec\":\"$(_yolo_scrub "$2")\""; fi
        if [ -n "${3:-}" ]; then line="$line,\"resolved\":\"$(_yolo_scrub "$3")\""; fi
        if [ -n "${4:-}" ] && [ -f "$4" ]; then
            dig=$(_yolo_sha256 "$4")
            sz=$(_yolo_bytes "$4")
            if [ -n "$dig" ]; then line="$line,\"sha256\":\"$dig\""; fi
            if [ -n "$sz" ]; then line="$line,\"bytes\":$sz"; fi
        fi
        if [ -n "${6:-}" ]; then line="$line,\"path\":\"$(_yolo_scrub "$6")\""; fi
        line="$line,\"act\":\"$(_yolo_scrub "${5:-install}")\""
        line="$line,\"time\":\"$(date -u +%Y-%m-%dT%H:%M:%SZ)\"}"
        # ONE line goes to the shipped Go helper. Its workspace-scoped opener never
        # follows active/archive links, and its lock covers trim plus the whole append,
        # shared with Go captures. Receipt failure remains best-effort below.
        printf '%s\n' "$line" | yolo internal log-append "${_YOLO_RECEIPTS%/.yolo/receipts.jsonl}" receipts.jsonl
    } >/dev/null 2>&1 || true
    return 0
}
`

// agentAuthPrelaunchShellFn is shared by npm and native agent launchers. A pack opts in
// with a binary, a client output flag, and a home-relative destination. Keeping the
// output format declarative lets Pi and Codex share the lifecycle without naming either
// tool in this generator.
//
// A pack whose agent reads no OpenAI auth file, but whose route still draws on the login,
// opts in with YOLO_AUTH_PRELAUNCH_<BIN>_LOGIN=1 instead (ES-D28): claude on its codex
// profile, whose requests the wire bridge serves with an access view it asks the credential
// service for on each request. The same token call is made with no view flag, so it proves the
// login and writes nothing, and a failure takes the same login path.
const agentAuthPrelaunchShellFn = `# --- agent authentication -----------------------------------------------------------
# An agent pack can opt its native launcher into a broker-backed authentication view by
# naming the launcher binary and the home-relative file to materialize, or, with
# YOLO_AUTH_PRELAUNCH_<BIN>_LOGIN=1, into the login alone, with no file written. The hook
# keys on declarative environment values rather than a hardcoded agent name, so another
# native agent can adopt the same lifecycle without changing this generator.
_refresh_agent_auth() {
    local auth_suffix auth_flag_var auth_path_var auth_login_var auth_flag auth_path auth_login
    auth_suffix=$(printf '%s' "$BIN" | tr '[:lower:]' '[:upper:]' | tr -c 'A-Z0-9_' '_')
    auth_flag_var="YOLO_AUTH_PRELAUNCH_${auth_suffix}_FLAG"
    auth_path_var="YOLO_AUTH_PRELAUNCH_${auth_suffix}_PATH"
    auth_login_var="YOLO_AUTH_PRELAUNCH_${auth_suffix}_LOGIN"
    auth_flag="${!auth_flag_var:-}"
    auth_path="${!auth_path_var:-}"
    auth_login="${!auth_login_var:-}"
    [ -n "$auth_flag" ] || [ -n "$auth_login" ] || return 0
    if ! command -v yolo >/dev/null 2>&1; then
        echo "  ⚠ $BIN: yolo is unavailable; cannot prepare authentication." >&2
        return 1
    fi
    if [ -n "$auth_flag" ]; then
        if [ -z "$auth_path" ]; then
            echo "  ⚠ $BIN: $auth_path_var is empty." >&2
            return 1
        fi
        case "$auth_path" in
            /*) ;;
            *) auth_path="$HOME/$auth_path" ;;
        esac
    fi
    # One token request: with a view flag it writes that view, and without one it asks for
    # the access view and discards it, which proves the login exists and can be refreshed.
    _agent_auth_token() {
        if [ -n "$auth_flag" ]; then
            YOLO_BYPASS_SHIMS=1 yolo internal openai-auth-client token "$auth_flag=$auth_path" >/dev/null
        else
            YOLO_BYPASS_SHIMS=1 yolo internal openai-auth-client token >/dev/null
        fi
    }
    # 75 is openauthclient.ExitPiAuthLockBusy: the view writer found the agent's own
    # credential lock held by a running copy of the agent past the agent's stale window. That
    # is not a missing login. The holder is refreshing its own token, so the file it guards is
    # being kept current. Leave it in place and start the agent; a login here would send the
    # user to a browser for a credential they already have.
    _agent_auth_lock_busy() {
        echo "  $BIN: a running $BIN holds its credential lock, so yolo left the existing $auth_path in place; continuing without a login." >&2
    }
    local auth_rc=0
    _agent_auth_token || auth_rc=$?
    if [ "$auth_rc" -eq 0 ]; then
        return 0
    fi
    if [ "$auth_rc" -eq 75 ]; then
        _agent_auth_lock_busy
        return 0
    fi
    # A login is a BROWSER flow: it prints a URL and waits for the callback. With no
    # terminal there is nobody to open it, so starting one cannot succeed — it can only
    # hang until something else times out. Say what is missing and let the command run:
    # plenty of invocations ('--version', '--help', anything cached) need no credential at
    # all, and one that does gets the agent's own auth error immediately instead of a wait.
    # Returning 0 is load-bearing — these launchers run under 'set -euo pipefail', so a
    # nonzero return here would abort before exec'ing the agent.
    #
    # This is the same rule the config-change gate follows: never prompt where a prompt
    # cannot be answered. It is also a regression fix — 'codex --version' in CI printed an
    # auth URL and blocked for fifteen minutes before the job's deadline killed it.
    if [ ! -t 0 ]; then
        echo "  $BIN: OpenAI login is required, and this is not an interactive terminal" >&2
        echo "  → run '$BIN' once from a terminal to log in; continuing without a credential." >&2
        return 0
    fi
    echo "  $BIN: OpenAI login is required." >&2
    YOLO_BYPASS_SHIMS=1 yolo internal openai-auth-client login >/dev/null
    # The same lock can be held when the token call runs again after the login, and the
    # answer is the same. Any other failure still returns nonzero and aborts under set -e.
    auth_rc=0
    _agent_auth_token || auth_rc=$?
    if [ "$auth_rc" -eq 75 ]; then
        _agent_auth_lock_busy
        return 0
    fi
    return "$auth_rc"
}

[ "${_YOLO_PROBE:-}" = "1" ] || _refresh_agent_auth
`

// npmLauncherTemplate is the npm agent launcher body, with the per-agent
// fields replaced by __YOLO_*__ sentinels.
//
// THE SPLICE CONTRACT, which all three templates in this file obey and which the three
// generators above implement:
//
//	Every __YOLO_*__ sentinel that carries a value is a SHELL LITERAL — shquote'd in Go
//	(Quote, or Join for a list) and landing in a BARE, unquoted position: the right-hand
//	side of an assignment, or a whole argv word. No sentinel appears inside quotes, no
//	sentinel appears mid-word, and no sentinel appears in a `#` comment.
//
// The bare position is what makes the quoting load-bearing rather than decorative: a value
// spliced into `X="__SENTINEL__"` cannot be Quote'd (the emitted single quotes would land
// INSIDE the double quotes and become data), which is precisely why the raw form was chosen
// there in the first place and precisely why it could not be fixed in place. A value needed
// inside a string is therefore assigned ONCE at the top and referenced as "$VAR" — that is
// why BIN, PKG, SPEC and URL are shell variables and why the header comment no longer names
// the program (a bin name carrying a newline would have ended the comment and turned its
// tail into shell source; the file's own name in ~/.yolo/bin/launch/ says it instead).
//
// The values arrive from a pack manifest a human already approved, so this is hardening, not
// a live exploit. When the contract was written (2026-09-03) MOST of the splices were raw
// and 7 were already correct — both receipt fields in all three templates, plus the
// package-manager stamp dir — and that minority is what made the others legible as a mistake
// rather than as a decision. The running total is deliberately not restated here: it moves
// whenever a sentinel is added (launch flags added two per template on 2026-09-13), and a
// number in prose is a claim that goes stale without anything failing.
//
// THE LAUNCHER RESOLVES A NEW VERSION FOR AN UNPINNED PACKAGE, at most once per
// jail start, when the jail's agent_updates policy allows it (program-delivery.md
// §3.5, OQ-PD12). It used to only REPORT: docs/reference/trust-paths.md OQ-TP5 ("no magical evergreen
// npm packages", 2026-08-18) took the hourly reinstall away, and OQ-PD3 was narrowed on
// 2026-09-03 to say that ruling covers PROJECT dependencies and not the agent class.
// A PINNED package is untouched by any of it — a declared selector already IS the answer
// to "which version", so there is nothing to resolve.
const npmLauncherTemplate = `#!/bin/bash
# Lazy-install launcher — installs on first use, not at boot, and refreshes an UNPINNED
# package at most once per jail start. BIN below names the program.
set -euo pipefail
export NPM_CONFIG_PREFIX="${NPM_CONFIG_PREFIX:-$HOME/.npm-global}"
export NPM_CONFIG_CACHE="${NPM_CONFIG_CACHE:-$HOME/.cache/npm}"
BIN=__YOLO_BIN__
# The pack that declares BIN, which the line for an install that lands nowhere names.
PACK=__YOLO_PACK__
STAMP_DIR=__YOLO_STAMP_DIR__
SPEC_FILE="$STAMP_DIR/$BIN.spec"
REAL_BIN="$NPM_CONFIG_PREFIX/bin/$BIN"
# 1 once an "npm install" this run made exited 0 and left no $REAL_BIN (_say_misplaced).
_YOLO_MISPLACED=0
# PKG is the package NAME alone; SPEC is what "npm install" is handed. They differ whenever
# the pack declared a version, and the two are NOT interchangeable: only PKG may index
# node_modules or be passed to "npm view", and only SPEC may be installed.
PKG=__YOLO_PKG__
SPEC=__YOLO_SPEC__
PINNED=__YOLO_PINNED__   # 1 when the declaration carried a version selector
` + checkClaimDeclShell + `
UPDATE_TIMEOUT=60    # a hung updater must not hang the command the user typed
STALE_LOCK=600        # a lock nobody released must not freeze updates forever
# 1 when this jail's agent_updates policy lets this pack move. BAKED, so a launcher
# generated under a frozen policy carries no update branch at all.
UPDATES_ENABLED=__YOLO_UPDATES_ENABLED__
# The pack's declared update verb (OQ-PD14): the program's own argv, bin omitted. No
# SHIPPED npm pack declares one — for those the registry IS the vendor's channel, so
# "npm install -g" below is the fallback and it is the right answer. The branch exists
# because the projection carries the verb for every via, and a value the manifest
# accepts and the launcher ignores is a declaration that silently does nothing.
# HAS_UPDATE_VERB gates every expansion of the array: bash before 4.4 treats "${arr[@]}"
# on an EMPTY array as unbound under "set -u", and macos-user runs these launchers
# against a stock /bin/bash 3.2.
HAS_UPDATE_VERB=__YOLO_HAS_UPDATE_VERB__
UPDATE_VERB=(__YOLO_UPDATE_VERB__)
# ONE lock per INSTALL PREFIX: two npm installs into one $NPM_CONFIG_PREFIX at the same
# moment is what §3.5's contention rule forbids. Per-workspace binds make this unreachable
# on the container backends; macos-user shares one home across every workspace and session.
LOCK_DIR="$NPM_CONFIG_PREFIX/.yolo-update.lock"
# Baked, never read from the environment: see receiptsFile.
_YOLO_RECEIPTS=__YOLO_RECEIPTS_FILE__
# The yolo-INSTALLED MCP server set, baked (see ServerRefreshSpecs). SERVERS_ENABLED is
# 0 when this jail has none, which bakes the whole refresh out of the hot path.
SERVERS_ENABLED=__YOLO_SERVERS_ENABLED__
SERVERS_NPM=__YOLO_SERVERS_NPM__
# The pack's declared LAUNCH FLAGS, baked (launchflags.go, DP-B44). HAS_LAUNCH_FLAGS gates
# every expansion of the array for HAS_UPDATE_VERB's reason: bash 3.2 under "set -u".
HAS_LAUNCH_FLAGS=__YOLO_HAS_LAUNCH_FLAGS__
LAUNCH_FLAGS=(__YOLO_LAUNCH_FLAGS__)
` + refreshDeclShell + probeArgsDeclShell + modelMenuDeclShell + launchFlagsShellFn + `

mkdir -p "$STAMP_DIR"
mkdir -p "$NPM_CONFIG_PREFIX"
__YOLO_CAPTURE_INSTALL__

# --- re-entry ----------------------------------------------------------------------
# B2 PUT THE LAUNCH DIR AHEAD OF THE INSTALL PREFIXES, so a BARE-NAME call of this program
# from inside its own update — an npm postinstall that runs the tool, a vendor updater that
# shells out to itself — now resolves back to this script. The launcher's own calls go
# through an absolute $REAL_BIN and are safe; nothing else is. Without this guard the first
# invocation after the reorder is a fork bomb.
#
# ONE variable holding a delimited SET, rather than one variable per bin: a bin name may
# carry characters no shell identifier may (- and .).
case ":${_YOLO_LAUNCHER_ACTIVE:-}:" in
    *":$BIN:"*)
        if [ -x "$REAL_BIN" ]; then
            _yolo_launch_argv "$@"
            exec __YOLO_EXEC_PREFIX__"$REAL_BIN" ${YOLO_ARGV[@]+"${YOLO_ARGV[@]}"}
        fi
        echo "  ⚠ $BIN not available" >&2
        exit 1
        ;;
esac
export _YOLO_LAUNCHER_ACTIVE="${_YOLO_LAUNCHER_ACTIVE:-}:$BIN"
` + stampMtimeFn + receiptShellFns + misplacedShellFn + `
_installed_version() {
    jq -r '.version' "$NPM_CONFIG_PREFIX/lib/node_modules/$PKG/package.json" 2>/dev/null || echo "0"
}

# _resolved_version answers the RECEIPT's question — "what did npm actually put on disk?" —
# and answers NOTHING when it cannot tell.
#
# _installed_version cannot be reused for it, and the difference is the whole point of the
# split: its "|| echo 0" is a POLL sentinel, picked so that a package which is absent or
# unreadable compares unequal to any registry answer and the "an update is available" line
# still fires. Copied into a receipt that same 0 becomes a FORGERY — a run with no jq on
# PATH (macos-user executes these launchers natively, under env -i, against whatever the
# host has) would record "resolved":"0" for every install it ever made, and a reconcile
# reading the file back cannot tell that from a package genuinely at version 0. An omitted
# field says "unknown", which is the truth, and _yolo_receipt drops an empty one.
_resolved_version() {
    local v
    v=$(jq -r '.version' "$NPM_CONFIG_PREFIX/lib/node_modules/$PKG/package.json" 2>/dev/null) || return 0
    # jq prints "null" for an absent key, which is not a version.
    if [ "$v" != "null" ]; then printf '%s\n' "$v"; fi
    return 0
}

# _do_install RETURNS THE INSTALL'S STATUS, and that return value is load-bearing for
# exactly one caller. Update mode has no other way to find out that the program it was
# asked to refresh is not there: it exits instead of exec'ing, so the "is $REAL_BIN
# missing?" test at the bottom of this script — the launch path's verdict, and a truer
# question there, since a failed UPGRADE still leaves a working binary to run — never
# executes. Without a status, "yolo pack update" reported success for a refresh that
# installed nothing, which is the silent no-op the whole split exists to avoid.
#
# The launch path therefore drops it explicitly ("_do_install || true") rather than by
# accident: dropping it is the correct behaviour there, and saying so keeps the two
# readings from being confused for one.
_do_install() {
    local rc=0
    echo "  Installing $SPEC..." >&2
    # Clean stale npm temp dirs that cause ENOTEMPTY
    rm -rf "$NPM_CONFIG_PREFIX"/lib/node_modules/${PKG%%/*}/.${PKG##*/}-* 2>/dev/null
    # npm's whole log to STDERR, its own stdout included: this runs in front of the exec, so a
    # piped launch ("$BIN -p … | consumer") must receive the program's output and nothing else.
    if YOLO_BYPASS_SHIMS=1 npm install -g __YOLO_EXTRA__--prefer-online "$SPEC" >&2; then
        # Record what we ASKED for, and ONLY once npm agreed to it. It lets a later run tell
        # "the DECLARATION moved" from "the registry moved" with a local file read and no
        # network — the only question a pinned package still has to answer.
        #
        # Recording it on FAILURE too looks like the same one-attempt-per-event throttle the
        # stamp is, and it is not: it WEDGES the jail. An upgrade leaves REAL_BIN present —
        # the PREVIOUS version — so the "not installed" branch never fires, and a spec file
        # already advanced to the new declaration silences the pinned branch as well. One
        # failed "npm install" during an offline hour would pin the jail to the old binary
        # for the life of the home: no hourly retry, no retry at boot, no message. The
        # unpinned path has no such hole, because its next poll still sees the two versions
        # differ and tries again. Leaving the PREVIOUS spec in place instead keeps the record
        # true (it names what is actually on disk) and makes the mismatch self-healing.
        printf '%s\n' "$SPEC" > "$SPEC_FILE"
        # THE RECEIPT FUNNEL for this program. Every path that changes the installed
        # bytes — a cold install, a moved pin, an explicit update — arrives here, and
        # only after npm agreed, so one hook covers all three and none of them records
        # an install that did not happen.
        #
        # The act is decided by the SAME predicate the dispatch at the bottom of this script
        # uses — "= 1", not "is set". They disagreed once: YOLO_PACK_UPDATE=0 took the cold
        # install path and then recorded itself as an update, so the one field that says
        # whether a human asked for this was wrong for exactly the value a caller reaches for
        # to mean "no".
        local act=install
        if [ "${YOLO_PACK_UPDATE:-}" = "1" ]; then act=update; fi
        _yolo_receipt __YOLO_RECEIPT_HEAD__ "$SPEC" "$(_resolved_version)" "" "$act" "$REAL_BIN"
        # npm agreeing is not the program being where this launcher runs it from: a package
        # whose bin is named otherwise lands elsewhere, and the last line says that, never
        # "its install failed" (_say_misplaced).
        if [ -x "$REAL_BIN" ]; then _YOLO_MISPLACED=0; else _YOLO_MISPLACED=1; fi
    else
        _YOLO_MISPLACED=0
        rc=1
    fi
    return "$rc"
}

` + updateBoundShellFn + prelaunchRefreshShellFn + `
# _take_lock is a NON-BLOCKING claim (_lock_try: an O_EXCL file, never mkdir), and both halves of that are §3.5's ruling rather than
# an implementation shortcut: there is no flock in the image and none on a stock macOS, and
# an invocation that cannot take the lock must PROCEED WITHOUT UPDATING and say so.
_take_lock() {
    _LOCK_TOKEN="$$.${RANDOM:-0}.$(date +%s)"
    if _lock_try "$LOCK_DIR" "$_LOCK_TOKEN" "$STALE_LOCK"; then return 0; fi
    _LOCK_TOKEN=""
    return 1
}

# _drop_lock releases the lock only while it is still THIS launcher's: a lock another launcher
# broke as stale and re-took must survive the first holder finishing.
_LOCK_TOKEN=""
_drop_lock() {
    [ -n "$_LOCK_TOKEN" ] || return 0
    if [ "$(_lock_owner "$LOCK_DIR")" = "$_LOCK_TOKEN" ]; then rm -f "$LOCK_DIR" 2>/dev/null || true; fi
    _LOCK_TOKEN=""
}

# _update_due decides whether this invocation CHECKS, by CLAIMING the check (LU-D5): it creates
# CHECK_DIR/<bin>.<id> with noclobber, which opens O_CREAT|O_EXCL, so of any number of invocations
# in one jail start exactly one wins and checks. No clock is read, and no mkdir lock is used (the
# mkdir mutex is not exclusive on uutils coreutils). UPDATES_ENABLED is checked FIRST because it is
# the one gate that is not about the start: a jail whose agent_updates policy freezes this pack
# must not even ask what the record says. An absent record checks nothing and says so (LU-D6): the
# boot is the only writer, and a second one minted here would break one-writer state.
_update_due() {
    [ "$UPDATES_ENABLED" = "1" ] || return 1
    local id=""
    if [ -f "$JAIL_START_FILE" ]; then id=$(<"$JAIL_START_FILE") || id=""; fi
    if [ -z "$id" ]; then
        echo "  $BIN: this jail has no start record, so it checked nothing for updates — running the installed $(_installed_version). Relaunch the jail (yolo stop on the host, then launch) to write it." >&2
        return 1
    fi
    mkdir -p "$CHECK_DIR" 2>/dev/null || return 1
    local marker="$CHECK_DIR/$BIN.$id"
    # The subshell keeps noclobber off every other redirection in this script.
    if ( set -o noclobber; : > "$marker" ) 2>/dev/null; then
        CHECK_MARKER="$marker"
        _collect_check_garbage "$marker"
        return 0
    fi
    return 1
}

` + checkClaimShellFns + `
# _locked_update holds the install-prefix lock across the whole act, and is the only caller
# on the launch path. The act is _shielded, which also drops the lock: a Ctrl-C ends the act and
# the launch goes on, and a SIGTERM or SIGHUP drops the lock before it ends the launcher. The
# verb branch says its own outcome; an interrupted "npm install" is said here, since npm's own
# output does not say the launch goes on.
_locked_update() {
    local rc=0
    if ! _take_lock; then
        echo "  $BIN: another update is in progress — running the installed version." >&2
        _release_check
        return 0
    fi
    _shielded _drop_lock_signalled _update || rc=$?
    if [ "$rc" != 0 ] && [ "$_YOLO_INTERRUPTED" = 1 ] && [ "$HAS_UPDATE_VERB" != "1" ]; then
        _say_not_updated update "$rc"
    fi
    return "$rc"
}

# _update is the ONLY path in this script that resolves a new version, and the only way
# into it is YOLO_PACK_UPDATE=1. That is the install/update split, implemented at the one
# place that knows how to talk to npm rather than copied into Go beside it.
#
# IT REPORTS FAILURE THROUGH ITS EXIT STATUS, because it is the only thing that can. An
# update runs with nobody reading the scrollback — "yolo pack update" walks every
# npm-declared program in turn — and its caller has no other signal: it cannot inspect
# $REAL_BIN (that is this jail's npm prefix, not the CLI's), and npm's own "npm ERR!"
# lines are indistinguishable from the noise a SUCCESSFUL install prints. So every way
# this function can fail to leave the declared program installed returns non-zero:
# a failed "npm install", and a registry that did not answer.
_update() {
    if [ "$PINNED" = "1" ]; then
        # A declared selector already IS the answer to "which version", so there is
        # nothing for an update to resolve — asking the registry here would either
        # override the declaration or waste the round-trip. Converging on the declaration
        # is still this act's job: an update that left the jail behind its own pack would
        # report success while running the old binary.
        if [ ! -x "$REAL_BIN" ] || [ "$(cat "$SPEC_FILE" 2>/dev/null || true)" != "$SPEC" ]; then
            _do_install
        else
            echo "  $BIN is pinned to $SPEC by its pack — nothing to resolve." >&2
        fi
        return
    fi
    if [ ! -x "$REAL_BIN" ]; then
        _do_install
        return
    fi
    if [ "$HAS_UPDATE_VERB" = "1" ]; then
        # NO RECEIPT FOR THE VERB BRANCH, deliberately, and for the reason the native
        # template states at length: the verb is the VENDOR's own updater, so what moved,
        # to what, and where it landed are all its decisions and the launcher observes
        # none of them. A receipt here would be a guess with a timestamp on it.
        echo "  Updating $BIN..." >&2
        local vrc=0
        _bounded "$REAL_BIN" "${UPDATE_VERB[@]}" >&2 || vrc=$?
        if [ "$vrc" != 0 ]; then
            # Update mode says its own outcome and exits non-zero; a Ctrl-C runs what is installed
            # (PD-NF4). A launch's failed verb is classified by its upstream (PD-NF3).
            if [ "${YOLO_PACK_UPDATE:-}" = "1" ] || [ "$_YOLO_INTERRUPTED" = 1 ]; then
                _say_not_updated update "$vrc"
            else
                _yolo_failed_act "$vrc" "its update ($BIN ${UPDATE_VERB[*]})" _yolo_registry_reachable
            fi
        fi
        return "$vrc"
    fi
    INSTALLED=$(_installed_version)
    # A registry that did not answer is NOT "already current", and the two must not share
    # a branch. _poll_and_report may collapse them — it substitutes $INSTALLED for a failed
    # "npm view" on purpose, because an informational poll that cannot reach the registry
    # has nothing to say and must not delay a launch. Here the user ASKED, so the same
    # substitution would answer a question that was never put to the registry: it printed
    # "<version> is already current" and exited 0 for an offline jail, which is worse than
    # the reinstall it replaced — a user told their CLI is current stops looking.
    #
    # An empty answer is treated the same as a failed one: "npm view" has more than one way
    # to come back with nothing useful, and every one of them means "unknown", never "same".
    LATEST=$(YOLO_BYPASS_SHIMS=1 npm view "$PKG" version 2>/dev/null || true)
    if [ -z "$LATEST" ]; then
        if [ "${YOLO_PACK_UPDATE:-}" = "1" ]; then
            echo "  ⚠ $BIN: could not ask the npm registry for a newer version — leaving $INSTALLED in place." >&2
            return 1
        fi
        # A LAUNCH that could not ask is not a failure (PD-NF1): nothing says a newer version
        # exists. It runs what is installed and says so, and the claimed marker is KEPT: an
        # offline jail asks once per start, never again until the next one (LU-D2).
        echo "  $BIN: could not ask the npm registry for a newer version — running the installed $INSTALLED. It asks again the next time this jail starts (yolo stop on the host, then launch), or now with: yolo pack update." >&2
        return 0
    fi
    if [ "$INSTALLED" = "$LATEST" ]; then
        echo "  $BIN $INSTALLED is already current." >&2
        return 0
    fi
    echo "  Updating $BIN $INSTALLED → $LATEST..." >&2
    local irc=0
    _do_install || irc=$?
    # A NEWER VERSION WAS FOUND and did not install: the launch refuses (PD-NF1) at its call site,
    # outside the lock and the shield. A Ctrl-C is the user's own hatch (PD-NF4).
    if [ "$irc" != 0 ] && [ "${YOLO_PACK_UPDATE:-}" != "1" ] && [ "$_YOLO_INTERRUPTED" != 1 ]; then
        _YOLO_FAIL_HEAD="$BIN $INSTALLED → $LATEST: installing the newer version failed"
        _YOLO_FAIL_FACT="npm install -g $SPEC exited with an error (its output is above)."
        _YOLO_FAIL_VER="$INSTALLED"
    fi
    return "$irc"
}

if [ "${YOLO_PACK_UPDATE:-}" = "1" ]; then
    # Update mode EXITS instead of exec'ing the real binary: "yolo pack update" walks
    # every npm-declared program in turn and must refresh them, not launch them.
    #
    # It exits with _update's STATUS, not 0. The "|| _rc=$?" capture is what makes that
    # readable under "set -e": running _update on the left of a "||" suspends errexit for
    # the whole of it, so a failed "npm install" inside comes back as a return value
    # instead of killing the script two frames down — and the script's own exit code stays
    # the single place this outcome is decided.
    _rc=0
    _update || _rc=$?
    # npm agreeing is not the program being here (_do_install), and a refresh that left nothing
    # to run did not succeed: the update says what the launch path's last line says, and fails.
    if [ "$_YOLO_MISPLACED" = 1 ]; then
        ` + npmMisplacedCall + `
        _rc=1
    fi
    exit "$_rc"
fi
` + treeGateShell + `

# INSTALL AND STOP (InstallOnlyEnv): the readiness act installs an absent program here and runs
# nothing. A present one is left as it is — readiness is about presence, and a refresh stays the
# invocation's (OQ-PD12a) — and the status says whether there is a program to run.
if [ "${` + InstallOnlyEnv + `:-}" = "1" ]; then
    if [ ! -x "$REAL_BIN" ]; then
        _do_install || true
    fi
    if [ -x "$REAL_BIN" ]; then
        exit 0
    fi
    if [ "$_YOLO_MISPLACED" = 1 ]; then
        ` + npmMisplacedCall + `
    else
        echo "  ⚠ $BIN not available: its install failed, above." >&2
    fi
    exit 1
fi

if [ ! -x "$REAL_BIN" ]; then
    # Cold home: the FIRST install is not a poll, and the no-evergreen ruling does not
    # touch it. There is no version here to keep — without this branch a fresh jail would
    # simply have no agent CLI at all. A version probe installs too: without it nothing answers.
    #
    # "|| true": on the LAUNCH path a failed install is not the verdict. The -x "$REAL_BIN"
    # test at the bottom is, because it answers the question this path actually has — is
    # there something to exec? — and it answers it correctly for the upgrade case too,
    # where the install failed and the previous version is still perfectly runnable.
    _do_install || true
    # A cold install is not a check, but a success installed the LATEST, so it records this
    # start's marker (when the boot wrote the record) and the next invocation does not check.
    if [ "$PINNED" != "1" ]; then _record_cold_install_check; fi
elif [ "$_YOLO_PROBE" = "1" ]; then
    # A VERSION PROBE (probeargs.go) answers with what is installed: no update, and no reinstall
    # for a moved pin, which the next launch that is not a probe makes.
    :
elif [ "$PINNED" = "1" ]; then
    # A pinned package has nothing to poll for. A "npm view $PKG version" call answers "what is
    # the registry's latest?", which against a declared selector is either ignored (the
    # round-trip was pure cost) or honoured (the declaration was a lie) — and for a tag or
    # a range it never compares equal, so polling would reinstall every hour forever. The
    # one thing that can legitimately move this binary is the DECLARATION, so that is what
    # we compare, offline.
    #
    # A MOVED DECLARATION THAT DOES NOT INSTALL REFUSES, offline included (PD-NF6): the declaration
    # is a known target, and yolo needs no registry to know the installed version is not it. An
    # agent_updates hold runs what is installed instead, saying so; the hatch does too.
    if [ "$(cat "$SPEC_FILE" 2>/dev/null || true)" != "$SPEC" ]; then
        if ! _do_install && [ -x "$REAL_BIN" ]; then
            _was=$(_resolved_version)
            if [ "$UPDATES_ENABLED" != "1" ]; then
                echo "  ⚠ $BIN: installing $SPEC, which its pack now declares, failed — running the installed ${_was:-version}, as this jail's agent_updates holds it." >&2
            else
                _yolo_update_refused "" "$BIN ${_was:-(installed)} → $SPEC: installing the version its pack declares failed" \
                    "The pack declares $SPEC, and npm install -g $SPEC exited with an error (its output is above)." "$_was"
            fi
        fi
    fi
elif _update_due; then
    # EVERGREEN (§3.5, OQ-PD12). This branch used to be _poll_and_report: an hourly
    # "npm view" that printed "x -> y is available. Run yolo pack update" and installed
    # nothing. The ruling it implemented (docs/reference/trust-paths.md OQ-TP5, "no magical evergreen
    # npm packages") is NARROWED by OQ-PD3/PD11: it holds for PROJECT dependencies and
    # does not reach the agent class, whose members want to be current and have no pin to
    # be reproducible against.
    #
    # The objection the report answered — "the binary changed between two invocations with
    # nobody present" — is answered differently now rather than ignored: the trigger is the
    # user's OWN invocation of the agent, so there is always somebody present, and it is
    # the person who just typed the program's name. A failure here is scoped to that
    # command and never to the jail: a newer version that did not install STOPS that command
    # (PD-NF1), which _yolo_refuse_failed says and exits with, and the next invocation retries.
    _locked_update || true
    # A refusal RELEASES the claimed marker (LU-D10): the registry answered, so the next
    # invocation retries rather than quietly running the old version.
    _yolo_refuse_failed "$CHECK_MARKER"
fi

# --- transitive MCP server refresh (§3.5, OQ-PD12a) ---------------------------------
# The servers this agent connects to inherit ITS trigger: a server exists only to serve an
# agent, so there is no boot step and no timer — the refresh happens here, at the moment
# somebody typed the agent's name, and it must COMPLETE BEFORE THE EXEC because the agent
# spawns its servers itself and a half-updated set at connect time is worse than a stale one.
#
# SERVERS_* are BAKED, never read from the environment: macos-user execs these launchers under
# "env -i", so a ${YOLO_MCP_SERVERS:-} here would be populated on the container backends and
# empty on the one backend with no image to hide it. Same reason CAPTURES_DIR and
# _YOLO_RECEIPTS are baked; see ServerRefreshSpecs.
#
# The list is QUOTED into one argument and split in Go. UPDATES_ENABLED rides along
# because the policy gates the STALE half only — an absent server is installed whatever the
# policy says, for the same reason the cold-install arm above ignores it.
#
# "|| true": a server that could not be installed is REPORTED (the subcommand says so, and
# exits non-zero), and the agent still runs. Its own binary is present and runnable, and
# refusing to start it because one server failed to fetch would be the worse outcome. The one
# status that stops it is UPDATE_REFUSED: a server whose NEWER version did not install (PD-NF1).
_refresh_servers() {
    local rc=0
    command -v yolo >/dev/null 2>&1 || return 0
    YOLO_BYPASS_SHIMS=1 yolo internal refresh-servers \
        --home="$HOME" --npm="$SERVERS_NPM" \
        --updates="$UPDATES_ENABLED" --bin="$BIN" >&2 || rc=$?
    # UPDATE_REFUSED is a server whose NEWER version did not install (PD-NF1): the subcommand has
    # said the refusal, and the command stops. Any other status is advisory, as above.
    if [ "$rc" = "$UPDATE_REFUSED" ]; then exit "$UPDATE_REFUSED"; fi
    return 0
}

if [ "$SERVERS_ENABLED" = "1" ] && [ "$_YOLO_PROBE" != "1" ]; then
    _refresh_servers
fi
` + prelaunchRefreshCallShell + `
` + agentEnvShellFn + agentAuthPrelaunchShellFn + modelMenuShellFn + compileCacheShellFn + sandboxTmpdirEnvShellFn + `
if [ -x "$REAL_BIN" ]; then
    _yolo_launch_argv "$@"
    [ "$_YOLO_PROBE" = "1" ] || _yolo_model_menu
    exec __YOLO_EXEC_PREFIX__"$REAL_BIN" ${YOLO_ARGV[@]+"${YOLO_ARGV[@]}"}
elif [ "$_YOLO_MISPLACED" = 1 ]; then
    ` + npmMisplacedCall + `
    exit 1
else
    ` + installFailedLine + `
    exit 1
fi
`

// InstallOnlyEnv makes a native launcher INSTALL AND STOP, without running the program.
//
// It exists for `yolo capture` (program-delivery.md §6.3), which drives this very launcher
// inside a throwaway jail so that what a capture records is exactly what a launch would have
// installed — the alternative being a second implementation of "download the installer and
// run it", which is the drift this repo spends its comments avoiding.
//
// The exec has to be suppressed rather than tolerated. The capture surfaces are `~/.local`,
// `~/.npm-global` and `~/go`, and a tool run once writes its FIRST-RUN state into them:
// config, machine identifiers, telemetry opt-ins. Captured, that state is content-addressed
// into an entry and hardlinked into every workspace on the machine — §6.3's "an installer
// that personalizes at install time … defeats the sharing", arrived at by accident.
//
// IT HAS A SECOND CALLER NOW: the jail's readiness act (readiness.go, OQ-JR1), which runs every
// declared program's launcher with it in the provisioning stage, so that each is installed
// before the command runs. So the npm and source launchers honor it too, and in all three it
// means the same thing: install the program if it is absent, refresh nothing that is present,
// never run it, and exit 0 only when there is a program to run. The package-manager launcher
// (pnpm) still ignores it: no pack declares pnpm, so neither caller ever reaches it.
const InstallOnlyEnv = "YOLO_INSTALL_ONLY"

// FreshRefreshEnv makes a generated launcher refresh its declared program, then stop without exec.
const FreshRefreshEnv = "YOLO_PACK_UPDATE"

// NoTerminalVerb is the `yolo internal` verb the native launcher runs a vendor installer
// through, so that it has no controlling terminal and a /dev/null stdin (internal/notty,
// docs/design/provisioner-sets.md PS-D1). Spelled here, where the launcher template is, and
// dispatched on in internal/cli by this same constant.
const NoTerminalVerb = "no-terminal"

// CapturesDirEnv names the in-jail path of the machine's INSTALL-CAPTURE STORE, emitted by
// the run pipeline beside the `:ro` bind that puts it there (`internal/cli/run/assemble.go`),
// and on macos-user by the plan builder, naming the root-owned copy of the selected entries it
// stages under its state dir (macosuser.StagedCapturesRoot; install-capture.md hand-off H4).
//
// It is a host↔jail contract in the same class as YOLO_PACK_ROOT: the host decides where the
// store lands (a `/ctx` path, which only podman mounts) and tells the jail, because the jail
// cannot derive it — paths.CapturesDir() inside a jail resolves to the JAIL's home, which is a
// per-workspace bind and is not the machine-wide store at all.
//
// ⚠ It is in that class in the OTHER sense too. This comment said the host emits "the host path
// itself under Apple Container, which cannot nest the bind", and both halves were false — the
// same false premise, on the same backend, that left it with no packs at all (issue #44). AC
// nests binds fine (appleContainerBaseMounts nests GlobalCache), and a bare host path is not in
// the jail to begin with. What is actually in the way is `:ro`, which that backend ignores, and
// a WRITABLE machine-wide store is cross-jail injection rather than a degradation anyone may
// accept: see internal/cli/run/captures.go, which now emits nothing there.
//
// ABSENT MEANS "NO STORE", and four separate things produce that: a host yolo older than this
// variable, a macos-user launch that staged no entry (and every macos-user launch before H4),
// APPLE CONTAINER (per the above — and it always effectively had none, because the host path it
// used to be handed failed the launcher's `[ -d "$CAPTURES_DIR" ]` test), and the CAPTURE JAIL
// ITSELF — `yolo capture` suppresses the mount on purpose, so that the installer it runs cannot
// be satisfied by the very store it is filling (see internal/cli/capturehost.go).
const CapturesDirEnv = "YOLO_CAPTURES_DIR"

// nativeLauncherTemplate is the native agent launcher body. Same splice contract as
// npmLauncherTemplate: every sentinel is a shquote'd literal in a bare position, and the
// values that a string needs (BIN, URL) are shell variables assigned once at the top.
//
// IT IS AN UPDATER NOW, not only an installer (program-delivery.md §3.5, OQ-PD12/PD14).
// It used to run `"$REAL_BIN" install` on an hourly stamp — one hardcoded verb, with no
// status, no timeout, no lock and no policy — which is a no-op for every vendor whose verb
// is spelled something else. What replaces it is the pack's DECLARED verb (UPDATE_VERB),
// with the four properties §3.5 requires of an update: bounded (UPDATE_TIMEOUT, and the rest of
// the update bound in updatebound.go: detached from the terminal, killed UPDATE_GRACE after its
// SIGTERM, ended by a Ctrl-C without ending the launch), serialized against the other writers of
// this install prefix (LOCK_DIR), scoped to the invocation rather than to the jail, and not run
// at all when the jail's `agent_updates` policy says so (UPDATES_ENABLED). A7's V-axis prune
// rides the same success paths (_prune_versions), because the act that creates a version is the
// one that knows to delete the one it superseded, and runs once more on every launch path
// (_locked_prune, L7), so the versions no install or update of this workspace superseded go too.
const nativeLauncherTemplate = `#!/bin/bash
# Lazy-update launcher — installs/updates on first use, not at boot. BIN names the program.
set -euo pipefail
BIN=__YOLO_BIN__
URL=__YOLO_URL__
# The pack that declares BIN, which the line for an install that lands nowhere names.
PACK=__YOLO_PACK__
STAMP_DIR=__YOLO_STAMP_DIR__
REAL_BIN="$HOME/.local/bin/$BIN"
# 1 once the vendor installer this run started exited 0 and left no $REAL_BIN (_say_misplaced).
_YOLO_MISPLACED=0
` + checkClaimDeclShell + `
# A hung vendor updater must not hang the command the user actually typed (§3.5): after
# this many seconds the launcher proceeds with whatever is already installed.
UPDATE_TIMEOUT=60
# A lock nobody released — a killed shell, a jail torn down mid-update — must not freeze
# updates for the life of the home. Ten times the bound on a single attempt.
STALE_LOCK=600
# A7's keep-newest-K over the VENDOR's own version directory (agent-cli-copies.md, the
# V-axis prune): the live build plus one rollback target. This K is per workspace and over
# VERSIONS; it is NOT the capture store's K (OQ-PD17: machine-wide, 1), and neither is the N
# this corpus uses for the workspace count.
KEEP_VERSIONS=2
# The home-relative directory the vendor keeps one entry per version in: the pack's
# versions_dir, or .local/share/<bin>/versions when it declares none (packdecl
# Install.VersionsDirOrDefault is the one spelling of that default).
VERSIONS_DIR=__YOLO_VERSIONS_DIR__
# 1 when this jail's agent_updates policy lets this pack move. BAKED, so a launcher
# generated under a frozen policy carries no update branch at all.
UPDATES_ENABLED=__YOLO_UPDATES_ENABLED__
# The pack's declared update verb (OQ-PD14): the program's own argv, bin omitted.
# HAS_UPDATE_VERB gates every expansion of the array — bash before 4.4 treats
# "${arr[@]}" on an EMPTY array as an unbound variable under "set -u", and macos-user runs
# these launchers against a stock /bin/bash 3.2.
HAS_UPDATE_VERB=__YOLO_HAS_UPDATE_VERB__
UPDATE_VERB=(__YOLO_UPDATE_VERB__)
# The host a failed update verb is probed at (the pack's update_probes entry): the one the verb downloads from, or
# the installer's URL when the pack names none.
UPDATE_PROBE=__YOLO_UPDATE_PROBE__
# The pack's declared installer environment (installer_env): NAME=value words env(1) puts in
# front of the vendor's script, so they reach that one process and nothing else this launcher
# runs, the program included. A home-relative value expands from the same $HOME as REAL_BIN
# (installerEnvWords). HAS_INSTALLER_ENV gates the expansion for HAS_UPDATE_VERB's reason.
HAS_INSTALLER_ENV=__YOLO_HAS_INSTALLER_ENV__
INSTALLER_ENV=(__YOLO_INSTALLER_ENV__)
# Baked, never read from the environment: see receiptsFile.
_YOLO_RECEIPTS=__YOLO_RECEIPTS_FILE__
# The machine's install-capture store, as this jail sees it. Empty when there is none —
# baked at generation time for the same reason as the line above; see capturesDir.
CAPTURES_DIR=__YOLO_CAPTURES_DIR__
# The yolo-INSTALLED MCP server set, baked (see ServerRefreshSpecs). SERVERS_ENABLED is
# 0 when this jail has none, which bakes the whole refresh out of the hot path.
SERVERS_ENABLED=__YOLO_SERVERS_ENABLED__
SERVERS_NPM=__YOLO_SERVERS_NPM__
# The pack's declared LAUNCH FLAGS, baked (launchflags.go, DP-B44). HAS_LAUNCH_FLAGS gates
# every expansion of the array for HAS_UPDATE_VERB's reason: bash 3.2 under "set -u".
HAS_LAUNCH_FLAGS=__YOLO_HAS_LAUNCH_FLAGS__
LAUNCH_FLAGS=(__YOLO_LAUNCH_FLAGS__)
` + refreshDeclShell + probeArgsDeclShell + `
__YOLO_COMPATIBILITY__
` + modelMenuDeclShell + launchFlagsShellFn + `
if ! _yolo_compatibility_check; then exit 1; fi
# ONE lock per INSTALL PREFIX, not per program: §3.5's contention rule is about who may
# write into $HOME/.local, and two vendor updaters running there at once is what it
# forbids. On the container backends the prefix is a per-workspace bind and nothing can
# contend; macos-user shares one home across every workspace and session, which is the
# case this exists for.
LOCK_DIR="$HOME/.local/.yolo-update.lock"
# What a receipt calls the act that wrote the bytes. The install paths leave it alone; the
# update path flips it, so a reconcile can tell a cold install from an evergreen refresh.
_ACT=install
# 1 once an update could not download its installer, which is "could not check", not a failure
# (PD-NF3); _YOLO_INSTALL_WHY is what a failed installer run did, for the refusal's fact.
_YOLO_UNCHECKED=0
_YOLO_INSTALL_WHY=""

# --- re-entry ----------------------------------------------------------------------
# B2 PUT THE LAUNCH DIR AHEAD OF THE INSTALL PREFIXES, so a BARE-NAME call of this program
# from inside its own update — a vendor installer that runs "claude", an npm postinstall
# that runs "copilot" — now resolves back to this script. The launcher's own calls go
# through an absolute $REAL_BIN and are safe; the vendor's are not, and yolo does not
# control them. Without this guard the first invocation after the reorder is a fork bomb,
# not a subtle wrong answer.
#
# ONE variable holding a delimited SET, rather than one variable per bin: a bin name may
# carry characters no shell identifier may (- and .), so "YOLO_LAUNCHER_ACTIVE_$BIN" is
# not always a name that can be assigned at all.
case ":${_YOLO_LAUNCHER_ACTIVE:-}:" in
    *":$BIN:"*)
        if [ -x "$REAL_BIN" ]; then
            _yolo_launch_argv "$@"
            exec "$REAL_BIN" ${YOLO_ARGV[@]+"${YOLO_ARGV[@]}"}
        fi
        echo "  ⚠ $BIN not available" >&2
        exit 1
        ;;
esac
export _YOLO_LAUNCHER_ACTIVE="${_YOLO_LAUNCHER_ACTIVE:-}:$BIN"

mkdir -p "$STAMP_DIR"
mkdir -p "$HOME/.local"
` + stampMtimeFn + receiptShellFns + misplacedShellFn + `
` + updateBoundShellFn + prelaunchRefreshShellFn + `
# _take_lock is a NON-BLOCKING claim (_lock_try: an O_EXCL file, never mkdir), and both halves of that are the ruling rather than an
# implementation shortcut. There is no flock in the image and none on a stock macOS; and an
# invocation that cannot take the lock must PROCEED WITHOUT UPDATING and say so — the user
# typed the agent's name, so making them wait, or refusing, would be worse than running the
# version already on disk (§3.5).
_take_lock() {
    _LOCK_TOKEN="$$.${RANDOM:-0}.$(date +%s)"
    if _lock_try "$LOCK_DIR" "$_LOCK_TOKEN" "$STALE_LOCK"; then return 0; fi
    _LOCK_TOKEN=""
    return 1
}

# _drop_lock releases the lock only while it is still THIS launcher's: a lock another launcher
# broke as stale and re-took must survive the first holder finishing.
_LOCK_TOKEN=""
_drop_lock() {
    [ -n "$_LOCK_TOKEN" ] || return 0
    if [ "$(_lock_owner "$LOCK_DIR")" = "$_LOCK_TOKEN" ]; then rm -f "$LOCK_DIR" 2>/dev/null || true; fi
    _LOCK_TOKEN=""
}

# _prune_versions is A7 (agent-cli-copies.md, the V-axis prune): keep-newest-K over the
# vendor's own version directory, run by the act that created the new version, in this
# workspace, immediately, on success, and again by _locked_prune on every launch path.
#
# WHERE the versions live is the pack's to declare (VERSIONS_DIR): claude keeps them in
# ~/.local/share/claude/versions, codex in ~/.codex/packages/standalone/releases. Before the
# directory was declared the prune looked in the first shape only, so it never saw one codex
# release (docs/reference/agent-directory-map.md, Survey defects).
#
# IT NEEDS NO STORE, NO ORACLE AND NO ENUMERATION, and that is a property of the tree
# rather than a policy: the referrer set for $VERSIONS_DIR/* is ONE symlink chain from
# ~/.local/bin/<bin>, in the same per-workspace tree, so everything else there is
# unreferenced BY CONSTRUCTION for this workspace. Measured 2026-09-04 in this development
# jail: five claude builds totalling 1223.4 MiB, of which 1018.6 MiB — 83.3 % — were
# unreferenced. It needs no filesystem support either, so it behaves the same on ext4 and
# btrfs, which capture does not.
#
# THE SYMLINK IS ALSO THE GUARD. When $REAL_BIN is not a symlink that RESOLVES INTO that
# directory this does nothing at all: the referrer set is then unknown, and a prune that
# cannot name the live version has no business deleting anything. That is what makes it
# safe to call for every native program, including the ones that keep no version directory.
#
# RESOLVED THROUGH EVERY LINK, not read once. Claude's link names its build directly, but
# codex's names the vendor's "current" SELECTOR (~/.codex/packages/standalone/current/bin/codex,
# with current -> releases/<version>), so a single readlink never lands in the releases
# directory and the guard would find no live entry. _resolve_path follows the chain and then
# resolves the directory physically; the versions directory is resolved the same way, so a
# symlinked $HOME (a macOS temp dir, macos-user's links) compares like with like.
_resolve_path() {
    local p="$1" t hops=0 dir
    while [ -L "$p" ]; do
        hops=$((hops + 1))
        [ "$hops" -le 40 ] || return 1
        t=$(readlink "$p") || return 1
        case "$t" in
            /*) p="$t" ;;
            *) p="${p%/*}/$t" ;;
        esac
    done
    dir="${p%/*}"
    [ -n "$dir" ] || dir=/
    dir=$(CDPATH= cd -P -- "$dir" 2>/dev/null && pwd -P) || return 1
    printf '%s/%s\n' "${dir%/}" "${p##*/}"
}

_prune_versions() {
    local vdir="$HOME/$VERSIONS_DIR"
    [ -d "$vdir" ] || return 0
    [ -L "$REAL_BIN" ] || return 0
    vdir=$(CDPATH= cd -P -- "$vdir" 2>/dev/null && pwd -P) || return 0
    local live
    live=$(_resolve_path "$REAL_BIN") || return 0
    [ -n "$live" ] || return 0
    case "$live" in "$vdir"/*) ;; *) return 0 ;; esac
    # THE LIVE ENTRY IS THE DIRECTORY ENTRY, NOT THE SYMLINK'S TARGET, and conflating the
    # two deletes the running version. claude's builds are single FILES directly under
    # versions/ (measured 2026-09-04), so there $live IS the entry; a vendor that keeps a
    # directory per version has the binary one level deeper, and comparing the whole target
    # path against the entry then never matches — the guard silently stops guarding, in
    # exactly the rollback shape where it is the only thing standing between "keep newest K"
    # and an unusable launcher.
    local rest live_entry
    rest=${live#"$vdir"/}
    live_entry="$vdir/${rest%%/*}"
    local entry victims
    victims=$(
        for entry in "$vdir"/*; do
            [ -e "$entry" ] || continue
            printf '%s\t%s\n' "$(_stamp_mtime "$entry")" "$entry"
        done | sort -rn | tail -n "+$((KEEP_VERSIONS + 1))" | cut -f2-
    )
    [ -n "$victims" ] || return 0
    # A delete that fails is SAID, never claimed as a removal: the entry is still there, and
    # the next invocation's prune will try it again.
    while IFS= read -r entry; do
        if [ -n "$entry" ] && [ "$entry" != "$live_entry" ]; then
            if rm -rf -- "$entry"; then
                echo "  $BIN: removed superseded version ${entry##*/}" >&2
            else
                echo "  ⚠ $BIN: could not remove superseded version ${entry##*/}" >&2
            fi
        fi
    done <<YOLO_PRUNE_EOF
$victims
YOLO_PRUNE_EOF
    return 0
}


# _try_materialize puts an already-captured install into this home instead of downloading it
# (docs/reference/install-capture.md's *materialize*). Returns 0 only when $REAL_BIN
# exists afterwards; every other outcome falls through to the vendor installer below.
#
# THE FALLBACK IS NOT OPTIONAL. install-capture.md's Blockers say making a capture MANDATORY
# for this class is a behaviour change nobody has ruled on, and it would make a first run on
# a machine with no capture FAIL. So every failure here — no store, no entry for this
# bin+platform, a torn entry, a store on a filesystem that cannot even copy — is a miss, and
# a miss is silent about everything except what the materializer itself chose to say.
#
# IT IS REACHED FROM THE COLD-INSTALL ARM ONLY, which is OQ-CP4's ruling rather than an
# oversight: the store serves the FIRST install of each workspace and nothing after it, so
# materializing from the update arm would put a captured — by then superseded — build back
# over a newer one.
#
# It is a whole subprocess rather than shell that walks the tree, because the mechanism is a
# reflink ioctl: the fallback chain (reflink -> hardlink -> copy) has no shell spelling, and
# "cp --reflink=auto" is GNU-only and would silently take the copy arm on the BSD userland
# macos-user runs under.
_try_materialize() {
    [ -n "$CAPTURES_DIR" ] || return 1
    [ -d "$CAPTURES_DIR" ] || return 1
    command -v yolo >/dev/null 2>&1 || return 1
    YOLO_BYPASS_SHIMS=1 yolo internal capture-materialize \
        --store="$CAPTURES_DIR" --home="$HOME" --bin="$BIN" \
        --declared="$URL" --receipts="$_YOLO_RECEIPTS" || return 1
    [ -x "$REAL_BIN" ]
}

# _installer_body_kind says what a downloaded installer IS, judged by its first KiB (1024
# bytes), and prints one word. _run_installer runs the body only on "script".
#
#   binary   a NUL byte in the first KiB. Checked FIRST, so a "#!" line cannot vouch for
#            a body carrying one. A vendor CDN has served an executable where the install
#            script belonged (agy, in the Pack Installs workflow). Given such a body, bash
#            either says "cannot execute binary file" or, when the NUL comes after the
#            first line or two, RUNS everything before it. Bytes past the first KiB are not
#            examined: a self-extracting installer is a shell header with a binary payload
#            after it.
#   markup   the first line opens like HTML or XML: a moved endpoint answering 200 with
#            a web page.
#   script   the first line starts with "#!".
#   nontext  no "#!" line, and some byte that file(1)'s text table (text_chars in its
#            src/encoding.c) marks as never appearing in text: 0x01-0x06, 0x0E-0x19,
#            0x1C-0x1F or 0x7F. Bytes 0x80 and up are text there, so UTF-8 passes.
#   script   anything else. A shebang-less script is unusual but valid.
#
# BYTES ARE COUNTED BY tr AND wc, NEVER HELD IN A BASH VARIABLE: a bash string cannot hold
# a NUL at all, and the verdict must not depend on how one bash version stores the other
# control bytes (macos-user runs these launchers under a stock /bin/bash 3.2). head -c, tr
# and wc are in the image and in a stock macOS. LC_ALL=C makes every byte one character
# (BSD tr rejects bytes that are invalid in a UTF-8 locale), and YOLO_BYPASS_SHIMS keeps a
# user's blocked_tools from standing in for any of the three. No grep: a pack can block it.
# The body is a SUBSHELL, so neither export outlives the call.
#
# IT ALWAYS PRINTS A VERDICT. Only the two BYTE checks (binary, nontext) need head, tr and
# wc; without all three those checks are SKIPPED, never guessed, because with no tr the
# counts would differ for every body and everything would read as binary. The markup and
# "#!" checks are pure bash and run either way, so a missing tool costs only the byte
# checks and never the web-page refusal the launcher made before they existed.
_installer_body_kind() (
    export LC_ALL=C YOLO_BYPASS_SHIMS=1
    bytes=1
    command -v head >/dev/null && command -v tr >/dev/null && command -v wc >/dev/null || bytes=0
    kib=0
    if [ "$bytes" = 1 ]; then
        kib=$(( $(head -c 1024 "$1" | wc -c) ))
        if [ "$(( $(head -c 1024 "$1" | tr -d '\000' | wc -c) ))" -ne "$kib" ]; then
            echo binary
            exit 0
        fi
    fi
    first=""
    IFS= read -r first < "$1" || true
    shopt -s nocasematch
    if [[ "$first" =~ ^[[:space:]]*\<(\!doctype|html|\?xml) ]]; then
        echo markup
        exit 0
    fi
    shopt -u nocasematch
    case "$first" in
        '#!'*)
            echo script
            exit 0
            ;;
    esac
    if [ "$bytes" = 1 ] &&
        [ "$(( $(head -c 1024 "$1" | tr -d '\001-\006\016-\031\034-\037\177' | wc -c) ))" -ne "$kib" ]; then
        echo nontext
        exit 0
    fi
    echo script
)

# _run_without_terminal runs its arguments as a command with NO CONTROLLING TERMINAL and a
# /dev/null stdin (docs/design/provisioner-sets.md PS-D1), for the vendor installer below, on
# first use and on update alike. A /dev/null stdin alone does not stop a prompt: an installer
# written to survive "curl | sh" reads /dev/tty, and codex's asked "Start Codex now? [y/N]"
# there, so the installer is started in a session of its own, which has no /dev/tty. A shell
# cannot drop its terminal itself, so yolo does it (yolo internal no-terminal, internal/notty),
# and forwards a Ctrl-C to the installer while it waits, then dies of it too, so this launcher
# stops as it did when the installer shared its terminal. Output still reaches the terminal,
# on stderr.
#
# ASKED FIRST, BECAUSE A yolo WITHOUT THE VERB IS POSSIBLE: none on PATH, or one older than
# this launcher. The jail's own yolo is this build's, so the probe costs one exec on an install
# that downloads a vendor script anyway. Without the verb the installer keeps the /dev/null
# stdin and loses only the terminal half, and the launcher says so.
_run_without_terminal() {
    local detach=0 probe=0
    if command -v yolo >/dev/null 2>&1; then
        YOLO_BYPASS_SHIMS=1 yolo internal ` + NoTerminalVerb + ` -- true </dev/null >/dev/null 2>&1 || probe=$?
        if [ "$probe" = 0 ]; then detach=1; fi
        _probe_interrupted "$probe"
    fi
    # An update's Ctrl-C during the probe (see _bounded and _probe_interrupted): run nothing rather
    # than the fallback.
    if [ "$_YOLO_INTERRUPTED" = 1 ]; then return 130; fi
    if [ "$detach" = 1 ]; then
        YOLO_BYPASS_SHIMS=1 yolo internal ` + NoTerminalVerb + ` -- "$@" </dev/null
        return
    fi
    echo "  (yolo cannot detach $BIN's installer from this terminal here; it runs with no stdin)" >&2
    YOLO_BYPASS_SHIMS=1 "$@" </dev/null
}

# _run_installer downloads the vendor's script and runs it. IT RETURNS A STATUS, and that
# status is load-bearing for update mode alone — the same split the npm template carries,
# for the same reason: update mode exits instead of exec'ing, so the "-x $REAL_BIN" test at
# the bottom of this script never runs there, and without a status "yolo pack update"
# reports success for a refresh that installed nothing.
#
# The cold launch path drops it explicitly ("|| true") rather than by accident: there the -x test
# at the bottom is the verdict. A failed UPGRADE still leaves a working binary, but a launch does
# not quietly run it: _update classifies the failure, and its call site refuses (PD-NF1).
_run_installer() {
    if [ "$_ACT" = update ]; then
        echo "  Updating $BIN (re-running its installer — the pack declares no verb)..." >&2
    else
        echo "  Installing $BIN..." >&2
    fi
    # Download to a file BEFORE running it, rather than curl | bash. A stale or moved
    # installer endpoint usually keeps answering 200 with a web page, and piping that
    # straight into bash reports the HTML as a bash syntax error plus a curl broken-pipe
    # error — three messages, none naming the wrong URL. Landing it first lets us say so.
    local script
    script="$(mktemp -t "$BIN-install-XXXXXX.sh")"
    # "$URL", quoted at the point of use as well as at the splice: the Go side hands this
    # script a shell literal, and the variable it lands in must still reach curl as ONE
    # argv word rather than as however many the value's spaces suggest.
    if ! YOLO_BYPASS_SHIMS=1 curl -fsSL "$URL" -o "$script"; then
        echo "  ⚠ $BIN installer download failed: $URL" >&2
        echo "    (no network, or the endpoint moved — nothing was changed on disk.)" >&2
        rm -f "$script"
        # An UPDATE that could not fetch its installer could not check for a newer version, which
        # is not a failure of the update (PD-NF1, PD-NF3): the launch runs what is installed.
        _YOLO_UNCHECKED=1
        return 1
    fi
    # Only a body that looks like a script reaches bash; see _installer_body_kind, which
    # always prints a verdict (a coreutil missing from PATH skips its byte checks rather
    # than failing the call, so no fallback verdict is needed here).
    local kind why=""
    kind=$(_installer_body_kind "$script")
    case "$kind" in
        markup) why="it served a web page." ;;
        binary) why="it served binary data (a NUL byte in its first KiB)." ;;
        nontext) why="it served bytes that are neither a #! script nor text." ;;
    esac
    if [ -n "$why" ]; then
        echo "  ⚠ $BIN installer URL is not a shell script — $why" >&2
        echo "    $URL" >&2
        if [ "$kind" = markup ]; then
            echo "    The pack's install.installerUrl is probably stale; check the tool's docs" >&2
            echo "    for its current install command." >&2
        else
            echo "    Nothing was run. A vendor CDN serving the wrong file has been transient" >&2
            echo "    before, so retry; if it persists, the pack's installer URL no longer" >&2
            echo "    names an install script." >&2
        fi
        rm -f "$script"
        _YOLO_INSTALL_WHY="its installer URL ($URL) did not serve a shell script (${why%.})"
        return 1
    fi
    local irc=0
    # The installer's whole output to STDERR, as the npm template's install: a cold install runs
    # in front of the exec, so a piped launch ("$BIN -p … | consumer") must receive the
    # program's output and nothing else.
    if [ "$HAS_INSTALLER_ENV" = "1" ]; then
        _run_without_terminal env "${INSTALLER_ENV[@]}" bash "$script" >&2 || irc=$?
    else
        _run_without_terminal bash "$script" >&2 || irc=$?
    fi
    rm -f "$script"
    # A Ctrl-C stopped the installer partway, so what it left is not an install a receipt may
    # vouch for (PS-D7). Only an UPDATE gets here interrupted: a cold install runs outside
    # _shielded, so its Ctrl-C ends this launcher instead, there being nothing to run.
    if [ "$_YOLO_INTERRUPTED" = 1 ]; then
        return 130
    fi
    # AN UPDATE THE INSTALLER SAID FAILED did not update, whatever it left: the program on disk is
    # the version it was meant to replace, which a receipt must not vouch for and a launch must not
    # quietly run (PD-NF1). A cold install keeps the landing-path test below, there being no
    # previous version to confuse with the new.
    if [ "$_ACT" = update ] && [ "$irc" != 0 ]; then
        _YOLO_INSTALL_WHY="its installer ($URL) exited with status $irc (its output is above)"
        return "$irc"
    fi
    # A receipt only for a run that LEFT SOMETHING, and the same test is the status. An
    # installer can fail loudly (exit 1, nothing downloaded) or quietly (exit 0, the binary
    # under a prefix this launcher never looks at); the LANDING PATH is what separates both
    # from a real install. The quiet one is not a failed install, and the last line says what
    # it is (_say_misplaced): its exit status is kept for that alone.
    if [ ! -x "$REAL_BIN" ]; then
        if [ "$irc" = 0 ]; then _YOLO_MISPLACED=1; fi
        return 1
    fi
    _YOLO_MISPLACED=0
    # $REAL_BIN twice, and the two arguments are different questions: the fourth is the
    # file to DIGEST (the resolved identity), the sixth is the LANDING PATH (§6's tuple).
    # They coincide here because an installer's only observable output is the binary it
    # left; at the npm funnels they do not. An installer publishes no lockable artifact, so
    # what it LEFT is the only resolved identity there is (§6.3).
    _yolo_receipt __YOLO_RECEIPT_HEAD__ "" "" "$REAL_BIN" "$_ACT" "$REAL_BIN"
    return 0
}

# _do_install is the COLD path: nothing at $REAL_BIN, so try the capture store first and
# fall through to the vendor's installer.
_do_install() {
    local rc=0
    # THE CAPTURE COMES FIRST, before the download. This is the branch
    # the whole subsystem exists for: the second workspace on a machine stops refetching an
    # agent CLI that the first one already paid for (1.2 GB for claude, measured 2026-09-03,
    # and ~/.local is a per-workspace bind).
    if ! _try_materialize; then
        _run_installer || rc=$?
    fi
    if [ "$rc" = 0 ]; then _prune_versions; fi
    return "$rc"
}

# _update is the evergreen act (§3.5): run the pack's DECLARED verb against the installed
# program, or — absent a verb — re-run the vendor's installer, which is OQ-PD14's fallback
# for via: installer.
#
# NO RECEIPT FOR THE VERB BRANCH, deliberately. The verb is the vendor's own updater: it
# decides whether anything moved, to what, and where it put it, and the launcher can observe
# none of that — a receipt written here would be a guess with a timestamp on it. The drift
# it leaves is the RECONCILE's to report, against the bytes on disk rather than against a
# claim (program-delivery.md §6.3, §10 step two). The installer fallback DOES write one,
# because there yolo ran the install itself.
#
# It returns the update's status, for _run_installer's reason, and leaves
# no stamp: the once-per-jail-start claim (_update_due) is what keeps a failed attempt from being
# retried on the next invocation a second later.
_update() {
    local rc=0
    if [ "$HAS_UPDATE_VERB" = "1" ]; then
        echo "  Updating $BIN..." >&2
        _bounded "$REAL_BIN" "${UPDATE_VERB[@]}" >&2 || rc=$?
    else
        _ACT=update
        _run_installer || rc=$?
    fi
    if [ "$rc" = 0 ]; then
        _prune_versions
    elif [ "$_YOLO_MISPLACED" = 1 ]; then
        # An installer that reported success and took the program away did not FAIL: the line
        # for what it did is _say_misplaced's, at either end of this script, and "running the
        # installed version" would name one that is gone.
        :
    elif [ "${YOLO_PACK_UPDATE:-}" = "1" ] || [ "$_YOLO_INTERRUPTED" = 1 ]; then
        # Update mode says its outcome and exits non-zero; a Ctrl-C runs what is installed (PD-NF4).
        _say_not_updated update "$rc"
    elif [ "$_YOLO_UNCHECKED" = 1 ]; then
        echo "  $BIN: could not download its installer to check for a newer version — running the installed version. It asks again the next time this jail starts (yolo stop on the host, then launch), or now with: yolo pack update." >&2
    elif [ "$HAS_UPDATE_VERB" = "1" ]; then
        # The vendor's verb has no version query: its upstream decides (PD-NF3).
        _yolo_failed_act "$rc" "its update ($BIN ${UPDATE_VERB[*]})" _yolo_url_reachable "$UPDATE_PROBE"
    else
        # The installer was fetched, so its upstream answered: the re-run's failure refuses.
        _YOLO_FAIL_HEAD="$BIN: re-running its installer to update it failed"
        _YOLO_FAIL_FACT="${_YOLO_INSTALL_WHY:-its installer ($URL) failed (its output is above)}."
    fi
    return "$rc"
}

# _update_due decides whether this invocation CHECKS, by CLAIMING the check (LU-D5): it creates
# CHECK_DIR/<bin>.<id> with noclobber, which opens O_CREAT|O_EXCL, so of any number of invocations
# in one jail start exactly one wins and updates. No clock is read, and no mkdir lock is used (the
# mkdir mutex is not exclusive on uutils coreutils). UPDATES_ENABLED is checked FIRST because it is
# the one gate that is not about the start: a jail whose agent_updates policy freezes this pack
# must not even ask what the record says. An absent record checks nothing and says so (LU-D6): the
# boot is the only writer, and a second one minted here would break one-writer state. A native
# program has no version query, so the line says "the installed version".
_update_due() {
    [ "$UPDATES_ENABLED" = "1" ] || return 1
    local id=""
    if [ -f "$JAIL_START_FILE" ]; then id=$(<"$JAIL_START_FILE") || id=""; fi
    if [ -z "$id" ]; then
        echo "  $BIN: this jail has no start record, so it checked nothing for updates — running the installed version. Relaunch the jail (yolo stop on the host, then launch) to write it." >&2
        return 1
    fi
    mkdir -p "$CHECK_DIR" 2>/dev/null || return 1
    local marker="$CHECK_DIR/$BIN.$id"
    # The subshell keeps noclobber off every other redirection in this script.
    if ( set -o noclobber; : > "$marker" ) 2>/dev/null; then
        CHECK_MARKER="$marker"
        _collect_check_garbage "$marker"
        return 0
    fi
    return 1
}

` + checkClaimShellFns + `

# _locked_update holds the install-prefix lock across the whole act, and is the only caller
# on the launch path. Both the "cannot take it" message and the drop live here so the two
# entry points cannot come to disagree about them. The act is _shielded, which also drops the
# lock: a Ctrl-C ends the act and the launch goes on with the installed version, and a SIGTERM
# or SIGHUP drops the lock (and releases the claimed check) before it ends the launcher. A held
# lock releases the claim too: nothing was checked, so the next invocation of this start may.
_locked_update() {
    local rc=0
    if ! _take_lock; then
        echo "  $BIN: another update is in progress — running the installed version." >&2
        _release_check
        return 0
    fi
    _shielded _drop_lock_signalled _update || rc=$?
    return "$rc"
}

# _locked_prune is A7 AT EVERY INVOCATION (L7, docs/reference/disk-footprint.md "The levers"): the
# install and update arms prune only what they superseded, so the versions on disk before A7
# shipped, and those a workspace collects while its agent is not due an update or its policy
# freezes it, were reached by nothing. The prune's evidence is the live symlink whatever ran
# before it, so it runs on the launch path every time, under a frozen policy too: it moves no
# version, keeping the live build and one rollback target.
#
# FREE WHEN THERE IS NOTHING TO DO, because it is on the path of every command the user types:
# the entry count is a glob and a loop, both builtins, and only a directory holding more than
# KEEP_VERSIONS entries pays for the lock and the prune's own subprocesses. A count past K is
# not a verdict (the live entry may be one of them); _prune_versions decides that.
#
# IT TAKES THE INSTALL-PREFIX LOCK, and yields without a word when it cannot: an update in
# another shell writes the same version directory, possibly between writing a new version and
# repointing the symlink at it, and prunes on its own success.
#
# IT CAN NEVER FAIL THE COMMAND. This script runs under "set -e", and the install and update
# arms reach _prune_versions inside an "||" list, where bash ignores errexit, while this is the
# first caller on a bare line. Without the "|| true" on _prune_versions a delete the user cannot
# make (a version tree they cannot write) exited the launcher before the exec, with the lock
# still held, on every invocation after; the one at the call site keeps any later line of this
# function from doing the same.
_locked_prune() {
    local vdir="$HOME/$VERSIONS_DIR" n=0 entry
    [ -d "$vdir" ] || return 0
    [ -L "$REAL_BIN" ] || return 0
    for entry in "$vdir"/*; do
        [ -e "$entry" ] || continue
        n=$((n + 1))
    done
    [ "$n" -gt "$KEEP_VERSIONS" ] || return 0
    _take_lock || return 0
    _prune_versions || true
    _drop_lock
    return 0
}

if [ "${YOLO_PACK_UPDATE:-}" = "1" ]; then
    # Update mode EXITS instead of exec'ing: "yolo pack update" walks every declared
    # program in turn and must refresh them, not launch them. It ignores the stamp AND the
    # policy — a human asked for this one, now, which is the job §3.5 leaves the verb: it
    # is the only way to refresh a pack whose agent_updates is false.
    _rc=0
    if [ ! -x "$REAL_BIN" ]; then
        _do_install || _rc=$?
    elif _take_lock; then
        _shielded _drop_lock _update || _rc=$?
    else
        echo "  ⚠ $BIN: another update holds the install-prefix lock — nothing refreshed." >&2
        _rc=1
    fi
    # An installer that exited 0 and left nothing to run (_run_installer) gets the launch path's
    # last line here too, rather than a bare non-zero exit.
    if [ "$_YOLO_MISPLACED" = 1 ]; then
        ` + installerMisplacedCall + `
        _rc=1
    fi
    if ! _yolo_compatibility_check; then exit 1; fi
    exit "$_rc"
fi
` + treeGateShell + `
if [ ! -x "$REAL_BIN" ]; then
    # Cold home: install, and do not let a failure be the verdict — the -x test at the
    # bottom is, because it answers the question this path actually has (is there something
    # to exec?). A version probe installs too: without it nothing answers.
    _do_install || true
    # A success installed the LATEST: it records this start's marker (_record_cold_install_check).
    _record_cold_install_check
elif [ "$_YOLO_PROBE" = "1" ]; then
    # A VERSION PROBE (probeargs.go) answers with what is installed: no update.
    :
elif [ "${` + InstallOnlyEnv + `:-}" != "1" ] && _update_due; then
    # Never in install-only mode: the readiness act asks only that the program be present, and
    # a refresh stays the invocation's (OQ-PD12a). A capture's home is cold, so it never got here.
    # A failed update whose upstream answered STOPS the command (PD-NF1), and the refusal RELEASES
    # the claimed marker (LU-D10), so the next invocation retries.
    _locked_update || true
    _yolo_refuse_failed "$CHECK_MARKER"
fi
if ! _yolo_compatibility_check; then exit 1; fi
# Whatever ran above, or nothing: see _locked_prune.
_locked_prune || true
# INSTALL AND STOP. See InstallOnlyEnv: yolo capture needs the install this launcher
# performs and must not have the program RUN afterwards, because a first run writes the
# tool own state into the very directories the capture is about to record.
#
# Nothing to run ends with the launch path's own words for why (_say_misplaced), or the failed
# install's without its retry: what retries a capture is its caller, "yolo capture" again or the
# next launch, not a run of the program.
if [ "${` + InstallOnlyEnv + `:-}" = "1" ]; then
    if [ -x "$REAL_BIN" ]; then
        exit 0
    fi
    if [ "$_YOLO_MISPLACED" = 1 ]; then
        ` + installerMisplacedCall + `
    else
        echo "  ⚠ $BIN not available: its install failed, above." >&2
    fi
    exit 1
fi

# --- transitive MCP server refresh (§3.5, OQ-PD12a) ---------------------------------
# The servers this agent connects to inherit ITS trigger: a server exists only to serve an
# agent, so there is no boot step and no timer — the refresh happens here, at the moment
# somebody typed the agent's name, and it must COMPLETE BEFORE THE EXEC because the agent
# spawns its servers itself and a half-updated set at connect time is worse than a stale one.
#
# SERVERS_* are BAKED, never read from the environment: macos-user execs these launchers under
# "env -i", so a ${YOLO_MCP_SERVERS:-} here would be populated on the container backends and
# empty on the one backend with no image to hide it. Same reason CAPTURES_DIR and
# _YOLO_RECEIPTS are baked; see ServerRefreshSpecs.
#
# The list is QUOTED into one argument and split in Go. UPDATES_ENABLED rides along
# because the policy gates the STALE half only — an absent server is installed whatever the
# policy says, for the same reason the cold-install arm above ignores it.
#
# "|| true": a server that could not be installed is REPORTED (the subcommand says so, and
# exits non-zero), and the agent still runs. Its own binary is present and runnable, and
# refusing to start it because one server failed to fetch would be the worse outcome. The one
# status that stops it is UPDATE_REFUSED: a server whose NEWER version did not install (PD-NF1).
_refresh_servers() {
    local rc=0
    command -v yolo >/dev/null 2>&1 || return 0
    YOLO_BYPASS_SHIMS=1 yolo internal refresh-servers \
        --home="$HOME" --npm="$SERVERS_NPM" \
        --updates="$UPDATES_ENABLED" --bin="$BIN" >&2 || rc=$?
    # UPDATE_REFUSED is a server whose NEWER version did not install (PD-NF1): the subcommand has
    # said the refusal, and the command stops. Any other status is advisory, as above.
    if [ "$rc" = "$UPDATE_REFUSED" ]; then exit "$UPDATE_REFUSED"; fi
    return 0
}

if [ "$SERVERS_ENABLED" = "1" ] && [ "$_YOLO_PROBE" != "1" ]; then
    _refresh_servers
fi

` + prelaunchRefreshCallShell + `
` + agentEnvShellFn + agentAuthPrelaunchShellFn + modelMenuShellFn + compileCacheShellFn + sandboxTmpdirEnvShellFn + `
if [ -x "$REAL_BIN" ]; then
    _yolo_launch_argv "$@"
    [ "$_YOLO_PROBE" = "1" ] || _yolo_model_menu
    exec "$REAL_BIN" ${YOLO_ARGV[@]+"${YOLO_ARGV[@]}"}
elif [ "$_YOLO_MISPLACED" = 1 ]; then
    ` + installerMisplacedCall + `
    exit 1
else
    ` + installFailedLine + `
    exit 1
fi
`

// pkgManagerLauncherTemplate is the per-manager package-manager launcher body. Same splice
// contract as npmLauncherTemplate; this is the template the contract was READ OFF, since its
// stamp dir was the one value in the file already spliced as a quoted literal.
const pkgManagerLauncherTemplate = `#!/bin/bash
set -euo pipefail
export NPM_CONFIG_PREFIX="${NPM_CONFIG_PREFIX:-$HOME/.npm-global}"
export NPM_CONFIG_CACHE="${NPM_CONFIG_CACHE:-$HOME/.cache/npm}"
BIN=__YOLO_BIN__
STAMP_DIR=__YOLO_STAMP_DIR__
# A FAILED install is recorded as $STAMP_DIR/$BIN.failed.<id>, one per jail start (LU-D7): <id> is
# what the boot's write_jail_start wrote, read with "$(<file)" (bash 3.2, env -i). It is retried at
# the next jail start, never on a clock. With no record nothing can be recorded, so a cold install
# is attempted every run, and the launcher never mints a record (the boot is its only writer).
JAIL_START_FILE="$HOME/.local/state/yolo/jail-start"
START_ID=""
if [ -f "$JAIL_START_FILE" ]; then START_ID=$(<"$JAIL_START_FILE") || START_ID=""; fi
FAILED_MARKER=""
if [ -n "$START_ID" ]; then FAILED_MARKER="$STAMP_DIR/$BIN.failed.$START_ID"; fi
REAL_BIN="$NPM_CONFIG_PREFIX/bin/$BIN"
# Only the install SPEC, deliberately: unlike the agent launcher this body never indexes
# node_modules and never calls "npm view", which are the only two things the bare package
# NAME is good for. Carrying an unread PKG beside it would read as "the name matters here
# too" and invite the next edit to use it in a place only the spec belongs.
SPEC=__YOLO_SPEC__  # what npm install is handed: name@<selector>
# Baked, never read from the environment: see receiptsFile.
_YOLO_RECEIPTS=__YOLO_RECEIPTS_FILE__
# A pack's declared LAUNCH FLAGS for this name, baked (launchflags.go, DP-B44). No SHIPPED
# pack declares a flag for a package manager, so this is "0" in every jail today — and a
# carrier that silently dropped a flag SOME pack could declare is the partial injector
# OQ-DP7 forbids, which is why the switch is here rather than reasoned away.
HAS_LAUNCH_FLAGS=__YOLO_HAS_LAUNCH_FLAGS__
LAUNCH_FLAGS=(__YOLO_LAUNCH_FLAGS__)
` + launchFlagsShellFn + `

mkdir -p "$STAMP_DIR"
` + stampMtimeFn + receiptShellFns + misplacedShellFn + `
# OQ-PD19: if mise configures this tool for $PWD (root or subdir), delegate to mise rather
# than shadowing a project's pin with npm's pnpm@latest. Failing to install or resolve a
# mise-configured pin exits with mise's error instead of silently substituting pnpm@latest
# (P6, PD-NF1).
if command -v mise >/dev/null 2>&1; then
    _mise_line=$(mise ls --current "$BIN" 2>/dev/null || true)
    _mise_tool=""
    if [ -n "$_mise_line" ]; then
        read -r _mise_tool _ <<< "$_mise_line" || _mise_tool=""
    fi
    if [ -n "$_mise_tool" ]; then
        _mise_bin=$(mise which "$BIN" 2>/dev/null || true)
        if [ -z "$_mise_bin" ] || [ ! -x "$_mise_bin" ]; then
            mise install "$_mise_tool" >&2
            _mise_bin=$(mise which "$BIN")
        fi
        if [ -z "$_mise_bin" ] || [ ! -x "$_mise_bin" ]; then
            echo "  ⚠ $BIN not available: mise configured $_mise_tool for $PWD, but mise which $BIN returned no executable." >&2
            exit 1
        fi
        _yolo_launch_argv "$@"
        exec "$_mise_bin" ${YOLO_ARGV[@]+"${YOLO_ARGV[@]}"}
    fi
fi

if [ ! -x "$REAL_BIN" ]; then
    # Throttle repeated install attempts after a failure to once per jail start — without this,
    # every invocation would re-hit npm registry when offline / install is broken. The marker is a
    # failed install's alone (below).
    SHOULD_INSTALL=1
    pm_rc=1  # npm install's status; stays 1 when this run does not install
    if [ -n "$FAILED_MARKER" ] && [ -f "$FAILED_MARKER" ]; then
        SHOULD_INSTALL=0
    fi
    if [ "$SHOULD_INSTALL" = "1" ]; then
        echo "  Installing $SPEC..." >&2
        # The status is CAPTURED, not dropped with "|| true". This install is one of the
        # "every install yolo itself runs" set (§10 step one) and it is the one that fails
        # most often — the once-per-start throttle above exists because offline attempts are
        # routine — so a receipt appended unconditionally would record an install that never
        # happened, on exactly the boots where the record matters. The launch path's verdict
        # is still the -x test below, unchanged: this captures the status to decide whether
        # to RECORD, never whether to proceed.
        pm_rc=0
        # npm's whole log to STDERR, as the agent launcher's: a piped "$BIN … | consumer" must
        # receive the program's output and nothing else.
        YOLO_BYPASS_SHIMS=1 npm install -g --prefer-online "$SPEC" >&2 || pm_rc=$?
        if [ "$pm_rc" = 0 ]; then
            # No "resolved": reading the installed version means indexing node_modules by
            # package NAME, and this body deliberately carries only the spec (see above).
            # The omission says "unknown" rather than inventing a version — the same rule
            # _resolved_version follows in the agent launcher.
            _yolo_receipt __YOLO_RECEIPT_HEAD__ "$SPEC" "" "" install "$REAL_BIN"
            # THE MARKER RECORDS A FAILURE, AND NOTHING ELSE, so the throttled line below is
            # true whenever it prints. It was touched after a success too, so a pnpm removed
            # after its install was not installed again, and the run said its install had
            # failed. A success removes every start's marker.
            rm -f "$STAMP_DIR/$BIN".failed.* 2>/dev/null || true
        elif [ -n "$FAILED_MARKER" ]; then
            : >> "$FAILED_MARKER" 2>/dev/null || true
        fi
    fi
fi

if [ -x "$REAL_BIN" ]; then
    _yolo_launch_argv "$@"
    exec "$REAL_BIN" ${YOLO_ARGV[@]+"${YOLO_ARGV[@]}"}
elif [ "${pm_rc:-1}" = 0 ]; then
    # npm said it installed SPEC and left no $REAL_BIN: not a failed install, and not one a
    # retry fixes, since the next run installs the same way (_say_misplaced).
    _say_misplaced "npm reported installing $SPEC" "` + yoloOwnerLine + `"
    exit 1
else
    # THE THROTTLE DECIDES WHAT THE NEXT STEP IS. Unlike the agent launchers, a failed install
    # here is retried only at the next jail start, so "run it again" would be false for the rest
    # of this one: the line says when a run retries, and the command that retries now, which
    # removes the marker the throttle reads. With no start record nothing throttles, so a run
    # again retries.
    if [ -z "$FAILED_MARKER" ]; then
        echo "  ⚠ $BIN not available: its install failed, above. Run $BIN again to retry the install." >&2
        exit 1
    elif [ "${SHOULD_INSTALL:-0}" = "1" ]; then
        echo "  ⚠ $BIN not available: its install failed, above. Relaunching the jail (yolo stop on the host, then launch) retries it." >&2
    else
        echo "  ⚠ $BIN not available: its install failed earlier in this jail start, so this run did not try again. Relaunching the jail (yolo stop on the host, then launch) retries it." >&2
    fi
    echo "    To retry the install now: rm -f $(printf '%q' "$FAILED_MARKER") && $(printf '%q' "$BIN")" >&2
    exit 1
fi
`
