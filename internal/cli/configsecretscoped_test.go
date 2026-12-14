package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func TestHostEnvScopedUnsecretAdviceActuallyMovesInlineValue(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"native", "[env.host.secrets.set]\nREPAIR16_UNUSED = 'private-probe-value'\n[env.container]\nfiles = ['inactive.env']\n"},
		{"layered", "[[env.layers]]\n[env.layers.host.secrets.set]\nREPAIR16_UNUSED = 'private-probe-value'\n[[env.layers]]\n[env.layers.container]\nfiles = ['inactive.env']\n"},
		{"inline-layered", "env = { layers = [{ host = { secrets = { set = { REPAIR16_UNUSED = 'private-probe-value' } } } }, { container = { files = ['inactive.env'] } }] }\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := secretFixture(t, tc.body)
			t.Setenv("YOLO_SETUP", "")
			// An inactive file setting the same name must not participate in a move's
			// declaration lookup or make its advice ambiguous.
			if err := os.WriteFile(filepath.Join(filepath.Dir(user.Path), "inactive.env"), []byte("REPAIR16_UNUSED=inactive-probe-value\n"), 0600); err != nil {
				t.Fatal(err)
			}
			var out, errw bytes.Buffer
			if rc := hostMain([]string{"env", "--agent", "bash", "--format", "json"}, &out, &errw, false, nil); rc != 0 {
				t.Fatalf("host env rc=%d: %s", rc, errw.String())
			}
			if !strings.Contains(errw.String(), "yolo config unsecret REPAIR16_UNUSED --user") {
				t.Fatalf("missing scoped remedy: %s", errw.String())
			}
			if strings.Contains(out.String()+errw.String(), "probe-value") {
				t.Fatal("diagnostic leaked private value")
			}
			for _, verb := range []string{"unsecret", "secret"} {
				out.Reset()
				errw.Reset()
				if rc := configRunW([]string{verb, "REPAIR16_UNUSED", "--user"}, &out, &errw); rc != 0 {
					t.Fatalf("printed remedy/reverse %s failed rc=%d: %s", verb, rc, errw.String())
				}
				if strings.Contains(out.String()+errw.String(), "probe-value") {
					t.Fatalf("move leaked value: %s %s", out.String(), errw.String())
				}
				data, err := os.ReadFile(user.Path)
				if err != nil {
					t.Fatal(err)
				}
				doc, err := configdoc.Parse(data, configdoc.TOML)
				if err != nil {
					t.Fatal(err)
				}
				h := config.ResolveEnvForSetup(t.TempDir(), doc.Values, setup.MustBuiltIn("host-self"), nil)
				if got, _ := h.Values().Get("REPAIR16_UNUSED"); got != "private-probe-value" {
					t.Fatalf("value changed after %s: %v", verb, got)
				}
				if h.IsPrivate("REPAIR16_UNUSED") != (verb == "secret") {
					t.Fatalf("wrong membership after %s", verb)
				}
				other := config.ResolveEnvForSetup(t.TempDir(), doc.Values, setup.MustBuiltIn("podman-self"), nil)
				if _, present := other.Values().Get("REPAIR16_UNUSED"); present {
					t.Fatalf("%s widened host scope", verb)
				}
			}
		})
	}
}

func TestConfigScopedLayeredDropKeepsTheOtherSet(t *testing.T) {
	for _, verb := range []string{"secret", "unsecret"} {
		t.Run(verb, func(t *testing.T) {
			user := secretFixture(t, "[[env.layers]]\n[env.layers.host.set]\nREPAIR16_UNUSED = 'public-probe'\n[[env.layers]]\n[env.layers.host.secrets.set]\nREPAIR16_UNUSED = 'private-probe'\n")
			var out, errw bytes.Buffer
			if rc := configRunW([]string{verb, "REPAIR16_UNUSED", "--drop", "--user"}, &out, &errw); rc != 0 {
				t.Fatalf("drop %s rc=%d: %s", verb, rc, errw.String())
			}
			if strings.Contains(out.String()+errw.String(), "-probe") {
				t.Fatal("drop printed a value")
			}
			data, _ := os.ReadFile(user.Path)
			doc, err := configdoc.Parse(data, configdoc.TOML)
			if err != nil {
				t.Fatal(err)
			}
			h := config.ResolveEnvForSetup(t.TempDir(), doc.Values, setup.MustBuiltIn("host-self"), nil)
			if len(h.BothSets()) != 0 {
				t.Fatal("drop left both copies")
			}
			want := "public-probe"
			if verb == "secret" {
				want = "private-probe"
			}
			if got, _ := h.Values().Get("REPAIR16_UNUSED"); got != want {
				t.Fatalf("kept %v want %s", got, want)
			}
		})
	}
}

func TestConfigSecretScopedInlineSourcesPreservesLayerAndTarget(t *testing.T) {
	user := secretFixture(t, "[[env.layers]]\n[env.layers.set]\nKEEP = 'first'\n[[env.layers]]\n[env.layers.for.podman]\nsources = [{ set = { REPAIR16_UNUSED = 'source-probe', KEEP = 'later' } }]\n")
	var out, errw bytes.Buffer
	if rc := configRunW([]string{"secret", "REPAIR16_UNUSED", "--user"}, &out, &errw); rc != 0 {
		t.Fatalf("secret scoped source rc=%d: %s", rc, errw.String())
	}
	if strings.Contains(out.String()+errw.String(), "source-probe") {
		t.Fatal("move printed value")
	}
	data, _ := os.ReadFile(user.Path)
	doc, err := configdoc.Parse(data, configdoc.TOML)
	if err != nil {
		t.Fatal(err)
	}
	h := config.ResolveEnvForSetup(t.TempDir(), doc.Values, setup.MustBuiltIn("podman-self"), nil)
	if got, _ := h.Values().Get("REPAIR16_UNUSED"); got != "source-probe" || !h.IsPrivate("REPAIR16_UNUSED") {
		t.Fatalf("scoped source not moved: %v", got)
	}
	if got, _ := h.Values().Get("KEEP"); got != "later" {
		t.Fatal("unrelated source assignment changed")
	}
	other := config.ResolveEnvForSetup(t.TempDir(), doc.Values, setup.MustBuiltIn("host-self"), nil)
	if _, present := other.Values().Get("REPAIR16_UNUSED"); present {
		t.Fatal("move broadened confinement target")
	}
}
