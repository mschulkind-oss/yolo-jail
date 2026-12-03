package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefuseHostMiseStoreOnYoloHost(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")

	// Unset: allowed.
	var buf bytes.Buffer
	if refuseHostMiseStore(&buf) {
		t.Fatalf("unset mise_store should not refuse yolo host, got %q", buf.String())
	}

	// Explicit mise_store in user config: refused with STR-D4 message.
	cfgPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`mise_store = "/mnt/nvme/yolo-mise"`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if !refuseHostMiseStore(&buf) {
		t.Fatal("explicit mise_store must refuse yolo host")
	}
	if !strings.Contains(buf.String(), "yolo host") || !strings.Contains(buf.String(), "yolo config unset --user mise_store") {
		t.Fatalf("unexpected refusal: %q", buf.String())
	}
}
