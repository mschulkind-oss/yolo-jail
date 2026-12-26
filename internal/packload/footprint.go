package packload

// footprint.go computes a pack's FOOTPRINT — the list of concrete claims it makes
// on the environment — and detects collisions across packs. It is the "good
// citizen" mechanism (docs/reference/pack-system.md §3): the one
// place that computes the union of what packs claim and applies the one-writer
// rule (pack-system.md §4).
//
// FootprintOf reads a pack's contributes[] and maps each contribution to a kind +
// claim; Collisions unions the claims across packs and reports a cross-pack
// duplicate on any Exclusive/Scoped target, per the combine rule
// (docs/reference/pack-system.md §3), rather than silently merging it.

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/pluginpack"
)

// Claim is one concrete claim a pack makes: a kind, a target it claims, and the
// pack that made it. It is an INSTANCE of a packdecl.Footprint (which describes
// the kind in the abstract); this carries the per-instance facts the abstract
// descriptor cannot — which path, whether this particular claim is review-worthy.
type Claim struct {
	Kind packdecl.Kind
	// Target is the thing claimed, normalized for collision comparison: a bin
	// name (program/launch), a home-relative path (files/skills/briefing/state),
	// a surface identity "agent/name" (config), a surface identity plus the array's
	// RFC 6901 pointer "agent/name#/path" (config-list), a host path (reads-host), or a
	// hook name (hook).
	Target string
	// Pack is the name of the pack making the claim.
	Pack string
	// Detail is a short human note shown by `yolo pack footprint` (e.g. "machine-wide",
	// the installer URL, the merge precedence). Not used for collision.
	Detail string
	// ReviewWorthy marks a claim a human should look at before trusting the pack:
	// machine-scope state (cross-workspace leak), a host read (credential
	// boundary), or an installer URL (curl-to-shell). Per-instance, unlike the
	// kind's MayBeReviewWorthy flag.
	ReviewWorthy bool
	// RunsHostCode marks a claim whose crossing is EXECUTION ON THE USER'S MACHINE, as
	// opposed to a read of it. Strictly narrower than ReviewWorthy, which it implies.
	//
	// It exists because ReviewWorthy is ONE boolean — one severity — and it has always
	// meant "reads ~/.claude.json". A loophole's `host_daemon`/`doctor_cmd` claim is a
	// different proposition, and a reader scanning a footprint should not have to notice
	// that one of a dozen identically-flagged lines happens to say RUNS.
	//
	// HOST code, deliberately narrow. A `program` via installer is a curl-to-shell IN THE
	// JAIL, and a wrapped plugin's hook runs inside the agent's sandbox — both are
	// review-worthy and neither is the user's machine. Widening this to them would make the
	// marker mean "code runs somewhere", which is true of nearly every pack.
	RunsHostCode bool
	// BuildLine is the build line a fork's or a built tree's claim names in its Detail, verbatim,
	// as "built by `<line>`" (forkClaimDetail, patchedTreeClaimDetail, unmodifiedTreeClaimDetail);
	// "" for every other claim and for a patched tree with no build line. BuildKey is the key
	// `yolo pack status` takes for it, "<pack>/<name>" (Fork.Key). Together they let a launch name
	// the line by its digest (LaunchDisclosureSentence, OQ-RO9) while `yolo pack footprint` keeps
	// the Detail whole.
	BuildLine, BuildKey string
	// Into is the mount a conditional claim is delivered by: a mount's `into` (relative to /ctx)
	// when it is `optional` or `same_platform`, or an env's `when_mount`. "" for an unconditional
	// claim. The launch disclosure keeps a conditional claim only when that mount was delivered.
	Into string
	// Value is an env claim's value, so the launch disclosure matches the exact assignment that
	// the fold kept (ScopeCredentials' ExportsEnv). "" for every other kind.
	Value string
}

// Footprint is every claim one pack makes, in declaration order.
type Footprint struct {
	Pack   string
	Claims []Claim
	// Overlays are the leaf-keypath claims of this pack's config-overlay contributions and its
	// cross-pack posture overlays (OverlayClaim), the input Collisions compares for OQ-CO. They
	// are not Claim lines: the claim lines above still name each one by surface.
	Overlays []OverlayClaim
}

// DisclosureSentence renders one Claim the way the LAUNCH BANNER prints it: as a
// sentence naming WHAT is touched, in WHICH DIRECTION, and on WHOSE MACHINE.
//
// # Why this exists here, and why now
//
// [`pack-execution-trust.md`] §6 ruled that a claim shown to a user must be
// "understandable by a new user", and its worked example of what BAD looks like is the
// terse one-token-per-line form — `reads-host .claude/settings.json` — where the kind is
// jargon, the path is relative to a root nobody states, and nothing says whose machine it
// is on. That ruling was aimed at the fetched-pack APPROVAL PROMPT.
// [`trust-paths.md`] OQ-TP9 deleted that prompt as theatre and RETARGETED the ruling here:
// the startup banner (run.notePackHostAccess and run.notePackHostExec, both through
// run.disclosedClaims) is now the ONLY place a user sees what a pack reaches, so §6 applies
// to it and matters more than it did.
//
// [`pack-execution-trust.md`]: ../../docs/reference/pack-system.md
// [`trust-paths.md`]: ../../docs/reference/trust-paths.md
//
// # The `loophole` kind is passed through on purpose
//
// Its Detail is ALREADY a sentence of exactly this shape — "RUNS … on your machine",
// "TRUSTS the CA in … mounted from your host", "PASSES THROUGH the host device …" — written
// into loopholeClaims when that kind landed. So five kinds were below the bar and one was
// already at it; this function raises the five rather than restating the sixth.
//
// # The prose is a RENDERING, never the record
//
// §6 wrote this requirement against `packdecl.Manifest.HostAccessClaims`, the string the
// approval prompt printed and the lockfile stored. OQ-TP9 deleted that function with the
// approval, so there is no longer a second string to be the record — which does NOT retire the
// requirement, it relocates it. The Claim's own (Kind, Target, Detail) is the identity now, and
// keeping it legible is why `run.disclosedClaims` appends the kind as a trailing `[kind]` tag
// and why every branch below embeds Target verbatim, and Detail verbatim except where Detail is
// a constant of the kind (reads-host) or a fixed prefix plus the fact itself (program's
// installer URL).
//
// What that buys is INJECTIVITY: two claims that differ must never render identically, or the
// banner shows one line where two things crossed.
// TestDisclosureSentenceDistinguishesClaimsThatDiffer pins it over the claims FootprintOf
// actually produces, which is the set the guarantee is about.
//
// # No digest is shown for an installer, and that is the honest state
//
// §6 also requires that "a pinned thing shows its pin; an unpinned thing must say so in
// words". No manifest field carries an installer digest today — packdecl.Contribution has
// `url` and nothing beside it — so the honest rendering is the words NOT PINNED. Whoever adds
// a digest field must render WHAT THE DIGEST COVERS: the script, not the things the script
// itself downloads at run time (§5's shallow-pin problem, and the one surviving condition of
// retired OQ-X1). A bare "pinned: sha256 …" beside an installer URL claims a depth an
// installer pin does not have, which is worse than the unpinned line it replaced.
func (c Claim) DisclosureSentence() string {
	switch c.Kind {
	case packdecl.KindReadsHost:
		// Detail is the constant "read-only host file", folded into the prose — or, for a
		// provider's region file, the sentence saying yolo reads it and what crosses, kept
		// verbatim, since that read mounts nothing (regionFileClaimDetail).
		if c.Detail != readOnlyHostFileDetail {
			return "READS a file from YOUR HOME on this machine: " + hostHomePath(c.Target) + " — " + c.Detail
		}
		return "READS a file from YOUR HOME on this machine (read-only): " + hostHomePath(c.Target)
	case packdecl.KindMount:
		// Detail is "read-only → /ctx/<into>": it carries the destination and the mode,
		// so it is kept verbatim and the target supplies the host-home source.
		return "SHOWS a path from YOUR HOME on this machine to the jail: " +
			hostHomePath(c.Target) + " (" + c.Detail + ")"
	case packdecl.KindProgram:
		// Only the `via: installer` instance crosses anything, and it is the only one
		// FootprintOf marks review-worthy — so the others fall through to the terse form
		// they would have had anyway. INSIDE THE JAIL is stated because it is the fact a
		// reader is most likely to get backwards: curl-to-shell here is not host execution
		// (Claim.RunsHostCode is deliberately narrower), and a line that let a user believe
		// it was would train them to discount the block that means it.
		if url, ok := strings.CutPrefix(c.Detail, "installer: "); ok {
			return "RUNS an installer downloaded from the internet, INSIDE THE JAIL " +
				"(not on your machine), the first time " + c.Target + " is used: " + url +
				" — NOT PINNED: whatever that URL serves at that moment is what runs"
		}
		// A FORK's claim (forkClaimDetail): the program the jail runs is built from the pack's
		// named source, so the line says so, says where it runs, and says what it is pinned to.
		// The commit itself is not a manifest fact — the fork lock holds it — so the launch
		// names it on a line of its own (OQ-FP6); this one says which act pins it, and which moves
		// it (FP-D18).
		// A PATCHED fork's: its bytes follow the upstream rather than a pin, so the line says what
		// it follows and what moves it (docs/reference/patched-forks.md §6.1, PF-D8).
		if build, ok := strings.CutPrefix(c.Detail, patchedForkClaimDetailPrefix); ok {
			return "RUNS a program built from source, INSIDE THE JAIL (not on your machine), as " +
				c.Target + ": " + build + ". It follows the upstream's newest commit that the patches still " +
				"apply to, and yolo checks for one at every launch. The patches are applied on this " +
				"machine without running any code. The build runs in a separate jail with no credentials, " +
				"and a new build is used only after yolo accepts it. The UPSTREAM'S NEW CODE ARRIVES " +
				"UNREVIEWED, as an npm agent's release does."
		}
		if build, ok := strings.CutPrefix(c.Detail, forkClaimDetailPrefix); ok {
			return "RUNS a program built from source, INSIDE THE JAIL (not on your machine), as " +
				c.Target + ": " + build + ". It is built in a separate jail with no credentials, " +
				"at the commit its first launch pinned (`--update` or `yolo pack update` moves it), never at " +
				"whatever the ref names today"
		}
	case packdecl.KindFiles:
		// A PATCHED EXTENSION's claim (patchedTreeClaimDetail): the tree its agent loads follows
		// the upstream, so the line says what it follows, where its build runs and what moves it.
		if tree, ok := strings.CutPrefix(c.Detail, patchedTreeClaimDetailPrefix); ok {
			return "DELIVERS a tree built from source at ~/" + strings.TrimSuffix(c.Target, "/") + ": " + tree +
				". It follows the upstream's newest commit that the patches still apply to, and yolo " +
				"checks for one at every launch. The patches are applied on this machine without running " +
				"any code. The build runs in a separate jail with no credentials, and a new build is " +
				"delivered only after yolo accepts it. The UPSTREAM'S NEW CODE ARRIVES UNREVIEWED, and " +
				"the agent that loads the tree runs it."
		}
		// An UNMODIFIED EXTENSION's (unmodifiedTreeClaimDetail): the same, with nothing replayed.
		if tree, ok := strings.CutPrefix(c.Detail, unmodifiedTreeClaimDetailPrefix); ok {
			return "DELIVERS a tree built from source at ~/" + strings.TrimSuffix(c.Target, "/") + ": " + tree +
				". It follows the upstream's newest commit or version that its source names, and yolo checks " +
				"for one at every launch. The build, install scripts included, runs in a separate jail with " +
				"no credentials, and a new build is delivered only after yolo accepts it. The UPSTREAM'S " +
				"NEW CODE ARRIVES UNREVIEWED, and the agent that loads the tree runs it."
		}
	case packdecl.KindBriefing:
		// Detail is "concat after host:<host-home path>", optionally with an audience
		// suffix (audienceDetail). CutPrefix rather than a search-and-replace so the
		// coupling to FootprintOf's briefing arm further down this file is exact and
		// one-directional: if that wording changes, this falls back to the terse line
		// instead of mangling it,
		// and TestDisclosureSentenceReadsTheProducersBriefingDetail goes red.
		if src, ok := strings.CutPrefix(c.Detail, "concat after host:"); ok {
			where := ""
			if c.Target != "" {
				where = " at " + c.Target
			}
			return "READS a file from YOUR HOME on this machine into the jail's briefing" +
				where + ": " + hostHomePath(src)
		}
	case packdecl.KindEnv:
		// Detail is "=<value>". env reads nothing on the user's machine and is disclosed
		// anyway (it changes what the agent sees), so the sentence says which side it lands
		// on rather than leaving a reader to assume the worst.
		return "SETS an environment variable inside the jail: " + c.Target + c.Detail
	case packdecl.KindLoophole:
		// Target first, because a loophole's Detail names the crossing but not which
		// loophole made it — and two loopholes can intercept one hostname or trust one CA
		// path. Dropping it would be the injectivity failure this doc comment forbids.
		return c.Target + ": " + c.Detail
	}
	return c.terseLine()
}

// terseLine is the rendering every claim had before DisclosureSentence, kept as the
// fallback for a kind with no sentence of its own.
//
// A FALLBACK RATHER THAN A REFUSAL, deliberately: an unclassified kind still crosses the
// spawn boundary as EXEC (run.disclosureClassOf fails closed that way), so it must still
// print something. Printing the terse form is strictly better than printing nothing, and it
// is what the reader of a NEW kind's line would otherwise get: no line at all.
func (c Claim) terseLine() string {
	detail := c.Target
	if c.Detail != "" {
		detail += " " + c.Detail
	}
	return string(c.Kind) + " " + detail
}

// readOnlyHostFileDetail is the Detail of every reads-host claim that mounts the file into the
// jail read-only: a `reads-host` contribution, a config surface's host layer.
const readOnlyHostFileDetail = "read-only host file"

// regionFileClaimDetail is a provider's region-file claim's Detail: which key yolo reads there,
// when, what relocates the file, and that only the value crosses.
func regionFileClaimDetail(c packdecl.Contribution) string {
	f := c.RegionFile
	d := "yolo reads the " + strconv.Quote(f.Key) + " of one profile's section when an agent on platform " +
		strconv.Quote(c.Platform) + " has no region"
	if f.PathEnvName != "" {
		d += " (or the file " + f.PathEnvName + " names where yolo is launched)"
	}
	return d + "; only that value reaches the agent"
}

// hostHomePath renders a HOST-HOME-RELATIVE manifest path with the root it is relative to.
//
// §6 names the unstated root as one of the three things wrong with the terse form, and the
// root is knowable rather than assumed: packdecl.appendPathProblems refuses an absolute path
// and any ".." on the `host` of a reads-host and a mount, so those are always relative to the
// user's home and "~/" is a fact. A `briefing after host:` path lands in
// packdecl.Mount.HostOverlay, whose own doc calls it "a host-home path" — the same root.
func hostHomePath(p string) string {
	if p == "" {
		return "~/"
	}
	return "~/" + p
}

// SupersedesClaimKind is the Claim.Kind a `supersedes` entry is reported under.
//
// A DISPLAY LABEL, deliberately NOT a packdecl.Kind in the closed registry, and the
// absence is doing three jobs rather than saving a line:
//
//   - `kind: "supersedes"` inside `contributes[]` stays an UNKNOWN KIND, refused by
//     ValidateKind with the real list. Supersession is a top-level manifest key
//     (packdecl/supersedes.go says why), so an author who writes it as a contribution
//     hears about it.
//   - packload.Collisions looks the kind up in the registry and SKIPS what it does not
//     find, so two packs superseding one capability is not reported as a conflict —
//     which is the design's rule (§5: any supersession wins, deliberately no `needs`),
//     achieved by the shape rather than by a special case in the collision pass.
//   - the per-kind exhaustiveness tests (the disclosure classifier, the host-render
//     target census, the kind-docs test) enumerate packdecl.KnownKinds(), so a
//     non-kind needs no entry in four places that describe contributions.
//
// It still renders: printClaimLines formats string(c.Kind) generically, so
// `yolo pack footprint` and `yolo pack lint` print it beside every other claim with no
// change to either command.
const SupersedesClaimKind = packdecl.Kind("supersedes")

// ExecutablesClaimKind is the Claim.Kind the executables a pack SHIPS are reported under.
//
// A DISPLAY LABEL, not a packdecl.Kind in the closed registry — the same shape and for the
// same three reasons as SupersedesClaimKind above: `kind: "executables"` stays an unknown
// kind in a manifest (this is a fact about the TREE, nothing an author declares), Collisions
// skips it because two packs shipping scripts is not a conflict, and the per-kind
// exhaustiveness tests that walk packdecl.KnownKinds() need no entry for a non-kind.
//
// # Why the claim exists at all
//
// It is what remains of `allow_exec`. That key made shipping an executable a CONSUMER
// decision enforced by refusing the file; the refusal was the wrong instrument (packstage's
// package doc has the argument) and is gone, but the fact it surfaced was real and is not
// otherwise visible anywhere: a mode bit is a property of the tree, so unlike an installer
// URL or a loophole's argv there is no manifest line a reader could have found it on.
//
// NOT ReviewWorthy, deliberately. Review-worthy claims are the ones that reach the LAUNCH
// disclosure ("This launch runs pack code on your machine"), which is about crossings, and
// a pack shipping a script is not one — `bash file.sh` never needed the bit, and the
// PATH-destination refusal in packdecl is what actually keeps a shipped script from being
// invoked by name. Flagging it would put an unchanging line in front of the user on every
// launch, which is how a disclosure surface becomes wallpaper. It belongs where someone is
// deliberately inspecting a pack: `yolo pack footprint` and `yolo pack lint`.
const ExecutablesClaimKind = packdecl.Kind("executables")

// ProgramNeedClaimKind is the Claim.Kind a NEED — a `program` with no recipe
// (docs/reference/provisioner-sets.md OQ-PS11) — is reported under.
//
// A DISPLAY LABEL, not a packdecl.Kind in the closed registry — the same shape and for the
// same three reasons as SupersedesClaimKind above: a manifest spells it `kind: "program"`, so
// `kind: "needs-program"` stays an unknown kind; Collisions' generic loop skips the label,
// because many packs needing one binary — and one pack needing what another provides — is the
// normal case rather than a collision; and the per-kind exhaustiveness tests that walk
// packdecl.KnownKinds() need no entry for it.
const ProgramNeedClaimKind = packdecl.Kind("needs-program")

// AgentNameClaimKind is the Claim.Kind an AGENT-NAME collision is reported under.
//
// A DISPLAY LABEL, not a packdecl.Kind in the closed registry — the same shape and for the
// same three reasons as SupersedesClaimKind above. It is emphatically not a contribution
// kind: an agent name is claimed THROUGH three existing kinds (`program` by `bin`,
// `briefing`/`skills` by `agent`), so `kind: "agent"` in a manifest stays an unknown kind,
// Collisions' generic loop skips the label, and the per-kind exhaustiveness tests that walk
// packdecl.KnownKinds() need no entry for it.
const AgentNameClaimKind = packdecl.Kind("agent")

// OverriddenByClaimKind is the Claim.Kind an env contribution's `overridden_by` declaration
// is reported under (packdecl.EnvOverride).
//
// A DISPLAY LABEL, not a packdecl.Kind in the closed registry — the same shape and for the
// same three reasons as SupersedesClaimKind above: `kind: "overridden-by"` stays an unknown
// kind in a manifest (it is a key ON an env contribution), Collisions skips the label
// because two packs refusing over one variable is not a conflict, and the per-kind
// exhaustiveness tests that walk packdecl.KnownKinds() need no entry for a non-kind.
//
// NOT ReviewWorthy: it widens nothing. It is a refusal (or, for an entry declared
// `certain: false`, a warning) the pack asks for, so it belongs where someone is
// deliberately inspecting a pack, never on the launch banner.
const OverriddenByClaimKind = packdecl.Kind("overridden-by")

// overrideClaimDetail is one `overridden_by` entry as a footprint line's detail: what the
// launch is refused (or, for an uncertain entry, warned) beside, and the gate under which
// the contribution is delivered at all.
func overrideClaimDetail(d packdecl.EnvOverrideDecl, o packdecl.EnvOverride) string {
	verb := "a launch stops if "
	if !o.IsCertain() {
		verb = "a launch warns if "
	}
	var detail string
	switch {
	case len(o.Vars) > 0:
		detail = verb + strings.Join(o.Vars, " and ") + " is also set"
		if len(o.Vars) > 1 {
			detail = verb + strings.Join(o.Vars, " and ") + " are also set"
		}
		if !o.IsCertain() {
			detail += ", because it may win"
			if len(o.Vars) > 1 {
				detail = strings.TrimSuffix(detail, "it may win") + "they may win"
			}
		}
		if len(o.Unless) > 0 {
			detail += ", unless " + strings.Join(o.Unless, " or ") + " is set too"
		}
	default:
		detail = verb + "your config also passes ~/" + o.HostFile + " into the jail"
		if !o.IsCertain() {
			detail += ", because it may win"
		}
	}
	if d.Profile != "" || d.Platform != "" {
		detail += " (" + envGateClause(d.Profile, d.Platform) + ")"
	}
	return detail
}

// mountClaimDetail is a `mount` claim's Detail: the destination and mode, then every modifier the
// declaration carries, so the static footprint says what may not cross. The claim is still made
// (a footprint lists every declaration); the annotation says the mount crosses only on a launch
// that meets its condition, and the launch banner (notePackHostAccess) reports what did cross.
func mountClaimDetail(c packdecl.Contribution) string {
	d := "read-only → /ctx/" + c.Into
	if c.Optional {
		d += ", optional (skipped silently when the host path is absent)"
	}
	if c.SamePlatform {
		d += ", same_platform (only where the jail runs the host's OS and architecture)"
	}
	return d
}

// whenMountClause is the annotation an env claim carries for `when_mount`: the variable is set
// only when the named mount was delivered to this launch. "" when the declaration names none.
func whenMountClause(whenMount string) string {
	if whenMount == "" {
		return ""
	}
	return " (only when the mount into " + strconv.Quote(whenMount) + " is delivered)"
}

// envGateClause says when a gated env contribution is delivered, for a footprint line: `when
// profile "bedrock" is active` for a name gate, and for a platform gate (OQ-BR8) `when the
// selected provider's platform is "aws-bedrock"`.
func envGateClause(profile, platform string) string {
	if platform != "" {
		return "when the selected provider's platform is " + strconv.Quote(platform)
	}
	return "when profile " + strconv.Quote(profile) + " is active"
}

// execClaimListCap bounds how many paths the executables claim names before it summarizes.
// A pack of scripts should not push its other claims off the reader's screen.
const execClaimListCap = 5

// ExecClaimGuarantee closes the executables claim's Detail: the delivery guarantee those
// files get, so `yolo pack lint` and `yolo pack footprint` name what the author can rely on
// rather than leaving the reader to wonder whether a jail or `yolo host apply` keeps the bit
// (docs/reference/pack-system.md, "The exec bit").
const ExecClaimGuarantee = "each keeps its exec bit wherever it is delivered"

// audienceTarget is the TARGET column for a `briefing`/`skills` claim: the destination it
// names, or — for an ADDRESSED contribution, which names an audience and deliberately no path
// (docs/reference/agent-briefings.md#ba-p4) — the audience itself.
//
// Without this, an addressed contribution's footprint line had a BLANK target: `into` is the
// target for these kinds and an addressed contribution has none, so `yolo pack lint` and
// `yolo pack footprint` printed the kind, a blank, and the detail. That is the reporting gap
// the audience selector's build step 7 named, and it is the worst place for it — the single-pack views are exactly where
// an author checks what their manifest does before configuring it.
//
// Display only, safe by construction FOR THESE TWO KINDS: `briefing` is CombineConcat and
// `skills` is CombineMerge, so Collisions' generic exclusive loop skips both and never compares
// these strings. `files` is CombineExclusive and therefore may NOT share this helper — its
// addressed target has to carry the contributing pack, or two packs addressing one slot group onto
// one string and collide over a path neither of them writes (filesTarget).
func audienceTarget(c packdecl.Contribution) string {
	if c.Into != "" {
		return c.Into
	}
	if len(c.To) > 0 {
		return "→ " + strings.Join(c.To, ", ")
	}
	if len(c.Agents) > 0 {
		return "→ " + strings.Join(c.Agents, ", ")
	}
	// Neither: a declared BROADCAST (docs/reference/pack-system.md#briefing-p2) — valid in a manifest now, and
	// it reaches every destination of its kind the selected set declares. A blank here read as
	// "goes nowhere", the opposite of what it does. `pack lint` takes no config, so it cannot
	// list the agents; the resolved list is the apply's and the launch banner's to print (pack-system.md#briefing-lint-listing).
	return "→ every agent"
}

// filesTarget is the TARGET column for a `files` claim, and the one that could not simply reuse
// audienceTarget.
//
// Three shapes, and each of the three is a different claim:
//
//   - A PLAIN tree (`from` + `into`): the path, which is the sole-ownership claim Collisions
//     compares.
//   - A DESTINATION (`agent` + `into`, no `from`): the slot root, which the owner claims and
//     nothing lands ON — every contributor's tree, the owner's own included, goes UNDER it
//     (pi-pack-extensions.md OQ-6).
//   - An ADDRESSED tree (`agents` + `from`): the address, PLUS the subdirectory the content lands
//     in. Both halves are load-bearing. Without the address the line printed a BLANK target, which
//     is the reporting gap audienceTarget closed for the other two kinds — and without the pack,
//     two packs addressing one slot grouped onto one target and `files` being CombineExclusive
//     turned them into a collision: rc=1 from `pack lint`/`footprint` and fatal at `yolo check`,
//     for the one arrangement SlotLanding exists to make legal (§8 invariant 2, "collisions are
//     impossible"). Same trick `profile` uses for the same reason — the pack in the target is what
//     keeps the generic exclusive loop inert.
//
// The slot ROOT is deliberately not what an addressed claim targets even post-resolution: after
// ResolveDestinations the synthesized contribution carries `<slot>/<pack>` as an ordinary `into`,
// so it takes the first shape and reports the real path.
func filesTarget(c packdecl.Contribution, pack string) string {
	if c.Into != "" {
		return c.Into
	}
	if len(c.To) > 0 {
		return "→ " + strings.Join(c.To, ", ") + " (as " + pack + "/)"
	}
	if len(c.Agents) > 0 {
		return "→ " + strings.Join(c.Agents, ", ") + " (as " + pack + "/)"
	}
	return ""
}

// audienceDetail appends this contribution's TARGETING to the kind's own detail — the audience
// it addresses, or the identity it declares for the destination it owns.
//
// Both halves are reported because both are invisible otherwise and both change delivery. An
// author reading `briefing  .claude/CLAUDE.md  concat` cannot tell whether that destination is
// addressable at all, which is R4's whole complaint: a third-party agent pack that declares no
// identity is silently unaddressable, and its users cannot tell why a scoped pack skipped it.
func audienceDetail(c packdecl.Contribution, base string) string {
	switch {
	case len(c.To) > 0:
		return base + " for " + strings.Join(c.To, ", ") +
			" (it lands where the pack for that agent puts it)"
	case len(c.Agents) > 0:
		return base + " for " + strings.Join(c.Agents, ", ") +
			" (it lands where the pack for that name puts it)"
	case c.Agent != "":
		return base + ". This is " + c.Agent + "'s file, so `agents = [\"" + c.Agent +
			"\"]` reaches it."
	case c.Into != "":
		return base + ". It declares no `agent`, so no `agents` list can name it."
	default:
		return base
	}
}

// FootprintOf reads a pack's typed contributions (via packdecl.Contributions())
// and returns its claims, dispatching on each contribution's kind.
//
// The config claim needs a surface IDENTITY (agent/name), which only the decoded
// surface carries — so config claims come from p.Surfaces(), while every other
// kind maps straight off its contribution. A reads-host claim is counted only
// when the origin permits it (matching what actually mounts).
func FootprintOf(p *Pack) Footprint {
	fp := Footprint{Pack: p.Name}
	add := func(k packdecl.Kind, target, detail string, review bool) {
		fp.Claims = append(fp.Claims, Claim{Kind: k, Target: target, Pack: p.Name, Detail: detail, ReviewWorthy: review})
	}
	// withBuildLine marks the claim just added as naming line, a build line its Detail quotes whole,
	// under key. A blank line names none ("no build line"), so it marks nothing.
	withBuildLine := func(key, line string) {
		if strings.TrimSpace(line) == "" {
			return
		}
		last := &fp.Claims[len(fp.Claims)-1]
		last.BuildLine, last.BuildKey = line, key
	}

	for _, s := range p.Decl.Exposes {
		eff := s.EffectiveAccepts()
		addr := s.Name
		if p.Decl.Agent != "" {
			addr = p.Decl.Agent + "/" + s.Name
		}
		switch eff {
		case packdecl.AcceptsBriefing:
			detail := "concat"
			review := strings.HasPrefix(s.After, "host:")
			if review {
				detail = "concat after " + s.After
			}
			add(packdecl.KindBriefing, s.Into,
				fmt.Sprintf("%s — exposes slot %s (accepts %s)", detail, addr, eff), review)
		case packdecl.AcceptsSkills:
			add(packdecl.KindSkills, s.Into,
				fmt.Sprintf("merged (workspace < built-in < packs < your local pack) — exposes slot %s (accepts %s)", addr, eff), false)
		case packdecl.AcceptsTree:
			detail := fmt.Sprintf("read-only tree — exposes slot %s (accepts %s)", addr, eff)
			if s.Register != nil {
				detail += ". yolo lists each tree placed here under " + s.Register.Path + " in " + s.Register.Surface
			}
			add(packdecl.KindFiles, s.Into, detail, false)
		}
	}

	for _, c := range p.Decl.Contributions() {
		switch c.Kind {
		case packdecl.KindProgram:
			// A NEED (a program with no recipe, OQ-PS11) is a claim but never a collision: many
			// packs may need one binary, and a need owns no path — so it is reported under the
			// ProgramNeedClaimKind label, which the exclusive loop skips, rather than under
			// `program`, where it would collide with the very pack that provides it. Not
			// review-worthy either: asserting a tool must exist widens no trust surface.
			if c.IsNeed() {
				detail := "needed on PATH: from another selected pack's program, or already " +
					"installed (this pack installs nothing for it)"
				if len(c.InstallHints) > 0 {
					detail += "; hints: " + strings.Join(sortedMapKeys(c.InstallHints), "/")
				}
				add(ProgramNeedClaimKind, c.Bin, detail, false)
				continue
			}
			// A FORK claims no name (FP-D5): its target is the bin qualified by the base it
			// forks, so the exclusive `program` loop keys it apart from the base's own claim
			// on the bin, and review-worthy, because what the jail runs is built from code the
			// pack names rather than a registry's or a vendor's release (OQ-FP6).
			if c.IsFork() {
				add(packdecl.KindProgram, ForkClaimTarget(c.Bin, c.ForkOf), forkClaimDetail(p.Root, c), true)
				withBuildLine(p.Name+"/"+c.Bin, c.Build)
				continue
			}
			detail := c.Via
			review := false
			switch c.Via {
			case "installer":
				detail, review = "installer: "+c.URL, true
			case "npm":
				detail = "npm: " + c.Package
			case packdecl.ViaSource:
				// The BASE's program after the fork rewrite: the name stays this pack's, and
				// the review-worthy claim is the fork pack's own, above.
				detail = "source: built by fork pack " + c.ForkedBy
			case packdecl.ViaPack:
				// A PACK-TREE program owns its name. Review-worthy when its bytes are made or fetched
				// rather than shipped as they are: a build line runs code the pack names, as a fork's
				// does (OQ-FP6), and a prebuilt artifact is a downloaded binary.
				// RSM-D4: a repo-relative program names the repository path it is built from.
				if packdecl.IsRepoRelativeFrom(c.From) {
					detail = "repo tree: " + c.From
				} else {
					detail = "pack tree: " + c.From
				}
				if strings.TrimSpace(c.Build) != "" {
					detail += ", " + BuildLineQuote(c.Build)
					review = true
				}
				if len(c.Prebuilt) > 0 {
					detail += ", or a prebuilt download"
					review = true
				}
			case packdecl.ViaBrew:
				// A HOMEBREW TAP program (PT-D8): runs the user's `brew` on the host to fetch
				// from the named tap, so it is a review-worthy host-execution crossing.
				tap := packdecl.BrewFormulaTap(c.Formula)
				if tap != "" {
					detail = fmt.Sprintf("brew (host execution): %s (tap %s)", c.Formula, tap)
				} else {
					detail = "brew (host execution): " + c.Formula
				}
				review = true
			}
			add(packdecl.KindProgram, c.Bin, detail, review)
			if c.Via == packdecl.ViaBrew && len(fp.Claims) > 0 {
				fp.Claims[len(fp.Claims)-1].RunsHostCode = true
			}
			if c.Via == packdecl.ViaPack {
				withBuildLine(p.Name+"/"+c.Bin, c.Build)
			}
		case packdecl.KindIntercept:
			// Exclusive by the intercepted NAME, so two packs routing one command collide in
			// the generic loop. Not review-worthy: the shim lives in the jail; what the
			// forwarder reaches is reviewed where it is declared. The Detail carries the argv
			// so a reader sees what `<bin>` will run without opening the manifest.
			add(packdecl.KindIntercept, c.Bin, "forwards to "+strings.Join(c.Forward, " "), false)
		case packdecl.KindSkills:
			if c.IsSourcedSkill() {
				add(packdecl.KindSkills, "registration:"+c.SkillBaseName(), audienceDetail(c, "declares Git registration from "+c.Source+"; whole repository supporting data, not upstream activation"), false)
				continue
			}
			// Name the SOURCE, not just the merge rule. `from` was accepted and ignored on
			// this kind, and a footprint that said only "merged" was one of the reports that
			// let it stay hidden — an author who moved their skills to `my-skills/` saw a
			// claim identical to the one a working pack makes. Resolved through the same
			// helper delivery uses, so the line cannot claim a source delivery would not read.
			skillsDetail := audienceDetail(c, "from "+c.SkillsSource()+"/ — merged (workspace < built-in < packs < your local pack)")
			if c.Into != "" && c.Agent == "" {
				// Declared: this contribution named its destination, so its skills reach that one
				// destination and no other (ResolveDestinations, both notches). An agent slot
				// (`agent` set) declares a destination and delivers nothing itself, so it is
				// not labelled.
				skillsDetail += " — declared: delivered only to this destination"
			}
			add(packdecl.KindSkills, audienceTarget(c), skillsDetail, false)
		case packdecl.KindBriefing:
			detail := "concat"
			review := strings.HasPrefix(c.After, "host:")
			if review {
				detail = "concat after " + c.After
			}
			if c.IsBriefingProducer() {
				// A computed producer: said before launch, with its declared reads. Not review-worthy
				// and no crossing of its own: the facts are core's, already granted (OQ-CB1).
				detail = "computed by derive:" + c.Derive
				if len(c.Reads.Access) > 0 {
					detail += " (reads access: " + BriefingReadsSummary(c) + ")"
				}
			}
			add(packdecl.KindBriefing, audienceTarget(c), audienceDetail(c, detail), review)
		case packdecl.KindFiles:
			// A PATCHED EXTENSION is review-worthy (PPX-D15): its tree is an upstream's code with a
			// series replayed and built, which the agent that loads it runs, so its claim names the
			// source, the ref, the follow rule, the series, the build and the landing.
			if c.IsPatchedExtension() {
				add(packdecl.KindFiles, c.Into, patchedTreeClaimDetail(p.Root, c), true)
				withBuildLine(p.Name+"/"+c.ExtensionName(), c.TreeBuild())
				continue
			}
			// An UNMODIFIED EXTENSION is review-worthy for the same reason: an upstream's code, built
			// from source, that the agent loading the tree runs (pi-extension-store-builds.md §4.1).
			if c.IsUnmodifiedExtension() {
				add(packdecl.KindFiles, c.Into, unmodifiedTreeClaimDetail(c), true)
				withBuildLine(p.Name+"/"+c.ExtensionName(), c.TreeBuild())
				continue
			}
			// audienceDetail's THIRD case ("declares no `agent`, so no `agents` selector can
			// name it") is right for briefing/skills, where `into` with no identity is an
			// unaddressable DESTINATION (R4), and wrong here: `files` with `into` AND `from` is
			// the pack's own tree, which was never a destination and is not missing anything.
			detail := "read-only tree"
			// RSM-D4: a repo-relative tree names the repository path it reads (the pack-relative
			// spelling keeps its plain detail).
			if packdecl.IsRepoRelativeFrom(c.From) {
				detail = "read-only tree from " + c.From
			}
			if len(c.To) > 0 || len(c.Agents) > 0 || c.Agent != "" {
				detail = audienceDetail(c, detail)
			}
			// A REGISTERING slot changes a settings file for every tree that lands in it, so its
			// claim says which list (registration.go).
			if c.Register != nil {
				detail += ". yolo lists each tree placed here under " + c.Register.Path + " in " +
					c.Register.Surface
			}
			add(packdecl.KindFiles, filesTarget(c, p.Name), detail, false)
		case packdecl.KindState:
			if c.Scope == "machine" {
				add(packdecl.KindState, c.At, "machine-wide (leaks across workspaces)", true)
			} else {
				add(packdecl.KindState, c.At, "per-workspace", false)
			}
		// UNGATED SINCE OQ-TP9. These two were the only claims FootprintOf withheld — a
		// fetched pack's were dropped, because the launch would refuse them anyway and a
		// footprint promising a read that will not happen is worse than silence. With the
		// origin gate deleted every declared read happens, so every one is reported, and
		// the footprint no longer needs to know who shipped the pack.
		case packdecl.KindReadsHost:
			add(packdecl.KindReadsHost, c.Host, readOnlyHostFileDetail, true)
		case packdecl.KindMount:
			add(packdecl.KindMount, c.Host, mountClaimDetail(c), true)
			if c.Optional || c.SamePlatform {
				fp.Claims[len(fp.Claims)-1].Into = c.Into
			}
		case packdecl.KindEnv:
			// UNGATED ONLY. A `profile`-gated contribution is claimed by its own loop below,
			// with the gate in the Detail; claiming it here as well printed every gated
			// variable twice in `pack footprint`, and the launch banner (which reads these
			// claims) showed the copy with NO gate — a variable announced as set on a launch
			// whose profile does not set it.
			if c.Profile != "" || c.Platform != "" {
				continue
			}
			for _, k := range sortedMapKeys(c.Vars) {
				add(packdecl.KindEnv, k, "="+c.Vars[k]+whenMountClause(c.WhenMount), false)
				fp.Claims[len(fp.Claims)-1].Into = c.WhenMount
				fp.Claims[len(fp.Claims)-1].Value = c.Vars[k]
			}
		case packdecl.KindHook:
			add(packdecl.KindHook, c.Hook, "", false)
		case packdecl.KindMCP:
			// The target IS the server name, as provider's is, so the generic exclusive loop in
			// Collisions groups two packs shipping one server. Not review-worthy: an entry in the
			// agent's config file; the Detail is the command the agent's MCP client starts.
			add(packdecl.KindMCP, c.Name, mcpClaimDetail(c), false)
		case packdecl.KindMCPAuth:
			declaration := c.MCPAuthDeclaration()
			add(packdecl.KindMCPAuth, p.Name,
				"keeps MCP sign-ins for every agent at "+declaration.Store+" (format "+declaration.Format+")", false)
		case packdecl.KindDirectory:
			if c.At != "" {
				detail := fmt.Sprintf("%d entries", len(c.DirectoryEntries))
				if c.DirectoryClass != "" {
					detail = c.DirectoryClass
					if c.DirectoryCredential {
						detail += " [credential]"
					}
				}
				if c.MeasuredAgainst != "" {
					detail += " (measured against " + c.MeasuredAgainst + ")"
				}
				add(packdecl.KindDirectory, c.At, detail, false)
			} else if c.AddsTo != "" {
				detail := fmt.Sprintf("adds %d entries to %s", len(c.DirectoryEntries), c.AddsTo)
				add(packdecl.KindDirectory, c.AddsTo+" ("+p.Name+")", detail, false)
			}
		case packdecl.KindAutonomy:
			// The posture PAIR, then the flags each posture injects. Naming the flags is not
			// decoration: a permission-bypass flag declared here used to be declared as a
			// plain `launch` contribution, whose claim renders its flags verbatim — so moving
			// copilot's `--yolo` under this kind (the §4.2 fix that put it inside the notch
			// policy) took it OUT of every footprint, turning `launch copilot  --yolo` into a
			// bare `launch copilot` beside a claim that named no flag at all. claude, codex
			// and agy had never had theirs named. The pair alone is also not an IDENTITY: two
			// postures injecting different flags rendered the same sentence, which is the
			// injectivity DisclosureSentence's doc comment forbids.
			detail := "sets how far the agent may act alone, in two modes"
			switch {
			case c.Autonomous == nil:
				detail = "sets how far the agent may act alone, in guarded mode only"
			case c.Guarded == nil:
				detail = "sets how far the agent may act alone, in autonomous mode only"
			}
			//
			// A posture's LISTS are named here too, and here rather than as config-list
			// claims (docs/reference/pack-system.md NS-D2): the claim leads with the kind
			// the author WROTE, which is `autonomy`, and the posture is the gate a reader
			// needs beside the entries — the `profile` modifier's precedent, where the gate
			// is spelled in the detail of an unconditional claim. Unconditional here as well:
			// the footprint reports what a pack wants, and which posture renders is a notch
			// fact this report does not have.
			//
			// And a posture's config patches on ANOTHER pack's surface (posture overlays,
			// NS-D23), for the same reason: they contribute keys to someone else's config file,
			// the config-overlay claim's statement, so they carry that claim's precedence clause.
			for _, half := range []struct {
				name    packdecl.Posture
				posture *packdecl.AutonomyPosture
			}{{packdecl.PostureAutonomous, c.Autonomous}, {packdecl.PostureGuarded, c.Guarded}} {
				if inj := postureInjects(half.posture); inj != "" {
					detail += ". " + postureModeName(half.name) + " adds " + inj
				}
				if lists := postureAppends(half.posture); lists != "" {
					detail += ". " + postureModeName(half.name) + " adds " + lists
				}
				if half.posture != nil {
					if keys := postureContributesKeys(p, half.name); keys != "" {
						detail += ". " + postureModeName(half.name) + " adds keys to " + keys +
							" (the defining pack's values win a conflict)"
					}
				}
			}
			add(packdecl.KindAutonomy, p.Name, detail, false)
		case packdecl.KindProfile:
			// ONE claim per variant, and the target carries BOTH the pack and the name: the
			// name is the selector the user types, but it is owned only WITHIN the pack, so
			// `claude` and `pi` both answering to "bedrock" must not read as two claimants on
			// one target (§3.4 rules them unrelated). The pack prefix is what makes the
			// generic exclusive loop below inert for this kind — the same trick autonomy's
			// pack-name target uses, with the name readable beside it.
			//
			// Not review-worthy: a variant selects a provider this pack ships, and selects
			// nothing else — the body the kind used to carry (surfaces, launch flags, env)
			// moved to `profile:`-modified contributions of the kinds that own them, and
			// THOSE show up as their own claims here. Whether the PROVIDER is hydrated is a
			// launch pre-flight, not an approval question.
			add(packdecl.KindProfile, p.Name+"/"+c.Name,
				"selects provider "+c.Provider, false)
		case packdecl.KindProvider:
			// The target IS the provider name, with no discriminator: the kind is
			// sole-owned per name, so the generic exclusive loop in Collisions is the
			// whole cross-pack check and two packs shipping one provider group right onto
			// it. Not review-worthy — service facts widen nothing; the credential is a
			// variable NAME the user hydrates, and the Detail says so where a reader can
			// see it without opening the manifest.
			add(packdecl.KindProvider, c.Name,
				providerClaimDetail(c.Endpoints, c.Models, c.APIKeyEnvName), false)
			// A REGION FILE is a host read on the pack's word (regionfill.go,
			// docs/reference/providers.md BR-DIR1): yolo reads it on this machine, outside
			// any sandbox, and hands an agent one value from it. So it is claimed and disclosed
			// as every other host read is, review-worthy, with a Detail saying that it is read
			// rather than mounted and what crosses (regionFileClaimDetail).
			if c.RegionFile != nil {
				add(packdecl.KindReadsHost, c.RegionFile.Path, regionFileClaimDetail(c), true)
			}
		case packdecl.KindModels:
			// The target is the provider whose list this shapes. CombineOverlay, so no
			// collision is possible — several packs shaping one list is the feature — and it
			// is never review-worthy: model ids are facts about a service.
			add(packdecl.KindModels, c.Provider, modelsClaimDetail(c), false)
		case packdecl.KindAdapter:
			// The target IS the PAIR, with no discriminator, so the generic exclusive loop in
			// Collisions is the whole cross-pack check: two packs declaring one conversion
			// group right onto it, while one pack declaring two pairs is ordinary. Not
			// review-worthy — the claim is an ADDRESS, the same class of fact a provider
			// endpoint is; whatever SERVES it declares itself as a service or a loophole and
			// is reviewed there. The Detail carries the address, because "which conversion"
			// without "to where" is half the declaration.
			if c.Adapts != nil {
				add(packdecl.KindAdapter, c.Adapts.From+" → "+c.Adapts.To,
					"served at "+c.Address, false)
			}
		case packdecl.KindService:
			// The target IS the service name, with no discriminator — the same
			// name-keyed exclusivity `provider` has (kinds.go), because the supervisor's
			// per-daemon log and the /run/yolo-services/<name>.endpoint file are both
			// name-keyed. Never review-worthy, and that is the ANTI-LOOPHOLE pinned in
			// data rather than prose (wire-bridge.md §2.1): a service holds no grant and
			// crosses no boundary, so unlike a loophole's claims there is nothing here to
			// review — what the daemon runs is IN THE JAIL, and the Detail shows the argv
			// so a reader sees exactly that without opening the manifest.
			add(packdecl.KindService, c.Name, serviceClaimDetail(c), false)
		}
		// KindConfig / KindConfigOverlay claims come from the decoded surfaces
		// below, where the surface identity (agent/name) is available. KindLoophole
		// likewise: its claims come from the MODULE MANIFEST, a file outside pack.json,
		// so the contribution carries only a pointer at it.
	}

	// loophole → SEVERAL claims per contribution, one for every declaration that crosses
	// the host boundary (docs/reference/loophole-system.md#the-crossing-enumeration). The
	// enumeration is TOTAL by rule: a
	// claim-free crossing must be unrepresentable, because since OQ-TP9 this report is the
	// ONLY place a user learns of it. See moduleClaims for the table and the reasons.
	//
	// EVERY one is ReviewWorthy, which no other kind can say of all its instances. That is
	// not severity inflation: the enumeration only emits a claim for something that
	// crosses, so an unreviewable loophole claim would be a contradiction. Host EXECUTION
	// is distinguished from a host read inside the Detail — "RUNS … on your machine",
	// following pluginClaimDetail's "RUNS CODE" — because ReviewWorthy is one boolean and
	// this kind needed two severities' worth of meaning out of it.
	//
	for _, lc := range p.loopholeClaims() {
		fp.Claims = append(fp.Claims, Claim{
			Kind: packdecl.KindLoophole, Target: lc.target, Pack: p.Name,
			Detail: lc.detail, ReviewWorthy: true, RunsHostCode: lc.runsHostCode,
		})
	}

	// executables → ONE claim per pack, not one per file: the reader's question is "does
	// this pack ship tools", and a pack of scripts answering it thirty times would push its
	// other claims off the screen. See ExecutablesClaimKind for why this is reported rather
	// than gated.
	if execs := packExecutables(p.Root); len(execs) > 0 {
		// The COUNT is the Target and the PATHS are the Detail, so the two columns do
		// different work. Putting the pack name in Target (as the autonomy claim does)
		// would repeat the heading `yolo pack footprint` already prints above every
		// pack's block.
		target := fmt.Sprintf("%d files", len(execs))
		if len(execs) == 1 {
			target = "1 file"
		}
		shown, detail := execs, ""
		if len(shown) > execClaimListCap {
			shown = shown[:execClaimListCap]
			detail = fmt.Sprintf("%s, and %d more",
				strings.Join(shown, ", "), len(execs)-execClaimListCap)
		} else {
			detail = strings.Join(shown, ", ")
		}
		detail += " — " + ExecClaimGuarantee
		fp.Claims = append(fp.Claims, Claim{
			Kind: ExecutablesClaimKind, Target: target, Pack: p.Name, Detail: detail,
		})
	}

	// supersedes → one claim per entry, keyed by the CAPABILITY. It is a claim about the
	// ENVIRONMENT — "this job will not be done here" — which is exactly what a footprint
	// enumerates, and it is the only way a reader learns before selecting a pack that it
	// will retire a loophole they rely on. The `because` is the Detail, so the
	// justification travels with the consequence on this surface too.
	//
	// NOT ReviewWorthy and NOT RunsHostCode. Both flags mark a claim that WIDENS what the
	// pack may do to your machine; this narrows it — see supersede.go for the full argument.
	// The line prints unconditionally regardless, because every claim does.
	for _, s := range p.Supersessions() {
		fp.Claims = append(fp.Claims, Claim{
			Kind: SupersedesClaimKind, Target: s.Capability, Pack: p.Name,
			Detail: "retires the loophole serving it — " + s.Because,
		})
	}

	// A WRAPPED PLUGIN is a claim in its own right, and one the contributions cannot
	// express: what it carries lives in ITS manifest and at the default locations its tool
	// loads without one (hooks/hooks.json, .mcp.json, bin/, …), not in pack.json. So a
	// plugin's components are invisible to the loop above — which for hooks or MCP servers
	// would mean a pack that runs code on the user's behalf showing a footprint that says only
	// "skills".
	// Reported under KindSkills because that is the kind that carries it (see the plugin
	// contribution note in kinds.go), with a target no real `into` path can collide with
	// (manifest paths may not contain a colon).
	for _, pl := range p.Plugins() {
		add(packdecl.KindSkills, "plugin:"+pl.Name(), pluginClaimDetail(pl), pl.RunsCode())
	}

	// config → one claim per decoded surface, keyed by identity "agent/name".
	//
	// AND the reads-host claim for a surface that declares one. Since OQ-CO10 (2026-09-12)
	// a config surface's host layer is a field on the surface rather than a `reads-host`
	// contribution, so the contribution loop above cannot see it — and this report is the
	// ONLY place a user learns that a file is carried out of their home (run.disclosedClaims
	// prints the ReviewWorthy ones on every launch). The claim is IDENTICAL to the one the
	// contribution produced: same kind, same target, same detail, same review flag. The
	// declaration moved; the disclosure did not.
	if surfaces, _ := p.Surfaces(); len(surfaces) > 0 {
		for _, s := range surfaces {
			id := s.Agent + "/" + s.Name
			detail := s.Path
			if s.Path != "" {
				detail = s.ResolvedMode() + " → " + s.Path
			}
			add(packdecl.KindConfig, id, detail, false)
			if hf, ok := SurfaceHostFile(s); ok {
				add(packdecl.KindReadsHost, hf.From, readOnlyHostFileDetail, true)
			}
		}
	}

	// config-overlay → one claim per contribution, keyed by the identity it targets.
	//
	// Reported for the same reason every other kind is: the footprint is the "good
	// citizen" statement of what a pack does to its environment, and "contributes keys to
	// someone else's config file" is squarely that. It was omitted while the kind was
	// INERT, where saying nothing was accurate; now that it applies at both render paths,
	// the omission would mean the one report a user reads before trusting a pack cannot
	// show its most collaborative claim. It collides only on a leaf keypath another pack also
	// writes, on the same surface (OQ-CO): see Overlays and overlayKeyCollisions.
	//
	// A `profile`-gated overlay CLAIMS UNCONDITIONALLY, like every other kind, because the
	// footprint reports what a pack WANTS and selection is a launch fact — the same
	// scoping `pack footprint`'s own doc states for loophole argv. The Detail names the
	// gate, so the line under which the keys land says what has to be true for them to.
	for _, ov := range p.Decl.ConfigOverlayContributions() {
		detail := "adds keys (the defining pack's values win a conflict)"
		if ov.Profile != "" {
			detail = fmt.Sprintf("adds keys when profile %q is active "+
				"(the defining pack's values win a conflict)", ov.Profile)
		}
		add(packdecl.KindConfigOverlay, ov.Surface, detail, false)
	}
	fp.Overlays = overlayClaimsOf(p)

	// config-list → one claim per contribution, keyed by the surface identity AND the array
	// it appends to (docs/reference/pack-system.md#config-list-visibility). Reported for
	// config-overlay's reason: "adds entries to a list in someone else's config file" is
	// squarely a statement of what the pack does to its environment, and `pack lint` prints
	// exactly this line, so it is also where an author sees the delivery before any launch.
	//
	// The TARGET is `agent/name#<pointer>` — the RFC 6901 §6 fragment form, `#` followed by the
	// pointer as declared — because two packs appending to one surface at different paths make
	// two claims a reader has to tell apart, and a bare `agent/name` would print them as one.
	// No collision is possible (CombineOverlay: several packs appending to one array is the
	// feature), so it is a claim line only and never review-worthy — it reads nothing and
	// runs nothing. The Detail carries the entry count and, when short, the entries.
	for _, cl := range p.Decl.ConfigListContributions() {
		add(packdecl.KindConfigList, cl.Surface+"#"+cl.Path, configListClaimDetail(cl), false)
	}

	// Same rule for a `profile`-gated env contribution: it CLAIMS UNCONDITIONALLY and the
	// Detail names the gate. It could not be seen here while it lived in a kind:profile
	// body — the shrink is what surfaced it, and a bedrock key a pack ships under a
	// profile is exactly the line a reader of a footprint wants to find, with the
	// condition spelled out beside it.
	for _, gated := range p.Decl.GatedEnvContributions() {
		for _, k := range sortedMapKeys(gated.Vars) {
			add(packdecl.KindEnv, k, "="+gated.Vars[k]+" "+envGateClause(gated.Profile, gated.Platform), false)
		}
	}

	// A gated `when_mount` env is claimed here too, with both the gate and the mount condition:
	// GatedEnvContributions withholds it (its delivery fact is not in the manifest), so it is the
	// complement of that loop. Ungated `when_mount` env is claimed by the ungated KindEnv case above.
	for _, wm := range p.Decl.WhenMountEnvContributions() {
		if wm.Profile == "" && wm.Platform == "" {
			continue
		}
		for _, k := range sortedMapKeys(wm.Vars) {
			add(packdecl.KindEnv, k, "="+wm.Vars[k]+" "+envGateClause(wm.Profile, wm.Platform)+whenMountClause(wm.WhenMount), false)
			fp.Claims[len(fp.Claims)-1].Into = wm.WhenMount
			fp.Claims[len(fp.Claims)-1].Value = wm.Vars[k]
		}
	}

	// The `overridden_by` declarations, one line each, so an author sees in `pack lint` and
	// a reader in `pack footprint` exactly what this pack will REFUSE a launch over — a
	// refusal with no hatch is the last thing a user should first meet at launch time.
	for _, d := range p.Decl.EnvOverrideContributions() {
		for _, o := range d.Overrides {
			add(OverriddenByClaimKind, strings.Join(d.Sets, ", "), overrideClaimDetail(d, o), false)
		}
	}

	// Stable order: contribution order is map-dependent for launch/…, so sort by
	// (kind, target) for a deterministic footprint and test.
	sort.SliceStable(fp.Claims, func(i, j int) bool {
		if fp.Claims[i].Kind != fp.Claims[j].Kind {
			return fp.Claims[i].Kind < fp.Claims[j].Kind
		}
		return fp.Claims[i].Target < fp.Claims[j].Target
	})
	return fp
}

// configListClaimShown is how many entries a config-list claim spells out before it says
// only how many more there are: enough for the motivating one-package case to be read
// entire, few enough that a long list cannot push the pack's other claims off the screen.
const configListClaimShown = 3

// configListClaimDetail describes one config-list contribution for its footprint line: how
// many entries it appends and, up to configListClaimShown of them, which — in declaration
// order, as compact JSON, since an entry may be any JSON value. The precedence clause is the
// half an author needs before relying on it: the owner's own entries are kept, and a
// captured, computed or managed value can still replace the whole array.
//
// A `remove` is named first, in the order the fold applies it, as the entries it deletes
// from whatever the layers below produced; a `profile` gate is named last, the way a gated
// config-overlay's claim names its gate. An add-only, ungated list reads as it always did.
func configListClaimDetail(cl packdecl.ConfigList) string {
	var parts []string
	if cl.Remove != nil {
		if removed := configListShown(cl.Remove); removed == configListShownEmpty {
			parts = append(parts, "removes nothing (empty `remove`, a no-op)")
		} else {
			parts = append(parts, "removes "+removed+" from what the defining pack and other packs set")
		}
	}
	if cl.Add != nil || cl.Remove == nil {
		shown := configListShown(cl.Add)
		if shown == configListShownEmpty {
			parts = append(parts, "adds "+shown)
		} else {
			parts = append(parts, "adds "+shown+" (the defining pack's entries and your own settings stay)")
		}
	}
	detail := strings.Join(parts, ", then ")
	if cl.Profile != "" {
		detail += fmt.Sprintf(" when profile %q is active", cl.Profile)
	}
	return detail
}

// configListShownEmpty is configListShown's answer for an empty `add`, which appends nothing
// and so carries no precedence clause.
const configListShownEmpty = "nothing (empty `add`, a no-op)"

// configListShown is the entries half of a list's footprint line — `<n> entries: <first
// configListClaimShown, as compact JSON>` — shared by the config-list claim and the autonomy
// claim's posture lists (postureAppends), so the two spellings of one append describe their
// entries identically.
func configListShown(add json.RawMessage) string {
	var entries []json.RawMessage
	if err := json.Unmarshal(add, &entries); err != nil {
		// packdecl already refused an `add` that is not an array; say what little is known
		// rather than invent a count.
		return "entries"
	}
	if len(entries) == 0 {
		return configListShownEmpty
	}
	noun := "entries"
	if len(entries) == 1 {
		noun = "entry"
	}
	shown := make([]string, 0, configListClaimShown)
	for i, e := range entries {
		if i == configListClaimShown {
			shown = append(shown, fmt.Sprintf("… %d more", len(entries)-configListClaimShown))
			break
		}
		shown = append(shown, string(e))
	}
	return fmt.Sprintf("%d %s: %s", len(entries), noun, strings.Join(shown, ", "))
}

// pluginClaimDetail describes a wrapped plugin in one footprint line: the components it
// carries (pluginpack.Components: its manifest's and its default locations'), with the
// code-running ones marked, since those are what the review flag is about.
//
// The word "RUNS CODE" is spelled out rather than left to the ⚠ marker because this claim is
// the one place a user learns that installing a pack of "skills" also starts an MCP server.
func pluginClaimDetail(pl *pluginpack.Plugin) string {
	comps := pl.Components()
	if len(comps) == 0 {
		return "wrapped agent plugin (skills only)"
	}
	var names []string
	runs := false
	for _, c := range comps {
		names = append(names, c.Name)
		if c.RunsCode {
			runs = true
		}
	}
	detail := "wrapped agent plugin declaring " + strings.Join(names, ", ")
	if runs {
		detail += " — RUNS CODE"
	}
	return detail
}

// Collision is a conflict between two claims on one target that the kind's
// combine rule forbids. Reported, never silently resolved.
type Collision struct {
	Kind   packdecl.Kind
	Target string
	Packs  []string // the packs claiming the same target, sorted
	Reason string   // human explanation from the combine rule
}

// Collisions computes the union of every pack's footprint and returns the
// conflicts the one-writer rule forbids (pack-system.md §4): two packs claiming an
// exclusively-owned target (program/files/config/launch), or overlapping
// state at different scopes. Merge/concat/shared kinds never collide — that is
// the feature — so they are not reported.
//
// config-overlay is compared leaf by leaf (OQ-CO): two packs writing one leaf
// keypath of one surface, or a leaf and one of its descendants, collide here.
// Every other pair of overlays is ordered by the assembler at render time.
func Collisions(packs []*Pack) []Collision {
	// Group claims by (kind, target), preserving which packs made each.
	type key struct {
		kind   packdecl.Kind
		target string
	}
	groups := map[key][]Claim{}
	var order []key
	for _, p := range packs {
		for _, c := range FootprintOf(p).Claims {
			k := key{c.Kind, c.Target}
			if _, seen := groups[k]; !seen {
				order = append(order, k)
			}
			groups[k] = append(groups[k], c)
		}
	}

	var out []Collision
	for _, k := range order {
		claims := groups[k]
		// Distinct packs claiming this exact target.
		packSet := map[string]struct{}{}
		for _, c := range claims {
			packSet[c.Pack] = struct{}{}
		}
		if len(packSet) < 2 {
			continue // one pack (or one pack repeating) — not a cross-pack collision
		}
		fp, ok := packdecl.FootprintOf(k.kind)
		if !ok {
			continue
		}
		// Only EXCLUSIVE-combine kinds collide on an identical target. Merge,
		// concat, shared, and overlay are designed for multiple contributors;
		// scoped state collides only across differing scopes, handled below.
		if fp.Combine != packdecl.CombineExclusive {
			continue
		}
		// config has its OWN pass (ConfigSurfaceCollisions): it is the one exclusive kind
		// whose violation a pack can commit against ITSELF, and the one whose remedy is a
		// different kind rather than a different target — so its message has to teach
		// `config-overlay` rather than say "one would shadow the other".
		if k.kind == packdecl.KindConfig {
			continue
		}
		reason := fmt.Sprintf("only one pack can provide this %s, so one would hide the other. "+
			"Remove one of these packs with `yolo pack remove <name>`.", k.kind)
		// Two recipes for one bin is PS-D18's provider collision, and its reason is the one the
		// launch refuses with (ProgramProviderCollisions), so `pack lint`, `yolo check` and the
		// launch name the same remedy. A fork's claim target is qualified by its base, so two
		// packs forking one base keep the generic wording.
		if k.kind == packdecl.KindProgram && !strings.Contains(k.target, " ") {
			reason = programProviderReason(k.target, sortedPackNames(packSet), nil)
		}
		out = append(out, Collision{
			Kind:   k.kind,
			Target: k.target,
			Packs:  sortedPackNames(packSet),
			Reason: reason,
		})
	}

	// config-overlay leaf keys (OQ-CO): two packs writing one leaf, or a leaf and one of its
	// descendants, on one surface. Compared over the packs given, so a pair one of which is
	// selected away by when_pack is not a collision in this set.
	out = append(out, overlayKeyCollisions(packs)...)

	// State: overlapping subtrees at DIFFERENT scopes conflict (a path that is
	// per-workspace in one pack and machine-wide in another is ambiguous). Same
	// scope is fine (union). Detail carries the scope ("machine-wide …").
	out = append(out, stateScopeCollisions(packs)...)

	// A wrapped plugin NAME is exclusive even though skills merge: a plugin is delivered as
	// one directory named for itself, so two packs wrapping same-named plugins want the same
	// directory and the later apply would silently win. The generic loop above cannot see this
	// (the claim's kind is skills, which merges by design), so it is its own pass — the same
	// shape state's scope conflict needs, and for the same reason.
	out = append(out, pluginNameCollisions(packs)...)

	// Two `config` declarations of one surface identity — the R1 hazard, finally enforced.
	out = append(out, ConfigSurfaceCollisions(packs)...)

	// Two packs shipping one loophole NAME. Its own pass for the reason plugin names need
	// one: the kind is Exclusive, but its claim TARGETS carry a discriminator
	// (`acme:device:/dev/snd`), so the generic loop above compares two packs' bind mounts
	// rather than their loophole names — and two packs shipping `acme` with different
	// crossings would collide on nothing while resolving to one name, one state dir, and one
	// endpoint. Keyed on the name alone, which is available without decoding anything (it is
	// the module dir's basename).
	out = append(out, LoopholeNameCollisions(packs)...)

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Target < out[j].Target
	})
	return out
}

// stateScopeCollisions finds state paths claimed at two different scopes across
// packs (one workspace, one machine) — an ambiguity the scoped-combine rule
// forbids. A path under another path is treated as overlapping.
func stateScopeCollisions(packs []*Pack) []Collision {
	type scoped struct {
		pack    string
		machine bool
	}
	byPath := map[string][]scoped{}
	var order []string
	for _, p := range packs {
		for _, c := range FootprintOf(p).Claims {
			if c.Kind != packdecl.KindState {
				continue
			}
			if _, seen := byPath[c.Target]; !seen {
				order = append(order, c.Target)
			}
			byPath[c.Target] = append(byPath[c.Target], scoped{c.Pack, strings.Contains(c.Detail, "machine")})
		}
	}
	var out []Collision
	for _, tgt := range order {
		entries := byPath[tgt]
		hasWS, hasMachine := false, false
		packSet := map[string]struct{}{}
		for _, e := range entries {
			packSet[e.pack] = struct{}{}
			if e.machine {
				hasMachine = true
			} else {
				hasWS = true
			}
		}
		if hasWS && hasMachine {
			out = append(out, Collision{
				Kind:   packdecl.KindState,
				Target: tgt,
				Packs:  sortedPackNames(packSet),
				Reason: "one pack keeps this directory per workspace and the other keeps it for the whole machine, so yolo cannot tell which copy to use. Remove one of these packs with `yolo pack remove <name>`.",
			})
		}
	}
	return out
}

// pluginNameCollisions finds a plugin name wrapped by two different packs. Delivery is one
// directory per plugin name, so two claimants mean one silently overwrites the other on every
// apply — reported here rather than discovered as a plugin that keeps changing its mind.
func pluginNameCollisions(packs []*Pack) []Collision {
	byName := map[string]map[string]struct{}{}
	var order []string
	for _, p := range packs {
		for _, pl := range p.Plugins() {
			name := pl.Name()
			if byName[name] == nil {
				byName[name] = map[string]struct{}{}
				order = append(order, name)
			}
			byName[name][p.Name] = struct{}{}
		}
	}
	var out []Collision
	for _, name := range order {
		if len(byName[name]) < 2 {
			continue
		}
		out = append(out, Collision{
			Kind: packdecl.KindSkills, Target: "plugin:" + name,
			Packs: sortedPackNames(byName[name]),
			Reason: "two packs wrap a plugin named " + name +
				", so one would overwrite the other. Remove one of these packs with " +
				"`yolo pack remove <name>`. If you wrote one of them, rename its plugin.",
		})
	}
	return out
}

// LoopholeNameCollisions finds one loophole NAME shipped by two different packs.
//
// Fatal-shaped rather than merge-shaped, and more so than any other exclusive kind: a
// shadowed loophole name is a daemon nobody audited running under a name the user trusts,
// and everything downstream keys on the name — the state dir (StateDirFor), the endpoint
// file, the `--add-host`, the `enabled` toggle in config, the approval claim strings. Two
// claimants mean the user's approval of one pack's `acme` silently covers the other's.
//
// It is per DECLARATION, like ConfigSurfaceCollisions and unlike the generic loop, so the
// report names the pack-relative `from` of each side. A pack colliding with ITSELF (two
// module dirs, one basename) is caught earlier, in LoopholeModules, where both
// declarations are in hand.
//
// EXPORTED for the same reason ConfigSurfaceCollisions is: the launch pre-flight refuses
// THIS collision specifically rather than Collisions() wholesale (a `launch` clash, for
// instance, is documented later-wins there). That pre-flight IS wired now — a collision
// between two packs is FATAL at launch (`PackLoopholeNameConflicts`, the FOURTH launch
// pre-flight, called at internal/cli/run/packs.go:313) — so this function is no longer the
// only reader; `pack footprint` and
// `pack lint` report the same collision earlier and non-fatally.
//
// The RESERVED-name half it once also needed is GONE rather than built: there is no
// reserved loophole namespace left (`internal/paths/paths.go`), so exclusivity across
// packs is the whole rule. This comment said "not yet fatal at launch" until 2026-08-23.
func LoopholeNameCollisions(packs []*Pack) []Collision {
	byName := map[string]map[string]struct{}{}
	var order []string
	for _, p := range packs {
		mods, _, _ := p.LoopholeModules()
		for _, mod := range mods {
			if byName[mod.Name] == nil {
				byName[mod.Name] = map[string]struct{}{}
				order = append(order, mod.Name)
			}
			byName[mod.Name][p.Name] = struct{}{}
		}
	}
	var out []Collision
	for _, name := range order {
		if len(byName[name]) < 2 {
			continue
		}
		out = append(out, Collision{
			Kind: packdecl.KindLoophole, Target: name,
			Packs: sortedPackNames(byName[name]),
			Reason: "both packs ship a loophole named " + name +
				", so one would run with the access you approved for the other. " +
				"Remove one of these packs with `yolo pack remove <name>`. If you wrote one of them, " +
				"rename its loophole directory.",
		})
	}
	return out
}

// agentNameClaim is ONE pack's claim on an agent NAME, plus the manifest spelling it came
// through — which is the line the author edits, and the only thing that distinguishes two
// claims on one name once the name itself is in the heading.
type agentNameClaim struct {
	pack string
	// through is the field, as an author reads it: "program", "launch", "briefing.agent",
	// "skills.agent".
	through string
}

// agentNameClaims gathers every pack's claims on an agent name, keyed by name, plus the names
// in first-seen order.
//
// ONE GATHERING FOR TWO CALLERS, and that is the point of splitting it out: AgentNameCollisions
// asks "does one name have two owners" and AgentNames asks "which names does this jail have",
// and both are questions about the same claim set. Two loops over the same claiming kinds is how
// a name becomes an owner for the collision check and a stranger to the audience check.
//
// Which kinds claim a name, and why `requires` does not, is AgentNameCollisions' docstring.
func agentNameClaims(packs []*Pack) (map[string][]agentNameClaim, []string) {
	byName := map[string][]agentNameClaim{}
	var order []string
	claim := func(name, pack, through string) {
		if name == "" {
			return // a destination that declares no identity is never named by any selector (R4)
		}
		if _, seen := byName[name]; !seen {
			order = append(order, name)
		}
		byName[name] = append(byName[name], agentNameClaim{pack: pack, through: through})
	}
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		if p.Decl.Agent != "" {
			claim(p.Decl.Agent, p.Name, "agent")
		}
		for _, s := range p.Decl.Slots() {
			if s.Agent != "" && s.Agent != p.Decl.Agent {
				claim(s.Agent, p.Name, "slot:"+s.Name)
			}
		}
		for _, c := range p.Decl.Contributions() {
			switch c.Kind {
			case packdecl.KindProgram:
				// A fork claims no name: its bin is its base's, and the base keeps the claim
				// (OQ-FP5). Counted here, base and fork would collide on every fork's own
				// reason for existing. A NEED claims none either — AgentNameCollisions'
				// docstring says why.
				if c.IsFork() || c.IsNeed() {
					continue
				}
				claim(c.Bin, p.Name, string(c.Kind))
			}
		}
	}
	return byName, order
}

// AgentNames is the AGENT VOCABULARY this pack set has: every name an enabled pack claims,
// sorted. It is the candidate list an `agents` selector may draw from (docs/reference/agent-briefings.md#ba-p3),
// and the list a refusal prints.
//
// THE SET IS THE SELECTED PACKS AND NOTHING WIDER, which is the whole content of P3: from the
// jail's point of view `agents: ["cloude"]` and `agents: ["codex"]` in a jail that did not
// select codex are the same mistake, because the prose names an audience this jail does not
// have. So callers pass what they LOADED.
//
// NOT config.UseProfileCLINames, which answers a neighbouring question with a wider set: it
// unions packload.Embedded(), deliberately not selection-gated
// (docs/reference/providers.md#what-the-launch-checks-and-prints), so it accepts `codex` in a
// jail that never selected codex. That is right for the message it feeds ("no pack installs a
// CLI named X" is a claim about the universe) and wrong for this one.
func AgentNames(packs []*Pack) []string {
	_, order := agentNameClaims(packs)
	sort.Strings(order)
	return order
}

// AgentNameCollisions finds one AGENT NAME claimed by two different packs — the OQ-BA6/BA7
// exclusivity docs/reference/agent-briefings.md#one-agent-name-one-owning-pack rules fatal.
//
// # Why it is its own pass
//
// The third instance of the shape pluginNameCollisions and LoopholeNameCollisions already
// are, and the widest: it spans THREE kinds rather than sitting inside one. The generic
// exclusive loop keys claims by `(kind, target)` and skips every kind that is not
// CombineExclusive, and `briefing`/`skills` are CombineConcat/CombineMerge by design —
// several packs contributing prose at one path is the whole point — so an `agent` claim
// inside them is invisible there. Cross-KIND is invisible too even for the two exclusive
// kinds: `program claude` and `briefing agent: claude` are two different keys.
//
// # What claims the name, and what deliberately does not
//
// A pack claims a name by OWNING part of that agent's plumbing:
//
//   - `program` by `bin` — it installs the launcher. (`launch` claimed a name this way
//     too, until that kind was retired; an autonomy posture names a bin and does NOT
//     claim, which is unchanged — tuning another pack's agent is not owning its name.)
//   - `briefing` / `skills` by `agent` — it declares where that agent READS, which is the
//     identity an `agents: [...]` selector resolves against (borrowedDestinations).
//
// `requires` is NOT a claim, and that is a deliberate departure from the retired audience design's list of five
// kinds (agent-briefings.md#one-agent-name-one-owning-pack). Reductio, in two shipped shapes: docs/examples/claude-fzf-pack declares
// `requires fzf` and `requires fd`, so any second pack requiring one of those names — or
// installing it, which AGENTS.md's PATH-order bullet describes as ordinary — would refuse
// the launch; and a content pack asserting `requires claude` beside the claude pack that
// PROVIDES it is the most normal dependency a pack can declare. `requires` is CombineShared
// for exactly this reason. Nothing is lost by excluding it, because a pack that owns an
// agent while merely asserting its binary (P5's "whether it `program`s the binary or
// `requires` it") still claims the name through the `agent` its briefing or skills
// declares — so including `requires` would be a no-op in every case where it is right and a
// regression in every case where it is not.
//
// # Single-pack groups are SKIPPED, unlike ConfigSurfaceCollisions
//
// One pack claiming its own name in several kinds is one pack owning one name (packs/claude
// declares `claude` on `program` and on both its `briefing` and `skills`). That is the
// generic loop's rule and it is the right question here, which is why this pass groups by
// pack the way the generic loop does rather than reporting per declaration the way a config
// surface must.
//
// EXPORTED for ConfigSurfaceCollisions' reason: three callers outside the footprint report
// refuse THIS collision specifically rather than Collisions() wholesale — the launch
// pre-flight, `yolo host apply` and `yolo check`.
func AgentNameCollisions(packs []*Pack) []Collision {
	byName, order := agentNameClaims(packs)
	sort.Strings(order) // the refusal is user-visible text; map order would make it flap

	var out []Collision
	for _, name := range order {
		claims := byName[name]
		packSet := map[string]struct{}{}
		for _, cl := range claims {
			packSet[cl.pack] = struct{}{}
		}
		if len(packSet) < 2 {
			continue
		}
		// Every claim through `program` alone is two packs carrying a recipe for one bin:
		// PS-D18's provider collision (ProgramProviderCollisions), refused by the same three
		// callers with the remedy that fits it. Reporting it here too would print one clash
		// twice, under two rules.
		onlyPrograms := true
		for _, cl := range claims {
			onlyPrograms = onlyPrograms && cl.through == string(packdecl.KindProgram)
		}
		if onlyPrograms {
			continue
		}
		sort.SliceStable(claims, func(i, j int) bool {
			if claims[i].pack != claims[j].pack {
				return claims[i].pack < claims[j].pack
			}
			return claims[i].through < claims[j].through
		})
		out = append(out, Collision{
			Kind: AgentNameClaimKind, Target: name,
			Packs:  sortedPackNames(packSet),
			Reason: agentNameCollisionReason(name, claims),
		})
	}
	return out
}

// agentNameCollisionReason is the message a user sees. It has to name every claim WITH the
// field it came through — an author told only "two packs claim claude" has three kinds and
// two manifests to search — and it has to end in the remedy, which for this rule is not
// "rename one" (a name is not the pack author's to rename; it is the command the user types)
// but "these two packs cannot both be selected".
func agentNameCollisionReason(name string, claims []agentNameClaim) string {
	var parts []string
	seen := map[string]bool{}
	for _, cl := range claims {
		if seen[cl.pack] {
			continue
		}
		seen[cl.pack] = true
		parts = append(parts, cl.pack)
	}
	return "packs " + strings.Join(parts, " and ") + " both set up the agent " + name +
		", and only one pack can. Remove one of them with `yolo pack remove <name>`."
}

// configSurfaceCollisions finds a config surface IDENTITY declared more than once — the
// hazard docs/reference/pack-system.md R1 rules harmful, enforced.
//
// WHY IT IS ITS OWN PASS rather than a row in the generic exclusive loop, in two parts:
//
//   - A pack can commit this against ITSELF. Every other exclusive kind collides on a
//     destination the runtime then rejects (podman's duplicate mount), so "one pack, one
//     claim" is enough to be safe; a surface identity is resolved in Go by
//     manifest.Merge's last-writer-wins, which is just as silent for two declarations
//     inside one manifest as for two packs. The generic loop skips a single-pack group by
//     design (it is asking "do two packs fight"), which is the wrong question here.
//   - The REMEDY is a different KIND, not a different target. "One would shadow the
//     other — give them different paths" is the right advice for `files` and useless
//     here: two packs wanting keys in one config file is a legitimate intent, and
//     `config-overlay` is how it is expressed. So the message has to teach the
//     conversion, which no generic reason string can.
//
// What actually goes wrong is worth stating precisely, because it is not "one pack's keys
// are dropped": the survivor of manifest.Merge brings its own `mode`, `path`, `codec` and
// `defaults`, so a second declaration can flip a surface from `stateful` to `rmw` and
// disable in-jail edit capture for a file the other pack owns. Neither author can see it,
// and the victim is whichever user's file loses its capture sidecar (R1).
//
// Reads Surfaces() (autonomy ON). The posture only patches the managed layer of surfaces
// the pack ALREADY declares — foldPostureManaged merges into the base rather than
// appending — so the identity set is the same at either notch, and an `autonomy` patch of
// the pack's own surface is correctly not a second declaration.
//
// EXPORTED, unlike its sibling passes, because three callers outside the footprint report
// refuse THIS collision specifically rather than the whole set: the launch pre-flight,
// `yolo host apply`, and `yolo check`. Narrow on purpose — a `launch` clash, for instance, is
// documented later-wins at every one of those, so widening the refusal to Collisions()
// wholesale would break overrides that work today.
func ConfigSurfaceCollisions(packs []*Pack) []Collision {
	// One entry per DECLARATION (not per pack), so a manifest declaring an identity twice
	// is visible. Keyed by identity, first-seen order for a deterministic report.
	byID := map[string][]surfaceDecl{}
	var order []string
	for _, p := range packs {
		surfaces, _ := p.Surfaces() // problems are reported by the render path, not here
		for _, s := range surfaces {
			id := s.Key().String()
			if _, seen := byID[id]; !seen {
				order = append(order, id)
			}
			byID[id] = append(byID[id], surfaceDecl{p.Name, s.ResolvedMode(), s.Path, s.Codec})
		}
	}

	var out []Collision
	for _, id := range order {
		decls := byID[id]
		if len(decls) < 2 {
			continue
		}
		packSet := map[string]struct{}{}
		for _, d := range decls {
			packSet[d.pack] = struct{}{}
		}
		names := sortedPackNames(packSet)
		out = append(out, Collision{
			Kind: packdecl.KindConfig, Target: id,
			Packs:  names,
			Reason: configCollisionReason(id, names, divergences(decls)),
		})
	}
	return out
}

// surfaceDecl is one `config` declaration of a surface identity: which pack made it, and
// the three surface-DEFINING fields whose silent replacement is the R1 hazard. `managed` is
// deliberately absent — the keys are what two packs legitimately both want, so they are not
// evidence of anything.
type surfaceDecl struct {
	pack  string
	mode  string
	path  string
	codec string
}

// divergences describes the ways two declarations of one identity DISAGREE, as
// "<field> (<pack>: <value> vs <pack>: <value>)" strings.
//
// It exists because the disagreement is the concrete damage, not an abstraction: two packs
// agreeing on everything but `managed` still get refused (R1 — the hazard is the mechanism,
// not the impoliteness), but a pack that flipped a `mode` deserves to be told exactly that
// rather than left to infer it from a rule. Empty when the declarations are identical
// apart from their keys.
func divergences(decls []surfaceDecl) []string {
	var out []string
	field := func(name string, pick func(int) string) {
		first := pick(0)
		for i := 1; i < len(decls); i++ {
			if pick(i) == first {
				continue
			}
			// Label by pack, except in a self-collision where both labels would be the
			// same name — there the declaration index is the only thing that tells them
			// apart.
			lhs, rhs := decls[0].pack, decls[i].pack
			if lhs == rhs {
				lhs, rhs = "declaration 1", fmt.Sprintf("declaration %d", i+1)
			}
			out = append(out, fmt.Sprintf("%s (%s: %q vs %s: %q)", name, lhs, first, rhs, pick(i)))
			return // one report per field is enough to make the point
		}
	}
	field("mode", func(i int) string { return decls[i].mode })
	field("path", func(i int) string { return decls[i].path })
	field("codec", func(i int) string { return decls[i].codec })
	return out
}

// configCollisionReason is the message a user sees, and it is deliberately the longest one
// in this file: it has to name both packs, say what silently happens, and TEACH the
// conversion, because since 2026-08-02 the correct expression exists (`config-overlay`) and
// a refusal that does not point at it just blocks a working setup.
func configCollisionReason(id string, packs, diverged []string) string {
	// Two wordings, because a self-collision has no second pack to blame and saying "the
	// other pack" there sends the author looking for one that does not exist.
	who := fmt.Sprintf("packs %s both define it", strings.Join(packs, " and "))
	if len(packs) == 1 {
		who = fmt.Sprintf("pack %s defines it more than once", packs[0])
	}
	agent, _, _ := strings.Cut(id, "/")
	msg := fmt.Sprintf("only one pack may define the config file %s, and %s. The later one "+
		"would silently replace the earlier one", id, who)
	if len(diverged) > 0 {
		msg += ". These fields already differ: " + strings.Join(diverged, "; ")
	}
	return msg + ".\n" +
		"    To add keys to a file another pack defines, declare an overlay " +
		"instead of a second `config`. In pack.toml:\n" +
		"      [[overlay]]\n" +
		"      surface = \"" + id + "\"\n" +
		"      set.<key> = <value>\n" +
		"    (in a legacy pack.json, the same overlay is a `config-overlay` entry whose " +
		"`config.managed` object holds your keys)\n" +
		"    The defining pack's values still win a conflict. `yolo surface diff " + agent +
		"` shows which pack set each key.\n" +
		"    Or remove one of these packs with `yolo pack remove <name>`."
}

func sortedPackNames(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// ReviewWorthy returns the claims across all packs a human should inspect —
// machine-scope state, host reads, installer URLs — for the footprint summary
// line. Deterministically ordered.
func ReviewWorthy(packs []*Pack) []Claim {
	var out []Claim
	for _, p := range packs {
		for _, c := range FootprintOf(p).Claims {
			if c.ReviewWorthy {
				out = append(out, c)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pack != out[j].Pack {
			return out[i].Pack < out[j].Pack
		}
		return out[i].Target < out[j].Target
	})
	return out
}

// sortedMapKeys returns a string-keyed map's keys in sorted order, so a footprint line
// built from one (an env `vars` map, a `requires` install_hints map) is deterministic —
// Go's map order is not, and these strings are compared in tests and read by humans.
func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// packExecutables returns the pack-relative, slash-separated paths of every regular file
// under root carrying an execute bit, sorted.
//
// Sorted so the claim's Detail is stable across runs: `yolo pack footprint` output is read
// as a diff between two versions of a pack as often as it is read once, and a walk's
// directory order is not a guarantee to build that on.
//
// A walk of the pack tree is not new I/O for FootprintOf — loopholeClaims already reads
// each loophole module's manifest off disk — and a pack is a content tree of skills and
// prose, not a source checkout. An unreadable root yields nothing rather than an error:
// this claim is INFORMATION, and no footprint should fail to render because one directory
// could not be listed. Refusals that must fail closed live in packstage, which walks the
// same tree at staging time.
func packExecutables(root string) []string {
	if root == "" {
		return nil
	}
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // an unlistable subtree is skipped, never fatal
		}
		info, ierr := d.Info()
		if ierr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out
}

// postureAppends renders the posture lists one autonomy posture declares, as
// `<entries> to <agent/name#pointer>` per list — the config-list claim's target spelling, so a
// reader looking for who appends to an array finds the same string in either claim — or ""
// when the posture declares none.
//
// The entries are shown the way a config-list claim shows them (configListShown), and an
// empty `add` says so rather than claiming an append that does not happen. Lists are joined
// by " and " because the entries inside one are already comma-separated.
func postureAppends(p *packdecl.AutonomyPosture) string {
	if p == nil {
		return ""
	}
	var parts []string
	for _, l := range p.Lists {
		parts = append(parts, configListShown(l.Add)+" to "+l.Surface+"#"+l.Path)
	}
	return strings.Join(parts, " and ")
}

// postureContributesKeys renders the POSTURE OVERLAYS one autonomy posture declares — its
// `config` patches on surfaces this pack does not declare (OQ-3, NS-D23) — as the identities
// they contribute keys to, or "" when the posture declares none. A patch on the pack's OWN
// surface is left out: it tightens the pack's own file, which its config claim covers, and
// naming it here would read as a contribution to someone else's. The identities are read the
// way packdecl.OverlayContributions spells them, so this and the collector name one target.
func postureContributesKeys(p *Pack, posture packdecl.Posture) string {
	own := map[string]bool{}
	surfaces, _ := p.Surfaces()
	for _, s := range surfaces {
		own[s.Key().String()] = true
	}
	var targets []string
	seen := map[string]bool{}
	for _, ov := range p.Decl.OverlayContributions() {
		if ov.Posture != posture || own[ov.Surface] || seen[ov.Surface] {
			continue
		}
		seen[ov.Surface] = true
		targets = append(targets, ov.Surface)
	}
	return strings.Join(targets, ", ")
}

// postureInjects renders the launch flags one autonomy posture injects, as
// `<bin> <flags…>` per binary, or "" when the posture declares none.
//
// A posture with `launch` entries but no flags on them renders "" rather than a bare binary
// name: an entry like {"bin":"copilot"} injects nothing, and a footprint line naming a
// binary beside "injects" would claim an injection that does not happen. (Such an entry is
// not inert — a posture entry REPLACES that binary's plain launch flags — but what it does
// is subtract, which "injects" is the wrong word for.)
func postureInjects(p *packdecl.AutonomyPosture) string {
	if p == nil {
		return ""
	}
	var parts []string
	for _, l := range p.Launch {
		if l.Bin == "" || len(l.Flags) == 0 {
			continue
		}
		parts = append(parts, "`"+l.Bin+" "+strings.Join(l.Flags, " ")+"`")
	}
	return strings.Join(parts, ", ")
}

// postureModeName spells an autonomy posture for a footprint line: "Autonomous mode".
func postureModeName(p packdecl.Posture) string {
	name := string(p)
	if name == "" {
		return "Mode"
	}
	return strings.ToUpper(name[:1]) + name[1:] + " mode"
}
