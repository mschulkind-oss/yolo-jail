package check

import (
	"slices"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// brokeredScopeForCheck is `yolo check --accept-config-changes`'s view of the approval
// record's scope part (docs/design/boundary-broker.md BB-D30): the repository scope of every
// brokered loophole a launch here would start, its remotes and the workspace's
// `brokered.<source>.repos` entry, read through the helper the launch's gate uses
// (config.NewScopeCheck) from the same one read of the workspace config. nil when none would
// start, so the check writes no scope part for a workspace whose launches never start a broker.
//
// "Would start" is loopholes.Set.BrokeredToStart, the predicate the launch's gate and spawn
// share, over the backend filter the launch applies (run.HostServiceAdmittedOn): Apple Container
// starts no brokered loophole, and every other backend starts them all.
//
// The launch's own collector (run.CollectScopeCheck), never a copy of it: two collectors are how
// `yolo check` and a launch come to disagree about what the gate asks. It also carries each
// selected grant-declaring loophole's grants (docs/reference/loophole-grants.md §4.2).
func brokeredScopeForCheck(workspace string, merged *jsonx.OrderedMap, rt string, read *config.WorkspaceRead) *config.ScopeCheck {
	return collectScopeCheck(run.PrepareScopeInput(run.ScopeInput{Workspace: workspace, Merged: merged, Runtime: rt, Read: read}))
}

// collectScopeCheck is run.CollectScopeCheck, a variable so a test can prove the check goes
// through it.
var collectScopeCheck = run.CollectScopeCheck

// printRecordedGateChanges is what `yolo check --accept-config-changes` shows before it records:
// the repository scope's changes and the loophole grants', each only when it changed.
func printRecordedGateChanges(r *reporter, rep config.ChangeReport) {
	if rep.ScopeChanged {
		noun := config.ScopeNoun(rep.NonRepoScope)
		r.line("  " + strings.ToUpper(noun[:1]) + noun[1:] + " changed since the last approval; recording it as approved:")
		lines := append(append([]string{}, run.ScopeChangeCardLines(rep, true)...), run.ScopeChangeCountLines(rep)...)
		for _, line := range lines {
			r.line("    " + termsafe.Visible(line))
		}
	}
	if rep.GrantsChanged {
		r.line("  Loophole grants changed since the last approval; recording them as approved:")
		for _, line := range append(rep.GrantBlock, rep.GrantCounts...) {
			r.line("    " + termsafe.Visible(line))
		}
	}
}

// reportInertGrantRequests names each grant-declaring loophole this setup runs not at all whose
// grants this project requests (LG-D10): the gate shows no line for it, so `yolo check` says why,
// in the inert report's words. It also names each grant the approval record carries that no file
// of this project states, with the `yolo request` line that writes it. Nothing when the workspace config cannot be read for the gate, which
// the config's own section reports.
func reportInertGrantRequests(r *reporter, workspace string, merged *jsonx.OrderedMap, rt string) {
	read, err := config.ReadWorkspaceForGate(workspace)
	if err != nil {
		return
	}
	scope := collectScopeCheck(run.PrepareScopeInput(run.ScopeInput{Workspace: workspace, Merged: merged, Runtime: rt, Read: read}))
	if scope == nil {
		return
	}
	// A grant the approval record carries from a retired switch file, which no file of this
	// project requests: it stands, and the note names the request that states it (LG-D11).
	for _, note := range scope.UnstatedRecordGrantNotes() {
		title, detail, _ := strings.Cut(note, "\n")
		r.warn(termsafe.Visible(title), termsafe.VisibleLines(strings.TrimSpace(detail)))
	}
	for _, ig := range scope.InertLoopholeGrants {
		if len(ig.Requested) == 0 {
			continue
		}
		r.dim(termsafe.Visible(ig.Pack + ": this project requests " + strings.Join(ig.Requested, ", ") +
			", which the config-change gate does not show: " + ig.Inert + ". It grants nothing here, " +
			"and nothing is missing to install."))
	}
}

func scopeSourcesOf(s *config.ScopeCheck) []config.ScopeSource {
	if s == nil {
		return nil
	}
	return s.Sources
}

// describeScope is the recorded line's list: every repository in the source's scope, its
// remotes' and its entry's, or what an empty one has none of.
func describeScope(s config.ScopeSource) string {
	repos := s.Repos()
	if len(repos) == 0 && s.Form == brokerscope.FormRemoteURL {
		return "none (no remote)"
	}
	if len(repos) == 0 {
		return "none (no remote on " + s.RemoteHost + " and no `[repos.<name>]` entry)"
	}
	return strings.Join(repos, ", ")
}

// printRetiredBrokeredMoves is host `yolo check`'s own section for the retired
// `brokered.<source>.workspaces` form (docs/reference/workspace-widening.md, WW-D21): every
// project's move, which the shared validator never prints, since a launch tees its messages
// into a log that workspace's jail reads. This output is copied into no workspace. Nothing in a
// jail, whose user scope is the host's.
func (o *Options) printRetiredBrokeredMoves(r *reporter) {
	if o.inJail() {
		return
	}
	moves := config.RetiredBrokeredMoves()
	if len(moves) == 0 {
		return
	}
	r.line("  Each project's move out of the retired `brokered.<source>.workspaces` key (printed here alone):")
	for _, m := range moves {
		r.dim(termsafe.Visible(m.Edit()))
	}
}

// reportScopedPolicy is `yolo check`'s section for authored scoped broker policy
// (docs/reference/scoped-broker-policy/README.md): scopes and contexts whose source is not selected and so
// are inert, capabilities a selected source declares that nothing executes yet, and writes an
// ask still names after its read is gone. It prints names and rules only, never a context's field
// values. It prints nothing for a config with no scopes and no contexts, so a workspace that never
// authored one sees the same report as before, `aws-auth`'s bypass finding included; it does not
// touch that finding (awsbypass.go). A config the gate would refuse is the config section's.
func reportScopedPolicy(r *reporter, workspace string) {
	view, err := config.InspectScopedPolicy(workspace)
	if err != nil || len(view.Scopes) == 0 && len(view.Contexts) == 0 {
		return
	}
	reportDefaultCallRoots(r, view)
	for _, line := range view.Inert {
		r.dim(termsafe.Visible(line + "; it grants nothing until its pack is selected (`yolo pack add <pack>`, then `yolo config check`)"))
	}
	authored := map[string]bool{}
	for _, s := range view.Scopes {
		if s.Selected {
			authored[s.Source] = true
		}
	}
	for _, c := range view.Contexts {
		if c.Selected {
			authored[c.Source] = true
		}
	}
	sources := make([]string, 0, len(view.Unimplemented))
	for source := range view.Unimplemented {
		if authored[source] {
			sources = append(sources, source)
		}
	}
	slices.Sort(sources)
	for _, source := range sources {
		r.dim(termsafe.Visible(source + " declares " + strings.Join(view.Unimplemented[source], ", ") +
			" but nothing executes it yet; a rule naming it changes nothing until a release implements it"))
	}
	for _, w := range view.WritesRemain {
		r.warn(termsafe.Visible("scopes."+w.Alias+" asks for writes with no read"),
			termsafe.Visible(w.Source+" "+w.Resource+" still asks "+strings.Join(w.Writes, ", ")+
				" although its read is withdrawn. Removing a read does not remove its write asks. "+
				"Remove them with `yolo config unset scopes."+w.Alias+".requests --project`, or restore the read, then run host `yolo config apply`."))
	}
}

// reportDefaultCallRoots is the default-root section of reportScopedPolicy: the user-derived read-only
// roots a selected declared-root source admits, the ones a workspace root suppresses or duplicates,
// and the allow.always read scopes that stay policy only. It names each by its scope alias, never
// a context value. Nothing is printed when a config authors no such root.
func reportDefaultCallRoots(r *reporter, view config.ScopedPolicyInspection) {
	for _, d := range view.DefaultRoots {
		switch d.Status {
		case config.DefaultRootActive:
			r.line(termsafe.Visible(d.Source + " " + d.Resource + " (read-only) is a user-derived default root from scopes." + d.Alias))
		case config.DefaultRootSuppressed:
			r.dim(termsafe.Visible(d.Source + " user default " + d.Resource + " from scopes." + d.Alias +
				" is suppressed: workspace-approved root " + d.CoveredBy + " covers it, so it adds no admission"))
		case config.DefaultRootDuplicate:
			r.dim(termsafe.Visible("workspace-approved root " + d.Resource + " also matches the user default scopes." + d.Alias +
				"; the workspace entry keeps the approval and the default is only disclosed"))
		}
	}
	for _, p := range view.PolicyOnly {
		r.dim(termsafe.Visible("scopes." + p.Alias + " (" + p.Source + " " + p.Resource + ") allows read but is policy only, not a default root: " + p.Reason))
	}
}
