package run

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeRoutesRecord writes body as the .routes.json record in dir.
func writeRoutesRecord(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, LiveFilesRoutesFilename), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestLiveFilesRoutesRoundTrip pins c6: a record written with the exported names reads back
// unchanged, RouteFor finds exact (pack, dest) pairs only, and a nil receiver finds nothing.
func TestLiveFilesRoutesRoundTrip(t *testing.T) {
	dir := evalTempDir(t)
	want := LiveFilesRoutes{Version: 1, Routes: []LiveFilesRoute{
		{Pack: "tillr", Dest: ".local/share/tillr", Slot: LiveFilesSlot(".local/share/tillr"), IsDir: true},
		{Pack: "herdr", Dest: ".pi/agent/x.ts", Slot: LiveFilesSlot(".pi/agent/x.ts")},
		{Pack: "yolo-packs/matt-mods", Dest: ".config/matt-mods", Slot: LiveFilesSlot(".config/matt-mods"), IsDir: true},
	}}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	writeRoutesRecord(t, dir, string(raw))

	got, err := ReadLiveFilesRoutes(dir)
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	if got.Version != 1 || len(got.Routes) != 3 || got.Routes[0] != want.Routes[0] || got.Routes[1] != want.Routes[1] || got.Routes[2] != want.Routes[2] {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
	if packDir := LiveFilesPackDir("yolo-packs/matt-mods"); filepath.Base(packDir) != packDir || !filepath.IsLocal(packDir) {
		t.Fatalf("LiveFilesPackDir(multi-segment) = %q, want single local element", packDir)
	}
	if r, ok := got.RouteFor("tillr", ".local/share/tillr"); !ok || r != want.Routes[0] {
		t.Errorf("RouteFor exact = %+v, %v", r, ok)
	}
	if _, ok := got.RouteFor("tillr", ".pi/agent/x.ts"); ok {
		t.Errorf("RouteFor matched a destination under another pack")
	}
	if _, ok := (*LiveFilesRoutes)(nil).RouteFor("tillr", ".local/share/tillr"); ok {
		t.Errorf("nil receiver matched a route")
	}
}

// TestLiveFilesSlotDeterministicLocal pins c6: a slot is stable for a destination, differs between
// destinations, and is a single local path element.
func TestLiveFilesSlotDeterministicLocal(t *testing.T) {
	a := LiveFilesSlot(".local/share/tillr")
	if a != LiveFilesSlot("./.local/share/tillr") || a != LiveFilesSlot(".local/share/tillr/") {
		t.Errorf("slot not normalized over clean spellings")
	}
	if a == LiveFilesSlot(".local/share/tillr2") {
		t.Errorf("distinct destinations share a slot")
	}
	if !filepath.IsLocal(a) || filepath.Base(a) != a || strings.ContainsAny(a, `/\`) {
		t.Errorf("slot %q is not one local path element", a)
	}
	ts := LiveFilesSlot(".pi/agent/extensions/api-performance.ts")
	if !strings.HasSuffix(ts, ".ts") || !filepath.IsLocal(ts) || filepath.Base(ts) != ts {
		t.Errorf("TypeScript slot %q did not preserve .ts suffix as one local path element", ts)
	}
	if dotfile := LiveFilesSlot(".bashrc"); strings.Contains(dotfile, ".") {
		t.Errorf("dotfile slot %q unexpectedly treated leading dot as an extension", dotfile)
	}
}

// TestReadLiveFilesRoutesFailsClosed pins c6: every missing, unreadable, malformed, incomplete,
// unsupported-version, or unsafe/duplicate record is refused rather than trusted.
func TestReadLiveFilesRoutesFailsClosed(t *testing.T) {
	ok := func(pack, dest string) string {
		return `{"pack":"` + pack + `","dest":"` + dest + `","slot":"` + LiveFilesSlot(dest) + `","is_dir":false}`
	}
	bad := map[string]string{
		"malformed json":       `{"version":1,`,
		"missing routes array": `{"version":1}`,
		"null routes array":    `{"version":1,"routes":null}`,
		"unsupported version":  `{"version":2,"routes":[]}`,
		"zero version":         `{"routes":[]}`,
		"absolute dest":        `{"version":1,"routes":[` + ok("tillr", "/etc/x") + `]}`,
		"escaping dest":        `{"version":1,"routes":[` + ok("tillr", "../x") + `]}`,
		"unclean dest":         `{"version":1,"routes":[` + ok("tillr", "a//b") + `]}`,
		"home dot dest":        `{"version":1,"routes":[` + ok("tillr", ".") + `]}`,
		"escaping pack":        `{"version":1,"routes":[` + ok("../tillr", ".x") + `]}`,
		"unclean pack":         `{"version":1,"routes":[` + ok("a//tillr", ".x") + `]}`,
		"dot pack":             `{"version":1,"routes":[` + ok(".", ".x") + `]}`,
		"wrong slot":           `{"version":1,"routes":[{"pack":"tillr","dest":".x","slot":"../escape","is_dir":false}]}`,
		"duplicate route":      `{"version":1,"routes":[` + ok("tillr", ".x") + `,` + ok("tillr", ".x") + `]}`,
	}
	for name, body := range bad {
		t.Run(name, func(t *testing.T) {
			dir := evalTempDir(t)
			writeRoutesRecord(t, dir, body)
			if got, err := ReadLiveFilesRoutes(dir); err == nil {
				t.Fatalf("accepted %s: %+v", name, got)
			}
		})
	}

	t.Run("missing", func(t *testing.T) {
		if _, err := ReadLiveFilesRoutes(evalTempDir(t)); err == nil {
			t.Fatal("missing record accepted")
		}
	})
	t.Run("unreadable", func(t *testing.T) {
		// A directory where the record should be cannot be read as a file.
		dir := evalTempDir(t)
		if err := os.Mkdir(filepath.Join(dir, LiveFilesRoutesFilename), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadLiveFilesRoutes(dir); err == nil {
			t.Fatal("unreadable record accepted")
		}
	})
}
