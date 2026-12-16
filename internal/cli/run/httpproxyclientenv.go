package run

import (
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// composeHTTPProxyClientEnv projects an explicitly shell-owned service capability.
// Keep it separate from config hydration and public session inputs: only the private
// per-entry channel carries its resolved values, never a serialized config snapshot.
func (o *Options) composeHTTPProxyClientEnv(cfg *jsonx.OrderedMap, packs []*packload.Pack, c *packChannel) (*config.HydratedEnv, error) {
	env := config.NewHydratedEnv()
	if o.runtime != "podman" && o.runtime != "container" && o.runtime != "macos-user" { // parity: NotApplicable — only confined runtimes receive the local adapter's private client environment
		return env, nil
	}
	claimed := map[string]bool{}
	for _, name := range c.userEnv.Values().Keys() {
		claimed[name] = true
	}
	for _, name := range c.userEnv.Removals() {
		claimed[name] = true
	}
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for name := range p.Decl.EnvContributions() {
			claimed[name] = true
		}
		for _, entry := range p.Decl.GatedEnvContributions() {
			for name := range entry.Vars {
				claimed[name] = true
			}
		}
		for _, entry := range p.Decl.PrivateProgramEnvContributions() {
			for name := range entry.Vars {
				claimed[name] = true
			}
		}
	}
	if c.scope != nil {
		for _, entry := range c.scope.SharedEnv().Entries() {
			claimed[entry.Key] = true
		}
		for _, agent := range c.scope.Agents() {
			for _, entry := range c.scope.EnvFor(agent).Entries() {
				claimed[entry.Key] = true
			}
		}
	}
	for _, lp := range loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).WithPackFreeHTTPProxies(cfg, o.Workspace).Enabled() {
		if lp.HTTPProxy == nil {
			continue
		}
		if len(lp.CoreHTTPProxyEnv) > 0 {
			if !c.served.Serves(lp.Name) || c.served.Inherits(lp.Name) {
				continue
			}
			address := c.served.Listen(lp.Name)
			if address == "" {
				continue
			}
			for _, name := range lp.CoreHTTPProxyEnv {
				if claimed[name] {
					return nil, fmt.Errorf("%s: http_proxy.%s.env variable %s conflicts with another environment declaration; rename it or remove the conflicting assignment", lp.Name, lp.Name, name)
				}
				claimed[name] = true
				env.SetPublic(name, "http://"+address, config.EnvPlace{Key: "http_proxy." + lp.Name + ".env"})
			}
			continue
		}
		if lp.HTTPProxy.ClientEnv == nil {
			continue
		}
		names := lp.HTTPProxy.ClientEnv
		// Inherited pointers retain the outer front's identity and must never be
		// re-published as a newly authenticated nested jail's service.
		if !c.served.Serves(lp.Name) || c.served.Inherits(lp.Name) || len(o.composedGrants[lp.Name]) == 0 {
			continue
		}
		tokenVar := paths.ServiceCallerTokenEnv(lp.Name)
		if c.scopedTokenVars[tokenVar] {
			return nil, fmt.Errorf("%s: client_env cannot publish a profile/platform-scoped caller capability to ordinary shells; remove client_env or the conflicting gated pointer", lp.Name)
		}
		for _, name := range []string{names.URL, names.Token} {
			if claimed[name] {
				return nil, fmt.Errorf("%s: client_env variable %s conflicts with another environment declaration; rename it or remove the conflicting assignment", lp.Name, name)
			}
			claimed[name] = true
		}
		address, token := c.served.Listen(lp.Name), c.callerTokens[tokenVar]
		if address == "" || !svcendpoint.IsToken(token) {
			return nil, fmt.Errorf("%s: client_env has no authenticated adapter address/capability; restart the jail with this proxy enabled", lp.Name)
		}
		env.SetPublic(names.URL, "http://"+address, config.EnvPlace{Key: "http_proxy.client_env.url"})
		env.SetPrivate(names.Token, token, config.EnvPlace{Key: "http_proxy.client_env.token"})
	}
	return env, nil
}
