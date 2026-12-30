package jailcontent

// briefingcore.go renders the CORE of a jail's briefing (a term coined in
// docs/reference/agent-briefings.md#what-a-composed-briefing-contains): the part of yolo's body every agent loads at session start.
// It builds a model and does not instruct a procedure (P1): a line stays here only if an agent
// that never read it would do damage or waste a turn before it had a reason to look anything up.
// The rest is in the topic files (briefingtopics.go), which the closing pointer names.
//
// EACH LINE IS CONDITIONAL ON THE FACT IT STATES, as the body was: no forwarded port, no port
// clause; no block, no blocked line. Its size is a test (TestTheCoreFitsItsBudget, BD-D4), whose
// failure names moving text to a topic file, never raising the number.

import (
	"slices"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/durable"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// corePortListMax is how many port entries the core's network line lists before it gives the
// count instead (docs/reference/agent-briefings.md#budgets-and-the-size-line: past four, a jail's ports must not grow the
// core by one entry each). The network topic lists every one.
const corePortListMax = 4

// coreLoopholeListMax is how many active CLI-bearing loopholes the core lists before it gives
// the count and names the loopholes topic instead (BD-D12).
const coreLoopholeListMax = 4

// coreLines are the core's bullets and its pointer, after the header and any alert.
func coreLines(in BriefingInput, v briefingView, topics []BriefingTopic) []string {
	lines := []string{coreWorkspaceLine(in, v), coreSurvivesLine(in, v), coreNetworkLine(in, v), coreNotInHereLine(in)}
	if lh := coreLoopholesLine(in.Loopholes); lh != "" {
		lines = append(lines, lh)
	}
	// The host-requests topic carries the procedure; this always-loaded line makes the host-only
	// trigger visible before the refusal and approval reminders.
	lines = append(lines, "- **Host-only work**: Need host environment/capability? Run `yolo host-run check [--name <id>] -- <cmd>` first, then request `yolo host-run`; "+
		"no confinement bypass or human handoff. Relay full refusal menu; one command per code block. "+
		"Background `yolo wait <id>`; retry once on exit 0. Human runs `yolo approve`, `yolo config apply`, `yolo allow`.")
	if blocked := coreBlockedLine(in.BlockedTools); blocked != "" {
		lines = append(lines, blocked)
	}
	if goCache := coreGoCacheLine(in); goCache != "" {
		lines = append(lines, goCache)
	}
	if pkgUp := corePackUpgradeLine(in); pkgUp != "" {
		lines = append(lines, pkgUp)
	}
	return append(lines, "", corePointer(in, topics), "")
}

func coreWorkspaceLine(in BriefingInput, v briefingView) string {
	if v.native {
		return "- **Workspace**: `" + in.Workspace + "` (host dir; no `/workspace`)."
	}
	return "- **Workspace**: `/workspace` is the host dir `" + in.Workspace + "`, bind-mounted live (same files)."
}

// coreSurvivesLine answers where work that must outlive a restart goes, from the same durable dir
// and persistence map as the storage topic: the two cannot disagree about a path.
func coreSurvivesLine(in BriefingInput, v briefingView) string {
	var parts []string
	d := in.Durable
	// On a native backend the durable dir is spelled from the workspace the line above names, and
	// the home persists too: the macos-user header's home sentences, in one clause
	// (macosUserHomeLines open the storage topic).
	home, dir := "", ""
	if d != nil {
		dir = d.Path
	}
	if v.native {
		home = " your home (this workspace's own; its machine-wide logins and caches are shared),"
		if rel, ok := strings.CutPrefix(dir, strings.TrimRight(in.Workspace, "/")+"/"); ok && in.Workspace != "" {
			dir = rel
		}
	}
	// Without a durable dir the home, when it persists, is the second of two things kept.
	kept := "the workspace"
	if home != "" {
		kept += " and" + strings.TrimSuffix(home, ",")
	}
	switch {
	case d != nil && d.Path != "":
		s := "the workspace," + home + " and `$" + durable.EnvVar + "` (`" + dir + "`) for scratch/worktrees."
		if d.Caveat != "" {
			s += " ⚠ " + d.Caveat
		}
		parts = append(parts, s)
	case d != nil:
		reason := d.Unavailable
		if reason == "" {
			reason = "yolo could not make it"
		}
		parts = append(parts, kept+"; no durable dir this launch ("+reason+"), so tell the user.")
	default:
		parts = append(parts, kept+".")
	}
	if m := in.Persistence; m != nil && !v.native {
		if slices.Contains(m.Of(PathPerLaunch), "/tmp") {
			parts = append(parts, "`/tmp` does not.")
		}
		if m.HomeIsDurable(v.home) {
			parts = append(parts, "Home is writable and kept.")
		} else {
			parts = append(parts, "Most of home is read-only.")
		}
	}
	yolo := "`" + v.workspace + "/.yolo`"
	if v.native {
		yolo = "`.yolo`"
	}
	parts = append(parts, "Never remove "+yolo+" or `git clean -x`.")
	return "- **What survives a restart**: " + strings.Join(parts, " ")
}

func coreNetworkLine(in BriefingInput, v briefingView) string {
	switch {
	case v.netMode == "host":
		return "- **Network**: host networking: `localhost` is the host's own."
	case in.Sealed:
		return "- **Network**: the runtime's own bridge, with nothing of the host's forwarded in; outbound works, for dependencies."
	}
	s := "- **Network**: `localhost` is the jail's own. Host: `host.containers.internal`."
	var fwd []string
	for _, entry := range in.ForwardHostPorts {
		lp, hp, kind := portEntry(entry)
		switch kind {
		case portInt, portPlain:
			fwd = append(fwd, lp)
		case portMapped:
			fwd = append(fwd, lp+"→"+hp)
		}
	}
	switch {
	case len(fwd) > corePortListMax:
		s += " " + strconv.Itoa(len(fwd)) + " host ports are forwarded (network topic)."
	case len(fwd) > 0:
		s += " Host ports forwarded to `localhost` here: " + strings.Join(fwd, ", ") + "."
	}
	var pub []string
	for _, entry := range in.PublishPorts {
		if hp, jp, ok := publishEntry(entry); ok {
			pub = append(pub, jp+"→"+hp)
		}
	}
	switch {
	case len(pub) > corePortListMax:
		s += " " + strconv.Itoa(len(pub)) + " jail ports are published (network topic)."
	case len(pub) > 0:
		s += " Your ports published to the host (jail→host, bind `0.0.0.0`): " + strings.Join(pub, ", ") + "."
	}
	return s
}

func coreNotInHereLine(in BriefingInput) string {
	s := "- **Not in here**: host credentials, sudo, host home."
	if len(in.ContextMounts) > 0 {
		// The variable where the context dir is not `/ctx`: on a native backend it is a long path
		// under the home, and the mounts topic spells it out.
		where := "`" + paths.ContainerContextDir + "`"
		if in.ContextDir != "" && in.ContextDir != paths.ContainerContextDir {
			where = "`$" + paths.ContextDirEnv + "`"
		}
		s += " Shared host dirs: " + where + "."
	}
	return s
}

func coreLoopholesLine(loopholes []Loophole) string {
	var active []string
	for _, lh := range loopholes {
		if lh.Standing != "" || lh.ClientBin == "" {
			continue
		}
		active = append(active, "`"+lh.Name+"` (`"+lh.ClientBin+"`)")
	}
	if len(active) == 0 {
		return ""
	}
	if len(active) > coreLoopholeListMax {
		return "- **Loopholes**: " + strconv.Itoa(len(active)) + " active; the loopholes topic lists them."
	}
	return "- **Loopholes**: " + strings.Join(active, ", ") + "."
}

// coreBlockedLine names each block's replacement and puts every guard of one kind in one clause,
// so the line grows by a name per tool, never by a message. The `rg -r` trap is said only when a
// block names `rg` (BD-D7).
func coreBlockedLine(tools []BlockedTool) string {
	if len(tools) == 0 {
		return ""
	}
	var blocks, narrowed []string
	guards := map[string][]string{}
	var guardKinds []string
	for _, t := range tools {
		if t.Guard != "" {
			if _, ok := guards[t.Guard]; !ok {
				guardKinds = append(guardKinds, t.Guard)
			}
			guards[t.Guard] = append(guards[t.Guard], "`"+t.Name+"`")
			continue
		}
		b := "`" + t.Name + "`"
		switch {
		case t.Replacement == "rg":
			b += " (use `rg`, where `-r` means replace)"
		case t.Replacement != "":
			b += " (use `" + t.Replacement + "`)"
		}
		if t.Narrowed {
			narrowed = append(narrowed, b)
			continue
		}
		blocks = append(blocks, b)
	}
	var clauses []string
	if len(blocks) > 0 {
		clauses = append(clauses, joinAnd(blocks)+verbFor(len(blocks))+" blocked")
	}
	if len(narrowed) > 0 {
		clauses = append(clauses, joinAnd(narrowed)+verbFor(len(narrowed))+" only narrowed")
	}
	for _, kind := range guardKinds {
		if kind == "workspace-state" {
			clauses = append(clauses, joinAnd(guards[kind])+" refuse to touch `.yolo`")
		} else {
			clauses = append(clauses, joinAnd(guards[kind])+" are guarded ("+kind+")")
		}
	}
	return "- **Blocked here**: " + strings.Join(clauses, "; ") + "."
}

// verbFor is the verb that agrees with n names: " is" for one, " are" for more.
func verbFor(n int) string {
	if n == 1 {
		return " is"
	}
	return " are"
}

// joinAnd renders names as a sentence list: "a", "a and b", "a, b and c".
func joinAnd(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// coreGoCacheLine keeps the always-loaded ownership rule concise; the storage topic carries
// platform defaults and the procedures.
func coreGoCacheLine(in BriefingInput) string {
	if !in.SharedGoCache {
		return ""
	}
	return "- **Go cache**: keep shared `GOCACHE` and owner overrides; no repo/worktree/agent/version caches or " +
		"routine `go env -w`/`go clean -cache` (tell workers). If unwritable, read the storage topic."
}

func corePackUpgradeLine(in BriefingInput) string {
	if !in.LivePackUpgrade || in.Sealed {
		return ""
	}
	return "- **Pack updates**: in-jail `yolo pack upgrade <pack>`; skills/extensions/config need relaunch."
}

// corePointer is the core's last line: the one place it names the skill that holds the rest
// (BD-D6). It names the destination agent's own SKILL.md when there is one, and lists the topics
// this jail has, so an agent can match a question to a file before opening anything. With the
// topics inlined it points down the file instead.
func corePointer(in BriefingInput, topics []BriefingTopic) string {
	s := "Read the **" + BuiltinSkillName(in.ShippedSkillPrefix, mechanicsSkill) + "** skill"
	if in.MechanicsSkillPath != "" && !in.InlineTopics {
		s += " (`" + in.MechanicsSkillPath + "`)"
	}
	s += " for config edits, restarts, or refusals."
	if in.InlineTopics {
		return s + " The sections below hold the rest of this jail's facts."
	}
	names := make([]string, 0, len(topics))
	for _, t := range topics {
		names = append(names, t.Name)
	}
	return s + " Its topic files: " + strings.Join(names, ", ") + "."
}
