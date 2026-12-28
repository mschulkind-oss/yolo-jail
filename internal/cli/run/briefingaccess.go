package run

// briefingaccess.go builds the core-owned access facts a computed briefing reads
// (docs/design/computed-briefings.md §3.2; computed-briefings-plan.md Unit C). Every fact comes
// from what was APPLIED: a gate's approved result and the brokers that started, or a running
// jail's live scope files. Requested config is never read here, apart from the user-scope
// grant kinds the broker itself applies at each request.

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

const (
	whyNotNoHostServices  = "this backend runs no host services"
	whyNotHost            = "on the host, the agent uses your own login"
	whyNotScopeUnreadable = "its scope could not be read"
	whyNotBrokerDown      = "its broker is not running"
)

// ApprovedRemote is one remote name and the approved scope entry it named.
type ApprovedRemote = brokerscope.ApprovedRemote

// ApprovedAccessScope is one source's approved access: what a gate approved, or what a live
// scope file holds. It carries no credential and no host path.
type ApprovedAccessScope struct {
	Source, Label, Form, LaunchID string
	// RemoteHost is the manifest's `brokered.remote_host`, which makes an `owner/repo` entry an
	// identity.
	RemoteHost   string
	Repositories []string
	Remotes      []ApprovedRemote
	Grants       []brokerscope.Grant
	// AllowedKinds are the grant kinds the user's config lets the broker act on.
	AllowedKinds []string
}

// BriefingBrokerDisposition is whether a source's broker serves this launch.
type BriefingBrokerDisposition struct {
	Running bool
	WhyNot  string
}

// BriefingBrokerStartResult is why one source's broker did not start.
type BriefingBrokerStartResult struct{ Source, WhyNot string }

// briefingBrokerDispositions is each scope's disposition from the brokers that actually
// started: a handle under the scope's loophole name. A planned or configured broker is not one.
func briefingBrokerDispositions(scopes []ApprovedAccessScope, handles []loopholeDaemon,
	results []BriefingBrokerStartResult) map[string]BriefingBrokerDisposition {
	started := map[string]bool{}
	for _, h := range handles {
		started[h.name] = true
	}
	why := map[string]string{}
	for _, r := range results {
		why[r.Source] = r.WhyNot
	}
	out := map[string]BriefingBrokerDisposition{}
	for _, s := range scopes {
		switch {
		case started[s.Label] && why[s.Source] == "":
			out[s.Source] = BriefingBrokerDisposition{Running: true}
		case why[s.Source] != "":
			out[s.Source] = BriefingBrokerDisposition{WhyNot: why[s.Source]}
		default:
			out[s.Source] = BriefingBrokerDisposition{WhyNot: whyNotBrokerDown}
		}
	}
	return out
}

// BriefingAccessSource is one brokered source some installed or configured pack declares.
type BriefingAccessSource struct {
	Source, Pack string
	Brokered     loopholedecl.Brokered
}

// BriefingAccessSources reads the brokered sources packs declare, from their loophole
// manifests. It selects, stages and runs nothing. Two declarations of one source are an error.
func BriefingAccessSources(packs []*packload.Pack) (map[string]BriefingAccessSource, error) {
	out := map[string]BriefingAccessSource{}
	at := map[string]string{}
	for _, p := range packs {
		mods, refusals, _ := p.LoopholeModules()
		if len(refusals) > 0 {
			return nil, fmt.Errorf("%s", strings.Join(refusals, "; "))
		}
		for _, m := range mods {
			if m.Decl == nil || m.Decl.Brokered == nil {
				continue
			}
			source := m.Decl.Brokered.Source
			where := "pack " + p.Name + " (" + m.From + ")"
			if prev, dup := at[source]; dup {
				return nil, fmt.Errorf("access source %q is declared twice, by %s and by %s; remove one with `yolo pack remove <pack>`", source, prev, where)
			}
			at[source] = where
			out[source] = BriefingAccessSource{Source: source, Pack: p.Name, Brokered: *m.Decl.Brokered}
		}
	}
	return out, nil
}

// briefingSourcePacks is the declaration universe: the configured packs, then every shipped
// pack none of them replaces by name.
func briefingSourcePacks(configured []*packload.Pack) []*packload.Pack {
	out := slices.Clone(configured)
	have := map[string]bool{}
	for _, p := range configured {
		have[p.Name] = true
	}
	for _, p := range packload.Embedded() {
		if !have[p.Name] {
			out = append(out, p)
		}
	}
	return out
}

func unselectedWhyNot(pack string) string { return "the " + pack + " pack is not selected" }

// checkBriefingReads refuses a producer read of an unknown source, and of a known source whose
// pack is not selected unless the read is optional.
func checkBriefingReads(pack string, c packdecl.Contribution,
	known map[string]BriefingAccessSource, selected map[string]bool) error {
	for _, r := range c.Reads.Access {
		src, ok := known[r.Access]
		if !ok {
			names := make([]string, 0, len(known))
			for n := range known {
				names = append(names, n)
			}
			sort.Strings(names)
			msg := fmt.Sprintf("pack %s: briefing %q reads access %q, which no installed pack declares", pack, c.Derive, r.Access)
			if near := loopholes.NearestSourceName(r.Access, names); near != "" {
				msg += fmt.Sprintf("; did you mean %q?", near)
			}
			return fmt.Errorf("%s (see `yolo pack lint`)", msg)
		}
		if !selected[src.Pack] && !r.Optional {
			return fmt.Errorf("pack %s: briefing %q reads access %q, but %s; select it with `yolo pack add %s`, or mark the read optional in the pack's pack.toml",
				pack, c.Derive, r.Access, unselectedWhyNot(src.Pack), src.Pack)
		}
	}
	return nil
}

// briefingAccessInput is the applied facts one projection reads.
type briefingAccessInput struct {
	Known        map[string]BriefingAccessSource
	Selected     map[string]bool // pack names
	Workspace    string
	Scopes       []ApprovedAccessScope
	Dispositions map[string]BriefingBrokerDisposition
	Working      map[string][]brokerstore.WorkingEntry // by source, live at the read
}

// briefingAccessFacts projects every known source: an unselected one, or one whose broker does
// not serve this launch, is present with running = false.
func briefingAccessFacts(in briefingAccessInput) map[string]luahook.BriefingAccess {
	scopes := map[string]ApprovedAccessScope{}
	for _, s := range in.Scopes {
		scopes[s.Source] = s
	}
	out := map[string]luahook.BriefingAccess{}
	for name, src := range in.Known {
		a := luahook.BriefingAccess{Remotes: map[string]string{}, Repos: map[string]luahook.BriefingRepo{}}
		d, disposed := in.Dispositions[name]
		switch {
		case !in.Selected[src.Pack]:
			a.WhyNot = unselectedWhyNot(src.Pack)
		case !disposed:
			a.WhyNot = whyNotBrokerDown
		case !d.Running:
			a.WhyNot = d.WhyNot
		default:
			a.Running = true
			projectScope(&a, scopes[name], in.Workspace, in.Working[name])
		}
		out[name] = a
	}
	return out
}

// briefingIdentity is a scope entry as a repository identity, "" for one that names no single
// repository (a wildcard entry) or does not parse.
func briefingIdentity(s ApprovedAccessScope, entry string) string {
	if s.Form == brokerscope.FormRemoteURL {
		id, err := gitproto.Identity(entry)
		if err != nil || strings.Contains(id, "*") {
			return ""
		}
		return id
	}
	if s.Form != "" || s.RemoteHost == "" || !brokerscope.ValidRepo(entry) {
		return ""
	}
	return strings.ToLower(s.RemoteHost + "/" + entry)
}

// grantNamesRepo reports whether g is on the repository id: `*`, a pattern, the identity, or
// for a one-host source its `owner/repo` spelling.
func grantNamesRepo(s ApprovedAccessScope, g brokerscope.Grant, id string) bool {
	if g.Repo == brokerscope.AnyRepo {
		return true
	}
	equal := func(a, b string) bool { return a == b }
	if s.Form == "" {
		equal = strings.EqualFold
	}
	if g.RepoPattern {
		want, got := strings.Split(g.Repo, "/"), strings.Split(id, "/")
		return len(want) == len(got) && slices.EqualFunc(want, got, func(w, v string) bool { return w == "*" || equal(w, v) })
	}
	_, owned, _ := strings.Cut(id, "/")
	return equal(g.Repo, id) || s.Form == "" && equal(g.Repo, owned)
}

func projectScope(a *luahook.BriefingAccess, s ApprovedAccessScope, workspace string, working []brokerstore.WorkingEntry) {
	ids := map[string]bool{}
	for _, entry := range s.Repositories {
		if id := briefingIdentity(s, entry); id != "" {
			ids[id] = true
		}
	}
	// Normalized unanimity (OQ-CBP1): a name is exposed only when every approved URL of it is
	// one repository.
	names := map[string]string{}
	ambiguous := map[string]bool{}
	for _, r := range s.Remotes {
		id := briefingIdentity(s, r.Repo)
		prev, seen := names[r.Name]
		if !ids[id] || seen && prev != id {
			ambiguous[r.Name] = true
		}
		names[r.Name] = id
	}
	for name, id := range names {
		if !ambiguous[name] {
			a.Remotes[name] = id
		}
	}
	for id := range ids {
		var repo luahook.BriefingRepo
		branches := map[string]string{}
		held := func(kind string) bool {
			return slices.ContainsFunc(s.Grants, func(g brokerscope.Grant) bool {
				return g.Kind == kind && grantNamesRepo(s, g, id)
			})
		}
		repo.Read = held(brokerscope.KindRead)
		// The broker refuses every call on a repository no read grant covers.
		if repo.Read {
			repo.PushNewBranches = held("create-branch") && slices.Contains(s.AllowedKinds, "create-branch")
			for _, w := range working {
				short, ok := strings.CutPrefix(w.Resource, "refs/heads/")
				if ok && w.Kind == brokerstore.WorkingBranch && w.Repo == id && w.Live() &&
					brokerstore.SameWorkspace(w.Workspace, workspace) {
					branches[short] = "created"
				}
			}
			if slices.Contains(s.AllowedKinds, brokerscope.KindBranch) {
				for _, g := range s.Grants {
					if g.Kind == brokerscope.KindBranch && g.Branch != "" && grantNamesRepo(s, g, id) {
						branches[strings.TrimPrefix(g.Branch, "refs/heads/")] = "declared"
					}
				}
			}
		}
		for name, why := range branches {
			repo.PushBranches = append(repo.PushBranches, luahook.BriefingBranch{Name: name, Why: why})
		}
		sort.Slice(repo.PushBranches, func(i, j int) bool { return repo.PushBranches[i].Name < repo.PushBranches[j].Name })
		a.Repos[id] = repo
	}
}

// approvedAccessScopes is this launch's gate result for each brokered loophole, for a fresh
// launch: the in-memory approval, never a re-read of the record or the config.
func (o *Options) approvedAccessScopes(brokered []*loopholes.Loophole) []ApprovedAccessScope {
	var out []ApprovedAccessScope
	for _, lp := range brokered {
		if lp.Brokered == nil {
			continue
		}
		s := ApprovedAccessScope{Source: lp.Brokered.Source, Label: lp.Name, LaunchID: o.launchID(),
			Form: brokerscope.FormFor(lp.Brokered.RemoteHost), RemoteHost: lp.Brokered.RemoteHost,
			AllowedKinds: briefingGrantKinds(lp.Brokered.Source)}
		// Fail closed as writeScopeFiles does: no approved scope, no repository and no grant.
		if approved, ok := o.approvedScopes[lp.Name]; ok {
			for _, r := range approved {
				s.Repositories = append(s.Repositories, r.Repo)
			}
			s.Remotes = slices.Clone(o.approvedRemotes[lp.Name])
			s.Grants = slices.Clone(o.approvedGrants[lp.Name])
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Source < out[j].Source })
	return out
}

// briefingGrantKinds is the same decision the broker takes at each push. An unreadable
// `allow.<source>` withholds every kind there, and so it does here.
func briefingGrantKinds(source string) []string {
	kinds, _, _, err := config.BrokeredGrantKindsWithNotes(source)
	if err != nil {
		return nil
	}
	return kinds
}

// attachBriefingAccess is the facts for a RUNNING jail: each selected source's live scope
// files and working set, one snapshot per source in name order, every lock released before it
// returns. An unreadable scope is running = false and the attach goes ahead; any other read
// failure is returned, and the caller publishes nothing (OQ-CBP2).
func attachBriefingAccess(ctx context.Context, known map[string]BriefingAccessSource,
	selected map[string]bool, container, workspace string) (map[string]luahook.BriefingAccess, error) {
	in := briefingAccessInput{Known: known, Selected: selected, Workspace: workspace,
		Dispositions: map[string]BriefingBrokerDisposition{},
		Working:      map[string][]brokerstore.WorkingEntry{}}
	var sources []string
	for name, src := range known {
		if selected[src.Pack] {
			sources = append(sources, name)
		}
	}
	sort.Strings(sources)
	for _, source := range sources {
		snap, err := brokerstore.ReadAccessSnapshot(ctx, source, container, workspace)
		if err != nil {
			return nil, fmt.Errorf("reading %s access for the briefing from %s: %w; check that directory is readable, then run the command again",
				source, filepath.Base(source), err)
		}
		// A scope file that may be this jail's and could not be read makes the broker not
		// running, even beside a readable file: the readable one is not authoritative.
		if snap.ScopeReadError != nil {
			in.Dispositions[source] = BriefingBrokerDisposition{WhyNot: whyNotScopeUnreadable}
			continue
		}
		if len(snap.Files) == 0 {
			in.Dispositions[source] = BriefingBrokerDisposition{WhyNot: whyNotBrokerDown}
			continue
		}
		// Usually a container has one scope file per source. During a partial multi-file live
		// replacement there can be several matching files, and each is applied state: project
		// their union rather than silently letting path order choose the truth.
		scope := ApprovedAccessScope{Source: source, RemoteHost: known[source].Brokered.RemoteHost,
			AllowedKinds: briefingGrantKinds(source)}
		for _, file := range snap.Files {
			f := file.File
			if scope.Form == "" {
				scope.Form, scope.LaunchID = f.Form, f.LaunchID
			}
			scope.Repositories = append(scope.Repositories, f.Repos...)
			scope.Remotes = append(scope.Remotes, f.ApprovedRemotes...)
			scope.Grants = append(scope.Grants, f.Grants...)
		}
		in.Scopes = append(in.Scopes, scope)
		in.Dispositions[source] = BriefingBrokerDisposition{Running: true}
		in.Working[source] = snap.Working
	}
	return briefingAccessFacts(in), nil
}
