package entrypoint

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// devOverrideHome is a jail home with one executable the override may name, outside ~/.yolo/bin.
func devOverrideHome(t *testing.T) (*Env, string) {
	t.Helper()
	home := t.TempDir()
	target := filepath.Join(home, "src", "mybin")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Env{Home: home, Vars: map[string]string{}}, target
}

func TestDevOverrideResolveValidAbsentAndRefusals(t *testing.T) {
	e, target := devOverrideHome(t)

	if _, code, err := ResolveDevOverride(e, "mybin", "fork-pack"); code != DevOverrideResolveAbsent || err != nil {
		t.Fatalf("no record: code=%d err=%v, want absent", code, err)
	}

	rec := NewDevOverrideRecord("mybin", "fork-pack", target, time.Unix(0, 0))
	if err := WriteDevOverrideAtomic(e.Home, rec); err != nil {
		t.Fatal(err)
	}
	got, code, err := ResolveDevOverride(e, "mybin", "fork-pack")
	if code != DevOverrideResolveValid || err != nil || got != target {
		t.Fatalf("valid record: target=%q code=%d err=%v, want %q valid", got, code, err, target)
	}

	if _, code, _ := ResolveDevOverride(e, "mybin", "other-pack"); code != DevOverrideResolveCorrupt {
		t.Fatalf("owner changed: code=%d, want corrupt", code)
	}

	inBin := filepath.Join(e.GeneratedBinDir(), "mybin")
	if err := WriteDevOverrideAtomic(e.Home, NewDevOverrideRecord("mybin", "fork-pack", inBin, time.Unix(0, 0))); err != nil {
		t.Fatal(err)
	}
	if _, code, _ := ResolveDevOverride(e, "mybin", "fork-pack"); code != DevOverrideResolveCorrupt {
		t.Fatalf("target inside the generated bin dir: code=%d, want corrupt", code)
	}

	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := WriteDevOverrideAtomic(e.Home, NewDevOverrideRecord("mybin", "fork-pack", target, time.Unix(0, 0))); err != nil {
		t.Fatal(err)
	}
	if _, code, _ := ResolveDevOverride(e, "mybin", "fork-pack"); code != DevOverrideResolveStale {
		t.Fatalf("missing target: code=%d, want stale", code)
	}
}

func TestDevOverrideRemoveIsIdempotent(t *testing.T) {
	e, target := devOverrideHome(t)
	if err := WriteDevOverrideAtomic(e.Home, NewDevOverrideRecord("mybin", "fork-pack", target, time.Unix(0, 0))); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := RemoveDevOverride(e.Home, "mybin"); err != nil {
			t.Fatalf("remove: %v", err)
		}
	}
	if _, err := ReadDevOverrideFile(e.Home, "mybin"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("record survived removal: %v", err)
	}
}

// TestDevOverrideSourceLauncherConsultsResolver pins the launcher's side of the contract: the source
// launcher reads the record only behind its own file check, asks the resolver with the owner pack the
// generation baked in, and still parses as bash.
func TestDevOverrideSourceLauncherConsultsResolver(t *testing.T) {
	inst := &packdecl.Install{Kind: packdecl.InstallKindSource, Bin: "mybin", ForkedBy: "fork-pack"}
	segments := sourceAgentLauncherSegmentsWithTmpdir(inst, ForkDelivery{Key: "key"}, t.TempDir(), t.TempDir(),
		"", "", false, launcherServers{}, nil, "", false)
	body := strings.Join(segments, "")
	for _, want := range []string{
		`OVERRIDE_FILE="$HOME/.local/state/yolo/dev-overrides/$BIN.json"`,
		`yolo internal dev-override-resolve --bin="$BIN" --owner=fork-pack`,
		`exec "$OVERRIDE_TARGET"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("source launcher lacks %q", want)
		}
	}
	assertParses(t, body, "source launcher with a dev override")
}
