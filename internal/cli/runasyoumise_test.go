package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestRunAsYouMiseStoreForGatesOnMacRunAsYou(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(home, ".local", "share", "yolo-jail", "macos-user", ".yolo", "mise")
	if got := runAsYouMiseStoreFor(true, "macos-user", macosuser.ModeSelf, home); got != want {
		t.Errorf("run-as-you store = %q, want %q", got, want)
	}
	for name, got := range map[string]string{
		"account mode": runAsYouMiseStoreFor(true, "macos-user", macosuser.ModeAccount, home),
		"container":    runAsYouMiseStoreFor(true, "podman", macosuser.ModeSelf, home),
		"not a Mac":    runAsYouMiseStoreFor(false, "macos-user", macosuser.ModeSelf, home),
	} {
		if got != "" {
			t.Errorf("%s resolved a run-as-you store %q", name, got)
		}
	}
}

// The front doors must hand the run-as-you store to prune and stores.
func TestFrontDoorsWireTheRunAsYouMiseStore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	old := runAsYouMiseStore
	t.Cleanup(func() { runAsYouMiseStore = old })
	runAsYouMiseStore = func() string { return "/ras/mise" }
	if got := pruneOptions([]string{"prune"}).MiseStore(); got != "/ras/mise" {
		t.Errorf("pruneOptions MiseStore = %q", got)
	}
	opts, _ := storesOptions([]string{"stores"}, io.Discard)
	if got := opts.RunAsYouMiseStore(); got != "/ras/mise" {
		t.Errorf("storesOptions RunAsYouMiseStore = %q", got)
	}
}

func TestStoresOptionsNilStderrOnConfigWarning(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("YOLO_VERSION", "")
	previousMacOS := paths.IsMacOS
	paths.IsMacOS = false
	t.Cleanup(func() { paths.IsMacOS = previousMacOS })
	stubStoresDiscover(t)

	configDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{"config.toml": "", "config.jsonc": "{}"} {
		if err := os.WriteFile(filepath.Join(configDir, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var warnings bytes.Buffer
	if _, rc := storesOptions([]string{"stores"}, &warnings); rc != 0 || !strings.Contains(warnings.String(), "Warning: mise_store:") {
		t.Fatalf("rc=%d warnings=%q, want config collision warning", rc, warnings.String())
	}
	opts, rc := storesOptions([]string{"stores"}, nil)
	if rc != 0 || opts.MiseStore == nil || opts.MiseStore() != "" || !opts.MiseStoreExternal {
		t.Fatalf("nil stderr changed config-error handling: rc=%d opts=%+v", rc, opts)
	}
}
