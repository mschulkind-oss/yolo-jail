package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func TestDiagnosticConfigViewKeepsScopesPrivateRedactionAndCanonicalOperations(t *testing.T) {
	cfg := envLayerConfig(t, `{"env":{"layers":[{"set":{"ROOT":"first"},"container":{"set":{"NAME":"first"},"secrets":{"set":{"PRIVATE_NAME":"private-first"}}},"host":{"set":{"HOST":"kept"}},"for":{"podman":{"unset":["REMOVED"]}}},{"container":{"set":{"NAME":"last"},"secrets":{"set":{"PRIVATE_NAME":"private-last"}}},"for":{"podman":{"set":{"REMOVED":"restored"}}}}]}}`)
	original := jsonx.MustDumpsCompact(cfg)
	path := []configdoc.Step{{Key: "env"}, {Key: "container"}}
	view, _, projected := DiagnosticConfigView(cfg, nil, path)
	if !projected {
		t.Fatal("native view missing")
	}
	if hasScopedEnvForTest := getOr(mustMap(t, view, "env"), "layers", nil); hasScopedEnvForTest != nil {
		t.Fatal("native view mixed layers with native fields")
	}
	env, _ := envTable(view)
	container, _ := asMap(getOr(env, "container", nil))
	set, _ := asMap(getOr(container, "set", nil))
	if got, _ := set.Get("NAME"); got != "last" {
		t.Fatalf("later declaration lost: %v", got)
	}
	redacted, _ := SnapshotJSON(RedactPrivateEnvValues(view))
	if strings.Contains(redacted, "private-first") || strings.Contains(redacted, "private-last") {
		t.Fatal("native view private set could not be redacted")
	}
	for _, key := range []string{"env", "env.layers"} {
		steps := []configdoc.Step{{Key: "env"}}
		if key == "env.layers" {
			steps = append(steps, configdoc.Step{Key: "layers"})
		}
		raw, _, projected := DiagnosticConfigView(cfg, nil, steps)
		if projected || raw != cfg {
			t.Fatalf("%s was projected", key)
		}
	}
	if got := jsonx.MustDumpsCompact(cfg); got != original {
		t.Fatal("view modified original config")
	}
	h := ResolveEnvForSetup(t.TempDir(), cfg, setup.MustBuiltIn("podman-self"), nil)
	if got, _ := h.Values().Get("REMOVED"); got != "restored" || len(h.Removals()) != 0 {
		t.Fatalf("diagnostics changed removal/reassignment: %v %v", got, h.Removals())
	}
}

func TestDiagnosticConfigViewStaysSymbolicAndKeepsRepeatedFileOperations(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "inactive.env")
	if err := os.WriteFile(file, []byte("FILE_ONLY=do-not-hydrate\n"), 0600); err != nil {
		t.Fatal(err)
	}
	entry := jsonx.NewOrderedMap()
	host := jsonx.NewOrderedMap()
	host.Set("files", []any{file})
	entry.Set("host", host)
	env := jsonx.NewOrderedMap()
	env.Set("layers", []any{entry, entry, entry})
	cfg := jsonx.NewOrderedMap()
	cfg.Set("env", env)
	view, _, projected := DiagnosticConfigView(cfg, nil, []configdoc.Step{{Key: "env"}, {Key: "host"}, {Key: "files"}})
	if !projected {
		t.Fatal("missing symbolic view")
	}
	table, _ := envTable(view)
	block, _ := asMap(getOr(table, "host", nil))
	files, _ := asList(getOr(block, "files", nil))
	if len(files) != 3 {
		t.Fatalf("deduplicated file operations: %v", files)
	}
	text, _ := SnapshotJSON(view)
	if strings.Contains(text, "FILE_ONLY") || strings.Contains(text, "do-not-hydrate") {
		t.Fatal("diagnostic hydrated dotenv content")
	}
}

func TestDiagnosticConfigViewNativeAndUnsetPathsAreNotInvented(t *testing.T) {
	cfg := envLayerConfig(t, `{"env":{"container":{"set":{"VALUE":"native"}}}}`)
	path := []configdoc.Step{{Key: "env"}, {Key: "container"}, {Key: "set"}, {Key: "VALUE"}}
	view, _, projected := DiagnosticConfigView(cfg, nil, path)
	if projected || view != cfg {
		t.Fatal("already-native config was rewritten")
	}
	cfg = envLayerConfig(t, `{"env":{"layers":[{"container":{"set":{"VALUE":"native"}}}]}}`)
	view, _, projected = DiagnosticConfigView(cfg, nil, []configdoc.Step{{Key: "env"}, {Key: "guest"}})
	if !projected {
		t.Fatal("missing declaration view")
	}
	env, _ := envTable(view)
	if _, present := env.Get("guest"); present {
		t.Fatal("invented undeclared selector")
	}
}
