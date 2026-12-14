package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestConfigWhyNativeScopedEnvPathsKeepValuesOriginsAndRedaction(t *testing.T) {
	fx := newNamedVerbFixture(t, "[env.container]\nfiles = []\n[env.container.set]\nMODE = 'workspace'\n[env.container.secrets.set]\nPRIVATE_NAME = 'workspace-private-probe'\n", "[env.container]\nfiles = ['~/user.env']\n[env.container.set]\nMODE = 'user'\n[env.container.secrets.set]\nPRIVATE_NAME = 'user-private-probe'\n[env.for.podman.set]\nTARGET = 'technology'\n")
	for _, tc := range []struct{ key, want, origin string }{
		{"env.container.files", `env.container.files = ["~/user.env"]`, fx.project + ":2"},
		{"env.container.files[0]", `env.container.files[0] = "~/user.env"`, "~/.config/yolo-jail/config.d/work.toml:2"},
		{"env.container.set.MODE", `env.container.set.MODE = "workspace"`, fx.project + ":4"},
		{"env.for.podman.set.TARGET", `env.for.podman.set.TARGET = "technology"`, "~/.config/yolo-jail/config.d/work.toml:8"},
		{"env.container.secrets.set.PRIVATE_NAME", `env.container.secrets.set.PRIVATE_NAME = "<redacted>"`, fx.project + ":6"},
		{"env.layers[0].container.files", `env.layers[0].container.files = ["~/user.env"]`, "~/.config/yolo-jail/config.d/work.toml:2"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			rc, out, errs := captureStd(t, func() int { return registry["config"]([]string{"config", "why", tc.key}) })
			if rc != 0 || !strings.Contains(out, tc.want) || !strings.Contains(out, "set in  "+tc.origin) {
				t.Fatalf("rc=%d output=%s stderr=%s", rc, out, errs)
			}
			if strings.Contains(out+errs, "private-probe") || strings.Contains(errs, "dotenv") {
				t.Fatalf("diagnostic leaked/read file: %s %s", out, errs)
			}
			if strings.HasPrefix(tc.key, "env.layers") {
				if strings.Contains(out, "symbolic env declaration view") {
					t.Fatal("canonical lookup was projected")
				}
			} else if !strings.Contains(out, "symbolic env declaration view") {
				t.Fatal("native declaration projection not disclosed")
			}
		})
	}
	for _, key := range []string{"env", "env.container", "env.container.secrets", "env.container.secrets.set", "env.layers", "env.layers[0].container.secrets.set.PRIVATE_NAME"} {
		rc, out, errs := captureStd(t, func() int { return registry["config"]([]string{"config", "why", key}) })
		if rc != 0 || strings.Contains(out+errs, "private-probe") || !strings.Contains(out, "<redacted>") {
			t.Fatalf("%s unsafe/missing redaction rc=%d: %s %s", key, rc, out, errs)
		}
	}
}

func TestConfigWhyNativeEnvResetKeepsRemovedListOrigins(t *testing.T) {
	fx := newNamedVerbFixture(t, "[env.container]\nfiles = ['old.env']\n", "")
	local := filepath.Join(fx.workspace, config.WorkspaceLocalTOMLConfigName)
	if err := os.WriteFile(local, []byte("[env.container]\nfiles = []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rc, out, errs := captureStd(t, func() int { return registry["config"]([]string{"config", "why", "env.container.files"}) })
	for _, want := range []string{"env.container.files = []", "set in  " + local + ":2", "under it, also set in  " + fx.project + ":2", "[] resets the list from"} {
		if rc != 0 || !strings.Contains(out, want) {
			t.Fatalf("reset missing %q rc=%d: %s %s", want, rc, out, errs)
		}
	}
	rc, out, errs = captureStd(t, func() int { return registry["config"]([]string{"config", "why", "env.container.files[0]"}) })
	if rc != 0 || !strings.Contains(out, "is not set") || strings.Contains(out, `= "old.env"`) {
		t.Fatalf("removed index resurrected: %s %s", out, errs)
	}
}

func TestConfigWhyValueGetsSymbolicNativeAndActualCanonicalEnvPaths(t *testing.T) {
	fx := newNamedVerbFixture(t, "", "")
	body := "[[env.layers]]\n[env.layers.host]\nfiles = ['~/unread.env']\nunset = ['VALUE']\nset = { VALUE = 'before' }\n[[env.layers]]\n[env.layers.host.set]\nVALUE = 'after'\n[[env.layers]]\n[env.layers.host]\nfiles = ['~/unread.env']\n"
	if err := os.WriteFile(fx.userConfig, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, src, err := config.LoadReadableConfigWithSources(fx.workspace, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := jsonx.MustDumpsCompact(cfg)
	for _, tc := range []struct{ path, want string }{
		{"env.host.files", `["~/unread.env", "~/unread.env"]`},
		{"env.host.unset", `["VALUE"]`},
		{"env.host.set.VALUE", `"after"`},
		{"env.layers[0].host.set.VALUE", `"before"`},
		{"env.layers[1].host.set.VALUE", `"after"`},
	} {
		steps, err := parseConfigEditKey(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		value, present := configWhyValue(cfg, steps)
		if !present || configWhyRenderForPath(value, steps) != tc.want {
			t.Fatalf("get %s = %v present=%v", tc.path, value, present)
		}
		rc, out, errs := captureStd(t, func() int { return registry["config"]([]string{"config", "why", tc.path}) })
		if rc != 0 || !strings.Contains(out, tc.path+" = "+tc.want) || strings.Contains(errs, "dotenv") {
			t.Fatalf("why %s: %s %s", tc.path, out, errs)
		}
	}
	if after := jsonx.MustDumpsCompact(cfg); after != before {
		t.Fatal("diagnostic getter mutated canonical config")
	}
	view, viewSources, projected := config.DiagnosticConfigView(cfg, src, []configdoc.Step{{Key: "env"}, {Key: "host"}, {Key: "files"}})
	if !projected || view == cfg || viewSources == src {
		t.Fatal("declaration view did not isolate its projection")
	}
	if len(src.Locations("config.env.layers[0].host.files")) == 0 {
		t.Fatal("projection mutated canonical origins")
	}
}
