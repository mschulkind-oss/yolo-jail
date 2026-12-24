package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// An unchanged effective config is recorded as unchanged, with the previous launch named, and
// the stored snapshot is left as it was: no diff is composed for it. A changed one still diffs.
func TestConfigChangeRecordsSkipTheDiffWhenTheSnapshotIsUnchanged(t *testing.T) {
	ws := t.TempDir()
	store := workspaceStateStore{ws}
	snap := func(v string) string {
		m, err := jsonx.Decode([]byte(`{"env": {"secrets": {"set": {"SENTRY_DSN": "` + v + `"}}}}`))
		if err != nil {
			t.Fatal(err)
		}
		j, err := config.SnapshotJSON(m.(*jsonx.OrderedMap))
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	if err := os.MkdirAll(filepath.Join(ws, ".yolo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.write(LastLaunchFactsName, []byte(`{"launched":"2026-12-01T00:00:00Z"}`)); err != nil {
		t.Fatal(err)
	}
	// The first launch stores the redacted snapshot.
	configChangeRecords(store, snap("first"), nil, nil, nil, time.Now())
	before, _ := store.read(LastLaunchConfigName)

	lines := strings.Join(configChangeRecords(store, snap("first"), nil, nil, nil, time.Now()), "\n")
	if !strings.Contains(lines, "effective config unchanged since the previous launch") {
		t.Errorf("an unchanged config is not recorded as unchanged:\n%s", lines)
	}
	if strings.Contains(lines, "+++ ") || strings.Contains(lines, "--- ") {
		t.Errorf("an unchanged config still composed a diff:\n%s", lines)
	}
	after, _ := store.read(LastLaunchConfigName)
	if string(before) != string(after) {
		t.Errorf("the stored snapshot changed on an unchanged launch:\n%s\nvs\n%s", before, after)
	}

	// A change to a public key still diffs, and a private value in the same snapshot stays out of
	// the record (the name is what the record may show).
	withTheme := func(v string) string {
		m, err := jsonx.Decode([]byte(`{"theme": "` + v + `", "env": {"secrets": {"set": {"SENTRY_DSN": "private-value"}}}}`))
		if err != nil {
			t.Fatal(err)
		}
		j, err := config.SnapshotJSON(m.(*jsonx.OrderedMap))
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	configChangeRecords(store, withTheme("dark"), nil, nil, nil, time.Now())
	changed := strings.Join(configChangeRecords(store, withTheme("light"), nil, nil, nil, time.Now()), "\n")
	if !strings.Contains(changed, "effective config changed since the previous launch") || !strings.Contains(changed, "theme") {
		t.Errorf("a changed public key was not diffed:\n%s", changed)
	}
	if strings.Contains(changed, "private-value") {
		t.Errorf("a private value reached the record:\n%s", changed)
	}
}

// A capture store with no capture file is recorded as none without composing the launch's
// surfaces: the composition is never called for a store with nothing to name.
func TestCapturedEditRecordsComposeNoSurfacesForAnEmptyStore(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	called := false
	got := capturedEditRecords(root, func() []manifest.Surface {
		called = true
		return []manifest.Surface{{Agent: "claude", Name: "settings", Path: "~/.claude/settings.json"}}
	}, "re-applied on every boot", func(slug string) string { return "yolo surface reset " + slug })
	if called {
		t.Errorf("the surfaces were composed for a store with no capture file")
	}
	if len(got) != 1 || !strings.Contains(got[0], "none") {
		t.Errorf("records = %q, want one none record", got)
	}
}

// A list capture is named by its path and entry counts, as before, and a surface whose capture
// file is absent is not read for one.
func TestCapturedEditRecordsNameListCapturesByPathAndCount(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude-settings.list-capture.json"),
		[]byte(`{"/permissions/allow": {"add": ["Bash(ls:*)"], "remove": ["Bash(rm:*)"]}, "/empty": {"add": [], "remove": []}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	surfaces := []manifest.Surface{{Agent: "claude", Name: "settings", Path: "~/.claude/settings.json"},
		{Agent: "pi", Name: "settings", Path: "~/.pi/agent/settings.json"}}
	got := capturedEditRecords(root, func() []manifest.Surface { return surfaces }, "re-applied on every boot",
		func(slug string) string { return "yolo surface reset " + slug })
	if len(got) != 1 {
		t.Fatalf("records = %q, want one", got)
	}
	want := "captured edits: claude/settings (~/.claude/settings.json), re-applied on every boot: " +
		"/permissions/allow (list: +1 -1 entries); `yolo surface reset claude/settings` discards them"
	if got[0] != want {
		t.Errorf("record:\n got %s\nwant %s", got[0], want)
	}
}
