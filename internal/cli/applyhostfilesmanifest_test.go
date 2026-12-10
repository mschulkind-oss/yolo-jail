package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
)

// Regression test: applyHostSurveyed must load and save hostskills.Manifest at most once across
// its pack render loop rather than loading and saving per pack.
func TestApplyHostSurveyedLoadsAndSavesFilesManifestOnceAcrossMultiplePacks(t *testing.T) {
	rawHome := t.TempDir()
	home, err := filepath.EvalSymlinks(rawHome)
	if err != nil {
		home = rawHome
	}
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")

	packNames := []string{"files-alpha", "files-beta", "files-gamma"}
	var packRefs []string
	for _, name := range packNames {
		pdir := filepath.Join(home, "local-packs", name)
		if err := os.MkdirAll(filepath.Join(pdir, "tree"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pdir, "tree", "note.txt"), []byte("payload-"+name), 0o644); err != nil {
			t.Fatal(err)
		}
		manifest := "name = \"" + name + "\"\n\n[[files]]\nfrom = \"tree\"\ninto = \".test-files/" + name + "\"\n"
		if err := os.WriteFile(filepath.Join(pdir, "pack.toml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		packRefs = append(packRefs, pdir)
	}

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgBytes, err := json.Marshal(map[string]any{
		"host_management": "own",
		"packs":           packRefs,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), cfgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	origLoad := loadHostFilesManifest
	origSave := saveHostFilesManifest
	var loads, saves int
	loadHostFilesManifest = func(path string) (*hostskills.Manifest, error) {
		loads++
		return origLoad(path)
	}
	saveHostFilesManifest = func(m *hostskills.Manifest, path string) error {
		saves++
		return origSave(m, path)
	}
	t.Cleanup(func() {
		loadHostFilesManifest = origLoad
		saveHostFilesManifest = origSave
	})

	t.Run("observe loads once and saves zero times", func(t *testing.T) {
		loads, saves = 0, 0
		var out, errw bytes.Buffer
		if rc := applyHostSurveyed(&out, &errw, false, false, nil, &hostApplySurvey{}); rc != 0 {
			t.Fatalf("rc = %d\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errw.String())
		}
		if loads != 1 {
			t.Errorf("manifest loads = %d, want 1 across %d packs", loads, len(packNames))
		}
		if saves != 0 {
			t.Errorf("manifest saves = %d, want 0 in observe mode", saves)
		}
	})

	t.Run("write loads once and saves once across all packs", func(t *testing.T) {
		loads, saves = 0, 0
		var out, errw bytes.Buffer
		if rc := applyHostSurveyed(&out, &errw, false, true, strings.NewReader("y\n"), &hostApplySurvey{}); rc != 0 {
			t.Fatalf("rc = %d\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errw.String())
		}
		if loads != 1 {
			t.Errorf("manifest loads = %d, want 1 across %d packs", loads, len(packNames))
		}
		if saves != 1 {
			t.Errorf("manifest saves = %d, want 1 across %d packs", saves, len(packNames))
		}
		man, err := hostskills.LoadManifest(hostSkillsManifestPath())
		if err != nil {
			t.Fatalf("LoadManifest: %v", err)
		}
		for _, name := range packNames {
			dest := filepath.Join(home, ".test-files", name, "note.txt")
			got, err := os.ReadFile(dest)
			if err != nil {
				t.Fatalf("missing rendered file for %s: %v", name, err)
			}
			if string(got) != "payload-"+name {
				t.Errorf("%s content = %q, want %q", name, got, "payload-"+name)
			}
			if !man.OwnedBy(dest, name) {
				t.Errorf("manifest does not record %s as owner of %s", name, dest)
			}
		}
	})

	t.Run("repeated write still loads once and saves once", func(t *testing.T) {
		loads, saves = 0, 0
		var out, errw bytes.Buffer
		if rc := applyHostSurveyed(&out, &errw, false, true, strings.NewReader("y\n"), &hostApplySurvey{}); rc != 0 {
			t.Fatalf("rc = %d\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errw.String())
		}
		if loads != 1 {
			t.Errorf("manifest loads = %d, want 1", loads)
		}
		if saves != 1 {
			t.Errorf("manifest saves = %d, want 1", saves)
		}
	})
}
