package ghbroker

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A standing kind withheld because the user config cannot be read is recorded in the
// workspace's history with the exact error (BSR-D3). It fails if repoAllowsKind stops recording.
func TestRepoAllowsKindRecordsTheWithheldAuthorityCause(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, paths.UserConfigTOMLName), []byte("this is [not toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	b := &Broker{workspace: ws}
	if b.repoAllowsKind("o/r", GrantRuns) {
		t.Fatal("an unreadable user config allowed a kind")
	}
	res, err := jailhistory.Read(ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range res.Events {
		if ev.Kind == jailhistory.KindCallRefused && ev.Source == Source && strings.Contains(ev.Reason, "allow.gh") && ev.Reason != "" {
			return
		}
	}
	t.Fatalf("withheld authority not recorded: %+v", res.Events)
}

// A fallback note (the pre-edit config answered) reaches history too, not only a hard error.
// It fails if repoAllowsKind goes back to a reader that drops the notes.
func TestRepoAllowsKindRecordsAFallbackNote(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, paths.UserConfigTOMLName)
	if err := os.WriteFile(cfg, []byte("[allow.gh]\nalways = [\"runs\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config.EnableLiveUserConfigFallback(io.Discard)
	t.Cleanup(func() { config.EnableLiveUserConfigFallback(nil) })
	ws := t.TempDir()
	b := &Broker{workspace: ws}
	b.repoAllowsKind("o/r", GrantRuns) // primes the readable snapshot
	if err := os.WriteFile(cfg, []byte("this is [not toml"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.repoAllowsKind("o/r", GrantRuns)
	res, err := jailhistory.Read(ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range res.Events {
		if ev.Source == Source && strings.Contains(ev.Reason, "pre-edit") {
			return
		}
	}
	t.Fatalf("nothing recorded: %+v", res.Events)
}
