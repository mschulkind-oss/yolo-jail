package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func envLayerConfig(t *testing.T, text string) *jsonx.OrderedMap {
	t.Helper()
	v, err := jsonx.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return v.(*jsonx.OrderedMap)
}

// Flattening tables loses which layer owned the scope. Exercise the actual merge and
// serialized artifact, not a manually assembled resolver input.
func TestEnvLayersMergeSerializationCounterexample(t *testing.T) {
	scoped := envLayerConfig(t, `{"env":{"container":{"set":{"X":"scoped"}}}}`)
	plain := envLayerConfig(t, `{"env":{"set":{"X":"unscoped"}}}`)
	for _, tc := range []struct {
		name           string
		base, override *jsonx.OrderedMap
		want           string
	}{
		{"workspace-unscoped", scoped, plain, "unscoped"},
		{"workspace-scoped", plain, scoped, "scoped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			merged := MergeConfig(tc.base, tc.override)
			nested, _ := FilterInherit(merged, InheritNested)
			text, err := SnapshotJSON(nested)
			if err != nil {
				t.Fatal(err)
			}
			reloaded := envLayerConfig(t, text)
			h := ResolveEnvForSetup(t.TempDir(), reloaded, setup.MustBuiltIn("podman-self"), nil)
			got, _ := h.Values().Get("X")
			if got != tc.want {
				t.Fatalf("X = %v, want %s; artifact %s", got, tc.want, text)
			}
		})
	}
}

func TestEnvLayersSymbolicFilesAndOrderedRemovals(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "later.env")
	base := envLayerConfig(t, `{"env":{"container":{"set":{"X":"scoped","KEEP":"yes"},"secrets":{"set":{"PRIVATE":"old"}}}}}`)
	later := envLayerConfig(t, `{"env":{"files":["`+file+`"],"unset":["PRIVATE"],"host":{"files":["NEVER-READ.env"]}}}`)
	merged := MergeConfig(base, later)
	for _, body := range []string{"OTHER=yes\n", "X=file\n"} {
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		var warnings []string
		h := ResolveEnvForSetup(dir, merged, setup.MustBuiltIn("podman-self"), func(s string) { warnings = append(warnings, s) })
		want := "scoped"
		if strings.Contains(body, "X=") {
			want = "file"
		}
		if got, _ := h.Values().Get("X"); got != want {
			t.Fatalf("X=%v want %s", got, want)
		}
		if len(warnings) != 0 {
			t.Fatalf("inactive file read: %v", warnings)
		}
		if h.IsPrivate("PRIVATE") {
			t.Fatal("unset retained private membership")
		}
	}
	restore := envLayerConfig(t, `{"env":{"container":{"secrets":{"set":{"PRIVATE":"new"}}}}}`)
	h := ResolveEnvForSetup(dir, MergeConfig(merged, restore), setup.MustBuiltIn("podman-self"), nil)
	if !h.IsPrivate("PRIVATE") || len(h.Removals()) != 0 {
		t.Fatal("later private assignment did not cancel unset")
	}
}

func TestEnvLayersPreserveABAAndMatchOrder(t *testing.T) {
	a := envLayerConfig(t, `{"env":{"set":{"X":"A"}}}`)
	b := envLayerConfig(t, `{"env":{"set":{"X":"B"}}}`)
	merged := MergeConfig(MergeConfig(a, b), a)
	h := ResolveEnvForSetup(t.TempDir(), merged, setup.MustBuiltIn("podman-self"), nil)
	if got, _ := h.Values().Get("X"); got != "A" {
		t.Fatalf("A,B,A resolved %v", got)
	}
	env, _ := envTable(merged)
	layers, _ := asList(getOr(env, "layers", nil))
	if len(layers) != 3 {
		t.Fatalf("deduplicated ordered operations: %d", len(layers))
	}
	cfg := envLayerConfig(t, `{"env":{"set":{"X":"root"},"container":{"set":{"X":"class"}},"guest":{"set":{"X":"guest"}},"host":{"set":{"X":"host"}},"for":{"podman":{"set":{"X":"confinement"}},"new-nested":{"set":{"X":"exact"}}}}}`)
	custom := setup.Setup{Name: "new-nested", Confinement: setup.ConfinementPodman}
	for _, tc := range []struct {
		s    setup.Setup
		want string
	}{{custom, "exact"}, {setup.MustBuiltIn("podman-self"), "confinement"}, {setup.MustBuiltIn("seatbelt-self"), "guest"}, {setup.MustBuiltIn("host-self"), "host"}} {
		h := ResolveEnvForSetup(t.TempDir(), cfg, tc.s, nil)
		if got, _ := h.Values().Get("X"); got != tc.want {
			t.Fatalf("%s: %v want %s", tc.s.Name, got, tc.want)
		}
	}
	coincident := setup.Setup{Name: "podman", Confinement: setup.ConfinementPodman}
	entries := selectedEnvEntries(cfg, coincident)
	if len(entries) != 3 {
		t.Fatalf("coincident target applied twice: %d operations", len(entries))
	}
}

func TestEnvLayersNestedAndPreflightContainNoPrivateData(t *testing.T) {
	cfg := envLayerConfig(t, `{"env":{"layers":[{"secrets":{"files":["PRIVATE-FILE"],"set":{"PRIVATE-NAME":"PRIVATE-VALUE"}},"container":{"secrets":{"set":{"CLASS-PRIVATE":"CLASS-VALUE"}},"set":{"PUBLIC":"yes"}}},{"for":{"new-nested":{"secrets":{"files":["TARGET-PRIVATE-FILE"]},"set":{"X":"exact"}}}}]}}`)
	nested, _ := FilterInherit(cfg, InheritNested)
	preflight, _ := FilterInherit(cfg, InheritPreflight)
	for _, artifact := range []*jsonx.OrderedMap{nested, preflight} {
		text, err := SnapshotJSON(artifact)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, "PRIVATE") || strings.Contains(text, "CLASS-VALUE") {
			t.Fatalf("private metadata survived: %s", text)
		}
	}
	if _, present := preflight.Get("env"); present {
		t.Fatal("preflight retained env")
	}
	text, _ := SnapshotJSON(nested)
	reloaded := envLayerConfig(t, text)
	h := ResolveEnvForSetup(t.TempDir(), reloaded, setup.Setup{Name: "new-nested", Confinement: setup.ConfinementPodman}, nil)
	if _, present := h.Values().Get("X"); present {
		t.Fatal("custom selector survived without its setup definition")
	}
	if got, _ := h.Values().Get("PUBLIC"); got != "yes" {
		t.Fatal("generic class scope was lost")
	}
	redacted, _ := SnapshotJSON(RedactPrivateEnvValues(cfg))
	if strings.Contains(redacted, "PRIVATE-VALUE") || strings.Contains(redacted, "CLASS-VALUE") {
		t.Fatal("layer inline secret not redacted")
	}
	step := []configdoc.Step{{Key: "env"}, {Key: "layers"}, {IsIndex: true, Index: 0}, {Key: "container"}, {Key: "secrets"}, {Key: "set"}, {Key: "CLASS-PRIVATE"}}
	if got := RedactPrivateEnvAt(step, "CLASS-VALUE"); got != RedactedEnvValue {
		t.Fatalf("path redaction: %v", got)
	}
	original, _ := SnapshotJSON(cfg)
	if !strings.Contains(original, "PRIVATE-VALUE") {
		t.Fatal("projection mutated input")
	}
}

func TestEnvLayersRefuseMixedRecursiveAndInactiveInvalidBlocks(t *testing.T) {
	for _, text := range []string{`{"env":{"layers":[],"set":{"X":"x"}}}`, `{"env":{"layers":[{"layers":[]}]}}`, `{"env":{"host":{"set":{"X":42}}}}`, `{"env":{"for":{"host-self":{"unset":[42]}}}}`} {
		cfg := envLayerConfig(t, text)
		if firstReadableTOMLViolation(cfg, SchemaScopeBoth) == nil {
			t.Fatalf("accepted %s", text)
		}
	}
	cfg := envLayerConfig(t, `{"env":{"layers":[{"host":{"set":{"BAD-NAME":"x"}}}]}}`)
	var errors []string
	validateReadableEnvironment(cfg, &errors)
	if len(errors) == 0 || !strings.Contains(strings.Join(errors, " "), "env.layers[0].host.set.BAD-NAME") {
		t.Fatalf("inactive variable name not validated: %v", errors)
	}
}

// envDeclaredListForTest checks symbolic declaration order after the representation
// changed from flattened tables to layers. It never hydrates or deduplicates operations.
func envDeclaredListForTest(cfg *jsonx.OrderedMap, path string) (any, bool) {
	env, _ := envTable(cfg)
	if env == nil {
		return nil, false
	}
	layers := []any{env}
	if raw, present := env.Get("layers"); present {
		layers, _ = asList(raw)
	}
	var out []any
	present := false
	for _, raw := range layers {
		layer, ok := asMap(raw)
		if !ok {
			continue
		}
		keys := strings.Split(strings.TrimPrefix(path, "env."), ".")
		block := layer
		for _, key := range keys[:len(keys)-1] {
			block, _ = asMap(getOr(block, key, nil))
			if block == nil {
				break
			}
		}
		if block == nil {
			continue
		}
		field := keys[len(keys)-1]
		fields := []string{field}
		if len(keys) == 1 && (field == "sources" || field == "files") {
			fields = []string{"sources", "files"}
		}
		for _, key := range fields {
			if raw, ok := block.Get(key); ok {
				present = true
				if list, ok := asList(raw); ok {
					out = append(out, list...)
				}
			}
		}
	}
	if present && out == nil {
		out = []any{}
	}
	return out, present
}

func TestEnvLayersAnchorAndFenceEveryInactiveScope(t *testing.T) {
	for _, prefix := range []string{"env.host", "env.guest", "env.container", "env.for.podman", "env.for.lab", "env.layers[0].host"} {
		t.Run(prefix, func(t *testing.T) {
			f := newEnvScopeFixture(t)
			write(t, filepath.Join(f.home, ".config", "yolo-jail", "config.toml"), "[setups.lab]\nconfinement = 'podman'\nrun_as = 'self'\n")
			body := "[" + prefix + "]\nfiles = ['../escape.env']\n"
			if strings.HasPrefix(prefix, "env.layers") {
				body = "[[env.layers]]\n[env.layers.host]\nfiles = ['../escape.env']\n"
			}
			write(t, filepath.Join(f.ws, "yolo-jail.toml"), body)
			cfg, err := LoadConfig(f.ws, true, nil)
			if err != nil {
				t.Fatal(err)
			}
			errors, _ := ValidateConfig(cfg, f.ws, nil)
			if len(envScopeRefusals(errors)) != 1 {
				t.Fatalf("inactive scope escaped fence: %v", errors)
			}
			env, _ := envTable(cfg)
			found := false
			for _, block := range envBlocks(env, "env", nil) {
				for _, raw := range getListOrNilFalsy(block.table, "files") {
					if path, ok := asStr(raw); ok && path == filepath.Join(f.ws, "../escape.env") {
						found = true
					}
				}
			}
			if !found {
				t.Fatal("inactive path not anchored beside its declaring file")
			}
		})
	}
}

func TestEnvLayersRawGrammarRoundTripAndCustomTarget(t *testing.T) {
	f := newEnvScopeFixture(t)
	write(t, filepath.Join(f.home, ".config", "yolo-jail", "config.toml"), "[setups.lab]\nconfinement = 'podman'\nrun_as = 'self'\n")
	write(t, filepath.Join(f.ws, "yolo-jail.toml"), "[[env.layers]]\n[env.layers.container.set]\nX = 'first'\n[[env.layers]]\n[env.layers.for.lab.set]\nX = 'exact'\n")
	cfg, err := LoadConfig(f.ws, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	errors, _ := ValidateConfig(cfg, f.ws, nil)
	for _, e := range errors {
		if strings.Contains(e, "config.env") {
			t.Fatalf("valid raw layer/custom reference refused: %s", e)
		}
	}
	nested, _ := FilterInherit(cfg, InheritNested)
	text, _, _, err := RenderFilteredForDelivery(nested, nil, InheritNested, "test")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "yolo-jail.toml"), text)
	reloaded, err := LoadReadableWorkspaceConfig(dir, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := ResolveEnvForSetup(dir, reloaded, setup.Setup{Name: "lab", Confinement: setup.ConfinementPodman}, nil)
	if got, _ := h.Values().Get("X"); got != "first" {
		t.Fatalf("nested projection must retain class scope and drop custom selector: %v", got)
	}
}

func TestEnvLayersScopedResetAndDiagnosticSites(t *testing.T) {
	f := newEnvScopeFixture(t)
	write(t, filepath.Join(f.ws, "outer.env"), "OLD=old\n")
	write(t, filepath.Join(f.ws, "new.env"), "NEW=new\n")
	write(t, filepath.Join(f.ws, "yolo-jail.toml"), "include_if_found = ['included.toml']\n[env.container]\nfiles = ['outer.env']\n[env.host]\nfiles = ['inactive.env']\n")
	write(t, filepath.Join(f.ws, "included.toml"), "[env.container]\nfiles = []\nset = { INLINE = 'value' }\n")
	cfg, err := LoadReadableWorkspaceConfig(f.ws, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := ResolveEnvForSetup(f.ws, cfg, setup.MustBuiltIn("podman-self"), nil)
	if _, present := h.Values().Get("OLD"); present {
		t.Fatal("same-scope empty list failed to reset earlier scoped files")
	}
	if value, _ := h.Values().Get("INLINE"); value != "value" {
		t.Fatal("reset erased later inline assignment")
	}
	write(t, filepath.Join(f.ws, "yolo-jail.toml"), "[env.container.secrets.set]\nPRIVATE = 'never-print'\n[env.host]\nfiles = ['inactive.env']\n")
	site := EnvSiteOf(f.ws, false, setup.MustBuiltIn("podman-self"))("PRIVATE", true)
	if site.Scope != EnvScopeProject || site.Place.Key != "env.container.secrets.set" {
		t.Fatalf("active scoped site lost: %+v", site)
	}
}

func TestNestedEnvProjectionReloadValidatesWithoutCustomSetups(t *testing.T) {
	for _, layered := range []bool{false, true} {
		t.Run(fmt.Sprintf("layers=%v", layered), func(t *testing.T) {
			f := newEnvScopeFixture(t)
			native := `{"container":{"set":{"CLASS":"kept"}},"guest":{"set":{"GUEST":"kept"}},"host":{"set":{"HOST":"kept"}},"for":{"podman":{"set":{"CONFINEMENT":"kept"}},"podman-self":{"set":{"BUILTIN":"kept"}},"lab":{"set":{"CUSTOM":"drop"},"secrets":{"files":["PRIVATE-FILE"],"set":{"PRIVATE_NAME":"PRIVATE-VALUE"}}}},"secrets":{"set":{"OTHER_PRIVATE":"PRIVATE-VALUE"}}}`
			env := native
			if layered {
				env = `{"layers":[` + native + `]}`
			}
			cfg := envLayerConfig(t, `{"setups":{"lab":{"confinement":"podman","run_as":"self"}},"env":`+env+`}`)
			write(t, filepath.Join(f.home, ".config", "yolo-jail", "config.toml"), "[setups.lab]\nconfinement = 'podman'\nrun_as = 'self'\n")
			var outerErrors []string
			validateReadableEnvironment(cfg, &outerErrors)
			if len(outerErrors) != 0 {
				t.Fatalf("outer config invalid: %v", outerErrors)
			}
			nested, _ := FilterInherit(cfg, InheritNested)
			text, _, _, err := RenderFilteredForDelivery(nested, nil, InheritNested, "test")
			if err != nil {
				t.Fatal(err)
			}
			innerHome := t.TempDir()
			t.Setenv("HOME", innerHome)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(innerHome, ".config"))
			write(t, filepath.Join(innerHome, ".config", "yolo-jail", "config.toml"), text)
			innerWorkspace := t.TempDir()
			reloaded, err := LoadConfig(innerWorkspace, true, nil)
			if err != nil {
				t.Fatal(err)
			}
			errors, _ := ValidateConfig(reloaded, innerWorkspace, nil)
			if len(errors) != 0 {
				t.Fatalf("projected serialized config cannot validate: %v", errors)
			}
			snapshot, _ := SnapshotJSON(nested)
			for _, forbidden := range []string{"CUSTOM", "lab", "PRIVATE"} {
				if strings.Contains(snapshot, forbidden) {
					t.Fatalf("non-inheritable declaration %q survived: %s", forbidden, snapshot)
				}
			}
			if _, present := nested.Get("setups"); present {
				t.Fatal("setup capability inherited")
			}
			h := ResolveEnvForSetup(innerWorkspace, reloaded, setup.MustBuiltIn("podman-self"), nil)
			for _, name := range []string{"CLASS", "CONFINEMENT", "BUILTIN"} {
				if got, _ := h.Values().Get(name); got != "kept" {
					t.Fatalf("generic/built-in scope %s lost: %v", name, got)
				}
			}
			preflight, _ := FilterInherit(cfg, InheritPreflight)
			if _, present := preflight.Get("env"); present {
				t.Fatal("preflight retained env")
			}
		})
	}
}
