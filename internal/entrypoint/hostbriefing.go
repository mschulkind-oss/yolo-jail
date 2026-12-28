package entrypoint

// hostbriefing.go is the host-target BRIEFING render: yolo COMPOSES the destination file
// outright, exactly as the jail does.
//
// Maintainer ruling, 2026-08-04: *"I want to claim briefings as fully generated and controlled.
// If there's something on the host already at apply, we archive it. This is the convention, and
// I will adapt my packs. If you want host instructions, it's like skills, make a pack."*
//
// WHAT THIS REPLACED, AND WHY IT IS THE SIMPLIFICATION. This file used to maintain a
// per-pack DELIMITED MANAGED BLOCK (`<!-- yolo:pack-briefing begin (<pack>) -->`) inside the
// user's own file, with a parser that fail-closed on a crossed or unterminated marker. The
// block existed to solve "source and destination are the same file, so an append grows without
// bound and a wholesale write eats the user's prose" — a framing that ACCEPTED the premise the
// ruling rejects: that a briefing file is jointly owned. Once yolo owns it outright the problem
// does not exist, and one mechanism (wholesale composition) replaces two.
//
// The decisions this encodes:
//   - COMPOSED, in pack order, with the SAME section spacing the jail emits
//     (jailcontent.ComposePackBriefings), and the same `<!-- from pack: NAME -->` label when the
//     user's `briefing_provenance` turns it on — off by default. One file per destination,
//     however many packs contribute to it, so the destination's content is a function of the
//     pack SET rather than of which pack was rendered last.
//   - THE USER'S PROSE MOVES, it is not archived away (§6a, amended). A hand-written
//     destination is migrated into ~/.config/yolo-jail/local/briefing/local.md, where the LOCAL
//     PACK composes it back into every destination — so the migration is behavior-PRESERVING
//     rather than merely non-destructive. Archiving is the FALLBACK for prose that cannot be
//     moved. See MigrateHostBriefings. A local pack an earlier yolo migrated into its root
//     AGENTS.md — no longer read as pack prose (docs/reference/pack-system.md#local-pack-briefing-move) — is moved to that
//     same file first; see MoveLegacyLocalPackBriefing.
//   - A FIRST APPLY THAT ADOPTS A DESTINATION IS CONFIRMED. Taking wholesale ownership of a
//     file the user wrote is a one-way door, and the CLI's confirmHostLosses gate is where it
//     is opened. This package reports what WOULD be adopted (HostBriefingAdoptions) and never
//     decides.
//   - RETIREMENT LEAVES NO ORPHAN. When the last pack contributing to a destination is
//     dropped, yolo no longer owns that file, so PruneHostBriefings archives it rather than
//     leaving a generated file behind with nobody to regenerate it.
//   - THE BASE IS THE HOST NOTCH'S OWN (docs/plans/notch-convergence.md item 26): every
//     destination opens with jailcontent.HostBriefingBase — BriefingContent at the host notch,
//     which is the confinement header alone (the REAL machine, nothing disposable, autonomy off)
//     — then the user-scope agents_md_extra, then the packs' prose, assembled by the one
//     per-destination composer the jail uses (jailcontent.ComposeBriefingSections). The rest of
//     the jail's body describes a launch (/workspace, no sudo, the shims, the loopholes), and at
//     the host there is no launch to describe, so it is not there. Because the base is never
//     empty, yolo owns every destination a selected pack declares, prose or none — the §6a
//     ruling's "fully generated and controlled", which is also what tells a host agent where it
//     is.
//   - `after: "host:<path>"` IS HONORED WHERE IT NAMES THE USER'S FILE (DP-B26, under OQ-HC1's
//     "host parity with the same handling"): the file opens the destination above a `---`, as a
//     jail launch prepends it (jailcontent.PrependHostBriefing). It is NOT read when it names
//     yolo's own output — a destination this composition writes (every shipped agent pack's
//     `after` names its own `into`) or one the briefing record says yolo composed, by its path or
//     as the same file through a link — because yolo never reads its output back in as input (S3,
//     GeneratedHostBriefings). And it is never OPENED when it cannot be read as a file
//     (UnreadHostSource): a dangling link, a FIFO, a directory. See hostBriefingOverlay.
//   - PROSE ABOUT A KIND THE HOST DOES NOT DELIVER IS WITHHELD (docs/design/boundary-broker.md
//     BB-D69). A briefing contribution may declare `describes`, the kinds of its own pack's
//     contributions its prose is about, and a source whose governor names one the host does not
//     deliver for that pack (HostDelivery, which the apply builds per contribution from its notch
//     line's own outcome) is left out of every destination: the github pack's briefing/gh.md
//     explains the jail's `gh` forwarder, which a real home does not have. The jail composes it as
//     before. See HostDeliveredBriefing.

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

// HostBriefingRequest carries what a host briefing render needs beyond the packs: the ownership
// record and the archive, both owned by the caller (the CLI owns path layout; this package stays
// pointed at whatever dirs it is given so tests can use temps). Same shape and same reason as
// HostFilesRequest.
type HostBriefingRequest struct {
	// Manifest records which destinations yolo composed, so a later apply can tell its own
	// output from a file the user wrote. Required for the adoption gate to mean anything:
	// without it EVERY destination reads as the user's, which is safe (nothing is adopted
	// without a confirmation) but means yolo can never regenerate its own file unprompted.
	Manifest *hostskills.Manifest
	// ArchiveRoot is where prose that cannot be MOVED is archived, and where a retired
	// destination goes.
	ArchiveRoot hostskills.ArchiveRoot
	// Stamp names the archive generation, so one apply groups its moves together.
	Stamp string
	// LocalPackBriefing is the absolute path of the local pack's own briefing file
	// (paths.LocalPackDir()/briefing/local.md, LocalPackBriefingRel) — where a pre-existing
	// destination's prose MOVES to. Empty disables the move and falls back to archiving, which
	// is what a caller with no resolvable local pack location should do rather than guess one.
	//
	// Under briefing/, never the pack root: a root AGENTS.md is the repository's own
	// instructions and is never read as pack prose (docs/reference/pack-system.md#briefing-p1), so prose
	// migrated there would stop reaching every agent on the very apply that promised it would.
	LocalPackBriefing string
	// PackSetComplete asserts that every pack the config NAMES resolved this run. Only then
	// can PruneHostBriefings conclude that a destination has no contributor left.
	//
	// It is the briefing analogue of pruneDroppedPackOutput keying on `configured` rather than
	// `active`, and it exists because a fetched pack with an unreachable remote resolves to
	// NOTHING: its prose vanishes from the composition, so an owned destination it was the sole
	// contributor to looks orphaned the first time the user is offline. Under the old delimited
	// block that mistake self-healed for free (the block re-rendered from prose inside the
	// pack); a WHOLESALE destination archived on a bad guess costs the user a trip to the state
	// dir, so the threshold has to match the sharper one.
	//
	// FALSE IS THE FAIL-CLOSED ZERO VALUE: a caller that does not answer retires nothing.
	PackSetComplete bool
	// Provenance labels each pack's section with `<!-- from pack: NAME -->` — the user's
	// `briefing_provenance` (config.BriefingProvenanceUser). FALSE IS THE DEFAULT, and a caller
	// that does not answer composes unlabelled, which is what the jail notch does by default too.
	Provenance bool
	// Base is the host notch's base body, which opens yolo's block: jailcontent.HostBriefingBase.
	// Empty composes the packs' prose alone, and a destination with no prose then holds nothing
	// yolo would write — the shape before the base existed, which no production caller asks for.
	Base string
	// Extra is the USER-SCOPE agents_md_extra, which the user block holds after the `after` file
	// and ahead of the non-shipped packs' prose (docs/reference/agent-briefings.md#what-a-composed-briefing-contains, BD-D8). The CLI
	// resolves it, for Provenance's reason: a workspace config is agent-editable, and what it says
	// must not reach a file in the real home.
	Extra string
	// Delivery is the `describes` gate's input (HostDelivery, docs/design/boundary-broker.md
	// BB-D69): per pack, the kinds of its own contributions some host verb delivers. The apply
	// passes the census its notch line is printed from, so prose about a pack's loophole or env is
	// withheld exactly where that line says the contribution does not apply. nil gives every pack
	// the per-kind answer (HostDelivery.Delivers), which is all a caller with no census knows.
	Delivery HostDelivery
}

// HostBriefingDestination is one composed destination: where it goes and which packs contribute.
type HostBriefingDestination struct {
	// Agent is the destination's agent audience: the `agent` of the first slot a selected pack
	// exposes at this path. "" when anonymous. Producers evaluate for this audience.
	Agent string
	// Path is the absolute path in the user's home.
	Path string
	// Packs names the contributing packs in composition order — config order, since that is
	// the order the caller's pack list arrives in and the order the jail composes.
	Packs []string
	// Content is the composed file, in two blocks (jailcontent.ComposeBriefingFile): the user's
	// `after` file when Overlay prepended it, Extra and the non-shipped packs' prose, then a `---`,
	// the base and the shipped packs' prose. It is "" only when the base is empty AND no
	// contributing pack ships prose (in which case yolo owns nothing here and the destination is
	// left alone or retired, and no `after` file is read) — which the host apply never asks for,
	// since its base (HostBriefingRequest.Base) is never empty.
	Content string
	// After is the home-relative path the destination's `after: "host:<path>"` names, "" when none
	// does: the FIRST contribution at this path carrying one, in pack order. A borrower's
	// synthesized copy (packload.ResolveDestinations) carries no `after`, so it never hides the
	// declaring pack's.
	After string
	// Overlay is what became of the After file.
	Overlay HostBriefingOverlay
}

// HostBriefingOverlayOutcome is what a composition did with a destination's `after` file.
type HostBriefingOverlayOutcome string

const (
	// OverlayNone: the destination declares no `after: "host:…"`, or the file is absent — the user
	// has not written one, the normal state, and nothing to say.
	OverlayNone HostBriefingOverlayOutcome = ""
	// OverlayPrepended: the file opens the destination, above a `---`.
	OverlayPrepended HostBriefingOverlayOutcome = "prepended"
	// OverlayYoloOutput: not read, because the file is yolo's own output (S3). Every shipped agent
	// pack reaches this, its `after` naming its own `into`.
	OverlayYoloOutput HostBriefingOverlayOutcome = "yolo's output"
	// OverlayUnread: the file is there and cannot be read as one; the destination is composed
	// without it.
	OverlayUnread HostBriefingOverlayOutcome = "unread"
)

// HostBriefingOverlay is one destination's `after` file and what became of it, for the report.
type HostBriefingOverlay struct {
	// Source is the absolute path the `after` names, "" when the destination names none.
	Source string
	// Outcome is what the composition did with it.
	Outcome HostBriefingOverlayOutcome
	// Why says, for OverlayYoloOutput, which output of yolo's the file is, as a clause.
	Why string
	// Unread, for OverlayUnread, is why the file was not read.
	Unread *HostSourceSkip
}

// HostBriefingAdoption is a destination yolo is about to take ownership of that holds prose it
// did not write. It is what the CLI's confirmation gate names, and what MigrateHostBriefings
// acts on once confirmed.
type HostBriefingAdoption struct {
	// Path is the destination whose existing content is at stake.
	Path string
	// Existing is the file's current content, verbatim — the prose that must survive the
	// adoption, by being moved or (fallback) archived.
	Existing string
	// Packs names the packs that will own the destination afterwards, for the report.
	Packs []string
}

// ComposeHostBriefings resolves every briefing destination the given packs name into its
// composed content, in pack order.
//
// It is a PURE function of the pack set — no filesystem writes, no ownership questions — because
// three callers need the same answer for different reasons: the render writes it, the adoption
// gate compares it against what is there, and the prune needs to know which destinations still
// have an owner. Computing it three times from three loops is how the two notches came to
// disagree about `from` in the first place.
//
// ONE SECTION PER PACK PER DESTINATION, not one per contribution
// (docs/reference/pack-system.md#briefing-directory). A pack reaches one destination through several contributions — its own `{into}`
// declarations and the synthesized `{into, from}` copies ResolveDestinations made of its borrowers
// — and the files those carry are gathered, deduplicated, sorted byte-wise by pack-relative path
// and appended as ONE section under ONE label. That is the order and the contiguity the jail
// produces from the same governance predicate (run.packBriefingProses → ComposePackBriefings), so
// one pack set composes to identical bytes at both notches. Appending per contribution interleaved
// a pack's files by `contributes` order and labelled each.
//
// The union caveat lives here: several packs naming ONE destination is the `briefing` kind's
// CombineConcat footprint, so their sections are concatenated in pack order — each under a
// provenance label when `provenance` is on. No dedup-by-similarity is attempted — prose has no
// name, so "these two sections say the same thing" is a judgement yolo would get wrong.
//
// base is the notch's base body (HostBriefingRequest.Base), and every destination's Content opens
// with it: the file a destination holds is the base followed by its packs' sections, assembled by
// the one composer both notches use (jailcontent.ComposeBriefingSections) — with the user's own
// `after` file above it where one is honored (hostBriefingOverlay).
//
// It composes with NO ownership record, so a file only the record knows as yolo's is not
// recognised as such. The apply asks ComposeHostBriefingsFor, which carries the record; every
// production reader in this file composes through that one function's body, so the adoption gate,
// the render and the prune compose the same bytes.
func ComposeHostBriefings(packs []*packload.Pack, homeDir, base string, provenance bool) []HostBriefingDestination {
	dests, _ := composeHostBriefings(packs, homeDir, base, "", provenance, nil, nil)
	return dests
}

// ComposeHostBriefingsFor is the composition RenderHostBriefings writes for req: its base, its
// provenance label and its ownership record, which decides whether an `after` file is yolo's own
// output. The CLI reads it for the report lines naming each destination's `after` file. A producer
// error yields no destinations here: callers that must refuse use ComposeHostBriefingBatch.
func ComposeHostBriefingsFor(packs []*packload.Pack, homeDir string, req HostBriefingRequest) []HostBriefingDestination {
	dests, _ := ComposeHostBriefingBatch(packs, homeDir, req)
	return dests
}

// composeHostBriefings is the one body every host composition runs. man is the briefing ownership
// record, nil for none; delivery is the `describes` gate's input (HostBriefingRequest.Delivery).
// A producer that fails, or a pack whose producers do not register, is an error: the composition
// is then nil, never a partial set.
func composeHostBriefings(packs []*packload.Pack, homeDir, base, extra string, provenance bool,
	man *hostskills.Manifest, delivery HostDelivery) ([]HostBriefingDestination, error) {
	var order []string
	byPath := map[string]*HostBriefingDestination{}
	sections := map[string][]jailcontent.BriefingSection{}
	// agentOf is the first slot's audience per destination, fixed before any producer runs.
	agentOf := map[string]string{}
	for _, p := range packs {
		if p == nil {
			continue
		}
		for _, s := range p.Decl.Slots() {
			if s.EffectiveAccepts() != packdecl.AcceptsBriefing || s.Into == "" {
				continue
			}
			path := filepath.Join(homeDir, filepath.FromSlash(s.Into))
			if _, seen := agentOf[path]; !seen {
				agentOf[path] = s.Agent
			}
		}
	}
	var sessions []luahook.BriefingSession
	defer func() {
		for _, s := range sessions {
			s.Close()
		}
	}()
	for _, p := range packs {
		if p == nil {
			continue
		}
		// One producer session per pack: its derive.lua registrations run once for the composition.
		sess, err := packload.NewBriefingSession(p)
		if err != nil {
			return nil, fmt.Errorf("pack %s: %w (run yolo pack lint)", p.Name, err)
		}
		// This pack's contributions to each destination, grouped, in first-appearance order.
		var paths []string
		carried := map[string][]packload.GovernedSource{}
		after := map[string]string{}
		// owner marks the destinations this pack OWNS: every one it reaches, except one it
		// reaches only to deliver files the `describes` gate withheld (withheldBorrowing).
		owner := map[string]bool{}
		for _, s := range p.Decl.Slots() {
			if s.EffectiveAccepts() != packdecl.AcceptsBriefing || s.Into == "" {
				continue
			}
			path := filepath.Join(homeDir, filepath.FromSlash(s.Into))
			if _, seen := carried[path]; !seen {
				paths = append(paths, path)
				carried[path] = nil
			}
			if rel := hostAfterPath(s.After); rel != "" && after[path] == "" {
				after[path] = rel
			}
			owner[path] = true
		}
		for _, c := range p.Decl.Contributions() {
			if c.Kind != packdecl.KindBriefing || c.Agent != "" || c.Into == "" {
				continue
			}
			path := filepath.Join(homeDir, filepath.FromSlash(c.Into))
			if _, seen := carried[path]; !seen {
				paths = append(paths, path)
				carried[path] = nil
			}
			if rel := hostAfterPath(c.After); rel != "" && after[path] == "" {
				after[path] = rel
			}
			// A DESTINATION (`agent` set) carries nothing (P5); a content contribution carries
			// the files it governs, matched back to its governor by source key — less every one
			// whose governor describes a kind the host does not deliver (HostDeliveredBriefing).
			sources, _ := p.GovernedBriefingFor(c)
			kept := HostDeliveredBriefing(delivery, p.Name, sources)
			if !withheldBorrowing(c, sources, kept) {
				owner[path] = true
			}
			for i := range kept {
				if !kept[i].Virtual {
					continue
				}
				text, err := hostProduceBriefing(sess, c, p.Name, agentOf[path], path)
				if err != nil {
					return nil, err
				}
				kept[i].Text = text
			}
			carried[path] = append(carried[path], kept...)
		}
		for _, path := range paths {
			if !owner[path] {
				// Every file this pack routes here is withheld, and the destination is one the
				// pack only BORROWED: it contributes nothing here, so it is no owner either, and
				// the report names the destination by the packs whose prose it holds.
				continue
			}
			d, seen := byPath[path]
			if !seen {
				d = &HostBriefingDestination{Path: path, Agent: agentOf[path]}
				byPath[path] = d
				order = append(order, path)
			}
			if d.After == "" {
				d.After = after[path]
			}
			// The destination is recorded even for a pack that ships no prose, because that
			// pack is still an OWNER: the shipped agent packs declare `briefing` to name the
			// file their agent reads, and the content comes from the user's own packs merging
			// into it. Dropping them from Packs would make a destination with content look
			// ownerless the moment the content pack was the only one listed. Once per pack.
			d.Packs = append(d.Packs, p.Name)
			prose := packload.JoinBriefingSources(sortedUniqueSources(carried[path]))
			if prose == "" {
				continue
			}
			sections[path] = append(sections[path], jailcontent.BriefingSection{Pack: p.Name, Text: prose, Shipped: p.Official})
		}
	}
	out := make([]HostBriefingDestination, 0, len(order))
	for _, path := range order {
		d := byPath[path]
		// THE SAME TWO BLOCKS IN THE SAME ORDER as a jail (docs/reference/agent-briefings.md#what-a-composed-briefing-contains, BD-D8,
		// BD-D11): the user's `after` file, agents_md_extra and non-shipped packs' prose, a `---`,
		// then the host header and the shipped packs' pointers.
		parts := jailcontent.BriefingParts{Extra: extra, Base: base, Sections: sections[path], Provenance: provenance}
		d.Content = jailcontent.ComposeBriefingFile(parts)
		if d.Content != "" && d.After != "" {
			parts.HostFile, d.Overlay = hostBriefingOverlay(d, homeDir, byPath, man)
			d.Content = jailcontent.ComposeBriefingFile(parts)
		}
		out = append(out, *d)
	}
	return out, nil
}

// hostProduceBriefing runs one declared producer for one destination on the host. The host has no
// broker, so every declared access source is projected as not running, with no remotes or repos.
// The output is right-trimmed. A failure is attributed to the pack and names yolo pack lint.
func hostProduceBriefing(sess luahook.BriefingSession, c packdecl.Contribution, pack, agent, path string) (string, error) {
	if sess == nil {
		return "", fmt.Errorf("pack %s: briefing producer %q for %s has no registered derive.lua (run yolo pack lint)",
			pack, c.Derive, path)
	}
	facts := make(map[string]luahook.BriefingAccess, len(c.Reads.Access))
	for _, r := range c.Reads.Access {
		facts[r.Access] = luahook.BriefingAccess{WhyNot: "on the host, the agent uses your own login"}
	}
	ctx, err := packload.BriefingCtxFor(c, "host", agent, facts)
	if err != nil {
		return "", fmt.Errorf("pack %s: %w (run yolo pack lint)", pack, err)
	}
	out, err := sess.Eval(c.Derive, ctx)
	if err != nil {
		return "", fmt.Errorf("pack %s: %w (run yolo pack lint)", pack, err)
	}
	return strings.TrimRight(out, " \t\r\n"), nil
}

// HostDelivery is, per pack name, the kinds of that pack's OWN contributions some host verb
// delivers: `yolo host apply` renders one, or `yolo host --` delivers one at launch. A kind is in
// a pack's set when at least one of the pack's contributions of it is delivered. It is what a
// briefing's `describes` is gated on at the host (docs/design/boundary-broker.md BB-D69).
//
// PER CONTRIBUTION, because four at-launch kinds have a shape the host delivers nowhere (a
// loophole with no doorway, a service with no admitted host half, an env pointer at a daemon only
// a jail serves, an adapter only such a service answers: render's hostAtLaunch says which), so
// whether "this pack's loophole" applies at the host is a question about the pack's contribution,
// not about the kind. The apply builds it from its notch line's own per-contribution outcome
// (cli's hostDelivery over hostNotchOutcomeOf), so that line and the withheld briefing are one
// answer. This package cannot build it: the outcome reads the launch's admission check and
// doorway composition, which live above it.
//
// A pack the map does not name gets the census's PER-KIND answer instead (render.HostDelivers):
// a kind with no host-delivered shape at all is withheld, and an at-launch kind counts as
// delivered. That is every pack of a nil map (ComposeHostBriefings, and `yolo pack lint`, which
// takes no config), and a pack the apply's census did not see (the local pack a migration creates
// mid-apply).
type HostDelivery map[string]map[packdecl.Kind]bool

// Delivers reports whether the host notch delivers kind k of pack's own contributions (see
// HostDelivery for the per-kind answer a pack the map does not name gets).
func (d HostDelivery) Delivers(pack string, k packdecl.Kind) bool {
	if kinds, surveyed := d[pack]; surveyed {
		return kinds[k]
	}
	return render.HostDelivers(render.HostFields(), k)
}

// HostDeliveredBriefing is the subset of pack's governed briefing sources the HOST notch
// delivers: every source but one whose governor `describes` a kind the host does not deliver for
// that pack (HostWithheldKinds, docs/design/boundary-broker.md BB-D69). The order is kept.
//
// The jail composer does not ask it (run.packBriefingProses): a jail delivers every kind a
// shipped pack describes, so the gate is the host's alone, and the cross-notch parity gate
// (run.TestJailAndHostComposeTheSameBriefing) holds for every pack set that declares none.
func HostDeliveredBriefing(d HostDelivery, pack string, sources []packload.GovernedSource) []packload.GovernedSource {
	out := make([]packload.GovernedSource, 0, len(sources))
	for _, s := range sources {
		if len(HostWithheldKinds(d, pack, s)) == 0 {
			out = append(out, s)
		}
	}
	return out
}

// HostWithheldKinds is the kinds a briefing source's governor describes
// (packdecl.Contribution.Describes) that the host notch does not deliver for pack (d.Delivers),
// each once, in declaration order; nil when the host delivers the source. The composer withholds
// a source this names anything for, and the apply's notch line and `yolo pack lint` name the kinds
// it returns.
func HostWithheldKinds(d HostDelivery, pack string, s packload.GovernedSource) []packdecl.Kind {
	var out []packdecl.Kind
	for _, k := range s.By.Describes {
		if !d.Delivers(pack, k) && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// HostWithholdsBorrowing reports whether pack p reaches c's destination at the host ONLY to
// deliver files the `describes` gate withholds (withheldBorrowing): p then contributes nothing
// there and owns nothing there. The composer decides ownership by it, and the apply's destinations
// report asks it before saying a pack's prose merges into, or reaches, a destination.
func HostWithholdsBorrowing(d HostDelivery, p *packload.Pack, c packdecl.Contribution) bool {
	sources, _ := p.GovernedBriefingFor(c)
	return withheldBorrowing(c, sources, HostDeliveredBriefing(d, p.Name, sources))
}

// withheldBorrowing reports whether contribution c reaches its destination ONLY to deliver files
// the `describes` gate withheld, through a destination the pack did not declare: every one of its
// sources withheld, and each one's governor naming no `into` of its own, which is how a copy
// packload.ResolveDestinations synthesized for a broadcast or an addressed contribution looks.
// Such a pack contributes nothing to that destination at the host, so it is not one of the
// destination's owners (HostBriefingDestination.Packs): the github pack, borrowing claude's
// ~/.claude/CLAUDE.md for briefing/gh.md alone, leaves that file claude's.
//
// Every other contribution keeps its pack an owner, as it was before the gate: a destination
// (`agent` set), one with a source the host delivers, one with no source at all (an absent `from`
// is reported, not unowned), and content naming its own `into`, whose pack declared that path.
func withheldBorrowing(c packdecl.Contribution, sources, kept []packload.GovernedSource) bool {
	if c.Agent != "" || len(sources) == 0 || len(kept) > 0 {
		return false
	}
	for _, s := range sources {
		if s.By.Into != "" {
			return false
		}
	}
	return true
}

// hostAfterPath is the home-relative path an `after` names, "" for anything but a non-empty
// `"host:<path>"` — the only form the field has (run.briefingHostOverlay reads it the same way).
func hostAfterPath(after string) string {
	rel, ok := strings.CutPrefix(after, "host:")
	if !ok {
		return ""
	}
	return rel
}

// hostBriefingOverlay prepends d's `after` file to its composed content where that file is the
// user's, and says what it did — the host half of DP-B26.
//
// THE SKIP RULE (S3: yolo never reads its own output back in as input), in its order:
//
//  1. A DESTINATION IN THIS COMPOSITION — d's own path, which is what every shipped agent pack's
//     `after` names, or another pack's. That file is about to hold this composition, and a
//     hand-written one there is the adoption gate's to move into the local pack, which composes it
//     back in; prepending it as well would deliver the user's prose twice.
//  2. A FILE THE BRIEFING RECORD LISTS AS yolo's (HostBriefingOwner) — a destination an earlier
//     apply composed for a pack no longer selected. Its content is packs' prose, not the user's.
//  3. EITHER OF THOSE UNDER ANOTHER NAME — the same file, through a symlink or a hard link
//     (sameFileAsYoloOutput). A dotfiles manager links one canonical file to where each tool reads
//     it, so `~/.foo/AGENTS.md -> ~/AGENTS.md` with `after: "host:AGENTS.md"` names this
//     destination by a path no comparison of paths matches. The render writes through the link,
//     so read as the user's the file was yolo's previous output, prepended to itself on every
//     apply: it grew without bound, and the launch gate saw a change on every start.
//
// Then the file is asked about before it is opened (UnreadHostSource): a dangling link, anything
// but a regular file — a FIFO would stall the apply until something wrote into it — or a read
// error leaves the destination composed without it, reported as unread. An absent file is the
// user not having written one, and says nothing.
//
// What it returns is the file's text, "" when it is not read: it opens the destination's user
// block (jailcontent.ComposeBriefingFile), as a jail's `after` file does, so one `after` file reads
// the same at both notches.
func hostBriefingOverlay(d *HostBriefingDestination, homeDir string,
	composed map[string]*HostBriefingDestination, man *hostskills.Manifest) (string, HostBriefingOverlay) {
	src := filepath.Join(homeDir, filepath.FromSlash(d.After))
	ov := HostBriefingOverlay{Source: src}
	if _, ok := composed[src]; ok {
		ov.Outcome, ov.Why = OverlayYoloOutput, "it is a briefing destination this apply composes"
		if src == d.Path {
			ov.Why = "it is this destination, which this apply composes"
		}
		return "", ov
	}
	if man != nil {
		if owner, ok := man.Owner(src); ok && owner == HostBriefingOwner {
			ov.Outcome, ov.Why = OverlayYoloOutput, "an earlier apply composed it"
			return "", ov
		}
	}
	if why, ok := sameFileAsYoloOutput(src, d.Path, homeDir, composed, man); ok {
		ov.Outcome, ov.Why = OverlayYoloOutput, why
		return "", ov
	}
	if skip := UnreadHostSource(src); skip != nil {
		ov.Outcome, ov.Unread = OverlayUnread, skip
		return "", ov
	}
	text, err := jailcontent.ReadHostBriefing(src)
	switch {
	case err != nil:
		ov.Outcome, ov.Unread = OverlayUnread, &HostSourceSkip{Why: "it could not be read (" + err.Error() + ")"}
	case strings.TrimSpace(text) != "":
		ov.Outcome = OverlayPrepended
	}
	return text, ov
}

// sameFileAsYoloOutput reports whether src is, by file identity, one of yolo's briefing outputs: a
// destination in this composition (dest is the one being composed) or a file the briefing record
// lists as HostBriefingOwner's. why is the clause the report prints.
//
// os.Stat follows links and never opens the file, so a FIFO cannot stall it; anything it cannot
// stat — absent, or a link to nowhere — is not identified here and falls to UnreadHostSource. A
// candidate not yet on disk (the first apply) is no file src can be. Visited in sorted order, so a
// file that is two outputs at once is always reported as the same one.
func sameFileAsYoloOutput(src, dest, homeDir string, composed map[string]*HostBriefingDestination,
	man *hostskills.Manifest) (why string, ok bool) {
	info, err := os.Stat(src)
	if err != nil {
		return "", false
	}
	same := func(p string) bool {
		other, err := os.Stat(p)
		return err == nil && os.SameFile(info, other)
	}
	paths := make([]string, 0, len(composed))
	for p := range composed {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if !same(p) {
			continue
		}
		if p == dest {
			return "it is the same file as this destination, which this apply composes", true
		}
		return "it is the same file as " + homeDisplayPath(homeDir, p) +
			", a briefing destination this apply composes", true
	}
	if man == nil {
		return "", false
	}
	var recorded []string
	for p, owner := range man.Entries {
		if owner == HostBriefingOwner {
			recorded = append(recorded, p)
		}
	}
	sort.Strings(recorded)
	for _, p := range recorded {
		if same(p) {
			return "it is the same file as " + homeDisplayPath(homeDir, p) +
				", which an earlier apply composed", true
		}
	}
	return "", false
}

// homeDisplayPath is p as `~/<rel>` when it lies under homeDir, else p — for a clause naming a file.
func homeDisplayPath(homeDir, p string) string {
	if rel, ok := strings.CutPrefix(p, homeDir+string(filepath.Separator)); ok {
		return "~/" + filepath.ToSlash(rel)
	}
	return p
}

// sortedUniqueSources is one pack's sources for one destination, deduplicated by pack-relative
// path (two contributions reaching one destination may carry the same file) and sorted byte-wise
// by it — the governance predicate's own order, so the section matches the jail's.
func sortedUniqueSources(in []packload.GovernedSource) []packload.GovernedSource {
	seen := map[string]bool{}
	out := make([]packload.GovernedSource, 0, len(in))
	for _, s := range in {
		if seen[s.Rel] {
			continue
		}
		seen[s.Rel] = true
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out
}

// HostBriefingAdoptions returns the destinations this pack set would take over that currently
// hold content yolo cannot prove it wrote — the input to the CLI's one-way-door confirmation.
//
// OWNERSHIP IS PROVED FROM THE RECORD, never inferred from the content. A destination yolo has
// composed before is its own to regenerate; one it has not is the user's until they say
// otherwise. That asymmetry is the whole gate: without it the first apply into a home with a
// hand-written ~/.claude/CLAUDE.md would silently replace it.
//
// An IDENTICAL file is not an adoption. A user who already moved their prose into a pack (or who
// re-runs an apply after a state-dir prune) loses nothing, and prompting there would train them
// to answer blind — the same property confirmHostLosses' docstring insists on.
//
// `provenance` must be the value the render will use: an identical file is recognised by comparing
// it against the composition, and a label the render would add makes an identical file look
// different. `delivery` likewise (HostBriefingRequest.Delivery): a gate composing with another
// answer would compare the file against bytes the render does not write, and ask to adopt one
// already identical to the render's.
func HostBriefingAdoptions(packs []*packload.Pack, homeDir string,
	man *hostskills.Manifest, base string, provenance bool, delivery HostDelivery) []HostBriefingAdoption {
	return HostBriefingAdoptionsFor(packs, homeDir, HostBriefingRequest{Manifest: man, Base: base,
		Provenance: provenance, Delivery: delivery})
}

// HostBriefingAdoptionsFor is HostBriefingAdoptions over the request the render writes from, its
// agents_md_extra included, so the gate compares a file against the bytes the render will write.
func HostBriefingAdoptionsFor(packs []*packload.Pack, homeDir string, req HostBriefingRequest) []HostBriefingAdoption {
	man := req.Manifest
	var out []HostBriefingAdoption
	// man composes as well as gates: it decides whether an `after` file is yolo's own output, so
	// the comparison below is against the bytes the render will write.
	for _, d := range ComposeHostBriefingsFor(packs, homeDir, req) {
		if d.Content == "" {
			continue // nothing would be written, so nothing would be adopted
		}
		existing, err := readHostBriefingFile(d.Path)
		if err != nil || existing == "" || existing == d.Content {
			continue
		}
		if man != nil {
			if owner, recorded := man.Owner(d.Path); recorded && owner == HostBriefingOwner {
				continue // yolo's own previous composition — regenerating it is not an adoption
			}
		}
		out = append(out, HostBriefingAdoption{Path: d.Path, Existing: existing, Packs: d.Packs})
	}
	return out
}

// HostBriefingOwner is the name recorded as the owner of a composed destination.
//
// A single pseudo-owner rather than a contributing pack's name, because a destination is owned
// by the pack SET: `~/.claude/CLAUDE.md` composed from claude + two content packs belongs to no
// one of them, and recording whichever happened to be first would make dropping that pack read
// as "the file is now the user's" while the other two still compose into it. The record answers
// "did yolo write this?", which is the only question the adoption gate and the prune ask.
//
// That is also exactly why the briefing record is a SEPARATE FILE from the skills/files one
// (HostBriefingRequest.Manifest is its own manifest — see the CLI's
// hostBriefingManifestPath). Sharing it looked economical and was wrong within one test run:
// droppedPackOrphans reads every owner in that record as a PACK NAME and archives the paths of
// any owner missing from `packs`, so a pseudo-owner no config can ever name made every composed
// briefing look like a dropped pack's output. Two records answering two different questions with
// two different key spaces cannot make that mistake.
const HostBriefingOwner = "yolo/briefing"

// HostBriefingManifestPath is where the briefing ownership record lives — its OWN file under
// the state dir, beside the skills/files one.
//
// It is spelled HERE, not at the one caller that used to own it, because two notches now ask
// the record the same question and must ask the same FILE. `yolo host apply` writes it
// (internal/cli's applyHostBriefings); the run pipeline reads it, to keep a jail from
// prepending a destination yolo composed — see GeneratedHostBriefings. Two spellings of one
// path is how a gate comes to consult a record nobody writes.
func HostBriefingManifestPath(home string) string {
	return filepath.Join(paths.GlobalStorageUnder(home), "host-briefing-manifest.json")
}

// GeneratedHostBriefings is the set of briefing destinations under home that yolo composed
// ITSELF, as absolute paths — what a caller must not read back in as the user's own prose.
//
// THIS IS THE BRIEFING HALF OF S3, the defect packSkillTargets records for skills: "since
// `yolo host apply` composes those directories, the jail was reading yolo's generated output
// back in as the user's tree". A `briefing` contribution's `after: "host:<path>"` names the
// very path RenderHostBriefings composes, so on any machine where the host notch has run, the
// jail prepended every pack's prose and then composed the same packs again — measured
// 2026-08-31 in a real jail: ~/.claude/CLAUDE.md carried each pack section twice.
//
// OWNERSHIP IS PROVED FROM THE RECORD, never inferred from the content, for the reason
// HostBriefingAdoptions states it: a file that merely LOOKS composed (it has provenance
// headers because the user pasted them) is still the user's.
//
// It FAILS OPEN — an unreadable or absent record yields an empty set, so every destination
// reads as the user's and is prepended as before. That is the opposite posture from the
// adoption gate, and deliberately: there, proving nothing must not overwrite the user's file;
// here, proving nothing must not DROP the user's instructions from their jail. Duplicated
// prose is a cost; silently missing prose is a broken agent.
func GeneratedHostBriefings(home string) map[string]bool {
	man, err := hostskills.LoadManifest(HostBriefingManifestPath(home))
	if err != nil || man == nil {
		return nil
	}
	out := map[string]bool{}
	for dest, owner := range man.Entries {
		if owner == HostBriefingOwner {
			out[dest] = true
		}
	}
	return out
}

// MigrateHostBriefings moves each adopted destination's prose into the local pack's briefing
// file (HostBriefingRequest.LocalPackBriefing), so the user's instructions keep reaching their
// agents — through the layer model instead of a loose file. Returns one result per adoption.
//
// MOVE, NOT ARCHIVE (§6a as amended). Archiving is safe but it is not a MIGRATION: the prose
// ends up in a timestamped directory nothing reads, and getting it back is manual. Moving it
// into the pack yolo already composes means the same instructions reach the same agents on the
// very next apply. Archiving stays the FALLBACK — for prose that cannot be moved (no local-pack
// location, an unwritable config dir) — so nothing is ever deleted whichever path runs.
//
// The union caveat is at its sharpest here and is handled by ADMITTING it rather than resolving
// it: several agents' briefings merging into one local briefing file are concatenated in
// destination order, and the caller lists that order and warns that it happened (the file itself
// carries no marker; see appendToLocalPackBriefing). Prose has no name to dedup on, so leaving the editing to the user is the
// honest outcome.
//
// observe computes and writes nothing, which is why the caller can preview a migration it has
// not confirmed.
func MigrateHostBriefings(adoptions []HostBriefingAdoption, req HostBriefingRequest,
	observe bool) ([]HostRenderResult, error) {
	var out []HostRenderResult
	for _, a := range adoptions {
		res := HostRenderResult{Surface: "briefing/migrate", Path: a.Path}
		if req.LocalPackBriefing == "" {
			// No local pack location: fall back to the archive, which loses nothing but does
			// not preserve behavior. Named as the fallback so the difference is visible.
			res.Action, res.WouldChange = hostBriefingArchiveAction(a.Path, req, observe,
				"archived (no local pack to move it into)")
			out = append(out, res)
			continue
		}
		if observe {
			res.Action, res.WouldChange = "would move your prose into "+req.LocalPackBriefing, true
			out = append(out, res)
			continue
		}
		if err := appendToLocalPackBriefing(req.LocalPackBriefing, a); err != nil {
			// A failed move must not silently become a wholesale overwrite of the user's file
			// on the render that follows. Archive instead — the fallback exists for exactly
			// this — and report both halves so the user knows which one ran.
			res.Action, res.WouldChange = hostBriefingArchiveAction(a.Path, req, observe,
				fmt.Sprintf("archived (could not move it into the local pack: %v)", err))
			out = append(out, res)
			continue
		}
		res.Action, res.WouldChange = "moved your prose into "+req.LocalPackBriefing, true
		out = append(out, res)
	}
	return out, nil
}

// hostBriefingArchiveAction archives a path and returns the action line, or a refusal —
// together with the change predicate for it (HostRenderResult.WouldChange).
//
// The predicate is returned rather than derived from the string by the caller, so a new
// wording here cannot silently reclassify itself: only the refusal changes nothing.
func hostBriefingArchiveAction(path string, req HostBriefingRequest, observe bool,
	label string) (string, bool) {
	if observe {
		return "would archive your prose", true
	}
	at, err := hostskills.Archive(req.ArchiveRoot, req.Stamp, "briefing", path)
	if err != nil {
		return "refused: could not archive your existing prose: " + err.Error(), false
	}
	return label + " → " + at, true
}

// appendToLocalPackBriefing appends one adopted destination's prose to the local pack's
// briefing file (LocalPackBriefingRel), as the user wrote it, separated from what is already
// there by one blank line — the same spacing jailcontent.ComposePackBriefings puts between
// composed pack sections.
//
// APPEND, not overwrite: a user migrating three agents' briefings in one apply, or migrating a
// second agent months later, must not have the first one replaced.
//
// NO PROVENANCE MARKER, deliberately. The file is the user's own, and the local pack composes it
// into every agent's briefing, so a comment naming the file each section came from would reach
// the agent too — the same annotation `briefing_provenance` stopped emitting by default, because
// labelled, the user's every-repository rules read to an agent as someone else's
// (config.BriefingProvenance). The apply REPORT is where provenance lives: it names each adopted
// destination at the moment of migration.
func appendToLocalPackBriefing(dest string, a HostBriefingAdoption) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	existing, err := readHostBriefingFile(dest)
	if err != nil {
		return err
	}
	section := strings.TrimRight(a.Existing, " \t\r\n") + "\n"
	merged := section
	if strings.TrimSpace(existing) != "" {
		merged = strings.TrimRight(existing, "\n") + "\n\n" + section
	}
	return WriteStringInPlace(dest, merged, 0o644)
}

// LocalPackBriefingRel is the ONE file, relative to the local pack's root, that yolo writes the
// user's migrated prose into — both the adoption migration (MigrateHostBriefings) and the move
// of an older local pack's root AGENTS.md (MoveLegacyLocalPackBriefing). One name for both, so
// the two can never race each other into two files whose join order the user did not choose.
//
// Under briefing/, the only conventional prose source (docs/reference/pack-system.md#briefing-directory), and
// deliberately NOT named AGENTS.md: that basename is refused inside briefing/ (OQ-PB2), so a
// move keeping the old name would turn the user's prose into a launch refusal.
const LocalPackBriefingRel = packdecl.DefaultBriefingDir + "/local.md"

// LegacyLocalPackBriefingRel is where an earlier yolo migrated the user's prose: the local
// pack's ROOT AGENTS.md, which is no longer read as pack prose (P1).
const LegacyLocalPackBriefingRel = "AGENTS.md"

// MoveLegacyLocalPackBriefing moves the local pack's root AGENTS.md — the file an earlier yolo
// migrated the user's prose into — to LocalPackBriefingRel, so it reaches every agent again
// (docs/reference/pack-system.md#local-pack-briefing-move). yolo chose that location, so yolo moves it; a third-party
// pack's AGENTS.md is its author's to move, and nothing here touches one.
//
// Returns nil, nil when there is nothing to move. Otherwise one result naming both files, and a
// non-nil error when the move is REFUSED — in which case the caller must stop the briefing
// render before it composes: the local pack's prose is unreadable where it is, so composing now
// would regenerate every destination WITHOUT the user's own instructions, and a retire pass
// would archive a destination the local pack was the only contributor to.
//
// The cases, each chosen so that nothing of the user's is ever lost or chosen between:
//
//   - ABSENT, a directory, or a dangling symlink: nothing to move. None of them ever delivered
//     prose (the old reader was os.ReadFile), so there is nothing to restore.
//   - THE TARGET EXISTS: refused, naming both files. Which text wins — or how the two merge — is
//     the user's decision, not a guess of ours. The one exception is the SAME file under both
//     names, which is what an interrupted move below leaves; finishing it chooses nothing.
//   - A SYMLINK to a file: refused, naming both files. Renaming it one directory deeper would
//     silently break a relative link, and rewriting the user's link is not ours to do.
//   - Otherwise it MOVES, without clobbering: os.Link fails on an existing target where
//     os.Rename would overwrite it, so a file created between the check and the move is still
//     never replaced.
//
// It does NOT rewrite the local pack's pack.json — and it REFUSES while that pack.json still names
// the legacy file in a briefing `from`. Such a declaration is refused at launch anyway (packdecl's
// reserved-basename refusal), but here it is worse than refused: governance never reads the
// reserved `from`, so the moved briefing/local.md would be named by NOBODY and become the implicit
// broadcast — prose the user routed to one agent (`agents`, `into`) composed into every agent's
// briefing, by the apply that moved it. The refusal names the one-line edit that makes the move
// delivery-preserving; the user's declarations stay theirs to write. `yolo host apply` no longer
// reaches it: that `from` is a manifest problem, and since NS-D14 its resolver refuses the local
// pack before the briefing kind runs (docs/reference/pack-system.md). The
// refusal stays as this function's own guard, since nothing in its signature says a resolver ran
// first.
//
// observe writes nothing and reports what the move would do — including the refusal.
func MoveLegacyLocalPackBriefing(localPackDir string, observe bool) (*HostRenderResult, error) {
	if localPackDir == "" {
		return nil, nil
	}
	legacy := filepath.Join(localPackDir, filepath.FromSlash(LegacyLocalPackBriefingRel))
	target := filepath.Join(localPackDir, filepath.FromSlash(LocalPackBriefingRel))
	lfi, err := os.Lstat(legacy)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return moveRefused(legacy, target, fmt.Sprintf("could not inspect %s: %v", legacy, err))
	}
	res := &HostRenderResult{Surface: "briefing/local-pack", Path: legacy}
	switch {
	case lfi.IsDir():
		return nil, nil
	case lfi.Mode()&os.ModeSymlink != 0:
		fi, serr := os.Stat(legacy)
		if serr != nil || fi.IsDir() {
			return nil, nil // dangling, or a link to a directory: it never delivered prose
		}
		return moveRefused(legacy, target, fmt.Sprintf(
			"%s is a symlink; yolo does not move or rewrite your link. Point a link at %s "+
				"yourself (or move the file there) and remove %s", legacy, target, legacy))
	case !lfi.Mode().IsRegular():
		return nil, nil
	}
	if why := legacyFromDeclaration(localPackDir); why != "" {
		return moveRefused(legacy, target, why)
	}
	if tfi, terr := os.Lstat(target); terr == nil {
		if os.SameFile(lfi, tfi) {
			// An interrupted move: both names are one file. Finishing it loses nothing.
			if observe {
				res.Action, res.WouldChange = "would finish moving "+legacy+" → "+target, true
				return res, nil
			}
			if rerr := os.Remove(legacy); rerr != nil {
				return moveRefused(legacy, target, fmt.Sprintf("could not remove %s: %v",
					legacy, rerr))
			}
			res.Action, res.WouldChange = "finished moving "+legacy+" → "+target, true
			return res, nil
		}
		return moveTargetTaken(legacy, target)
	} else if !os.IsNotExist(terr) {
		return moveRefused(legacy, target, fmt.Sprintf("could not inspect %s: %v", target, terr))
	}
	if observe {
		res.Action, res.WouldChange = "would move "+legacy+" → "+target+
			" (a root AGENTS.md is no longer read as pack prose)", true
		return res, nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return moveRefused(legacy, target, fmt.Sprintf("could not create %s: %v",
			filepath.Dir(target), err))
	}
	if lerr := os.Link(legacy, target); lerr != nil {
		if os.IsExist(lerr) {
			return moveTargetTaken(legacy, target)
		}
		// A filesystem without hard links: the Lstat above is the no-clobber check.
		if rerr := os.Rename(legacy, target); rerr != nil {
			return moveRefused(legacy, target, fmt.Sprintf("could not move it: %v", rerr))
		}
	} else if rerr := os.Remove(legacy); rerr != nil {
		// Both names now hold the same file, which the next apply finishes (the SameFile case).
		return moveRefused(legacy, target, fmt.Sprintf("moved, but could not remove %s: %v",
			legacy, rerr))
	}
	res.Action, res.WouldChange = "moved "+legacy+" → "+target+
		" (a root AGENTS.md is no longer read as pack prose)", true
	return res, nil
}

// legacyFromDeclaration is the refusal text for a local pack.json (or pack.toml) whose briefing CONTENT
// contribution names the legacy root file in `from`, or "" when none does (or there is no readable
// pack.json — a manifest-less local pack broadcasts its briefing/ either way, so the move
// preserves its delivery exactly).
//
// Parsed loosely, not through packdecl.Decode: the declaration this looks for is one packdecl
// refuses, and the question is only "does the user's file still point at the old name?".
func legacyFromDeclaration(localPackDir string) string {
	if why := legacyFromTOMLDeclaration(localPackDir); why != "" {
		return why
	}
	manifest := filepath.Join(localPackDir, packdecl.ManifestName)
	data, err := os.ReadFile(manifest)
	if err != nil {
		return ""
	}
	var m struct {
		Contributes []struct {
			Kind   string   `json:"kind"`
			From   string   `json:"from"`
			Agent  string   `json:"agent"`
			Into   string   `json:"into"`
			Agents []string `json:"agents"`
		} `json:"contributes"`
	}
	if json.Unmarshal(data, &m) != nil {
		return ""
	}
	for i, c := range m.Contributes {
		if c.Kind != string(packdecl.KindBriefing) || c.Agent != "" || c.From == "" ||
			path.Clean(c.From) != LegacyLocalPackBriefingRel {
			continue
		}
		return fmt.Sprintf("%s: its briefing entry %d reads from %q. yolo no longer reads a "+
			"top-level AGENTS.md in a pack, so moving the file now would send it to every agent "+
			"instead of the ones that entry names. Change that `from` to %q, then run "+
			"`yolo host apply` again.",
			manifest, i+1, c.From, LocalPackBriefingRel)
	}
	return ""
}

// legacyFromTOMLDeclaration is legacyFromDeclaration for a local pack.toml, whose briefing
// contributions are its `[[briefing]]` tables, read as loosely and for the same reason.
func legacyFromTOMLDeclaration(localPackDir string) string {
	manifest := filepath.Join(localPackDir, packdecl.ManifestTOMLName)
	data, err := os.ReadFile(manifest)
	if err != nil {
		return ""
	}
	doc, err := configdoc.Parse(data, configdoc.TOML)
	if err != nil {
		return ""
	}
	root, _ := jsonx.Plain(doc.Values).(map[string]any)
	groups, _ := root["briefing"].([]any)
	for i, g := range groups {
		c, _ := g.(map[string]any)
		from, _ := c["from"].(string)
		agent, _ := c["agent"].(string)
		if agent != "" || from == "" || path.Clean(from) != LegacyLocalPackBriefingRel {
			continue
		}
		return fmt.Sprintf("%s: its briefing entry %d reads from %q. yolo no longer reads a "+
			"top-level AGENTS.md in a pack, so moving the file now would send it to every agent "+
			"instead of the ones that entry names. Change that `from` to %q, then run "+
			"`yolo host apply` again.",
			manifest, i+1, from, LocalPackBriefingRel)
	}
	return ""
}

// moveTargetTaken is the refusal for a target that already holds something else — the case pack-system.md#local-pack-briefing-move
// rules on: refuse, naming both files, rather than choosing one.
func moveTargetTaken(legacy, target string) (*HostRenderResult, error) {
	return moveRefused(legacy, target, fmt.Sprintf(
		"Both %s and %s exist, and yolo does not choose between them. yolo no longer reads the first one. "+
			"Copy what you want to keep into the second, delete the first, then run yolo host apply again.",
		legacy, target))
}

func moveRefused(legacy, target, why string) (*HostRenderResult, error) {
	err := fmt.Errorf("refused to move the local pack's briefing %s → %s: %s", legacy, target, why)
	return &HostRenderResult{Surface: "briefing/local-pack", Path: legacy,
		Action: "refused: " + why}, err
}

// RenderHostBriefings composes every briefing destination the pack set names and writes it,
// wholesale. Returns one result per destination.
//
// PACK-SET-WIDE rather than per-pack, and that is the structural consequence of the ruling: the
// file's content is the union of every contributing pack's prose, so a per-pack entry would have
// to either append (unbounded growth) or overwrite (the last pack wins and the others vanish).
// The old delimited-block API was per-pack precisely because a block could be asserted
// independently; nothing in wholesale composition can be.
//
// A destination with NOTHING to compose (an empty base and no prose) is left ALONE HERE, not
// emptied — but it is not left alone by the apply: an OWNED destination with nothing left to
// compose is exactly the orphan PruneHostBriefings archives, and one yolo never wrote is the
// user's file at a path some pack happens to name. Since the host base (item 26) the apply
// never composes nothing: every destination a selected pack declares holds at least the base, so
// a pack that stops shipping prose leaves its destination recomposed from the base, and only a
// destination no selected pack declares any more is an orphan.
//
// Anything already at an ADOPTED destination must have been migrated first — the caller runs
// MigrateHostBriefings behind its confirmation. This function does not re-check that, for the
// reason RenderHostPack does not re-check its own gate: a second copy of the policy is a second
// place for it to drift.
func RenderHostBriefings(packs []*packload.Pack, homeDir string, req HostBriefingRequest,
	observe bool) ([]HostRenderResult, error) {
	batch, err := ComposeHostBriefingBatch(packs, homeDir, req)
	if err != nil {
		return nil, err
	}
	return RenderHostBriefingBatch(batch, req, observe)
}

// ComposeHostBriefingBatch composes every destination the selected packs name before anything is
// written. A composition error aborts the batch, so a caller never renders a partial set.
func ComposeHostBriefingBatch(packs []*packload.Pack, homeDir string,
	req HostBriefingRequest) ([]HostBriefingDestination, error) {
	return composeHostBriefings(packs, homeDir, req.Base, req.Extra, req.Provenance, req.Manifest, req.Delivery)
}

// RenderHostBriefingBatch writes an already composed batch (from ComposeHostBriefingBatch)
// without recomposing it.
func RenderHostBriefingBatch(dests []HostBriefingDestination, req HostBriefingRequest,
	observe bool) ([]HostRenderResult, error) {
	var out []HostRenderResult
	for _, d := range dests {
		id := hostBriefingSurfaceID(d)
		if d.Content == "" {
			out = append(out, HostRenderResult{Surface: id, Path: d.Path,
				Action: "skipped: no pack contributes briefing prose here"})
			continue
		}
		// The broken-link rule (hostbrokenlink.go): refused by name, in both postures, and the
		// remaining destinations still compose. It used to return here and stop every one after.
		if b := FindBrokenLink(d.Path); b != nil {
			out = append(out, HostRenderResult{Surface: id, Path: d.Path,
				Action: "refused: " + b.Reason(), BrokenLink: b})
			continue
		}
		existing, err := readHostBriefingFile(d.Path)
		if err != nil {
			return out, fmt.Errorf("%s: %w", id, err)
		}
		action, err := writeHostBriefingFile(d.Path, existing, d.Content, observe)
		if err != nil {
			return out, fmt.Errorf("%s: %w", id, err)
		}
		// Verify the written host briefing carries the expected stamp (US-D6).
		if !observe {
			if expectedStamp, hasStamp := jailcontent.ParseBriefingStamp(req.Base); hasStamp {
				if written, rerr := os.ReadFile(d.Path); rerr != nil {
					return out, fmt.Errorf("%s: verifying briefing stamp: %w", id, rerr)
				} else if verr := jailcontent.VerifyBriefingStamp(string(written), expectedStamp); verr != nil {
					return out, fmt.Errorf("%s: %w", id, verr)
				}
			}
		}
		if !observe && req.Manifest != nil {
			// Recorded on every write, including an unchanged one: the record is what makes the
			// NEXT apply's regeneration unprompted, and a home where the content happened to
			// match already must not stay stuck behind the adoption gate forever.
			req.Manifest.Record(d.Path, HostBriefingOwner)
		}
		// THE CHANGE PREDICATE for a composed briefing, and it needs no new comparison: this
		// destination is a WHOLESALE yolo-owned file, so writeHostBriefingFile has already
		// compared the composed content against the file's own bytes and returned `unchanged`
		// when they match. See HostRenderResult.WouldChange.
		out = append(out, HostRenderResult{Surface: id, Path: d.Path, Action: action,
			WouldChange: action != "unchanged"})
	}
	return out, nil
}

// hostBriefingSurfaceID names a destination in the report by its contributing packs, so a merged
// file says whose prose it holds without the reader opening it.
func hostBriefingSurfaceID(d HostBriefingDestination) string {
	if len(d.Packs) == 0 {
		return "briefing"
	}
	return strings.Join(d.Packs, "+") + "/briefing"
}

// PruneHostBriefings retires a destination yolo composed that NO active pack contributes to any
// more — the orphan case: a generated file left behind with nobody to regenerate it.
//
// It is a separate entry from RenderHostBriefings for the reason the skills prune is separate: a
// pack DROPPED from config never appears in the render loop, so the only way its output leaves
// the user's home is a pass that knows the destinations independently of the active set.
// candidates supplies the paths to look at (every pack yolo can resolve — embedded plus
// configured), active names the packs whose destinations are legitimate.
//
// ARCHIVED, never deleted, and that is a change of posture from the block mechanism: removing a
// delimited block restored the file's own bytes and could be unconditional (old ruling R4), but
// a WHOLESALE file has no user bytes to restore — every byte is yolo's, and moving it under the
// archive is what makes being wrong cost one `mv`. It stays unconfirmed, because the content
// being removed is content yolo wrote.
//
// A nil active set is REFUSED rather than read as "nothing is active": that reading would retire
// every composed destination on a caller bug, which is the one outcome this file exists to
// prevent. An empty non-nil map is the honest "no packs configured".
//
// req.PackSetComplete is the second guard, for the offline-remote case — see its field comment.
func PruneHostBriefings(candidates []*packload.Pack, active map[string]bool, homeDir string,
	req HostBriefingRequest, observe bool) ([]HostRenderResult, error) {
	if active == nil {
		return nil, fmt.Errorf("yolo host apply: yolo could not tell which packs are in use, so it removed no old briefing files. Run yolo host apply again. If this repeats, report it with this message: " + IssuesURL)
	}
	if !req.PackSetComplete {
		// A pack the config still names but that did not resolve this run contributes nothing to
		// the composition, so every destination it was the sole contributor to would look
		// orphaned. Retiring nothing is the only reading that cannot archive a working setup's
		// briefing the first time the user is offline.
		return nil, nil
	}
	// The destinations that still HAVE an owner, computed from the active subset of the
	// candidates. Keyed on path rather than on pack, because a destination several packs
	// contribute to survives one of them leaving — which is the case a per-pack prune gets
	// wrong.
	//
	// COMPOSED, not merely declared, and with the same base the render composes: a destination
	// with nothing left to write into it is the same orphan as dropping the pack outright. With
	// the host base every declared destination composes something, so in practice this is "a
	// selected pack still declares it"; the composition is asked rather than the declaration so
	// the render and the prune cannot disagree about which destinations are live.
	live := map[string]bool{}
	var activePacks []*packload.Pack
	for _, p := range candidates {
		if p != nil && active[p.Name] {
			activePacks = append(activePacks, p)
		}
	}
	// Liveness is "does anything compose here", which the label cannot change — so the flag's
	dests, err := composeHostBriefings(activePacks, homeDir, req.Base, req.Extra, false, req.Manifest,
		req.Delivery)
	if err != nil {
		// A producer that fails leaves the composition unknown: retire nothing on that reading.
		return nil, err
	}
	for _, d := range dests {
		if d.Content != "" {
			live[d.Path] = true
		}
	}

	var out []HostRenderResult
	for _, path := range hostBriefingPaths(candidates, homeDir) {
		if live[path] {
			continue
		}
		// OWNERSHIP IS REQUIRED TO RETIRE. A destination yolo never composed is the user's
		// file at a path some pack happens to name, and a prune with no record is a prune with
		// no authority — the same fail-closed reading droppedPackOrphans takes.
		if req.Manifest == nil || !req.Manifest.OwnedBy(path, HostBriefingOwner) {
			continue
		}
		if _, err := os.Lstat(path); err != nil {
			// The record outlived the file. Bookkeeping only: forget it so the next apply does
			// not report a phantom removal.
			if !observe && req.Manifest != nil {
				req.Manifest.Forget(path)
			}
			continue
		}
		res := HostRenderResult{Surface: "briefing/retire", Path: path}
		if observe {
			res.Action = "would archive (no pack contributes briefing prose here any more)"
			res.WouldChange = true
			out = append(out, res)
			continue
		}
		at, err := hostskills.Archive(req.ArchiveRoot, req.Stamp, "briefing", path)
		if err != nil {
			res.Action = "refused: " + err.Error()
			out = append(out, res)
			return out, fmt.Errorf("host briefing retire %s: %w", path, err)
		}
		// Forget only AFTER the move: a record dropped for a file still in the home would make
		// the next apply read it as the user's own, which is the one state yolo can never clean
		// up from.
		req.Manifest.Forget(path)
		res.Action = "archived (no pack contributes briefing prose here any more) → " + at
		res.WouldChange = true
		out = append(out, res)
	}
	return out, nil
}

// hostBriefingPaths is the deduplicated, sorted set of home-absolute briefing destinations the
// given packs declare — the files a prune pass must look at. Sorted (rather than declaration
// order, as the render uses) because a prune's output order should not depend on which pack the
// caller happened to list first.
func hostBriefingPaths(packs []*packload.Pack, homeDir string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range packs {
		if p == nil {
			continue
		}
		for _, c := range p.Decl.Contributions() {
			if c.Kind != packdecl.KindBriefing || c.Into == "" {
				continue
			}
			path := filepath.Join(homeDir, filepath.FromSlash(c.Into))
			if seen[path] {
				continue
			}
			seen[path] = true
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

// readHostBriefingFile reads a destination, treating ABSENT as empty. An absent user briefing is
// the normal case, not an error — the render creates the file.
func readHostBriefingFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return string(data), nil
}

// writeHostBriefingFile commits (or, in observe, does not commit) the composed content and
// returns the action to report. Identical content is reported as "unchanged" in both postures
// and is not rewritten, so a no-op apply does not touch the file's mtime.
//
// The write goes through WriteStringInPlace: 0o644 applies only when creating, so a user who
// chmod'd their own briefing keeps their mode.
func writeHostBriefingFile(path, existing, updated string, observe bool) (string, error) {
	if existing == updated {
		return "unchanged", nil
	}
	if observe {
		return "would render", nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := WriteStringInPlace(path, updated, 0o644); err != nil {
		return "", err
	}
	return "rendered", nil
}
