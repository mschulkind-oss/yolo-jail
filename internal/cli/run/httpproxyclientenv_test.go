package run

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

const shellProxyManifest = `name = "fixture"
access = "call fixture"
[[grants]]
kind = "use"
text = "use fixture"
[settings.url]
type = "string"
scope = "user"
[settings.token_file]
type = "string"
scope = "user"
[http_proxy]
listen = "127.0.0.1:8391"
caller_token = true
[http_proxy.client_env]
url = "FIXTURE_URL"
token = "FIXTURE_TOKEN"
`

func shellProxyLaunch(t *testing.T) (*Options, *jsonx.OrderedMap) {
	t.Helper()
	g := newGrantLaunch(t, "fixture", shellProxyManifest, "", "")
	g.o.Network = "host"
	t.Cleanup(g.o.releaseReservedPorts)
	g.o.approvedLoopholeGrants = grantStandings{"fixture": {"use": {Standing: config.LoopholeGrantGranted}}}
	cfg := bareConfig()
	entry, allow := jsonx.NewOrderedMap(), jsonx.NewOrderedMap()
	entry.Set("url", "http://127.0.0.1:9000")
	entry.Set("token_file", "/host-only/credential")
	allow.Set("fixture", entry)
	cfg.Set("allow", allow)
	return g.o, cfg
}

func TestHTTPProxyClientEnvReachesOrdinaryShellAndAttach(t *testing.T) {
	o, cfg := shellProxyLaunch(t)
	channel := channelFor(t, o, cfg, nil, emptyEnv())
	shared, _ := deliveredFiles(t, channel)
	token := channel.callerTokens[paths.ServiceCallerTokenEnv("fixture")]
	if token == "" {
		t.Fatal("fixture adapter was not composed")
	}
	file := filepath.Join(t.TempDir(), "channel.sh")
	if err := os.WriteFile(file, []byte(shared), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "--noprofile", "--norc", "-c", `. "$1"; printf '%s\n%s' "$FIXTURE_URL" "$FIXTURE_TOKEN"`, "fixture", file)
	cmd.Env = testtmp.ChildEnv([]string{"HOME=" + t.TempDir()})
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("shell: %v: %s", err, out)
	}
	if string(out) != "http://"+channel.served.Listen("fixture")+"\n"+token {
		t.Fatalf("ordinary shell did not get bound URL/capability: %q", out)
	}
	if strings.Contains(shared, "/host-only/credential") {
		t.Fatal("upstream path leaked")
	}
	ws := t.TempDir()
	deliverChannel(ws, "podman", "", channel)
	o.callerTokens = nil
	o.served.moved = nil // pick another address while the original is still held
	fresh := channelFor(t, o, cfg, nil, emptyEnv())
	if fresh.callerTokens[paths.ServiceCallerTokenEnv("fixture")] == token {
		t.Fatal("fixture failed to mint another token")
	}
	if fresh.served.Listen("fixture") == channel.served.Listen("fixture") {
		t.Fatal("fixture did not allocate a different address")
	}
	adopted, err := o.rekeyChannelForAttach(ws, nil, fresh, func(p []*packload.Pack) (*packChannel, error) {
		return o.composePackChannel(cfg, p, hydrate(emptyEnv()))
	})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := deliveredFiles(t, adopted)
	if !strings.Contains(body, "export FIXTURE_URL='http://"+channel.served.Listen("fixture")+"'") {
		t.Fatal("attach alias does not use running adapter address")
	}
	if !strings.Contains(body, "export FIXTURE_TOKEN='"+token+"'") {
		t.Fatal("attach alias does not use running adapter's token")
	}
}

func TestHTTPProxyClientEnvAbsentWithoutGrant(t *testing.T) {
	o, cfg := shellProxyLaunch(t)
	o.approvedLoopholeGrants = grantStandings{}
	shared, _ := deliveredFiles(t, channelFor(t, o, cfg, nil, emptyEnv()))
	if strings.Contains(shared, "export FIXTURE_URL=") || strings.Contains(shared, "export FIXTURE_TOKEN=") {
		t.Fatal("ungranted client pair published")
	}
}

func TestHTTPProxyClientEnvPrivateAndNestedProjection(t *testing.T) {
	o, cfg := shellProxyLaunch(t)
	inAJail(o)
	o.Getenv = func(name string) string {
		switch name {
		case "FIXTURE_URL":
			return "http://127.0.0.1:53000"
		case "FIXTURE_TOKEN":
			return "outer-jail-capability"
		}
		return ""
	}
	c := channelFor(t, o, cfg, nil, emptyEnv())
	if !c.httpProxyClientEnv.IsPrivate("FIXTURE_TOKEN") {
		t.Fatal("caller alias lost private classification")
	}
	if _, ok := c.httpProxyClientEnv.PublicValues().Get("FIXTURE_TOKEN"); ok {
		t.Fatal("token in public projection")
	}
	token := c.callerTokens[paths.ServiceCallerTokenEnv("fixture")]
	if token == "" || token == "outer-jail-capability" {
		t.Fatal("nested launch adopted outer capability as fresh identity")
	}
	if strings.Contains(jsonx.MustDumpsCompact(c.userEnv.Values()), token) {
		t.Fatal("token entered config hydration")
	}
	for _, input := range c.sessionInputs {
		if strings.Contains(input.value, token) {
			t.Fatal("token entered public session input")
		}
	}
	nested, _, err := config.FilterInheritErr(cfg, config.InheritNested)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{jsonx.MustDumpsCompact(cfg), jsonx.MustDumpsCompact(nested), jsonx.MustDumpsCompact(c.httpProxyClientEnv.PublicValues())} {
		if strings.Contains(data, token) || strings.Contains(data, "outer-jail-capability") {
			t.Fatal("capability leaked to public/nested config")
		}
	}
	// A served pointer marked inherited must not be projected as new shell identity.
	c.served = c.served.WithInherited(map[string]map[string]string{"fixture": {"FIXTURE_URL": "http://127.0.0.1:53000", "FIXTURE_TOKEN": "outer-jail-capability"}})
	projected, err := o.composeHTTPProxyClientEnv(cfg, nil, c)
	if err != nil || projected.Values().Len() != 0 {
		t.Fatalf("inherited pointer republished: %v", err)
	}
}

func TestHTTPProxyClientEnvInactiveAndHost(t *testing.T) {
	for _, mode := range []string{"unselected", "host"} {
		t.Run(mode, func(t *testing.T) {
			o, cfg := shellProxyLaunch(t)
			switch mode {
			case "unselected":
				loopholes.SetPackModules(nil)
			case "host":
				o.runtime = "host"
			}
			c := channelFor(t, o, cfg, nil, emptyEnv())
			if c.httpProxyClientEnv.Values().Len() != 0 {
				t.Fatal("inactive/host projection not empty")
			}
			shared, _ := deliveredFiles(t, c)
			if strings.Contains(shared, "export FIXTURE_TOKEN=") || strings.Contains(shared, "export FIXTURE_URL=") {
				t.Fatal("inactive/host alias exported")
			}
		})
	}
}

func TestHTTPProxyClientEnvCollisionsRefuse(t *testing.T) {
	for _, source := range []string{"public", "private", "unset", "pack", "gated"} {
		t.Run(source, func(t *testing.T) {
			o, cfg := shellProxyLaunch(t)
			env := config.NewHydratedEnv()
			var packs []*packload.Pack
			switch source {
			case "public":
				env.SetPublic("FIXTURE_TOKEN", "other", config.EnvPlace{})
			case "private":
				env.SetPrivate("FIXTURE_TOKEN", "other", config.EnvPlace{})
			case "unset":
				env.Remove("FIXTURE_TOKEN")
			case "pack":
				packs = []*packload.Pack{inlinePack(t, "collision", `{"name":"collision","contributes":[{"kind":"env","vars":{"FIXTURE_URL":"other"}}]}`)}
			case "gated":
				packs = []*packload.Pack{inlinePack(t, "collision", `{"name":"collision","contributes":[{"kind":"env","profile":"p","vars":{"FIXTURE_URL":"other"}}]}`)}
			}
			_, err := o.composePackChannel(cfg, packs, env)
			if err == nil || !strings.Contains(err.Error(), "client_env") {
				t.Fatalf("conflicting %s projection accepted: %v", source, err)
			}
		})
	}
}

func TestHTTPProxyClientEnvDoesNotPromoteScopedCapability(t *testing.T) {
	o, cfg := shellProxyLaunch(t)
	c := channelFor(t, o, cfg, nil, emptyEnv())
	c.scopedTokenVars = map[string]bool{paths.ServiceCallerTokenEnv("fixture"): true}
	if _, err := o.composeHTTPProxyClientEnv(cfg, nil, c); err == nil {
		t.Fatal("scoped capability promoted")
	}
}

func TestHTTPProxyClientEnvTwoServicesCannotClaimOneVariable(t *testing.T) {
	o, cfg := shellProxyLaunch(t)
	var first string
	for _, lp := range loopholes.NewHostSet(loopholes.LaunchBlock(cfg)).All() {
		if lp.Name == "fixture" {
			first = lp.Path
		}
	}
	if first == "" {
		t.Fatal("missing selected fixture")
	}
	second := filepath.Join(t.TempDir(), "second")
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := strings.ReplaceAll(strings.Replace(shellProxyManifest, `name = "fixture"`, `name = "second"`, 1), "8391", "8392")
	if err := os.WriteFile(filepath.Join(second, "loophole.toml"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	loopholes.SetPackModules([]loopholes.PackModule{{Dir: first, Pack: "fixture", HostExecApproved: true}, {Dir: second, Pack: "second", HostExecApproved: true}})
	o.approvedLoopholeGrants["second"] = o.approvedLoopholeGrants["fixture"]
	_, err := o.composePackChannel(cfg, nil, hydrate(emptyEnv()))
	if err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("duplicate service projection accepted: %v", err)
	}
}

// This exercises the native session-env vehicle on Linux; it is not a Seatbelt
// or macOS runtime observation.
func TestHTTPProxyClientEnvReachesMacosUserLaunchEnv(t *testing.T) {
	o, cfg := shellProxyLaunch(t)
	o.runtime = "macos-user"
	c := channelFor(t, o, cfg, nil, emptyEnv())
	token := c.callerTokens[paths.ServiceCallerTokenEnv("fixture")]
	if token == "" || c.httpProxyClientEnv.Values().Len() != 2 {
		t.Fatal("fixture did not compose the granted native client pair")
	}
	env := c.launchEnv("bash")
	if got, _ := env.Get("FIXTURE_URL"); got != "http://"+c.served.Listen("fixture") {
		t.Fatalf("native URL = %v, want actual served address", got)
	}
	if got, _ := env.Get("FIXTURE_TOKEN"); got != token {
		t.Fatal("native token is not the served adapter capability")
	}
}

func TestHTTPProxyClientEnvReachesMacosUserBackend(t *testing.T) {
	for _, mode := range []string{"granted", "ungranted", "inactive"} {
		t.Run(mode, func(t *testing.T) {
			home := packHome(t)
			ws := t.TempDir()
			if mode != "inactive" {
				writeLocalLoopholePack(t, home, "fixture", shellProxyManifest)
				module := filepath.Join(home, ".config", "yolo-jail", "local", "loopholes", "fixture")
				if err := os.Rename(filepath.Join(module, "manifest.jsonc"), filepath.Join(module, "loophole.toml")); err != nil {
					t.Fatal(err)
				}
			}
			configJSON := `{"packs":[]}`
			if mode != "inactive" {
				configJSON = `{"packs":[],"allow":{"local":{"url":"http://127.0.0.1:9000","token_file":"/host-only/credential"}}}`
			}
			writeUserConfigJSON(t, home, configJSON)
			token, err := svcendpoint.NewToken()
			if err != nil {
				t.Fatal(err)
			}
			got := macosUserLaunchWithOptions(t, ws, nil, func(o *Options) {
				// A plan render executes the real dispatch/caller but starts no host daemon.
				o.DryRun = true
				o.approvedLoopholeGrants = grantStandings{}
				if mode == "granted" {
					o.approvedLoopholeGrants["fixture"] = map[string]config.LoopholeGrantStanding{"use": {Standing: config.LoopholeGrantGranted}}
				}
				o.callerTokens = map[string]string{paths.ServiceCallerTokenEnv("fixture"): token}
				o.served = servedAddressState{moved: map[string]string{"127.0.0.1:8391": "127.0.0.1:48391"}, adopted: true}
			})
			if got.rc != 0 || got.env == nil {
				t.Fatalf("native backend not reached, rc=%d: %s", got.rc, got.out)
			}
			urlValue, urlSet := got.env.Get("FIXTURE_URL")
			tokenValue, tokenSet := got.env.Get("FIXTURE_TOKEN")
			if mode == "granted" {
				if urlValue != "http://127.0.0.1:48391" || tokenValue != token {
					t.Fatal("backend pair missing or not bound to served address/capability")
				}
			} else if urlSet || tokenSet {
				t.Fatal("inactive/ungranted native backend received client pair")
			}
			if strings.Contains(got.out, token) || strings.Contains(jsonx.MustDumpsCompact(got.env), "/host-only/credential") {
				t.Fatal("native delivery leaked local capability into diagnostics or upstream path into session")
			}
		})
	}
}

func TestHTTPProxyClientEnvNativePrivacyAndHostOmission(t *testing.T) {
	for _, rt := range []string{"macos-user", "host"} {
		t.Run(rt, func(t *testing.T) {
			o, cfg := shellProxyLaunch(t)
			o.runtime = rt
			c := channelFor(t, o, cfg, nil, emptyEnv())
			env := c.launchEnv("bash")
			if rt == "host" {
				if _, ok := env.Get("FIXTURE_URL"); ok {
					t.Fatal("unconfined host discovery changed")
				}
				if _, ok := env.Get("FIXTURE_TOKEN"); ok {
					t.Fatal("unconfined host received local capability")
				}
				return
			}
			token := c.callerTokens[paths.ServiceCallerTokenEnv("fixture")]
			if !c.httpProxyClientEnv.IsPrivate("FIXTURE_TOKEN") {
				t.Fatal("native token lost private classification")
			}
			nested, _, err := config.FilterInheritErr(cfg, config.InheritNested)
			if err != nil {
				t.Fatal(err)
			}
			for _, public := range []string{jsonx.MustDumpsCompact(c.httpProxyClientEnv.PublicValues()), jsonx.MustDumpsCompact(c.userEnv.Values()), jsonx.MustDumpsCompact(cfg), jsonx.MustDumpsCompact(nested)} {
				if strings.Contains(public, token) {
					t.Fatal("native token entered public/config/nested projection")
				}
			}
			for _, input := range c.sessionInputs {
				if strings.Contains(input.value, token) {
					t.Fatal("native token entered public session input")
				}
			}
			c.served = c.served.WithInherited(map[string]map[string]string{"fixture": {"FIXTURE_URL": "http://127.0.0.1:53000", "FIXTURE_TOKEN": "outer-capability"}})
			c.httpProxyClientEnv, err = o.composeHTTPProxyClientEnv(cfg, nil, c)
			if err != nil {
				t.Fatal(err)
			}
			inherited := c.launchEnv("bash")
			if _, ok := inherited.Get("FIXTURE_TOKEN"); ok {
				t.Fatal("outer identity republished into native session")
			}
			if _, ok := inherited.Get("FIXTURE_URL"); ok {
				t.Fatal("inherited URL republished without capability")
			}
		})
	}
}
