package config

import (
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// ScopeChangeSet is the pure, typed diff of one approval's broker scope against the record it was
// compared with (BSP-D2). It holds facts only: no display prose and no I/O. FormatScopeChangeSet
// and FormatScopeSummaryCounts project it for every surface, so a launch prompt, a refusal and
// `yolo check` can never disagree about what changed.
type ScopeChangeSet struct {
	// Brokers are the changed brokers, in the order compareScope visited them.
	Brokers []BrokerScopeChange
	// SkippedRequests are the gate's lines for requests the user's ceiling skips, shown beside
	// the changes so a `y` is never read as approving them.
	SkippedRequests []string
}

// changeSetIfChanged is the typed set when a broker changed, else nil, so a caller that asks
// for the change set gets nothing for an unchanged scope.
func (o scopeOutcome) changeSetIfChanged() *ScopeChangeSet {
	if !o.changed || o.changeSet.IsEmpty() {
		return nil
	}
	return o.changeSet
}

// IsEmpty reports whether no broker changed.
func (cs *ScopeChangeSet) IsEmpty() bool { return cs == nil || len(cs.Brokers) == 0 }

// NonRepoScope is true when any changed broker holds non-repository resources (a call-broker
// root), so headings call the whole change a broker scope. A mixed change is a broker scope too.
func (cs *ScopeChangeSet) NonRepoScope() bool {
	if cs == nil {
		return false
	}
	for _, b := range cs.Brokers {
		if b.ResourceKind == resourceKindResources {
			return true
		}
	}
	return false
}

const (
	resourceKindRepositories = "repositories"
	resourceKindResources    = "resources"
)

// BrokerScopeChange is one changed broker: its identity, its state transition, and every delta.
type BrokerScopeChange struct {
	Source string
	Label  string
	Pack   string
	// Shipped is true when the broker's loophole ships in a pack.
	Shipped bool
	// ResourceKind is "repositories" for a repository broker, "resources" for a call-broker root.
	ResourceKind string

	FirstApproval         bool
	ClearsRecord          bool
	HasActiveUserDefaults bool

	Added     []ResourceDelta
	Moved     []ResourceDelta
	Removed   []ResourceDelta
	Unchanged []ResourceDelta

	AddedGrants     []GrantDelta
	RemovedGrants   []GrantDelta
	UnchangedGrants []GrantDelta

	// PolicyUpgradeWrites are held-write policy lines a first read adds (structured as Added).
	PolicyUpgradeWrites []string

	Declaration DeclarationChange
	// ReadProblem is why the remotes or the entry could not be read, if they could not.
	ReadProblem string
	// Excluded are remotes the read left out.
	Excluded []string
}

// ResourceDelta is one repository or call-broker root and where it came from.
type ResourceDelta struct {
	// Target is the exact repository name, remote URL, or call-broker root.
	Target string
	// Origins are where the target is now (typed; see ScopeOrigin).
	Origins []ScopeOrigin
	// PreviousOrigins are where a moved or removed target was, from the sources record. Nil when
	// the record did not say: a removal then reads "was previously approved", a move "sources not
	// recorded before".
	PreviousOrigins []ScopeOrigin
	// WildcardNote says what a wildcard entry admits (brokerscope.WildcardNote).
	WildcardNote string
	// CoveredByGrants are standing wildcard grants that cover a newly added remote (GB-D25).
	CoveredByGrants []string
}

// GrantDelta is one grant, with a plain-English summary of the access it gives.
type GrantDelta struct {
	// Canonical is brokerscope.Grant.String, the record's spelling.
	Canonical string
	// Summary is the plain-English access (for example, "push branch main on github.com/acme/infra").
	Summary string
	// Notes is the wildcard reach (brokerscope.GrantNote) and any cell note.
	Notes []string
	// Origin is where the grant came from; nil when unknown (a removed grant).
	Origin ScopeOrigin
}

// ScopeOrigin is where a repository or grant came from. Only the three typed origins implement it.
type ScopeOrigin interface {
	originText() string
}

// OriginGitRemote is a git remote the repository was read from.
type OriginGitRemote struct {
	Name      string
	GitConfig string
}

// OriginWorkspaceFile is a workspace config file and the key the entry or grant is written under.
type OriginWorkspaceFile struct {
	File string
	Key  string
}

// OriginUserConfig is the user's own config: an entry or grant that applies to every workspace.
type OriginUserConfig struct {
	File           string
	Key            string
	EveryWorkspace bool
}

func (o OriginGitRemote) originText() string {
	gc := o.GitConfig
	if gc == "" {
		gc = ".git/config"
	}
	return fmt.Sprintf("from git remote %q (%s)", o.Name, termsafe.Visible(gc))
}

func (o OriginWorkspaceFile) originText() string {
	if o.Key == "" {
		return "from workspace " + termsafe.Visible(o.File)
	}
	return "from workspace " + termsafe.Visible(o.File) + " (" + termsafe.Visible(o.Key) + ")"
}

func (o OriginUserConfig) originText() string {
	text := "from user config " + termsafe.Visible(o.File)
	switch {
	case o.Key != "" && o.EveryWorkspace:
		return text + " (" + termsafe.Visible(o.Key) + ", every workspace)"
	case o.Key != "":
		return text + " (" + termsafe.Visible(o.Key) + ")"
	case o.EveryWorkspace:
		return text + " (every workspace)"
	}
	return text
}

// DeclarationKind says which kind of declaration change a broker carries.
type DeclarationKind int

const (
	// DeclNone is an unchanged declaration, or one exempt under selectedDeclarationChanged.
	DeclNone DeclarationKind = iota
	// DeclShippedCallBroker is a shipped call broker: Summary is its plain-English access.
	DeclShippedCallBroker
	// DeclShippedNativeBroker is a shipped native broker: Added and Removed are its settings.
	DeclShippedNativeBroker
	// DeclCustomBroker is a custom broker: Added and Removed are every security-relevant field
	// that changed, with internal hash lines stripped.
	DeclCustomBroker
)

// DeclarationChange is a broker's declaration change, typed by kind.
type DeclarationChange struct {
	Kind    DeclarationKind
	Summary []string
	Added   []string
	Removed []string
}

// visibleDeclarationLines drops the declaration hash lines, which are internal plumbing and
// never show to a human (the same rule the legacy block applies). Every other line is kept whole:
// a changed field is never truncated.
func visibleDeclarationLines(lines []string) []string {
	var out []string
	for _, line := range lines {
		if !isDeclarationHashLine(line) {
			out = append(out, line)
		}
	}
	return out
}

// brokerScopeChange builds one broker's typed change from the comparison compareScope already
// made. It reads the same inputs and makes the same decisions as the legacy scopeBlock and
// grantBlock, so the typed set and the legacy strings cannot disagree about what changed.
func brokerScopeChange(s ScopeSource, cur []scopeRepo, prev []string, had bool, recorded map[string][]string,
	prevGrants []string, declChanged bool, prevDecl []string) BrokerScopeChange {
	b := BrokerScopeChange{Source: s.Source, Label: s.Label, Pack: s.Pack, Shipped: s.Pack != "",
		ResourceKind: resourceKindRepositories, HasActiveUserDefaults: len(s.Defaults) > 0,
		ReadProblem: s.Read.Problem, Excluded: append([]string(nil), s.Read.Excluded...)}
	if s.ScopeKind != "" {
		b.ResourceKind = resourceKindResources
	}
	b.FirstApproval = !had && len(cur) > 0
	b.ClearsRecord = had && len(cur) == 0 && len(s.Grants) == 0

	inPrev := map[string]bool{}
	for _, r := range prev {
		inPrev[s.key(r)] = true
	}
	covered := coveringGrants(s)
	for _, r := range cur {
		k := s.key(r.repo)
		origins := originsOfRepo(s, r)
		delta := ResourceDelta{Target: r.repo, Origins: origins, WildcardNote: repoWildcardNote(s, r.repo)}
		if !inPrev[k] {
			delta.CoveredByGrants = covered
			b.Added = append(b.Added, delta)
			continue
		}
		delete(inPrev, k)
		was, known := recorded[k]
		switch {
		case known && sameStrings(was, r.keys()):
			b.Unchanged = append(b.Unchanged, delta)
		case !known && len(r.files) == 0:
			b.Unchanged = append(b.Unchanged, delta)
		default:
			if known {
				delta.PreviousOrigins = originsOfKeys(was)
			}
			b.Moved = append(b.Moved, delta)
		}
	}
	for _, r := range prev {
		if inPrev[s.key(r)] {
			b.Removed = append(b.Removed, ResourceDelta{Target: r, PreviousOrigins: originsOfKeys(recorded[s.key(r)]),
				WildcardNote: repoWildcardNote(s, r)})
		}
	}

	if s.FirstRead && len(s.policyWriteLines) > 0 {
		b.PolicyUpgradeWrites = append([]string(nil), s.policyWriteLines...)
	}

	prevGrantSet := map[string]bool{}
	for _, g := range prevGrants {
		prevGrantSet[g] = true
	}
	userGrants := map[string]bool{}
	for _, g := range grantStrings(s.UserGrants) {
		userGrants[g] = true
	}
	seen := map[string]bool{}
	for _, g := range s.Grants {
		str := g.String()
		seen[str] = true
		d := GrantDelta{Canonical: str, Summary: grantSummary(g), Notes: grantNotes(s, g), Origin: grantOrigin(s, str, userGrants)}
		if prevGrantSet[str] {
			b.UnchangedGrants = append(b.UnchangedGrants, d)
		} else {
			b.AddedGrants = append(b.AddedGrants, d)
		}
	}
	for _, str := range prevGrants {
		if !seen[str] {
			g, ok := brokerscope.ParseGrant(str)
			d := GrantDelta{Canonical: str, Summary: str}
			if ok {
				d.Summary = grantSummary(g)
			}
			b.RemovedGrants = append(b.RemovedGrants, d)
		}
	}

	if declChanged {
		b.Declaration = declarationChange(s, prevDecl)
	}
	return b
}

// declarationChange is a changed broker's declaration, typed. A shipped call broker keeps its
// plain-English summary (without the heading, which the card already names).
func declarationChange(s ScopeSource, prevDecl []string) DeclarationChange {
	switch {
	case s.ShippedCallBroker && s.CallBrokerDeclaration != nil:
		lines := shippedCallBrokerSummaryLines(s, prevDecl)
		if len(lines) > 0 && strings.HasPrefix(lines[0], "What the ") {
			lines = lines[1:]
		}
		return DeclarationChange{Kind: DeclShippedCallBroker, Summary: visibleDeclarationLines(lines)}
	case s.NativeDeclaration && s.Pack != "":
		added, removed := declarationDiff(s, prevDecl)
		return DeclarationChange{Kind: DeclShippedNativeBroker, Added: visibleDeclarationLines(added),
			Removed: visibleDeclarationLines(removed)}
	}
	added, removed := declarationDiff(s, prevDecl)
	return DeclarationChange{Kind: DeclCustomBroker, Added: visibleDeclarationLines(added),
		Removed: visibleDeclarationLines(removed)}
}

func declarationDiff(s ScopeSource, prevDecl []string) (added, removed []string) {
	for _, line := range prevDecl {
		if !inList(s.Disclosure, line) {
			removed = append(removed, line)
		}
	}
	for _, line := range s.Disclosure {
		if !inList(prevDecl, line) {
			added = append(added, line)
		}
	}
	return added, removed
}

// coveringGrants are the standing wildcard grants a newly added remote falls under.
func coveringGrants(s ScopeSource) []string {
	var out []string
	for _, g := range s.Grants {
		if brokerscope.GrantTakesName(g.Kind) && g.Repo == brokerscope.AnyRepo {
			out = append(out, g.String())
		}
	}
	return out
}

func repoWildcardNote(s ScopeSource, repo string) string {
	if s.Form == brokerscope.FormRemoteURL {
		return ""
	}
	return brokerscope.WildcardNote(repo, s.RemoteHost)
}

// originsOfRepo are a repository's current origins: one git remote per remote name, then one
// workspace file per file it is listed in.
func originsOfRepo(s ScopeSource, r scopeRepo) []ScopeOrigin {
	var out []ScopeOrigin
	for _, n := range r.remotes {
		out = append(out, OriginGitRemote{Name: n, GitConfig: s.Read.GitConfig})
	}
	for _, f := range r.files {
		out = append(out, OriginWorkspaceFile{File: f, Key: s.EntryKey})
	}
	return out
}

// originsOfKeys are the origins a sources-record key list names, or nil when it names none.
func originsOfKeys(keys []string) []ScopeOrigin {
	var out []ScopeOrigin
	for _, k := range keys {
		switch {
		case strings.HasPrefix(k, remoteSourcePrefix):
			out = append(out, OriginGitRemote{Name: strings.TrimPrefix(k, remoteSourcePrefix)})
		case strings.HasPrefix(k, fileSourcePrefix):
			out = append(out, OriginWorkspaceFile{File: strings.TrimPrefix(k, fileSourcePrefix)})
		}
	}
	return out
}

// grantOrigin is where a grant's line says it came from: the user's config for a grant it holds
// for every workspace, else the workspace file and key the gate names, when it names one.
func grantOrigin(s ScopeSource, canonical string, userGrants map[string]bool) ScopeOrigin {
	if origin, ok := s.GrantOrigins[canonical]; ok {
		const userFile = "~/.config/yolo-jail/config.toml"
		if rest, isUser := strings.CutPrefix(origin, userFile+": "); isUser {
			return OriginUserConfig{File: userFile, Key: strings.TrimSuffix(rest, ", for every workspace"),
				EveryWorkspace: strings.HasSuffix(rest, ", for every workspace")}
		}
		if file, key, found := strings.Cut(origin, ": "); found {
			return OriginWorkspaceFile{File: file, Key: key}
		}
		return OriginWorkspaceFile{File: origin}
	}
	if userGrants[canonical] {
		return OriginUserConfig{File: "~/.config/yolo-jail/config.toml", Key: "allow." + s.Source + ".always", EveryWorkspace: true}
	}
	return nil
}

func grantNotes(s ScopeSource, g brokerscope.Grant) []string {
	var out []string
	if n := brokerscope.GrantNote(g); n != "" {
		out = append(out, n)
	}
	if cell := s.GrantNotes[g.String()]; cell != "" {
		out = append(out, cell)
	}
	return out
}

// grantSummary says in plain English what a grant lets the broker do, naming its repository,
// branch, tag, workflow, actor, release, project or cell inline.
func grantSummary(g brokerscope.Grant) string {
	on := " on " + g.Repo
	if g.Repo == brokerscope.AnyRepo {
		on = " on any approved repository"
	}
	switch g.Kind {
	case brokerscope.KindRead:
		if g.Repo == brokerscope.AnyRepo {
			return "read any approved repository"
		}
		return "read " + g.Repo
	case brokerscope.KindBranch:
		return "push branch " + g.Name() + on
	case brokerscope.KindTag:
		return "push tag " + g.Name() + on
	case brokerscope.KindRuns:
		return "trigger workflow " + g.Name() + on
	case brokerscope.KindApproveRun:
		return "approve workflow runs by " + g.Name() + on
	case brokerscope.KindApproveForkRuns:
		return "approve fork workflow runs by " + g.Name() + on
	case brokerscope.KindDispatchRefs:
		return "dispatch workflows on refs " + g.Name() + on
	case brokerscope.KindReleases:
		return "create " + g.Release + " releases" + on
	case brokerscope.KindLabels:
		return "manage labels" + on
	case brokerscope.KindProjects:
		return "manage project " + g.Project
	case brokerscope.KindCell:
		return "set " + g.Cell + " to " + g.Value + on
	}
	return g.String()
}

// ScopeDisplayLine is one formatted line: its semantic tag and its text, already escaped.
type ScopeDisplayLine struct {
	Tag  string
	Text string
}

// The semantic tags a formatted line carries (a renderer colours by tag, never by text).
const (
	ScopeTagHeading    = "heading"
	ScopeTagSubheading = "subheading"
	ScopeTagAdded      = "added"
	ScopeTagChanged    = "changed"
	ScopeTagRemoved    = "removed"
	ScopeTagContext    = "context"
	ScopeTagNote       = "note"
	ScopeTagFooter     = "footer"
	ScopeTagBlank      = "blank"
)

// ScopeFormatOptions selects the footer's tense: Recorded for the unattended path that has
// already written the record, otherwise the prompt's future tense.
type ScopeFormatOptions struct {
	Recorded bool
}

// FormatScopeChangeSet projects a change set into the one human-first layout every broker-scope
// surface shares (BSP-D3, OQ-BSP1, OQ-BSP2): one card per broker, changes first, the unchanged
// count last, then one persistence footer. Every untrusted string is escaped with termsafe.Visible.
// It returns nil for an empty set.
func FormatScopeChangeSet(cs *ScopeChangeSet, opts ScopeFormatOptions) []ScopeDisplayLine {
	if cs.IsEmpty() {
		return nil
	}
	var lines []ScopeDisplayLine
	add := func(tag, text string) { lines = append(lines, ScopeDisplayLine{Tag: tag, Text: text}) }
	for i, b := range cs.Brokers {
		if i > 0 {
			add(ScopeTagBlank, "")
		}
		add(ScopeTagHeading, brokerHeading(b))
		if b.FirstApproval {
			add(ScopeTagContext, "  First approval for this workspace (nothing was approved before).")
		}
		formatAdded(add, b)
		formatChanged(add, b)
		formatRemoved(add, b)
		if b.Declaration.Kind != DeclNone {
			add(ScopeTagSubheading, "  Broker policy:")
			formatDeclaration(add, b.Declaration)
		}
		if b.ReadProblem != "" {
			add(ScopeTagNote, "  (yolo could not read the list, so it treats it as empty: "+b.ReadProblem+")")
		}
		for _, x := range b.Excluded {
			add(ScopeTagNote, "  (left out: "+x+")")
		}
		if u := unchangedLine(b); u != "" {
			add(ScopeTagContext, "  "+u)
		}
	}
	if len(cs.SkippedRequests) > 0 {
		add(ScopeTagBlank, "")
		for _, s := range cs.SkippedRequests {
			add(ScopeTagNote, s)
		}
	}
	add(ScopeTagBlank, "")
	add(ScopeTagFooter, persistenceFooter(cs, opts))
	for i := range lines {
		lines[i].Text = termsafe.Visible(lines[i].Text)
	}
	return lines
}

func brokerHeading(b BrokerScopeChange) string {
	if b.Pack == "" {
		return fmt.Sprintf("%s (%s)", termsafe.Visible(b.Label), b.ResourceKind)
	}
	return fmt.Sprintf("%s (pack: %s — %s)", termsafe.Visible(b.Label), termsafe.Visible(b.Pack), b.ResourceKind)
}

func formatAdded(add func(string, string), b BrokerScopeChange) {
	if len(b.Added) == 0 && len(b.AddedGrants) == 0 && len(b.PolicyUpgradeWrites) == 0 {
		return
	}
	add(ScopeTagSubheading, "  Added:")
	for _, r := range b.Added {
		text := "    + " + r.Target + r.WildcardNote
		if len(r.CoveredByGrants) > 0 {
			text += " (now covered by the grant " + strings.Join(r.CoveredByGrants, ", ") + ")"
		}
		add(ScopeTagAdded, text)
		if p := originLine(r.Origins); p != "" {
			add(ScopeTagContext, "        "+p)
		}
	}
	for _, g := range b.AddedGrants {
		add(ScopeTagAdded, "    + "+g.Summary+notesSuffix(g.Notes))
		if g.Origin != nil {
			add(ScopeTagContext, "        "+g.Origin.originText())
		}
	}
	for _, w := range b.PolicyUpgradeWrites {
		add(ScopeTagAdded, "    + "+w)
	}
}

func formatChanged(add func(string, string), b BrokerScopeChange) {
	if len(b.Moved) == 0 {
		return
	}
	add(ScopeTagSubheading, "  Changed:")
	for _, r := range b.Moved {
		add(ScopeTagChanged, "    ~ "+r.Target+r.WildcardNote)
		add(ScopeTagContext, "        now: "+originLineOr(r.Origins, "not read"))
		if r.PreviousOrigins == nil {
			add(ScopeTagContext, "        was: sources not recorded before")
		} else {
			add(ScopeTagContext, "        was: "+originLineOr(r.PreviousOrigins, "sources not recorded before"))
		}
	}
}

func formatRemoved(add func(string, string), b BrokerScopeChange) {
	if len(b.Removed) == 0 && len(b.RemovedGrants) == 0 {
		return
	}
	add(ScopeTagSubheading, "  Removed:")
	for _, r := range b.Removed {
		add(ScopeTagRemoved, "    - "+r.Target+r.WildcardNote)
		if r.PreviousOrigins == nil {
			add(ScopeTagContext, "        was previously approved")
		} else {
			add(ScopeTagContext, "        was "+originLineOr(r.PreviousOrigins, "previously approved"))
		}
	}
	for _, g := range b.RemovedGrants {
		add(ScopeTagRemoved, "    - "+g.Summary)
	}
}

func formatDeclaration(add func(string, string), d DeclarationChange) {
	for _, line := range d.Summary {
		add(ScopeTagContext, "    "+line)
	}
	for _, line := range d.Added {
		add(ScopeTagAdded, "    + "+line)
	}
	for _, line := range d.Removed {
		add(ScopeTagRemoved, "    - "+line)
	}
}

// unchangedLine is the one compact summary of what did not change (OQ-BSP1). Empty when nothing
// was unchanged: a zero-count half is never written.
func unchangedLine(b BrokerScopeChange) string {
	var parts []string
	if n := len(b.Unchanged); n > 0 {
		parts = append(parts, countNoun(n, b.ResourceKind))
	}
	if n := len(b.UnchangedGrants); n > 0 {
		parts = append(parts, countNoun(n, "grants"))
	}
	if len(parts) == 0 {
		return ""
	}
	return "Unchanged: " + strings.Join(parts, ", ") + " already approved (run `yolo check` to inspect)."
}

// countNoun is "1 repository" or "2 repositories" for the plural of a known noun.
func countNoun(n int, noun string) string {
	if n == 1 {
		switch noun {
		case resourceKindRepositories:
			return "1 repository"
		case resourceKindResources:
			return "1 resource"
		case "grants":
			return "1 grant"
		}
	}
	return fmt.Sprintf("%d %s", n, noun)
}

// persistenceFooter says what approving writes into workspace state, in the tense the caller is
// at (BSP-D3). Its wording is one place, so the prompt and the recording agree.
func persistenceFooter(cs *ScopeChangeSet, opts ScopeFormatOptions) string {
	clears := true
	for _, b := range cs.Brokers {
		if !b.ClearsRecord {
			clears = false
		}
	}
	var text string
	switch {
	case opts.Recorded && clears:
		text = "Clearing this workspace's saved broker scope in host state (.scope.json, .scope-sources.json)."
	case opts.Recorded:
		text = "Recording this workspace's broker scope in host state (.scope.json, .scope-sources.json)."
	case clears:
		text = "Approving clears this workspace's saved broker scope from host state (.scope.json, .scope-sources.json). Declining writes nothing."
	default:
		text = "Approving records this workspace's broker scope in host state (.scope.json, .scope-sources.json). Declining writes nothing."
	}
	for _, b := range cs.Brokers {
		if b.HasActiveUserDefaults {
			text += " User-wide read-only defaults come from your user config and are not written to workspace state."
			break
		}
	}
	return text
}

// FormatScopeSummaryCounts is one count line per changed broker, with only the non-zero clauses
// (BSP-D4): never "0 added" or "0 removed". A broker whose only change is its declaration reads
// "broker policy changed".
func FormatScopeSummaryCounts(cs *ScopeChangeSet) []string {
	if cs.IsEmpty() {
		return nil
	}
	var out []string
	for _, b := range cs.Brokers {
		var clauses []string
		noun := b.ResourceKind
		if n := len(b.Added); n > 0 {
			clauses = append(clauses, countNounPhrase(n, noun, singularOf(noun))+" added")
		}
		if n := len(b.Removed); n > 0 {
			clauses = append(clauses, countNounPhrase(n, noun, singularOf(noun))+" removed")
		}
		if n := len(b.Moved); n > 0 {
			clauses = append(clauses, fmt.Sprintf("%d now read from a different place", n))
		}
		if n := len(b.AddedGrants); n > 0 {
			clauses = append(clauses, countNounPhrase(n, "grants", "grant")+" added")
		}
		if n := len(b.RemovedGrants); n > 0 {
			clauses = append(clauses, countNounPhrase(n, "grants", "grant")+" removed")
		}
		if len(b.PolicyUpgradeWrites) > 0 {
			clauses = append(clauses, countNounPhrase(len(b.PolicyUpgradeWrites), "policy lines", "policy line")+" added")
		}
		if len(clauses) == 0 {
			if b.Declaration.Kind == DeclNone {
				continue
			}
			clauses = append(clauses, "broker policy changed")
		}
		out = append(out, termsafe.Visible(b.Label)+": "+strings.Join(clauses, ", "))
	}
	return out
}

func singularOf(noun string) string {
	switch noun {
	case resourceKindRepositories:
		return "repository"
	case resourceKindResources:
		return "resource"
	}
	return noun
}

// countNounPhrase is "1 repository" or "3 repositories" with the right singular or plural.
func countNounPhrase(n int, plural, singular string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, plural)
}

// originLine is the provenance of one or more origins, joined; "" when there are none.
func originLine(origins []ScopeOrigin) string {
	var parts []string
	for _, o := range origins {
		if o != nil {
			parts = append(parts, o.originText())
		}
	}
	return strings.Join(parts, "; ")
}

func originLineOr(origins []ScopeOrigin, fallback string) string {
	if p := originLine(origins); p != "" {
		return p
	}
	return fallback
}

func notesSuffix(notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return " (" + strings.Join(notes, "; ") + ")"
}

// scopeChangesWithSkipped is the change set for a report, with the gate's skipped-request lines
// attached when the gate asks (the same lines the legacy block shows). Nil when nothing changed.
func scopeChangesWithSkipped(sc scopeOutcome, scope *ScopeCheck) *ScopeChangeSet {
	cs := sc.changeSetIfChanged()
	if cs == nil {
		return nil
	}
	cs.SkippedRequests = brokeredSkippedGateLines(scope)
	return cs
}
