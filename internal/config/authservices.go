package config

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"github.com/mschulkind-oss/yolo-jail/internal/httpauthproxy"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/pytext"
)

// AuthServiceConfig is one parsed user-scope [auth_services.<name>] registration (GS-D1).
// Core carries zero vendor- or service-specific names; all endpoints and scopes are user-authored.
type AuthServiceConfig struct {
	Name                  string
	Type                  string
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
	ClientID              string
	ClientSecretFile      string
	ClientSecretCommand   []string
	Scopes                []string
	ExtraAuthParams       map[string]string
	CallbackPort          int
	Resource              string
	Audience              string
}

// ClientSecretSource returns the host-only client_secret source for this service.
func (c AuthServiceConfig) ClientSecretSource() mcpauth.ClientSecretSource {
	return mcpauth.ClientSecretSource{
		File:    c.ClientSecretFile,
		Command: append([]string(nil), c.ClientSecretCommand...),
	}
}

// ReadAuthServices parses all user-scope [auth_services.<name>] registrations from userCfg.
func ReadAuthServices(userCfg *jsonx.OrderedMap) (map[string]AuthServiceConfig, error) {
	out := map[string]AuthServiceConfig{}
	if userCfg == nil {
		return out, nil
	}
	raw, present := userCfg.Get("auth_services")
	if !present || raw == nil {
		return out, nil
	}
	services, ok := asMap(raw)
	if !ok {
		return nil, fmt.Errorf("config.auth_services: expected an object")
	}
	for _, name := range services.Keys() {
		entryRaw, _ := services.Get(name)
		if entryRaw == nil {
			continue
		}
		svc, ok := asMap(entryRaw)
		if !ok {
			return nil, fmt.Errorf("config.auth_services.%s: expected an object", name)
		}
		cfg := AuthServiceConfig{Name: name}
		cfg.Type, _ = asStr(getOr(svc, "type", ""))
		cfg.Issuer, _ = asStr(getOr(svc, "issuer", ""))
		cfg.AuthorizationEndpoint, _ = asStr(getOr(svc, "authorization_endpoint", ""))
		cfg.TokenEndpoint, _ = asStr(getOr(svc, "token_endpoint", ""))
		cfg.ClientID, _ = asStr(getOr(svc, "client_id", ""))
		cfg.ClientSecretFile, _ = asStr(getOr(svc, "client_secret_file", ""))
		if rawCmd, ok := svc.Get("client_secret_command"); ok {
			if items, ok := asList(rawCmd); ok {
				for _, item := range items {
					if s, ok := asStr(item); ok {
						cfg.ClientSecretCommand = append(cfg.ClientSecretCommand, s)
					}
				}
			}
		}
		if rawScopes, ok := svc.Get("scopes"); ok {
			if items, ok := asList(rawScopes); ok {
				for _, item := range items {
					if s, ok := asStr(item); ok {
						cfg.Scopes = append(cfg.Scopes, s)
					}
				}
			}
		}
		if rawParams, ok := svc.Get("extra_auth_params"); ok {
			if params, ok := asMap(rawParams); ok {
				cfg.ExtraAuthParams = make(map[string]string, len(params.Keys()))
				for _, k := range params.Keys() {
					if v, ok := asStr(getOr(params, k, "")); ok {
						cfg.ExtraAuthParams[k] = v
					}
				}
			}
		}
		if rawPort, ok := svc.Get("callback_port"); ok {
			if port, ok := pyInt(rawPort); ok {
				cfg.CallbackPort = int(port)
			}
		}
		cfg.Resource, _ = asStr(getOr(svc, "resource", ""))
		cfg.Audience, _ = asStr(getOr(svc, "audience", ""))
		out[name] = cfg
	}
	return out, nil
}

// ReadAuthService returns the named [auth_services.<name>] registration from userCfg.
func ReadAuthService(userCfg *jsonx.OrderedMap, name string) (AuthServiceConfig, bool, error) {
	services, err := ReadAuthServices(userCfg)
	if err != nil {
		return AuthServiceConfig{}, false, err
	}
	cfg, ok := services[name]
	return cfg, ok, nil
}

func authServicesProjectRefusal(name string) string {
	target := "auth_services.<name>"
	if name != "" {
		target = "auth_services." + name
	}
	return "only your own user config can register host-side auth_services (including client_secret_file and client_secret_command); " +
		"yolo refuses it in a workspace config. Set it on the host with:\n" +
		"    yolo config set " + target + ".type oauth2 --user"
}

func mcpAuthServiceProjectRefusal(serverName string) string {
	return "only your own user config can bind mcp_servers." + serverName + ".auth_service, " +
		"because it binds to a host-only [auth_services.<name>] registration. Set it on the host with:\n" +
		"    yolo config set mcp_servers." + serverName + ".auth_service <service> --user"
}

// validateAuthServices validates [auth_services.<name>] registrations and refuses any
// workspace-scope auth_services or inline client_secret (GS-D1, GS-D2).
func validateAuthServices(config *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	if wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...); err == nil && wsCfg != nil {
		if wsVal, atWorkspace := wsCfg.Get("auth_services"); atWorkspace && wsVal != nil {
			firstName := ""
			if m, ok := asMap(wsVal); ok && len(m.Keys()) > 0 {
				firstName = m.Keys()[0]
			}
			add(errs, "config.auth_services: "+authServicesProjectRefusal(firstName))
		}
	}

	raw, present := config.Get("auth_services")
	if !present || raw == nil {
		return
	}
	services, ok := asMap(raw)
	if !ok {
		add(errs, "config.auth_services: expected an object")
		return
	}
	for _, name := range services.Keys() {
		path := "config.auth_services." + name
		if !mcpauth.ServiceNamePattern.MatchString(name) {
			add(errs, path+": invalid service name (must match [a-z0-9][a-z0-9_-]{0,63})")
		}
		entryRaw, _ := services.Get(name)
		if entryRaw == nil {
			continue
		}
		svc, ok := asMap(entryRaw)
		if !ok {
			add(errs, path+": expected an object")
			continue
		}
		if _, hasInlineSecret := svc.Get("client_secret"); hasInlineSecret {
			add(errs, path+".client_secret: inline client_secret is refused so secrets are never written into config files; "+
				"use client_secret_file or client_secret_command in your user config instead")
		}
		allowedWithInlineRefusal := make(map[string]struct{}, len(knownAuthServiceKeys)+1)
		for k := range knownAuthServiceKeys {
			allowedWithInlineRefusal[k] = struct{}{}
		}
		allowedWithInlineRefusal["client_secret"] = struct{}{}
		reportUnknownKeys(svc, allowedWithInlineRefusal, path, errs)

		typeVal, hasType := svc.Get("type")
		if !hasType {
			add(errs, path+".type: required (must be \"oauth2\")")
		} else if s, ok := asStr(typeVal); !ok || s != "oauth2" {
			add(errs, path+".type: must be \"oauth2\", got "+pyReprValue(typeVal))
		}

		clientIDVal, hasClientID := svc.Get("client_id")
		if !hasClientID {
			add(errs, path+".client_id: required")
		} else if s, ok := asStr(clientIDVal); !ok || s == "" || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			add(errs, path+".client_id: expected a non-empty string without control characters")
		}

		_, hasIssuer := svc.Get("issuer")
		_, hasTokenEndpoint := svc.Get("token_endpoint")
		if !hasIssuer && !hasTokenEndpoint {
			add(errs, path+": either issuer or token_endpoint is required")
		}
		for _, urlKey := range []string{"issuer", "authorization_endpoint", "token_endpoint"} {
			if rawURL, ok := svc.Get(urlKey); ok {
				validateAuthServiceURL(rawURL, path+"."+urlKey, errs)
			}
		}

		_, hasSecretFile := svc.Get("client_secret_file")
		_, hasSecretCmd := svc.Get("client_secret_command")
		if hasSecretFile && hasSecretCmd {
			add(errs, path+": client_secret_file and client_secret_command are mutually exclusive")
		}
		if rawFile, ok := svc.Get("client_secret_file"); ok {
			s, isString := asStr(rawFile)
			if !isString {
				add(errs, path+".client_secret_file: expected a path string")
			} else if err := httpauthproxy.ValidateTokenFilePath(s); err != nil {
				add(errs, path+".client_secret_file: "+strings.ReplaceAll(err.Error(), "token_file", "client_secret_file"))
			}
		}
		if rawCmd, ok := svc.Get("client_secret_command"); ok {
			validateNonEmptyNoControlStringList(rawCmd, path+".client_secret_command", true, errs)
		}
		if rawScopes, ok := svc.Get("scopes"); ok {
			validateNonEmptyNoControlStringList(rawScopes, path+".scopes", false, errs)
		}
		if rawParams, ok := svc.Get("extra_auth_params"); ok {
			params, ok := asMap(rawParams)
			if !ok {
				add(errs, path+".extra_auth_params: expected an object of strings")
			} else {
				for _, k := range params.Keys() {
					v, _ := params.Get(k)
					s, isString := asStr(v)
					if !isString || strings.IndexFunc(s, unicode.IsControl) >= 0 || strings.IndexFunc(k, unicode.IsControl) >= 0 {
						add(errs, path+".extra_auth_params."+k+": expected a string without control characters")
					}
				}
			}
		}
		if rawPort, ok := svc.Get("callback_port"); ok {
			port, ok := pyInt(rawPort)
			if !ok || port < 1024 || port > 65535 {
				add(errs, path+".callback_port: expected an integer from 1024 to 65535")
			}
		}
		for _, optStrKey := range []string{"resource", "audience"} {
			if rawOpt, ok := svc.Get(optStrKey); ok {
				if s, isString := asStr(rawOpt); !isString || strings.IndexFunc(s, unicode.IsControl) >= 0 {
					add(errs, path+"."+optStrKey+": expected a string without control characters")
				}
			}
		}
	}
}

func validateAuthServiceURL(raw any, path string, errs *[]string) {
	uStr, ok := asStr(raw)
	if !ok {
		add(errs, path+": expected a URL string")
		return
	}
	parsed, err := url.Parse(uStr)
	if err != nil || parsed.Scheme == "" || parsed.Hostname() == "" {
		add(errs, path+": expected an absolute https:// URL, got "+pytext.Repr(uStr))
		return
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && loopbackMCPHost(parsed.Hostname())) {
		add(errs, path+": must be an https:// URL (http:// only for host loopback), got "+pytext.Repr(uStr))
	}
}

func validateNonEmptyNoControlStringList(raw any, path string, requireNonEmptyList bool, errs *[]string) {
	items, ok := asList(raw)
	if !ok {
		add(errs, path+": expected a list of strings")
		return
	}
	if requireNonEmptyList && len(items) == 0 {
		add(errs, path+": must be a non-empty list")
		return
	}
	for idx, item := range items {
		s, ok := asStr(item)
		if !ok || s == "" || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			add(errs, fmt.Sprintf("%s[%d]: expected a non-empty string without control characters", path, idx))
		}
	}
}

// validateMCPAuthServiceScope refuses mcp_servers.<name>.auth_service in a workspace config.
func validateMCPAuthServiceScope(config *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	if _, present := config.Get("mcp_servers"); !present {
		return
	}
	wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...)
	if err != nil || wsCfg == nil {
		return
	}
	raw, _ := wsCfg.Get("mcp_servers")
	servers, ok := asMap(raw)
	if !ok {
		return
	}
	for _, name := range servers.Keys() {
		v, _ := servers.Get(name)
		server, ok := asMap(v)
		if !ok {
			continue
		}
		if _, set := server.Get("auth_service"); set {
			add(errs, "config.mcp_servers."+name+".auth_service: "+mcpAuthServiceProjectRefusal(name))
		}
	}
}

func validateMCPServerAuthServiceBinding(cfg *jsonx.OrderedMap, rootConfig *jsonx.OrderedMap, path string, errs *[]string) {
	rawBinding, present := cfg.Get("auth_service")
	if !present {
		return
	}
	serviceName, ok := asStr(rawBinding)
	if !ok || !mcpauth.ServiceNamePattern.MatchString(serviceName) {
		add(errs, path+".auth_service: expected a valid auth_services name (matching [a-z0-9][a-z0-9_-]{0,63})")
		return
	}
	if _, hasOAuth := cfg.Get("oauth"); hasOAuth {
		add(errs, path+": auth_service and oauth are mutually exclusive")
	}
	if rawSignIn, hasSignIn := cfg.Get("sign_in"); hasSignIn {
		if signIn, ok := asStr(rawSignIn); ok && signIn == MCPSignInPerAgent {
			add(errs, path+": auth_service implies sign_in = \"once\" and cannot be combined with sign_in = \"per_agent\"")
		}
	}
	defined := false
	if rootConfig != nil {
		if rawServices, hasServices := rootConfig.Get("auth_services"); hasServices {
			if services, ok := asMap(rawServices); ok {
				if svc, exists := services.Get(serviceName); exists && svc != nil {
					defined = true
				}
			}
		}
	}
	if !defined {
		add(errs, fmt.Sprintf("%s.auth_service: references undefined [auth_services.%s]; register it in your user config with `yolo config set auth_services.%s.type oauth2 --user`", path, serviceName, serviceName))
	}
}
