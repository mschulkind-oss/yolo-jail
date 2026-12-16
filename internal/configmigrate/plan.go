package configmigrate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// Target is one file a plan writes.
type Target struct {
	File *File
	// Old is the name moved aside: the physical file, or for a name that is a symlink the link
	// itself, never the file it points at (RC-D41). New is the regular file written (Old's .toml
	// twin for a conversion, Old itself for a respelled TOML file).
	Old, New string
	// Backup is where the original is kept: Old + ".pre-migrate".
	Backup string
	// LinkText is the text of the symlink Old, which Backup keeps unchanged; "" when Old is a
	// regular file.
	LinkText string
	Bytes    []byte
	// Comments is how many comments of the old file the new one carries.
	Comments int
	// Respelled are the include entries rewritten to their twins.
	Respelled []string
	// Dropped are the written values left out because they are the default.
	Dropped []DroppedDefault
	// Inert are the old keys converted to nothing because no launch reads them.
	Inert []DroppedInert
	// Folded are the facts every model row of a provider repeated, written once in its
	// `every_model` (models.go).
	Folded []FoldedFact
	// Twins are the legacy `wire_id` rows written as `twin_of` their sibling (models.go, MF-D3).
	Twins []Twin
	// Ceiling are the `[allow.<pack>] on_request` kinds a TOML user config gains, rewritten in
	// place, so a converted workspace's requests stand (LG-D16): `allow.<pack>.on_request: <kind>`.
	Ceiling []string
	// Rewrote are the removed setup keys a TOML file rewritten in place converted, each as
	// `<old> → <new>` (withRemovedSetupKeysConverted), and every named write the conversion
	// retains: for a TOML file the lines its `repos` list became (withLegacyReposConverted), for
	// a converted JSONC file each `repos.<name>.requests.<source>.<capability>` line it writes,
	// with its repository and the old keys it was made from (retainedNamedWrites).
	Rewrote []string
	// Unaliased are the providers this file's conversion gave variants and no alias: each is
	// selected as provider/variant only, and the transcript names the alias command (RC-D62).
	Unaliased []UnaliasedProvider
	// brokerSources are the broker sources whose old spelling this target rewrites in a project
	// file: the sources the before side projects under their old reach (addWorkspaceBrokerGrantsBySource).
	brokerSources []string
}

// UnaliasedProvider is a provider a conversion wrote variants for, in a file that gives it no
// alias (RC-D62).
type UnaliasedProvider struct {
	Provider string
	Variants []string
}

// unaliasedProviders groups the variants lowerProfiles wrote by provider, keeping those whose
// converted file writes no providers.<provider>.alias.
func unaliasedProviders(values *jsonx.OrderedMap, variants [][2]string) []UnaliasedProvider {
	var out []UnaliasedProvider
	index := map[string]int{}
	for _, pv := range variants {
		if _, aliased := get(values, []string{"providers", pv[0], "alias"}); aliased {
			continue
		}
		i, ok := index[pv[0]]
		if !ok {
			i = len(out)
			index[pv[0]] = i
			out = append(out, UnaliasedProvider{Provider: pv[0]})
		}
		out[i].Variants = append(out[i].Variants, pv[1])
	}
	return out
}

// DerivedVendor is one model the launch after migration carries a `vendor` for that the old
// config left unsaid: its id names the maker, which a readable row infers and a legacy row did
// not (model-facts-migration.md MF-D5). The proof compares it as derived; the transcript names it.
type DerivedVendor struct {
	Provider, Model, Vendor string
}

// Difference is one key on which the old and the converted config disagree.
type Difference struct {
	// Layer is "user config", "project config" or "user and project config merged".
	Layer string
	Path  string
	// Before and After are compact JSON, "(absent)" when the key is not there.
	Before, After string
	// Next is the step that makes this line agree, where the layer knows one ("" otherwise).
	Next string
}

// RecordState is what a migration does to one record only yolo reads.
type RecordState uint8

const (
	// RecordAbsent: there is no record, so nothing to respell.
	RecordAbsent RecordState = iota + 1
	// RecordRespell: the record holds exactly what the old files say; Apply rewrites it to what
	// the new files say, so the next launch sees no change.
	RecordRespell
	// RecordLeft: the record is left as it is, and that workspace prompts once.
	RecordLeft
)

// Record is one record only yolo reads (config-migration.md §4 item 5).
type Record struct {
	// Kind is "approval record" or "boot baseline".
	Kind  string
	Path  string
	State RecordState
	// Why says why a record is left.
	Why string

	before string
	// setup is the setup a boot baseline belongs to (named-setups-plan.md SUP-D37): each setup's
	// jail keeps its own, under .yolo/setups/<setup>.
	setup string
}

// MigrationPlan is everything one migration would do, and its proof.
type MigrationPlan struct {
	Graph       *Graph
	Targets     []Target
	Unreachable []Missing
	// Equal is the equality verdict: the effective config before and after, as canonical JSON.
	Equal       bool
	Differences []Difference
	// NotConverted are the old keys with no lossless TOML spelling here.
	NotConverted []NotConverted
	// CanonicalBytes is the size of the canonical JSON the verdict compared.
	CanonicalBytes int
	Records        []Record
	// Ignores keep each converted file out of commits as git kept its old name out.
	Ignores []Ignore
	// DerivedVendors are the models whose `vendor` the proof compared as derived (MF-D5).
	DerivedVendors []DerivedVendor
	// Patterns are the ref patterns the conversion wrote as requests, each as
	// `requests.<source>.<capability> "<pattern>"`, which the transcript notes once (RC-D60).
	Patterns []string
	// Refused is the launch config gate's refusal of the converted files (RC-D44); Apply
	// refuses a plan that holds one.
	Refused error
	// Renames are the packs the converted `packs` name differently, proved to be the same packs by
	// what the launch reads (packRenames). Apply moves every record keyed by the old name.
	Renames []PackRename
	// Unchecked are the launch checks the gate could not run in full on this machine, and why.
	Unchecked []string
	// GrantStandings are the loophole grant standings the proof compared, per workspace, pack and
	// kind, as the converted files and record read (loopholegrants.go).
	GrantStandings map[string]map[string]map[string]string
	// Carries are the switch files and approved snapshots Apply carries into approval records.
	Carries []CarriedSwitch

	canonical canonicalSet
}

// InequalityError is Plan's refusal: the converted files would not say what the old ones say.
type InequalityError struct{ Plan *MigrationPlan }

func (e *InequalityError) Error() string {
	var b strings.Builder
	b.WriteString("yolo wrote nothing, because the converted config would not mean the same as the old one:")
	for _, d := range e.Plan.Differences {
		fmt.Fprintf(&b, "\n  %s: %s\n    - %s\n    + %s", d.Layer, d.Path, d.Before, d.After)
		if d.Next != "" {
			fmt.Fprintf(&b, "\n    next: %s", d.Next)
		}
	}
	writeNotConverted(&b, e.Plan.NotConverted)
	b.WriteString("\nChange the old files as each line says, then run `yolo config migrate` again. Or leave them, because yolo still reads them.")
	return b.String()
}

func writeNotConverted(b *strings.Builder, items []NotConverted) {
	for _, nc := range items {
		where := nc.Path
		if nc.File != "" {
			where = nc.File + ": " + nc.Path
		}
		fmt.Fprintf(b, "\n  not converted: %s — %s", where, nc.Reason)
	}
}

// canonicalSet is one side of the equality check.
type canonicalSet struct {
	user, project, composed string
	// env is the ordered entry list the launch's env resolver walks over the merged read
	// (config.EnvEntries), whichever spelling carries it. The per-scope comparison above checks
	// the lowered keys; this checks what the launch resolves from them, without reading a file.
	env string
	// providers is the provider table a launch resolves from the merged read (providerTable):
	// the config layers compare the model rows with every fold undone, and this is what proves a
	// converted row or a fold means what the old rows meant.
	providers string
	// grants is what the user config grants each broker (brokerGrants): the user layer compares
	// `brokered` lowered to `allow`, and this is what proves the brokers read the same grants.
	// It carries what the workspace config asks each broker for too (addWorkspaceBrokerGrants).
	grants string
	// activation is which loopholes a launch runs and with which settings (loopholeActivation).
	activation string
}

// Plan converts every old file of g and proves the result says what the old files say. A plan
// that does not prove equal is returned with an *InequalityError, and Apply refuses it.
//
// A fold into `every_model` is made only while the proof holds (config-migration.md §4 item 4):
// a plan with folds whose provider table differs is planned again without them, and that plan's
// verdict is the answer.
//
// A legacy `wire_id` twin is written as `twin_of` its sibling the same way (model-facts-migration.md
// MF-D3): a plan with twins whose provider table still differs once the folds are dropped is
// planned again with each twin keeping `wire_id`, first with the folds and then without.
func Plan(g *Graph) (*MigrationPlan, error) {
	opts := planOptions{fold: true, twinOf: true}
	p, err := planWith(g, opts)
	var ineq *InequalityError
	if errors.As(err, &ineq) && p.differsIn(providerTableLayer) {
		twinned := p.twinned()
		if p.folded() {
			opts.fold = false
			p, err = planWith(g, opts)
		}
		if errors.As(err, &ineq) && twinned && p.differsIn(providerTableLayer) {
			opts.twinOf, opts.fold = false, true
			p, err = planWith(g, opts)
			if errors.As(err, &ineq) && p.folded() && p.differsIn(providerTableLayer) {
				opts.fold = false
				p, err = planWith(g, opts)
			}
		}
	}
	return p, err
}

// planOptions are the conversions a plan makes only while the proof holds.
type planOptions struct {
	fold, twinOf bool
	// legacyBrokerSources are the broker sources whose old spelling a conversion rewrites in a
	// project file. The BEFORE side projects exactly these as the old file reached them, the
	// unqualified request lines on every remote, so the proof compares the grants the old file
	// gave (addWorkspaceBrokerGrantsBySource). Every other source projects as the new file does.
	legacyBrokerSources map[string]bool
}

// providerTableLayer is the equality check's layer for the provider table a launch resolves.
const providerTableLayer = "the provider table the launch resolves"

// envLayer is the equality check's layer for the environment a launch resolves.
const envLayer = "the environment the launch resolves"

func (p *MigrationPlan) twinned() bool {
	for _, t := range p.Targets {
		if len(t.Twins) > 0 {
			return true
		}
	}
	return false
}

func (p *MigrationPlan) folded() bool {
	for _, t := range p.Targets {
		if len(t.Folded) > 0 {
			return true
		}
	}
	return false
}

func (p *MigrationPlan) differsIn(layer string) bool {
	for _, d := range p.Differences {
		if d.Layer == layer {
			return true
		}
	}
	return false
}

func planWith(g *Graph, opts planOptions) (*MigrationPlan, error) {
	p := &MigrationPlan{Graph: g, Unreachable: append([]Missing(nil), g.Unreachable...)}
	// Every shipped pack, for the provider table both sides are proved against: a pack's own
	// model aliases are what a fold into `every_model` could reach (models.go).
	packs := packload.Embedded()
	remotes := workspaceRemotes(g.Request.Workspace)
	view := userViewOf(g)
	view.setupFile = g.UserSetupFile()
	view.needed = neededPacks(view.packs, packs)
	// The loophole rows read what the launch's validator reads (config.UserScopeSelectedPacks):
	// the shipped packs, and every configured pack the user selects, whose legacy manifest the
	// window reads (docs/reference/config/rulings.md LC-D10). A --user-layer reads the shipped
	// set alone, as planLoopholeGrants projects nothing for one.
	loopholeSource := packs
	if g.layer == nil {
		configured, _ := config.UserScopeSelectedPacks()
		loopholeSource = view.addConfiguredPacks(packs, configured, g.userTop != nil && g.userTop.Role == RoleConvert)
	}
	view.loopholePacks = shippedLoopholePacks(loopholeSource)
	planLoopholeGrants(g, view, loopholeSource)
	p.Carries = view.grants.carries
	// A TOML project file written under the legacy user config names a configured pack by its
	// legacy name; the converted user config names it by where it comes from, so the file is
	// respelled with it (LC-D10's corpus: a workspace converted alone first, LC-D13).
	if len(view.renamedPacks) > 0 {
		for _, f := range g.Files {
			if f.Role == RoleRead && f.Scope == ScopeProject && f.doc != nil && len(renamedRequests(f.doc.Values, view.renamedPacks)) > 0 {
				f.Role, f.packRenames = RoleRespell, view.renamedPacks
			}
		}
	}
	if len(view.grants.tomlCeiling) > 0 && g.userTop.Role == RoleRead {
		// The TOML user config gains the ceiling lines the converted workspace needs (LG-D16),
		// rewritten in place as a respelled file is.
		g.userTop.Role = RoleRespell
	}
	declarations, err := shippedBrokers()
	if err != nil {
		return nil, err
	}
	legacy := g.legacyReposOf(workspaceRemoteNames(g.Request.Workspace), declarations)
	newBytes := map[*File][]byte{}
	writers := writerCounts{}
	// setupLeft counts the keys named setups replace that TOML files hold and this migration
	// leaves: as a JSONC file's, each refuses the migration naming its own next step (SUP-D17).
	setupLeft := 0
	for _, f := range g.Files {
		switch f.Role {
		case RoleConvert:
			writers.add(lower(f.doc.Values, loweringContext{scope: f.Scope, remotes: remotes, user: view, twinOf: opts.twinOf, repos: &legacy}, f.Logical).values)
		default:
			writers.add(f.doc.Values)
		}
	}
	for _, f := range g.Files {
		switch f.Role {
		case RoleConvert:
			t, skipped, err := convertFile(g, f, remotes, view, writers, opts, &legacy)
			if err != nil {
				return nil, err
			}
			p.NotConverted = append(p.NotConverted, skipped...)
			p.Targets = append(p.Targets, t)
			newBytes[f] = t.Bytes
		case RoleRespell:
			t, err := respellFile(g, f)
			if err != nil {
				return nil, err
			}
			if f.removedKeys {
				var skipped []NotConverted
				if t.Bytes, t.Rewrote, skipped, err = withRemovedSetupKeysConverted(t.Bytes, f.Logical, g.UserSetupFile()); err != nil {
					return nil, fmt.Errorf("%s: convert the keys setups replace: %w", f.Logical, err)
				}
				p.NotConverted = append(p.NotConverted, skipped...)
				setupLeft += len(skipped)
			}
			if f.legacyRepos {
				var rewrote []string
				var skipped []NotConverted
				before := t.Bytes
				if t.Bytes, rewrote, skipped, err = withLegacyReposConverted(t.Bytes, f.Logical, &legacy); err != nil {
					return nil, fmt.Errorf("%s: convert the repos lists: %w", f.Logical, err)
				}
				t.brokerSources = rewrittenRepoSources(before, t.Bytes)
				t.Rewrote = append(t.Rewrote, rewrote...)
				p.NotConverted = append(p.NotConverted, skipped...)
			}
			if len(f.packRenames) > 0 {
				if t.Bytes, err = withRenamedPackRequests(t.Bytes, f.packRenames); err != nil {
					return nil, fmt.Errorf("%s: respell the renamed packs' requests: %w", f.Logical, err)
				}
			}
			if f == g.userTop && len(view.grants.tomlCeiling) > 0 {
				if t.Bytes, t.Ceiling, err = withCeilingLines(t.Bytes, view.grants.tomlCeiling); err != nil {
					return nil, fmt.Errorf("%s: write the access lines the converted workspace needs: %w", f.Logical, err)
				}
			}
			p.Targets = append(p.Targets, t)
			newBytes[f] = t.Bytes
		default:
			if f.retainedRepo.Reason != "" {
				p.NotConverted = append(p.NotConverted, f.retainedRepo)
			}
			newBytes[f] = f.Bytes
		}
	}
	left := removedSetupKeysLeft(g)
	p.NotConverted = append(p.NotConverted, left...)
	setupLeft += len(left)
	// A TOML file rewritten for a removed setup key changes what it says, so it is proved like
	// a converted file: the before side lowers the key as a JSONC file's is (SUP-D17).
	if len(g.Old()) == 0 && len(g.Rewritten()) == 0 {
		if setupLeft > 0 {
			return p, &InequalityError{Plan: p}
		}
		p.Equal = true
		return p, nil
	}
	if err := p.preflight(); err != nil {
		return nil, err
	}
	// A layer's side is the user config with the layer merged over it, before and after; the
	// user config itself is read where it is, and no workspace is read (a layer is user scope).
	userBefore, layerBefore, workspaceBefore := oldTop(g), "", g.Request.Workspace
	if g.layer != nil {
		userBefore, layerBefore, workspaceBefore = g.Request.baseUserTop(), g.layer.Logical, ""
	}
	// The workspace's config is rewritten only when a target writes it; the before side then
	// reads the old reach. A file no target writes keeps the projection both sides share.
	beforeOpts := opts
	beforeOpts.legacyBrokerSources = map[string]bool{}
	for _, t := range p.Targets {
		if t.File != nil && t.File.Scope == ScopeProject {
			for _, source := range t.brokerSources {
				beforeOpts.legacyBrokerSources[source] = true
			}
		}
	}
	before, err := readCanonical(g, userBefore, layerBefore, workspaceBefore, remotes, view, "", true, beforeOpts, packs)
	if err != nil {
		return nil, fmt.Errorf("read the old config: %w", err)
	}
	mirror, err := paths.MkdirTemp("yolo-config-migrate-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(mirror)
	if resolved, err := filepath.EvalSymlinks(mirror); err == nil {
		mirror = resolved
	}
	userTop, workspace, err := writeMirror(mirror, g, newBytes)
	if err != nil {
		return nil, fmt.Errorf("stage the converted files: %w", err)
	}
	layerAfter := ""
	if g.layer != nil {
		userTop, layerAfter, workspace = g.Request.baseUserTop(), filepath.Join(mirror, twinPath(g.layer.Logical)), ""
	}
	if userTop == "" {
		// A workspace converted alone reads over the same user config on both sides (LC-D13).
		userTop = g.baseUser
	}
	after, err := readCanonical(g, userTop, layerAfter, workspace, nil, view, mirror, false, planOptions{}, packs)
	if err != nil {
		return nil, fmt.Errorf("the converted files would not read: %w; nothing was written", err)
	}
	p.canonical = after.set
	if g.userTop == nil && g.baseUser != "" {
		// The read-back after Apply reads the files as written, over the base user config read
		// as it is (LC-D13), so the hash it checks is of that read.
		raw, err := readCanonical(nil, userTop, layerAfter, workspace, nil, nil, mirror, false, planOptions{}, packs)
		if err != nil {
			return nil, fmt.Errorf("the converted files would not read: %w; nothing was written", err)
		}
		p.canonical = raw.set
	}
	p.CanonicalBytes = len(after.set.composed)
	p.Differences = append(p.Differences, diffValues("user config", before.user, after.user)...)
	p.Differences = append(p.Differences, diffValues("project config", before.project, after.project)...)
	p.Differences = append(p.Differences, diffValues("user and project config merged", before.composed, after.composed)...)
	p.Differences = append(p.Differences, diffValues(envLayer, before.env, after.env)...)
	p.Differences = append(p.Differences, diffValues(providerTableLayer, before.providers, after.providers)...)
	p.Differences = append(p.Differences, workspaceGrantNextSteps(diffValues(brokerGrantsLayer, before.grants, after.grants))...)
	p.Differences = append(p.Differences, activationNextSteps(diffValues(loopholeActivationLayer, before.activation, after.activation), view.loopholePacks)...)
	beforeStandings, _, _ := loopholeStandings(view.grants, before.grantUser, before.grantWorkspace, before.grantLegacyUser, false)
	afterStandings, standingTexts, withheld := loopholeStandings(view.grants, after.grantUser, after.grantWorkspace, after.grantLegacyUser, true)
	standingDiffs := standingNextSteps(diffValues(loopholeStandingLayer, beforeStandings, afterStandings), withheld)
	p.Differences = append(p.Differences, standingDiffs...)
	p.GrantStandings = standingTexts
	p.DerivedVendors = derivedOnlyBefore(before.derived, after.derived)
	if declarations, err := shippedBrokers(); err == nil {
		p.Patterns = convertedPatterns(before.grantWorkspace, after.grantWorkspace, declarations)
	}
	p.Equal = before.set == after.set && len(standingDiffs) == 0 && setupLeft == 0
	if g.Request.Workspace != "" && len(g.project) > 0 {
		p.Records = planRecords(g.Request.Workspace)
	}
	if !p.Equal {
		return p, &InequalityError{Plan: p}
	}
	p.Ignores = planIgnores(g, p.Targets)
	// The equality proof lowers both sides the same way, so it cannot see a spelling the readable
	// reader refuses: run the launch's own config gate over the converted files before any
	// original is touched (RC-D44).
	if err := p.gate(); err != nil {
		p.Refused = err
		return p, err
	}
	return p, nil
}

func oldTop(g *Graph) string {
	if g.userTop == nil {
		return g.baseUser
	}
	return g.userTop.Logical
}

// convertFile makes one old file's TOML.
func convertFile(g *Graph, f *File, remotes []string, view *userView, writers writerCounts, opts planOptions, repos *legacyRepos) (Target, []NotConverted, error) {
	l := lower(f.doc.Values, loweringContext{scope: f.Scope, remotes: remotes, user: view, twinOf: opts.twinOf, repos: repos}, f.Logical)
	dropped := dropDefaults(l.values, writers)
	l.inert = append(l.inert, dropNullDefaults(l.values, f.doc.Values, writers)...)
	l.inert = append(l.inert, dropInertEmptyLists(l.values, f.doc.Values, l.origins)...)
	var folded []FoldedFact
	if opts.fold {
		folded = foldEveryModel(l.values)
	}
	var respelled []string
	if value, ok := l.values.Get("include_if_found"); ok {
		list, _ := value.([]any)
		out := make([]any, len(list))
		copy(out, list)
		for _, edge := range f.includes {
			if edge.child != nil && edge.child.Role == RoleConvert && edge.index < len(out) {
				out[edge.index] = twinName(edge.entry)
				respelled = append(respelled, edge.entry)
			}
		}
		l.values.Set("include_if_found", out)
	}
	comments := oldComments(f.doc)
	anchor := func(newPath []string) (configdoc.Span, bool) {
		for n := len(newPath); n > 0; n-- {
			origin, ok := l.origins[strings.Join(newPath[:n], "\x00")]
			if !ok {
				continue
			}
			steps := make([]configdoc.Step, 0, len(origin)+len(newPath)-n)
			for _, k := range origin {
				steps = append(steps, configdoc.Step{Key: k})
			}
			for _, k := range newPath[n:] {
				steps = append(steps, configdoc.Step{Key: k})
			}
			if span, found, err := f.doc.Index.Member(steps...); err == nil && found {
				return span, true
			}
			if span, found, err := f.doc.Index.Member(steps[:len(origin)]...); err == nil && found {
				return span, true
			}
			return configdoc.Span{}, false
		}
		return configdoc.Span{}, false
	}
	data, err := encodeTOML(l.values, comments, rootObjectOpen(f.doc), anchor)
	if err != nil {
		return Target{}, nil, fmt.Errorf("%s: %w", f.Logical, err)
	}
	t, err := targetFor(g, f)
	if err != nil {
		return Target{}, nil, err
	}
	t.Bytes, t.Comments, t.Respelled, t.Dropped, t.Folded, t.Twins = data, len(comments), respelled, dropped, folded, l.twins
	t.Inert = l.inert
	t.Unaliased = unaliasedProviders(l.values, l.variants)
	if f.Scope == ScopeProject {
		t.brokerSources = oldSpellingSources(f)
		t.Rewrote = retainedNamedWrites(l.values, l.named, repos)
	}
	return t, l.skipped, nil
}

// oldSpellingSources are the broker sources a JSONC project file spells in its old form: each
// source named by its `brokered` or `requests` table. The whole file is rewritten, so the unqualified
// lines of every such source change meaning (GW-D79), not only its converted grants.
func oldSpellingSources(f *File) []string {
	var out []string
	seen := map[string]bool{}
	for _, key := range []string{"brokered", "requests"} {
		table, ok := mapAt(f.doc.Values, key)
		if !ok {
			continue
		}
		for _, source := range table.Keys() {
			if !seen[source] {
				seen[source] = true
				out = append(out, source)
			}
		}
	}
	return out
}

// rewrittenRepoSources are the sources whose `requests.<source>.repos` list withLegacyReposConverted
// changed: the list before and after differ, which holds exactly when an entry became a named table.
func rewrittenRepoSources(before, after []byte) []string {
	var out []string
	for _, source := range legacyRepoSources(before) {
		if repoListOf(before, source) != repoListOf(after, source) {
			out = append(out, source)
		}
	}
	return out
}

// repoListOf is the `requests.<source>.repos` value of a TOML document, "" when it has none.
func repoListOf(data []byte, source string) string {
	doc, err := configdoc.Parse(data, configdoc.TOML)
	if err != nil {
		return "<unparseable>"
	}
	requests, _ := mapAt(doc.Values, "requests")
	table, _ := mapAt(requests, source)
	list, ok := table.Get("repos")
	if !ok {
		return ""
	}
	return jsonx.MustDumpsCompact(list)
}

// respellFile rewrites a TOML file's include entries that name a converted file, byte for byte
// everywhere else.
func respellFile(g *Graph, f *File) (Target, error) {
	data := append([]byte(nil), f.Bytes...)
	type splice struct {
		span configdoc.Span
		text []byte
	}
	var splices []splice
	var respelled []string
	for _, edge := range f.includes {
		if edge.child == nil || edge.child.Role != RoleConvert {
			continue
		}
		span, ok, err := f.doc.Index.Value(configdoc.Step{Key: "include_if_found"}, configdoc.Step{Index: edge.index, IsIndex: true})
		if err != nil || !ok {
			return Target{}, fmt.Errorf("%s: cannot locate include_if_found[%d]", f.Logical, edge.index)
		}
		text, err := configdoc.EncodeValue(twinName(edge.entry), configdoc.TOML)
		if err != nil {
			return Target{}, err
		}
		splices = append(splices, splice{span: span, text: text})
		respelled = append(respelled, edge.entry)
	}
	sort.Slice(splices, func(i, j int) bool { return splices[i].span.Start > splices[j].span.Start })
	for _, s := range splices {
		data = append(data[:s.span.Start:s.span.Start], append(append([]byte(nil), s.text...), data[s.span.End:]...)...)
	}
	t, err := targetFor(g, f)
	if err != nil {
		return Target{}, err
	}
	t.Bytes, t.Comments, t.Respelled = data, len(f.doc.Index.Comments()), respelled
	return t, nil
}

// withRemovedSetupKeysConverted rewrites a user-scope TOML file's keys named setups replace
// through the byte-preserving editor `yolo config` uses, as the lowering converts a JSONC file's
// (lowerRemovedSetupKey): a value naming one setup is written as `setup` unless the file already
// or any other user file (setupFile, Graph.UserSetupFile) already writes one, the default
// `confinement = "jail"` is dropped, and every other value is left with its refusal as the reason.
func withRemovedSetupKeysConverted(data []byte, logical, setupFile string) ([]byte, []string, []NotConverted, error) {
	var rewrote []string
	var skipped []NotConverted
	for _, key := range config.RemovedSetupKeys {
		doc, err := configdoc.Parse(data, configdoc.TOML)
		if err != nil {
			return nil, nil, nil, err
		}
		value, ok := doc.Values.Get(key)
		if !ok {
			continue
		}
		var mutations []configedit.Mutation
		line := fmt.Sprintf("%s = %s", key, jsonx.MustDumpsCompact(value))
		switch name := config.SetupForRemovedKey(key, value); {
		case name != "":
			if setupFile != "" {
				skipped = append(skipped, NotConverted{File: logical, Path: key, Reason: setupWrittenReason(key, setupFile)})
				continue
			}
			mutations = append(mutations, configedit.Mutation{Action: configedit.Add, Path: []configdoc.Step{{Key: "setup"}}, Value: name})
			rewrote = append(rewrote, fmt.Sprintf("%s → setup = %q", line, name))
		case config.RemovedConfinementIsDefault(key, value):
			rewrote = append(rewrote, line+" → dropped: it named the default, which an unset `setup` selects")
		default:
			skipped = append(skipped, NotConverted{File: logical, Path: key, Reason: config.RemovedSetupKeyMessage(key, value, "--user")})
			continue
		}
		mutations = append(mutations, configedit.Mutation{Action: configedit.Remove, Path: []configdoc.Step{{Key: key}}})
		for _, m := range mutations {
			edit, err := configedit.PlanEdit(data, configdoc.TOML, m)
			if err != nil {
				return nil, nil, nil, err
			}
			data = edit.Updated
		}
	}
	return data, rewrote, skipped, nil
}

// removedSetupKeysLeft is the not-converted line of every key named setups replace that a TOML
// file holds and the migration leaves (a project's, or a user value naming no one setup), so a
// migration over such a file says what it left and why. A file rewritten in place reports its
// own (withRemovedSetupKeysConverted).
func removedSetupKeysLeft(g *Graph) []NotConverted {
	var out []NotConverted
	setupFile := g.UserSetupFile()
	for _, f := range g.Files {
		if f.doc == nil || (f.Role != RoleRead && f.Role != RoleRespell) || f.removedKeys {
			continue
		}
		for _, key := range config.RemovedSetupKeys {
			value, ok := f.doc.Values.Get(key)
			if !ok {
				continue
			}
			if f.Scope == ScopeUser && setupFile != "" && config.SetupForRemovedKey(key, value) != "" {
				// Converting it would write a second `setup`; the one written decides.
				out = append(out, NotConverted{File: f.Logical, Path: key, Reason: setupWrittenReason(key, setupFile)})
				continue
			}
			flag := "--user"
			if f.Scope != ScopeUser {
				flag = "--project"
				if strings.HasPrefix(filepath.Base(f.Logical), "yolo-jail.local.") {
					flag = "--local"
				}
			}
			out = append(out, NotConverted{File: f.Logical, Path: key, Reason: config.RemovedSetupKeyMessage(key, value, flag)})
		}
	}
	return out
}

// withCeilingLines adds ceiling's kinds to each pack's `[allow.<pack>] on_request` list in the
// TOML document data, through the byte-preserving editor `yolo config` uses: appended to a list
// the file writes, else written as a new key (and table). It returns the new bytes and the lines
// added, in pack order.
func withCeilingLines(data []byte, ceiling map[string][]string) ([]byte, []string, error) {
	packs := make([]string, 0, len(ceiling))
	for pack := range ceiling {
		packs = append(packs, pack)
	}
	sort.Strings(packs)
	// A table the file writes is edited before a new one is appended after it, so each key lands
	// in its own table's lines.
	if doc, err := configdoc.Parse(data, configdoc.TOML); err == nil {
		allow, _ := mapAt(doc.Values, "allow")
		written := func(pack string) bool { _, has := tableGet(allow, pack); return has }
		sort.SliceStable(packs, func(i, j int) bool { return written(packs[i]) && !written(packs[j]) })
	}
	var lines []string
	for _, pack := range packs {
		path := []configdoc.Step{{Key: "allow"}, {Key: pack}, {Key: "on_request"}}
		doc, err := configdoc.Parse(data, configdoc.TOML)
		if err != nil {
			return nil, nil, err
		}
		_, has, err := doc.Index.Value(path...)
		if err != nil {
			return nil, nil, err
		}
		var mutations []configedit.Mutation
		if has {
			for _, kind := range ceiling[pack] {
				mutations = append(mutations, configedit.Mutation{Action: configedit.Append, Path: path, Value: kind})
			}
		} else {
			list := make([]any, 0, len(ceiling[pack]))
			for _, kind := range ceiling[pack] {
				list = append(list, kind)
			}
			mutations = append(mutations, configedit.Mutation{Action: configedit.Add, Path: path, Value: list})
		}
		for _, m := range mutations {
			edit, err := configedit.PlanEdit(data, configdoc.TOML, m)
			if err != nil {
				return nil, nil, err
			}
			data = edit.Updated
		}
		for _, kind := range ceiling[pack] {
			lines = append(lines, "allow."+pack+".on_request: "+kind)
		}
	}
	return data, lines, nil
}

// targetFor is where a file's migration reads, writes and keeps the original. A name that is a
// symlink is never written through: the link moves to its backup name, its text unchanged, and
// the converted file is a regular file beside it; the file it points at, and that file's
// directory, are not touched (RC-D41, the owner's ruling of 2026-11-01). However many links lie
// between, only the user's own link moves, so a link to a link needs no refusal.
// BackupPath is where a migration keeps oldPath's original: under
// <workspace>/.yolo/pre-migrate/<relpath>.pre-migrate for files inside workspace, and
// <oldPath>.pre-migrate beside the original for everything else (user-scope files, files outside
// workspace).
func BackupPath(workspace, oldPath string) string {
	if workspace != "" {
		if rel, ok := relInsideWorkspace(workspace, oldPath); ok {
			return filepath.Join(workspace, ".yolo", "pre-migrate", rel+".pre-migrate")
		}
		if resolvedWS, err := filepath.EvalSymlinks(workspace); err == nil && resolvedWS != workspace {
			if rel, ok := relInsideWorkspace(resolvedWS, oldPath); ok {
				return filepath.Join(workspace, ".yolo", "pre-migrate", rel+".pre-migrate")
			}
		}
	}
	return oldPath + ".pre-migrate"
}

// IsWorkspaceBackup reports whether backupPath lies inside <workspace>/.yolo/pre-migrate/.
func IsWorkspaceBackup(workspace, backupPath string) bool {
	if workspace == "" {
		return false
	}
	preMigrateDir := filepath.Join(workspace, ".yolo", "pre-migrate")
	rel, err := filepath.Rel(preMigrateDir, backupPath)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func relInsideWorkspace(workspace, path string) (string, bool) {
	rel, err := filepath.Rel(workspace, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	if rel == ".yolo" || strings.HasPrefix(rel, ".yolo"+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

func targetFor(g *Graph, f *File) (Target, error) {
	t := Target{File: f, Old: f.oldPath(), New: f.newPath()}
	t.Backup = BackupPath(g.Request.Workspace, t.Old)
	if f.writesThroughLink() {
		// Written through: Old is the link's resolved target, replaced atomically beside itself
		// as `yolo config set` replaces it (configedit's EvalSymlinks), and the link stays.
		return t, nil
	}
	if !f.IsSymlink() {
		if filepath.Dir(f.Physical) != resolvedDir(f.Logical) {
			return Target{}, fmt.Errorf("%s does not resolve beside its own name; point its link at the file itself, then run `yolo config migrate` again", f.Logical)
		}
		return t, nil
	}
	text, err := os.Readlink(f.Logical)
	if err != nil {
		return Target{}, err
	}
	t.LinkText = text
	// An include's own include entries are read beside the file it physically is; written as a
	// regular file beside the link, they would read something else.
	if f.Via != "" && len(f.includes) > 0 && filepath.Dir(f.Physical) != filepath.Dir(t.New) {
		return Target{}, fmt.Errorf("%s is a link to %s, and the include_if_found entries in it are read beside %s. "+
			"The converted file is written as a regular file beside the link, where they would read something else, so nothing was changed. "+
			"Make those entries absolute paths, or replace the link with a copy of the file, then run `yolo config migrate` again",
			f.Logical, f.Physical, filepath.Dir(f.Physical))
	}
	return t, nil
}

// preflight refuses, before anything is written, every collision a write would meet.
func (p *MigrationPlan) preflight() error {
	claimed := map[string]string{}
	claim := func(path, by string) error {
		if prior, ok := claimed[path]; ok {
			return fmt.Errorf("%s and %s would both write %s; rename one of them, then run `yolo config migrate` again", prior, by, path)
		}
		claimed[path] = by
		return nil
	}
	var problems []string
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	for _, t := range p.Targets {
		if t.New != t.Old {
			if err := claim(t.New, t.File.Logical); err != nil {
				return err
			}
			if exists(t.New) {
				problems = append(problems, t.New+" already exists")
			}
		}
		if err := claim(t.Backup, t.File.Logical); err != nil {
			return err
		}
		if exists(t.Backup) {
			problems = append(problems, t.Backup+" already exists")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("nothing was written, because %s; move each aside (for example to <name>.backup), then run `yolo config migrate` again", strings.Join(problems, ", and "))
	}
	return nil
}

// writeMirror stages the converted graph under root at the path each file has once migrated
// (File.newPath), with links wherever the reader's join of an entry reaches that file through a
// link that will still be there, and returns the staged user top-level file and workspace.
func writeMirror(root string, g *Graph, content map[*File][]byte) (userTop, workspace string, err error) {
	at := func(path string) string { return filepath.Join(root, path) }
	newPhysical := func(f *File) string { return f.newPath() }
	newLogical := func(f *File) string {
		if f.Role == RoleConvert {
			return twinPath(f.Logical)
		}
		return f.Logical
	}
	link := func(name string, f *File) error {
		if at(name) == at(newPhysical(f)) {
			return nil
		}
		// A file the migration writes is reached afterwards only by a name whose directory
		// resolves to where it is written: a moved link is gone, and no link is made to
		// stand in for it (RC-D41). A file it leaves alone is reached as before.
		if f.Role != RoleRead && !f.writesThroughLink() && filepath.Join(resolvedDir(name), filepath.Base(name)) != newPhysical(f) {
			return nil
		}
		if _, err := os.Lstat(at(name)); err == nil {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(at(name)), 0o755); err != nil {
			return err
		}
		return os.Symlink(at(newPhysical(f)), at(name))
	}
	for _, f := range g.Files {
		if err := os.MkdirAll(filepath.Dir(at(newPhysical(f))), 0o755); err != nil {
			return "", "", err
		}
		if err := os.WriteFile(at(newPhysical(f)), content[f], 0o644); err != nil {
			return "", "", err
		}
	}
	for _, f := range g.Files {
		base := filepath.Dir(newPhysical(f))
		if f.Via == "" {
			base = filepath.Dir(newLogical(f))
		}
		for _, edge := range f.includes {
			if edge.child == nil {
				continue
			}
			entry := edge.entry
			if edge.child.Role == RoleConvert {
				entry = twinName(entry)
			}
			if err := link(filepath.Join(base, entry), edge.child); err != nil {
				return "", "", err
			}
		}
		if f.Via == "" {
			if err := link(newLogical(f), f); err != nil {
				return "", "", err
			}
		}
	}
	if g.userTop != nil {
		userTop = at(newLogical(g.userTop))
	}
	if g.Request.Workspace != "" {
		workspace = at(g.Request.Workspace)
		if err := os.MkdirAll(workspace, 0o755); err != nil {
			return "", "", err
		}
	}
	return userTop, workspace, nil
}

// sideRead is one side of the equality check, lowered and canonical.
type sideRead struct {
	user, project, composed *jsonx.OrderedMap
	// env is {"entries": config.EnvEntries(merged read)}: the launch's env, in the one form
	// both spellings resolve through.
	env *jsonx.OrderedMap
	// providers is the provider table a launch resolves from the merged read (providerTable).
	providers *jsonx.OrderedMap
	// derived are the vendors providerTable filled in from an id that names its maker (MF-D5).
	derived []DerivedVendor
	// grants is what the user config grants each broker (brokerGrants).
	grants *jsonx.OrderedMap
	// activation is which loopholes the launch runs, with their settings (loopholeActivation).
	activation *jsonx.OrderedMap
	// grantUser and grantWorkspace are the user and workspace configs as read, before any
	// lowering or default: what the loophole grant standings are read from (loopholeStandings).
	grantUser, grantWorkspace *jsonx.OrderedMap
	// grantLegacyUser is whether the side's user config is a legacy JSONC one, whose ceiling the
	// standings read as v0.15.1 held it (config.UserConfigIsLegacy, LC-D14).
	grantLegacyUser bool
	set             canonicalSet
}

// launchEnv is what the launch's env resolver walks over a merged read, as a map diffValues can
// name a difference in.
func launchEnv(composed *jsonx.OrderedMap) *jsonx.OrderedMap {
	out := jsonx.NewOrderedMap()
	out.Set("entries", mergeAdjacentTables(config.EnvEntries(composed)))
	return out
}

// mergeAdjacentTables merges each run of adjacent inline tables into one, a later name winning:
// two tables in a row resolve as one, which is how env.set followed by env.unset says what one
// inline entry said.
func mergeAdjacentTables(entries []any) []any {
	var out []any
	for _, e := range entries {
		table, isTable := e.(*jsonx.OrderedMap)
		if !isTable {
			out = append(out, e)
			continue
		}
		if n := len(out); n > 0 {
			if prev, ok := out[n-1].(*jsonx.OrderedMap); ok {
				for _, k := range table.Keys() {
					v, _ := table.Get(k)
					prev.Set(k, v)
				}
				continue
			}
		}
		out = append(out, jsonx.DeepCopyMap(table))
	}
	return out
}

// loweredRoots are the roots the comparison checks per scope only: their lowering depends on the
// scope that wrote them, which the merged read no longer knows.
var loweredRoots = []string{"env_sources", "env", "brokered", "requests", "allow", "loopholes", "profile", "profiles", "active_provider"}

// addWorkspaceBrokerGrantsBySource is addWorkspaceBrokerGrants with the old reach chosen per
// source: each source in legacy is projected as LegacyWorkspaceBrokerGrantsOf projects it, every
// other declared source as WorkspaceBrokerGrantsOf does. A source's entry is its own, so the two
// calls add disjoint entries.
func addWorkspaceBrokerGrantsBySource(grants, ws *jsonx.OrderedMap, remoteWorkspace string, declarations []config.ReadableBrokerDeclaration, legacy map[string]bool) {
	var affected, rest []config.ReadableBrokerDeclaration
	for _, d := range declarations {
		if legacy[d.Brokered.Source] {
			affected = append(affected, d)
		} else {
			rest = append(rest, d)
		}
	}
	addWorkspaceBrokerGrants(grants, ws, remoteWorkspace, affected, true)
	addWorkspaceBrokerGrants(grants, ws, remoteWorkspace, rest, false)
}

// readCanonical reads one side through the launch's readers (config.ReadMigrationGraph). The old
// side (remotes non-nil or mirror empty) is lowered; the new side is the readers' output with
// the staging root taken back out of every anchored path.
//
// With layer set, the side is the user config at userTop with that --user-layer file merged over
// it (config.ReadMigrationLayer), and workspace is not read.
func readCanonical(g *Graph, userTop, layer, workspace string, remotes []string, view *userView, mirror string, lowerOld bool, opts planOptions, packs []*packload.Pack) (*sideRead, error) {
	var read *config.MigrationGraphRead
	var err error
	if layer != "" {
		read, err = config.ReadMigrationLayer(userTop, layer)
	} else {
		read, err = config.ReadMigrationGraph(userTop, workspace)
	}
	if err != nil {
		return nil, err
	}
	brokers, err := shippedBrokers()
	if err != nil {
		return nil, fmt.Errorf("read the shipped broker declarations: %w", err)
	}
	s := &sideRead{}
	// The workspace's switch file, read once for both sides: the conversion keeps its false
	// switches, so both read the same withdrawals (withdrawnHere).
	switchWS := workspace
	if g != nil && g.Request.Workspace != "" {
		switchWS = g.Request.Workspace
	}
	var switches map[string]bool
	if switchWS != "" {
		switches, _ = switchesOf(switchWS)
	}
	// The side's pack switch is its user config's format. A layer's side names the base by a
	// legacy-spelled path in its directory (Request.baseUserTop), so the format is the file the
	// reader selects there, not that path's extension.
	readable := strings.EqualFold(filepath.Ext(userTop), ".toml") || config.UserConfigIsTOML(userTop)
	// A workspace converted alone over a legacy user config it leaves as it is (LC-D13): both
	// sides of the proof read that one file, so the after side reads it in the before side's
	// spelling. The read-back (g nil) reads it as written, against the raw hash the plan keeps.
	legacyBase := g != nil && g.baseUser != "" && userTop == g.baseUser && layer == "" && !readable
	if lowerOld {
		// The workspace's named-repository state, as the rewrite makes it (convertFile): a JSONC
		// project's repos and grants and a TOML project's repos list lower against the same names.
		var repos *legacyRepos
		if g != nil && workspace != "" {
			in := g.legacyReposOf(workspaceRemoteNames(workspace), brokers)
			repos = &in
		}
		s.user, _ = canonicalOld(read.User, loweringContext{scope: ScopeUser, remotes: remotes, user: view, twinOf: opts.twinOf})
		s.project, _ = canonicalOld(read.Workspace, loweringContext{scope: ScopeProject, remotes: remotes, user: view, twinOf: opts.twinOf, repos: repos})
		twins := fileTwins(map[string]bool{}, read.User, loweringContext{scope: ScopeUser, remotes: remotes, user: view, twinOf: opts.twinOf})
		twins = fileTwins(twins, read.Workspace, loweringContext{scope: ScopeProject, remotes: remotes, user: view, twinOf: opts.twinOf})
		s.composed, _ = canonicalOld(read.Composed, loweringContext{scope: ScopeProject, remotes: remotes, user: view, merged: true, twinOf: opts.twinOf, twinsOnly: twins, repos: repos})
		if view != nil {
			renamePackRequests(s.project, view.renamedPacks)
			renamePackRequests(s.composed, view.renamedPacks)
		}
		if repos != nil {
			// The old `requests.<source>.repos` lists of TOML files, lowered as the rewritten files
			// spell them (lowerLegacyRepos), so the proof compares the same spelling on both sides.
			lowerLegacyRepos(s.project, repos)
			lowerLegacyRepos(s.composed, repos)
		}
		// The OLD spelling as the launch reads it, not its lowering: the proof is that the
		// converted files resolve to the env the old ones resolve to.
		s.env = launchEnv(read.Composed)
		s.providers, s.derived = providerTable(withMovedProviderKeys(read.Composed, s.composed), packs)
		// The OLD user config as the brokers read it, not its lowering.
		s.grants = brokerGrants(read.User, brokers)
		s.activation = loopholeActivation(read.Composed, read.Workspace, switches, readable, packs)
	} else {
		s.user = unmirror(read.User, mirror).(*jsonx.OrderedMap)
		s.project = unmirror(read.Workspace, mirror).(*jsonx.OrderedMap)
		s.composed = unmirror(read.Composed, mirror).(*jsonx.OrderedMap)
		// A legacy file this migration leaves as it is (the base under a layer, an include under
		// --only) still spells its packs as paths, which the old side reads lowered: both sides
		// read them in the spelling the conversion gives them (RC-D58).
		normalizeLegacyPacks(s.user, view)
		normalizeLegacyPacks(s.composed, view)
		if legacyBase {
			// Every layer the before side reads from the old spelling as the launch reads it is
			// read so here too; the user and composed layers are lowered as the before side's are.
			raw := s.composed
			s.user, _ = canonicalOld(s.user, loweringContext{scope: ScopeUser, remotes: remotes, user: view, twinOf: opts.twinOf})
			s.composed, _ = canonicalOld(raw, loweringContext{scope: ScopeProject, remotes: remotes, user: view, merged: true, twinOf: opts.twinOf})
			s.env = launchEnv(raw)
			s.providers, s.derived = providerTable(withMovedProviderKeys(raw, s.composed), packs)
			s.grants = brokerGrants(unmirror(read.User, mirror).(*jsonx.OrderedMap), brokers)
			s.activation = loopholeActivation(raw, read.Workspace, switches, readable, packs)
		} else {
			s.env = launchEnv(s.composed)
			s.providers, s.derived = providerTable(s.composed, packs)
			s.grants = brokerGrants(s.user, brokers)
			s.activation = loopholeActivation(s.composed, read.Workspace, switches, readable, packs)
		}
	}
	if lowerOld {
		s.grantUser, s.grantWorkspace = jsonx.DeepCopyMap(read.User), jsonx.DeepCopyMap(read.Workspace)
		if view != nil {
			// The project file the plan respells for a renamed configured pack reads respelled here
			// too (withRenamedPackRequests), as the after side reads it.
			renamePackRequests(s.grantWorkspace, view.renamedPacks)
		}
	} else {
		s.grantUser, s.grantWorkspace = jsonx.DeepCopyMap(s.user), jsonx.DeepCopyMap(s.project)
		if legacyBase {
			s.grantUser = jsonx.DeepCopyMap(read.User)
		}
	}
	// What the workspace config asks each broker for, whichever spelling asks (RC-D60): the
	// project layer compares the lowered spelling, and this compares the grants the scope
	// projection makes of it. The remotes are the real workspace's: the mirror holds no remotes.
	remoteWorkspace := workspace
	if mirror != "" && strings.HasPrefix(workspace, mirror+string(filepath.Separator)) {
		remoteWorkspace = strings.TrimPrefix(workspace, mirror)
	}
	var legacySources map[string]bool
	if lowerOld {
		legacySources = opts.legacyBrokerSources
	}
	addWorkspaceBrokerGrantsBySource(s.grants, s.grantWorkspace, remoteWorkspace, brokers, legacySources)
	s.grantLegacyUser = !readable && config.UserConfigIsLegacyAt(userTop)
	for _, m := range []*jsonx.OrderedMap{s.user, s.project, s.composed} {
		m.Delete(convertLaterKey)
	}
	for _, root := range loweredRoots {
		s.composed.Delete(root)
	}
	// A default written or left out is one fact, so the proof compares both sides with every
	// default filled, by the table the readers answer from.
	for _, m := range []*jsonx.OrderedMap{s.user, s.project, s.composed} {
		config.ApplyWrittenDefaults(m)
		config.ApplyGPUNullDefaults(m)
		unfoldEveryModel(m)
		stripEmptyRemovalLists(m, nil)
	}
	for _, pair := range []struct {
		m   *jsonx.OrderedMap
		out *string
	}{{s.user, &s.set.user}, {s.project, &s.set.project}, {s.composed, &s.set.composed}, {s.env, &s.set.env}, {s.providers, &s.set.providers}, {s.grants, &s.set.grants}, {s.activation, &s.set.activation}} {
		text, err := config.SnapshotJSON(pair.m)
		if err != nil {
			return nil, err
		}
		*pair.out = text
	}
	return s, nil
}

// withMovedProviderKeys is the old side's merged read as the provider table is proved from: its
// own provider rows, plus each provider-level key the lowering moved there from elsewhere (a
// profile's `model` and `variants`, RC-D32) that the old provider does not write. Those moves are
// proved by the composed layer; this layer proves what the models say, so it must not count them
// twice as a difference.
func withMovedProviderKeys(read, lowered *jsonx.OrderedMap) *jsonx.OrderedMap {
	moved, ok := mapAt(lowered, "providers")
	if !ok {
		return read
	}
	out := jsonx.DeepCopyMap(read)
	providers, ok := mapAt(out, "providers")
	if !ok {
		providers = jsonx.NewOrderedMap()
		out.Set("providers", providers)
	}
	for _, name := range moved.Keys() {
		from, ok := mapAt(moved, name)
		if !ok {
			continue
		}
		to, ok := mapAt(providers, name)
		if !ok {
			to = jsonx.NewOrderedMap()
			providers.Set(name, to)
		}
		for _, key := range from.Keys() {
			if key == "models" || key == everyModelKey {
				continue
			}
			if _, written := to.Get(key); written {
				continue
			}
			v, _ := from.Get(key)
			to.Set(key, v)
		}
	}
	return out
}

func unmirror(v any, root string) any {
	switch t := v.(type) {
	case *jsonx.OrderedMap:
		out := jsonx.NewOrderedMap()
		if t == nil {
			return out
		}
		for _, k := range t.Keys() {
			item, _ := t.Get(k)
			out.Set(k, unmirror(item, root))
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = unmirror(item, root)
		}
		return out
	case string:
		if strings.HasPrefix(t, root+string(filepath.Separator)) {
			return strings.TrimPrefix(t, root)
		}
		return t
	default:
		return v
	}
}

// diffValues lists, key by key, where before and after disagree.
func diffValues(layer string, before, after *jsonx.OrderedMap) []Difference {
	var out []Difference
	var walk func(path []string, b, a any, hasB, hasA bool)
	walk = func(path []string, b, a any, hasB, hasA bool) {
		bm, bIsMap := b.(*jsonx.OrderedMap)
		am, aIsMap := a.(*jsonx.OrderedMap)
		if hasB && hasA && bIsMap && aIsMap {
			keys := map[string]bool{}
			for _, k := range bm.Keys() {
				keys[k] = true
			}
			for _, k := range am.Keys() {
				keys[k] = true
			}
			sorted := make([]string, 0, len(keys))
			for k := range keys {
				sorted = append(sorted, k)
			}
			sort.Strings(sorted)
			for _, k := range sorted {
				bv, bh := bm.Get(k)
				av, ah := am.Get(k)
				walk(append(append([]string(nil), path...), k), bv, av, bh, ah)
			}
			return
		}
		bs, as := "(absent)", "(absent)"
		if hasB {
			bs, _ = jsonx.DumpsSnapshot(b)
		}
		if hasA {
			as, _ = jsonx.DumpsSnapshot(a)
		}
		if bs != as {
			out = append(out, Difference{Layer: layer, Path: dotted(path), Before: describeOr(b, hasB), After: describeOr(a, hasA)})
		}
	}
	walk(nil, before, after, true, true)
	return out
}

func describeOr(v any, has bool) string {
	if !has {
		return "(absent)"
	}
	return describe(v)
}

// planRecords decides, per record, whether Apply respells it.
func planRecords(workspace string) []Record {
	var out []Record
	approval := Record{Kind: "approval record", Path: config.ApprovalSnapshotPath(workspace)}
	switch {
	case config.InJail():
		approval.State, approval.Why = RecordLeft, "it is on the host, outside this jail, so the next launch asks you once"
	default:
		approval = decideRecord(approval, config.ReadApprovalRecord, config.ApprovalRecordPart, workspace)
	}
	out = append(out, approval)
	// One boot baseline per setup a launch recorded one for (SUP-D37). The file an older yolo wrote
	// at .yolo/config-boot.json is read by nothing now, so nothing respells it.
	for _, name := range config.BootBaselineSetups(workspace) {
		read := func(ws string) (string, bool, error) { return config.ReadBootBaseline(ws, name) }
		boot := decideRecord(Record{Kind: "boot baseline", Path: config.WorkspaceConfigBootPath(workspace, name), setup: name},
			read, config.BootBaselinePart, workspace)
		out = append(out, boot)
	}
	return out
}

func decideRecord(r Record, read func(string) (string, bool, error), current func(string) (string, error), workspace string) Record {
	text, exists, err := read(workspace)
	switch {
	case err != nil:
		r.State, r.Why = RecordLeft, "it could not be read ("+err.Error()+"), so the next launch asks you once"
		return r
	case !exists:
		r.State = RecordAbsent
		return r
	}
	now, err := current(workspace)
	switch {
	case err != nil:
		r.State, r.Why = RecordLeft, "the old config could not be read the way a launch reads it ("+err.Error()+"), so the next launch asks you once"
	case now != text:
		r.State, r.Why = RecordLeft, "it already differs from the config on disk, so the next launch asks about that change, with the new spelling in the same prompt"
	default:
		r.State, r.before = RecordRespell, text
	}
	return r
}

var errNotEqual = errors.New("yolo could not confirm that the converted config means the same as the old one, so it wrote nothing. Run `yolo config migrate --dry-run` to see the differences")

// renamedRequests is, sorted, each legacy pack name in renames that values' `requests` table
// names.
func renamedRequests(values *jsonx.OrderedMap, renames map[string]string) []string {
	requests, ok := mapAt(values, "requests")
	if !ok {
		return nil
	}
	var out []string
	for _, old := range requests.Keys() {
		if renames[old] != "" {
			out = append(out, old)
		}
	}
	sort.Strings(out)
	return out
}

// withRenamedPackRequests moves each `[requests.<old>]` entry data writes to the converted name
// renames gives the pack, its value unchanged.
func withRenamedPackRequests(data []byte, renames map[string]string) ([]byte, error) {
	doc, err := configdoc.Parse(data, configdoc.TOML)
	if err != nil {
		return nil, err
	}
	for _, old := range renamedRequests(doc.Values, renames) {
		requests, _ := mapAt(doc.Values, "requests")
		value, _ := requests.Get(old)
		for _, m := range []configedit.Mutation{
			{Action: configedit.Add, Path: []configdoc.Step{{Key: "requests"}, {Key: renames[old]}}, Value: value},
			{Action: configedit.Remove, Path: []configdoc.Step{{Key: "requests"}, {Key: old}}},
		} {
			edit, err := configedit.PlanEdit(data, configdoc.TOML, m)
			if err != nil {
				return nil, err
			}
			data = edit.Updated
		}
	}
	return data, nil
}

// renamePackRequests respells m's `requests.<old>` keys to the converted names, in place: the
// before side of the proof reads a TOML project file the plan respells as the after side does,
// as normalizeLegacyPacks reads a packs list.
func renamePackRequests(m *jsonx.OrderedMap, renames map[string]string) {
	if m == nil || len(renames) == 0 {
		return
	}
	requests, ok := mapAt(m, "requests")
	if !ok {
		return
	}
	for _, old := range renamedRequests(m, renames) {
		value, _ := requests.Get(old)
		requests.Delete(old)
		requests.Set(renames[old], value)
	}
}
