package config

// brokeredskipped.go reports a project's broker request that the user's ceiling leaves out
// (docs/reference/config/user-config.md#what-a-jail-may-do-with-your-logins; docs/design/github-write-scopes.md §5): a
// `requests.<source>.<capability>` a selected broker pack declares, with neither
// `allow.<source>.always` nor `allow.<source>.on_request` naming the capability. Such a request is
// skipped, never refused (RC-D12), and the skip is said where the human looks: `yolo check`, every
// launch and `yolo config apply` (through ValidateConfig's warnings), and the approval gate's
// block. Each names, alone on its line, the command that allows it, then the step that approves it.
// The loophole-grant counterpart is skippedLoopholeRequestMessage.

import (
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// BrokeredSkippedRequest is one project request outside the user's ceiling: the source as the
// project wrote it under `requests`, the capability, and the values a valued capability carries.
// Under a named `[repos.<name>]` table (Table is the name) the request is scoped to that table's
// repository: Repository and UserRepository are the repo lines the workspace's table and the
// user's table of the same name name, "" where a config names none.
type BrokeredSkippedRequest struct {
	Source, Capability string
	Values             []string
	Table              string
	Repository         string
	UserRepository     string
}

// sourceName is the request's source as the project wrote it: `repos.<name>.<source>` under a name.
func (s BrokeredSkippedRequest) sourceName() string {
	if s.Table != "" {
		return "repos." + s.Table + "." + s.Source
	}
	return s.Source
}

// AllowCommand is the command that puts the capability in the user's ceiling: for a named table,
// the scoped ceiling of that name, so the broad one (every repository) is never offered for it.
func (s BrokeredSkippedRequest) AllowCommand() string {
	return "yolo allow " + s.sourceName() + " on_request " + s.Capability
}

// conflictNote says a name the workspace and the user both give names two repositories, so the
// report offers no remedy for it: writing the user's name again would retarget it (GW-D76).
func (s BrokeredSkippedRequest) conflictNote() string {
	if s.Table == "" || s.Repository == "" || s.UserRepository == "" || s.Repository == s.UserRepository || repoLineCovers(s.UserRepository, s.Repository) {
		return ""
	}
	return fmt.Sprintf("repos.%s is your config's name for %s, not %s. Give this project's repository another name.",
		termsafe.Visible(s.Table), termsafe.Visible(s.UserRepository), termsafe.Visible(s.Repository))
}

// repoLineCovers reports whether the user's repo line admits repository by host and whole segments,
// the rule a scoped ceiling admits a repository by (GW-D80): a pattern covers, a name differing only in case is the same.
func repoLineCovers(userLine, repository string) bool {
	host := namedRepoHost(userLine)
	return scopedCeilingAdmits(ReadableScopedCeiling{Host: host, Repository: strings.TrimPrefix(userLine, host+"/")},
		ReadableRepository{RemoteHost: namedRepoHost(repository), Repository: strings.TrimPrefix(repository, namedRepoHost(repository)+"/")})
}

// remedies are the commands the report offers, the scoped allow first. A named request whose user
// config declares no repository for its name also gets `yolo allow repos <name> <repository>`.
func (s BrokeredSkippedRequest) remedies() []string {
	if s.conflictNote() != "" {
		return nil
	}
	out := []string{s.AllowCommand()}
	if s.Table != "" && s.Repository != "" && s.UserRepository == "" {
		out = append(out, "yolo allow repos "+s.Table+" "+s.Repository)
	}
	return out
}

// locationKeys are the config keys the request is written under, for the line it was written on.
func (s BrokeredSkippedRequest) locationKeys() []string {
	if s.Table != "" {
		return []string{"repos", s.Table, "requests", s.Source, s.Capability}
	}
	return []string{"requests", s.Source, s.Capability}
}

// what is the request as the reports name it: source, capability and values, each escaped for a
// terminal, since the project file is the agent's to write.
func (s BrokeredSkippedRequest) what() string {
	return termsafe.Visible(s.sourceName()) + " " + s.capabilityAndValues()
}

// capabilityAndValues is the capability and any values, each escaped for a terminal.
func (s BrokeredSkippedRequest) capabilityAndValues() string {
	out := termsafe.Visible(s.Capability)
	if len(s.Values) > 0 {
		shown := make([]string, len(s.Values))
		for i, v := range s.Values {
			shown[i] = termsafe.Visible(v)
		}
		out += " " + strings.Join(shown, ", ")
	}
	return out
}

// brokeredSkippedRequests are the requests the plan skipped for the ceiling alone, in the
// plan's order. A request skipped for another reason (an empty list, no read grant, no
// repository) is not one: no `yolo allow … on_request` line would bring it in.
func brokeredSkippedRequests(requests []ReadableRequestResult) []BrokeredSkippedRequest {
	var out []BrokeredSkippedRequest
	for _, r := range requests {
		if r.Status != ReadableRequestSkipped || r.Capability == "repos" {
			continue
		}
		source := r.Source
		if r.Table == "" { // an older producer sets no source: the authored key says it
			var capability string
			var ok bool
			source, capability, ok = strings.Cut(strings.TrimPrefix(r.Path, "requests."), ".")
			if !ok || capability != r.Capability {
				continue
			}
		}
		if r.Reason != outsideCeilingReason(source) {
			continue
		}
		var values []string
		if list, isList := r.Value.([]any); isList {
			for _, v := range list {
				if s, isString := v.(string); isString {
					values = append(values, s)
				}
			}
		}
		out = append(out, BrokeredSkippedRequest{Source: source, Capability: r.Capability, Values: values,
			Table: r.Table, Repository: r.Repository, UserRepository: r.UserRepository})
	}
	return dropWorkingSetCoveredByAll(out)
}

// dropWorkingSetCoveredByAll removes a `working_set.<cell>` skip when `all.<cell>` of the same source
// (and named table) is skipped too: allowing all.<cell> covers working_set.<cell> (GW-D44), so the
// minimum advice names only all.<cell>.
func dropWorkingSetCoveredByAll(skipped []BrokeredSkippedRequest) []BrokeredSkippedRequest {
	covered := map[string]bool{}
	for _, s := range skipped {
		if table, cell, _ := strings.Cut(s.Capability, "."); table == "all" {
			covered[s.sourceName()+"\x00"+cell] = true
		}
	}
	var out []BrokeredSkippedRequest
	for _, s := range skipped {
		if table, cell, _ := strings.Cut(s.Capability, "."); table == "working_set" && covered[s.sourceName()+"\x00"+cell] {
			continue
		}
		out = append(out, s)
	}
	return out
}

// brokeredSkippedRequestMessage is `yolo check`'s (and a launch's) text for one skipped request,
// the loophole message's shape with the approval step after the allow line.
func brokeredSkippedRequestMessage(s BrokeredSkippedRequest) string {
	head := fmt.Sprintf("This project asks to use %s, and your config does not let projects ask for %s, so this project runs without it.\n",
		s.what(), termsafe.Visible(s.Capability))
	if note := s.conflictNote(); note != "" {
		return head + "  " + note
	}
	lead := "To let any project ask for it"
	if s.Table != "" {
		lead = "To allow it on this repository"
	}
	var b strings.Builder
	b.WriteString(head + "  " + lead + ", run on the host:\n")
	for _, c := range s.remedies() {
		b.WriteString("    " + termsafe.Visible(c) + "\n")
	}
	b.WriteString("  then approve it for this workspace, if that command did not already ask (an interactive `yolo allow` in a workspace already does):\n    yolo config apply")
	return b.String()
}

type brokeredSkippedGroup struct {
	source string
	items  []BrokeredSkippedRequest
}

// groupBrokeredSkippedBySource groups skipped requests by sourceName(), preserving first-seen
// source order and item order within each source.
func groupBrokeredSkippedBySource(skipped []BrokeredSkippedRequest) []brokeredSkippedGroup {
	var groups []brokeredSkippedGroup
	index := make(map[string]int)
	for _, s := range skipped {
		src := s.sourceName()
		if i, ok := index[src]; ok {
			groups[i].items = append(groups[i].items, s)
			continue
		}
		index[src] = len(groups)
		groups = append(groups, brokeredSkippedGroup{source: src, items: []BrokeredSkippedRequest{s}})
	}
	return groups
}

// remedies returns the copy-pasteable host commands for a group, deduplicating the named-repo
// declaration so `yolo allow repos <name> <repository>` appears at most once per source group.
func (g brokeredSkippedGroup) remedies() []string {
	first := g.items[0]
	if first.conflictNote() != "" {
		return nil
	}
	out := make([]string, 0, len(g.items)+1)
	for _, s := range g.items {
		out = append(out, s.AllowCommand())
	}
	if first.Table != "" && first.Repository != "" && first.UserRepository == "" {
		out = append(out, "yolo allow repos "+first.Table+" "+first.Repository)
	}
	return out
}

// brokeredSkippedGroupMessage formats one source's skipped requests for `yolo check`,
// `yolo config check`, or a launch/apply without a gate prompt.
func brokeredSkippedGroupMessage(g brokeredSkippedGroup) string {
	if len(g.items) == 1 {
		return brokeredSkippedRequestMessage(g.items[0])
	}
	first := g.items[0]
	var b strings.Builder
	fmt.Fprintf(&b, "This project asks to use %s, and your config does not let projects ask for these capabilities, so this project runs without them:\n",
		termsafe.Visible(g.source))
	for _, s := range g.items {
		b.WriteString("    – " + s.capabilityAndValues() + "\n")
	}
	if note := first.conflictNote(); note != "" {
		b.WriteString("  " + note)
		return b.String()
	}
	lead := "To let any project ask for them"
	if first.Table != "" {
		lead = "To allow them on this repository"
	}
	b.WriteString("  " + lead + ", run on the host:\n")
	for _, c := range g.remedies() {
		b.WriteString("    " + termsafe.Visible(c) + "\n")
	}
	b.WriteString("  then approve it for this workspace, if that command did not already ask (an interactive `yolo allow` in a workspace already does):\n    yolo config apply")
	return b.String()
}

// brokeredSkippedHeading is the gate block's heading for the skipped requests.
const brokeredSkippedHeading = "Host access this project asks for that your config does not allow:"

// BrokeredSkippedFromScope returns the project broker requests in scope that the user's
// ceiling leaves out (docs/reference/jail-history.md JH-D20). Each carries only the skip as
// printed (source, capability, values, AllowCommand), never the user's ceiling lists.
func BrokeredSkippedFromScope(scope *ScopeCheck) []BrokeredSkippedRequest {
	if scope == nil || scope.ReadableInput == nil {
		return nil
	}
	return brokeredSkippedRequests(scope.ReadableInput.Requests)
}

// BrokeredSkippedWarnings returns one grouped warning per source for skipped requests in scope,
// used when a launch or `yolo config apply` does not open the approval gate.
func BrokeredSkippedWarnings(scope *ScopeCheck) []string {
	if scope == nil || scope.ReadableInput == nil {
		return nil
	}
	groups := groupBrokeredSkippedBySource(brokeredSkippedRequests(scope.ReadableInput.Requests))
	if len(groups) == 0 {
		return nil
	}
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, brokeredSkippedGroupMessage(g))
	}
	return out
}

// brokeredSkippedGateLines are the gate's lines for the skipped requests of the scope in play,
// grouped by source with compact allow commands and the approval step once. Nil when none.
func brokeredSkippedGateLines(scope *ScopeCheck) []string {
	if scope == nil || scope.ReadableInput == nil {
		return nil
	}
	groups := groupBrokeredSkippedBySource(brokeredSkippedRequests(scope.ReadableInput.Requests))
	if len(groups) == 0 {
		return nil
	}
	out := []string{brokeredSkippedHeading}
	hasRemedies := false
	for _, g := range groups {
		first := g.items[0]
		if len(g.items) == 1 {
			if note := first.conflictNote(); note != "" {
				out = append(out, "  – "+first.what()+" (not allowed on request by your config, so this project runs without it); "+note)
				continue
			}
			hasRemedies = true
			out = append(out, "  – "+first.what()+" (not allowed on request by your config, so this project runs without it); to allow it, run on the host:")
			for _, c := range g.remedies() {
				out = append(out, "      "+termsafe.Visible(c))
			}
			continue
		}
		if note := first.conflictNote(); note != "" {
			out = append(out, "  – "+termsafe.Visible(g.source)+" (not allowed on request by your config, so this project runs without them); "+note)
			for _, s := range g.items {
				out = append(out, "      • "+s.capabilityAndValues())
			}
			continue
		}
		hasRemedies = true
		out = append(out, "  – "+termsafe.Visible(g.source)+" (not allowed on request by your config, so this project runs without them):")
		for _, s := range g.items {
			out = append(out, "      • "+s.capabilityAndValues())
		}
		out = append(out, "    to allow them, run on the host:")
		for _, c := range g.remedies() {
			out = append(out, "      "+termsafe.Visible(c))
		}
	}
	if hasRemedies {
		out = append(out, "  then approve it for this workspace, unless the command asked (an interactive `yolo allow` in a workspace already does):", "      yolo config apply")
	}
	return out
}

// validateBrokeredRequestsWithMemo warns for each project broker request the user's ceiling leaves out,
// located at the line it was written on. Nothing in a jail: `allow` is never inherited into the
// jail's user config (inherit.go), so there every request would read as outside a ceiling the
// jail cannot see; the host's check, launch and `yolo config apply` judge it. A legacy user config (`brokered`, no `allow`) is judged
// by the legacy reader, as `yolo request` judges it; nothing to report then. Every read that
// fails is reported by its own validator, so this one says nothing about it.
func validateBrokeredRequestsWithMemo(config *jsonx.OrderedMap, workspace string, warns *[]string, memo *validationMemo, edit ...*editValidationContext) {
	_, hasRequests := config.Get("requests")
	_, hasNamed := config.Get("repos")
	if !hasRequests && !hasNamed || inJail() {
		return
	}
	var packs []*packload.Pack
	var user, ws *jsonx.OrderedMap
	var wsNode *srcNode
	if len(edit) != 0 && edit[0] != nil {
		packs = edit[0].packs
		user, ws, wsNode = edit[0].rawUser, edit[0].rawWorkspace, edit[0].workspaceOrigins.node()
	} else {
		if memo != nil {
			packs, _ = memo.selected()
		} else {
			packs, _ = resolveSelectedPacks()
		}
		var err error
		user, _, err = LoadReadableUserScopeConfigWithSources(false, func(string) {})
		if err != nil {
			return
		}
		ws, wsNode, err = loadMountsWorkspaceConfig(workspace)
		if err != nil {
			return
		}
	}
	if user == nil || ws == nil {
		return
	}
	if _, hasAllow := user.Get("allow"); !hasAllow {
		if _, legacy := user.Get(brokeredKey); legacy {
			return
		}
	}
	brokers, settings, err := ReadableDeclarationsForPacks(nonNilPacks(packs))
	if err != nil || len(brokers) == 0 {
		return
	}
	selected := make([]string, 0, len(packs))
	for _, p := range nonNilPacks(packs) {
		selected = append(selected, p.Name)
	}
	plan, err := ResolveReadableAllowance(ReadableAllowanceInput{User: user, Workspace: ws,
		SelectedPacks: selected, Declarations: brokers, PackSettings: settings})
	if err != nil {
		return // the readable allowance's own validation reports it
	}
	for _, g := range groupBrokeredSkippedBySource(brokeredSkippedRequests(plan.Requests)) {
		add(warns, lineLocated(wsNode, brokeredSkippedGroupMessage(g), g.items[0].locationKeys()...))
	}
}

// nonNilPacks is the packs with a loaded, named declaration, the set
// ReadableDeclarationsForPacks takes.
func nonNilPacks(packs []*packload.Pack) []*packload.Pack {
	out := make([]*packload.Pack, 0, len(packs))
	for _, p := range packs {
		if p != nil && p.Decl != nil && p.Name != "" {
			out = append(out, p)
		}
	}
	return out
}
