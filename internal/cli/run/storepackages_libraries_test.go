package run

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestStorePackagesLibraryEvalRequest(t *testing.T) {
	t.Setenv("YOLO_EXTRA_PACKAGES", `["wrong-ambient-package"]`)
	specs := []any{"zbar", "gtk4.dev", map[string]any{"name": "openssl", "outputs": []any{"dev", "out"}}}
	argv, env, err := packageLibrariesEvalRequest("", specs, "aarch64-darwin")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(argv, " ")
	for _, flag := range []string{"eval", "--read-only", "--offline", "--no-write-lock-file", "--impure", "--json", ".#packageLibraryDiagnostics.aarch64-darwin"} {
		if !strings.Contains(joined, flag) {
			t.Errorf("missing %s in %v", flag, argv)
		}
	}
	for _, arg := range argv {
		if arg == "build" || arg == "--out-link" {
			t.Fatalf("evaluation would mutate store: %v", argv)
		}
	}
	count := 0
	for _, entry := range env {
		if strings.HasPrefix(entry, "YOLO_EXTRA_PACKAGES=") {
			count++
			var got []any
			if err := json.Unmarshal([]byte(strings.TrimPrefix(entry, "YOLO_EXTRA_PACKAGES=")), &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, specs) {
				t.Errorf("specs changed: %s", entry)
			}
		}
	}
	if count != 1 {
		t.Fatalf("package environment count = %d", count)
	}
}

func TestStorePackagesLibraryResolver(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tc := range []struct {
		name, body string
		wantError  bool
	}{
		{"selected output", `printf '%s' '{"farm_path":"/nix/store/farm","outputs":[{"package":"gtk4.dev","store_path":"/nix/store/gtk-dev"}]}'`, false},
		{"evaluation error", `echo 'resolution failed' >&2; exit 1`, true},
		{"malformed response", `printf '%s' 'not json'`, true},
		{"invalid farm", `printf '%s' '{"farm_path":"relative"}'`, true},
		{"invalid output", `printf '%s' '{"farm_path":"/nix/store/farm","outputs":[{"package":"foo","store_path":"relative"}]}'`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := "#!/bin/sh\ncase \"$*\" in *--read-only*--offline*--no-write-lock-file*) ;; *) exit 9;; esac\n" + tc.body + "\n"
			if err := os.WriteFile(filepath.Join(root, "nix"), []byte(script), 0755); err != nil {
				t.Fatal(err)
			}
			result, err := ResolvePackageLibraries(root, []any{"gtk4.dev"})
			if (err != nil) != tc.wantError {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if !tc.wantError && (len(result.Outputs) != 1 || result.Outputs[0].Package != "gtk4.dev" || result.Outputs[0].StorePath != "/nix/store/gtk-dev") {
				t.Fatalf("selected output changed: %+v", result)
			}
		})
	}
}
