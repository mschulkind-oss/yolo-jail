package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadArtifactsCLIOptionsReadsUserStorageTiers pins the wiring from the user-scope
// [storage] tier roots into the artifacts CLI (SDA-D5): the roots come from the user config.
func TestLoadArtifactsCLIOptionsReadsUserStorageTiers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cold := filepath.Join(home, "bulk", "cold")
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"),
		[]byte("[storage]\nartifacts_cold_root = \""+cold+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	t.Chdir(ws)

	opts, err := loadArtifactsCLIOptions()
	if err != nil {
		t.Fatalf("loadArtifactsCLIOptions: %v", err)
	}
	if opts.Tiers.ColdRoot != cold || opts.Tiers.FastRoot != "" {
		t.Fatalf("Tiers = %+v, want ColdRoot=%q and no FastRoot", opts.Tiers, cold)
	}
	if opts.Tiers.DefaultRoot == "" {
		t.Fatal("Tiers.DefaultRoot is empty; the default shared artifacts root must remain")
	}
}
