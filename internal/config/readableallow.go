package config

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerpolicy"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// ReadableBrokerDeclaration is the stable declaration input to this unactivated normalizer.
// Canonical capability names are explicit projections of the legacy declaration; this package
// does not infer them from a broker source, pack or tool name.
type ReadableBrokerDeclaration struct {
	Pack                string
	Label               string
	Brokered            loopholedecl.Brokered
	CallBroker          *loopholedecl.CallBroker
	ReadCapability      string
	KindCapabilities    map[string]string
	PendingCapabilities []string
	Settings            []loopholedecl.Setting
}

// ReadablePackDeclaration carries typed settings for a selected or unselected pack, and, for a
// loophole that declares `[[grants]]`, its grant kinds: that pack's `allow.<pack>.always` and
// `.on_request` are then its ceiling and its `requests.<pack>.<kind>` its requests
// (loopholegrants.go), while every other key stays a setting.
type ReadablePackDeclaration struct {
	Pack       string
	Settings   []loopholedecl.Setting
	Loophole   string
	Access     string
	Grants     []loopholedecl.Grant
	CallBroker *loopholedecl.CallBroker
	HTTPProxy  *loopholedecl.HTTPProxy
}

// clone is a detached copy: the settings' defaults and the grants are copied, not shared.
func (d ReadablePackDeclaration) clone() ReadablePackDeclaration {
	d.Settings = cloneReadableSettingDecls(d.Settings)
	d.CallBroker = cloneReadableCallBroker(d.CallBroker)
	d.HTTPProxy = cloneReadableHTTPProxy(d.HTTPProxy)
	if d.Grants != nil {
		d.Grants = append([]loopholedecl.Grant(nil), d.Grants...)
	}
	return d
}

// ReadableAllowanceInput is decoded canonical input plus the selected declarations and
// per-key provenance supplied by the future config source adapter. It is not a reader switch.
type ReadableAllowanceInput struct {
	User             *jsonx.OrderedMap
	Workspace        *jsonx.OrderedMap
	SelectedPacks    []string
	Declarations     []ReadableBrokerDeclaration
	PackSettings     []ReadablePackDeclaration
	UserOrigins      map[string][]string
	WorkspaceOrigins map[string][]string
}

type ReadableRequestStatus string

const (
	ReadableRequestGranted ReadableRequestStatus = "granted"
	ReadableRequestSkipped ReadableRequestStatus = "skipped"
	ReadableRequestPending ReadableRequestStatus = "pending-runtime"
)

// outsideCeilingReason is the Reason of a request the user's ceiling for source leaves out, the
// one skip brokeredSkippedRequests reports with the command that allows it.
func outsideCeilingReason(source string) string {
	return "not allowed by allow." + source + ".always or allow." + source + ".on_request"
}

// ReadableRequestResult preserves the authored key and its exact source-file provenance.
type ReadableRequestResult struct {
	Path       string
	Files      []string
	Capability string
	Value      any
	Status     ReadableRequestStatus
	Reason     string
	// Source and Table are set for a request under a named `[repos.<name>]` table (GW-D76): the
	// broker it asks and the table's name. A legacy `requests.<source>.*` request leaves both empty.
	// Repository is the repo line the workspace's table names ("" when it names none), and
	// UserRepository the repo line the user's `[repos.<name>]` table names ("" when it has none):
	// the skip report offers the declaration only when the user declares nothing for the name.
	Source         string
	Table          string
	Repository     string
	UserRepository string
}

type ReadableTableTombstone struct {
	Path  string
	Files []string
}

// ReadableAllowancePlan is the semantic result before actual remotes are read.
type ReadableAllowancePlan struct {
	TableTombstones []ReadableTableTombstone
	Sources         []ReadableBrokerPolicy
	Requests        []ReadableRequestResult
	// NamedRepos are the `[repos.<name>]` tables, read by ProduceReadableGateInput against each
	// source the workspace names them for.
	NamedRepos []ReadableNamedRepo
	// ScopedCeilings are the user `[repos.<name>.allow.<source>]` tables that resolved, which the gate
	// reads per identity (GW-D64).
	ScopedCeilings     []ReadableScopedCeiling
	PackSettings       map[string]map[string]any
	PackSettingOrigins map[string]map[string][]string
	// LoopholeGrants is each selected grant-declaring loophole's ceiling, request and standing
	// before the record (ResolveLoopholeGrants).
	LoopholeGrants LoopholeGrantPlan
	Diagnostics    []string
	// Authored scoped metadata is not passed to the shipped gate projection.
	Scopes            []ScopedBrokerScope
	Contexts          []BrokerExecutionContext
	NativeReads       []NativeReadScope
	NativeCeilings    []ReadableScopedCeiling
	ScopedRequests    []ReadableRequestResult
	OperationPolicies map[string]brokerpolicy.Policy
}

// ReadableBrokerPolicy retains ceiling lists separately; neither list itself is a grant.
type ReadableBrokerPolicy struct {
	Pack                string
	Label               string
	Source              string
	RemoteHost          string
	CallBroker          *loopholedecl.CallBroker
	Cells               []loopholedecl.CallBrokerCell
	ReadCapability      string
	Ambiguous           bool
	KindCapabilities    map[string]string
	PendingCapabilities []string
	// UnqualifiedRequests is the declared `unqualified_requests` (loopholedecl.Brokered): origin
	// when this source's unqualified request lines are for the clone's origin remote alone.
	UnqualifiedRequests   string
	Always                []string
	OnRequest             []string
	Repos                 []ReadableRepoRequest
	AlwaysOrigins         []string
	OnRequestOrigins      []string
	Never                 []string
	NeverOrigins          []string
	DefaultContext        string
	DefaultContextOrigins []string
	ReadAvailable         bool
	ReadMaxFor            string
	ReadRequests          map[string]string
}

// ReadableRepoRequest is a requested concrete OWNER/REPO in the declared source's namespace.
type ReadableRepoRequest struct {
	Repository string
	Path       string
	Files      []string
}

// ReadableGrantDecision pairs a concrete legacy-compatible grant with its authored cause.
type ReadableGrantDecision struct {
	Grant   brokerscope.Grant
	Origins []string
	Files   []string
}

// ReadableGateSource is typed canonical scope and grant input for a future gate adapter.
// Read keeps actual remotes as read; Targets carries canonical identities separately, including
// named-host additions that cannot yet be serialized into an any-host exact-URL scope file.
type ReadableGateSource struct {
	Source     string
	Label      string
	RemoteHost string
	Read       brokerscope.Read
	EntryKey   string
	Entry      []EntryRepo
	Targets    []ReadableRepository
	Grants     []brokerscope.Grant
	Decisions  []ReadableGrantDecision
	// GrantNotes is, by grant (brokerscope.Grant.String), the plain-words gate line of each cell
	// grant (github-write-scopes.md §1, §5; OQ-GW5): what the cell lets the agent do, or that it asks
	// or is refused, and for an approval or a ready that it can complete an armed auto-merge.
	GrantNotes map[string]string
}

// ReadableObservedSource is diagnostic/equality evidence only; it never creates a gate source,
// grant, prompt, or approval record by itself.
type ReadableObservedSource struct {
	Source     string
	Label      string
	RemoteHost string
	EntryKey   string
	Read       brokerscope.Read
	Targets    []ReadableRepository
}

// ReadableRepository is a scope identity, not permission, with declared source/host provenance.
// Pattern marks a `<owner>/*`-style repository from a named table: its grants are marked (GW-D80).
type ReadableRepository struct {
	Source     string
	RemoteHost string
	Repository string
	Origin     string
	Files      []string
	Pattern    bool
}

// ReadableReadCapability preserves declared read capability state apart from concrete repository
// grants. It is metadata for a later classifier, not authority to perform a runtime action.
type ReadableReadCapability struct {
	Source         string
	Label          string
	Capability     string
	Always         bool
	OnRequest      bool
	Requested      bool
	RequestStatus  ReadableRequestStatus
	AlwaysFiles    []string
	OnRequestFiles []string
	RequestFiles   []string
}

// ReadableGateInput is the canonical concrete input a later gate adapter must consume.
type ReadableGateInput struct {
	ReadCapabilities       []ReadableReadCapability
	Sources                []ReadableGateSource
	ObservedSources        []ReadableObservedSource
	AdditionalRepositories []ReadableRepository
	Requests               []ReadableRequestResult
	PackSettings           map[string]map[string]any
	PackSettingOrigins     map[string]map[string][]string
	TableTombstones        []ReadableTableTombstone
	// ScopedCeilings are the user `[repos.<name>.allow.<source>]` tables, so provenance names the
	// table and file that admitted a grant (GW-D64).
	ScopedCeilings []ReadableScopedCeiling
	// Differences require an explicit no-write migration/gate decision; never ignore them and claim equivalence.
	Differences []string
}

// undeclaredAllowNameError identifies only an unknown allow entry, so validation can
// distinguish an unavailable selected pack from a genuinely unknown name.
type undeclaredAllowNameError struct {
	Name     string
	Declared []string
}

func (e *undeclaredAllowNameError) Error() string {
	return fmt.Sprintf("allow.%s names no declared broker source or pack; declared names: %s", e.Name, strings.Join(e.Declared, ", "))
}

// ResolveReadableAllowance validates canonical values against explicit selected declarations.
// Malformed values and undeclared names are errors; a valid outside-ceiling request is retained
// as a nonfatal skipped result.
func ResolveReadableAllowance(input ReadableAllowanceInput) (ReadableAllowancePlan, error) {
	settings, brokers, err := readableDeclarations(input)
	if err != nil {
		return ReadableAllowancePlan{}, err
	}
	selected := readableSet(input.SelectedPacks)
	grantPacks, selectedGrants := loopholeGrantDeclarationsOf(input.PackSettings, selected)
	httpProxyPacks := httpProxyDeclarationsOf(input.PackSettings)
	plan := ReadableAllowancePlan{PackSettings: map[string]map[string]any{}, PackSettingOrigins: map[string]map[string][]string{}}
	seenSources := map[string]bool{}
	for _, declaration := range input.Declarations {
		source := declaration.Brokered.Source
		if declaration.CallBroker != nil {
			source = declaration.CallBroker.Source
		}
		broker := brokers[source]
		if selected[broker.Pack] && !seenSources[broker.Source] {
			plan.Sources = append(plan.Sources, broker)
			seenSources[broker.Source] = true
		}
	}
	allow, err := readableTable(input.User, "allow")
	if err != nil {
		return plan, err
	}
	for _, name := range allow.Keys() {
		value := readableValue(allow, name)
		if name == authServicesName {
			// Core's own ceiling ([allow.auth_services], authservicegrants.go), not a broker's or a
			// pack's: validateAuthServiceGrantsConfig judges its shape.
			continue
		}
		if name == mcpServersName {
			// Core's own ceiling ([allow.mcp_servers], mcpservergrants.go): validateMCPServerGrantsConfig judges it.
			continue
		}
		if name == artifactsGrantName {
			// Core's own private-artifact ceiling ([allow.artifacts], artifactgrants.go): validateArtifactGrantsConfig judges it.
			continue
		}
		if name == allowMountsName {
			// Core's own ceiling (RC-D24, mountsrequest.go), not a broker's or a pack's: judged
			// by its own validator, so a broker's resolution never reports it as undeclared.
			if problems := validateAllowMountsTable(value); len(problems) > 0 {
				return plan, fmt.Errorf("%s", strings.Join(problems, "; "))
			}
			continue
		}
		if isReadableTableOff(value) {
			if broker, exists := brokers[name]; exists && broker.Ambiguous {
				return plan, fmt.Errorf("allow.%s: two packs that are not selected both define %s, so yolo cannot tell which one you mean. Select one with `yolo pack add <pack>`", name, name)
			}
			if _, broker := brokers[name]; !broker {
				if _, pack := settings[name]; !pack {
					return plan, &undeclaredAllowNameError{Name: name, Declared: readableDeclaredNames(settings, brokers)}
				}
			}
			plan.TableTombstones = append(plan.TableTombstones, ReadableTableTombstone{Path: "allow." + name, Files: cloneOrigins(input.UserOrigins["allow."+name])})
			continue
		}
		table, ok := asMap(value)
		if !ok {
			return plan, fmt.Errorf("allow.%s: expected a table", name)
		}
		policy, isBroker := brokers[name]
		if isBroker && policy.Ambiguous {
			return plan, fmt.Errorf("allow.%s: two packs that are not selected both define %s, so yolo cannot tell which one you mean. Select one with `yolo pack add <pack>`", name, name)
		}
		if isBroker {
			if index := readableBrokerIndex(plan.Sources, name); index >= 0 {
				policy = plan.Sources[index]
			}
			isSelected := selected[policy.Pack]
			for _, key := range table.Keys() {
				value := readableValue(table, key)
				switch key {
				case "always", "on_request", "never":
					if name == policy.Pack {
						if _, found, _ := readableSettingByKey(settings[policy.Pack], key); found {
							return plan, fmt.Errorf("allow.%s.%s means two different things, because an allowance and a pack setting both use that name. Report this to the pack's author", name, key)
						}
					}
					values, e := readableStringList(value, "allow."+name+"."+key)
					if e != nil {
						return plan, e
					}
					var validated []string
					if policy.CallBroker != nil {
						var grants []loopholedecl.Grant
						if name == policy.Pack {
							grants = grantPacks[name].Grants
						}
						validated, e = validateReadableCallBrokerCeiling(name, key, values, policy.CallBroker, grants)
						if e != nil && policy.ReadAvailable && (key == "always" || key == "on_request" || key == "never") {
							validated, e = validateScopedTokens("allow."+name+"."+key, values, policy)
						}
					} else {
						validated, e = validateReadableCapabilities(name, key, values, policy)
						if key != "never" && policy.ReadCapability != "read" && slices.Contains(values, "read") {
							validated = slices.DeleteFunc(validated, func(token string) bool { return token == policy.ReadCapability })
						}
					}
					if e != nil {
						return plan, e
					}
					if key == "always" {
						policy.Always, policy.AlwaysOrigins = validated, cloneOrigins(input.UserOrigins["allow."+name+".always"])
					} else if key == "never" {
						policy.Never, policy.NeverOrigins = validated, cloneOrigins(input.UserOrigins["allow."+name+".never"])
					} else {
						policy.OnRequest, policy.OnRequestOrigins = validated, cloneOrigins(input.UserOrigins["allow."+name+".on_request"])
					}
				case "context":
					if policy.CallBroker == nil {
						return plan, fmt.Errorf("allow.%s.context is only supported for call brokers that declare a context block; remove it with yolo config unset allow.%s.context --user", name, name)
					}
					ctxName, ok := value.(string)
					if !ok || ctxName == "" {
						return plan, fmt.Errorf("allow.%s.context: expected a nonempty context name", name)
					}
					policy.DefaultContext = ctxName
					policy.DefaultContextOrigins = cloneOrigins(input.UserOrigins["allow."+name+".context"])
				case AllowSetsKey:
					if policy.CallBroker != nil {
						return plan, fmt.Errorf("allow.%s.%s is not declared for this call-broker source", name, key)
					}
					// The source's permission sets, the TOML spelling of brokered.<source>.sets
					// (RC-D54), read by BrokeredSets and judged by the same validator.
					if name == policy.Pack {
						if _, found, _ := readableSettingByKey(settings[policy.Pack], key); found {
							return plan, fmt.Errorf("allow.%s.%s means two different things, because a permission set and a pack setting both use that name. Report this to the pack's author", name, key)
						}
					}
					if _, problems := brokeredSetsValue("allow."+name+"."+key, value); len(problems) > 0 {
						return plan, fmt.Errorf("%s", strings.Join(problems, "; "))
					}
				default:
					var setting loopholedecl.Setting
					var found, ambiguous bool
					if name == policy.Pack {
						setting, found, ambiguous = readableSettingByKey(settings[policy.Pack], key)
					}
					if ambiguous {
						return plan, fmt.Errorf("allow.%s.%s means two different things, because the pack %q declares this setting more than once. Report this to the pack's author", name, key, policy.Pack)
					}
					if !found {
						return plan, fmt.Errorf("allow.%s.%s is not declared; declared broker capabilities are %s and pack settings are %s", name, key,
							strings.Join(readableCapabilities(policy), ", "), strings.Join(readableSettingNames(settings[policy.Pack]), ", "))
					}
					normalized, settingErr := readableSettingValue(value, setting)
					if settingErr != nil {
						return plan, fmt.Errorf("allow.%s.%s: %w", name, key, settingErr)
					}
					if isSelected {
						putReadableSetting(&plan, policy.Pack, key, normalized, input.UserOrigins["allow."+name+"."+key])
					}
				}
			}
			if err := validateScopedCeilingLists("allow."+name, table, policy, input.UserOrigins); err != nil {
				return plan, err
			}
			retainNativeSourceReadCeiling(&plan, policy, table, "allow."+name, input.UserOrigins)
			if isSelected {
				if i := readableBrokerIndex(plan.Sources, name); i >= 0 {
					plan.Sources[i] = policy
				}
			} else {
				plan.Diagnostics = append(plan.Diagnostics, fmt.Sprintf("allow.%s names an unselected broker pack; add %q to packs or remove this table", name, policy.Pack))
			}
			continue
		}
		declaredSettings, found := settings[name]
		if !found {
			return plan, &undeclaredAllowNameError{Name: name, Declared: readableDeclaredNames(settings, brokers)}
		}
		_, grantPack := grantPacks[name]
		for _, key := range table.Keys() {
			if grantPack && (key == string(LoopholeCeilingAlways) || key == string(LoopholeCeilingOnRequest)) {
				// The pack's grant ceiling, read by ResolveLoopholeGrants below.
				if _, found, _ := readableSettingByKey(declaredSettings, key); found {
					return plan, fmt.Errorf("allow.%s.%s means two different things, because the allowance list and a pack setting both use that name. Report this to the pack's author", name, key)
				}
				continue
			}
			if g, isKind := valuedGrantKind(grantPacks[name], key); grantPack && isKind {
				// The user-sourced request (docs/reference/config/rulings.md LC-D16): the values
				// every project asks for that writes no request of its own, read by
				// withUserSourcedRequests. It asks only where the ceiling lets a project ask.
				if _, found, _ := readableSettingByKey(declaredSettings, key); found {
					return plan, fmt.Errorf("allow.%s.%s means two different things, because a grant kind and a pack setting both use that name. Report this to the pack's author", name, key)
				}
				if err := userSourcedRequestError(name, g, readableValue(table, key), readableValue(table, string(LoopholeCeilingOnRequest))); err != nil {
					return plan, err
				}
				continue
			}
			if key == loopholedecl.AllowOffKey && shipsOffSwitch(input.PackSettings, name) {
				// The pack's off switch (docs/reference/config/rulings.md LC-D3), read by
				// loopholes.LaunchBlock, never a setting its loophole is handed.
				if _, found, _ := readableSettingByKey(declaredSettings, key); found {
					return plan, fmt.Errorf("allow.%s.%s means two different things, because the off switch and a pack setting both use that name. Report this to the pack's author", name, key)
				}
				if _, isBool := readableValue(table, key).(bool); !isBool {
					return plan, fmt.Errorf("allow.%s.%s: expected true or false", name, key)
				}
				continue
			}
			setting, found, ambiguous := readableSettingByKey(declaredSettings, key)
			if ambiguous {
				return plan, fmt.Errorf("allow.%s.%s means two different things, because the pack %q declares this setting more than once. Report this to the pack's author", name, key, name)
			}
			if !found {
				return plan, fmt.Errorf("allow.%s.%s is not declared; declared pack settings are %s", name, key, strings.Join(readableSettingNames(declaredSettings), ", "))
			}
			value := readableValue(table, key)
			normalized, settingErr := readableSettingValue(value, setting)
			if settingErr != nil {
				return plan, fmt.Errorf("allow.%s.%s: %w", name, key, settingErr)
			}
			if httpProxyPacks[name] != nil {
				var hpErr error
				normalized, hpErr = validateHTTPProxySettingValue(key, normalized)
				if hpErr != nil {
					return plan, fmt.Errorf("allow.%s.%s: %w", name, key, hpErr)
				}
			}
			if selected[name] {
				putReadableSetting(&plan, name, key, normalized, input.UserOrigins["allow."+name+"."+key])
			}
		}
		if !selected[name] {
			plan.Diagnostics = append(plan.Diagnostics, fmt.Sprintf("allow.%s names an unselected pack; add %q to packs or remove this table", name, name))
		}
	}

	settingPacks := make([]string, 0, len(settings))
	for pack := range settings {
		settingPacks = append(settingPacks, pack)
	}
	sort.Strings(settingPacks)
	for _, pack := range settingPacks {
		declaredSettings := settings[pack]
		if selected[pack] && len(declaredSettings) > 0 {
			if _, authored := allow.Get(pack); !authored {
				plan.Diagnostics = append(plan.Diagnostics, fmt.Sprintf("selected pack %q has no allow.%s settings; declaration defaults are not promoted into user authority", pack, pack))
			}
		}
	}

	requests, err := readableTable(input.Workspace, "requests")
	if err != nil {
		return plan, err
	}
	for _, name := range requests.Keys() {
		if name == authServicesName {
			// [requests].auth_services is the workspace's auth_services request, judged by
			// validateAuthServiceGrantsConfig, not a broker's or a pack's.
			continue
		}
		if name == mcpServersName {
			// [requests].mcp_servers is the workspace's MCP server request (mcpservergrants.go).
			continue
		}
		if name == artifactsGrantName {
			// [requests].artifacts is the workspace's private artifact request (artifactgrants.go).
			continue
		}
		if name == httpProxyConfigKey {
			// Pack-free [requests.http_proxy.<name>] opt-ins are validated by validatePackFreeHTTPProxies.
			continue
		}
		value := readableValue(requests, name)
		if isReadableTableOff(value) {
			if broker, exists := brokers[name]; exists && broker.Ambiguous {
				return plan, fmt.Errorf("requests.%s: two packs that are not selected both define %s, so yolo cannot tell which one you mean. Select one with `yolo pack add <pack>`", name, name)
			}
			if _, broker := brokers[name]; !broker {
				if _, pack := settings[name]; !pack {
					return plan, fmt.Errorf("requests.%s names no declared broker source or pack; declared names: %s", name, strings.Join(readableDeclaredNames(settings, brokers), ", "))
				}
			}
			plan.TableTombstones = append(plan.TableTombstones, ReadableTableTombstone{Path: "requests." + name, Files: cloneOrigins(input.WorkspaceOrigins["requests."+name])})
			continue
		}
		table, ok := asMap(value)
		if !ok {
			return plan, fmt.Errorf("requests.%s: expected a table", name)
		}
		policy, isBroker := brokers[name]
		if isBroker && policy.Ambiguous {
			return plan, fmt.Errorf("requests.%s: two packs that are not selected both define %s, so yolo cannot tell which one you mean. Select one with `yolo pack add <pack>`", name, name)
		}
		if isBroker {
			if index := readableBrokerIndex(plan.Sources, name); index >= 0 {
				policy = plan.Sources[index]
			}
		}
		if !isBroker {
			declaredSettings, exists := settings[name]
			if !exists {
				return plan, fmt.Errorf("requests.%s names no declared broker source or pack; declared names: %s", name, strings.Join(readableDeclaredNames(settings, brokers), ", "))
			}
			grants, grantPack := grantPacks[name]
			for _, key := range table.Keys() {
				if key == loopholedecl.AllowOffKey && shipsOffSwitch(input.PackSettings, name) {
					// The project's off switch for its pack's off-switch loophole (LC-D3, LC-D15),
					// read by loopholes.LaunchBlock for this workspace's launches; it only keeps
					// something off, so it widens nothing a project may not narrow.
					if _, found, _ := readableSettingByKey(declaredSettings, key); found {
						return plan, fmt.Errorf("requests.%s.%s means two different things, because the off switch and a pack setting both use that name. Report this to the pack's author", name, key)
					}
					if _, isBool := readableValue(table, key).(bool); !isBool {
						return plan, fmt.Errorf("requests.%s.%s: expected true or false; write `off = true` to keep %s's loophole off for this workspace, or delete the line to let it run", name, key, name)
					}
					continue
				}
				if grantPack {
					if _, kind := loopholeGrantByKind(grants.Grants, key); kind {
						// A grant kind, read by ResolveLoopholeGrants below.
						if _, found, _ := readableSettingByKey(declaredSettings, key); found {
							return plan, fmt.Errorf("requests.%s.%s means two different things, because a grant kind and a pack setting both use that name. Report this to the pack's author", name, key)
						}
						continue
					}
				}
				setting, found, ambiguous := readableSettingByKey(declaredSettings, key)
				if ambiguous {
					return plan, fmt.Errorf("requests.%s.%s means two different things, because the pack %q declares this setting more than once. Report this to the pack's author", name, key, name)
				}
				if !found && grantPack {
					return plan, fmt.Errorf("requests.%s.%s is not declared; declared grant kinds are %s and pack settings are %s", name, key,
						strings.Join(loopholeGrantKinds(grants.Grants), ", "), strings.Join(readableSettingNames(declaredSettings), ", "))
				}
				if !found {
					return plan, fmt.Errorf("requests.%s.%s is not declared; declared pack settings are %s", name, key, strings.Join(readableSettingNames(declaredSettings), ", "))
				}
				if httpProxyPacks[name] != nil && (key == loopholedecl.SettingKeyHTTPProxyAllowedRoutes || key == loopholedecl.SettingKeyHTTPProxyAllowedMethods) {
					value := readableValue(table, key)
					normalized, settingErr := readableSettingValue(value, setting)
					if settingErr != nil {
						return plan, fmt.Errorf("requests.%s.%s: %w", name, key, settingErr)
					}
					bounded, boundErr := validateHTTPProxyWorkspaceCeilingRequest(name, key, normalized, allow)
					if boundErr != nil {
						return plan, boundErr
					}
					if selected[name] {
						putReadableSetting(&plan, name, key, bounded, input.WorkspaceOrigins["requests."+name+"."+key])
					}
					continue
				}
				if setting.Scope == loopholedecl.SettingScopeUser {
					return plan, fmt.Errorf("requests.%s.%s is a setting only your own config can hold. Set it with `yolo config set allow.%s.%s <value> --user`", name, key, name, key)
				}
				value := readableValue(table, key)
				normalized, settingErr := readableSettingValue(value, setting)
				if settingErr != nil {
					return plan, fmt.Errorf("requests.%s.%s: %w", name, key, settingErr)
				}
				if selected[name] {
					putReadableSetting(&plan, name, key, normalized, input.WorkspaceOrigins["requests."+name+"."+key])
				}
			}
			if !selected[name] {
				plan.Diagnostics = append(plan.Diagnostics, fmt.Sprintf("requests.%s names an unselected pack; add %q to packs or remove this request", name, name))
			}
			continue
		}
		if !selected[policy.Pack] {
			plan.Diagnostics = append(plan.Diagnostics, fmt.Sprintf("requests.%s names an unselected broker pack; add %q to packs or remove this request", name, policy.Pack))
		}
		if policy.CallBroker != nil {
			if err := validateReadableCallBrokerRequests(name, policy, table, selected[policy.Pack], input.WorkspaceOrigins, &plan); err != nil {
				return plan, err
			}
			if raw, has := table.Get("read"); has {
				policy.ReadRequests = map[string]string{}
				if cells, ok := asMap(raw); ok {
					for _, cell := range cells.Keys() {
						policy.ReadRequests[cell], _ = requestWord(readableValue(cells, cell))
					}
				} else {
					policy.ReadRequests[""], _ = requestWord(raw)
				}
			}
			if selected[policy.Pack] {
				if i := readableBrokerIndex(plan.Sources, name); i >= 0 {
					plan.Sources[i] = policy
				}
			}
			continue
		}
		if err := validateNativeReadAliases("requests."+name, table, policy, input.WorkspaceOrigins, false); err != nil {
			return plan, err
		}
		cellValues := map[string]map[string]string{}
		for _, key := range table.Keys() {
			path := "requests." + name + "." + key
			value := readableValue(table, key)
			if len(policy.Cells) > 0 && (key == "working_set" || key == "review_requested" || key == "all") {
				if err := validateBrokerCellTable(path, name, key, value, policy, input.WorkspaceOrigins, input.User, selected[policy.Pack], "", "", "", cellValues, &plan); err != nil {
					return plan, err
				}
				continue
			}
			if key == "read" && policy.ReadCapability != "read" || key == policy.ReadCapability && value == "ask" {
				if err := nativeReadRequest(&plan, "", "", path, value, policy, input.WorkspaceOrigins); err != nil {
					return plan, err
				}
				continue
			}
			if key == "repos" {
				if policy.RemoteHost == brokerscope.AnyRemoteHost {
					return plan, fmt.Errorf("%s: declared remote_host %q cannot accept OWNER/REPO additions; request repositories through a selected named-host source", path, brokerscope.AnyRemoteHost)
				}
				return plan, retiredReposKeyError(path, policy.RemoteHost, value)
			}
			shape, known := readableRequestShape(policy, key)
			setting, settingFound, settingAmbiguous := readableSettingByKey(settings[policy.Pack], key)
			if name == policy.Pack && known && settingFound {
				return plan, fmt.Errorf("%s means two different things, because a broker capability and a pack setting both use that name. Report this to the pack's author", path)
			}
			if name == policy.Pack && !known {
				if settingAmbiguous {
					return plan, fmt.Errorf("%s means two different things, because the pack %q declares this setting more than once. Report this to the pack's author", path, policy.Pack)
				}
				if settingFound {
					if setting.Scope == loopholedecl.SettingScopeUser {
						return plan, fmt.Errorf("%s is a setting only your own config can hold. Set it with `yolo config set allow.%s.%s <value> --user`", path, name, key)
					}
					normalized, settingErr := readableSettingValue(value, setting)
					if settingErr != nil {
						return plan, fmt.Errorf("%s: %w", path, settingErr)
					}
					if selected[policy.Pack] {
						putReadableSetting(&plan, policy.Pack, key, normalized, input.WorkspaceOrigins[path])
					}
					continue
				}
			}
			if !known {
				if err := refuseNakedOrAsymmetricCellKey(path, name, key, policy.Cells); err != nil {
					return plan, err
				}
				return plan, fmt.Errorf("%s is not a canonical request; declared capabilities are %s", path, strings.Join(readableCapabilities(policy), ", "))
			}
			if err := readableRequestType(value, shape); err != nil {
				return plan, fmt.Errorf("%s: %w", path, err)
			}
			if key != policy.ReadCapability && !readableHasCapability(policy, key) {
				return plan, fmt.Errorf("%s has no declared broker kind; declared capabilities are %s", path, strings.Join(readableCapabilities(policy), ", "))
			}
			if shape == SchemaTypeList {
				if err := validateReadableRequestNames(path, legacyKind(policy, key), value); err != nil {
					return plan, err
				}
			}
			if !selected[policy.Pack] {
				continue
			}
			if !slices.Contains(policy.Always, key) && !slices.Contains(policy.OnRequest, key) && !scopedCeilingHolds(input.User, policy.Source, key) {
				plan.Requests = append(plan.Requests, ReadableRequestResult{Path: path, Files: cloneOrigins(input.WorkspaceOrigins[path]), Capability: key, Value: value,
					Status: ReadableRequestSkipped, Reason: outsideCeilingReason(name)})
				continue
			}
			if shape == SchemaTypeList && len(stringList(value)) == 0 || shape == SchemaTypeBoolean && value == false {
				plan.Requests = append(plan.Requests, ReadableRequestResult{Path: path, Files: cloneOrigins(input.WorkspaceOrigins[path]), Capability: key, Value: value,
					Status: ReadableRequestSkipped, Reason: "an empty list or false request asks for no grants"})
				continue
			}
			if legacyKind(policy, key) == brokerscope.KindDispatchRefs {
				runsVal := readableValue(table, "runs")
				if len(stringList(runsVal)) == 0 {
					runsVal = readableValue(table, "dispatch_workflows")
				}
				if len(stringList(runsVal)) == 0 {
					plan.Requests = append(plan.Requests, ReadableRequestResult{Path: path, Files: cloneOrigins(input.WorkspaceOrigins[path]), Capability: key, Value: value,
						Status: ReadableRequestSkipped, Reason: "dispatch_refs widens a runs grant and covers nothing alone; add runs (`yolo request github runs <workflow>.yml`)"})
					continue
				}
			}
			status, reason := ReadableRequestGranted, ""
			if slices.Contains(policy.PendingCapabilities, key) {
				status, reason = ReadableRequestPending, "yolo does not act on this request yet."
			}
			plan.Requests = append(plan.Requests, ReadableRequestResult{Path: path, Files: cloneOrigins(input.WorkspaceOrigins[path]), Capability: key, Value: value, Status: status, Reason: reason})
		}
		if len(policy.Cells) > 0 {
			if err := checkBrokerCellInvariant("requests."+name, name, policy.Cells, cellValues); err != nil {
				return plan, err
			}
		}
		if selected[policy.Pack] {
			if i := readableBrokerIndex(plan.Sources, name); i >= 0 {
				plan.Sources[i] = policy
			}
		}
	}
	if err := readScopedBrokerPolicy(&plan, input, brokers, selected); err != nil {
		return plan, err
	}
	if err := readableNamedRepos(&plan, input, brokers, selected); err != nil {
		return plan, err
	}
	if err := scopedOperationPolicies(&plan, input); err != nil {
		return plan, err
	}
	plan.LoopholeGrants, err = ResolveLoopholeGrants(LoopholeGrantInput{User: input.User, Workspace: input.Workspace,
		Declarations: selectedGrants, UserOrigins: input.UserOrigins, WorkspaceOrigins: input.WorkspaceOrigins})
	if err != nil {
		return plan, err
	}
	return plan, nil
}

// ProduceReadableGateInput resolves actual remotes and selected named-host additions before
// materializing any per-consumer grant. It never fabricates an exact URL from OWNER/REPO.
func ProduceReadableGateInput(workspace string, plan ReadableAllowancePlan) (ReadableGateInput, error) {
	return produceReadableGateInput(workspace, plan, false)
}

// The independent projection is approval data only. The scope collector keeps
// it pending under a legacy record; runtime readers retain the public read floor.
func produceReadableGateInput(workspace string, plan ReadableAllowancePlan, independentWrites bool) (ReadableGateInput, error) {
	input := ReadableGateInput{Requests: cloneReadableRequests(plan.Requests), PackSettings: cloneReadableSettings(plan.PackSettings),
		PackSettingOrigins: cloneReadableSettingOrigins(plan.PackSettingOrigins), TableTombstones: append([]ReadableTableTombstone(nil), plan.TableTombstones...)}
	for i := range input.TableTombstones {
		input.TableTombstones[i].Files = cloneOrigins(input.TableTombstones[i].Files)
	}
	for _, c := range plan.ScopedCeilings {
		c.Always, c.OnRequest = slices.Clone(c.Always), slices.Clone(c.OnRequest)
		c.AlwaysFiles, c.OnRequestFiles = cloneOrigins(c.AlwaysFiles), cloneOrigins(c.OnRequestFiles)
		input.ScopedCeilings = append(input.ScopedCeilings, c)
	}
	for _, policy := range plan.Sources {
		if policy.CallBroker != nil || policy.RemoteHost == brokerscope.AnyRemoteHost {
			continue
		}
		for _, requested := range policy.Repos {
			input.AdditionalRepositories = appendReadableRepository(input.AdditionalRepositories, ReadableRepository{
				Source: policy.Source, RemoteHost: policy.RemoteHost, Repository: requested.Repository, Origin: requested.Path, Files: cloneOrigins(requested.Files),
			})
		}
	}
	for _, policy := range plan.Sources {
		if policy.CallBroker != nil {
			continue // Call-broker cells are validation metadata, not legacy repository grants.
		}
		var remotes brokerscope.Read
		if policy.RemoteHost == brokerscope.AnyRemoteHost {
			remotes = brokerscope.ReadAllRemotes(workspace)
		} else {
			remotes = brokerscope.ReadRemotes(workspace, policy.RemoteHost)
		}
		targets := readableTargets(policy, remotes)
		// The unqualified request lines reach the targets their declaration allows: every remote
		// on the host, or for a source declaring origin, origin alone (GW-D79). The read grants and
		// the user's always ceiling keep every target.
		requestTargets := targets
		var originErr error
		if policy.UnqualifiedRequests == loopholedecl.UnqualifiedRequestsOrigin {
			origin, err := readableOriginTarget(policy, remotes)
			if err != nil {
				requestTargets, originErr = nil, err
			} else {
				requestTargets = []ReadableRepository{origin}
			}
		}
		if policy.RemoteHost == brokerscope.AnyRemoteHost {
			// Canonical named-host identities are available to this consumer as scope inputs;
			// the transport adapter must still resolve exact URLs at the same human gate.
			for _, additional := range input.AdditionalRepositories {
				targets = appendReadableRepository(targets, additional)
			}
			// A named table's literal repository is one the workspace names, so it is a target too (RC-D26);
			// a pattern names no repository a fetch can spell, so it is none.
			for _, named := range plan.NamedRepos {
				if named.Repository == "" || named.Pattern {
					continue
				}
				host, owned, _ := strings.Cut(named.Repository, "/")
				targets = appendReadableRepository(targets, ReadableRepository{Source: policy.Source, RemoteHost: host, Repository: owned,
					Origin: "repos." + named.Name, Files: cloneOrigins(named.Files)})
			}
		}
		// A named table's repository reads with this source's own read grant (GW-D76). It joins no
		// unqualified request line, so it is in readTargets and never in requestTargets.
		namedRead := namedReadTargets(plan.NamedRepos, policy)
		readTargets := cloneReadableRepositories(targets)
		for _, target := range namedRead {
			readTargets = appendReadableRepository(readTargets, target)
		}
		namedRequests, err := namedRequestTargets(workspace, policy, plan.NamedRepos, input.Requests)
		if err != nil {
			return ReadableGateInput{}, err
		}
		// A named table with no repo line names the repository its remote of that name points at, so a
		// request the gate skips still says which repository it is (RC-D26 remedy). An unresolvable
		// remote stays unnamed here; the granted path reports it.
		for i := range input.Requests {
			request := &input.Requests[i]
			if request.Table == "" || request.Source != policy.Source || request.Repository != "" {
				continue
			}
			if j := slices.IndexFunc(plan.NamedRepos, func(n ReadableNamedRepo) bool { return n.Name == request.Table }); j >= 0 {
				if target, err := namedRequestTarget(workspace, policy, plan.NamedRepos[j]); err == nil {
					request.Repository = target.RemoteHost + "/" + target.Repository
				}
			}
		}
		readCapability := ReadableReadCapability{Source: policy.Source, Label: policy.Label, Capability: policy.ReadCapability,
			Always: slices.Contains(policy.Always, policy.ReadCapability), OnRequest: slices.Contains(policy.OnRequest, policy.ReadCapability),
			AlwaysFiles: cloneOrigins(policy.AlwaysOrigins), OnRequestFiles: cloneOrigins(policy.OnRequestOrigins)}
		for _, request := range input.Requests {
			if request.Path == "requests."+policy.Source+"."+policy.ReadCapability {
				readCapability.RequestStatus = request.Status
				readCapability.Requested = request.Status == ReadableRequestGranted && request.Value == true
				readCapability.RequestFiles = cloneOrigins(request.Files)
				break
			}
		}
		input.ReadCapabilities = append(input.ReadCapabilities, readCapability)
		observed := ReadableObservedSource{Source: policy.Source, Label: policy.Label, RemoteHost: policy.RemoteHost,
			Read: cloneBrokerScopeRead(remotes), Targets: cloneReadableRepositories(targets)}
		input.ObservedSources = append(input.ObservedSources, observed)
		readAlways := slices.Contains(policy.Always, policy.ReadCapability)
		readRequested := slices.Contains(policy.OnRequest, policy.ReadCapability) && readableReadRequestedFromResults(input.Requests, policy.Source, policy.ReadCapability)
		readAllowed := readAlways || readRequested
		if originErr != nil && readAllowed && readableLowersAnUnqualifiedGrant(policy, input.Requests) {
			return ReadableGateInput{}, originErr
		}
		if !readAllowed && !independentWrites || len(readTargets) == 0 || len(targets) == 0 {
			for i := range input.Requests {
				request := &input.Requests[i]
				if request.Status != ReadableRequestGranted || request.Capability == "repos" || request.Capability == policy.ReadCapability || !readableRequestOfSource(*request, policy.Source) {
					continue
				}
				if request.Table != "" && (readAllowed || independentWrites) && len(readTargets) > 0 {
					continue // a named table's request lands on its own repository, in readTargets
				}
				request.Status = ReadableRequestSkipped
				if !readAllowed {
					request.Reason = "the broker requires its own always read capability before a write request can take effect; add " + policy.ReadCapability + " to allow." + policy.Source + ".always"
				} else {
					request.Reason = "the workspace has no concrete repository target for this request"
				}
			}
			if !readAllowed && !independentWrites || len(readTargets) == 0 {
				continue
			}
		}
		var decisions []ReadableGrantDecision
		var readOrigins, readFiles []string
		if readAlways {
			readOrigins = append(readOrigins, "allow."+policy.Source+".always."+policy.ReadCapability)
			readFiles = append(readFiles, policy.AlwaysOrigins...)
		}
		if readRequested {
			readOrigin := "requests." + policy.Source + "." + policy.ReadCapability
			readOrigins = append(readOrigins, readOrigin)
			readFiles = append(readFiles, policy.OnRequestOrigins...)
			for _, request := range input.Requests {
				if request.Path == readOrigin {
					readFiles = append(readFiles, request.Files...)
					break
				}
			}
		}
		for _, target := range readTargets {
			if narrowerNeverRefuses(&plan, policy.Source, target, policy.ReadCapability, policy.ReadCapability) {
				continue // a narrower never on this repository refuses its read (design 3.2)
			}
			files := append(cloneOrigins(readFiles), target.Files...)
			origins := readOrigins
			if strings.HasPrefix(target.Origin, "repos.") {
				origins = append(cloneOrigins(readOrigins), target.Origin)
			}
			for _, origin := range origins {
				decisions = appendReadableGrant(decisions, brokerscope.Grant{Kind: brokerscope.KindRead, Repo: target.RemoteHost + "/" + target.Repository, RepoPattern: target.Pattern}, origin, files)
			}
		}
		var explicitCells map[string]bool
		if len(policy.Cells) > 0 {
			explicitCells = lowerBrokerCellRequests(&plan, policy, requestTargets, namedRequests, input.Requests, &decisions)
		}
		for _, capability := range policy.Always {
			if capability == policy.ReadCapability || slices.Contains(policy.PendingCapabilities, capability) {
				continue
			}
			kind := legacyKind(policy, capability)
			if kind == "" || brokerscope.GrantTakesName(kind) {
				continue
			}
			for _, target := range targets {
				if narrowerNeverRefuses(&plan, policy.Source, target, capability, policy.ReadCapability) {
					continue
				}
				decisions = appendReadableGrant(decisions, brokerscope.Grant{Kind: kind, Repo: target.RemoteHost + "/" + target.Repository}, "allow."+policy.Source+".always."+capability, append(cloneOrigins(policy.AlwaysOrigins), target.Files...))
			}
		}
		if len(policy.Cells) > 0 {
			for _, cellPath := range expandCellAlwaysTokens(policy.Cells, policy.Always) {
				for _, target := range targets {
					repo := target.RemoteHost + "/" + target.Repository
					if explicitCells[strings.ToLower(repo)+"\x00"+cellPath] {
						continue
					}
					if _, refused := narrowerNeverCellLine(&plan, policy.Source, target, cellPath, policy.ReadCapability); refused {
						continue
					}
					decisions = appendReadableGrant(decisions, brokerscope.Grant{Kind: brokerscope.KindCell, Repo: repo, RepoPattern: target.Pattern, Cell: cellPath, Value: "true"}, "allow."+policy.Source+".always", append(cloneOrigins(policy.AlwaysOrigins), target.Files...))
				}
			}
		}
		// A scoped always token lowers on each target in this workspace's scope that its repo line admits
		// (GW-D64): a user table adds no identity of its own, so it reaches no repository the scope lacks.
		for _, c := range plan.ScopedCeilings {
			if c.Source != policy.Source {
				continue
			}
			for _, capability := range c.Always {
				if capability == policy.ReadCapability || slices.Contains(policy.PendingCapabilities, capability) {
					continue
				}
				kind := legacyKind(policy, capability)
				if kind == "" || brokerscope.GrantTakesName(kind) {
					continue
				}
				for _, target := range targets {
					if scopedCeilingAdmits(c, target) && !narrowerNeverRefuses(&plan, policy.Source, target, capability, policy.ReadCapability) {
						decisions = appendReadableGrant(decisions, brokerscope.Grant{Kind: kind, Repo: target.RemoteHost + "/" + target.Repository, RepoPattern: target.Pattern},
							"repos."+c.Name+".allow."+policy.Source+".always", cloneOrigins(target.Files))
					}
				}
			}
			if len(policy.Cells) > 0 {
				for _, cellPath := range expandCellAlwaysTokens(policy.Cells, c.Always) {
					for _, target := range targets {
						repo := target.RemoteHost + "/" + target.Repository
						if explicitCells[strings.ToLower(repo)+"\x00"+cellPath] {
							continue
						}
						if scopedCeilingAdmits(c, target) {
							if _, refused := narrowerNeverCellLine(&plan, policy.Source, target, cellPath, policy.ReadCapability); refused {
								continue
							}
							decisions = appendReadableGrant(decisions, brokerscope.Grant{Kind: brokerscope.KindCell, Repo: repo, RepoPattern: target.Pattern, Cell: cellPath, Value: "true"},
								"repos."+c.Name+".allow."+policy.Source+".always", cloneOrigins(target.Files))
						}
					}
				}
			}
		}
		for i := range input.Requests {
			request := input.Requests[i]
			if request.Status != ReadableRequestGranted || !readableRequestOfSource(request, policy.Source) || request.Capability == policy.ReadCapability || slices.Contains(policy.PendingCapabilities, request.Capability) || isCellCapability(request.Capability) {
				continue
			}
			placeOn := requestTargets
			if request.Table != "" {
				placeOn = []ReadableRepository{namedRequests[request.Table]}
			}
			ceilingOrigin := "allow." + policy.Source + ".on_request"
			ceilingFiles := policy.OnRequestOrigins
			broad := slices.Contains(policy.Always, request.Capability) || slices.Contains(policy.OnRequest, request.Capability)
			if slices.Contains(policy.Always, request.Capability) {
				ceilingOrigin, ceilingFiles = "allow."+policy.Source+".always", policy.AlwaysOrigins
			}
			kind := legacyKind(policy, request.Capability)
			if kind == "" {
				continue
			}
			admitted, neverRefused, neverLine := false, false, ""
			for _, placed := range readableRequestGrants(kind, request.Value, placeOn) {
				if line, refused := narrowerNeverLine(&plan, policy.Source, placed.Target, request.Capability, policy.ReadCapability); refused {
					neverRefused, neverLine = true, line
					continue
				}
				origin, files := ceilingOrigin, cloneOrigins(ceilingFiles)
				if !broad {
					// The broad ceiling does not hold the token: only a user table that admits this
					// identity does, and its provenance names that table (GW-D64).
					c, list, ok := scopedCeilingAdmitting(plan.ScopedCeilings, policy.Source, placed.Target, request.Capability)
					if !ok {
						continue
					}
					origin, files = "repos."+c.Name+".allow."+policy.Source+"."+list, nil
				}
				admitted = true
				files = append(files, request.Files...)
				files = append(files, placed.Target.Files...)
				decisions = appendReadableGrant(decisions, placed.Grant, origin, files)
				decisions = appendReadableGrant(decisions, placed.Grant, request.Path, files)
			}
			if neverRefused && !admitted {
				input.Requests[i].Status = ReadableRequestSkipped
				input.Requests[i].Reason = "a narrower never refuses " + request.Capability + " on this repository; remove that line with `yolo config unset " + neverLine + "`, or drop the request"
			} else if !broad && !admitted {
				// Skipped and reported, never fatal: no ceiling admits any identity this request lands on.
				input.Requests[i].Status = ReadableRequestSkipped
				input.Requests[i].Reason = outsideCeilingReason(policy.Source)
			}
		}

		var valid []ReadableGrantDecision
		for i := range decisions {
			if !brokerscope.ValidGrant(decisions[i].Grant) {
				input.Differences = appendReadableDifference(input.Differences, fmt.Sprintf("%s target %q cannot be serialized as grant %q; preserve the typed target and write nothing until the scope is representable", policy.Source, decisions[i].Grant.Repo, decisions[i].Grant.String()))
				continue
			}
			valid = append(valid, decisions[i])
		}
		decisions = valid
		if len(decisions) == 0 {
			continue
		}
		entries := make([]EntryRepo, 0, len(policy.Repos))
		for _, repo := range policy.Repos {
			entries = appendReadableEntry(entries, EntryRepo{Repo: repo.Repository, Files: cloneOrigins(repo.Files)})
		}
		for _, repo := range namedRead {
			entries = appendReadableEntry(entries, EntryRepo{Repo: repo.Repository, Files: cloneOrigins(repo.Files)})
		}
		grants := make([]brokerscope.Grant, len(decisions))
		var grantNotes map[string]string
		for i := range decisions {
			grants[i] = decisions[i].Grant
			if note := CellGateNote(grants[i]); note != "" {
				if grantNotes == nil {
					grantNotes = map[string]string{}
				}
				grantNotes[grants[i].String()] = note
			}
		}
		input.Sources = append(input.Sources, ReadableGateSource{Source: policy.Source, Label: policy.Label, RemoteHost: policy.RemoteHost,
			Read: cloneBrokerScopeRead(remotes), Entry: entries, Targets: readTargets, Grants: grants, Decisions: decisions, GrantNotes: grantNotes})
	}
	return input, nil
}

// WithReadableGateInput passes the producer's exact typed value to a gate-input spy/adapter.
func WithReadableGateInput(workspace string, plan ReadableAllowancePlan, consume func(ReadableGateInput) error) error {
	if consume == nil {
		return fmt.Errorf("readable gate input consumer is required")
	}
	input, err := ProduceReadableGateInput(workspace, plan)
	if err != nil {
		return err
	}
	return consume(input)
}

// ReadableLegacyGrantProjection carries the exact concrete canonical grants and every mismatch;
// a legacy scope the canonical list cannot express is a migration difference, never a wildcard.
type ReadableLegacyGrantProjection struct {
	Raw []brokerscope.Grant
	// Targets retains identities even when the legacy grant grammar cannot serialize them.
	Targets       []ReadableRepository
	Concrete      []brokerscope.Grant
	ScopeFreeRead bool
	Differences   []string
}

func CompareReadableLegacyGrants(source string, legacy, canonical []brokerscope.Grant) ReadableLegacyGrantProjection {
	projection := ReadableLegacyGrantProjection{Raw: append([]brokerscope.Grant(nil), legacy...), Concrete: append([]brokerscope.Grant(nil), canonical...)}
	old, next := map[brokerscope.Grant]bool{}, map[brokerscope.Grant]bool{}
	for _, grant := range legacy {
		old[grant] = true
	}
	for _, grant := range canonical {
		next[grant] = true
	}
	for _, grant := range legacy {
		if !next[grant] {
			projection.Differences = append(projection.Differences, fmt.Sprintf("the old %s grant %q has no exact match in the new format, and converting it would widen what it allows. Keep the old file, which yolo still reads.", source, grant.String()))
		}
	}
	for _, grant := range canonical {
		if !old[grant] {
			projection.Differences = append(projection.Differences, fmt.Sprintf("the converted %s grant %q would allow something different from the old config. Keep the old file, which yolo still reads.", source, grant.String()))
		}
	}
	return projection
}

// ExpandReadableLegacyGrants bounds a legacy AnyRepo grant to the supplied concrete canonical
// scope before comparison. Raw grants remain beside the expansion for provenance and migration;
// an empty scope expands to no grant and never to a global permission.
func ExpandReadableLegacyGrants(source string, raw []brokerscope.Grant, targets []ReadableRepository) ReadableLegacyGrantProjection {
	projection := ReadableLegacyGrantProjection{Raw: append([]brokerscope.Grant(nil), raw...), Targets: cloneReadableRepositories(targets)}
	concrete := map[string]bool{}
	for _, target := range targets {
		identity := target.RemoteHost + "/" + target.Repository
		concrete[strings.ToLower(identity)] = true
		if !brokerscope.ValidGrantRepo(identity) {
			projection.Differences = appendReadableDifference(projection.Differences, fmt.Sprintf("the old %s target %q has no new spelling yet, so yolo wrote nothing for it. Keep the old file, which yolo still reads.", source, identity))
		}
	}
	for _, grant := range raw {
		if grant.Kind == brokerscope.KindRead && grant.Repo == brokerscope.AnyRepo {
			projection.ScopeFreeRead = true
			if len(targets) == 0 {
				projection.Differences = append(projection.Differences, fmt.Sprintf("the old %s read * allows reads that name no repository, and the new format has no way to say that yet, so yolo wrote nothing for it. Keep the old file, which yolo still reads.", source))
			}
		}
		if grant.Repo == brokerscope.AnyRepo {
			if brokerscope.GrantTakesName(grant.Kind) {
				projection.Differences = append(projection.Differences, fmt.Sprintf("the old %s %s grant cannot be written with a wildcard in the new format. Keep the old file, which yolo still reads.", source, grant.Kind))
				continue
			}
			for _, target := range targets {
				identity := target.RemoteHost + "/" + target.Repository
				grant.Repo = identity
				if !brokerscope.ValidGrant(grant) {
					projection.Differences = appendReadableDifference(projection.Differences, fmt.Sprintf("the old %s target %q has no new spelling for the grant %q, so yolo wrote nothing for it. Keep the old file, which yolo still reads.", source, identity, grant.String()))
					continue
				}
				projection.Concrete = appendReadableConcreteGrant(projection.Concrete, grant)
			}
			continue
		}
		if !brokerscope.ValidGrant(grant) || !concrete[strings.ToLower(grant.Repo)] {
			projection.Differences = append(projection.Differences, fmt.Sprintf("the old %s grant %q has no new spelling within the repositories this project has. Keep the old file, which yolo still reads.", source, grant.String()))
			continue
		}
		projection.Concrete = appendReadableConcreteGrant(projection.Concrete, grant)
	}
	return projection
}

func appendReadableDifference(differences []string, difference string) []string {
	if !slices.Contains(differences, difference) {
		return append(differences, difference)
	}
	return differences
}

func appendReadableConcreteGrant(grants []brokerscope.Grant, grant brokerscope.Grant) []brokerscope.Grant {
	if !slices.Contains(grants, grant) {
		return append(grants, grant)
	}
	return grants
}

// ReadableLegacyPackState preserves actual legacy selection and enable-precedence inputs.
type ReadableLegacyPackState struct {
	Selected         bool
	UserEnabled      *bool
	DefaultEnabled   *bool
	WorkspaceEnabled *bool
}

// ReadableLegacySetting preserves the authored scope separately from the declaration's allowed
// scope, so a workspace-permitted setting in user config stays at user scope when projected.
type ReadableLegacySetting struct {
	Key           string
	Value         any
	DeclaredScope string
	OriginScope   string
}

type ReadableLegacyPackMapping struct {
	LegacyName string
	PackHandle string
}

type ReadableLegacyPackProjection struct {
	PackSelected     bool
	MachineOff       *bool
	UserEnabled      *bool
	DefaultEnabled   *bool
	WorkspaceEnabled *bool
	EffectiveEnabled *bool
	AllowSettings    map[string]any
	RequestSettings  map[string]any
	AllowOrigins     map[string][]string
	RequestOrigins   map[string][]string
	Differences      []string
}

func readableEffectiveLegacyEnabled(state ReadableLegacyPackState) bool {
	if state.WorkspaceEnabled != nil {
		return *state.WorkspaceEnabled
	}
	if state.UserEnabled != nil {
		return *state.UserEnabled
	}
	if state.DefaultEnabled != nil {
		return *state.DefaultEnabled
	}
	return false
}

// whose declaration type and authored scope remain representable. It performs no writes.
func ProjectReadableLegacyPack(mapping ReadableLegacyPackMapping, values []ReadableLegacySetting, declarations []loopholedecl.Setting,
	state ReadableLegacyPackState, origins map[string][]string) ReadableLegacyPackProjection {
	projection := ReadableLegacyPackProjection{PackSelected: state.Selected, UserEnabled: cloneBool(state.UserEnabled), DefaultEnabled: cloneBool(state.DefaultEnabled),
		WorkspaceEnabled: cloneBool(state.WorkspaceEnabled), AllowSettings: map[string]any{}, RequestSettings: map[string]any{},
		AllowOrigins: map[string][]string{}, RequestOrigins: map[string][]string{}}
	effective := readableEffectiveLegacyEnabled(state)
	projection.EffectiveEnabled = &effective
	if state.UserEnabled != nil && !*state.UserEnabled || state.WorkspaceEnabled != nil && !*state.WorkspaceEnabled {
		off := !effective
		projection.MachineOff = &off
	}
	if mapping.LegacyName == "" || mapping.PackHandle == "" {
		projection.Differences = append(projection.Differences, "yolo cannot tell which pack these old settings belong to, so it did not convert them. Keep the old file, which yolo still reads.")
		return projection
	}
	if !state.Selected || !effective {
		if len(values) != 0 {
			projection.Differences = append(projection.Differences, "converting these settings would turn on a service that is switched off in the old config, so yolo did not convert them. Keep the old file, which yolo still reads.")
		}
		return projection
	}
	for _, value := range values {
		setting, found, ambiguous := readableSettingByKey(declarations, value.Key)
		if ambiguous {
			projection.Differences = append(projection.Differences, fmt.Sprintf("the old setting %q could belong to more than one setting of the pack %q, so yolo did not convert it. Keep the old file, which yolo still reads.", value.Key, mapping.PackHandle))
			continue
		}
		var normalized any
		var settingErr error
		if found {
			normalized, settingErr = readableSettingValue(value.Value, setting)
		}
		if !found || value.DeclaredScope != setting.Scope || settingErr != nil {
			projection.Differences = append(projection.Differences, fmt.Sprintf("the old setting %q has no matching setting in the pack %q, so yolo did not convert it. Keep the old file, which yolo still reads.", value.Key, mapping.PackHandle))
			continue
		}
		switch value.OriginScope {
		case "user":
			if setting.Scope != loopholedecl.SettingScopeUser && setting.Scope != loopholedecl.SettingScopeWorkspace &&
				setting.Scope != loopholedecl.SettingScopeRequest {
				projection.Differences = append(projection.Differences, fmt.Sprintf("the old setting %q has no new spelling in your user config yet, so yolo did not convert it. Keep the old file, which yolo still reads.", value.Key))
				continue
			}
			projection.AllowSettings[value.Key] = normalized
			projection.AllowOrigins[value.Key] = cloneOrigins(origins[value.Key])
		case "workspace":
			if setting.Scope == loopholedecl.SettingScopeUser {
				projection.Differences = append(projection.Differences, fmt.Sprintf("the old workspace setting %q can only be set in your own config, so yolo did not convert it. Remove it from the workspace file.", value.Key))
				continue
			}
			projection.RequestSettings[value.Key] = normalized
			projection.RequestOrigins[value.Key] = cloneOrigins(origins[value.Key])
		default:
			projection.Differences = append(projection.Differences, fmt.Sprintf("the old setting %q comes from an unknown place (%q), so yolo did not convert it. Keep the old file, which yolo still reads.", value.Key, value.OriginScope))
		}
	}
	return projection
}

// ReadableConcreteTarget associates each granted repository identity with its origin and source.
type ReadableConcreteTarget struct{ Repository ReadableRepository }

// BrokeredGrantKindsUsingReadablePolicy reads the current user scope and returns the grant kinds
// authorized by its selected broker declaration. A canonical `allow.<source>` table is authority
// even when empty; it suppresses the legacy grant_kinds fallback. The shared readable resolver
// validates the declaration and capability mapping before this adapter projects capabilities back
// to the broker's grant kinds. Callers use the returned canonical flag to distinguish a valid
// empty authority from legacy mode, and treat every error as no write authority.
//
// A selected pack whose artifact is missing (a vanished local directory, a remote the pack store
// has not fetched) does not cost the source its authority (skippableMissingPack);
// BrokeredGrantKindsWithNotes names such packs.
func BrokeredGrantKindsUsingReadablePolicy(source string) (kinds []string, canonical bool, err error) {
	kinds, canonical, _, err = BrokeredGrantKindsWithNotes(source)
	return kinds, canonical, err
}

// BrokeredGrantKindsWithNotes is BrokeredGrantKindsUsingReadablePolicy plus the notes a caller
// should show: each selected pack left out because its artifact is missing, with the next step.
// The grant stays in effect; the notes only disclose.
func BrokeredGrantKindsWithNotes(source string) (kinds []string, canonical bool, notes []string, err error) {
	retryAuthorityRead(func() bool {
		kinds, canonical, notes, err = brokeredGrantKindsWithNotesOnce(source)
		return isTransientAuthorityReadErr(err)
	})
	if err != nil {
		if user, sources, note, ok := fallbackLiveUserConfigSnapshot(paths.UserConfigPath(), err); ok {
			kinds, canonical, notes, err = brokeredGrantKindsWithNotesFromUser(source, user, sources)
			notes = append([]string{note}, notes...)
		}
	}
	return kinds, canonical, notes, err
}

func brokeredGrantKindsWithNotesOnce(source string) (kinds []string, canonical bool, notes []string, err error) {
	user, sources, err := userScopeConfigWithSourcesDirect(true, func(string) {})
	if err != nil {
		return nil, true, nil, err
	}
	return brokeredGrantKindsWithNotesFromUser(source, user, sources)
}

func brokeredGrantKindsWithNotesFromUser(source string, user *jsonx.OrderedMap, sources *Sources) (kinds []string, canonical bool, notes []string, err error) {
	allowValue, hasAllow := user.Get("allow")
	if hasAllow {
		allow, ok := asMap(allowValue)
		if !ok {
			return nil, true, nil, fmt.Errorf("allow: expected a table")
		}
		if _, canonical = allow.Get(source); canonical {
			selected, declarations, settings, notes, err := readableBrokerSelection(user, sources)
			if err != nil {
				return nil, true, nil, err
			}
			plan, err := ResolveReadableAllowance(ReadableAllowanceInput{
				User: ownAllowanceOnly(user, allow, source), SelectedPacks: selected, Declarations: declarations, PackSettings: settings,
			})
			if err != nil {
				return nil, true, nil, err
			}
			var policy *ReadableBrokerPolicy
			for i := range plan.Sources {
				if plan.Sources[i].Source == source {
					policy = &plan.Sources[i]
					break
				}
			}
			if policy == nil {
				// A valid `off` tombstone carries canonical authority but no allowance.
				return nil, true, notes, nil
			}
			kinds, err := readablePolicyGrantKinds(*policy, declarations)
			return kinds, true, notes, err
		}
	}
	return grantKindsOf(user, source), false, nil, nil
}

// BrokeredGrantKindsForRepo is the grant kinds a source's broker may act on for repo, a concrete
// `<host>/<owner>/<repo>`: the broad kinds BrokeredGrantKindsUsingReadablePolicy gives, and the kinds
// of each user `[repos.<name>.allow.<source>]` whose repo line admits repo (GW-D64). It rereads the
// user config at every call and resolves only this source's tables, so another broker's table
// cannot fail this call. Any error, or a repo that is not a concrete identity, gives no kinds. A
// scoped table with no broad `allow.<source>` makes the source canonical, so the legacy grant_kinds
// fallback is not read beside it.
func BrokeredGrantKindsForRepo(source, repo string) (kinds []string, canonical bool, err error) {
	kinds, canonical, _, err = BrokeredGrantKindsForRepoWithNotes(source, repo)
	return kinds, canonical, err
}

// BrokeredGrantKindsForRepoWithNotes is BrokeredGrantKindsForRepo plus the notes a caller should
// surface: a fallback to the last readable user config, and each pack skipped from the selection.
func BrokeredGrantKindsForRepoWithNotes(source, repo string) (kinds []string, canonical bool, notes []string, err error) {
	retryAuthorityRead(func() bool {
		kinds, canonical, notes, err = brokeredGrantKindsForRepoOnce(source, repo)
		return isTransientAuthorityReadErr(err)
	})
	if err != nil {
		if user, sources, note, ok := fallbackLiveUserConfigSnapshot(paths.UserConfigPath(), err); ok {
			kinds, canonical, notes, err = brokeredGrantKindsForRepoFromUser(source, repo, user, sources)
			notes = append([]string{note}, notes...)
		}
	}
	return kinds, canonical, notes, err
}

func brokeredGrantKindsForRepoOnce(source, repo string) (kinds []string, canonical bool, notes []string, err error) {
	host, owned, _ := strings.Cut(repo, "/")
	if !brokerscope.ValidRepo(owned) || host == "" {
		return nil, true, nil, fmt.Errorf("%q is not a concrete repository identity", repo)
	}
	user, sources, err := userScopeConfigWithSourcesDirect(true, func(string) {})
	if err != nil {
		return nil, true, nil, err
	}
	return brokeredGrantKindsForRepoFromUser(source, repo, user, sources)
}

func brokeredGrantKindsForRepoFromUser(source, repo string, user *jsonx.OrderedMap, sources *Sources) (kinds []string, canonical bool, notes []string, err error) {
	host, owned, _ := strings.Cut(repo, "/")
	if !brokerscope.ValidRepo(owned) || host == "" {
		return nil, true, nil, fmt.Errorf("%q is not a concrete repository identity", repo)
	}
	broad, broadCanonical, notes, err := brokeredGrantKindsWithNotesFromUser(source, user, sources)
	if err != nil {
		return nil, true, nil, err
	}
	tables, err := scopedCeilingTables(user, source)
	if err != nil {
		return nil, true, nil, err
	}
	if len(tables) == 0 {
		return broad, broadCanonical, notes, nil
	}
	selected, declarations, settings, _, err := readableBrokerSelection(user, sources)
	if err != nil {
		return nil, true, nil, err
	}
	if broadCanonical {
		kinds = append(kinds, broad...)
	}
	// The user's repository lines as the gate sees them, so a narrower `never` governs here exactly
	// as it does at launch (narrowerNeverRefuses): the live answer never outlasts a never added later.
	var lines ReadableAllowancePlan
	var policy ReadableBrokerPolicy
	for _, t := range tables {
		plan, err := ResolveReadableAllowance(ReadableAllowanceInput{User: scopedAllowOnly(source, t.table),
			SelectedPacks: selected, Declarations: declarations, PackSettings: settings})
		if err != nil {
			return nil, true, nil, fmt.Errorf("repos.%s.allow.%s: %w", t.name, source, err)
		}
		i := readableBrokerIndex(plan.Sources, source)
		if i < 0 {
			continue
		}
		scopedKinds, err := readablePolicyGrantKinds(plan.Sources[i], declarations)
		if err != nil {
			return nil, true, nil, err
		}
		policy = plan.Sources[i]
		lineHost := namedRepoHost(t.line)
		lines.NativeCeilings = append(lines.NativeCeilings, ReadableScopedCeiling{Name: t.name, Source: source, Host: lineHost,
			Repository: strings.TrimPrefix(t.line, lineHost+"/"), Always: plan.Sources[i].Always, OnRequest: plan.Sources[i].OnRequest, Never: plan.Sources[i].Never})
		if pHost, pattern, _ := strings.Cut(t.line, "/"); pHost == host && brokerscope.Admits(pattern, owned) {
			kinds = append(kinds, scopedKinds...)
		}
	}
	target := ReadableRepository{RemoteHost: host, Repository: owned}
	kept := kinds[:0:0]
	for _, kind := range kinds {
		if capability := policy.KindCapabilities[kind]; capability == "" || !narrowerNeverRefuses(&lines, source, target, capability, policy.ReadCapability) {
			kept = append(kept, kind)
		}
	}
	return kept, true, notes, nil
}

// scopedCeiling is one user `[repos.<name>]` table's `allow.<source>`, with its repo line.
type scopedCeiling struct {
	name, line string
	table      *jsonx.OrderedMap
}

// scopedCeilingTables are the user `[repos.<name>.allow.<source>]` tables, in the config's order.
func scopedCeilingTables(user *jsonx.OrderedMap, source string) ([]scopedCeiling, error) {
	repos, err := readableTable(user, "repos")
	if err != nil {
		return nil, err
	}
	var out []scopedCeiling
	for _, name := range repos.Keys() {
		table, ok := asMap(readableValue(repos, name))
		if !ok {
			continue
		}
		allow, ok := asMap(readableValue(table, "allow"))
		if !ok {
			continue
		}
		value, found := allow.Get(source)
		if !found {
			continue
		}
		own, ok := asMap(value)
		if !ok {
			return nil, fmt.Errorf("repos.%s.allow.%s: expected a table", name, source)
		}
		line, _ := readableValue(table, "repo").(string)
		out = append(out, scopedCeiling{name: name, line: line, table: own})
	}
	return out, nil
}

// ownAllowanceOnly is user with its `allow` table narrowed to allow.<source>, the only entry a
// broker's write authority reads. A running broker rereads the user config at every call, and
// outlives the yolo that started it: a newer `yolo allow` can write another source's table in
// capability names this broker's packs do not declare (2026-11-09: `allow.github.on_request`
// respelled `dispatch_workflows` as `runs`), and resolving that entry here would withdraw this
// source's grants over a table that does not govern them. allow.<source> itself is still
// resolved in full, so an entry of its own this yolo cannot validate still fails closed. The user
// `repos` tables are left out too: their repository ceilings are read by BrokeredGrantKindsForRepo,
// per identity, and a table for another source or host must not fail this one. user is left
// untouched.
func ownAllowanceOnly(user, allow *jsonx.OrderedMap, source string) *jsonx.OrderedMap {
	own := jsonx.NewOrderedMap()
	if value, ok := allow.Get(source); ok {
		own.Set(source, value)
	}
	narrowed := jsonx.NewOrderedMap()
	for _, key := range user.Keys() {
		if key == "repos" {
			continue
		}
		value, _ := user.Get(key)
		if key == "allow" {
			value = own
		}
		narrowed.Set(key, value)
	}
	return narrowed
}

// readablePolicyGrantKinds projects a resolved broker policy back onto the grant kinds of its
// selected declaration: each kind whose capability the policy allows, always or on request, and
// that is not pending.
func readablePolicyGrantKinds(policy ReadableBrokerPolicy, declarations []ReadableBrokerDeclaration) ([]string, error) {
	for _, declaration := range declarations {
		if declaration.Pack != policy.Pack || declaration.Brokered.Source != policy.Source {
			continue
		}
		var kinds []string
		for _, kind := range declaration.Brokered.Grants {
			capability := policy.KindCapabilities[kind]
			if capability != "" && !slices.Contains(policy.PendingCapabilities, capability) &&
				(slices.Contains(policy.Always, capability) || slices.Contains(policy.OnRequest, capability)) {
				kinds = append(kinds, kind)
			}
		}
		return kinds, nil
	}
	return nil, fmt.Errorf("selected broker declaration for %q is missing", policy.Source)
}

// UserBrokerAuthority is what one user config grants a broker source for every workspace:
// whether every workspace reads its own approved scope, and the grant kinds a project may
// request, sorted. It is the brokers' answer, whichever spelling the config uses.
type UserBrokerAuthority struct {
	Source     string
	Read       bool
	GrantKinds []string
	// Scoped are the user `[repos.<name>.allow.<source>]` tables, rendered as their name, repo line
	// and lists, sorted: two user configs whose repository ceilings differ never compare equal (GW-D64).
	Scoped []string
	// Problem is the readable resolver's refusal, "" when it resolved.
	Problem string
}

// UserBrokerAuthorityOf reads user, a user config as the readers made it, the way the brokers
// do: a source with an `allow.<source>` table answers through the readable resolver
// (ResolveReadableAllowance, as BrokeredGrantKindsUsingReadablePolicy does), with selected the
// packs the config selects; any other answers through the legacy `brokered.<source>` readers. It
// reads nothing from disk, so `yolo config migrate` can prove a conversion against it. One entry
// per source the declarations name, in their order.
func UserBrokerAuthorityOf(user *jsonx.OrderedMap, selected []string, declarations []ReadableBrokerDeclaration) []UserBrokerAuthority {
	if user == nil {
		user = jsonx.NewOrderedMap()
	}
	allow, _ := asMap(readableValue(user, "allow"))
	var out []UserBrokerAuthority
	seen := map[string]bool{}
	for _, declaration := range declarations {
		source := declaration.Brokered.Source
		if seen[source] {
			continue
		}
		seen[source] = true
		a := UserBrokerAuthority{Source: source}
		var table any
		hasTable := false
		if allow != nil {
			table, hasTable = allow.Get(source)
		}
		if !hasTable {
			a.Read = containsGrant(userGrantsOf(user, source), brokerscope.Grant{Kind: brokerscope.KindRead, Repo: brokerscope.AnyRepo})
			// A legacy user `loopholes.<broker>.enabled: true` is the read grant on every
			// repository while the broker's pack is selected (docs/reference/config/rulings.md
			// LC-D2, a user broker switch); with the pack not selected it ran nothing.
			if on, set := legacyEnabled(legacyLoopholeBlock(user, declaration.Label)); on && set && declaration.ReadCapability != "" &&
				slices.Contains(selected, declaration.Pack) {
				a.Read = true
			}
			a.GrantKinds = grantKindsOf(user, source)
		} else {
			// Only this source's table: another `allow` table answers to its own declaration,
			// which is not this source's question.
			onlyAllow := jsonx.NewOrderedMap()
			onlyAllow.Set(source, table)
			only := jsonx.NewOrderedMap()
			only.Set("allow", onlyAllow)
			plan, err := ResolveReadableAllowance(ReadableAllowanceInput{User: only, SelectedPacks: selected, Declarations: declarations})
			if err != nil {
				a.Problem = err.Error()
			} else if i := readableBrokerIndex(plan.Sources, source); i >= 0 {
				policy := plan.Sources[i]
				a.Read = slices.Contains(policy.Always, policy.ReadCapability)
				if a.GrantKinds, err = readablePolicyGrantKinds(policy, declarations); err != nil {
					a.Problem = err.Error()
				}
			}
		}
		sort.Strings(a.GrantKinds)
		if tables, err := scopedCeilingTables(user, source); err != nil {
			a.Problem = err.Error()
		} else {
			for _, t := range tables {
				a.Scoped = append(a.Scoped, fmt.Sprintf("repos.%s %s always=%v on_request=%v", t.name, t.line,
					stringList(readableValue(t.table, "always")), stringList(readableValue(t.table, "on_request"))))
			}
			sort.Strings(a.Scoped)
		}
		out = append(out, a)
	}
	return out
}

// readableDeclarations validates the selected broker and pack declarations and resolves their
// ownership before any canonical authority can reach a broker.
func readableDeclarations(input ReadableAllowanceInput) (map[string][]loopholedecl.Setting, map[string]ReadableBrokerPolicy, error) {
	settings := map[string][]loopholedecl.Setting{}
	brokers := map[string]ReadableBrokerPolicy{}
	selected := readableSet(input.SelectedPacks)
	for _, declaration := range input.PackSettings {
		if declaration.Pack == "" {
			return nil, nil, fmt.Errorf("empty pack declaration")
		}
		settings[declaration.Pack] = append(settings[declaration.Pack], declaration.Settings...)
	}
	for _, declaration := range input.Declarations {
		if declaration.CallBroker != nil {
			callBroker := declaration.CallBroker
			if declaration.Pack == "" || declaration.Label == "" || callBroker.Source == "" || declaration.Brokered.Source != "" || declaration.ReadCapability != "" || len(declaration.KindCapabilities) > 0 || len(declaration.PendingCapabilities) > 0 {
				return nil, nil, fmt.Errorf("pack %q call-broker declaration needs a pack handle, label and source, and must not contain legacy broker metadata", declaration.Pack)
			}
			policy := ReadableBrokerPolicy{Pack: declaration.Pack, Label: declaration.Label, Source: callBroker.Source,
				CallBroker: cloneReadableCallBroker(callBroker), ReadAvailable: readableCallBrokerHasReads(callBroker, scopedDeclarationGrants(input.PackSettings, declaration.Pack, declaration.Label))}
			if previous, found := brokers[callBroker.Source]; found {
				previousSelected, currentSelected := selected[previous.Pack], selected[declaration.Pack]
				switch {
				case previousSelected && currentSelected:
					return nil, nil, fmt.Errorf("broker source %q is declared by two selected packs %q and %q", callBroker.Source, previous.Pack, declaration.Pack)
				case currentSelected:
					brokers[callBroker.Source] = policy
				case previousSelected:
				default:
					previous.Ambiguous = true
					brokers[callBroker.Source] = previous
				}
			} else {
				brokers[callBroker.Source] = policy
			}
			settings[declaration.Pack] = append(settings[declaration.Pack], declaration.Settings...)
			continue
		}
		b := declaration.Brokered
		if declaration.Pack == "" || declaration.Label == "" || b.Source == "" || declaration.ReadCapability == "" {
			return nil, nil, fmt.Errorf("pack %q broker declaration needs a pack handle, label, source and read capability", declaration.Pack)
		}
		if declaration.ReadCapability == "repos" || declaration.ReadCapability == "always" || declaration.ReadCapability == "on_request" {
			return nil, nil, fmt.Errorf("pack %q read capability %q collides with allowance/request table fields", declaration.Pack, declaration.ReadCapability)
		}
		mapping := map[string]string{}
		seenKinds, seenCapabilities := map[string]bool{}, map[string]string{}
		for _, kind := range b.Grants {
			if seenKinds[kind] {
				return nil, nil, fmt.Errorf("pack %q source %q repeats declared grant kind %q", declaration.Pack, b.Source, kind)
			}
			seenKinds[kind] = true
			if kind == brokerscope.KindRead {
				return nil, nil, fmt.Errorf("pack %q source %q must declare read capability separately, not map the read grant kind", declaration.Pack, b.Source)
			}
			capability, found := declaration.KindCapabilities[kind]
			if !found || capability == "" {
				return nil, nil, fmt.Errorf("pack %q source %q grant kind %q has no canonical capability mapping", declaration.Pack, b.Source, kind)
			}
			if capability == declaration.ReadCapability {
				return nil, nil, fmt.Errorf("pack %q maps read capability %q onto write grant kind %q", declaration.Pack, capability, kind)
			}
			if capability == "repos" || capability == "always" || capability == "on_request" {
				return nil, nil, fmt.Errorf("pack %q maps capability %q, which collides with allowance/request table fields", declaration.Pack, capability)
			}
			if other, exists := seenCapabilities[capability]; exists {
				return nil, nil, fmt.Errorf("pack %q maps capability %q ambiguously to grant kinds %q and %q", declaration.Pack, capability, other, kind)
			}
			seenCapabilities[capability] = kind
			mapping[kind] = capability
		}
		for kind := range declaration.KindCapabilities {
			if _, found := mapping[kind]; !found {
				return nil, nil, fmt.Errorf("pack %q maps undeclared grant kind %q; declared: %s", declaration.Pack, kind, strings.Join(b.Grants, ", "))
			}
		}
		pending := []string{}
		for _, capability := range declaration.PendingCapabilities {
			if capability == declaration.ReadCapability || !readableHasMappedCapability(mapping, capability) || slices.Contains(pending, capability) {
				return nil, nil, fmt.Errorf("pack %q pending capability %q must uniquely name a declared non-read broker grant capability", declaration.Pack, capability)
			}
			pending = append(pending, capability)
		}
		settings[declaration.Pack] = append(settings[declaration.Pack], declaration.Settings...)
		policy := ReadableBrokerPolicy{Pack: declaration.Pack, Label: declaration.Label, Source: b.Source, RemoteHost: b.RemoteHost,
			Cells:          cloneReadableCells(b.Cells),
			ReadCapability: declaration.ReadCapability, KindCapabilities: mapping, PendingCapabilities: pending,
			UnqualifiedRequests: b.UnqualifiedRequests, ReadAvailable: true, ReadMaxFor: b.ReadMaxFor}
		if previous, found := brokers[b.Source]; found {
			previousSelected, currentSelected := selected[previous.Pack], selected[declaration.Pack]
			switch {
			case previousSelected && currentSelected:
				return nil, nil, fmt.Errorf("broker source %q is declared by two selected packs %q and %q", b.Source, previous.Pack, declaration.Pack)
			case currentSelected:
				brokers[b.Source] = policy
			case previousSelected:
				// An irrelevant unselected declaration cannot shadow the selected source.
			default:
				previous.Ambiguous = true
				brokers[b.Source] = previous
			}
		} else {
			brokers[b.Source] = policy
		}
	}
	return settings, brokers, nil
}

func readableTable(config *jsonx.OrderedMap, key string) (*jsonx.OrderedMap, error) {
	if config == nil {
		return jsonx.NewOrderedMap(), nil
	}
	value, found := config.Get(key)
	if !found {
		return jsonx.NewOrderedMap(), nil
	}
	if value == nil {
		return nil, fmt.Errorf("%s: expected a table", key)
	}
	table, ok := asMap(value)
	if !ok {
		return nil, fmt.Errorf("%s: expected a table", key)
	}
	return table, nil
}
func isReadableTableOff(value any) bool {
	text, ok := value.(string)
	return ok && text == "off"
}

func readableValue(table *jsonx.OrderedMap, key string) any { value, _ := table.Get(key); return value }

func readableStringList(value any, path string) ([]string, error) {
	if list, ok := value.([]string); ok {
		return append([]string(nil), list...), nil
	}
	list, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("%s: expected a list of strings", path)
	}
	out := make([]string, len(list))
	for i, item := range list {
		text, ok := item.(string)
		if !ok || text == "" {
			return nil, fmt.Errorf("%s[%d]: expected a non-empty string", path, i)
		}
		out[i] = text
	}
	return out, nil
}

func validateReadableCallBrokerCeiling(source, field string, values []string, broker *loopholedecl.CallBroker, grants []loopholedecl.Grant) ([]string, error) {
	out, seen := make([]string, 0, len(values)), map[string]bool{}
	for i, token := range values {
		// A source named like its pack shares these lists with declared grant kinds.
		// ResolveLoopholeGrants reads those from the original input below; never turn
		// a standing grant into a table/cell ceiling in this reader.
		if _, declared := loopholeGrantByKind(grants, token); declared && field != "never" {
			continue
		}
		valid := token == "read" && readableCallBrokerHasReads(broker, grants)
		for _, cell := range broker.Cells {
			if cell.IsRead() && (token == "read" || token == "read."+cell.Name) {
				valid = true
			}

			for _, table := range cell.Tables {
				if token == table || token == table+"."+cell.Name {
					valid = true
				}
			}
		}
		if !valid {
			return nil, fmt.Errorf("allow.%s.%s[%d]: %q is not a setting this call broker declares", source, field, i, token)
		}
		if seen[token] {
			return nil, fmt.Errorf("allow.%s.%s[%d]: %q is listed twice", source, field, i, token)
		}
		seen[token] = true
		out = append(out, token)
	}
	return out, nil
}

func validateReadableCallBrokerRequests(source string, policy ReadableBrokerPolicy, requests *jsonx.OrderedMap, selected bool, origins map[string][]string, plan *ReadableAllowancePlan) error {
	broker := policy.CallBroker
	if broker == nil {
		return nil
	}
	values := make(map[string]map[string]bool)
	for _, cell := range broker.Cells {
		values[cell.Name] = map[string]bool{}
		for table, enabled := range cell.Default {
			values[cell.Name][table] = enabled
		}
	}
	for _, table := range requests.Keys() {
		if table == "read" {
			raw := readableValue(requests, table)
			if _, ok := asMap(raw); ok || raw == "ask" {
				if err := refuseLegacyBrokerPolicyLine("requests."+source+".read", origins); err != nil {
					return err
				}
			}
			if err := validateScopedReadRequest("requests."+source+".read", readableValue(requests, table), policy); err != nil {
				return err
			}
			continue
		}
		path := "requests." + source + "." + table
		if table != "working_set" && table != "all" {
			return fmt.Errorf("%s: not a declared call-broker table; use working_set or all", path)
		}
		raw := readableValue(requests, table)
		cells, ok := asMap(raw)
		if !ok {
			return fmt.Errorf("%s: expected a table of declared call-broker cells", path)
		}
		for _, name := range cells.Keys() {
			cell, found := callBrokerCell(broker, name)
			cellPath := path + "." + name
			if !found {
				return fmt.Errorf("%s: not a declared call-broker cell", cellPath)
			}
			if !slices.Contains(cell.Tables, table) {
				return fmt.Errorf("%s: this call broker does not declare this setting. Use a declared one, or remove this key", cellPath)
			}
			value := readableValue(cells, name)
			requested := false
			switch typed := value.(type) {
			case bool:
				requested = typed
			case string:
				if typed != "ask" {
					return fmt.Errorf("%s: expected true, false, or \"ask\"", cellPath)
				}
			default:
				return fmt.Errorf("%s: expected true, false, or \"ask\"", cellPath)
			}
			values[name][table] = requested
			if !selected || !requested {
				continue
			}
			capability := table + "." + name
			allowed := readableCallBrokerCeilingAllows(policy, table, name)
			status, reason := ReadableRequestPending, "yolo does not act on this request yet."
			if !allowed {
				status, reason = ReadableRequestSkipped, outsideCeilingReason(source)
			}
			plan.Requests = append(plan.Requests, ReadableRequestResult{Path: cellPath, Files: cloneOrigins(origins[cellPath]), Capability: capability, Value: requested, Status: status, Reason: reason})
		}
	}
	for _, cell := range broker.Cells {
		if slices.Contains(cell.Tables, "working_set") && slices.Contains(cell.Tables, "all") && values[cell.Name]["all"] && !values[cell.Name]["working_set"] {
			return fmt.Errorf("requests.%s: all.%s = true but working_set.%s is not true; keep working_set at least as permissive as all, or change all to false/\"ask\"", source, cell.Name, cell.Name)
		}
	}
	return nil
}

func callBrokerCell(broker *loopholedecl.CallBroker, name string) (loopholedecl.CallBrokerCell, bool) {
	for _, cell := range broker.Cells {
		if cell.Name == name {
			return cell, true
		}
	}
	return loopholedecl.CallBrokerCell{}, false
}

func readableCallBrokerCeilingAllows(policy ReadableBrokerPolicy, table, cell string) bool {
	for _, capability := range append(append([]string(nil), policy.Always...), policy.OnRequest...) {
		if capability == table || capability == table+"."+cell || (table == "working_set" && (capability == "all" || capability == "all."+cell)) {
			return true
		}
	}
	return false
}

func validateReadableCapabilities(source, field string, values []string, policy ReadableBrokerPolicy) ([]string, error) {
	out, seen := make([]string, 0, len(values)), map[string]bool{}
	for i, capability := range values {
		if capability == "read" && policy.ReadCapability != "read" {
			capability = policy.ReadCapability
		}
		if strings.HasPrefix(capability, "read.") {
			return nil, fmt.Errorf("allow.%s.%s[%d]: use the native read word %s, not %s", source, field, i, policy.ReadCapability, capability)
		}
		if err := refuseNakedOrAsymmetricCellKey(fmt.Sprintf("allow.%s.%s[%d]", source, field, i), source, capability, policy.Cells); err != nil {
			return nil, err
		}
		if !readableHasCapability(policy, capability) {
			return nil, fmt.Errorf("allow.%s.%s[%d]: %q is not declared; declared capabilities: %s", source, field, i, capability, strings.Join(readableCapabilities(policy), ", "))
		}
		if seen[capability] {
			return nil, fmt.Errorf("allow.%s.%s[%d]: capability %q is listed twice", source, field, i, capability)
		}
		seen[capability] = true
		out = append(out, capability)
	}
	return out, nil
}
func readableHasMappedCapability(mapping map[string]string, capability string) bool {
	for _, mapped := range mapping {
		if mapped == capability {
			return true
		}
	}
	return false
}

func readableRequestShape(policy ReadableBrokerPolicy, capability string) (SchemaType, bool) {
	if capability == policy.ReadCapability {
		return SchemaTypeBoolean, true
	}
	kind := legacyKind(policy, capability)
	if kind == "" {
		return 0, false
	}
	if brokerscope.GrantTakesName(kind) {
		return SchemaTypeList, true
	}
	return SchemaTypeBoolean, true
}

func readableHasCapability(policy ReadableBrokerPolicy, name string) bool {
	if name == policy.ReadCapability {
		return true
	}
	if isBrokerCellToken(policy.Cells, name) {
		return true
	}
	for _, cap := range policy.KindCapabilities {
		if cap == name {
			return true
		}
	}
	return false
}
func readableCapabilities(policy ReadableBrokerPolicy) []string {
	if policy.CallBroker != nil {
		var capabilities []string
		for _, cell := range policy.CallBroker.Cells {
			for _, table := range cell.Tables {
				capabilities = append(capabilities, table+"."+cell.Name)
			}
		}
		sort.Strings(capabilities)
		return capabilities
	}
	seen := map[string]bool{policy.ReadCapability: true}
	out := []string{policy.ReadCapability}
	var rest []string
	for _, cap := range policy.KindCapabilities {
		if !seen[cap] {
			seen[cap] = true
			rest = append(rest, cap)
		}
	}
	for _, cell := range policy.Cells {
		for _, table := range cell.Tables {
			token := table + "." + cell.Name
			if !seen[token] {
				seen[token] = true
				rest = append(rest, token)
			}
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}
func readableSettingNames(settings []loopholedecl.Setting) []string {
	out := make([]string, 0, len(settings))
	for _, setting := range settings {
		out = append(out, setting.Key)
	}
	return out
}
func readableDeclaredNames(settings map[string][]loopholedecl.Setting, brokers map[string]ReadableBrokerPolicy) []string {
	seen, out := map[string]bool{}, []string{}
	for name := range settings {
		seen[name] = true
		out = append(out, name)
	}
	for name := range brokers {
		if !seen[name] {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}
func readableRequestType(value any, kind SchemaType) error {
	if kind == SchemaTypeList {
		values, err := readableStringList(value, "request")
		if err != nil {
			return fmt.Errorf("expected a list of strings")
		}
		seen := map[string]bool{}
		for _, item := range values {
			if item == "" || seen[item] {
				return fmt.Errorf("entries must be non-empty and unique")
			}
			seen[item] = true
		}
		return nil
	}
	if kind == SchemaTypeBoolean {
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("expected a boolean")
		}
	}
	return nil
}
func readableSettingByKey(settings []loopholedecl.Setting, key string) (loopholedecl.Setting, bool, bool) {
	var found loopholedecl.Setting
	count := 0
	for _, setting := range settings {
		if setting.Key == key {
			found = setting
			count++
		}
	}
	return found, count > 0, count > 1
}

func readableSettingValue(value any, setting loopholedecl.Setting) (any, error) {
	normalized, message := loopholedecl.CoerceSettingValue(setting.Type, value)
	if message != "" {
		return nil, fmt.Errorf("%s", message)
	}
	return normalized, nil
}

func putReadableSetting(plan *ReadableAllowancePlan, pack, key string, value any, origins []string) {
	if plan.PackSettings[pack] == nil {
		plan.PackSettings[pack] = map[string]any{}
		plan.PackSettingOrigins[pack] = map[string][]string{}
	}
	plan.PackSettings[pack][key] = value
	for _, origin := range origins {
		if !slices.Contains(plan.PackSettingOrigins[pack][key], origin) {
			plan.PackSettingOrigins[pack][key] = append(plan.PackSettingOrigins[pack][key], origin)
		}
	}
}
func readableSet(values []string) map[string]bool {
	out := map[string]bool{}
	for _, value := range values {
		out[value] = true
	}
	return out
}
func cloneOrigins(values []string) []string { return append([]string(nil), values...) }
func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
func cloneBrokerScopeRead(read brokerscope.Read) brokerscope.Read {
	read.Remotes = append([]brokerscope.Remote(nil), read.Remotes...)
	read.Excluded = append([]string(nil), read.Excluded...)
	return read
}

func cloneReadableRepositories(repositories []ReadableRepository) []ReadableRepository {
	out := append([]ReadableRepository(nil), repositories...)
	for i := range out {
		out[i].Files = cloneOrigins(out[i].Files)
	}
	return out
}

func cloneReadableSettingOrigins(origins map[string]map[string][]string) map[string]map[string][]string {
	out := make(map[string]map[string][]string, len(origins))
	for pack, settings := range origins {
		copy := make(map[string][]string, len(settings))
		for key, files := range settings {
			copy[key] = cloneOrigins(files)
		}
		out[pack] = copy
	}
	return out
}

func cloneReadableSettings(settings map[string]map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(settings))
	for pack, values := range settings {
		copy := make(map[string]any, len(values))
		for key, value := range values {
			switch typed := value.(type) {
			case []string:
				copy[key] = append([]string(nil), typed...)
			default:
				copy[key] = value
			}
		}
		out[pack] = copy
	}
	return out
}

func cloneReadableRequests(requests []ReadableRequestResult) []ReadableRequestResult {
	out := append([]ReadableRequestResult(nil), requests...)
	for i := range out {
		out[i].Files = cloneOrigins(out[i].Files)
		switch value := out[i].Value.(type) {
		case []any:
			out[i].Value = append([]any(nil), value...)
		case []string:
			out[i].Value = append([]string(nil), value...)
		}
	}
	return out
}
func readableBrokerIndex(policies []ReadableBrokerPolicy, source string) int {
	for i := range policies {
		if policies[i].Source == source {
			return i
		}
	}
	return -1
}
func readableReadRequestedFromResults(requests []ReadableRequestResult, source, capability string) bool {
	path := "requests." + source + "." + capability
	for _, request := range requests {
		if request.Path == path && request.Status == ReadableRequestGranted {
			requested, ok := request.Value.(bool)
			return ok && requested
		}
	}
	return false
}
func readableRepo(requests []ReadableRepoRequest, request ReadableRepoRequest) []ReadableRepoRequest {
	for i := range requests {
		if strings.EqualFold(requests[i].Repository, request.Repository) {
			for _, file := range request.Files {
				if !slices.Contains(requests[i].Files, file) {
					requests[i].Files = append(requests[i].Files, file)
				}
			}
			return requests
		}
	}
	return append(requests, request)
}
func appendReadableRepository(repos []ReadableRepository, repo ReadableRepository) []ReadableRepository {
	for i := range repos {
		if repos[i].Source == repo.Source && repos[i].RemoteHost == repo.RemoteHost && strings.EqualFold(repos[i].Repository, repo.Repository) {
			if repo.Origin != "" && !slices.Contains(repos[i].Files, repo.Origin) {
				repos[i].Files = append(repos[i].Files, repo.Origin)
			}
			for _, f := range repo.Files {
				if !slices.Contains(repos[i].Files, f) {
					repos[i].Files = append(repos[i].Files, f)
				}
			}
			return repos
		}
	}
	repo.Files = cloneOrigins(repo.Files)
	return append(repos, repo)
}
func readableTargets(policy ReadableBrokerPolicy, remotes brokerscope.Read) []ReadableRepository {
	var out []ReadableRepository
	for _, remote := range remotes.Remotes {
		host, repo := policy.RemoteHost, remote.Repo
		if policy.RemoteHost == brokerscope.AnyRemoteHost {
			identity, _ := gitproto.Identity(remote.Repo)
			var ok bool
			host, repo, ok = strings.Cut(identity, "/")
			if !ok {
				continue
			}
		}
		if policy.RemoteHost != brokerscope.AnyRemoteHost && !brokerscope.ValidRepo(repo) {
			continue
		}
		out = appendReadableRepository(out, ReadableRepository{Source: policy.Source, RemoteHost: host, Repository: repo, Origin: "remote " + remote.Name})
	}
	if policy.RemoteHost != brokerscope.AnyRemoteHost {
		for _, request := range policy.Repos {
			out = appendReadableRepository(out, ReadableRepository{Source: policy.Source, RemoteHost: policy.RemoteHost, Repository: request.Repository, Origin: request.Path, Files: cloneOrigins(request.Files)})
		}
	}
	return out
}
func appendReadableGrant(decisions []ReadableGrantDecision, grant brokerscope.Grant, origin string, files []string) []ReadableGrantDecision {
	for i := range decisions {
		if decisions[i].Grant == grant {
			if origin != "" && !slices.Contains(decisions[i].Origins, origin) {
				decisions[i].Origins = append(decisions[i].Origins, origin)
			}
			for _, file := range files {
				if !slices.Contains(decisions[i].Files, file) {
					decisions[i].Files = append(decisions[i].Files, file)
				}
			}
			return decisions
		}
	}
	origins := []string{}
	if origin != "" {
		origins = append(origins, origin)
	}
	return append(decisions, ReadableGrantDecision{Grant: grant, Origins: origins, Files: cloneOrigins(files)})
}
func appendReadableEntry(entries []EntryRepo, entry EntryRepo) []EntryRepo {
	for i := range entries {
		if strings.EqualFold(entries[i].Repo, entry.Repo) {
			for _, file := range entry.Files {
				if !slices.Contains(entries[i].Files, file) {
					entries[i].Files = append(entries[i].Files, file)
				}
			}
			return entries
		}
	}
	entry.Files = cloneOrigins(entry.Files)
	return append(entries, entry)
}

// readableOriginTarget is the one repository an opted-in source's unqualified request lines are
// for: the clone's remote named origin on the source's host. A remote named origin on another
// host is no origin here, so the lookup fails rather than falling back to another remote (GW-D79).
func readableOriginTarget(policy ReadableBrokerPolicy, remotes brokerscope.Read) (ReadableRepository, error) {
	var names []string
	for _, remote := range remotes.Remotes {
		names = append(names, remote.Name)
		if remote.Name == "origin" && brokerscope.ValidRepo(remote.Repo) {
			return ReadableRepository{Source: policy.Source, RemoteHost: policy.RemoteHost, Repository: remote.Repo, Origin: "remote origin"}, nil
		}
	}
	remoteList := "none"
	if len(names) > 0 {
		remoteList = strings.Join(names, ", ")
	}
	return ReadableRepository{}, fmt.Errorf("the unqualified [requests.%s] lines are for the clone's origin remote, and the clone has no origin on %s (its remotes there: %s); give the clone an origin on %s, or name the repository in [repos.<name>]",
		policy.Source, policy.RemoteHost, remoteList, policy.RemoteHost)
}

// readableLowersAnUnqualifiedGrant reports whether a granted unqualified request of policy's source
// would lower a grant: the same test the request loop applies before it places a grant.
func readableLowersAnUnqualifiedGrant(policy ReadableBrokerPolicy, requests []ReadableRequestResult) bool {
	for _, request := range requests {
		if request.Status == ReadableRequestGranted && strings.HasPrefix(request.Path, "requests."+policy.Source+".") &&
			request.Capability != policy.ReadCapability && !slices.Contains(policy.PendingCapabilities, request.Capability) &&
			(legacyKind(policy, request.Capability) != "" || isCellCapability(request.Capability)) {
			return true
		}
	}
	return false
}

// readableTargetGrant is one grant a request makes, with the target it is made on.
type readableTargetGrant struct {
	Grant  brokerscope.Grant
	Target ReadableRepository
}

// readableRequestGrants are the concrete grants a `requests.<source>.<capability>` value makes
// for the legacy grant kind its capability maps to: a kind that names something makes one grant
// per target and listed name, in that order; a yes/no kind makes one per target when the value is
// true, and none otherwise.
func readableRequestGrants(kind string, value any, targets []ReadableRepository) []readableTargetGrant {
	var out []readableTargetGrant
	if brokerscope.GrantTakesName(kind) {
		for _, target := range targets {
			for _, name := range stringList(value) {
				grant := brokerscope.RefGrant(kind, target.RemoteHost+"/"+target.Repository, name)
				grant.RepoPattern = target.Pattern
				out = append(out, readableTargetGrant{grant, target})
			}
		}
		return out
	}
	if requested, ok := value.(bool); !ok || !requested {
		return nil
	}
	for _, target := range targets {
		out = append(out, readableTargetGrant{brokerscope.Grant{Kind: kind, Repo: target.RemoteHost + "/" + target.Repository, RepoPattern: target.Pattern}, target})
	}
	return out
}

func legacyKind(policy ReadableBrokerPolicy, capability string) string {
	for kind, mapped := range policy.KindCapabilities {
		if mapped == capability {
			return kind
		}
	}
	return ""
}

// retiredReposKeyError refuses `requests.<source>.repos` (GW-D75). The repository it names is the
// first one listed, under the host the source reads, so the next step is a copyable [repos.<name>]
// table and the migration that converts the old list.
func retiredReposKeyError(path, host string, value any) error {
	repo := "OWNER/REPO"
	if list := stringList(value); len(list) > 0 {
		repo = list[0]
	}
	return &RetiredReposKeyError{msg: fmt.Sprintf("%s is retired; declare each repository as its own table, [repos.<name>] with repo = %q, and run `yolo config migrate`", path, host+"/"+repo)}
}

// RetiredReposKeyError is the refusal of a retired `requests.<source>.repos` list (GW-D75).
type RetiredReposKeyError struct{ msg string }

func (e *RetiredReposKeyError) Error() string { return e.msg }

func stringList(value any) []string { values, _ := readableStringList(value, "request"); return values }
func appendReadableRepo(requests []ReadableRepoRequest, request ReadableRepoRequest) []ReadableRepoRequest {
	return readableRepo(requests, request)
}

// AllowNudgeKind names which way an `allow.<name>` table disagrees with the pack list.
type AllowNudgeKind string

const (
	// AllowNudgeUnselected: the table names a pack yolo knows that `packs` does not list. A table
	// selects nothing, so this is an error whose fix is `yolo pack add <pack>`.
	AllowNudgeUnselected AllowNudgeKind = "unselected"
	// AllowNudgeUnknown: the table names no pack and no broker source at all (a typo, usually).
	AllowNudgeUnknown AllowNudgeKind = "unknown"
	// AllowNudgeLoginNoProfile: a listed login pack whose table names no profile. A warning: the
	// pack installs and its service serves nothing.
	AllowNudgeLoginNoProfile AllowNudgeKind = "login-no-profile"
	// AllowNudgeOffNotBool: `off` under a pack's table is not true or false, so it keeps nothing
	// off (docs/reference/config/rulings.md LC-D3). An error.
	AllowNudgeOffNotBool AllowNudgeKind = "off-not-bool"
	// AllowNudgeOffNoSwitch: `off` under a pack that ships no off-switch loophole, which it turns
	// off nothing in. An error; Closest is the needed pack whose table takes it, if one does.
	AllowNudgeOffNoSwitch AllowNudgeKind = "off-no-switch"
)

// AllowNudge is one finding of AllowPackNudges (docs/reference/config/user-config.md#one-switch-packs).
type AllowNudge struct {
	Kind AllowNudgeKind
	// Table is the authored name under `allow.`; Pack is the pack that table belongs to (the one
	// `yolo pack add` takes), "" for an unknown table.
	Table, Pack string
	// Closest is the nearest known name to an unknown Table, "" when none is near.
	Closest string
	// Setting is, for a login finding, the setting key that names the profile.
	Setting string
	// Location is "<file>:<line>:<col>" of the authored key.
	Location string
}

// Problem is what is wrong, location first; NextStep is the one command or edit that fixes it.
func (n AllowNudge) Problem() string {
	switch n.Kind {
	case AllowNudgeUnselected:
		return fmt.Sprintf("%s: allow.%s names a pack that is not selected.", n.Location, n.Table)
	case AllowNudgeUnknown:
		return fmt.Sprintf("%s: allow.%s: no such pack.", n.Location, n.Table)
	case AllowNudgeOffNotBool:
		return fmt.Sprintf("%s: allow.%s.off: expected true or false, so it keeps nothing off.", n.Location, n.Table)
	case AllowNudgeOffNoSwitch:
		return fmt.Sprintf("%s: allow.%s.off: %s has no loophole an off switch turns off.", n.Location, n.Table, n.Pack)
	default:
		return fmt.Sprintf("%s: packs lists %s, but [allow.%s] names no %s, so it serves nothing.",
			n.Location, n.Pack, n.Pack, n.Setting)
	}
}

// NextStep names the fix.
func (n AllowNudge) NextStep() string {
	switch n.Kind {
	case AllowNudgeUnselected:
		return fmt.Sprintf("Add it (yolo pack add %s) or delete the table.", n.Pack)
	case AllowNudgeUnknown:
		if n.Closest == "" {
			return "`yolo pack ls` lists the packs yolo ships; name one, or delete the table."
		}
		return "Did you mean " + n.Closest + "? Rename the table heading, or delete it."
	case AllowNudgeOffNotBool:
		return "Write `off = true` to keep it off, or delete the line to let it run."
	case AllowNudgeOffNoSwitch:
		// A hand fix, not a `yolo config` verb: an edit refuses a user config holding a table
		// that names no declared pack, which is what this one is once `off` leaves it.
		if n.Closest != "" {
			return fmt.Sprintf("%s, which a listed pack needs, has one: move the line under [allow.%s], and delete [allow.%s] if it is then empty.",
				n.Closest, n.Closest, n.Table)
		}
		return fmt.Sprintf("Delete the line, and [allow.%s] if it is then empty.", n.Table)
	default:
		return fmt.Sprintf("Set one: yolo config set allow.%s.%s <value>", n.Pack, n.Setting)
	}
}

// Message is Problem and NextStep as one line, for a launch's refusal.
func (n AllowNudge) Message() string { return n.Problem() + " " + n.NextStep() }

// AllowPackFacts is what AllowPackNudges judges the tables against. Names maps every name an
// `allow.` table may carry (a pack's, a broker source's) to the pack `yolo pack add` takes.
// LoginProfile maps a login pack to the setting key that names its profile; both come from pack
// declarations, never from a list of tool names here.
type AllowPackFacts struct {
	Listed []string
	// Needed is the shipped packs a listed pack's `needs` selects (packload.ResolveNeeds), which
	// run beside it, so an `allow.<pack>` table for one (claude-auth's `off`, LC-D3) names a
	// selected pack. Only the unselected check reads it; the login nudge asks about Listed alone.
	Needed       []string
	Names        map[string]string
	LoginProfile map[string]string
	// LoginLoophole maps a login pack to the loophole that serves its credential, whose legacy
	// `loopholes.<loophole>.settings.<LoginProfile>` names the profile too and is honored at
	// launch, so it satisfies the login nudge.
	LoginLoophole map[string]string
}

// AllowPackNudges compares user-scope `allow.<name>` tables with the pack list. The location of
// each finding is where the authored key was written (userSrc may be nil).
func AllowPackNudges(user *jsonx.OrderedMap, userSrc *Sources, facts AllowPackFacts) []AllowNudge {
	listed := readableSet(facts.Listed)
	selected := readableSet(append(append([]string(nil), facts.Listed...), facts.Needed...))
	userPath := paths.UserConfigPath()
	locate := func(path string) string {
		if locs := userSrc.Locations("config." + path); len(locs) > 0 {
			return locs[0]
		}
		return userPath
	}
	var out []AllowNudge
	allow, _ := readableTable(user, "allow")
	if allow == nil {
		allow = jsonx.NewOrderedMap()
	}
	known := make([]string, 0, len(facts.Names))
	for name := range facts.Names {
		known = append(known, name)
	}
	sort.Strings(known)
	for _, name := range allow.Keys() {
		if name == allowMountsName || name == authServicesName || name == mcpServersName || name == artifactsGrantName || isReadableTableOff(readableValue(allow, name)) {
			continue
		}
		pack, isKnown := facts.Names[name]
		switch {
		case !isKnown:
			out = append(out, AllowNudge{Kind: AllowNudgeUnknown, Table: name, Closest: closestAllowName(name, known), Location: locate("allow." + name)})
		case !selected[pack]:
			out = append(out, AllowNudge{Kind: AllowNudgeUnselected, Table: name, Pack: pack, Location: locate("allow." + name)})
		default:
			out = append(out, offSwitchNudges(allow, name, pack, facts.Needed, locate)...)
		}
	}
	// In a jail the user scope is the inherited copy, which never carries `allow` (it is the
	// host's ceiling and crosses into no jail file, inherit.go), so every listed login pack would
	// look profile-less whatever the host says. The finding cannot be judged there; the host's
	// own check and `yolo config apply` make it.
	if inJail() {
		return out
	}
	logins := make([]string, 0, len(facts.LoginProfile))
	for pack := range facts.LoginProfile {
		logins = append(logins, pack)
	}
	sort.Strings(logins)
	for _, pack := range logins {
		if !listed[pack] {
			continue
		}
		setting := facts.LoginProfile[pack]
		if loophole := facts.LoginLoophole[pack]; loophole != "" &&
			packload.LoopholeSettingIn(user)(loophole, setting) != "" {
			continue
		}
		if table, ok := asMap(readableValue(allow, pack)); ok {
			if profile, _ := table.Get(setting); profile != nil && profile != "" {
				continue
			}
		}
		out = append(out, AllowNudge{Kind: AllowNudgeLoginNoProfile, Pack: pack, Table: pack, Setting: setting, Location: locate("packs")})
	}
	return out
}

// offSwitchNudges is the findings for an `off` key in the selected pack's `allow.<table>` table:
// it must be a boolean, and the pack must ship an off-switch loophole (loopholedecl.HasOffSwitch's
// set) for it to turn anything off. AllowOff reads anything else as not off, so the launch refuses
// it rather than run what the file says is off.
func offSwitchNudges(allow *jsonx.OrderedMap, table, pack string, needed []string, locate func(string) string) []AllowNudge {
	entry, _ := asMap(readableValue(allow, table))
	if entry == nil {
		return nil
	}
	v, has := entry.Get(loopholedecl.AllowOffKey)
	if !has {
		return nil
	}
	at := locate("allow." + table + "." + loopholedecl.AllowOffKey)
	if len(loopholedecl.OffSwitchLoopholesOf(pack)) == 0 {
		closest := ""
		for _, n := range needed {
			if len(loopholedecl.OffSwitchLoopholesOf(n)) > 0 {
				closest = n
				break
			}
		}
		return []AllowNudge{{Kind: AllowNudgeOffNoSwitch, Table: table, Pack: pack, Closest: closest, Location: at}}
	}
	if _, isBool := v.(bool); !isBool {
		return []AllowNudge{{Kind: AllowNudgeOffNotBool, Table: table, Pack: pack, Location: at}}
	}
	return nil
}

func closestAllowName(name string, known []string) string {
	limit := min(2, max(1, len(name)/4))
	best, bestDist := "", limit+1
	for _, candidate := range known {
		if d := allowEditDistance(name, candidate); d < bestDist {
			best, bestDist = candidate, d
		}
	}
	return best
}

func allowEditDistance(a, b string) int {
	prev, cur := make([]int, len(b)+1), make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// EmbeddedAllowPackFacts builds the facts from the shipped packs' declarations: every shipped
// pack name and broker source maps to its pack, and a pack whose gated env contribution names a
// `region_profile_setting` is a login pack keyed by that setting. A listed pack that is not
// shipped is still known by its own name.
func EmbeddedAllowPackFacts(listed []string) AllowPackFacts {
	facts := AllowPackFacts{Listed: listed, Names: map[string]string{}, LoginProfile: map[string]string{},
		LoginLoophole: map[string]string{}}
	shipped := packload.Embedded()
	for _, pack := range shipped {
		if pack == nil || pack.Name == "" {
			continue
		}
		facts.Names[pack.Name] = pack.Name
		if pack.Decl == nil {
			continue
		}
		for _, gated := range pack.Decl.GatedEnvContributions() {
			if gated.RegionProfileSetting != "" {
				facts.LoginProfile[pack.Name] = gated.RegionProfileSetting
				facts.LoginLoophole[pack.Name] = gated.ServedBy
			}
		}
	}
	if declarations, _, err := ReadableDeclarationsForPacks(shipped); err == nil {
		for _, d := range declarations {
			if d.Brokered.Source != "" {
				if _, taken := facts.Names[d.Brokered.Source]; !taken {
					facts.Names[d.Brokered.Source] = d.Pack
				}
			}
		}
	}
	for _, name := range listed {
		if _, ok := facts.Names[name]; !ok {
			facts.Names[name] = name
		}
	}
	byName := make(map[string]*packload.Pack, len(shipped))
	for _, pack := range shipped {
		if pack != nil && pack.Decl != nil {
			byName[pack.Name] = pack
		}
	}
	var selected []*packload.Pack
	for _, name := range listed {
		if pack := byName[name]; pack != nil {
			selected = append(selected, pack)
		}
	}
	if added, _, err := packload.ResolveNeeds(selected, func(name string) (*packload.Pack, bool) {
		pack, ok := byName[name]
		return pack, ok
	}); err == nil {
		for _, pack := range added {
			facts.Needed = append(facts.Needed, pack.Name)
		}
	}
	return facts
}

// SelectedAllowPackFacts extends the shipped-name nudge with the configured
// selection's broker sources. A source is a valid user allowance name only
// when its owning pack is selected; missing declarations never become facts.
func SelectedAllowPackFacts(listed []string) AllowPackFacts {
	facts := EmbeddedAllowPackFacts(listed)
	selected, complete := UserScopeSelectedPacks()
	if !complete {
		return facts
	}
	declarations, _, err := ReadableDeclarationsForPacks(selected)
	if err != nil {
		return facts
	}
	for _, pack := range selected {
		if pack != nil && !slices.Contains(facts.Needed, pack.Name) {
			facts.Needed = append(facts.Needed, pack.Name)
		}
	}
	for _, declaration := range declarations {
		source := declaration.Brokered.Source
		if declaration.CallBroker != nil {
			source = declaration.CallBroker.Source
		}
		if source != "" {
			if _, taken := facts.Names[source]; !taken {
				facts.Names[source] = declaration.Pack
			}
		}
	}
	return facts
}

// ListedPackNames is the pack names the user scope lists, as LoadPacks reads them.
func ListedPackNames(warn Warn) ([]string, error) {
	entries, err := LoadPacks(warn)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	return names, nil
}

// AllowPackSwitchErrors is the launch's half of the pack-switch rule: one located error per
// `allow.<name>` table that names a pack `packs` does not list (or no pack at all). It reads the
// user scope itself; a read that fails reports nothing here, because the config gate has already
// said so.
func AllowPackSwitchErrors() []string {
	user, src, err := UserScopeConfigWithSources(true, func(string) {})
	if err != nil || user == nil {
		return nil
	}
	if _, has := user.Get("allow"); !has {
		return nil
	}
	listed, err := ListedPackNames(nil)
	if err != nil {
		return nil
	}
	var out []string
	for _, n := range AllowPackNudges(user, src, SelectedAllowPackFacts(listed)) {
		if n.Kind != AllowNudgeLoginNoProfile {
			out = append(out, n.Message())
		}
	}
	return out
}

// shipsOffSwitch reports whether the declarations show pack shipping one of the off-switch
// loopholes (loopholedecl.OffSwitchLoopholesOf), whose `[allow.<pack>]` table reserves `off`.
func shipsOffSwitch(declarations []ReadablePackDeclaration, pack string) bool {
	offSwitch := loopholedecl.OffSwitchLoopholesOf(pack)
	for _, declaration := range declarations {
		if declaration.Pack == pack && slices.Contains(offSwitch, declaration.Loophole) {
			return true
		}
	}
	return false
}

// validateReadableRequestNames checks a list request's names against the grant kind they name:
// a workflow file, an actor, or a ref pattern (readableRequestNames' refusals, unchanged).
func validateReadableRequestNames(path, kind string, value any) error {
	for index, name := range stringList(value) {
		switch kind {
		case brokerscope.KindRuns:
			if !brokerscope.ValidGrantName(kind, name) {
				return fmt.Errorf("%s[%d]: %q is not a workflow a grant can name: write the workflow's file name in .github/workflows, such as \"nightly.yml\" (not its path, numeric id or display name), or \"*\" for every workflow in the repository", path, index, name)
			}
		case brokerscope.KindDispatchRefs:
			if !brokerscope.ValidGrantName(kind, name) {
				return fmt.Errorf("%s[%d]: %q is not a branch name or pattern a dispatch_refs grant can name: write a short branch name, such as \"main\", optionally with one `*` matching any run of characters, such as \"release/*\" or \"*\"", path, index, name)
			}
		case brokerscope.KindApproveRun, brokerscope.KindApproveForkRuns:
			if !brokerscope.ValidGrantName(kind, name) {
				return fmt.Errorf("%s[%d]: %q is not an actor a grant can name: write the GitHub login that triggers the runs, such as \"github-actions[bot]\" (letters, digits and hyphens, with `[bot]` after an app's name), or \"*\" for every actor", path, index, name)
			}
		case brokerscope.KindReleases:
			if !brokerscope.ValidGrantName(kind, name) {
				return fmt.Errorf("%s[%d]: %q is not a release mode a releases grant can name: write \"draft\" or \"publish\"", path, index, name)
			}
		case brokerscope.KindProjects:
			if !brokerscope.ValidGrantName(kind, name) {
				return fmt.Errorf("%s[%d]: %q is not a project board a projects grant can name: write \"<owner>/<number>\", such as \"acme/5\"", path, index, name)
			}
		default:
			if !brokerscope.ValidGrantRefPattern(name) {
				return fmt.Errorf("%s[%d]: %q is not a ref name a grant can take: write a short name git accepts, such as \"main\" or \"v1.0\", optionally with one `*` matching any run of characters, such as \"patch/*\" or \"v*\"", path, index, name)
			}
		}
	}
	return nil
}
