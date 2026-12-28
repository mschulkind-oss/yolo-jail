package run

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// briefingLive is the live facts a briefing refresh evaluates computed producers with: the
// running jail's applied access, and whether the audience is the macos-user guest notch.
// A nil *briefingLive is a static refresh, where a virtual source contributes nothing.
type briefingLive struct {
	access map[string]luahook.BriefingAccess
	guest  bool
}

// briefingEval owns one producer session per pack for one refresh, so every destination's
// evaluation shares a single five-second budget per pack.
type briefingEval struct {
	live     *briefingLive
	sessions map[string]luahook.BriefingSession
}

// newBriefingEval opens every pack's producer session, refuses reads of undeclared or unselected
// sources, and returns the pairing warnings a missing registration produces. Close releases the
// sessions.
func newBriefingEval(packs []*packload.Pack, live *briefingLive) (*briefingEval, []string, error) {
	ev := &briefingEval{live: live, sessions: map[string]luahook.BriefingSession{}}
	known, err := BriefingAccessSources(briefingSourcePacks(packs))
	if err != nil {
		return nil, nil, err
	}
	selected := map[string]bool{}
	for _, p := range packs {
		selected[p.Name] = true
	}
	var warnings []string
	for _, p := range packs {
		sess, err := packload.NewBriefingSession(p)
		if err != nil {
			ev.close()
			return nil, nil, err
		}
		if sess != nil {
			ev.sessions[p.Name] = sess
		}
		warnings = append(warnings, packload.BriefingPairingWarnings(p, sess)...)
		for _, c := range packload.BriefingProducers(p) {
			if err := checkBriefingReads(p.Name, c, known, selected); err != nil {
				ev.close()
				return nil, nil, err
			}
		}
	}
	return ev, warnings, nil
}

func (ev *briefingEval) close() {
	for _, s := range ev.sessions {
		s.Close()
	}
}

// packBriefingsFor returns every pack's governed briefing sources for one destination, in the
// same order and shape packBriefingProsesBuffered uses. A virtual source is evaluated by its
// declared producer with this destination's own identity and the live access facts; its text is
// right-trimmed, and a failure names the pack, the producer and the lint command.
func (ev *briefingEval) packBriefingsFor(packs []*packload.Pack, agent string) ([]jailcontent.PackBriefing, error) {
	var out []jailcontent.PackBriefing
	for _, p := range packs {
		sources, _ := p.GovernedSources(packdecl.KindBriefing)
		for _, src := range sources {
			agents := effectiveContributionAgents(src.By)
			if len(agents) > 0 && !slices.Contains(agents, agent) {
				continue
			}
			text := src.Text
			if src.Virtual {
				t, err := ev.evalProducer(p, src.By, agent)
				if err != nil {
					return nil, err
				}
				text = t
			}
			out = append(out, jailcontent.PackBriefing{Name: p.Name, Text: text,
				Agents: agents, Shipped: p.Official})
		}
	}
	return out, nil
}

func (ev *briefingEval) evalProducer(p *packload.Pack, c packdecl.Contribution, agent string) (string, error) {
	notch := "jail"
	if ev.live != nil && ev.live.guest {
		notch = "guest"
	}
	sess := ev.sessions[p.Name]
	if sess == nil {
		return "", fmt.Errorf("pack %s: briefing producer %q has no registered script; run `yolo pack lint`",
			p.Name, c.Derive)
	}
	var facts map[string]luahook.BriefingAccess
	if ev.live != nil {
		facts = ev.live.access
	}
	ctx, err := packload.BriefingCtxFor(c, notch, agent, facts)
	if err != nil {
		return "", fmt.Errorf("pack %s: briefing producer %q: %w; run `yolo pack lint`", p.Name, c.Derive, err)
	}
	beforeBriefingEvalSeam()
	text, err := sess.Eval(c.Derive, ctx)
	if err != nil {
		return "", fmt.Errorf("pack %s: briefing producer %q failed: %w; run `yolo pack lint`", p.Name, c.Derive, err)
	}
	return strings.TrimRight(text, " \t\r\n"), nil
}

// pendingBriefing is one destination's composed content, held in memory until every destination
// has composed and stamp-verified, so a late failure publishes nothing.
type pendingBriefing struct {
	d       briefingDest
	path    string
	content string
	packs   []jailcontent.PackBriefing
}

// publishJailBriefingBatch writes every composed destination. It runs only after the whole batch
// verified, and WriteBriefing keeps bind-mounted inodes.
func (o *Options) publishJailBriefingBatch(batch []pendingBriefing) (int, error) {
	changed := 0
	for _, b := range batch {
		o.noteBriefingSize(b.d, b.content, b.packs)
		written, err := jailcontent.WriteBriefing(b.path, b.content)
		if err != nil {
			return changed, err
		}
		if written {
			changed++
		}
	}
	return changed, nil
}

// beforeBriefingEvalSeam is a test observation point immediately before a producer executes.
// Production leaves it empty; tests use it to prove the broker transaction is already released.
var beforeBriefingEvalSeam = func() {}

// refreshBriefingsAfterScopeApplySeam is the live refresh the apply calls; tests swap it to force
// a failure or count calls.
var refreshBriefingsAfterScopeApplySeam = (*Options).refreshBriefingsAfterScopeApply

// refreshBriefingsAfterScopeApply recomposes the running jail's computed briefings after a
// scope-changing apply. It runs only for a running, known, non-macos-user jail whose apply wrote a
// scope file; an unchanged, record-only, non-running or unknown-runtime apply never reaches it.
// The running pack tree is loaded directly (never the requested selection), and the caller still
// holds the launch lock.
func (o *Options) refreshBriefingsAfterScopeApply(run *applyRun) (bool, error) {
	if !briefingRefreshDue(run) {
		return false, nil
	}
	dir, unfound := runningJailPackTree(run.cname, run.rt)
	if dir == "" {
		// Old jails can have no immutable pack-tree record. An attach will keep its legacy
		// compatibility refresh; synthetic apply tests also intentionally provide no tree.
		return false, nil
	}
	booted, err := loadPackTree(dir)
	if err != nil {
		return false, fmt.Errorf("could not load the running jail's pack tree (%s) to refresh its computed briefings: %w; %s",
			unfound, err, stopRemedy(run.rt, run.cname))
	}
	packload.MapSkillPayloadTargets(booted, skillPayloadReadingRoot(run.cname, run.rt, dir))
	staged := stagedPacks{root: dir, packs: booted, briefings: quietPackBriefings(booted)}
	access, err := o.attachAccessFacts(run.cname, staged)
	if err != nil {
		return false, err
	}
	if err := o.refreshLiveBriefings(run.cname, run.cfg, run.rt, staged, run.envLines, access); err != nil {
		return false, err
	}
	return true, nil
}

// attachAccessFactsSeam is the attach's live access read; tests swap it to fail the read.
var attachAccessFactsSeam = (*Options).attachAccessFacts

// attachAccessFacts reads each selected source's live applied access for the running jail. Each
// source lock is released inside the snapshot read, so producers never run under a broker lock.
func (o *Options) attachAccessFacts(cname string, staged stagedPacks) (map[string]luahook.BriefingAccess, error) {
	// Only a pack with a declared producer reads the access facts: a jail with none keeps the
	// attach exactly as it was, and its source snapshots are never read.
	producers := false
	for _, p := range staged.packs {
		if len(packload.BriefingProducers(p)) > 0 {
			producers = true
		}
	}
	if !producers {
		return nil, nil
	}
	known, err := BriefingAccessSources(briefingSourcePacks(staged.packs))
	if err != nil {
		return nil, err
	}
	selected := map[string]bool{}
	for _, p := range staged.packs {
		selected[p.Name] = true
	}
	return attachBriefingAccess(context.Background(), known, selected, cname, o.Workspace)
}

// refreshLiveBriefings writes the running jail's briefings with producers evaluated against the
// live access facts, and materializes them for Apple Container as an attach does.
func (o *Options) refreshLiveBriefings(cname string, cfg *jsonx.OrderedMap, rt string, staged stagedPacks,
	envLines []string, access map[string]luahook.BriefingAccess) error {
	live := &briefingLive{access: access}
	io := o.launchedIOPriority(rt, envLines)
	var (
		agentsPath string
		err        error
	)
	if facts, ok := readMechanicsApplied(cname, envLines); ok && applyLiveMountsToMechanics(facts, cname, envLines) {
		facts.Packs = mechanicsPackNames(staged.packs)
		o.workspaceMounts = config.ApprovedWorkspaceMounts(o.Workspace)
		agentsPath, err = o.refreshJailBriefingsWithAccess(cname, cfg, rt, staged, io, live, facts)
	} else {
		agentsPath, err = o.refreshJailBriefingsMode(cname, cfg, rt, staged, io, true, live)
	}
	if err != nil {
		return err
	}
	if rt == "container" { // parity: Honored — Apple Container gets its briefing materialized into the jail-visible path
		if err := materializeAppleContainerBriefings(staged.packs, agentsPath, o.homeDir()); err != nil {
			return fmt.Errorf("could not deliver the Apple Container briefing: %w", err)
		}
	}
	return nil
}

// briefingRefreshDue is the live refresh's gate: a scope file was written by this apply, against
// a running jail whose runtime is known, and not a macos-user jail (which has no attach).
func briefingRefreshDue(run *applyRun) bool {
	return run.scopeWritten && run.mode.recordOnly == "" && run.mode.running && !run.mode.unknown && run.rt != "macos-user" // parity: NotApplicable — macos-user has no attach, so there is no live refresh
}
