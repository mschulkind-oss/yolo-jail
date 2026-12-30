package config

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

type readableValidationProjection struct {
	changed bool
	env     bool
	errors  []string
}

// projectReadableB2ForValidation gives the still-legacy common validator its B2 fields in the
// vocabulary it already understands. Readers keep the effective map in the readable vocabulary;
// this detached projection is only for the validation boundary.
func projectReadableB2ForValidation(config *jsonx.OrderedMap) (*jsonx.OrderedMap, readableValidationProjection) {
	projected := cloneValidationMap(config)
	projection := readableValidationProjection{}
	if projected == nil {
		return config, projection
	}
	installValue, _ := projected.Get("install")
	install, _ := asMap(installValue)
	if install != nil {
		if value, present := install.Get("nix"); present {
			projected.Set("packages", value)
			projection.changed = true
		}
		if value, present := install.Get("mise"); present {
			projected.Set("mise_tools", withoutOffEntries(value))
			projection.changed = true
		}
		install.Delete("nix")
		install.Delete("mise")
		if install.Len() > 0 {
			projected.Set("install", install)
		} else {
			projected.Delete("install")
		}
	}

	machineValue, _ := projected.Get("machine")
	machine, _ := asMap(machineValue)
	if machine != nil {
		if value, present := machine.Get("gpu"); present {
			if enabled, ok := value.(bool); ok {
				gpu := jsonx.NewOrderedMap()
				gpu.Set("enabled", enabled)
				value = gpu
			}
			projected.Set("gpu", value)
			projection.changed = true
		}
		if value, present := machine.Get("resources"); present {
			projected.Set("resources", value)
			projection.changed = true
		}
		for _, key := range []string{"ports", "forward"} {
			if value, present := machine.Get(key); present {
				projection.errors = append(projection.errors, validateReadablePortList(value, key)...)
				projection.changed = true
			}
		}
		machine.Delete("gpu")
		machine.Delete("resources")
		machine.Delete("ports")
		machine.Delete("forward")
		if machine.Len() > 0 {
			projected.Set("machine", machine)
		} else {
			projected.Delete("machine")
		}
	}

	if envValue, present := projected.Get("env"); present {
		if env, ok := asMap(envValue); ok && readableEnvValidationShape(env) {
			projected.Delete("env")
			projection.changed = true
			projection.env = true
		}
	}

	// A tool or server written "off" is no entry at all (RC-D52), which the legacy validator
	// spells as its absence.
	if lspValue, present := projected.Get("lsp_servers"); present {
		if _, ok := asMap(lspValue); ok {
			projected.Set("lsp_servers", withoutOffEntries(lspValue))
			projection.changed = true
		}
	}

	mcpValue, present := projected.Get("mcp_servers")
	if servers, ok := asMap(mcpValue); present && ok {
		for _, name := range servers.Keys() {
			value, _ := servers.Get(name)
			if value == "off" {
				servers.Set(name, nil)
				projection.changed = true
				continue
			}
			server, ok := asMap(value)
			if !ok {
				continue
			}
			commandValue, hasCommand := server.Get("command")
			command, ok := asList(commandValue)
			if !hasCommand || !ok {
				continue
			}
			valid := true
			for _, part := range command {
				if _, ok := asStr(part); !ok {
					valid = false
					break
				}
			}
			if !valid {
				continue
			}
			binary := ""
			if len(command) > 0 {
				binary, _ = asStr(command[0])
			}
			server.Set("command", binary)
			projection.changed = true
		}
		projected.Set("mcp_servers", servers)
	}
	return projected, projection
}

func isValidEnvVarName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

func validateReadablePortList(value any, field string) []string {
	path := "config.machine." + field
	entries, ok := asList(value)
	if !ok {
		return []string{path + ": expected a list of tables"}
	}
	first, second := "host", "jail"
	if field == "forward" {
		first, second = "jail", "host"
	}
	var errors []string
	for i, entry := range entries {
		entryPath := fmt.Sprintf("%s[%d]", path, i)
		port, ok := asMap(entry)
		if !ok {
			errors = append(errors, entryPath+": expected a table")
			continue
		}
		for _, key := range port.Keys() {
			switch {
			case key == first || key == second:
			case field == "ports" && key == "host_env":
				text, ok := mapValueString(port, key)
				if !ok || !isValidEnvVarName(text) {
					errors = append(errors, entryPath+".host_env: expected an environment variable name like 'WK_PORT_VNC'")
				}
			case field == "ports" && key == "address":
				// Any text podman takes before the host port, as the legacy entry's (RC-D53).
				text, ok := mapValueString(port, key)
				if !ok || strings.ContainsAny(text, ":/") {
					errors = append(errors, entryPath+".address: expected an address string like '127.0.0.1', with no ':' or '/'")
				}
			case field == "ports" && key == "protocol":
				if text, _ := mapValueString(port, key); text != "tcp" && text != "udp" {
					errors = append(errors, entryPath+".protocol: expected 'tcp' or 'udp'")
				}
			default:
				errors = append(errors, entryPath+"."+key+": unknown key")
			}
		}
		if field == "ports" {
			hostVal, hasHost := port.Get("host")
			_, hasHostEnv := port.Get("host_env")
			switch {
			case hasHost && hasHostEnv:
				errors = append(errors, entryPath+": set either 'host' or 'host_env', not both")
			case !hasHost && !hasHostEnv:
				errors = append(errors, entryPath+".host: required (or set 'host_env')")
			case hasHost:
				number, ok := jsonx.AsInt(hostVal)
				if !ok || number < 1 || number > 65535 {
					errors = append(errors, entryPath+".host: expected an integer port number from 1 to 65535")
				}
			}
			jailVal, hasJail := port.Get("jail")
			if !hasJail {
				errors = append(errors, entryPath+".jail: required")
			} else if number, ok := jsonx.AsInt(jailVal); !ok || number < 1 || number > 65535 {
				errors = append(errors, entryPath+".jail: expected an integer port number from 1 to 65535")
			}
			continue
		}
		for _, key := range []string{first, second} {
			value, present := port.Get(key)
			if !present {
				errors = append(errors, entryPath+"."+key+": required")
				continue
			}
			number, ok := jsonx.AsInt(value)
			if !ok || number < 1 || number > 65535 {
				errors = append(errors, entryPath+"."+key+": expected an integer port number from 1 to 65535")
			}
		}
	}
	return errors
}

func readableEnvValidationShape(env *jsonx.OrderedMap) bool {
	if raw, present := env.Get("layers"); present {
		if env.Len() != 1 {
			return false
		}
		layers, ok := asList(raw)
		if !ok {
			return false
		}
		for _, v := range layers {
			layer, ok := asMap(v)
			if !ok || !readableEnvLayerShape(layer) {
				return false
			}
		}
		return true
	}
	return readableEnvLayerShape(env)
}

func readableEnvLayerShape(env *jsonx.OrderedMap) bool {
	plain := shallowCopyMap(env)
	for _, scope := range []string{"container", "guest", "host"} {
		if v, present := plain.Get(scope); present {
			block, ok := asMap(v)
			if !ok || !readableEnvBlockShape(block) {
				return false
			}
			plain.Delete(scope)
		}
	}
	if v, present := plain.Get("for"); present {
		targets, ok := asMap(v)
		if !ok {
			return false
		}
		for _, name := range targets.Keys() {
			block, ok := asMap(getOr(targets, name, nil))
			if !ok || !readableEnvBlockShape(block) {
				return false
			}
		}
		plain.Delete("for")
	}
	return readableEnvBlockShape(plain)
}

func readableEnvBlockShape(env *jsonx.OrderedMap) bool {
	for _, key := range env.Keys() {
		if key != "sources" && key != "files" && key != "set" && key != "unset" && key != "secrets" {
			return false
		}
	}
	// The private set, [env.secrets] (docs/reference/providers.md#SE-D1): files and set only, the
	// public set's shapes.
	if rawSecrets, present := env.Get("secrets"); present {
		secrets, ok := asMap(rawSecrets)
		if !ok || !readableEnvBlockShape(secrets) {
			return false
		}
		for _, key := range secrets.Keys() {
			if key != "files" && key != "set" {
				return false
			}
		}
	}
	if rawSources, present := env.Get("sources"); present {
		sources, ok := asList(rawSources)
		if !ok {
			return false
		}
		for _, entry := range sources {
			if _, ok := asStr(entry); ok {
				continue
			}
			table, ok := asMap(entry)
			if !ok {
				return false
			}
			if _, ok := envSourcesInline(table); !ok {
				return false
			}
		}
	}
	if rawFiles, present := env.Get("files"); present {
		files, ok := asList(rawFiles)
		if !ok {
			return false
		}
		for _, file := range files {
			if _, ok := asStr(file); !ok {
				return false
			}
		}
	}
	if rawSet, present := env.Get("set"); present {
		set, ok := asMap(rawSet)
		if !ok {
			return false
		}
		for _, key := range set.Keys() {
			value, _ := set.Get(key)
			if _, ok := asStr(value); !ok {
				return false
			}
		}
	}
	if rawUnset, present := env.Get("unset"); present {
		unset, ok := asList(rawUnset)
		if !ok {
			return false
		}
		for _, key := range unset {
			if _, ok := asStr(key); !ok {
				return false
			}
		}
	}
	return true
}

func validateReadableEnvBlock(config *jsonx.OrderedMap, errors *[]string) {
	envValue, present := config.Get("env")
	env, ok := asMap(envValue)
	if !present || !ok {
		return
	}
	if setValue, present := env.Get("set"); present {
		set, _ := asMap(setValue)
		if set != nil {
			for _, name := range set.Keys() {
				if !envVarNameRe.MatchString(name) {
					add(errors, "config.env.set."+name+": invalid variable name (must match [A-Za-z_][A-Za-z0-9_]*)")
				}
			}
		}
	}
	if secretsValue, present := env.Get("secrets"); present {
		secrets, _ := asMap(secretsValue)
		if secrets != nil {
			if setValue, present := secrets.Get("set"); present {
				set, _ := asMap(setValue)
				if set != nil {
					for _, name := range set.Keys() {
						if !envVarNameRe.MatchString(name) {
							add(errors, "config.env.secrets.set."+name+": invalid variable name (must match [A-Za-z_][A-Za-z0-9_]*)")
						}
					}
				}
			}
		}
	}
	if sourcesValue, present := env.Get("sources"); present {
		sources, _ := asList(sourcesValue)
		for i, entry := range sources {
			table, ok := asMap(entry)
			if !ok {
				continue
			}
			inline, _ := envSourcesInline(table)
			if inline == nil {
				continue
			}
			for _, name := range inline.Keys() {
				if !envVarNameRe.MatchString(name) {
					add(errors, fmt.Sprintf("config.env.sources[%d]: invalid variable name %s (must match [A-Za-z_][A-Za-z0-9_]*)", i, pyReprValue(name)))
				}
			}
		}
	}
	if unsetValue, present := env.Get("unset"); present {
		unset, _ := asList(unsetValue)
		for i, value := range unset {
			name, _ := asStr(value)
			if !envVarNameRe.MatchString(name) {
				add(errors, fmt.Sprintf("config.env.unset[%d]: invalid variable name %s (must match [A-Za-z_][A-Za-z0-9_]*)", i, pyReprValue(value)))
			}
		}
	}
}

func cloneValidationMap(config *jsonx.OrderedMap) *jsonx.OrderedMap {
	if config == nil {
		return nil
	}
	clone, _ := cloneValidationValue(config).(*jsonx.OrderedMap)
	return clone
}

func cloneValidationValue(value any) any {
	switch current := value.(type) {
	case *jsonx.OrderedMap:
		clone := jsonx.NewOrderedMap()
		for _, key := range current.Keys() {
			item, _ := current.Get(key)
			clone.Set(key, cloneValidationValue(item))
		}
		return clone
	case []any:
		clone := make([]any, len(current))
		for i, item := range current {
			clone[i] = cloneValidationValue(item)
		}
		return clone
	default:
		return value
	}
}

func projectReadableValidationMessages(messages []string, projection readableValidationProjection) []string {
	for i, message := range messages {
		aliases := [][2]string{
			{"config.packages", "config.install.nix"},
			{"config.mise_tools", "config.install.mise"},
			{"config.gpu", "config.machine.gpu"},
			{"config.resources", "config.machine.resources"},
		}
		for _, alias := range aliases {
			message = replaceReadableDiagnosticPrefix(message, alias[0], alias[1])
		}
		// A TOML user wrote tables, not objects.
		message = strings.ReplaceAll(message, "expected an object", "expected a table")
		message = strings.ReplaceAll(message, "expected a string or object", "expected a string or table")
		messages[i] = message
	}
	return messages
}

func replaceReadableDiagnosticPrefix(message, before, after string) string {
	if !strings.HasPrefix(message, before) {
		return message
	}
	if len(message) > len(before) && !strings.ContainsRune(".[: ", rune(message[len(before)])) {
		return message
	}
	return after + message[len(before):]
}

// withoutOffEntries is value, when it is a table, without its entries written "off" (a removal,
// RC-D52); any other value as it is.
func withoutOffEntries(value any) any {
	table, ok := asMap(value)
	if !ok {
		return value
	}
	out := jsonx.NewOrderedMap()
	for _, key := range table.Keys() {
		entry, _ := table.Get(key)
		if entry == "off" {
			continue
		}
		out.Set(key, entry)
	}
	return out
}

func mapValueString(m *jsonx.OrderedMap, key string) (string, bool) {
	value, _ := m.Get(key)
	text, ok := value.(string)
	return text, ok
}

func validateReadableEnvironment(config *jsonx.OrderedMap, errors *[]string) {
	env, _ := envTable(config)
	for _, block := range envBlocks(env, "env", nil) {
		wrapper := jsonx.NewOrderedMap()
		wrapper.Set("env", block.table)
		var messages []string
		validateReadableEnvBlock(wrapper, &messages)
		for _, message := range messages {
			add(errors, strings.Replace(message, "config.env.", "config."+block.key+".", 1))
		}
	}
	known := map[string]bool{}
	for _, c := range setup.Confinements() {
		known[string(c)] = true
	}
	for _, s := range setup.BuiltIns() {
		known[s.Name] = true
	}
	for name := range UserSetups(config) {
		known[name] = true
	}
	// Validation runs over the assembled config, which includes user-defined setups.
	var targetNames []string
	for name := range known {
		targetNames = append(targetNames, name)
	}
	sort.Strings(targetNames)
	layers := []any{env}
	if env != nil {
		if raw, present := env.Get("layers"); present {
			layers, _ = asList(raw)
		}
	}
	for i, raw := range layers {
		layer, ok := asMap(raw)
		if !ok {
			continue
		}
		if targets, ok := asMap(getOr(layer, "for", nil)); ok {
			for _, name := range targets.Keys() {
				if !known[name] {
					key := "env.for." + name
					if env != layer {
						key = fmt.Sprintf("env.layers[%d].for.%s", i, name)
					}
					add(errors, "config."+key+": unknown env target. Valid targets: "+strings.Join(targetNames, ", ")+". Remove this block with `yolo config unset "+key+"`.")
				}
			}
		}
	}
}
