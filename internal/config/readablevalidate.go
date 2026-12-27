package config

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

func validateReadableTOML(values *jsonx.OrderedMap, scope SchemaScope, label string, index *configdoc.Index, via ...string) error {
	return validateReadableTOMLWithOptions(values, scope, label, index, false, nil, via...)
}

// validateReadableTOMLWithOptions validates a parsed TOML document against the readable schema.
// When forwardCompat is true (reserved for long-lived host broker reloads of user-scope config),
// unrecognized future TOML keys are logged and stripped rather than failing the reload, while
// known legacy/renamed/singular-typo keys, policy-critical subtrees (allow, repos, forbid_host),
// type errors, and scope violations still fail closed.
func validateReadableTOMLWithOptions(values *jsonx.OrderedMap, scope SchemaScope, label string, index *configdoc.Index, forwardCompat bool, warn Warn, via ...string) error {
	var onUnknown func(parent *jsonx.OrderedMap, key string, path []string) bool
	if forwardCompat {
		onUnknown = func(parent *jsonx.OrderedMap, key string, path []string) bool {
			if !isUnrecognizedFutureTOMLKey(path) {
				return false
			}
			logLiveUserConfigForwardCompat(label, path, warn)
			if parent != nil {
				parent.Delete(key)
			}
			return true
		}
	}
	if v := firstReadableTOMLViolationWithOptions(values, scope, onUnknown); v != nil {
		if scope == SchemaScopeWorkspaceOnly && len(v.path) == 1 && v.path[0] == resourceGroupsKey {
			copy := *v
			fileVia := ""
			if len(via) > 0 {
				fileVia = via[0]
			}
			copy.advice = func(string) string {
				return resourceGroupsWorkspaceRefusal(resourceGroupsWorkspaceFileScope(label, fileVia))
			}
			return readableAdviceError(label, index, &copy)
		}
		if v.advice != nil {
			return readableAdviceError(label, index, v)
		}
		return readableTOMLError(label, index, v.path, v.locationPath, v.message)
	}
	return nil
}

// isUnrecognizedFutureTOMLKey reports whether an unknown schema path looks like a key added by
// a newer yolo version rather than a known legacy/renamed key, a singular root typo, or a typo
// inside a broker-policy-critical subtree.
func isUnrecognizedFutureTOMLKey(path []string) bool {
	if len(path) == 0 {
		return false
	}
	switch path[0] {
	case "allow", "repos", "forbid_host", "stores":
		return false
	}
	if len(path) == 1 {
		if path[0] == brokeredKey || path[0] == ConvertLaterKey {
			return false
		}
		if _, ok := singularRootKeys[path[0]]; ok {
			return false
		}
	}
	if _, ok := readableRenameForPath(path); ok {
		return false
	}
	return true
}

// readableTOMLViolation is the first value the readable schema refuses: its schema path, its
// location path in the document, and why.
type readableTOMLViolation struct {
	path         []string
	locationPath []configdoc.Step
	message      string
	// advice, when set, is a per-key refusal whose next step names the file's own scope flag
	// (readableUserOnlyAdvice, setups.go); message holds it as a project file reads.
	advice func(unsetFlag string) string
}

// readableAdviceError is readableTOMLError for a per-key refusal: its next step names the
// file's own scope flag, and a `[table]` it names is located by its header, which TOML gives
// no value span.
func readableAdviceError(label string, index *configdoc.Index, v *readableTOMLViolation) error {
	location := termsafe.Visible(label)
	span, ok, err := index.Value(v.locationPath...)
	if err != nil || !ok {
		span, ok, err = index.Table(v.locationPath...)
	}
	if err == nil && ok {
		line, column := index.Position(span.Start)
		location = fmt.Sprintf("%s:%d:%d", location, line, column)
	}
	return configErr("%s: config.%s: %s", location, readablePathDisplay(v.path, v.locationPath), v.advice(workspaceUnsetFlag(label)))
}

// workspaceUnsetFlag is the `yolo config unset` scope flag for the workspace file label names.
func workspaceUnsetFlag(label string) string {
	switch filepath.Base(label) {
	case WorkspaceLocalTOMLConfigName, WorkspaceLocalLegacyConfigName:
		return "--local"
	}
	return "--project"
}

// display is the key as the validators print it after "config.": "env_sources", "packs[0]".
func (v *readableTOMLViolation) display() string {
	return readablePathDisplay(v.path, v.locationPath)
}

// firstReadableTOMLViolation is validateReadableTOML's walk, returning the first refusal as a
// value so a caller can look up who wrote the key; nil when values is representable.
func firstReadableTOMLViolation(values *jsonx.OrderedMap, scope SchemaScope) *readableTOMLViolation {
	return firstReadableTOMLViolationWithOptions(values, scope, nil)
}

func firstReadableTOMLViolationWithOptions(values *jsonx.OrderedMap, scope SchemaScope, onUnknown func(parent *jsonx.OrderedMap, key string, path []string) bool) *readableTOMLViolation {
	var visit func(*jsonx.OrderedMap, string, any, []string, []configdoc.Step) *readableTOMLViolation
	refuse := func(path []string, locationPath []configdoc.Step, message string) *readableTOMLViolation {
		return &readableTOMLViolation{path: path, locationPath: locationPath, message: message}
	}
	visit = func(parent *jsonx.OrderedMap, key string, value any, path []string, locationPath []configdoc.Step) *readableTOMLViolation {
		if len(path) == 1 && IsRemovedSetupKey(path[0]) {
			// A REMOVED SETUP KEY IS READ, NOT REFUSED HERE: v0.16.1 wrote it to TOML, and a
			// file holding one must still reach `yolo config migrate` and the edit verbs that
			// remove it. validateSetupsRetired refuses it with its value's own next step
			// (named-setups-plan.md SUP-D17).
			return nil
		}
		if len(path) == 1 && path[0] == "env" {
			if env, ok := asMap(value); ok && invalidEnvLayerGrammar(env) {
				return refuse(path, locationPath, "env must be native fields or a one-level layers array, never mixed or recursive; correct the block with `yolo config set env`.")
			}
		}
		if len(path) > 0 {
			rule, ok := readableSchemaRule(path)
			if !ok {
				if onUnknown != nil && onUnknown(parent, key, path) {
					return nil
				}
				return refuse(path, locationPath, readableUnknownMessage(path))
			}
			if !readableTypeMatches(rule.Type, value, rule.Removal) && !readableLegacyShapeAccepted(path, value) {
				return refuse(path, locationPath, fmt.Sprintf("expected %s (got %s)", schemaTypeName(rule.Type), reprAny(value))+readableTypeNextStep(path))
			}
			userOnly := rule.Scope == SchemaScopeUserOnly || (len(path) == 1 && WorkspaceUserScopeOnlyKey(path[0]))
			if scope == SchemaScopeWorkspaceOnly && userOnly {
				if at, advice := readableUserOnlyAdvice(path, value); advice != nil {
					location := locationPath
					if len(at) > len(path) {
						location = appendReadableLocation(locationPath, configdoc.Step{Key: at[len(path)]})
					}
					v := refuse(at, location, advice("--project"))
					v.advice = advice
					return v
				}
				return refuse(path, locationPath, fmt.Sprintf("only your own config can set this key, so yolo refuses it in a workspace config. Set it in your user config with `yolo config set %s <value> --user`.", strings.Join(path, ".")))
			}
			if scope == SchemaScopeUserOnly && rule.Scope == SchemaScopeWorkspaceOnly {
				return refuse(path, locationPath, "only a project's workspace config can hold this key, so yolo refuses it in your user config. Remove it here.")
			}
			if rule.Type == SchemaTypeAny {
				return nil
			}
		}
		switch current := value.(type) {
		case *jsonx.OrderedMap:
			keys := append([]string(nil), current.Keys()...)
			for _, childKey := range keys {
				child, _ := current.Get(childKey)
				if v := visit(current, childKey, child, appendReadablePath(path, childKey), appendReadableLocation(locationPath, configdoc.Step{Key: childKey})); v != nil {
					return v
				}
			}
		case []any:
			for i, child := range current {
				if v := visit(nil, "", child, appendReadablePath(path, "*"), appendReadableLocation(locationPath, configdoc.Step{Index: i, IsIndex: true})); v != nil {
					return v
				}
			}
		}
		return nil
	}
	return visit(nil, "", values, nil, nil)
}

func appendReadableLocation(path []configdoc.Step, step configdoc.Step) []configdoc.Step {
	out := make([]configdoc.Step, len(path), len(path)+1)
	copy(out, path)
	return append(out, step)
}

func appendReadablePath(path []string, key string) []string {
	out := make([]string, len(path), len(path)+1)
	copy(out, path)
	return append(out, key)
}

// readableSchemaRules is ReadableSchemaKeys with each path split, built once: the schema is
// static, and a config read looks up every key it holds, so rebuilding it per key made reading a
// large config take seconds.
var readableSchemaRules = sync.OnceValue(func() []readableSchemaRuleEntry {
	keys := ReadableSchemaKeys()
	out := make([]readableSchemaRuleEntry, len(keys))
	for i, key := range keys {
		out[i] = readableSchemaRuleEntry{key: key, parts: strings.Split(key.Path, ".")}
	}
	return out
})

type readableSchemaRuleEntry struct {
	key   SchemaKey
	parts []string
}

func readableSchemaRule(path []string) (SchemaKey, bool) {
	var selected SchemaKey
	selectedWildcards := int(^uint(0) >> 1)
	for _, entry := range readableSchemaRules() {
		rule, parts := entry.key, entry.parts
		if len(parts) != len(path) {
			continue
		}
		wildcards := 0
		matches := true
		for i, part := range parts {
			if part == "*" {
				wildcards++
				continue
			}
			if part != path[i] {
				matches = false
				break
			}
		}
		if matches && wildcards < selectedWildcards {
			selected = rule
			selectedWildcards = wildcards
		}
	}
	return selected, selectedWildcards != int(^uint(0)>>1)
}

// readableLegacyShapeAccepted names the spellings the legacy JSONC reader accepts for a key that
// the readable schema types differently, so converting a legacy file never changes a value's
// type to satisfy the reader (RC-D31). An MCP server's command may be the program as one
// string ("npx"), as the legacy reader takes it, as well as an argv list; a pids limit may be a
// boolean, as the legacy one counts it.
func readableLegacyShapeAccepted(path []string, value any) bool {
	switch {
	case len(path) == 3 && path[0] == "mcp_servers" && path[2] == "command":
		_, ok := asStr(value)
		return ok
	case len(path) >= 3 && path[0] == "env" && path[len(path)-2] == "sources" && path[len(path)-1] == "*":
		// An env.sources entry is a dotenv path or a { set, unset } table (RC-D50).
		_, ok := asMap(value)
		return ok
	case len(path) == 3 && path[0] == "machine" && path[1] == "resources" && path[2] == "pids_limit":
		// The legacy resources.pids_limit counts a boolean as an integer (true is 1), and
		// machine.resources.cpus is already typed to take one.
		_, ok := value.(bool)
		return ok
	case len(path) == 4 && path[0] == "providers" && path[2] == "models":
		// A provider's model may be the alias's wire id as one string ("glm-5.3"), as the
		// legacy reader takes it: a legacy alias with no facts of its own and none from the
		// catalog, which no table spelling says (docs/reference/config/rulings.md LC-D9).
		_, ok := asStr(value)
		return ok
	}
	return false
}

func readableTypeMatches(typ SchemaType, value any, removal RemovalPolicy) bool {
	if value == "off" && removal == RemovalOffString {
		return true
	}
	switch typ {
	case SchemaTypeAny, SchemaTypeMixed:
		return true
	case SchemaTypeObject:
		_, ok := asMap(value)
		return ok
	case SchemaTypeString:
		_, ok := asStr(value)
		return ok
	case SchemaTypeBoolean:
		_, ok := value.(bool)
		return ok
	case SchemaTypeNumber:
		if jsonx.IsInt(value) {
			return true
		}
		switch value.(type) {
		case float64, float32:
			return true
		default:
			return false
		}
	case SchemaTypeList:
		_, ok := asList(value)
		return ok
	case SchemaTypeObjectOrList:
		_, object := asMap(value)
		_, list := asList(value)
		return object || list
	default:
		return false
	}
}

// readableTypeNextStep is the fix a wrongly typed key's refusal names, where one key's is not
// already its type: an off switch that is not a boolean keeps nothing off
// (docs/reference/config/rulings.md LC-D3).
func readableTypeNextStep(path []string) string {
	if len(path) == 3 && path[0] == "allow" && path[2] == loopholedecl.AllowOffKey {
		// No `yolo config` verb is named: an edit reads the file first and refuses it for this
		// same value.
		return "; write `off = true` to keep the pack's loophole off, or delete the line to let it run"
	}
	if len(path) == 3 && path[0] == "packs" && path[2] == packLocalKey {
		return "; write the path of your clone with `yolo config set packs[" + path[1] + "].local ~/src/<repo> --user`, or remove it with `yolo config unset packs[" + path[1] + "].local --user`"
	}
	if len(path) == 3 && path[0] == "packs" && path[2] == packLocalDirtyKey {
		return "; write `dirty = true` to stage uncommitted changes from your local clone with `yolo config set packs[" + path[1] + "].dirty true --user`, or remove it with `yolo config unset packs[" + path[1] + "].dirty --user`"
	}
	return ""
}

func schemaTypeName(typ SchemaType) string {
	switch typ {
	case SchemaTypeObject:
		return "a table"
	case SchemaTypeString:
		return "a string"
	case SchemaTypeBoolean:
		return "a boolean"
	case SchemaTypeNumber:
		return "a number"
	case SchemaTypeList:
		return "a list"
	case SchemaTypeObjectOrList:
		return "a table or list"
	default:
		return "a supported value"
	}
}

// singularRootKeys are the singular spellings of two plural top-level keys, which a reader is
// likely to try, mapped to the key that exists. singularRootKeyForms shows the table form.
var singularRootKeys = map[string]string{"mcp": "mcp_servers", "mount": "mounts"}

var singularRootKeyForms = map[string]string{
	"mcp_servers": "write [mcp_servers.<name>]",
	"mounts":      "write [[mounts]] for each mount",
}

func readableUnknownMessage(path []string) string {
	if len(path) == 1 && path[0] == brokeredKey {
		return `"brokered" is an old key name that TOML config does not accept. For declared call roots use call_roots.<source>. For allowances and requests use allow.* and requests.*.`
	}
	if len(path) == 1 && path[0] == ConvertLaterKey {
		return fmt.Sprintf("%q does nothing in a TOML file, because it only stops yolo offering to convert an old-format file, and this file is already converted. Remove this line.", ConvertLaterKey)
	}
	if len(path) == 1 {
		if plural, ok := singularRootKeys[path[0]]; ok {
			return fmt.Sprintf("unknown TOML config key %q: the key is the plural %q (%s)",
				path[0], plural, singularRootKeyForms[plural])
		}
	}
	if descriptor, ok := readableRenameForPath(path); ok {
		if descriptor.TOMLRefusal != "" {
			return fmt.Sprintf("%q is not accepted in TOML. %s", readablePathDisplay(path, nil), descriptor.TOMLRefusal)
		}
		if len(descriptor.Replacements) > 0 {
			return fmt.Sprintf("%q is an old key name that TOML config does not accept. Use %s instead.", readablePathDisplay(path, nil), strings.Join(descriptor.Replacements, ", "))
		}
		return fmt.Sprintf("%q is an old key name that TOML config does not accept. Remove it.", readablePathDisplay(path, nil))
	}
	return fmt.Sprintf("unknown TOML config key %q", readablePathDisplay(path, nil))
}

func readableRenameForPath(path []string) (RenameDescriptor, bool) {
	var selected RenameDescriptor
	selectedWildcards := int(^uint(0) >> 1)
	for _, descriptor := range RenameDescriptors() {
		parts := strings.Split(descriptor.OldPath, ".")
		if len(parts) != len(path) {
			continue
		}
		wildcards, matches := 0, true
		for i, part := range parts {
			if part == "*" {
				wildcards++
			} else if part != path[i] {
				matches = false
				break
			}
		}
		if matches && wildcards < selectedWildcards {
			selected = descriptor
			selectedWildcards = wildcards
		}
	}
	return selected, selectedWildcards != int(^uint(0)>>1)
}

func readableTOMLError(label string, index *configdoc.Index, path []string, locationPath []configdoc.Step, message string) error {
	location := termsafe.Visible(label)
	if span, ok, err := index.Value(locationPath...); err == nil && ok {
		line, column := index.Position(span.Start)
		location = fmt.Sprintf("%s:%d:%d", location, line, column)
	}
	return configErr("%s: config.%s: %s", location, readablePathDisplay(path, locationPath), message)
}

func readablePathDisplay(path []string, locationPath []configdoc.Step) string {
	var out strings.Builder
	for i, part := range path {
		if part == "*" {
			if i < len(locationPath) && locationPath[i].IsIndex {
				out.WriteString(fmt.Sprintf("[%d]", locationPath[i].Index))
			} else {
				out.WriteString("[*]")
			}
			continue
		}
		if strings.ContainsAny(part, ".[]") {
			out.WriteString(fmt.Sprintf("[%q]", part))
			continue
		}
		if i > 0 {
			out.WriteByte('.')
		}
		out.WriteString(part)
	}
	return out.String()
}
