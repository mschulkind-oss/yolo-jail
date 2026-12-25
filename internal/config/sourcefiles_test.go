package config

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"testing"
)

// sha256Hex is the hash Files reports for content, computed here from the literal bytes.
func sha256Hex(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// TestSourcesFilesListsEveryFileRead pins that a loaded config names every file its load read,
// each with the hash of the bytes it read: the user config and its include, the workspace config
// and its include, the local file. A file that holds no keys is still listed, a file whose every
// value a later file replaced is still listed, and a missing include is not.
func TestSourcesFilesListsEveryFileRead(t *testing.T) {
	var nilSrc *Sources
	if got := nilSrc.Files(); got != nil {
		t.Fatalf("(*Sources)(nil).Files() = %v, want nil", got)
	}
	_, dir := sourcesHome(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	userConfig := `{"include_if_found": ["more.jsonc", "absent.jsonc"], "packages": ["a"]}`
	userMore := `{"packages": ["b"]}`
	wsConfig := `{"include_if_found": ["extra.jsonc"], "network": {"mode": "host", "bogus": 1}}`
	wsExtra := `{}`
	wsLocal := `{"network": "host"}`
	write(t, filepath.Join(dir, "config.jsonc"), userConfig)
	write(t, filepath.Join(dir, "more.jsonc"), userMore)
	ws := t.TempDir()
	write(t, filepath.Join(ws, WorkspaceConfigName), wsConfig)
	write(t, filepath.Join(ws, "extra.jsonc"), wsExtra)
	write(t, filepath.Join(ws, WorkspaceLocalConfigName), wsLocal)

	_, src, err := LoadConfigWithSources(ws, false, func(string) {})
	if err != nil {
		t.Fatalf("LoadConfigWithSources: %v", err)
	}
	want := map[string]string{
		"config.jsonc":           sha256Hex(userConfig),
		"more.jsonc":             sha256Hex(userMore),
		WorkspaceConfigName:      sha256Hex(wsConfig),
		"extra.jsonc":            sha256Hex(wsExtra),
		WorkspaceLocalConfigName: sha256Hex(wsLocal),
	}
	got := src.Files()
	if len(got) != len(want) {
		t.Fatalf("Files() = %+v, want %d files", got, len(want))
	}
	for i, f := range got {
		if i > 0 && got[i-1].Path > f.Path {
			t.Errorf("Files() is not sorted by path: %+v", got)
		}
		base := filepath.Base(f.Path)
		hash, ok := want[base]
		if !ok {
			t.Errorf("Files() lists %s, which the load did not read (or read as a missing include)", f.Path)
			continue
		}
		if f.SHA256 != hash {
			t.Errorf("%s: SHA256 = %s, want the hash of the bytes read, %s", base, f.SHA256, hash)
		}
	}
}
