package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestAnUnparseablePackManifestDoesNotWithdrawBrokerPolicy(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "flapboard")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte("name = \"flapboard\"\n[[loophole\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	cdir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cdir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := "packs = ['git', 'github', 'src/flapboard']\n[pack_sources]\nsrc = '" + root + "'\n\n[allow.git]\nalways = ['fetch']\non_request = ['push']\n"
	if err := os.WriteFile(filepath.Join(cdir, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(packload.ReleaseEmbedded)
	kinds, _, notes, err := BrokeredGrantKindsWithNotes("git")
	if err != nil || !slices.Contains(kinds, "branch") || len(notes) != 1 {
		t.Fatalf("kinds=%v notes=%q err=%v", kinds, notes, err)
	}
	t.Log(notes)
	if _, c := UserScopeSelectedPacks(); c {
		t.Fatal("strict complete")
	}
}
