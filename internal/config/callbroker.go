package config

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

const callBrokerScopeRecordSuffix = ".call-broker-declaration"

// Declaration records sort their lists; display order is not a declaration change.
// Compare exact bytes and duplicate multiplicity without changing either input.
func sameCallBrokerDisclosure(previous, current []string) bool {
	previous = slices.Clone(previous)
	current = slices.Clone(current)
	slices.Sort(previous)
	slices.Sort(current)
	return slices.Equal(previous, current)
}

// ApprovedCallBrokerHTTP is nonsecret binding metadata captured with the selected gate.
// It is not a credential or a grant.
type ApprovedCallBrokerHTTP struct {
	Pack, Source, DeclarationHash string
	HTTP                          loopholedecl.CallBrokerHTTP
	ReadOverPost                  []string
}

// SelectedCallBrokerScope is one call-broker declaration from a selected staged pack tree.
type SelectedCallBrokerScope struct {
	Source, Label, Pack, Access string
	Shipped                     bool
	Declaration                 *loopholedecl.CallBroker
}

// WithCallBrokerDeclarations adds selected declaration disclosures and the corresponding declared
// roots to the same persisted config-change gate as broker scopes. The caller copies HTTP
// binding metadata only after the gate succeeds; this method grants no runtime authority.
func WithCallBrokerDeclarations(check *ScopeCheck, workspace string, selected []SelectedCallBrokerScope, read *WorkspaceRead, resolvedScopes ...[]ScopedBrokerScope) *ScopeCheck {
	if len(selected) == 0 {
		return check
	}
	if check == nil {
		check = &ScopeCheck{}
	}
	var scopes []ScopedBrokerScope
	if len(resolvedScopes) > 0 {
		scopes = resolvedScopes[0]
	}
	for _, selected := range selected {
		b := selected.Declaration
		if b == nil {
			continue
		}
		shipped := selected.Shipped || (selected.Pack != "" && slices.Contains(packload.EmbeddedNames(), selected.Pack))
		s := ScopeSource{Source: selected.Source, Label: selected.Label, Pack: selected.Pack, RemoteHost: b.Scope.RemoteHost,
			Form: brokerscope.FormCallRoot, Disclosure: CallBrokerDisclosure(b), ScopeKind: "call-broker root",
			EntryKey: brokeredRootsPath(selected.Source), ShippedCallBroker: shipped,
			CallBrokerAccess: selected.Access, CallBrokerDeclaration: b}
		s.Disclosure = append(s.Disclosure, "declaration_sha256="+loopholedecl.CallBrokerDeclarationHash(b))
		if b.HTTP != nil {
			s.Disclosure = append(s.Disclosure, "http selected pack="+selected.Pack, "http declaration_sha256="+loopholedecl.CallBrokerDeclarationHash(b))
			http := *b.HTTP
			http.RequestHeaders = slices.Clone(b.HTTP.RequestHeaders)
			s.HTTPBinding = &ApprovedCallBrokerHTTP{Pack: selected.Pack, Source: b.Source,
				DeclarationHash: loopholedecl.CallBrokerDeclarationHash(b), HTTP: http, ReadOverPost: slices.Clone(b.ReadOverPost)}
		}
		if b.Scope.Roots == "declared" {
			if read != nil {
				s.Entry = read.CallRoots(selected.Source)
			}
			workspaceRoots := make([]string, len(s.Entry))
			for i := range s.Entry {
				workspaceRoots[i] = s.Entry[i].Repo
			}
			s.Defaults = DefaultCallRoots(selected.Source, b.Scope, scopes, workspaceRoots)
		} else {
			s.Read = brokerscope.ReadRemotes(workspace, b.Scope.RemoteHost)
			for i, remote := range s.Read.Remotes {
				parts := strings.SplitN(remote.Repo, "/", 2)
				if len(parts) != 2 {
					continue
				}
				root := strings.ReplaceAll(strings.ReplaceAll(b.Scope.RootTemplate, "{owner}", parts[0]), "{repo}", parts[1])
				if loopholedecl.ValidCallBrokerRoot(root) {
					s.Read.Remotes[i].Repo = root
				}
			}
		}
		check.Sources = append(check.Sources, s)
	}
	return check
}

// callBrokerArgvJSON preserves argv boundaries in disclosures; space-joined display is ambiguous.
func callBrokerArgvJSON(argv []string) string {
	encoded, _ := json.Marshal(argv)
	return string(encoded)
}

// shippedCallBrokerSummaryLines formats the default calm plain-English approval summary for a
// shipped call broker instead of dumping raw internal manifest plumbing. The full canonical
// disclosure is still recorded in the approval record and compared identically; raw inspection
// stays available via `yolo pack footprint <pack>`.
func shippedCallBrokerSummaryLines(s ScopeSource, previous []string) []string {
	b := s.CallBrokerDeclaration
	packName := s.Pack
	if packName == "" {
		packName = s.Source
	}
	heading := "What the " + termsafe.Visible(s.Source) + " broker will be allowed to do (shipped pack " + termsafe.Visible(packName) + "):"
	if len(previous) > 0 {
		heading = "What the " + termsafe.Visible(s.Source) + " broker will be allowed to do (changed in shipped pack " + termsafe.Visible(packName) + " since you last approved it):"
	}
	lines := []string{heading}
	if access := strings.TrimSpace(s.CallBrokerAccess); access != "" {
		lines = append(lines, "  "+termsafe.Visible(access))
	}
	if b.HTTP != nil {
		lines = append(lines, "  Host target: "+termsafe.Visible(b.HTTP.Origin)+" (credentials stay on the host).")
	} else if b.Program != "" {
		lines = append(lines, "  Host program: "+termsafe.Visible(b.Program)+" (uses your host login; credentials stay on the host).")
	}
	var hasReads bool
	var writeCells []string
	allWritesAsk := true
	for _, c := range b.Cells {
		if c.IsRead() {
			hasReads = true
			continue
		}
		writeCells = append(writeCells, c.Name)
		for _, table := range c.Tables {
			if v, ok := c.Default[table]; ok && v {
				allWritesAsk = false
			}
		}
	}
	var postureParts []string
	if hasReads {
		postureParts = append(postureParts, "reads run on the approved resources above")
	}
	if len(writeCells) > 0 {
		writeDesc := "writes ask first"
		if !allWritesAsk {
			writeDesc = "writes follow approved policy"
		}
		postureParts = append(postureParts, writeDesc+" ("+termsafe.Visible(strings.Join(writeCells, ", "))+")")
	} else if hasReads {
		postureParts = append(postureParts, "read-only (no write operations declared)")
	}
	if len(postureParts) > 0 {
		lines = append(lines, "  Effective posture: "+strings.Join(postureParts, "; ")+".")
	}
	lines = append(lines, "  Full broker declaration: yolo pack footprint "+termsafe.Visible(packName))
	return lines
}

// CallBrokerDisclosure is the exact selected call-broker policy shown at the config-change gate.
// The same HTTP fields are frozen by the passing gate; no credential value is displayed.
func CallBrokerDisclosure(b *loopholedecl.CallBroker) []string {
	if b == nil {
		return nil
	}
	out := []string{"call broker: " + b.Source + " front=" + b.Front + " program=" + b.Program + " executor=" + b.Executor + " scope roots=" + b.Scope.Roots}
	if description := b.Scope.MatchingDescription(); description != "" {
		out = append(out, description)
	}
	if b.Context != nil {
		names := make([]string, 0, len(b.Context.Fields))
		for name := range b.Context.Fields {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			out = append(out, "context field="+strconv.Quote(name)+" env="+b.Context.Fields[name])
		}
		out = append(out, "context unset="+strings.Join(b.Context.Unset, ","), fmt.Sprintf("context route_anchors=%q", b.Context.RouteAnchors))
	}
	if b.Scope.RemoteHost != "" {
		out = append(out, "remote_host="+b.Scope.RemoteHost+" root_template="+b.Scope.RootTemplate)
	}
	if len(b.Classifier) > 0 {
		out = append(out, "classifier="+strings.Join(b.Classifier, " "))
		if b.HTTP == nil {
			out = append(out, "classifier_argv_json="+callBrokerArgvJSON(b.Classifier))
		}
	}
	programNames := make([]string, 0, len(b.ProgramIdentities))
	for name := range b.ProgramIdentities {
		programNames = append(programNames, name)
	}
	sort.Strings(programNames)
	for _, name := range programNames {
		identity := b.ProgramIdentities[name]
		out = append(out, "host program="+identity.Pack+"/"+identity.Bin+" sha256="+identity.SHA256)
	}
	for _, path := range b.CredentialPaths {
		out = append(out, "credential_path="+path)
	}
	for _, env := range b.EnvFromHost {
		out = append(out, "env_from_host="+env)
	}
	for _, r := range b.Resources {
		out = append(out, "resource "+r.Type+" parent="+r.Parent)
	}
	for _, c := range b.Cells {
		parts := []string{}
		for _, table := range c.Tables {
			if value, ok := c.Default[table]; ok {
				parts = append(parts, table+"="+fmt.Sprint(value))
			} else {
				parts = append(parts, table+"=ask")
			}
		}
		kind := ""
		if c.Kind != "" {
			kind = " kind=" + c.Kind
		}
		out = append(out, "cell "+c.Name+kind+" tables="+strings.Join(c.Tables, ",")+" default="+strings.Join(parts, ",")+" max_for="+c.MaxFor)
	}
	if b.HTTP != nil {
		out = append(out, "http origin="+b.HTTP.Origin+" credential_source="+b.HTTP.Credential.Source+
			" credential_key="+b.HTTP.Credential.Key+" credential_header="+b.HTTP.Credential.Header+
			" credential_prefix="+b.HTTP.Credential.Prefix)
		for _, h := range b.HTTP.RequestHeaders {
			out = append(out, "http request_header="+h)
		}
	}
	for _, p := range b.ReadOverPost {
		out = append(out, "read_over_post="+p+" (method-floor exception)")
	}
	for _, j := range b.Joins {
		if j.Cell != "" {
			line := "joins working set: cell=" + j.Cell
			if j.Resource != "" {
				line += " resource=" + j.Resource
			}
			out = append(out, line)
		} else {
			out = append(out, "joins working set: follows="+j.FollowSource+" fact="+j.FollowFact)
		}
	}
	for _, lookup := range b.Lookups {
		out = append(out, "lookup="+lookup.Name+" cli="+strings.Join(lookup.CLI, " ")+" http="+lookup.HTTPMethod+" "+lookup.HTTPPath)
		if len(lookup.CLI) > 0 && b.HTTP == nil {
			out = append(out, "lookup="+lookup.Name+" cli_argv_json="+callBrokerArgvJSON(lookup.CLI))
		}
	}
	return out
}

func callBrokerScopeRecordKey(source string) string { return source + callBrokerScopeRecordSuffix }

func callBrokerInfoBySource(resolver LoopholeResolver) (map[string]LoopholeInfo, []string) {
	bySource := map[string]LoopholeInfo{}
	if resolver == nil {
		return bySource, nil
	}
	known, ok := resolver.Known()
	if !ok {
		return bySource, nil
	}
	var problems []string
	legacySources := map[string]string{}
	names := make([]string, 0, len(known))
	for name := range known {
		names = append(names, name)
	}
	sort.Strings(names)
	allSources := map[string]string{}
	for _, name := range names {
		info := known[name]
		if info.Brokered != nil {
			legacySources[info.Brokered.Source] = name
			allSources[info.Brokered.Source] = name
		}
		if info.CallBroker != nil {
			allSources[info.CallBroker.Source] = name
		}
	}
	for _, name := range names {
		info := known[name]
		if info.CallBroker == nil {
			continue
		}
		source := info.CallBroker.Source
		if previous := legacySources[source]; previous != "" {
			problems = append(problems, fmt.Sprintf("selected call broker %s declares source %q already owned by legacy broker %s; use a unique source name", name, source, previous))
		}
		if previous, exists := bySource[source]; exists && previous.Name != name {
			problems = append(problems, fmt.Sprintf("selected call brokers %s and %s declare duplicate source %q; give each source a unique name", previous.Name, name, source))
			continue
		}
		bySource[source] = info
		if info.CallBroker.ProgramIdentityError != "" && !info.CallBroker.ProgramIdentityPending {
			problems = append(problems, fmt.Sprintf("selected call broker %s program identity: %s", name, info.CallBroker.ProgramIdentityError))
		}
		for _, join := range info.CallBroker.Joins {
			if join.FollowSource != "" && allSources[join.FollowSource] == "" {
				problems = append(problems, fmt.Sprintf("%s follows source %q, but no selected pack provides it. Select that source's pack with `yolo pack add`, or remove the follows rule.", name, join.FollowSource))
			}
		}
	}
	return bySource, problems
}

func validateCallBrokerConfig(workspace string, ws *jsonx.OrderedMap, resolver LoopholeResolver, errs, warns *[]string, edit *editValidationContext) {
	bySource, duplicateProblems := callBrokerInfoBySource(resolver)
	for _, problem := range duplicateProblems {
		add(errs, problem)
	}
	bv, _ := ws.Get(brokeredKey)
	sources, _ := asMap(bv)
	if sources != nil {
		for _, source := range sources.Keys() {
			sv, _ := sources.Get(source)
			src, ok := asMap(sv)
			if !ok {
				continue
			}
			roots, has := src.Get(brokeredRootsKey)
			if !has || roots == nil {
				continue
			}
			info, selected := bySource[source]
			if !selected {
				message := "config." + brokeredRootsPath(source) + ": no selected pack provides this source. Select its pack with `yolo pack add`, or remove this entry."
				if edit != nil {
					message = edit.workspaceOrigins.AnnotateOne(message)
				}
				add(errs, message)
				continue
			}
			if info.CallBroker.Scope.Roots != "declared" {
				add(errs, "config."+brokeredKey+"."+source+"."+brokeredRootsKey+": this source reads its roots from git remotes, so this entry does nothing. Remove it, and add the repository as a git remote instead.")
			}
		}
	}
	user := UserScopeConfigOrEmpty()
	if edit != nil && edit.rawUser != nil {
		user = edit.rawUser
	}
	if user == nil {
		user = jsonx.NewOrderedMap()
	}
	for source, info := range bySource {
		validateCallBrokerCells(source, info.CallBroker, user, ws, errs, warns)
		validateCallBrokerAuthServiceCredential(source, info.CallBroker, user, errs)
	}
	_ = workspace
}

// validateCallBrokerCells applies the declared defaults and the same user ceiling + workspace
// request pair used by the built-in broker. Missing ceiling is false. Requests outside the ceiling
// are named as skipped; they never become authority through pack metadata alone.
func validateCallBrokerCells(source string, b *loopholedecl.CallBroker, user, ws *jsonx.OrderedMap, errs, warns *[]string) {
	if b == nil {
		return
	}
	known := map[string]loopholedecl.CallBrokerCell{}
	for _, c := range b.Cells {
		known[c.Name] = c
	}
	var requestSource *jsonx.OrderedMap
	rv, _ := ws.Get("requests")
	rm, _ := asMap(rv)
	if rm != nil {
		v, _ := rm.Get(source)
		requestSource, _ = asMap(v)
	}
	if requestSource != nil {
		for _, table := range requestSource.Keys() {
			if table == "read" {
				continue
			} // TOML read metadata is validated by the selected declaration resolver.
			if table != "working_set" && table != "all" {
				add(errs, "config.requests."+source+"."+table+": "+source+" does not accept this setting here. Use working_set or all, or remove this key.")
				continue
			}
			v, _ := requestSource.Get(table)
			tm, ok := asMap(v)
			if !ok {
				add(errs, "config.requests."+source+"."+table+": expected a table of the settings "+source+" declares")
				continue
			}
			for _, name := range tm.Keys() {
				cell, exists := known[name]
				if !exists {
					add(errs, "config.requests."+source+"."+table+"."+name+": "+source+" has no setting named "+name+". Use one it declares, or remove this key.")
					continue
				}
				if !inList(cell.Tables, table) {
					add(errs, "config.requests."+source+"."+table+"."+name+": "+source+" does not accept "+name+" under "+table+". Use a table where it accepts it, or remove this key.")
				}
			}
		}
	}
	allow, _ := user.Get("allow")
	am, _ := asMap(allow)
	var sourceAllow *jsonx.OrderedMap
	if am != nil {
		sourceValue, _ := am.Get(source)
		sourceAllow, _ = asMap(sourceValue)
	}
	allowed := func(table, cell string) bool {
		return callBrokerCeiling(sourceAllow, table, cell)
	}
	// The grant reader leaves every `<table>.<cell>` token in allow.<source> to this reader
	// (isCallBrokerCellToken), so a token naming no declared table/cell pair is named here
	// rather than silently granting nothing.
	if sourceAllow != nil {
		for _, field := range []string{"always", "on_request"} {
			list, _ := getOr(sourceAllow, field, nil).([]any)
			for _, raw := range list {
				token, _ := raw.(string)
				if !isCallBrokerCellToken(token) {
					continue
				}
				table, name, _ := strings.Cut(token, ".")
				if cell, exists := known[name]; !exists || !inList(cell.Tables, table) {
					add(warns, "allow."+source+"."+field+": "+token+" is not a setting "+source+" declares, so it allows nothing. Remove it with `yolo config unset`, or allow a declared one with `yolo allow "+source+" "+field+" <table>.<cell>`.")
				}
			}
		}
	}
	for _, path := range callBrokerScopedReadAsks(ws, source) {
		add(errs, path+": yolo does not enforce a read that asks or refuses yet, so the broker would run it without asking. Remove the line with `yolo config unset "+path+"`, or set it true to keep the source's read.")
	}
	if requestSource == nil {
		requestSource = jsonx.NewOrderedMap()
	}
	for _, cell := range b.Cells {
		values := map[string]string{}
		for _, table := range []string{"working_set", "all"} {
			value, valid := callBrokerRequested(cell, requestSource, table)
			values[table] = value
			if !valid {
				add(errs, "config.requests."+source+"."+table+"."+cell.Name+": expected true, false, or \"ask\"")
			}
		}
		order := func(value string) int {
			switch value {
			case "false":
				return 0
			case "true":
				return 2
			default: // an absent line is an ask for the invariant
				return 1
			}
		}
		if inList(cell.Tables, "working_set") && inList(cell.Tables, "all") && order(values["all"]) > order(values["working_set"]) {
			add(errs, "config.requests."+source+": working_set."+cell.Name+" is less permissive than all."+cell.Name+". Keep working_set at least as permissive as all, or narrow all.")
		}
		for _, table := range []string{"working_set", "all"} {
			// working_set.<cell> is not advised when all.<cell> is requested too: the all advice covers it.
			if table == "working_set" && values["all"] == "true" {
				continue
			}
			if values[table] == "true" && !allowed(table, cell.Name) && !(table == "working_set" && allowed("all", cell.Name)) {
				add(warns, "config.requests."+source+"."+table+"."+cell.Name+": your config does not allow this request, so it will not take effect. Allow it on the host with `yolo allow "+source+" on_request "+table+"."+cell.Name+"`, or remove the request.")
			}
		}
	}
}

// callBrokerScopedReadAsks are the workspace `[scopes.<alias>.requests.read]` lines of source that
// ask or refuse, as config paths. The live broker has no scoped read decision (plan U3), so it would
// run such a read; the config is refused until it can be enforced rather than accepted and ignored.
func callBrokerScopedReadAsks(ws *jsonx.OrderedMap, source string) []string {
	scopes, _ := asMap(getOr(ws, "scopes", nil))
	if scopes == nil {
		return nil
	}
	stricter := func(v any) bool { return v == "ask" || v == false }
	var out []string
	for _, alias := range scopes.Keys() {
		scope, _ := asMap(getOr(scopes, alias, nil))
		if scope == nil || getOr(scope, "source", nil) != any(source) {
			continue
		}
		requests, _ := asMap(getOr(scope, "requests", nil))
		if requests == nil {
			continue
		}
		raw := getOr(requests, "read", nil)
		path := "scopes." + alias + ".requests.read"
		if cells, ok := asMap(raw); ok {
			for _, cell := range cells.Keys() {
				if v, _ := cells.Get(cell); stricter(v) {
					out = append(out, path+"."+cell)
				}
			}
		} else if stricter(raw) {
			out = append(out, path)
		}
	}
	return out
}

// validateCallBrokerAuthServiceCredential refuses a selected HTTP binding whose credential is
// an [auth_services.<key>] name that the user scope does not register (GS-D4). The token is never
// read here; the registration is only checked, so a launch fails before any broker starts.
func validateCallBrokerAuthServiceCredential(source string, b *loopholedecl.CallBroker, user *jsonx.OrderedMap, errs *[]string) {
	if b == nil || b.HTTP == nil || b.HTTP.Credential.Source != loopholedecl.CallBrokerHTTPCredentialAuthService {
		return
	}
	key := b.HTTP.Credential.Key
	if _, ok, err := ReadAuthService(user, key); err != nil || !ok {
		add(errs, "config.auth_services."+key+": the call broker "+source+" reads its credential from this registration, but no [auth_services."+key+"] is registered in your user config. Register it with `yolo config set auth_services."+key+".type oauth2 --user`, or pick a pack whose credential is registered.")
	}
}
