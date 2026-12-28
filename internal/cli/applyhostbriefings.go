package cli

// applyhostbriefings.go is the `yolo host apply` call site for the `briefing` kind, which yolo now
// GENERATES WHOLESALE at every notch (maintainer ruling 2026-08-04, roadmap.md §6a).
//
// It is the one host kind whose call site is PACK-SET-WIDE rather than per-pack, and that is a
// consequence of the ruling rather than a style choice: a destination's content is the union of
// every contributing pack's prose, so a per-pack write would have to append (which is what made
// the old first apply duplicate prose — finding F3) or overwrite (which would silently drop
// every pack but the last).
//
// The order below is load-bearing:
//
//  0. MOVE — a local pack an earlier yolo migrated into its ROOT AGENTS.md has that file moved
//     to briefing/local.md, because a root AGENTS.md is no longer read as pack prose
//     (docs/reference/pack-system.md#local-pack-briefing-move). A refused move STOPS the kind here: composing without it
//     would regenerate every destination without the user's own instructions.
//  1. ADOPT — ask which destinations hold prose yolo cannot prove it wrote, and CONFIRM. The
//     first apply that takes over a hand-written ~/.claude/CLAUDE.md is a one-way door, so it
//     rides the same warn-and-confirm gate confirmHostLosses established, with the same
//     fail-closed-on-nil-stdin contract.
//  2. MIGRATE — MOVE that prose into the local pack's briefing/local.md, so it still reaches
//     every agent. Archive is the fallback, never the first answer (§6a as amended).
//  3. RENDER — compose and write.
//  4. RETIRE — archive a destination yolo composed that no active pack contributes to any more,
//     so dropping the last contributing pack does not leave an orphan.
//
// Steps 0, 1 and 2 must not run in observe: a dry run writes nothing, so there is nothing to
// confirm, and the moves are reported as `would move` instead.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// hostBriefingManifestPath is where the briefing ownership record lives — its OWN file, beside
// the skills/files one under the state dir.
//
// Separate, not shared, and the reason is a defect the shared version produced immediately: a
// composed destination's owner is a pseudo-owner (entrypoint's HostBriefingOwner) because the
// file belongs to the pack SET, while droppedPackOrphans reads every owner in the skills record
// as a PACK NAME and archives the paths of any owner absent from `packs`. So every briefing yolo
// composed was retired as a dropped pack's output on the very next apply. Two questions, two key
// spaces, two files.
func hostBriefingManifestPath(home string) string {
	// Delegated, not re-spelled: the run pipeline reads this same record to keep a jail from
	// prepending a briefing yolo composed (entrypoint.GeneratedHostBriefings), and a gate that
	// consults a different file from the one the writer writes is a gate that never fires.
	return entrypoint.HostBriefingManifestPath(home)
}

// localPackBriefingPath is where an adopted destination's prose MOVES to: the conventional local
// pack's own briefing file, entrypoint.LocalPackBriefingRel (briefing/local.md).
//
// Not the pack's root AGENTS.md, where it went before: that basename is the repository's own
// instructions and is never read as pack prose (docs/reference/pack-system.md#briefing-p1), so prose migrated
// there would stop reaching every agent on the apply that promised it would keep reaching them.
func localPackBriefingPath(home string) string {
	dir := localPackDirUnder(home)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, filepath.FromSlash(entrypoint.LocalPackBriefingRel))
}

// localPackDirUnder is the conventional local pack's directory, resolved under `home`.
//
// Derived from the home this apply is rendering into, not from paths.LocalPackDir(), and that
// distinction is load-bearing: paths.LocalPackDir() reads $HOME, so a test (or any caller
// rendering into a home it was handed) would migrate the user's prose into their REAL config
// dir. GlobalStorageUnder exists for exactly this reason and this follows it.
func localPackDirUnder(home string) string {
	// The same "beside config.jsonc" convention paths.LocalPackDir encodes, resolved under an
	// explicit home. Spelled through paths' own constants so the two cannot drift.
	rel, err := filepath.Rel(paths.Home(), paths.LocalPackDir())
	if err != nil || rel == "" || rel == "." {
		return ""
	}
	return filepath.Join(home, rel)
}

// applyHostBriefings runs the steps above for the whole pack set and returns an rc contribution.
//
// `loaded` is the ACTIVE set (post-ResolveDestinations, so a zero-ceremony pack already declares
// its destinations); `candidates` adds every pack yolo ships, because a dropped pack's
// destination must still be visited. `active` names the packs whose destinations are legitimate,
// and `complete` says every pack the config NAMES resolved this run — without which the retire
// pass would read an unreachable fetched pack as a dropped one (see HostBriefingRequest).
//
// `reload` re-resolves the pack set, and is called after a confirmed migration and after a
// written local-pack move — at most once each. The migration creates the conventional local
// pack, which is included by convention rather than by config — so the set resolved before it
// ran cannot contain it, and the render would otherwise drop the user's just-migrated prose for
// exactly one apply. The move is the same problem one step earlier: the set was resolved while
// the local pack's prose sat in a file no reader reads, so its broadcast is not in that set. nil
// means "no reload available", which is correct for the no-packs-configured caller and fails
// safe everywhere else (the pre-migration set is still rendered).
//
// `delivery` is the `describes` gate's census (hostDelivery), computed over `loaded` by the
// caller, which names the same answer in its notch line. A reload keeps it: the packs a reload
// finds again are the ones it was taken over, and the one a migration creates (the local pack,
// holding the user's own prose) is answered per kind (entrypoint.HostDelivery).
func applyHostBriefings(pr richtext.Printer, out io.Writer, stdin io.Reader,
	loaded, candidates []*packload.Pack, active map[string]bool, complete bool,
	home, stamp string, write bool, reload func() []*packload.Pack,
	delivery entrypoint.HostDelivery, survey *hostApplySurvey) int {
	manPath := hostBriefingManifestPath(home)
	man, err := hostskills.LoadManifest(manPath)
	if err != nil {
		// A record yolo cannot read proves nothing, and here that fails CLOSED in the useful
		// direction: every existing destination reads as the user's, so nothing is regenerated
		// without a confirmation. Report it — a silent degradation would make the adoption
		// prompt reappear on a home the user already opted in.
		pr.Printf("  [yellow]⚠ briefing: %v — treating every existing briefing as yours[/yellow]", err)
	}
	// The user scope's repo_instructions replacement joins the user block after agents_md_extra
	// (IF-D13): `yolo host apply` writes a real home every workspace shares, so a workspace layer's
	// value is never delivered here, and one that cannot be read is said, not fatal.
	extra, extraErr := hostBriefingExtra()
	if extraErr != nil {
		pr.Printf("  [yellow]⚠ briefing: %v[/yellow]", extraErr)
	}
	// The workspace the apply runs from may set its own repo_instructions; this path never reads it.
	if ws, err := os.Getwd(); err == nil {
		mode, with := config.RepoInstructionsUser()
		if line := workspaceRepoInstructionsIgnoredLine(ws, mode, with); line != "" {
			pr.Printf("  [yellow]⚠ briefing: %s[/yellow]", richtext.Escape(line))
		}
	}
	req := entrypoint.HostBriefingRequest{
		Manifest: man,
		// The kind's own bucket (V3) — see hostArchiveRoot. A retired briefing used to be
		// archived under `archive/skills`, which is a directory naming a different kind.
		ArchiveRoot:       hostArchiveRoot(string(packdecl.KindBriefing)),
		Stamp:             stamp,
		LocalPackBriefing: localPackBriefingPath(home),
		PackSetComplete:   complete,
		Provenance:        config.BriefingProvenanceUser(),
		// THE HOST NOTCH'S BASE (docs/plans/notch-convergence.md item 26): the confinement header
		// that tells a host agent it is on the real machine, opening yolo's block as a jail's
		// BriefingContent does. The USER-SCOPE agents_md_extra is user prose, in the user block
		// ahead of it (docs/reference/agent-briefings.md#what-a-composed-briefing-contains, BD-D8).
		Base:  jailcontent.HostBriefingBase(paths.IsMacOS),
		Extra: extra,
		// The `describes` gate's census (BB-D69), the one the notch line above was printed from.
		Delivery: delivery,
	}

	rc := 0
	// reresolve swaps in a freshly resolved pack set (see `reload`), keeping the old one when no
	// reload is available or it finds nothing.
	reresolve := func() {
		if reload == nil {
			return
		}
		if fresh := reload(); len(fresh) > 0 {
			loaded = fresh
			candidates = append(fresh, embeddedPacksForPrune()...)
			for _, p := range fresh {
				active[p.Name] = true
			}
		}
	}

	// 0. MOVE the local pack's root AGENTS.md, BEFORE anything reads the pack set: the adoption
	// comparison and the render both compose the local pack, and until the move it composes
	// nothing (a root AGENTS.md is never read, docs/reference/pack-system.md#briefing-p1).
	mv, mverr := entrypoint.MoveLegacyLocalPackBriefing(localPackDirUnder(home), !write)
	if mv != nil {
		// tierLoss: the user's own prose moves between files, which is the migration's class
		// and must stay itemized. A refusal is recorded as changing nothing, for the survey's
		// reason (a launch gate must not stop on a condition applying cannot fix); its own
		// red line below is what reports it.
		survey.note(tierLoss, string(packdecl.KindBriefing), mv.Surface, mv.Path,
			mv.WouldChange && mverr == nil)
		if mverr == nil {
			pr.Printf("  [yellow]%-20s %s[/yellow]", mv.Surface, mv.Action)
		}
	}
	if mverr != nil {
		// STOP the kind. The local pack's prose is unreadable where it is, so composing now
		// would regenerate every destination WITHOUT it, and the retire pass would archive a
		// destination the local pack was the only contributor to — the loss the move exists to
		// prevent, performed by the same apply.
		pr.Printf("  [red]briefing   refused[/red] — %v", mverr)
		pr.Printf("  [dim]No briefing destination was composed or retired. Resolve the two " +
			"files and re-run `yolo host apply`.[/dim]")
		return 1
	}
	// REPORT every declared briefing source that delivers nothing
	// (docs/reference/pack-system.md#briefing-p4): absent, a directory, blank, escaping, or a reserved basename. The declaration
	// delivers nothing from that file — nothing else is read in its place (P4) — and the author
	// hears it here as the jail launch says it, rather than finding a destination short of prose.
	// At warning severity, like the launch: the rest of the pack set still composes.
	reportBriefingSourceProblems(pr, loaded)
	if mv != nil {
		if !write {
			// NOT A PROMPT, BUT NOT PREVIEWABLE EITHER: what the --assert composes after the move
			// (and whether it then asks to adopt a destination) is unknown here. The move itself asks
			// nothing at any posture, so the launch gate performs it in its write pass rather than
			// holding the render back for it (JHL-D1).
			// The preview cannot compose what the move would make readable without making the
			// move, and a preview composed WITHOUT it would report every destination the local
			// pack feeds as losing the user's prose, or as an orphan to retire. Say so rather
			// than print that.
			pr.Printf("  [dim]briefing destinations are not previewed: they are composed after " +
				"that move, which a dry run does not make.[/dim]")
			// THE ADOPTIONS AFTER THE MOVE ARE UNKNOWN HERE, so the write may ask one: a pending decision keeps a
			// terminal launch on the visible apply and an off-terminal one from a buffered write that cannot ask.
			survey.noteDecision("the legacy local-pack briefing move may ask to adopt a briefing destination")
			return rc
		}
		// The local pack's prose is readable now; re-resolve so its broadcast is in the set.
		reresolve()
	}

	adoptions := entrypoint.HostBriefingAdoptionsFor(loaded, home, req)
	if len(adoptions) > 0 {
		if !write {
			// A QUESTION THE --assert WILL ASK — see the skills adoption's twin.
			survey.noteDecision(fmt.Sprintf("%d briefing %s would have your own prose moved "+
				"into your local pack", len(adoptions), plural(len(adoptions), "destination", "destinations")))
			// OBSERVE reports the adoption and the migration WITHOUT prompting — which is how
			// the user learns what the write would take over before any prompt exists.
			reportBriefingAdoptions(pr, adoptions, req.LocalPackBriefing)
			mres, _ := entrypoint.MigrateHostBriefings(adoptions, req, true)
			for _, r := range mres {
				// tierLoss: a MIGRATION moves the user's own prose out of the destination
				// they wrote it in and into the local pack. That is §4.4's adoption class,
				// and the tier is what keeps it itemized once the run facts compress.
				survey.note(tierLoss, string(packdecl.KindBriefing), r.Surface, r.Path, r.WouldChange)
				pr.Printf("  [yellow]%-20s %s[/yellow]  [dim]%s[/dim]", r.Surface, r.Action, r.Path)
			}
		} else if survey.LaunchDeclinesAdoptions() {
			// THE LAUNCH'S OFF-TERMINAL WRITE declines this adoption without asking (JHL-D1): a question
			// put through its buffer would be one nobody sees. The briefing kind alone is left unrendered.
			for _, a := range adoptions {
				survey.noteSkippedAdoption(a.Path)
			}
			return rc
		} else if !confirmBriefingAdoption(pr, out, stdin, adoptions, req.LocalPackBriefing) {
			// Declining is a legitimate answer and leaves the destinations alone — including
			// the render, since composing over prose the user just declined to migrate is the
			// data loss the gate exists to prevent. The rc is unchanged for the reason
			// confirmDroppedPackRetire's decline path gives: nothing the user asked for
			// failed, and a permanent non-zero would make every scripted apply after any
			// hand-edit look broken.
			pr.Printf("[bold yellow]not adopted — %d briefing destination(s) still hold your "+
				"own prose, and none was regenerated.[/bold yellow]", len(adoptions))
			pr.Printf("[dim]Re-run and answer `y`, or move the prose into %s yourself (yolo "+
				"composes it back into every destination from there). Nothing was moved or "+
				"written.[/dim]", req.LocalPackBriefing)
			// A DECLINE IS A SKIP, NAMED (JHL-D1): the launch reports these paths and the resume.
			for _, a := range adoptions {
				survey.noteSkippedAdoption(a.Path)
			}
			return rc
		} else {
			mres, merr := entrypoint.MigrateHostBriefings(adoptions, req, false)
			for _, r := range mres {
				pr.Printf("  [cyan]%-20s[/cyan] %s  [dim]%s[/dim]", r.Surface, r.Action, r.Path)
			}
			if merr != nil {
				pr.Printf("  [red]briefing   migrate failed[/red] — %v", merr)
				return 1
			}
			// The migration just created the local pack, so re-resolve before composing (see
			// `reload`). Only on the CONFIRMED path: the observe and decline branches wrote
			// nothing, so there is no new pack to find.
			reresolve()
		}
	}

	// The composition the render below writes — same packs, same request, the record not yet
	// touched by it — read for what became of each destination's `after` file, which the render's
	// results do not carry (reportBriefingOverlays).
	composedDests, cerr := entrypoint.ComposeHostBriefingBatch(loaded, home, req)
	if cerr != nil {
		pr.Printf("  [red]briefing   refused[/red] — %v", cerr)
		return 1
	}
	bres, berr := entrypoint.RenderHostBriefingBatch(composedDests, req, !write)
	written := map[string]entrypoint.HostRenderResult{}
	for _, r := range bres {
		// The broken-link rule's report half, as for a config surface (apply.go): a blocker
		// stated once by its group, attributed to the packs that DECLARE this destination.
		if r.BrokenLink != nil {
			survey.noteBrokenLink(briefingDestinationPacks(loaded, home, r.Path), *r.BrokenLink)
			continue
		}
		written[r.Path] = r
		survey.note(tierRun, string(packdecl.KindBriefing), r.Surface, r.Path, r.WouldChange)
		// A settled destination is DETAIL (§4.5): the verdict counts briefing destinations,
		// and a reader who wants each one by name asks for it. A destination that WOULD
		// change still prints — reportDestination is the one place that rule lives.
		reportDestination(pr, tierRun, r.WouldChange,
			"  [cyan]%-20s[/cyan] %s  [dim]%s[/dim]", r.Surface, r.Action, r.Path)
	}
	reportBriefingOverlays(pr, composedDests, written, home)
	if berr != nil {
		pr.Printf("  [red]briefing   refused[/red] — %v", berr)
		rc = 1
	}

	// Retire an ORPHANED destination: one yolo composed that no active pack contributes to any
	// more. Unconfirmed, unlike the skills/files retire, because every byte being moved is a
	// byte yolo wrote — there is no user content in a wholesale-composed file to ask about.
	pres, perr := entrypoint.PruneHostBriefings(candidates, active, home, req, !write)
	for _, r := range pres {
		// tierRun, not tierLoss: a retired destination is WHOLESALE yolo-owned content
		// (§6a), so archiving it takes nothing of the user's — their prose is in the local
		// pack, which does not stop existing when a pack is dropped.
		survey.note(tierRun, string(packdecl.KindBriefing), r.Surface, r.Path, r.WouldChange)
		reportDestination(pr, tierRun, r.WouldChange,
			"  [yellow]%-20s %s[/yellow]  [dim]%s[/dim]", r.Surface, r.Action, r.Path)
	}
	if perr != nil {
		pr.Printf("  [red]briefing prune refused[/red] — %v", perr)
		rc = 1
	}

	// Persist the record only after a real write, for applyHostSkills' reason: saving in
	// observe would record compositions that never happened, manufacturing exactly the stale
	// record the adoption gate is built to survive.
	if write {
		if err := man.Save(manPath); err != nil {
			pr.Printf("  [yellow]⚠ briefing: could not save the ownership record: %v[/yellow]", err)
			pr.Printf("  [dim]  (the briefings were written; the next apply will treat them as " +
				"yours and ask before regenerating)[/dim]")
		}
	}
	return rc
}

// reportBriefingOverlays says what became of each destination's `after: "host:<path>"` file
// (DP-B26), from the composition the render wrote; written holds the render's result per
// destination it did not refuse.
//
// THREE OUTCOMES REACH THE REPORT, each at its own tier:
//
//   - PREPENDED: one line naming the file, printed with the destination's own line when it would
//     change and under --verbose once settled — the same rule reportDestination applies to the
//     destination, since the file is part of what changed.
//   - NOT READ BECAUSE IT IS yolo's OUTPUT: detail only. Every shipped agent pack's `after` names
//     its own `into`, so this is every home on every run, and it changes nothing.
//   - UNREAD: a yellow warning on every run, in a jail launch's wording
//     (internal/cli/run's noteUnreadHostSource): the file is the user's, it is not reaching the
//     agent, and the remedy is theirs. A warning and never a refusal, as at a launch.
//
// An absent file says nothing, for the launch's reason: that is the user not having written one.
func reportBriefingOverlays(pr richtext.Printer, dests []entrypoint.HostBriefingDestination,
	written map[string]entrypoint.HostRenderResult, home string) {
	for _, d := range dests {
		ov := d.Overlay
		dest := prettyHomePath(home, d.Path)
		src := prettyHomePath(home, ov.Source)
		switch ov.Outcome {
		case entrypoint.OverlayPrepended:
			r, ok := written[d.Path]
			if !ok {
				continue // refused under the broken-link rule: nothing opens with anything
			}
			reportDestination(pr, tierRun, r.WouldChange,
				"  [cyan]%-20s[/cyan] %s opens with your %s  [dim](after: \"host:%s\")[/dim]",
				"briefing/after", richtext.Escape(dest), richtext.Escape(src), richtext.Escape(d.After))
		case entrypoint.OverlayYoloOutput:
			// ov.Why is escaped like every other value here: it can name another destination by
			// its path, and a pack may spell one with brackets.
			detail(pr, "  [dim]%-20s %s: after: \"host:%s\" is not read — %s, and yolo never "+
				"reads its own output back in[/dim]", "briefing/after", richtext.Escape(dest),
				richtext.Escape(d.After), richtext.Escape(ov.Why))
		case entrypoint.OverlayUnread:
			subject := "the host briefing " + src
			if ov.Source != d.Path {
				subject += " for " + dest
			}
			line := "Warning: " + subject + " was not read: " + ov.Unread.Why + ". " + dest +
				" is composed without it."
			if ov.Unread.Remedy != "" {
				line += " " + ov.Unread.Remedy + "."
			}
			pr.Printf("  [yellow]%s[/yellow]", richtext.Escape(line))
		}
	}
}

// withheldBriefing is one briefing source the host composer leaves out of every destination
// because its governor `describes` a kind of its pack's own that the host does not deliver
// (entrypoint.HostWithheldKinds over hostDelivery's census, docs/design/boundary-broker.md
// BB-D69): the pack, the pack-relative file, and those kinds. A skills tree withheld the same way
// (agent-briefings.md BD-D3) is one too, its rel the tree's directory with a trailing slash.
type withheldBriefing struct {
	pack  string
	rel   string
	kinds []packdecl.Kind
}

// withheldBriefings is every briefing source of the resolved pack set that the host notch
// withholds, in pack order and then by file, each pack once. It is a fact about the NOTCH and
// the pack, true in every home that selects the pack, so the apply states it once in its notch
// line (printNotchFacts) rather than per destination. Governance reads each pack's original
// declaration, so a ResolveDestinations clone names its own files once. delivery is the census the
// composer withholds by (HostBriefingRequest.Delivery), so this names exactly what it leaves out.
func withheldBriefings(loaded []*packload.Pack, delivery entrypoint.HostDelivery) []withheldBriefing {
	var out []withheldBriefing
	seen := map[string]bool{}
	for _, p := range loaded {
		if p == nil || seen[p.Name] {
			continue
		}
		seen[p.Name] = true
		sources, _ := p.GovernedSources(packdecl.KindBriefing)
		for _, s := range sources {
			if kinds := entrypoint.HostWithheldKinds(delivery, p.Name, s); len(kinds) > 0 {
				out = append(out, withheldBriefing{pack: p.Name, rel: s.Rel, kinds: kinds})
			}
		}
		// A skills tree is withheld by the same census (hostskills.ComposeHostSkillsFor,
		// agent-briefings.md BD-D3), and named the same way, as its directory.
		trees, _ := p.GovernedSources(packdecl.KindSkills)
		for _, s := range trees {
			if kinds := entrypoint.HostWithheldKinds(delivery, p.Name, s); len(kinds) > 0 {
				out = append(out, withheldBriefing{pack: p.Name, rel: s.Rel + "/", kinds: kinds})
			}
		}
	}
	return out
}

// withheldBriefingFact is the notch line's one sentence for ws, "" for none:
// "github: briefing/gh.md describes intercept, which does not apply at the host — it reaches
// agents in a jail". Unmarked text; the caller escapes it.
func withheldBriefingFact(ws []withheldBriefing) string {
	if len(ws) == 0 {
		return ""
	}
	clauses := make([]string, len(ws))
	nkinds := 0
	for i, w := range ws {
		names := make([]string, len(w.kinds))
		for j, k := range w.kinds {
			names[j] = string(k)
		}
		nkinds += len(names)
		clauses[i] = w.pack + ": " + w.rel + " describes " + strings.Join(names, ", ")
	}
	return strings.Join(clauses, "; ") + ", which " +
		plural(nkinds, "does not apply", "do not apply") + " at the host — " +
		plural(len(ws), "it reaches", "they reach") + " agents in a jail"
}

// reportBriefingSourceProblems prints each pack's briefing governance problems once per pack.
// Governance reads the pack's ORIGINAL declaration, so a ResolveDestinations clone reports its own
// declarations, never the synthesized borrower copies twice.
func reportBriefingSourceProblems(pr richtext.Printer, packs []*packload.Pack) {
	seen := map[string]bool{}
	for _, p := range packs {
		if p == nil || seen[p.Name] {
			continue
		}
		seen[p.Name] = true
		_, probs := p.GovernedSources(packdecl.KindBriefing)
		for _, prob := range probs {
			pr.Printf("  [yellow]⚠ briefing: %s[/yellow]", prob)
		}
	}
}

// reportBriefingAdoptions names every destination about to become yolo-owned and what becomes of
// the prose in it. Shared by the observe path and the prompt so the preview and the confirmation
// say the same thing.
func reportBriefingAdoptions(pr richtext.Printer, adoptions []entrypoint.HostBriefingAdoption,
	localPack string) {
	pr.Printf("[bold yellow]⚠ yolo GENERATES these briefing files wholesale, and each one " +
		"currently holds prose yolo did not write:[/bold yellow]")
	for _, a := range adoptions {
		pr.Printf("  [cyan]%s[/cyan] [dim](will be composed from: %s)[/dim]",
			a.Path, joinPacks(a.Packs))
	}
	if localPack == "" {
		pr.Printf("[dim]Your prose is ARCHIVED before each file is regenerated — nothing is " +
			"deleted, but nothing composes it back either (no local pack location could be " +
			"resolved).[/dim]")
		return
	}
	pr.Printf("[dim]Your prose MOVES into %s — the conventional local pack, which yolo "+
		"composes back into EVERY briefing destination. So your instructions keep reaching "+
		"your agents; they just arrive through your packs from now on. Editing a destination "+
		"by hand will not survive the next apply — edit the local pack instead.[/dim]", localPack)
	if len(adoptions) > 1 {
		// THE UNION CAVEAT, warned about rather than resolved. Prose has no name to dedup on,
		// so several agents' briefings landing in one file is left for the user to edit. The
		// file carries no per-section marker — the local pack is composed into every agent's
		// briefing, where one would read as a label on the user's own rules — so THIS report,
		// which lists the destinations in merge order, is where provenance lives.
		pr.Printf("[yellow]  ⚠ %d destinations merge into that ONE file, one section each, in "+
			"the order listed above. If your agents shared rules you will have near-duplicate "+
			"sections — yolo does not dedup them or guess which to drop.[/yellow]",
			len(adoptions))
	}
}

// confirmBriefingAdoption is the one-way door for wholesale briefing ownership. Returns true to
// proceed.
//
// It shares confirmHostLosses' three properties, and for the same reasons:
//
//   - ONLY WHEN SOMETHING IS ACTUALLY AT STAKE. The caller reaches here only with at least one
//     destination holding prose yolo cannot prove it wrote — an absent file, an identical one,
//     or one yolo composed before never prompts. A confirmation that fires every run is one
//     people learn to answer blind.
//   - OBSERVE NEVER REACHES HERE. A dry run writes nothing, so it reports the same destinations
//     as `would move` lines instead.
//   - FAIL-CLOSED on stdin. promptYesNo reads a nil or EOF stdin as NO, so a scripted
//     `yolo host apply --assert` aborts rather than silently taking ownership of the user's file.
func confirmBriefingAdoption(pr richtext.Printer, out io.Writer, stdin io.Reader,
	adoptions []entrypoint.HostBriefingAdoption, localPack string) bool {
	reportBriefingAdoptions(pr, adoptions, localPack)
	verb := "Move your prose into the local pack and let yolo generate"
	if localPack == "" {
		verb = "Archive your prose and let yolo generate"
	}
	return promptYesNo(out, stdin, "  "+verb+" these files? [y/N] ")
}

// joinPacks renders a destination's contributing packs for a report line.
func joinPacks(packs []string) string {
	if len(packs) == 0 {
		return "(none)"
	}
	out := packs[0]
	for _, p := range packs[1:] {
		out += ", " + p
	}
	return out
}
