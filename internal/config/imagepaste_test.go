package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// image_paste is user-scope only and defaults to true (docs/reference/image-paste.md#the-chord-and-the-bracketed-paste-gate, PA-D16).
func TestImagePasteReadsUserConfigOnlyAndDefaultsTrue(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	userCfgPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	if !ImagePaste() {
		t.Error("ImagePaste with no user config = false, want true")
	}
	write(t, userCfgPath, "image_paste = false\n")
	if ImagePaste() {
		t.Error("ImagePaste with user config false = true, want false")
	}
	write(t, userCfgPath, "image_paste = true\n")
	if !ImagePaste() {
		t.Error("ImagePaste with user config true = false, want true")
	}
	// A workspace config must not re-enable image_paste when user config disabled it.
	write(t, userCfgPath, "image_paste = false\n")
	ws := t.TempDir()
	t.Chdir(ws)
	write(t, filepath.Join(ws, "yolo-jail.toml"), "image_paste = true\n")
	if ImagePaste() {
		t.Fatal("a WORKSPACE config re-enabled image_paste: a repository could turn host key interception back on")
	}
}

func TestValidateImagePasteRefusesWorkspaceScopeAndBadType(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	ws := t.TempDir()
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"image_paste": true}`)
	errs, _ := ValidateConfig(decode(t, `{"image_paste": true}`), ws, nil)
	joined := strings.Join(errs, "\n")
	for _, want := range []string{"config.image_paste: only your own config can set", "yolo config set image_paste", "config.toml"} {
		if !strings.Contains(joined, want) {
			t.Errorf("ValidateConfig errors = %q, want %q", joined, want)
		}
	}

	var typeErrs []string
	validateImagePaste(decode(t, `{"image_paste": "no"}`), t.TempDir(), &typeErrs)
	if len(typeErrs) != 1 || !strings.Contains(typeErrs[0], "expected true or false") {
		t.Errorf("non-bool image_paste errors = %v, want expected true or false", typeErrs)
	}
	if _, known := knownTopLevelConfigKeys["image_paste"]; !known {
		t.Error("image_paste is not in knownTopLevelConfigKeys")
	}
}
