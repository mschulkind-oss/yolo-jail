package loopholedecl

import (
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/pytext"
)

// HTTPProxy is the declarative HTTP/SSE auth-proxy declaration (`[http_proxy]` in
// loophole.toml). Core runs the host-side reverse proxy behind `publishes = "socket"`
// (reading `url` and `token_file` from user-scope settings) and the jail-side loopback
// adapter (`yolo-jaild http-auth-proxy`).
type HTTPProxy struct {
	// Listen is `http_proxy.listen`: the loopback `host:port` the jail-side adapter
	// serves its callers at on a jail with a network namespace of its own (validated
	// with ListenAddressProblem when non-empty).
	Listen string
	// CallerToken is `http_proxy.caller_token`: when true, the jail-side adapter
	// demands this launch's caller token (paths.ServiceCallerTokenEnv) on every request.
	CallerToken bool
	// ClientEnv explicitly publishes ordinary client discovery into confined shells.
	// It never contains the upstream credential; Token names a private local capability.
	ClientEnv *HTTPProxyClientEnv
	// StripHeaders is `http_proxy.strip_headers`: HTTP header names stripped from
	// incoming jail requests before forwarding upstream (in addition to Authorization,
	// which is always stripped, and any header in InjectHeaders).
	StripHeaders []string
	// InjectHeaders is `http_proxy.inject_headers`: HTTP headers injected by the host
	// proxy on every forwarded request, in declaration order. Values may be literals or
	// host-derived identity/scope tokens (such as `{actor}` or `{workspace_name}`).
	InjectHeaders []HTTPProxyInjectHeader
}

// HTTPProxyClientEnv names the ordinary URL and bearer variables for a granted proxy.
// Both are required. This opt-in is separate from gated pack env contributions.
type HTTPProxyClientEnv struct {
	URL   string
	Token string
}

// HTTPProxyInjectHeader is one host-injected header rule in declaration order.
type HTTPProxyInjectHeader struct {
	Name  string
	Value string
}

const (
	// SettingKeyHTTPProxyURL is the required user-scope setting key for the upstream URL.
	SettingKeyHTTPProxyURL = "url"
	// SettingKeyHTTPProxyTokenFile is the required user-scope setting key for the fenced token file
	// (mutually exclusive with auth_service).
	SettingKeyHTTPProxyTokenFile = "token_file"
	// SettingKeyHTTPProxyAuthService is the optional user-scope setting key binding this proxy
	// to a host-only [auth_services.<name>] registration (GS-D4, mutually exclusive with token_file).
	SettingKeyHTTPProxyAuthService = "auth_service"
	// SettingKeyHTTPProxyAllowedRoutes is the optional user-scope route ceiling setting key.
	SettingKeyHTTPProxyAllowedRoutes = "allowed_routes"
	// SettingKeyHTTPProxyAllowedMethods is the optional user-scope HTTP method ceiling setting key.
	SettingKeyHTTPProxyAllowedMethods = "allowed_methods"
)

func parseHTTPProxy(manifestPath string, raw any) (*HTTPProxy, error) {
	if raw == nil {
		return nil, nil
	}
	m, ok := raw.(*jsonx.OrderedMap)
	if !ok {
		return nil, Errorf("%s: 'http_proxy' must be a mapping", manifestPath)
	}

	listen := ""
	if lv, ok := m.Get(keyListen); ok && lv != nil {
		s, isStr := lv.(string)
		if !isStr {
			return nil, Errorf("%s: 'http_proxy.listen' must be a string, not %s",
				manifestPath, pytext.Repr(Str(lv)))
		}
		if s != "" {
			if why := ListenAddressProblem(s); why != "" {
				return nil, Errorf("%s: 'http_proxy.listen' %s %s", manifestPath, pytext.Repr(s), why)
			}
		}
		listen = s
	}

	callerToken := false
	if cv, ok := m.Get(keyCallerToken); ok {
		b, isBool := cv.(bool)
		if !isBool {
			return nil, Errorf("%s: 'http_proxy.caller_token' must be a boolean, not %s",
				manifestPath, pytext.Repr(Str(cv)))
		}
		callerToken = b
	}

	var stripHeaders []string
	if sv, ok := m.Get(keyStripHeaders); ok && sv != nil {
		list, isList := sv.([]any)
		if !isList || !AllStrings(list) {
			return nil, Errorf("%s: 'http_proxy.strip_headers' must be a list of header names", manifestPath)
		}
		seen := map[string]bool{}
		for i, h := range StringSlice(list) {
			if err := refuseControlChars(manifestPath, fmt.Sprintf("'http_proxy.strip_headers[%d]'", i), h); err != nil {
				return nil, err
			}
			if !ValidHTTPProxyHeaderName(h) {
				return nil, Errorf("%s: 'http_proxy.strip_headers[%d]' %s is not a valid strippable HTTP header name",
					manifestPath, i, pytext.Repr(h))
			}
			folded := strings.ToLower(h)
			if seen[folded] {
				return nil, Errorf("%s: 'http_proxy.strip_headers' lists duplicate header %q", manifestPath, h)
			}
			seen[folded] = true
			stripHeaders = append(stripHeaders, h)
		}
	}

	var injectHeaders []HTTPProxyInjectHeader
	if iv, ok := m.Get(keyInjectHeaders); ok && iv != nil {
		im, isMap := iv.(*jsonx.OrderedMap)
		if !isMap {
			return nil, Errorf("%s: 'http_proxy.inject_headers' must be a mapping of header name -> value", manifestPath)
		}
		seen := map[string]bool{}
		for _, name := range im.Keys() {
			if err := refuseControlChars(manifestPath, "'http_proxy.inject_headers' key", name); err != nil {
				return nil, err
			}
			if !ValidHTTPProxyHeaderName(name) || strings.EqualFold(name, "authorization") {
				return nil, Errorf("%s: 'http_proxy.inject_headers' key %s is not a valid injectable HTTP header name",
					manifestPath, pytext.Repr(name))
			}
			folded := strings.ToLower(name)
			if seen[folded] {
				return nil, Errorf("%s: 'http_proxy.inject_headers' lists duplicate header %q", manifestPath, name)
			}
			seen[folded] = true
			valRaw, _ := im.Get(name)
			val, isStr := valRaw.(string)
			if !isStr || val == "" {
				return nil, Errorf("%s: 'http_proxy.inject_headers.%s' must be a non-empty string", manifestPath, name)
			}
			if err := refuseControlChars(manifestPath, fmt.Sprintf("'http_proxy.inject_headers.%s'", name), val); err != nil {
				return nil, err
			}
			injectHeaders = append(injectHeaders, HTTPProxyInjectHeader{Name: name, Value: val})
		}
	}

	var clientEnv *HTTPProxyClientEnv
	if raw, exists := m.Get(keyClientEnv); exists {
		env, ok := raw.(*jsonx.OrderedMap)
		if !ok {
			return nil, Errorf("%s: http_proxy.client_env must be a table; remove it or declare url and token variable names", manifestPath)
		}
		for _, key := range env.Keys() {
			if key != "url" && key != "token" {
				return nil, Errorf("%s: unknown http_proxy.client_env key %q; use url and token", manifestPath, key)
			}
		}
		readName := func(key string) (string, error) {
			raw, _ := env.Get(key)
			name, ok := raw.(string)
			if !ok || !ValidHTTPProxyEnvName(name) {
				return "", Errorf("%s: http_proxy.client_env.%s must name a valid client environment variable, not YOLO_ or a shell identity/path variable; change the declaration", manifestPath, key)
			}
			return name, nil
		}
		urlName, err := readName("url")
		if err != nil {
			return nil, err
		}
		tokenName, err := readName("token")
		if err != nil {
			return nil, err
		}
		if urlName == tokenName {
			return nil, Errorf("%s: http_proxy.client_env url and token must name different variables; change the declaration", manifestPath)
		}
		if !callerToken || listen == "" {
			return nil, Errorf("%s: http_proxy.client_env requires caller_token = true and a listen address; enable both or remove client_env", manifestPath)
		}
		clientEnv = &HTTPProxyClientEnv{URL: urlName, Token: tokenName}
	}
	return &HTTPProxy{
		ClientEnv:     clientEnv,
		Listen:        listen,
		CallerToken:   callerToken,
		StripHeaders:  stripHeaders,
		InjectHeaders: injectHeaders,
	}, nil
}

// ValidHTTPProxyHeaderName reports whether s is a valid strippable/injectable HTTP header name.
func ValidHTTPProxyHeaderName(s string) bool {
	if s == "" || !httpHeaderToken.MatchString(s) {
		return false
	}
	folded := strings.ToLower(s)
	if strings.HasPrefix(folded, "proxy-") || strings.HasPrefix(folded, "yolo-") {
		return false
	}
	switch folded {
	case "host", "connection", "cookie", "set-cookie", "keep-alive", "te", "trailer", "transfer-encoding", "upgrade":
		return false
	}
	return true
}

func validateHTTPProxySettings(manifestPath string, hp *HTTPProxy, settings []Setting) error {
	if hp == nil {
		return nil
	}
	for _, key := range []string{SettingKeyHTTPProxyURL, SettingKeyHTTPProxyTokenFile} {
		s, ok := SettingByKey(settings, key)
		if !ok {
			return Errorf("%s: 'http_proxy' requires a [settings.%s] declaration with type = %q, scope = %q, and no default",
				manifestPath, key, SettingTypeString, SettingScopeUser)
		}
		if s.Type != SettingTypeString {
			return Errorf("%s: 'settings.%s.type' must be %q for 'http_proxy' (got %q)",
				manifestPath, key, SettingTypeString, s.Type)
		}
		if s.Scope != SettingScopeUser {
			return Errorf("%s: 'settings.%s.scope' must be %q for 'http_proxy' (got %q)",
				manifestPath, key, SettingScopeUser, s.Scope)
		}
		if s.DefaultSet {
			return Errorf("%s: 'settings.%s' cannot declare a pack default for 'http_proxy'",
				manifestPath, key)
		}
		if s.LegacyWorkspace {
			return Errorf("%s: 'settings.%s.legacy_workspace' cannot be true for 'http_proxy'",
				manifestPath, key)
		}
	}
	for _, key := range []string{SettingKeyHTTPProxyAllowedRoutes, SettingKeyHTTPProxyAllowedMethods} {
		s, ok := SettingByKey(settings, key)
		if !ok {
			continue
		}
		if s.Type != SettingTypeStringList {
			return Errorf("%s: 'settings.%s.type' must be %q for 'http_proxy' (got %q)",
				manifestPath, key, SettingTypeStringList, s.Type)
		}
		if s.Scope != SettingScopeUser {
			return Errorf("%s: 'settings.%s.scope' must be %q for 'http_proxy' (got %q)",
				manifestPath, key, SettingScopeUser, s.Scope)
		}
		if s.LegacyWorkspace {
			return Errorf("%s: 'settings.%s.legacy_workspace' cannot be true for 'http_proxy'",
				manifestPath, key)
		}
	}
	return nil
}

// ValidHTTPProxyEnvName reports whether name is a valid client environment variable name,
// excluding YOLO_ and shell identity/path variables.
func ValidHTTPProxyEnvName(name string) bool {
	if !envVarNameRE.MatchString(name) || strings.HasPrefix(name, "YOLO_") {
		return false
	}
	switch name {
	case "HOME", "PATH", "SHELL", "ENV", "BASH_ENV", "PWD", "OLDPWD", "UID", "EUID", "USER", "LOGNAME", "SHLVL":
		return false
	}
	return true
}
