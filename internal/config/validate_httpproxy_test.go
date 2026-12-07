package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func httpProxyPackDecl() ReadablePackDeclaration {
	return ReadablePackDeclaration{
		Pack:     "flapboard",
		Loophole: "flapboard",
		HTTPProxy: &loopholedecl.HTTPProxy{
			Listen:      "127.0.0.1:8311",
			CallerToken: true,
		},
		Settings: []loopholedecl.Setting{
			{Key: loopholedecl.SettingKeyHTTPProxyURL, Type: loopholedecl.SettingTypeString, Scope: loopholedecl.SettingScopeUser},
			{Key: loopholedecl.SettingKeyHTTPProxyTokenFile, Type: loopholedecl.SettingTypeString, Scope: loopholedecl.SettingScopeUser},
			{Key: loopholedecl.SettingKeyHTTPProxyAllowedRoutes, Type: loopholedecl.SettingTypeStringList, Scope: loopholedecl.SettingScopeUser},
			{Key: loopholedecl.SettingKeyHTTPProxyAllowedMethods, Type: loopholedecl.SettingTypeStringList, Scope: loopholedecl.SettingScopeUser},
		},
	}
}

type stubHTTPProxyResolver struct {
	known map[string]LoopholeInfo
}

func (r stubHTTPProxyResolver) Known() (map[string]LoopholeInfo, bool) {
	return r.known, true
}

func TestHTTPProxyReadableAllowanceURLAndTokenFile(t *testing.T) {
	decls := []ReadablePackDeclaration{httpProxyPackDecl()}

	// Valid loopback http:// and https:// non-loopback in user-scope [allow.<pack>]
	for _, url := range []string{
		"http://127.0.0.1:8310",
		"http://[::1]:8310",
		"http://localhost:8310",
		"https://api.linear.app",
	} {
		user := editReadableMap(t, `{"allow":{"flapboard":{"url":`+jsonString(url)+`,"token_file":"~/.config/flapboard/token"}}}`)
		plan, err := ResolveReadableAllowance(ReadableAllowanceInput{
			User:          user,
			Workspace:     editReadableMap(t, `{}`),
			SelectedPacks: []string{"flapboard"},
			PackSettings:  decls,
		})
		if err != nil {
			t.Fatalf("ResolveReadableAllowance(url=%q) unexpected error: %v", url, err)
		}
		if got := plan.PackSettings["flapboard"]["url"]; got != url {
			t.Errorf("resolved url = %v, want %q", got, url)
		}
	}

	// Non-loopback http:// refused
	for _, badURL := range []string{
		"http://api.linear.app",
		"http://192.168.1.10:8080",
		"http://0.0.0.0:8080",
		"http://localhost.evil.com",
	} {
		user := editReadableMap(t, `{"allow":{"flapboard":{"url":`+jsonString(badURL)+`,"token_file":"/etc/flap/tok"}}}`)
		if _, err := ResolveReadableAllowance(ReadableAllowanceInput{
			User:          user,
			Workspace:     editReadableMap(t, `{}`),
			SelectedPacks: []string{"flapboard"},
			PackSettings:  decls,
		}); err == nil || !strings.Contains(err.Error(), "https://") {
			t.Errorf("ResolveReadableAllowance(badURL=%q) = %v, want https:// error", badURL, err)
		}
	}

	// Workspace [requests.<pack>] cannot set url or token_file
	for _, key := range []string{"url", "token_file"} {
		val := `"http://127.0.0.1:8310"`
		if key == "token_file" {
			val = `"/tmp/tok"`
		}
		ws := editReadableMap(t, `{"requests":{"flapboard":{`+jsonString(key)+`:`+val+`}}}`)
		if _, err := ResolveReadableAllowance(ReadableAllowanceInput{
			User:          editReadableMap(t, `{"allow":{"flapboard":{"url":"http://127.0.0.1:8310","token_file":"/etc/flap/tok"}}}`),
			Workspace:     ws,
			SelectedPacks: []string{"flapboard"},
			PackSettings:  decls,
		}); err == nil || !strings.Contains(err.Error(), "only your own config can hold") {
			t.Errorf("workspace requests.flapboard.%s = %v, want user-only refusal", key, err)
		}
	}
}

func TestHTTPProxyReadableAllowanceRouteAndMethodCeilings(t *testing.T) {
	decls := []ReadablePackDeclaration{httpProxyPackDecl()}

	// Coarse "*" ceiling allows narrowed workspace requests
	plan, err := ResolveReadableAllowance(ReadableAllowanceInput{
		User:          editReadableMap(t, `{"allow":{"flapboard":{"url":"http://127.0.0.1:8310","token_file":"/etc/flap/tok","allowed_routes":["*"],"allowed_methods":["*"]}}}`),
		Workspace:     editReadableMap(t, `{"requests":{"flapboard":{"allowed_routes":["/v1/items"],"allowed_methods":["get","POST"]}}}`),
		SelectedPacks: []string{"flapboard"},
		PackSettings:  decls,
	})
	if err != nil {
		t.Fatalf("coarse ceiling failed: %v", err)
	}
	if got := plan.PackSettings["flapboard"]["allowed_routes"]; !reflect.DeepEqual(got, []string{"/v1/items"}) {
		t.Errorf("allowed_routes = %#v, want [/v1/items]", got)
	}
	if got := plan.PackSettings["flapboard"]["allowed_methods"]; !reflect.DeepEqual(got, []string{"GET", "POST"}) {
		t.Errorf("allowed_methods = %#v, want [GET POST]", got)
	}

	// Omitted (unrestricted) ceiling allows narrowed workspace requests
	plan, err = ResolveReadableAllowance(ReadableAllowanceInput{
		User:          editReadableMap(t, `{"allow":{"flapboard":{"url":"http://127.0.0.1:8310","token_file":"/etc/flap/tok"}}}`),
		Workspace:     editReadableMap(t, `{"requests":{"flapboard":{"allowed_routes":["/v1/*"],"allowed_methods":["GET"]}}}`),
		SelectedPacks: []string{"flapboard"},
		PackSettings:  decls,
	})
	if err != nil {
		t.Fatalf("unrestricted ceiling failed: %v", err)
	}
	if got := plan.PackSettings["flapboard"]["allowed_routes"]; !reflect.DeepEqual(got, []string{"/v1/*"}) {
		t.Errorf("allowed_routes = %#v, want [/v1/*]", got)
	}

	// Narrowed ceiling allows subset and refuses widening
	_, err = ResolveReadableAllowance(ReadableAllowanceInput{
		User:          editReadableMap(t, `{"allow":{"flapboard":{"url":"http://127.0.0.1:8310","token_file":"/etc/flap/tok","allowed_routes":["/v1/*"],"allowed_methods":["GET","POST"]}}}`),
		Workspace:     editReadableMap(t, `{"requests":{"flapboard":{"allowed_routes":["/v1/items"],"allowed_methods":["GET"]}}}`),
		SelectedPacks: []string{"flapboard"},
		PackSettings:  decls,
	})
	if err != nil {
		t.Fatalf("narrowed ceiling subset failed: %v", err)
	}

	if _, err := ResolveReadableAllowance(ReadableAllowanceInput{
		User:          editReadableMap(t, `{"allow":{"flapboard":{"url":"http://127.0.0.1:8310","token_file":"/etc/flap/tok","allowed_routes":["/v1/*"]}}}`),
		Workspace:     editReadableMap(t, `{"requests":{"flapboard":{"allowed_routes":["/v2/admin"]}}}`),
		SelectedPacks: []string{"flapboard"},
		PackSettings:  decls,
	}); err == nil || !strings.Contains(err.Error(), "exceeds the user-scope allowed_routes ceiling") {
		t.Errorf("widened route request = %v, want ceiling error", err)
	}

	if _, err := ResolveReadableAllowance(ReadableAllowanceInput{
		User:          editReadableMap(t, `{"allow":{"flapboard":{"url":"http://127.0.0.1:8310","token_file":"/etc/flap/tok","allowed_methods":["GET"]}}}`),
		Workspace:     editReadableMap(t, `{"requests":{"flapboard":{"allowed_methods":["DELETE"]}}}`),
		SelectedPacks: []string{"flapboard"},
		PackSettings:  decls,
	}); err == nil || !strings.Contains(err.Error(), "exceeds the user-scope allowed_methods ceiling") {
		t.Errorf("widened method request = %v, want ceiling error", err)
	}

	// Workspace request without allow.<pack> is refused
	if _, err := ResolveReadableAllowance(ReadableAllowanceInput{
		User:          editReadableMap(t, `{}`),
		Workspace:     editReadableMap(t, `{"requests":{"flapboard":{"allowed_routes":["/v1/*"]}}}`),
		SelectedPacks: []string{"flapboard"},
		PackSettings:  decls,
	}); err == nil || !strings.Contains(err.Error(), "requires allow.flapboard") {
		t.Errorf("workspace request without allow.flapboard = %v, want allow.flapboard error", err)
	}
}

func TestValidateConfigHTTPProxyRules(t *testing.T) {
	decl := httpProxyPackDecl()
	resolver := stubHTTPProxyResolver{
		known: map[string]LoopholeInfo{
			"flapboard": {
				Name:      "flapboard",
				HTTPProxy: decl.HTTPProxy,
				Settings:  decl.Settings,
			},
		},
	}

	// Valid config passes
	cfg := editReadableMap(t, `{"allow":{"flapboard":{"url":"http://[::1]:8310","token_file":"~/.config/flap/tok","allowed_routes":["/v1/*"],"allowed_methods":["GET"]}},"requests":{"flapboard":{"allowed_routes":["/v1/items"],"allowed_methods":["get"]}}}`)
	errs, _ := ValidateConfig(cfg, t.TempDir(), resolver)
	if len(errs) != 0 {
		t.Fatalf("ValidateConfig valid HTTPProxy returned errors: %v", errs)
	}

	// Non-loopback http:// in ValidateConfig fails
	badCfg := editReadableMap(t, `{"allow":{"flapboard":{"url":"http://api.example.com","token_file":"/etc/flap/tok"}}}`)
	errs, _ = ValidateConfig(badCfg, t.TempDir(), resolver)
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "https://") {
		t.Fatalf("ValidateConfig non-loopback http:// = %v, want https:// error", errs)
	}

	// Workspace requests.flapboard.url / token_file and widened routes fail in ValidateConfig
	wsBad := editReadableMap(t, `{"allow":{"flapboard":{"url":"https://api.example.com","token_file":"/etc/flap/tok","allowed_routes":["/v1/*"]}},"requests":{"flapboard":{"url":"http://127.0.0.1:9999","token_file":"/etc/evil","allowed_routes":["/v2/*"]}}}`)
	errs, _ = ValidateConfig(wsBad, t.TempDir(), resolver)
	joined := strings.Join(errs, "\n")
	for _, want := range []string{"requests.flapboard.url", "requests.flapboard.token_file", "exceeds the user-scope allowed_routes ceiling"} {
		if !strings.Contains(joined, want) {
			t.Errorf("ValidateConfig errors %q missing %q", joined, want)
		}
	}
}

func TestReadableDeclarationsForPacksIncludesHTTPProxy(t *testing.T) {
	dir := t.TempDir()
	packDir := filepath.Join(dir, "flapboard")
	lhDir := filepath.Join(packDir, "loopholes", "flapboard")
	if err := os.MkdirAll(lhDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.toml"), []byte("name = \"flapboard\"\ndescription = \"Flapboard\"\n\n[[loophole]]\nfrom = \"loopholes/flapboard\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `name = "flapboard"
transport = "loopback-tls"

[settings.url]
type = "string"
scope = "user"

[settings.token_file]
type = "string"
scope = "user"

[http_proxy]
listen = "127.0.0.1:8311"
caller_token = true
`
	if err := os.WriteFile(filepath.Join(lhDir, "loophole.toml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	loaded, problems := packload.LoadDir(packDir, "flapboard")
	if len(problems) != 0 || loaded == nil {
		t.Fatalf("LoadDir: problems=%v loaded=%v", problems, loaded)
	}
	_, settings, err := ReadableDeclarationsForPacks([]*packload.Pack{loaded})
	if err != nil {
		t.Fatalf("ReadableDeclarationsForPacks: %v", err)
	}
	if len(settings) != 1 || settings[0].HTTPProxy == nil {
		t.Fatalf("ReadableDeclarationsForPacks settings = %+v, want HTTPProxy populated", settings)
	}
	if settings[0].HTTPProxy.Listen != "127.0.0.1:8311" || !settings[0].HTTPProxy.CallerToken {
		t.Errorf("HTTPProxy = %+v", settings[0].HTTPProxy)
	}
}
