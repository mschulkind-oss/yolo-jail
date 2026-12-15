package config

import (
	"fmt"
	"slices"

	"github.com/mschulkind-oss/yolo-jail/internal/httpauthproxy"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func cloneReadableHTTPProxy(hp *loopholedecl.HTTPProxy) *loopholedecl.HTTPProxy {
	if hp == nil {
		return nil
	}
	cloned := *hp
	if hp.ClientEnv != nil {
		env := *hp.ClientEnv
		cloned.ClientEnv = &env
	}
	cloned.StripHeaders = slices.Clone(hp.StripHeaders)
	cloned.InjectHeaders = slices.Clone(hp.InjectHeaders)
	return &cloned
}

func httpProxyDeclarationsOf(packs []ReadablePackDeclaration) map[string]*loopholedecl.HTTPProxy {
	out := map[string]*loopholedecl.HTTPProxy{}
	for _, p := range packs {
		if p.HTTPProxy != nil && out[p.Pack] == nil {
			out[p.Pack] = p.HTTPProxy
		}
	}
	return out
}

func validateHTTPProxySettingValue(key string, normalized any) (any, error) {
	switch key {
	case loopholedecl.SettingKeyHTTPProxyURL:
		s, _ := normalized.(string)
		if _, err := httpauthproxy.ValidateUpstreamURL(s); err != nil {
			return nil, err
		}
		return s, nil
	case loopholedecl.SettingKeyHTTPProxyTokenFile:
		s, _ := normalized.(string)
		if err := httpauthproxy.ValidateTokenFilePath(s); err != nil {
			return nil, err
		}
		return s, nil
	case loopholedecl.SettingKeyHTTPProxyAuthService:
		s, _ := normalized.(string)
		if !mcpauth.ServiceNamePattern.MatchString(s) {
			return nil, fmt.Errorf("auth_service %q is not a valid [auth_services.<name>] identifier (must match [a-z0-9][a-z0-9_-]{0,63})", s)
		}
		return s, nil
	case loopholedecl.SettingKeyHTTPProxyAllowedRoutes:
		list, _ := normalized.([]string)
		if err := httpauthproxy.ValidateRoutePatterns(list); err != nil {
			return nil, err
		}
		return list, nil
	case loopholedecl.SettingKeyHTTPProxyAllowedMethods:
		list, _ := normalized.([]string)
		norm, err := httpauthproxy.ValidateHTTPMethods(list)
		if err != nil {
			return nil, err
		}
		return norm, nil
	default:
		return normalized, nil
	}
}

func validateHTTPProxyWorkspaceCeilingRequest(pack, key string, normalized any, allow *jsonx.OrderedMap) (any, error) {
	if allow == nil {
		return nil, fmt.Errorf("requests.%s.%s requires allow.%s in your user config (%s) before a workspace can request routes or methods",
			pack, key, pack, loopholeUserConfigHint())
	}
	rawAllowPack, hasAllowPack := allow.Get(pack)
	if !hasAllowPack || isReadableTableOff(rawAllowPack) {
		return nil, fmt.Errorf("requests.%s.%s requires allow.%s in your user config (%s) before a workspace can request routes or methods",
			pack, key, pack, loopholeUserConfigHint())
	}
	allowTable, ok := asMap(rawAllowPack)
	if !ok {
		return nil, fmt.Errorf("allow.%s: expected a table", pack)
	}

	switch key {
	case loopholedecl.SettingKeyHTTPProxyAllowedRoutes:
		reqRoutes, _ := normalized.([]string)
		if err := httpauthproxy.ValidateRoutePatterns(reqRoutes); err != nil {
			return nil, fmt.Errorf("requests.%s.%s: %w", pack, key, err)
		}
		ceiling, ceilingSet, err := httpProxyStringListSetting(allowTable, loopholedecl.SettingKeyHTTPProxyAllowedRoutes)
		if err != nil {
			return nil, fmt.Errorf("allow.%s.%s: %w", pack, loopholedecl.SettingKeyHTTPProxyAllowedRoutes, err)
		}
		if err := httpauthproxy.RoutesWithinCeiling(reqRoutes, ceiling, ceilingSet); err != nil {
			return nil, fmt.Errorf("requests.%s.%s: %w", pack, key, err)
		}
		return reqRoutes, nil

	case loopholedecl.SettingKeyHTTPProxyAllowedMethods:
		reqMethodsRaw, _ := normalized.([]string)
		reqMethods, err := httpauthproxy.ValidateHTTPMethods(reqMethodsRaw)
		if err != nil {
			return nil, fmt.Errorf("requests.%s.%s: %w", pack, key, err)
		}
		ceilingRaw, ceilingSet, err := httpProxyStringListSetting(allowTable, loopholedecl.SettingKeyHTTPProxyAllowedMethods)
		if err != nil {
			return nil, fmt.Errorf("allow.%s.%s: %w", pack, loopholedecl.SettingKeyHTTPProxyAllowedMethods, err)
		}
		var ceiling []string
		if ceilingSet {
			ceiling, err = httpauthproxy.ValidateHTTPMethods(ceilingRaw)
			if err != nil {
				return nil, fmt.Errorf("allow.%s.%s: %w", pack, loopholedecl.SettingKeyHTTPProxyAllowedMethods, err)
			}
		}
		if err := httpauthproxy.MethodsWithinCeiling(reqMethods, ceiling, ceilingSet); err != nil {
			return nil, fmt.Errorf("requests.%s.%s: %w", pack, key, err)
		}
		return reqMethods, nil
	}
	return normalized, nil
}

func httpProxyStringListSetting(table *jsonx.OrderedMap, key string) ([]string, bool, error) {
	if table == nil {
		return nil, false, nil
	}
	raw, ok := table.Get(key)
	if !ok || raw == nil {
		return nil, false, nil
	}
	coerced, typeErr := loopholedecl.CoerceSettingValue(loopholedecl.SettingTypeStringList, raw)
	if typeErr != "" {
		return nil, true, fmt.Errorf("%s", typeErr)
	}
	list, _ := coerced.([]string)
	return list, true, nil
}

func validateHTTPProxyConfigWithMemo(config *jsonx.OrderedMap, workspace string, resolver LoopholeResolver, errs *[]string, memo *validationMemo, edit ...*editValidationContext) {
	_, hasAllow := config.Get("allow")
	_, hasRequests := config.Get("requests")
	if !hasAllow && !hasRequests {
		return
	}

	httpProxies := map[string]*loopholedecl.HTTPProxy{}
	if resolver != nil {
		if known, ok := resolver.Known(); ok {
			for name, info := range known {
				if info.HTTPProxy != nil {
					httpProxies[name] = info.HTTPProxy
				}
			}
		}
	}

	var packs []*packload.Pack
	if len(edit) != 0 && edit[0] != nil {
		packs = edit[0].packs
	} else if len(httpProxies) == 0 {
		if memo != nil {
			packs, _ = memo.selected()
		} else {
			packs, _ = resolveSelectedPacks()
		}
	}
	if len(packs) > 0 {
		_, packSettings, err := ReadableDeclarationsForPacks(packs)
		if err == nil {
			for _, ps := range packSettings {
				if ps.HTTPProxy != nil {
					httpProxies[ps.Pack] = ps.HTTPProxy
				}
			}
		}
	}
	if len(httpProxies) == 0 {
		return
	}

	var allowTable, requestsTable *jsonx.OrderedMap
	if len(edit) != 0 && edit[0] != nil {
		if edit[0].rawUser != nil {
			allowTable, _ = asMap(getOr(edit[0].rawUser, "allow", nil))
		}
		if edit[0].rawWorkspace != nil {
			requestsTable, _ = asMap(getOr(edit[0].rawWorkspace, "requests", nil))
		}
	} else {
		allowTable, _ = asMap(getOr(config, "allow", nil))
		requestsTable, _ = asMap(getOr(config, "requests", nil))
	}

	if allowTable != nil {
		for _, name := range allowTable.Keys() {
			if httpProxies[name] == nil {
				continue
			}
			rawPack := readableValue(allowTable, name)
			if isReadableTableOff(rawPack) {
				continue
			}
			packTable, ok := asMap(rawPack)
			if !ok {
				continue
			}
			for _, key := range []string{
				loopholedecl.SettingKeyHTTPProxyURL,
				loopholedecl.SettingKeyHTTPProxyTokenFile,
				loopholedecl.SettingKeyHTTPProxyAuthService,
				loopholedecl.SettingKeyHTTPProxyAllowedRoutes,
				loopholedecl.SettingKeyHTTPProxyAllowedMethods,
			} {
				rawVal, present := packTable.Get(key)
				if !present || rawVal == nil {
					continue
				}
				typ := loopholedecl.SettingTypeString
				if key == loopholedecl.SettingKeyHTTPProxyAllowedRoutes || key == loopholedecl.SettingKeyHTTPProxyAllowedMethods {
					typ = loopholedecl.SettingTypeStringList
				}
				coerced, typeErr := loopholedecl.CoerceSettingValue(typ, rawVal)
				if typeErr != "" {
					add(errs, fmt.Sprintf("config.allow.%s.%s: %s", name, key, typeErr))
					continue
				}
				if _, hpErr := validateHTTPProxySettingValue(key, coerced); hpErr != nil {
					add(errs, fmt.Sprintf("config.allow.%s.%s: %v", name, key, hpErr))
				}
			}
			_, hasTokenFile := packTable.Get(loopholedecl.SettingKeyHTTPProxyTokenFile)
			rawAuthSvc, hasAuthSvc := packTable.Get(loopholedecl.SettingKeyHTTPProxyAuthService)
			if hasTokenFile && hasAuthSvc {
				add(errs, fmt.Sprintf("config.allow.%s: token_file and auth_service are mutually exclusive", name))
			}
			if hasAuthSvc && rawAuthSvc != nil {
				if svcName, ok := asStr(rawAuthSvc); ok && mcpauth.ServiceNamePattern.MatchString(svcName) {
					defined := false
					if rawServices, hasServices := config.Get("auth_services"); hasServices {
						if services, ok := asMap(rawServices); ok {
							if svc, exists := services.Get(svcName); exists && svc != nil {
								defined = true
							}
						}
					}
					if !defined {
						add(errs, fmt.Sprintf("config.allow.%s.auth_service: references undefined [auth_services.%s]; register it in your user config with `yolo config set auth_services.%s.type oauth2 --user`", name, svcName, svcName))
					}
				}
			}
		}
	}

	if requestsTable != nil {
		for _, name := range requestsTable.Keys() {
			if httpProxies[name] == nil {
				continue
			}
			rawPack := readableValue(requestsTable, name)
			if isReadableTableOff(rawPack) {
				continue
			}
			packTable, ok := asMap(rawPack)
			if !ok {
				continue
			}
			for _, key := range []string{loopholedecl.SettingKeyHTTPProxyURL, loopholedecl.SettingKeyHTTPProxyTokenFile, loopholedecl.SettingKeyHTTPProxyAuthService} {
				if _, present := packTable.Get(key); present {
					add(errs, fmt.Sprintf("config.requests.%s.%s: only your own config can hold this. Set it with `yolo config set allow.%s.%s <value> --user`",
						name, key, name, key))
				}
			}
			for _, key := range []string{loopholedecl.SettingKeyHTTPProxyAllowedRoutes, loopholedecl.SettingKeyHTTPProxyAllowedMethods} {
				rawVal, present := packTable.Get(key)
				if !present || rawVal == nil {
					continue
				}
				coerced, typeErr := loopholedecl.CoerceSettingValue(loopholedecl.SettingTypeStringList, rawVal)
				if typeErr != "" {
					add(errs, fmt.Sprintf("config.requests.%s.%s: %s", name, key, typeErr))
					continue
				}
				if _, boundErr := validateHTTPProxyWorkspaceCeilingRequest(name, key, coerced, allowTable); boundErr != nil {
					add(errs, "config."+boundErr.Error())
				}
			}
		}
	}
}

func hasHTTPProxySettingsVocabulary(settings []ReadablePackDeclaration, user, workspace *jsonx.OrderedMap) bool {
	httpProxies := httpProxyDeclarationsOf(settings)
	if len(httpProxies) == 0 {
		return false
	}
	for _, root := range []*jsonx.OrderedMap{user, workspace} {
		if root == nil {
			continue
		}
		for _, section := range []string{"allow", "requests"} {
			if tbl, ok := asMap(getOr(root, section, nil)); ok {
				for _, name := range tbl.Keys() {
					if httpProxies[name] != nil {
						return true
					}
				}
			}
		}
	}
	return false
}
