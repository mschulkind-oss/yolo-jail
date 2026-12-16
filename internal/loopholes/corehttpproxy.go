package loopholes

import (
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// CoreHTTPProxyLoopholes synthesizes Loophole records for pack-free `[http_proxy.<name>]`
// entries granted to workspace. Non-granted entries return nothing (PFHP-D6 zero footprint).
func CoreHTTPProxyLoopholes(cfg *jsonx.OrderedMap, workspace string) []*Loophole {
	standings := config.ResolvePackFreeHTTPProxies(cfg, workspace)
	if len(standings) == 0 {
		return nil
	}
	var out []*Loophole
	for _, st := range standings {
		if !st.Granted {
			continue
		}
		settingsMap := jsonx.NewOrderedMap()
		settingsMap.Set(loopholedecl.SettingKeyHTTPProxyURL, st.Spec.URL)
		settingsMap.Set(loopholedecl.SettingKeyHTTPProxyTokenFile, st.Spec.TokenFile)
		if st.RoutesSet {
			settingsMap.Set(loopholedecl.SettingKeyHTTPProxyAllowedRoutes, toAnyStrings(st.EffectiveRoutes))
		}
		if st.MethodsSet {
			settingsMap.Set(loopholedecl.SettingKeyHTTPProxyAllowedMethods, toAnyStrings(st.EffectiveMethods))
		}
		out = append(out, &Loophole{
			Name:        st.Spec.Name,
			Description: fmt.Sprintf("HTTP/SSE auth proxy targeting %s", st.Spec.URL),
			Enabled:     true,
			Transport:   loopholedecl.TransportLoopbackTLS,
			Lifecycle:   "per-jail",
			HTTPProxy: &loopholedecl.HTTPProxy{
				Listen:        st.Spec.Listen,
				CallerToken:   st.Spec.CallerToken,
				StripHeaders:  append([]string(nil), st.Spec.StripHeaders...),
				InjectHeaders: append([]loopholedecl.HTTPProxyInjectHeader(nil), st.Spec.InjectHeaders...),
			},
			Settings: []Setting{
				{Key: loopholedecl.SettingKeyHTTPProxyURL, Type: loopholedecl.SettingTypeString, Scope: loopholedecl.SettingScopeUser},
				{Key: loopholedecl.SettingKeyHTTPProxyTokenFile, Type: loopholedecl.SettingTypeString, Scope: loopholedecl.SettingScopeUser},
				{Key: loopholedecl.SettingKeyHTTPProxyAllowedRoutes, Type: loopholedecl.SettingTypeStringList, Scope: loopholedecl.SettingScopeUser},
				{Key: loopholedecl.SettingKeyHTTPProxyAllowedMethods, Type: loopholedecl.SettingTypeStringList, Scope: loopholedecl.SettingScopeUser},
			},
			CoreHTTPProxyEnv:      append([]string(nil), st.Spec.Env...),
			CoreHTTPProxySettings: settingsMap,
			Source:                SourceCoreHTTPProxy,
		})
	}
	return out
}

// WithPackFreeHTTPProxies returns a copy of s with granted pack-free `[http_proxy.<name>]`
// loopholes appended. Non-granted proxies are omitted (PFHP-D6).
func (s Set) WithPackFreeHTTPProxies(cfg *jsonx.OrderedMap, workspace string) Set {
	extra := CoreHTTPProxyLoopholes(cfg, workspace)
	if len(extra) == 0 {
		return s
	}
	existing := make(map[string]bool, len(s.all))
	for _, lp := range s.all {
		if lp != nil {
			existing[lp.Name] = true
		}
	}
	combined := make([]*Loophole, 0, len(s.all)+len(extra))
	combined = append(combined, s.all...)
	for _, lp := range extra {
		if !existing[lp.Name] {
			combined = append(combined, lp)
			existing[lp.Name] = true
		}
	}
	s.all = combined
	return s
}

func toAnyStrings(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}
