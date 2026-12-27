package run

// patchedforkline.go is a PATCHED fork's lines at a launch (docs/reference/patched-forks.md §7, §8,
// PF-D11): its line in the "Forks this launch" block, which every launch prints above the dispatch,
// an attach included — the series it applies, the GOOD BUILD this machine runs it at, and the HELD
// SUFFIX while something holds the newest candidate back — and an attach's line naming the build the
// running jail was handed.
//
// OFFLINE, AND NO GIT (P4: a steady-state launch runs no git): each line reads the fork's series
// (file reads), its check record and, for an attach, the running jail's delivery record
// (forkhanded.go). The check, the replay and the build are the advance's, in the fresh-launch slot
// (forkDeliveriesFor), never here.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// patchedPacksStore is the pack store a patched fork's lines read its check record from.
func patchedPacksStore() *packsrc.Store { return &packsrc.Store{Dir: paths.PacksDir()} }

// GoodBuildLabel is a good build as a line names it: its tag and short commit, or the commit alone.
func GoodBuildLabel(g *packsrc.GoodBuild) string {
	return packsrc.ListEntry{Commit: g.Commit, Tag: g.Tag}.Label()
}

// PatchCount is "N patch(es)".
func PatchCount(n int) string { return fmt.Sprintf("%d %s", n, plural(n, "patch", "patches")) }

// WithPatches is a build's label with its series' count, "<label> + N patches", and the label alone
// for no patches: an UNMODIFIED EXTENSION, the one build with an empty series
// (docs/reference/pi-extension-store-builds.md XB-D1), since a patched series holds at least one.
func WithPatches(label string, n int) string {
	if n == 0 {
		return label
	}
	return label + " + " + PatchCount(n)
}

// WithSeries is WithPatches for a series as read: "<label> + N patches", or for a PATCH BRANCH
// (docs/reference/patched-forks.md §3.5) "<label> + patch branch <ref>@<commit>".
func WithSeries(label string, s *packsrc.Series) string {
	if s == nil {
		return label
	}
	if s.PatchBranch != nil {
		return label + " + patch branch " + s.PatchBranch.Label()
	}
	return WithPatches(label, s.Len())
}

// WithGood is WithSeries for a good build as the record keeps it: its patch count, or its patch branch.
func WithGood(label string, g *packsrc.GoodBuild) string {
	if g != nil && g.PatchBranch != "" {
		return label + " + patch branch " + g.PatchBranch
	}
	if g == nil {
		return label
	}
	return WithPatches(label, g.Patches)
}

// SeriesWhat is what a series applies, as a line names it: "N patches", or "patch branch <ref>@<commit>".
func SeriesWhat(s *packsrc.Series) string {
	if s.PatchBranch != nil {
		return "patch branch " + s.PatchBranch.Label()
	}
	return PatchCount(s.Len())
}

// FloorCopy is the host floor's installed copy of a patched fork's program, which its line names as
// what runs: the upstream commit and recipe it is a build of, and its label ("v1.1.0 (3f2a9c1e) + 2
// patches").
type FloorCopy struct{ Commit, Recipe, Label string }

// PatchedForkLine is a patched fork's line as `yolo host -- <bin>` prints it once the floor installed
// the program (docs/reference/patched-forks.md §7: every fork line names the series, and a later launch
// carries the held suffix), and whether it is a warning. It names floor, the build that runs (PF-D53):
// while that is the good build, the jail's fork-block line, with rebuilds naming the act that builds
// an edited series there; otherwise that build, and the good build when the record names one.
func PatchedForkLine(f packload.Fork, floor FloorCopy, rebuilds string) (string, bool) {
	return patchedForkLineOf(f, &floor, rebuilds)
}

// patchedForkLine is a patched fork's line in the launch's fork block, and whether it is a warning
// (nothing runs, or something holds it): "fork <pack>: <bin> (in place of pack <base>'s) is a
// patched fork of <source> + N patches (series S), at <good build>", then the held suffix. rebuilds
// is the act that builds an edited series on this notch: a fresh launch, or a launch on a container
// backend for a macos-user one, which builds no fork (FP-D3).
func patchedForkLine(p packload.ForkPin, rebuilds string) (string, bool) {
	return patchedForkLineOf(p.Fork, nil, rebuilds)
}

// patchedForkLineOf is patchedForkLine, of floor when the host floor's copy is what runs (nil in a
// jail's fork block, where the good build is).
func patchedForkLineOf(f packload.Fork, floor *FloorCopy, rebuilds string) (string, bool) {
	head := "fork " + f.Pack + ": " + f.Bin + " (in place of pack " + f.Base + "'s) is a patched fork of " + f.Source
	series, err := f.ReadSeries()
	if err == nil && series.Unresolved() {
		return head + " + the patch branch " + f.PatchBranch + " — not fetched on this machine yet; " + rebuilds +
			" fetches and builds it, or `yolo pack update` fetches it now", true
	}
	if err != nil {
		return head + " — its patch series cannot be read: " + err.Error(), true
	}
	head += " + " + series.Describe()
	if config.InJail() {
		return head + " — checked and built on the host", false
	}
	rec, err := LoadPatchedRecord(patchedPacksStore(), f, series)
	var g *packsrc.GoodBuild
	if err == nil {
		g = rec.Good
	}
	if floor != nil && (g == nil || g.Commit != floor.Commit || g.Recipe != floor.Recipe) {
		return floorCopyLine(f, head, *floor, g)
	}
	if g == nil {
		return head + " — no build of it on this machine yet", true
	}
	line := head + ", at " + GoodBuildLabel(g)
	recipe := packdecl.ForkSourcePatchedRecipe(f.Source, f.Build, f.Produces, series.Digest, f.Inputs)
	if g.Recipe != recipe {
		return line + " with another series or build recipe — " + rebuilds + " builds the edited one", true
	}
	in, _, _, _ := f.CheckWant(series).Inputs()
	// THE BASE LAG, from the record the line already read: a series that still applies says how far
	// its base is behind, which nothing else in the line does.
	lag := ""
	if l := rec.BaseLag(in, series.Digest); l != nil {
		lag = "; " + BaseLagNote(l)
	}
	if why := HeldSuffix(f, rec, in, series.Digest, recipe); why != "" {
		return line + "; " + why + lag, true
	}
	return line + lag, false
}

// BaseLagNote is a series' base lag (packsrc.BaseLag) as a line says it: "its base v1.0.0 (…) is 2
// releases behind: v1.1.0, v1.2.0", the names elided to the oldest and the newest past three, and
// which of them are known to take the series as it stands. A PATCH BRANCH's base is its merge base with the
// upstream, so its lag is the patch branch's behind the upstream: "the patch branch's merge base with upstream … is
// 2 releases behind", and a release that takes it merges it cleanly.
func BaseLagNote(lag *packsrc.BaseLag) string {
	n := len(lag.Newer)
	subject, takes := "its base", "the series as it stands"
	if lag.PatchBranch {
		subject, takes = "the patch branch's merge base with upstream", "the patch branch cleanly"
	}
	s := fmt.Sprintf("%s %s is %d %s behind: %s", subject, lag.Base.Label(), n, plural(n, "release", "releases"),
		lagTags(lag.Newer))
	switch k := len(lag.Applies); {
	case k == 0:
	case k == n && n == 1:
		s += ", which takes " + takes
	case k == n:
		s += ", each of which takes " + takes
	default:
		s += "; " + lagTags(lag.Applies) + plural(k, " takes ", " take ") + takes
	}
	return s
}

// BaseLagSteps is the step that re-anchors a lagging series on its newest version, when that
// version is known to take it as it stands: the rebase recipe onto it (packsrc.RebaseRecipe,
// PF-D85), whose export writes a series naming that version as its base, under a lead line, each
// line prefixed with indent. nil otherwise.
func BaseLagSteps(f packload.Fork, lag *packsrc.BaseLag, indent string) []string {
	newest := lag.Newer[len(lag.Newer)-1]
	if len(lag.Applies) == 0 || lag.Applies[len(lag.Applies)-1].Commit != newest.Commit {
		return nil
	}
	if lag.PatchBranch {
		return f.RebaseRecipe().Repair(newest, "to bring the patch branch up to "+newest.Tag+", merge it in "+
			"with git (it merges cleanly):", indent)
	}
	return f.RebaseRecipe().Repair(newest, "to re-anchor the series on "+newest.Tag+", rebase it with git "+
		"(it applies there as it stands):", indent)
}

// lagTags names entries by tag, oldest first: all of them up to three, else the oldest and the newest.
func lagTags(es []packsrc.ListEntry) string {
	if len(es) > 3 {
		return es[0].Tag + " … " + es[len(es)-1].Tag
	}
	tags := make([]string, len(es))
	for i, e := range es {
		tags[i] = e.Tag
	}
	return strings.Join(tags, ", ")
}

// floorCopyLine is the host's line while the floor runs a build the check record does not name as its
// good build (PF-D53): the copy a failed install of a moved good build keeps (PF-D8), named with that
// good build; or, with no good build on the record, the one the floor installed from the capture
// store, which a lost record costs nothing of (§6.2).
func floorCopyLine(f packload.Fork, head string, floor FloorCopy, g *packsrc.GoodBuild) (string, bool) {
	at, _, _ := strings.Cut(floor.Label, " + ")
	line := head + ", at " + at
	if g != nil {
		return line + " — its good build " + GoodBuildLabel(g) + " is not installed, so `yolo host` runs this build " +
			"until it is", true
	}
	if hold := PatchedForkHold(f); hold != "" {
		return line + "; held at " + at + ": " + hold + ", so no launch checks its upstream", true
	}
	return line, false
}

// HeldSuffix is the HELD suffix a patched fork's line carries while something holds its newest
// candidate back (§8), naming the next step, or "": what the record says stopped it, or the
// `agent_updates` hold, with nothing to replay.
func HeldSuffix(f packload.Fork, rec *packsrc.CheckRecord, in packsrc.CheckInputs, series, recipe string) string {
	at := "held at " + GoodBuildLabel(rec.Good)
	if h := rec.HeldAt(in, series, recipe); h != nil {
		switch h.Kind {
		case packsrc.OutcomeConflict:
			return at + ": upstream " + h.Entry.Label() + " does not take " + h.Member +
				" — `yolo pack status` prints the git commands that rebase it"
		case packsrc.OutcomeBuildFailed:
			return at + ": the build of upstream " + h.Entry.Label() + " failed — `yolo capture " + f.CaptureArg() +
				"` retries it now"
		case packsrc.HeldByApplyError:
			return at + ": the series could not be replayed at upstream " + h.Entry.Label() + " (" + h.Error +
				") — the next check, in an hour, retries it, or `yolo pack update` now"
		default:
			return at + ": " + h.Error
		}
	}
	if hold := PatchedForkHold(f); hold != "" {
		return at + ": " + hold + ", so no launch checks its upstream"
	}
	return ""
}

// PatchedForkHold is what holds a patched fork's upstream at its good build, "" when nothing does:
// `agent_updates` off for the fork pack or for its base (PF-D19) — or, for a patched extension, for
// its contributing pack, its owning agent pack or a fork of the owner's programs (PPX-D9).
func PatchedForkHold(f packload.Fork) string {
	wire := config.AgentUpdatesWire()
	for _, pack := range f.HoldPacks() {
		if !entrypoint.PackPolicyAllows(wire, pack) {
			return "`agent_updates` holds pack " + pack
		}
	}
	return ""
}

// noteAttachHandedBuilds is an attach's lines for what its jail was handed, from the running jail's
// delivery record, read ONCE for both of its halves: each patched fork's (noteAttachForkBuilds) and
// each patched extension's (noteAttachTreeBuilds). A record that cannot be read is said once, with
// what follows. Silent for a jail whose tree this attach could not find, and for one launched before
// delivery records.
func (o *Options) noteAttachHandedBuilds(view attachPackView) {
	o.noteAttachSkipExtensions() // whatever the record says: an attach changes no extension
	if view.unfound != "" || view.unreadable || view.staged.root == "" {
		return
	}
	f, err := readHandedFile(view.staged.root)
	if err != nil {
		o.pr(o.Stderr).printf("[yellow]Warning: could not read what this jail was handed for its forks and "+
			"patched extensions (%v)[/yellow] — the jail itself is unaffected, and this attach cannot say which "+
			"builds it runs; the next fresh launch, once this jail stops, writes a new one", err)
		return
	}
	if f == nil {
		return
	}
	o.noteAttachForkBuilds(f.Forks)
	o.noteAttachTreeBuilds(f.Trees)
}

// noteAttachForkBuilds is an attach's line for each patched fork its jail was handed (§7: "An
// attach says what the running jail runs"), from the running jail's delivery record: the build it
// runs, and, when this machine's good build has moved since the jail booted, that the next fresh
// launch, once this jail stops, runs that one.
func (o *Options) noteAttachForkBuilds(handed map[string]HandedFork) {
	bins := make([]string, 0, len(handed))
	for bin := range handed {
		bins = append(bins, bin)
	}
	sort.Strings(bins)
	out := o.pr(o.Stderr)
	for _, bin := range bins {
		h := handed[bin]
		if h.PrebuiltURL != "" && h.Key != "" {
			// A PACK-TREE PROGRAM FROM ITS PREBUILT: the fresh launch's line again (BG-D10).
			out.printf("%s", richtext.Escape(PrebuiltLine(bin, h.PrebuiltPack, h.PrebuiltWhy, h.PrebuiltSHA256, h.PrebuiltURL)))
			continue
		}
		if h.Checkout != "" && h.Key != "" {
			// A PACK-TREE PROGRAM FROM THE USER'S CHECKOUT: the build the fresh launch made or reused.
			out.printf("%s", richtext.Escape(CheckoutLine(bin, h.Checkout, "the build at tree digest "+
				shortDigest(h.CheckoutDigest)+" this jail's launch made; an edit since is built at the next fresh launch")))
			continue
		}
		if h.Fork == "" {
			continue // a plain fork's program: its pin, in the fork block above, is what it runs
		}
		// The handed key is the record's; the line names the fork as every line does (Fork.Label): an
		// upstream build as the fork's upstream.
		label := "fork " + h.Fork
		if series, ok := strings.CutSuffix(h.Fork, packload.UpstreamKeySuffix); ok {
			label = "fork " + series + " (upstream)"
		}
		if h.Key == "" {
			out.printf("[yellow]this jail has no %s from %s: %s[/yellow]", bin, richtext.Escape(label), richtext.Escape(h.Reason))
			continue
		}
		runs := WithPatches(packsrc.ListEntry{Commit: h.Commit, Tag: h.Tag}.Label(), h.Patches)
		line := "this jail runs " + label + " at " + runs
		if rec, err := patchedPacksStore().LoadCheckRecord(h.Fork); err == nil && rec.Good != nil && rec.Good.Entry != h.Key {
			line += "; " + WithGood(GoodBuildLabel(rec.Good), rec.Good) + " is built, and the " +
				"next fresh launch, once this jail stops, runs it"
		}
		out.printf("[dim]%s[/dim]", richtext.Escape(line))
	}
}
