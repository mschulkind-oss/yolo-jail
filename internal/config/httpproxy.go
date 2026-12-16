package config

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/httpauthproxy"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const httpProxyConfigKey = "http_proxy"

var packFreeHTTPProxyNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

var knownPackFreeHTTPProxyKeys = set(
	"url",
	"token_file",
	"listen",
	"env",
	"allowed_routes",
	"allowed_methods",
	"caller_token",
	"strip_headers",
	"inject_headers",
	"workspaces",
	"on_request",
)

// PackFreeHTTPProxySpec is one validated user-scope `[http_proxy.<name>]` declaration.
type PackFreeHTTPProxySpec struct {
	Name           string
	URL            string
	TokenFile      string
	Listen         string
	Env            []string
	AllowedRoutes  []string
	RoutesSet      bool
	AllowedMethods []string
	MethodsSet     bool
	CallerToken    bool
	StripHeaders   []string
	InjectHeaders  []loopholedecl.HTTPProxyInjectHeader
	Workspaces     []string
	OnRequest      bool
}

// PackFreeHTTPProxyStanding describes one pack-free HTTP proxy's resolved status for a workspace.
type PackFreeHTTPProxyStanding struct {
	Spec             PackFreeHTTPProxySpec
	Granted          bool
	Standing         string // "active", "dormant", "skipped"
	Reason           string
	EffectiveRoutes  []string
	RoutesSet        bool
	EffectiveMethods []string
	MethodsSet       bool
}

func httpProxyUserOnlyRefusal(unsetFlag string) string {
	return "only your own config can define `[http_proxy.<name>]` (it holds host upstream URLs and token files). " +
		"Define it in " + paths.UserConfigDisplayPath() + " with:\n" +
		"    yolo config set http_proxy.<name>.url <url> --user\n" +
		"Then remove it from this file with:\n" +
		"    yolo config unset http_proxy " + unsetFlag
}

func validatePackFreeHTTPProxies(config *jsonx.OrderedMap, workspace string, resolver LoopholeResolver, errs, warns *[]string, skipHostPathFacts bool, memo *validationMemo, edit ...*editValidationContext) {
	wsCfg, wsErr := loadValidationWorkspaceConfig(workspace, edit...)
	if wsErr == nil && wsCfg != nil {
		if wsValue, atWorkspace := wsCfg.Get(httpProxyConfigKey); atWorkspace && wsValue != nil {
			add(errs, "config."+httpProxyConfigKey+": "+httpProxyUserOnlyRefusal("--project"))
		}
	}

	knownLoopholes := map[string]LoopholeInfo{}
	if resolver != nil {
		if known, ok := resolver.Known(); ok {
			knownLoopholes = known
		}
	}

	var userProxies map[string]PackFreeHTTPProxySpec
	if raw, present := config.Get(httpProxyConfigKey); present && raw != nil {
		table, ok := asMap(raw)
		if !ok {
			add(errs, "config.http_proxy: expected a table of proxy name -> { url, token_file, listen, ... }")
		} else {
			userProxies = make(map[string]PackFreeHTTPProxySpec, table.Len())
			names := append([]string(nil), table.Keys()...)
			sort.Strings(names)
			for _, name := range names {
				if !packFreeHTTPProxyNameRE.MatchString(name) {
					add(errs, fmt.Sprintf("config.http_proxy.%s: proxy name must match ^[a-z0-9][a-z0-9_-]*$", name))
					continue
				}
				if _, collides := knownLoopholes[name]; collides {
					add(errs, fmt.Sprintf("config.http_proxy.%s: collides with selected pack loophole %q; rename the [http_proxy.%s] entry or remove the conflicting pack", name, name, name))
				}
				entryVal, _ := table.Get(name)
				entry, ok := asMap(entryVal)
				if !ok {
					add(errs, fmt.Sprintf("config.http_proxy.%s: expected a table", name))
					continue
				}
				spec, entryErrs, entryWarns := parseAndValidatePackFreeHTTPProxy(name, entry, skipHostPathFacts)
				for _, e := range entryErrs {
					add(errs, e)
				}
				for _, w := range entryWarns {
					add(warns, w)
				}
				if len(entryErrs) == 0 {
					userProxies[name] = spec
				}
			}
		}
	}

	// Validate [requests.http_proxy.<name>] in workspace/merged config.
	if requestsTable, ok := asMap(getOr(config, "requests", nil)); ok {
		if reqRaw, has := requestsTable.Get(httpProxyConfigKey); has && reqRaw != nil {
			reqTable, ok := asMap(reqRaw)
			if !ok {
				add(errs, "config.requests.http_proxy: expected a table of proxy name -> { allowed_routes, allowed_methods }")
			} else {
				reqNames := append([]string(nil), reqTable.Keys()...)
				sort.Strings(reqNames)
				for _, name := range reqNames {
					entryRaw, _ := reqTable.Get(name)
					entry, ok := asMap(entryRaw)
					if !ok {
						add(errs, fmt.Sprintf("config.requests.http_proxy.%s: expected a table", name))
						continue
					}
					for _, k := range entry.Keys() {
						if k != loopholedecl.SettingKeyHTTPProxyAllowedRoutes && k != loopholedecl.SettingKeyHTTPProxyAllowedMethods {
							if _, isUserKey := knownPackFreeHTTPProxyKeys[k]; isUserKey {
								add(errs, fmt.Sprintf("config.requests.http_proxy.%s.%s: only your own config can hold this. Set it with `yolo config set http_proxy.%s.%s <value> --user`", name, k, name, k))
							} else {
								add(errs, fmt.Sprintf("config.requests.http_proxy.%s.%s: unknown key; only allowed_routes and allowed_methods are permitted", name, k))
							}
						}
					}
					spec, defined := userProxies[name]
					if !defined {
						if _, rawExists := asMap(getOr(config, httpProxyConfigKey, nil)); !rawExists {
							add(errs, fmt.Sprintf("config.requests.http_proxy.%s: no [http_proxy.%s] is defined in %s; define it with `yolo config set http_proxy.%s.url <url> --user`", name, name, paths.UserConfigDisplayPath(), name))
						} else if tbl, _ := asMap(getOr(config, httpProxyConfigKey, nil)); tbl == nil {
							add(errs, fmt.Sprintf("config.requests.http_proxy.%s: no [http_proxy.%s] is defined in %s", name, name, paths.UserConfigDisplayPath()))
						} else if _, exists := tbl.Get(name); !exists {
							add(errs, fmt.Sprintf("config.requests.http_proxy.%s: no [http_proxy.%s] is defined in %s; define it with `yolo config set http_proxy.%s.url <url> --user`", name, name, paths.UserConfigDisplayPath(), name))
						}
						continue
					}
					if rawRoutes, has := entry.Get(loopholedecl.SettingKeyHTTPProxyAllowedRoutes); has && rawRoutes != nil {
						coerced, typeErr := loopholedecl.CoerceSettingValue(loopholedecl.SettingTypeStringList, rawRoutes)
						if typeErr != "" {
							add(errs, fmt.Sprintf("config.requests.http_proxy.%s.allowed_routes: %s", name, typeErr))
						} else {
							routes, _ := coerced.([]string)
							if err := httpauthproxy.ValidateRoutePatterns(routes); err != nil {
								add(errs, fmt.Sprintf("config.requests.http_proxy.%s.allowed_routes: %v", name, err))
							} else if err := httpauthproxy.RoutesWithinCeiling(routes, spec.AllowedRoutes, spec.RoutesSet); err != nil {
								add(errs, fmt.Sprintf("config.requests.http_proxy.%s.allowed_routes: %v", name, err))
							}
						}
					}
					if rawMethods, has := entry.Get(loopholedecl.SettingKeyHTTPProxyAllowedMethods); has && rawMethods != nil {
						coerced, typeErr := loopholedecl.CoerceSettingValue(loopholedecl.SettingTypeStringList, rawMethods)
						if typeErr != "" {
							add(errs, fmt.Sprintf("config.requests.http_proxy.%s.allowed_methods: %s", name, typeErr))
						} else {
							methodsRaw, _ := coerced.([]string)
							methods, err := httpauthproxy.ValidateHTTPMethods(methodsRaw)
							if err != nil {
								add(errs, fmt.Sprintf("config.requests.http_proxy.%s.allowed_methods: %v", name, err))
							} else if err := httpauthproxy.MethodsWithinCeiling(methods, spec.AllowedMethods, spec.MethodsSet); err != nil {
								add(errs, fmt.Sprintf("config.requests.http_proxy.%s.allowed_methods: %v", name, err))
							}
						}
					}
				}
			}
		}
	}

	// PFHP-D4: refuse duplicate listen addresses among proxies active in this workspace.
	listenOwner := map[string]string{}
	for name, info := range knownLoopholes {
		if info.HTTPProxy != nil && info.HTTPProxy.Listen != "" {
			norm := strings.ToLower(strings.TrimSpace(info.HTTPProxy.Listen))
			if prev, dup := listenOwner[norm]; dup {
				add(errs, fmt.Sprintf("config.http_proxy: duplicate listen address %q claimed by %q and %q", info.HTTPProxy.Listen, prev, name))
			} else {
				listenOwner[norm] = name
			}
		}
	}
	for _, st := range ResolvePackFreeHTTPProxies(config, workspace) {
		if !st.Granted || st.Spec.Listen == "" {
			continue
		}
		norm := strings.ToLower(strings.TrimSpace(st.Spec.Listen))
		if prev, dup := listenOwner[norm]; dup {
			add(errs, fmt.Sprintf("config.http_proxy.%s.listen: duplicate listen address %q already claimed by %q", st.Spec.Name, st.Spec.Listen, prev))
		} else {
			listenOwner[norm] = st.Spec.Name
		}
	}
}

func parseAndValidatePackFreeHTTPProxy(name string, entry *jsonx.OrderedMap, skipHostPathFacts bool) (PackFreeHTTPProxySpec, []string, []string) {
	var errs, warns []string
	prefix := "config.http_proxy." + name
	spec := PackFreeHTTPProxySpec{Name: name}

	for _, k := range entry.Keys() {
		if _, ok := knownPackFreeHTTPProxyKeys[k]; !ok {
			errs = append(errs, fmt.Sprintf("%s.%s: unknown key in [http_proxy.%s]", prefix, k, name))
		}
	}

	// Required: url, token_file, listen.
	readRequiredStr := func(key string) (string, bool) {
		raw, present := entry.Get(key)
		if !present || raw == nil {
			errs = append(errs, fmt.Sprintf("%s: missing required key %q; set it with `yolo config set http_proxy.%s.%s <value> --user`", prefix, key, name, key))
			return "", false
		}
		s, ok := raw.(string)
		if !ok || strings.TrimSpace(s) == "" {
			errs = append(errs, fmt.Sprintf("%s.%s: must be a non-empty string; set it with `yolo config set http_proxy.%s.%s <value> --user`", prefix, key, name, key))
			return "", false
		}
		return s, true
	}

	if u, ok := readRequiredStr("url"); ok {
		if _, err := httpauthproxy.ValidateUpstreamURL(u); err != nil {
			errs = append(errs, fmt.Sprintf("%s.url: %v", prefix, err))
		} else {
			spec.URL = u
		}
	}
	if tf, ok := readRequiredStr("token_file"); ok {
		if err := httpauthproxy.ValidateTokenFilePath(tf); err != nil {
			errs = append(errs, fmt.Sprintf("%s.token_file: %v", prefix, err))
		} else {
			spec.TokenFile = tf
		}
	}
	if listen, ok := readRequiredStr("listen"); ok {
		if prob := loopholedecl.ListenAddressProblem(listen); prob != "" {
			errs = append(errs, fmt.Sprintf("%s.listen: %s", prefix, prob))
		} else {
			spec.Listen = listen
		}
	}

	if rawEnv, has := entry.Get("env"); has && rawEnv != nil {
		var envNames []string
		switch v := rawEnv.(type) {
		case string:
			envNames = []string{v}
		case []any:
			for i, item := range v {
				s, ok := item.(string)
				if !ok {
					errs = append(errs, fmt.Sprintf("%s.env[%d]: expected an environment variable name string", prefix, i))
					continue
				}
				envNames = append(envNames, s)
			}
		case []string:
			envNames = append(envNames, v...)
		default:
			errs = append(errs, fmt.Sprintf("%s.env: expected a variable name string or list of strings", prefix))
		}
		seenEnv := map[string]bool{}
		for _, envName := range envNames {
			if !loopholedecl.ValidHTTPProxyEnvName(envName) {
				errs = append(errs, fmt.Sprintf("%s.env: %q is not a valid client environment variable name (must match ^[A-Za-z_][A-Za-z0-9_]*$ and must not be YOLO_* or a shell identity/path variable)", prefix, envName))
				continue
			}
			if seenEnv[envName] {
				errs = append(errs, fmt.Sprintf("%s.env: duplicate environment variable %q", prefix, envName))
				continue
			}
			seenEnv[envName] = true
			spec.Env = append(spec.Env, envName)
		}
	}

	if rawRoutes, has := entry.Get("allowed_routes"); has && rawRoutes != nil {
		coerced, typeErr := loopholedecl.CoerceSettingValue(loopholedecl.SettingTypeStringList, rawRoutes)
		if typeErr != "" {
			errs = append(errs, fmt.Sprintf("%s.allowed_routes: %s", prefix, typeErr))
		} else {
			routes, _ := coerced.([]string)
			if err := httpauthproxy.ValidateRoutePatterns(routes); err != nil {
				errs = append(errs, fmt.Sprintf("%s.allowed_routes: %v", prefix, err))
			} else {
				spec.AllowedRoutes = routes
				spec.RoutesSet = true
			}
		}
	}

	if rawMethods, has := entry.Get("allowed_methods"); has && rawMethods != nil {
		coerced, typeErr := loopholedecl.CoerceSettingValue(loopholedecl.SettingTypeStringList, rawMethods)
		if typeErr != "" {
			errs = append(errs, fmt.Sprintf("%s.allowed_methods: %s", prefix, typeErr))
		} else {
			methodsRaw, _ := coerced.([]string)
			methods, err := httpauthproxy.ValidateHTTPMethods(methodsRaw)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s.allowed_methods: %v", prefix, err))
			} else {
				spec.AllowedMethods = methods
				spec.MethodsSet = true
			}
		}
	}

	if rawCT, has := entry.Get("caller_token"); has && rawCT != nil {
		b, ok := rawCT.(bool)
		if !ok {
			errs = append(errs, fmt.Sprintf("%s.caller_token: expected true or false", prefix))
		} else {
			spec.CallerToken = b
		}
	}

	if rawStrip, has := entry.Get("strip_headers"); has && rawStrip != nil {
		coerced, typeErr := loopholedecl.CoerceSettingValue(loopholedecl.SettingTypeStringList, rawStrip)
		if typeErr != "" {
			errs = append(errs, fmt.Sprintf("%s.strip_headers: %s", prefix, typeErr))
		} else {
			seen := map[string]bool{}
			for i, h := range coerced.([]string) {
				if hasControlChar(h) {
					errs = append(errs, fmt.Sprintf("%s.strip_headers[%d]: control characters are not allowed", prefix, i))
					continue
				}
				if !loopholedecl.ValidHTTPProxyHeaderName(h) {
					errs = append(errs, fmt.Sprintf("%s.strip_headers[%d]: %q is not a valid strippable HTTP header name", prefix, i, h))
					continue
				}
				folded := strings.ToLower(h)
				if seen[folded] {
					errs = append(errs, fmt.Sprintf("%s.strip_headers: duplicate header %q", prefix, h))
					continue
				}
				seen[folded] = true
				spec.StripHeaders = append(spec.StripHeaders, h)
			}
		}
	}

	if rawInject, has := entry.Get("inject_headers"); has && rawInject != nil {
		im, ok := asMap(rawInject)
		if !ok {
			errs = append(errs, fmt.Sprintf("%s.inject_headers: expected a table of Header-Name = \"value\"", prefix))
		} else {
			seen := map[string]bool{}
			for _, hName := range im.Keys() {
				if hasControlChar(hName) {
					errs = append(errs, fmt.Sprintf("%s.inject_headers: header name contains control characters", prefix))
					continue
				}
				if !loopholedecl.ValidHTTPProxyHeaderName(hName) || strings.EqualFold(hName, "authorization") {
					errs = append(errs, fmt.Sprintf("%s.inject_headers: %q is not a valid injectable HTTP header name", prefix, hName))
					continue
				}
				folded := strings.ToLower(hName)
				if seen[folded] {
					errs = append(errs, fmt.Sprintf("%s.inject_headers: duplicate header %q", prefix, hName))
					continue
				}
				seen[folded] = true
				vRaw, _ := im.Get(hName)
				vStr, ok := vRaw.(string)
				if !ok || vStr == "" || hasControlChar(vStr) {
					errs = append(errs, fmt.Sprintf("%s.inject_headers.%s: must be a non-empty string without control characters", prefix, hName))
					continue
				}
				spec.InjectHeaders = append(spec.InjectHeaders, loopholedecl.HTTPProxyInjectHeader{Name: hName, Value: vStr})
			}
		}
	}

	if rawWS, has := entry.Get("workspaces"); has && rawWS != nil {
		coerced, typeErr := loopholedecl.CoerceSettingValue(loopholedecl.SettingTypeStringList, rawWS)
		if typeErr != "" {
			errs = append(errs, fmt.Sprintf("%s.workspaces: %s", prefix, typeErr))
		} else {
			for i, ws := range coerced.([]string) {
				if ws == "*" {
					spec.Workspaces = append(spec.Workspaces, ws)
					continue
				}
				if prob := brokeredWorkspaceKeyProblem(ws); prob != "" {
					errs = append(errs, fmt.Sprintf("%s.workspaces[%d]: %s", prefix, i, prob))
					continue
				}
				spec.Workspaces = append(spec.Workspaces, ws)
				if !skipHostPathFacts {
					expanded := expandUser(ws)
					if _, statErr := os.Stat(expanded); statErr != nil {
						warns = append(warns, fmt.Sprintf("%s.workspaces[%d]: path %q does not exist on this host", prefix, i, ws))
					}
				}
			}
		}
	}

	if rawOR, has := entry.Get("on_request"); has && rawOR != nil {
		b, ok := rawOR.(bool)
		if !ok {
			errs = append(errs, fmt.Sprintf("%s.on_request: expected true or false", prefix))
		} else {
			spec.OnRequest = b
		}
	}

	return spec, errs, warns
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// ResolvePackFreeHTTPProxies resolves all `[http_proxy.<name>]` declarations in cfg against
// the given workspace and any `[requests.http_proxy.<name>]` workspace opt-in.
func ResolvePackFreeHTTPProxies(cfg *jsonx.OrderedMap, workspace string) []PackFreeHTTPProxyStanding {
	if cfg == nil {
		return nil
	}
	raw, present := cfg.Get(httpProxyConfigKey)
	if !present || raw == nil {
		return nil
	}
	table, ok := asMap(raw)
	if !ok || table.Len() == 0 {
		return nil
	}
	var reqTable *jsonx.OrderedMap
	if requestsTable, ok := asMap(getOr(cfg, "requests", nil)); ok {
		reqTable, _ = asMap(getOr(requestsTable, httpProxyConfigKey, nil))
	}

	resolvedWorkspace := ""
	if strings.TrimSpace(workspace) != "" {
		resolvedWorkspace = expandAndResolve(workspaceOrCwd(workspace))
	}

	names := append([]string(nil), table.Keys()...)
	sort.Strings(names)
	out := make([]PackFreeHTTPProxyStanding, 0, len(names))
	for _, name := range names {
		if !packFreeHTTPProxyNameRE.MatchString(name) {
			continue
		}
		entryVal, _ := table.Get(name)
		entry, ok := asMap(entryVal)
		if !ok {
			continue
		}
		spec, entryErrs, _ := parseAndValidatePackFreeHTTPProxy(name, entry, true)
		if len(entryErrs) > 0 {
			continue
		}

		wsMatched := false
		for _, target := range spec.Workspaces {
			if target == "*" {
				wsMatched = true
				break
			}
			if resolvedWorkspace != "" && brokeredKeyNames(target, resolvedWorkspace) {
				wsMatched = true
				break
			}
		}

		var reqEntry *jsonx.OrderedMap
		reqPresent := false
		if reqTable != nil {
			if rv, ok := reqTable.Get(name); ok && rv != nil {
				if rm, ok := asMap(rv); ok {
					reqEntry = rm
					reqPresent = true
				}
			}
		}

		granted := wsMatched || (spec.OnRequest && reqPresent)
		standing := "dormant"
		reason := "no workspaces or on_request configured"
		if granted {
			standing = "active"
			if wsMatched {
				reason = "targeted by user config workspaces"
			} else {
				reason = "requested by workspace [requests.http_proxy." + name + "]"
			}
		} else if len(spec.Workspaces) > 0 || spec.OnRequest {
			standing = "skipped"
			if spec.OnRequest && !reqPresent {
				reason = "workspace has no [requests.http_proxy." + name + "] opt-in"
			} else {
				reason = "workspace not in [http_proxy." + name + "].workspaces"
			}
		}

		st := PackFreeHTTPProxyStanding{
			Spec:             spec,
			Granted:          granted,
			Standing:         standing,
			Reason:           reason,
			EffectiveRoutes:  append([]string(nil), spec.AllowedRoutes...),
			RoutesSet:        spec.RoutesSet,
			EffectiveMethods: append([]string(nil), spec.AllowedMethods...),
			MethodsSet:       spec.MethodsSet,
		}

		if granted && reqEntry != nil {
			if rawRoutes, has := reqEntry.Get(loopholedecl.SettingKeyHTTPProxyAllowedRoutes); has && rawRoutes != nil {
				if coerced, typeErr := loopholedecl.CoerceSettingValue(loopholedecl.SettingTypeStringList, rawRoutes); typeErr == "" {
					routes, _ := coerced.([]string)
					if httpauthproxy.ValidateRoutePatterns(routes) == nil && httpauthproxy.RoutesWithinCeiling(routes, spec.AllowedRoutes, spec.RoutesSet) == nil {
						st.EffectiveRoutes = routes
						st.RoutesSet = true
					}
				}
			}
			if rawMethods, has := reqEntry.Get(loopholedecl.SettingKeyHTTPProxyAllowedMethods); has && rawMethods != nil {
				if coerced, typeErr := loopholedecl.CoerceSettingValue(loopholedecl.SettingTypeStringList, rawMethods); typeErr == "" {
					methodsRaw, _ := coerced.([]string)
					if methods, err := httpauthproxy.ValidateHTTPMethods(methodsRaw); err == nil && httpauthproxy.MethodsWithinCeiling(methods, spec.AllowedMethods, spec.MethodsSet) == nil {
						st.EffectiveMethods = methods
						st.MethodsSet = true
					}
				}
			}
		}

		out = append(out, st)
	}
	return out
}
