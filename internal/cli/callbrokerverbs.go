package cli

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configedit"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

type allowContextFlag struct {
	name     string
	value    string
	hasValue bool
}

var nonBareKeyCharsRE = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func findSelectedCallBroker(source string, packSettings []config.ReadablePackDeclaration) (config.ReadablePackDeclaration, bool) {
	for _, decl := range packSettings {
		if decl.CallBroker != nil && decl.CallBroker.Source == source {
			return decl, true
		}
	}
	return config.ReadablePackDeclaration{}, false
}

func sanitizeBareContextName(value string) string {
	s := strings.Trim(nonBareKeyCharsRE.ReplaceAllString(value, "-"), "-")
	if s == "" {
		return "default"
	}
	return s
}

func validCallBrokerCapability(decl config.ReadablePackDeclaration, capability string) bool {
	if capability == "read" {
		for _, g := range decl.Grants {
			if g.Kind == "read" {
				return true
			}
		}
		for _, c := range decl.CallBroker.Cells {
			if c.IsRead() {
				return true
			}
		}
	}
	for _, g := range decl.Grants {
		if g.Kind == capability {
			return true
		}
	}
	for _, c := range decl.CallBroker.Cells {
		if c.IsRead() {
			if capability == "read."+c.Name {
				return true
			}
			continue
		}
		for _, table := range c.Tables {
			if capability == table || capability == table+"."+c.Name {
				return true
			}
		}
	}
	return false
}

// allowCallBrokerContextRun handles `yolo allow <source> [always|on_request] <capability> [resource] --<field> <value>`,
// writing [contexts.<name>], [allow.<source>], and (when a resource is given) [scopes.<alias>] in one command.
func allowCallBrokerContextRun(positionals []string, flags []allowContextFlag, dryRun bool, out, errw io.Writer) int {
	list := "always"
	var source, capability, resource string
	switch len(positionals) {
	case 2:
		source, capability = positionals[0], positionals[1]
	case 3:
		if positionals[1] == "always" || positionals[1] == "on_request" {
			source, list, capability = positionals[0], positionals[1], positionals[2]
		} else {
			source, capability, resource = positionals[0], positionals[1], positionals[2]
		}
	case 4:
		source, list, capability, resource = positionals[0], positionals[1], positionals[2], positionals[3]
		if list != "always" && list != "on_request" {
			fmt.Fprintf(errw, "yolo allow: the list must be always or on_request, not %q.\n\n%s\n", list, allowUsage)
			return 2
		}
	default:
		fmt.Fprintf(errw, "yolo allow: unknown flag %q\n\n%s\n", "--"+flags[0].name, allowUsage)
		return 2
	}
	capability = config.CanonicalCapability(source, capability)

	if config.InJail() {
		argv := append([]string{"yolo", "allow"}, positionals...)
		for _, f := range flags {
			argv = append(argv, "--"+f.name)
			if f.hasValue {
				argv = append(argv, f.value)
			}
		}
		fmt.Fprint(errw, "yolo allow changes the user config, which only the human can change, from the host.\n"+
			hostApprovalStep(shquote.Join(argv)))
		return 1
	}

	_, packSettings, err := allowSelectedBrokers()
	if err != nil {
		fmt.Fprintf(errw, "yolo allow: yolo could not read what your selected packs declare (%v).\n"+
			"  Run `yolo check` to see which pack is broken.\n", err)
		return 1
	}
	decl, ok := findSelectedCallBroker(source, packSettings)
	if !ok || decl.CallBroker == nil || decl.CallBroker.Context == nil {
		fmt.Fprintf(errw, "yolo allow: unknown flag %q\n\n%s\n", "--"+flags[0].name, allowUsage)
		return 2
	}
	cb := decl.CallBroker

	fieldValues := map[string]string{}
	for _, f := range flags {
		if _, declared := cb.Context.Fields[f.name]; !declared {
			declaredNames := sortedStringMapKeys(cb.Context.Fields)
			fmt.Fprintf(errw, "yolo allow: unknown flag %q for %s (declared context flags: --%s)\n",
				"--"+f.name, source, strings.Join(declaredNames, ", --"))
			return 2
		}
		if !f.hasValue || f.value == "" {
			fmt.Fprintf(errw, "yolo allow: --%s requires a nonempty value.\n", f.name)
			return 2
		}
		if err := brokerpolicy.ValidateText(f.value); err != nil {
			fmt.Fprintf(errw, "yolo allow: --%s: %v\n", f.name, err)
			return 2
		}
		fieldValues[f.name] = f.value
	}
	declaredFields := sortedStringMapKeys(cb.Context.Fields)
	for _, field := range declaredFields {
		if _, set := fieldValues[field]; !set {
			fmt.Fprintf(errw, "yolo allow: %s requires --%s <value> when routing a context.\n", source, field)
			return 2
		}
	}
	if !validCallBrokerCapability(decl, capability) {
		fmt.Fprintf(errw, "yolo allow: %s declares no capability %q.\n  For example:  yolo allow %s %s read %s --%s <name>\n",
			source, capability, source, list, resource, declaredFields[0])
		return 1
	}
	if resource != "" {
		matcher, err := brokerpolicy.NewScopeMatcher(cb.Scope.Nesting, cb.Scope.Separator, cb.Scope.Anchors)
		if err != nil {
			fmt.Fprintf(errw, "yolo allow: %v\n", err)
			return 1
		}
		if err := matcher.ValidateScope(resource); err != nil {
			fmt.Fprintf(errw, "yolo allow: invalid %s resource %q: %v\n", source, resource, err)
			return 1
		}
		if cb.Scope.Nesting == "segment" && len(cb.Context.RouteAnchors) > 0 {
			routable := false
			for _, anchor := range cb.Context.RouteAnchors {
				if strings.HasPrefix(resource, anchor) {
					routable = true
					break
				}
			}
			if !routable {
				fmt.Fprintf(errw, "yolo allow: %s resource %q cannot be routed to a context (routable prefixes: %s).\n",
					source, resource, strings.Join(cb.Context.RouteAnchors, ", "))
				return 1
			}
		}
	}

	ctxName := sanitizeBareContextName(fieldValues[declaredFields[0]])
	ctxTable := jsonx.NewOrderedMap()
	ctxTable.Set("source", source)
	for _, field := range declaredFields {
		ctxTable.Set(field, fieldValues[field])
	}

	workspace := configEditWorkspace()
	userChoice := config.EditTargetChoice{Kind: config.EditTargetUser}

	var scopeAlias string
	var scopeTable *jsonx.OrderedMap
	if resource != "" {
		scopeAlias, scopeTable = buildMergedScopeTable(source, ctxName, list, capability, resource)
	}

	if dryRun {
		fmt.Fprintf(out, "Would write to user config:\n")
		fmt.Fprintf(out, "  contexts.%s.source = %q\n", ctxName, source)
		for _, field := range declaredFields {
			fmt.Fprintf(out, "  contexts.%s.%s = %q\n", ctxName, field, fieldValues[field])
		}
		fmt.Fprintf(out, "  allow.%s.%s += %q\n", source, list, capability)
		if resource != "" {
			fmt.Fprintf(out, "  scopes.%s.source = %q\n", scopeAlias, source)
			fmt.Fprintf(out, "  scopes.%s.context = %q\n", scopeAlias, ctxName)
			fmt.Fprintf(out, "  scopes.%s.resources += %q\n", scopeAlias, resource)
			fmt.Fprintf(out, "  scopes.%s.allow.%s += %q\n", scopeAlias, list, capability)
		} else {
			fmt.Fprintf(out, "  allow.%s.context = %q\n", source, ctxName)
		}
		return 0
	}

	// 1. Write [contexts.<ctxName>] atomically so prospective validation sees all declared fields.
	if rc := namedVerbEditSeeded(allowConvertFirst, workspace, "contexts."+configKeyComponent(ctxName),
		configedit.Set, ctxTable, nil, nil, userChoice, false, false, out, errw); rc != 0 {
		return rc
	}
	// 2. Ensure allow.<source>.<list> includes capability (idempotent if already present).
	if !userAllowListContains(source, list, capability) {
		var seed []string
		if grants, ok := findGrantDeclaringPack(source, packSettings); ok && list == "on_request" {
			seed = requestableByDefaultKinds(grants, capability)
		}
		if rc := namedVerbEditSeeded(allowConvertFirst, workspace, "allow."+configKeyComponent(source)+"."+list,
			configedit.Append, capability, seed, nil, userChoice, false, false, out, errw); rc != 0 {
			return rc
		}
	}
	// 3. Write [scopes.<alias>] (for resource) or allow.<source>.context (for source-wide default).
	if resource != "" {
		if rc := namedVerbEditSeeded(allowConvertFirst, workspace, "scopes."+configKeyComponent(scopeAlias),
			configedit.Set, scopeTable, nil, nil, userChoice, false, false, out, errw); rc != 0 {
			return rc
		}
	} else {
		if rc := namedVerbEditSeeded(allowConvertFirst, workspace, "allow."+configKeyComponent(source)+".context",
			configedit.Set, ctxName, nil, nil, userChoice, false, false, out, errw); rc != 0 {
			return rc
		}
	}

	if ws, ok := resolveWorkspaceRoot(); ok && ws != "" {
		jailhistory.AppendBestEffort(ws, jailhistory.Event{
			By:         jailhistory.SideHost,
			Kind:       jailhistory.KindConfigAllowed,
			Source:     source,
			Capability: capability,
			Key:        "allow." + source + "." + list,
		})
	}
	return allowOfferApproval(out, errw)
}

func userAllowListContains(source, list, capability string) bool {
	user, _, err := config.LoadReadableUserScopeConfigWithSources(false, func(string) {})
	if err != nil || user == nil {
		return false
	}
	raw, ok := configValueAt(user, "allow", source, list)
	if !ok {
		return false
	}
	items, ok := raw.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		if s, ok := item.(string); ok && s == capability {
			return true
		}
	}
	return false
}

// buildMergedScopeTable builds [scopes.<alias>] for (source, ctxName, resource), reusing an
// existing [scopes.<ctxName>] table when it belongs to the same source and context so multiple
// `yolo allow aws read s3://<bucket>/ --profile <name>` calls accumulate into one `resources = [...]`
// list instead of creating 2N tables.
func buildMergedScopeTable(source, ctxName, list, capability, resource string) (string, *jsonx.OrderedMap) {
	alias := ctxName
	var existing *jsonx.OrderedMap
	if user, _, err := config.LoadReadableUserScopeConfigWithSources(false, func(string) {}); err == nil && user != nil {
		if raw, ok := configValueAt(user, "scopes", alias); ok {
			if m, ok := raw.(*jsonx.OrderedMap); ok {
				exSource, _ := m.Get("source")
				exCtx, _ := m.Get("context")
				if exSource == source && exCtx == ctxName {
					existing = m
				} else {
					alias = sanitizeBareContextName(ctxName + "-" + resource)
				}
			}
		}
	}

	var resources []string
	if existing != nil {
		if single, has := existing.Get("resource"); has {
			if s, ok := single.(string); ok && s != "" {
				resources = append(resources, s)
			}
		}
		if multi, has := existing.Get("resources"); has {
			if items, ok := multi.([]any); ok {
				for _, item := range items {
					if s, ok := item.(string); ok && s != "" && !slices.Contains(resources, s) {
						resources = append(resources, s)
					}
				}
			}
		}
	}
	if !slices.Contains(resources, resource) {
		resources = append(resources, resource)
	}
	resAny := make([]any, len(resources))
	for i, r := range resources {
		resAny[i] = r
	}

	allowTable := jsonx.NewOrderedMap()
	if existing != nil {
		if rawAllow, has := existing.Get("allow"); has {
			if am, ok := rawAllow.(*jsonx.OrderedMap); ok {
				for _, k := range am.Keys() {
					v, _ := am.Get(k)
					allowTable.Set(k, v)
				}
			}
		}
	}
	var caps []string
	if rawList, has := allowTable.Get(list); has {
		if items, ok := rawList.([]any); ok {
			for _, item := range items {
				if s, ok := item.(string); ok && !slices.Contains(caps, s) {
					caps = append(caps, s)
				}
			}
		}
	}
	if !slices.Contains(caps, capability) {
		caps = append(caps, capability)
	}
	capsAny := make([]any, len(caps))
	for i, c := range caps {
		capsAny[i] = c
	}
	allowTable.Set(list, capsAny)

	table := jsonx.NewOrderedMap()
	table.Set("source", source)
	table.Set("resources", resAny)
	table.Set("context", ctxName)
	table.Set("allow", allowTable)
	return alias, table
}

func sortedStringMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// requestCallBrokerRoot handles `yolo request <source> <capability> <resource>` for a declared-root
// call broker (such as `yolo request aws read s3://<bucket>/`), adding the resource to workspace
// `call_roots.<source>` and ensuring `requests.<source>.<capability> = true` when applicable.
func requestCallBrokerRoot(workspace string, decl config.ReadablePackDeclaration, source, capability, resource string,
	local, dryRun bool, out, errw io.Writer) int {
	cb := decl.CallBroker
	if cb.Scope.Roots != "declared" {
		fmt.Fprintf(errw, "yolo request: %s derives its scope from workspace remotes, not declared call_roots.\n", source)
		return 1
	}
	if !validCallBrokerCapability(decl, capability) {
		fmt.Fprintf(errw, "yolo request: %s declares no capability %q.\n  For example:  yolo request %s read %s\n",
			source, capability, source, resource)
		return 1
	}
	matcher, err := brokerpolicy.NewScopeMatcher(cb.Scope.Nesting, cb.Scope.Separator, cb.Scope.Anchors)
	if err != nil {
		fmt.Fprintf(errw, "yolo request: %v\n", err)
		return 1
	}
	if err := matcher.ValidateScope(resource); err != nil {
		fmt.Fprintf(errw, "yolo request: invalid %s resource %q: %v\n", source, resource, err)
		return 1
	}
	if workspace == "" {
		workspace = configEditWorkspace()
	}
	choice := localChoice(local)
	rootsKey := "call_roots." + configKeyComponent(source)
	rc := requestNamedVerbEditUnless(workspace, rootsKey, configedit.Append, resource, choice, dryRun, out, errw)
	if rc != 0 && !requestWritten(workspace, []string{"call_roots", source}, resource) {
		return rc
	}
	if isPlainGrantKind(decl.Grants, capability) {
		reqKey := "requests." + configKeyComponent(source) + "." + configKeyComponent(capability)
		if !requestWritten(workspace, []string{"requests", source, capability}, "true") {
			if rc2 := requestNamedVerbEditUnless(workspace, reqKey, configedit.Set, true, choice, dryRun, out, errw); rc2 != 0 {
				return rc2
			}
		}
	}
	if dryRun {
		return 0
	}
	side := jailhistory.SideHost
	if config.InJail() {
		side = jailhistory.SideJail
	}
	jailhistory.AppendBestEffort(workspace, jailhistory.Event{
		By:         side,
		Kind:       jailhistory.KindConfigRequested,
		Source:     source,
		Capability: capability,
		Values:     []string{resource},
		Key:        rootsKey,
	})
	fmt.Fprintln(out, requestApprovalLine(false))
	if cb.Context != nil && len(cb.Context.Fields) > 0 {
		fields := sortedStringMapKeys(cb.Context.Fields)
		fmt.Fprintf(out, "If %s needs a named host %s, the human runs on the host:\n  yolo allow %s %s %s --%s <name>\n",
			resource, fields[0], source, capability, resource, fields[0])
	}
	return 0
}

func isPlainGrantKind(grants []loopholedecl.Grant, kind string) bool {
	for _, g := range grants {
		if g.Kind == kind && !g.Valued {
			return true
		}
	}
	return false
}
