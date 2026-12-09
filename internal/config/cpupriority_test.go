package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestCPUPrioritySchemaRegistration(t *testing.T) {
	if _, ok := knownResourcesKeys["cpu_priority"]; !ok {
		t.Fatal("knownResourcesKeys does not include cpu_priority")
	}

	var foundLegacy bool
	for _, k := range SchemaKeys() {
		if k.Path == "resources.cpu_priority" {
			foundLegacy = true
			if k.Scope != SchemaScopeUserOnly {
				t.Errorf("SchemaKeys[resources.cpu_priority].Scope = %v, want SchemaScopeUserOnly", k.Scope)
			}
			if k.Type != SchemaTypeString {
				t.Errorf("SchemaKeys[resources.cpu_priority].Type = %v, want SchemaTypeString", k.Type)
			}
		}
	}
	if !foundLegacy {
		t.Fatal("SchemaKeys does not include resources.cpu_priority")
	}

	var foundReadable bool
	for _, k := range ReadableSchemaKeys() {
		if k.Path == "machine.resources.cpu_priority" {
			foundReadable = true
			if k.Scope != SchemaScopeUserOnly {
				t.Errorf("ReadableSchemaKeys[machine.resources.cpu_priority].Scope = %v, want SchemaScopeUserOnly", k.Scope)
			}
			if k.Type != SchemaTypeString {
				t.Errorf("ReadableSchemaKeys[machine.resources.cpu_priority].Type = %v, want SchemaTypeString", k.Type)
			}
		}
	}
	if !foundReadable {
		t.Fatal("ReadableSchemaKeys does not include machine.resources.cpu_priority")
	}
}

func TestCPUPriorityValidationAndDefault(t *testing.T) {
	if got := ResourcesCPUPriority(decode(t, `{}`)); got != CPUPriorityIdle {
		t.Fatalf("unset cpu_priority = %q, want %q", got, CPUPriorityIdle)
	}
	if got := ResourcesCPUPriority(decode(t, `{"resources": {"cpu_priority": null}}`)); got != CPUPriorityIdle {
		t.Fatalf("null cpu_priority = %q, want %q", got, CPUPriorityIdle)
	}
	if got := ResourcesCPUPriority(decode(t, `{"resources": {"cpu_priority": "normal"}}`)); got != CPUPriorityNormal {
		t.Fatalf("normal cpu_priority = %q, want %q", got, CPUPriorityNormal)
	}

	for _, body := range []string{`"idle"`, `"normal"`, `null`} {
		errs, _ := ValidateConfig(decode(t, `{"resources": {"memory": "8g", "cpu_priority": `+body+`}}`), t.TempDir(), nil)
		if len(errs) > 0 {
			t.Errorf("resources.cpu_priority = %s refused: %v", body, errs)
		}
	}

	for _, body := range []string{`""`, `"Idle"`, `"low"`, `"high"`, `true`, `false`, `1`, `0`, `[]`, `{}`} {
		errs, _ := ValidateConfig(decode(t, `{"resources": {"cpu_priority": `+body+`}}`), t.TempDir(), nil)
		joined := strings.Join(errs, "\n")
		if len(errs) == 0 || !strings.Contains(joined, `"idle"`) || !strings.Contains(joined, `"normal"`) {
			t.Errorf("resources.cpu_priority = %s: errs = %v, want refusal naming both \"idle\" and \"normal\"", body, errs)
		}
	}
}

func TestCPUPriorityWorkspaceRefusedBeforeMerge(t *testing.T) {
	setupUser := func(t *testing.T) string {
		t.Helper()
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
		userDir := filepath.Join(home, ".config", "yolo-jail")
		if err := os.MkdirAll(userDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(userDir, paths.UserConfigTOMLName), []byte("[machine.resources]\ncpu_priority = \"idle\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return home
	}

	cases := []struct {
		name     string
		files    map[string]string
		wantFile string
	}{
		{
			name: "workspace TOML",
			files: map[string]string{
				paths.WorkspaceConfigTOMLName: "[machine.resources]\ncpu_priority = \"normal\"\n",
			},
			wantFile: paths.WorkspaceConfigTOMLName,
		},
		{
			name: "workspace legacy JSONC",
			files: map[string]string{
				WorkspaceConfigName: `{"resources": {"cpu_priority": "normal"}}`,
			},
			wantFile: WorkspaceConfigName,
		},
		{
			name: "included workspace TOML fragment",
			files: map[string]string{
				paths.WorkspaceConfigTOMLName: "include_if_found = [\"parts/cpu.toml\"]\n",
				"parts/cpu.toml":              "[machine.resources]\ncpu_priority = \"normal\"\n",
			},
			wantFile: "parts/cpu.toml",
		},
		{
			name: "included workspace JSONC fragment",
			files: map[string]string{
				WorkspaceConfigName: `{"include_if_found": ["parts/cpu.jsonc"]}`,
				"parts/cpu.jsonc":   `{"resources": {"cpu_priority": "normal"}}`,
			},
			wantFile: "parts/cpu.jsonc",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupUser(t)
			ws := t.TempDir()
			for rel, content := range tc.files {
				full := filepath.Join(ws, rel)
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			_, _, err := LoadConfigWithSources(ws, true, nil)
			if err == nil {
				t.Fatalf("LoadConfigWithSources succeeded, want workspace refusal")
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.wantFile) {
				t.Errorf("error %q does not name workspace file %q", msg, tc.wantFile)
			}
			if !strings.Contains(msg, "yolo config set machine.resources.cpu_priority normal --user") {
				t.Errorf("error %q does not name `yolo config set machine.resources.cpu_priority normal --user`", msg)
			}
		})
	}
}
