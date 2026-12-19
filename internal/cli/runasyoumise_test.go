package cli

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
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
