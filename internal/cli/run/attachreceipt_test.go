package run

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// attachTrace is one traced attach: how often each span started and ended, and its end attributes.
type attachTrace struct {
	starts map[string]int
	ends   map[string]int
	attrs  map[string]map[string]any
}

func traceOneAttach(t *testing.T, ws string, configure func(*Options)) attachTrace {
	t.Helper()
	if err := os.RemoveAll(paths.TracesDir()); err != nil {
		t.Fatal(err)
	}
	scope := NewInvocationScope()
	t.Cleanup(scope.Finalize)
	attachThroughRun(t, ws, func(o *Options) {
		recordingOn(o)
		o.InvocationScope = scope
		if configure != nil {
			configure(o)
		}
	})
	got := attachTrace{starts: map[string]int{}, ends: map[string]int{}, attrs: map[string]map[string]any{}}
	for _, m := range readLaunchTrace(t).lane {
		name, _ := m["name"].(string)
		switch m["k"] {
		case "start":
			got.starts[name]++
		case "end":
			got.ends[name]++
			got.attrs[name], _ = m["attrs"].(map[string]any)
		}
	}
	return got
}

// reusableAttachWork is the work a warm attach repeats, each named by one span.
var reusableAttachWork = []string{
	"launch.probe.config.capabilities",
	"launch.probe.config.cache_key",
	"attach.fast_pack_path.load_booted",
	"attach.fast_pack_path.resolve_configured",
}

func TestAttachNamesReusableWork(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	got := traceOneAttach(t, ws, nil)
	if got.attrs["attach.fast_pack_path"]["outcome"] != "fast" {
		t.Fatalf("fixture did not take the fast path: %v", got.attrs["attach.fast_pack_path"])
	}
	for _, name := range reusableAttachWork {
		if got.starts[name] != 1 || got.ends[name] != 1 {
			t.Errorf("span %s: starts=%d ends=%d, want 1/1", name, got.starts[name], got.ends[name])
		}
	}
}

func TestAttachReceiptFailsClosedOnDamage(t *testing.T) {
	stamp := []receiptRow{{Name: "config", Identity: "a"}, {Name: "locks", Identity: "b"}}
	cases := []struct {
		name, reason string
		damage       func(t *testing.T, path string)
	}{
		{"intact", "", func(*testing.T, string) {}},
		{"missing", "absent", func(t *testing.T, p string) {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		}},
		{"empty", "unreadable", func(t *testing.T, p string) { overwrite(t, p, nil) }},
		{"cut short", "unreadable", func(t *testing.T, p string) {
			b := slurp(t, p)
			overwrite(t, p, b[:len(b)/2])
		}},
		{"one value changed", "checksum", func(t *testing.T, p string) {
			b := slurp(t, p)
			changed := bytes.Replace(b, []byte(`"locks"`), []byte(`"lockz"`), 1)
			if bytes.Equal(b, changed) {
				t.Fatal("fixture: nothing was changed")
			}
			overwrite(t, p, changed)
		}},
		{"symlink", "unreadable", func(t *testing.T, p string) {
			if err := os.Rename(p, p+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(p+".real", p); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := filepath.Join(t.TempDir(), "tree")
			if err := writeAttachReceipt(tree, attachReceipt{Stamp: stamp}); err != nil {
				t.Fatal(err)
			}
			tc.damage(t, attachReceiptPath(tree))
			got, reason := readAttachReceipt(tree)
			if reason != tc.reason {
				t.Fatalf("reason = %q, want %q", reason, tc.reason)
			}
			if reason != "" && len(got.Stamp) != 0 {
				t.Errorf("a refused receipt returned contents: %v", got)
			}
			if reason == "" && firstStampDifference(got.Stamp, stamp) != "" {
				t.Errorf("stamp changed in storage: %v", got.Stamp)
			}
		})
	}
}

func TestAttachReceiptNamesTheFirstDifference(t *testing.T) {
	a := []receiptRow{{"config", "1"}, {"locks", "1"}}
	for _, tc := range []struct {
		name, want string
		now        []receiptRow
	}{
		{"equal", "", []receiptRow{{"config", "1"}, {"locks", "1"}}},
		{"value", "locks", []receiptRow{{"config", "1"}, {"locks", "2"}}},
		{"row gone", "locks", []receiptRow{{"config", "1"}}},
		{"row added", "env", []receiptRow{{"config", "1"}, {"locks", "1"}, {"env", "1"}}},
	} {
		if got := firstStampDifference(a, tc.now); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestAttachReceiptVersionMismatch: a well-formed receipt of another format version is refused by
// its version, before its checksum is looked at.
// TestAttachReceiptRefusesAnUnstorablePack: a pack the receipt cannot rebuild exactly is not stored,
// so the write is refused at write time.
func TestAttachReceiptRefusesAnUnstorablePack(t *testing.T) {
	files := fstest.MapFS{"fixture/pack.json": {Data: []byte(`{"name":"fixture"}`), Mode: 0o444}}
	p, _, err := packload.ReadSelectedPackFS(files, "fixture", "/diagnostic/fixture", "fixture", nil, nil)
	if err != nil || p == nil {
		t.Fatalf("construct fs-backed pack: err=%v", err)
	}
	if stored, err := storeBootedPacks([]*packload.Pack{p}); err == nil || stored != nil {
		t.Fatalf("stored an fs-backed pack: stored=%v err=%v", stored, err)
	}
}

func TestAttachReceiptVersionMismatch(t *testing.T) {
	tree := filepath.Join(t.TempDir(), "tree")
	if err := writeAttachReceipt(tree, attachReceipt{Stamp: []receiptRow{{"config", "1"}}}); err != nil {
		t.Fatal(err)
	}
	p := attachReceiptPath(tree)
	other := fmt.Sprintf(`"version":%d`, attachReceiptVersion+1)
	overwrite(t, p, bytes.Replace(slurp(t, p), []byte(fmt.Sprintf(`"version":%d`, attachReceiptVersion)), []byte(other), 1))
	if _, reason := readAttachReceipt(tree); reason != "version" {
		t.Fatalf("reason = %q, want version", reason)
	}
}

// TestAttachReceiptGoesWithItsTree: discardPackTree removes the receipt beside the tree it removes.
func TestAttachReceiptGoesWithItsTree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	tree := newTreeForTest(t, "yolo-tree-receipt", "claude")
	if err := writeAttachReceipt(tree, attachReceipt{Stamp: []receiptRow{{"config", "1"}}}); err != nil {
		t.Fatal(err)
	}
	discardPackTree("yolo-tree-receipt", tree)
	if _, err := os.Lstat(attachReceiptPath(tree)); !os.IsNotExist(err) {
		t.Fatalf("the receipt outlived its tree: %v", err)
	}
}

// FuzzAttachReceiptRead: no input panics the reader, and an input it accepts round-trips through the
// writer to the same stamp, so an accepted body is always one the writer could have produced.
func FuzzAttachReceiptRead(f *testing.F) {
	f.Fuzz(func(t *testing.T, data []byte) {
		tree := filepath.Join(t.TempDir(), "tree")
		overwrite(t, attachReceiptPath(tree), data)
		got, reason := readAttachReceipt(tree)
		if reason != "" {
			return
		}
		if err := writeAttachReceipt(tree, got); err != nil {
			t.Fatal(err)
		}
		again, reason := readAttachReceipt(tree)
		if reason != "" || firstStampDifference(again.Stamp, got.Stamp) != "" {
			t.Fatalf("accepted receipt does not round-trip: %q %v", reason, got.Stamp)
		}
	})
}

func overwrite(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func slurp(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// storedBootedPacks stores the packs the running tree loads to, the way an attach does before it
// writes a receipt.
func storedBootedPacks(t *testing.T, tree string) []json.RawMessage {
	t.Helper()
	booted, err := loadPackTree(tree)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := storeBootedPacks(booted)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

// receiptOptions is an attach's Options at the point where it checks its packs.
func receiptOptions(t *testing.T, ws string) (*Options, string) {
	t.Helper()
	var out bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &out, nil)
	cfg, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatalf("the config does not validate:\n%s", out.String())
	}
	o.stagingCfg = cfg
	o.Setup = setup.MustBuiltIn("podman-self")
	return o, yoloruntime.JailName(ws, "podman-self")
}

// stampNow gathers the stamp the way the pack check will, from the fixture's packs and config.
func stampNow(t *testing.T, o *Options, cname, tree string) []receiptRow {
	t.Helper()
	sp := o.loadSharedPacks()
	if sp == nil {
		t.Fatal("the pack entries did not load")
	}
	local, clones, _, ok := stampablePacks(sp.entries)
	if !ok {
		t.Fatal("the fixture's packs are not stampable")
	}
	rows, _, ok := o.gatherStamp(stampInputs{CName: cname, Tree: tree, Files: o.configSources.Files(), Local: local, Clones: clones})
	if !ok {
		t.Fatal("the fixture is not stampable")
	}
	return rows
}

// TestAttachReceiptStampSeesEachInput: changing one input changes its row and no other, and a
// per-launch variable changes nothing. The yolo row has no case here, because a test cannot change
// its own executable.
func TestAttachReceiptStampSeesEachInput(t *testing.T) {
	appendTo := func(t *testing.T, p, s string) {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		overwrite(t, p, append(b, s...))
	}
	for _, tc := range []struct {
		row    string
		change func(t *testing.T, cname, tree, local string)
	}{
		{"", func(*testing.T, string, string, string) {}},
		{"", func(t *testing.T, _, _, _ string) { t.Setenv(paths.LaunchIDEnv, "another") }},
		{"running-jail", func(_ *testing.T, cname, _, _ string) { writeLiveLaunchID(cname, "another") }},
		{"booted-tree", func(t *testing.T, _, tree, _ string) { appendTo(t, packTreeDigestsPath(tree), "\n") }},
		{"config", func(t *testing.T, _, _, _ string) {
			p, _ := config.UserConfigFile()
			slurp(t, p)          // the fixture wrote it
			appendTo(t, p, "\n") // the merged value stays the same
		}},
		{"locks", func(t *testing.T, _, _, _ string) {
			appendTo(t, packsrc.SkillsLockPath(paths.UserConfigPath()), "\n")
		}},
		{"local-pack-dir", func(t *testing.T, _, _, _ string) {
			appendTo(t, filepath.Join(paths.LocalPackDir(), "notes.md"), "x")
		}},
		{"local-packs", func(t *testing.T, _, _, local string) {
			p := filepath.Join(local, "tree", "a.txt")
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			overwrite(t, p, []byte("b")) // same size
			if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
				t.Fatal(err)
			}
		}},
		{"skill-payloads", func(t *testing.T, _, tree, _ string) {
			if err := os.MkdirAll(filepath.Join(tree, packload.SkillPayloadTreeDir, "payload"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{"environment", func(t *testing.T, _, _, _ string) { t.Setenv("YOLO_RECEIPT_TEST", "1") }},
	} {
		t.Run("changes "+tc.row, func(t *testing.T) {
			_, ws, tree, local := attachStagingFixture(t)
			o, cname := receiptOptions(t, ws)
			before := stampNow(t, o, cname, tree)
			tc.change(t, cname, tree, local)
			o, _ = receiptOptions(t, ws)
			if got := firstStampDifference(before, stampNow(t, o, cname, tree)); got != tc.row {
				t.Errorf("first difference = %q, want %q", got, tc.row)
			}
		})
	}
}

// TestAttachReceiptStampSeesTheProfileFlag: the -p selection changes the command-line row.
func TestAttachReceiptStampSeesTheProfileFlag(t *testing.T) {
	_, ws, tree, _ := attachStagingFixture(t)
	o, cname := receiptOptions(t, ws)
	before := stampNow(t, o, cname, tree)
	o, _ = receiptOptions(t, ws)
	o.ProfileName = "another"
	if got := firstStampDifference(before, stampNow(t, o, cname, tree)); got != "command-line" {
		t.Errorf("first difference = %q, want command-line", got)
	}
}

// TestAttachReceiptStampSeesAnAppearingInclude: an imported file that was absent and now exists
// changes the config row.
func TestAttachReceiptStampSeesAnAppearingInclude(t *testing.T) {
	_, ws, tree, _ := attachStagingFixture(t)
	o, cname := receiptOptions(t, ws)
	before := stampNow(t, o, cname, tree)
	appendTo := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		overwrite(t, p, []byte(s))
	}
	appendTo(config.ImportedFilePath(ws), "# imported\n")
	o, _ = receiptOptions(t, ws)
	if got := firstStampDifference(before, stampNow(t, o, cname, tree)); got != "config" {
		t.Errorf("first difference = %q, want config", got)
	}
}

// TestAttachReceiptNeedsAStampableSelection: a selection the stamp cannot read exactly is refused,
// and the refusal names no row.
func TestAttachReceiptNeedsAStampableSelection(t *testing.T) {
	root := t.TempDir()
	mk := func(name, body string) string {
		d := filepath.Join(root, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if body != "" {
			overwrite(t, filepath.Join(d, "pack.toml"), []byte(body))
		}
		return d
	}
	plain := mk("plain", "name = \"plain\"\ndescription = \"plain\"\n")
	repoSrc := mk("reposrc", "name = \"reposrc\"\ndescription = \"reposrc\"\n\n[[files]]\nfrom = \"//skills/demo\"\nto = \"demo\"\n")
	dangling := mk("dangling", "name = \"dangling\"\ndescription = \"dangling\"\n")
	if err := os.Symlink(filepath.Join(root, "nowhere"), filepath.Join(dangling, "link")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		entry config.PackEntry
	}{
		{"fetched", config.PackEntry{Name: "f", Source: "git+https://example.invalid/p.git"}},
		{"local clone", config.PackEntry{Name: "c", Source: "file://" + plain, LocalPath: plain, Local: plain}},
		{"missing directory", config.PackEntry{Name: "m", Source: "file://" + filepath.Join(root, "absent"), LocalPath: filepath.Join(root, "absent")}},
		{"repo-relative source", config.PackEntry{Name: "r", Source: "file://" + repoSrc, LocalPath: repoSrc}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, ok := stampablePacks([]config.PackEntry{tc.entry}); ok {
				t.Fatal("stampablePacks accepted an entry it cannot stamp")
			}
		})
	}
	t.Run("dangling link in a pack", func(t *testing.T) {
		_, ws, tree, _ := attachStagingFixture(t)
		o, cname := receiptOptions(t, ws)
		_, _, ok := o.gatherStamp(stampInputs{CName: cname, Tree: tree, Files: o.configSources.Files(),
			Local: []receiptLocalPack{{Name: "dangling", Dir: dangling}}})
		if ok {
			t.Fatal("gatherStamp stamped a pack with a dangling link")
		}
	})
}

// laterReceiptClock sets the writer's clock an hour ahead, so a fixture's files are not fresh.
// skillGlobalsRestored puts back the process-wide pack-skill globals a warm attach overwrites
// (adoptPackRecords), so a test's match leaves the next test in this package the state it found.
func skillGlobalsRestored(t *testing.T) {
	t.Helper()
	dirs, targets := jailcontent.PackSkillDirs(), jailcontent.PackSkillTargets()
	t.Cleanup(func() {
		jailcontent.SetPackSkillDirs(dirs)
		jailcontent.SetPackSkillTargets(targets)
	})
}

func laterReceiptClock(t *testing.T) {
	t.Helper()
	saved := receiptNow
	t.Cleanup(func() { receiptNow = saved })
	receiptNow = func() time.Time { return time.Now().Add(time.Hour) }
}

func TestAttachReceiptIsWrittenByAFullCheck(t *testing.T) {
	_, ws, tree, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)
	got, reason := readAttachReceipt(tree)
	if reason != "" {
		t.Fatalf("the attach left no usable receipt: %s", reason)
	}
	if len(got.Stamp) != 10 || len(got.Local) != 1 || len(got.Configured) < 3 {
		t.Errorf("receipt = %+v, want nine rows, one local pack, and every configured pack", got)
	}
}

func TestAttachReceiptWriteRefusals(t *testing.T) {
	for _, tc := range []struct {
		want   string
		change func(t *testing.T, o *Options, tree, local string)
	}{
		{"", func(*testing.T, *Options, string, string) {}},
		{"unlocked", func(_ *testing.T, o *Options, _, _ string) { o.releaseLaunchLock() }},
		{"local-packs", func(t *testing.T, _ *Options, _, local string) {
			overwrite(t, filepath.Join(local, "tree", "a.txt"), []byte("changed"))
		}},
		{"fresh", func(_ *testing.T, _ *Options, _, _ string) { receiptNow = time.Now }},
	} {
		t.Run("reason "+tc.want, func(t *testing.T) {
			_, ws, tree, local := attachStagingFixture(t)
			laterReceiptClock(t)
			o, cname := receiptOptions(t, ws)
			o.holdLaunchLock(cname)
			t.Cleanup(o.releaseLaunchLock)
			owed, reason := o.startReceipt(cname, tree)
			if reason != "" {
				t.Fatal(reason)
			}
			owed.Packs = storedBootedPacks(t, tree)
			tc.change(t, o, tree, local)
			if got := o.writeOwedReceipt(cname, tree, owed); got != tc.want {
				t.Errorf("reason = %q, want %q", got, tc.want)
			}
			if _, reason := readAttachReceipt(tree); (reason == "") != (tc.want == "") {
				t.Errorf("after %q the receipt reads %q", tc.want, reason)
			}
		})
	}
}

func TestAttachReceiptNotStarted(t *testing.T) {
	_, ws, tree, _ := attachStagingFixture(t)
	for name, set := range map[string]func(o *Options){
		"env packs":  func(o *Options) { o.EnvPacks = []string{"claude"} },
		"only packs": func(o *Options) { o.OnlyPacks = []string{"claude"} },
		"sealed":     func(o *Options) { o.Sealed = true },
	} {
		t.Run(name, func(t *testing.T) {
			o, cname := receiptOptions(t, ws)
			set(o)
			if _, reason := o.startReceipt(cname, tree); reason != "ineligible" {
				t.Errorf("reason = %q, want ineligible", reason)
			}
		})
	}
}

func TestAttachReceiptWriteFailureIsHarmless(t *testing.T) {
	_, ws, tree, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	// A directory where the receipt belongs makes the rename fail; a test running as root could
	// write an unwritable directory, so this is the failure the writer can be relied on to see.
	if err := os.MkdirAll(attachReceiptPath(tree), 0o755); err != nil {
		t.Fatal(err)
	}
	o, cname := receiptOptions(t, ws)
	o.holdLaunchLock(cname)
	t.Cleanup(o.releaseLaunchLock)
	owed, reason := o.startReceipt(cname, tree)
	if reason != "" {
		t.Fatal(reason)
	}
	owed.Packs = storedBootedPacks(t, tree)
	if got := o.writeOwedReceipt(cname, tree, owed); got != "write-failed" {
		t.Errorf("reason = %q, want write-failed", got)
	}
}

// TestAttachReceiptStampSeesAnIncludeThatAppears: an include that appears after startReceipt
// changes the config row, so the receipt is refused with "config".
func TestAttachReceiptStampSeesAnIncludeThatAppears(t *testing.T) {
	_, ws, tree, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	writeWorkspaceConfig(t, ws, `{"include_if_found": ["extra.jsonc"]}`)
	o, cname := receiptOptions(t, ws)
	o.holdLaunchLock(cname)
	t.Cleanup(o.releaseLaunchLock)
	owed, reason := o.startReceipt(cname, tree)
	if reason != "" {
		t.Fatal(reason)
	}
	owed.Packs = storedBootedPacks(t, tree)
	overwrite(t, filepath.Join(ws, "extra.jsonc"), []byte(`{}`))
	if got := o.writeOwedReceipt(cname, tree, owed); got != "config" {
		t.Errorf("reason = %q, want config", got)
	}
}

// TestAttachReceiptWriteFailureLeavesTheAttachAlone: a directory where the receipt belongs makes
// the write fail, and an attach through attachThroughRun still succeeds.
func TestAttachReceiptWriteFailureLeavesTheAttachAlone(t *testing.T) {
	_, ws, tree, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	if err := os.MkdirAll(attachReceiptPath(tree), 0o755); err != nil {
		t.Fatal(err)
	}
	run := attachThroughRun(t, ws, nil)
	if run.execArgv == "" {
		t.Fatalf("the attach did not reach the runtime:\n%s", run.stderr)
	}
	if _, reason := readAttachReceipt(tree); reason == "" {
		t.Errorf("a directory where the receipt belongs should leave no readable receipt")
	}
}

func TestAttachReceiptSkipsPackWorkOnSecondAttach(t *testing.T) {
	skillGlobalsRestored(t)
	_, ws, _, _ := attachStagingFixture(t)
	laterReceiptClock(t)

	first := traceOneAttach(t, ws, nil).attrs["attach.fast_pack_path"]
	if first["receipt"] != "miss" || first["receipt_reason"] != "absent" {
		t.Fatalf("first attach: %v, want miss/absent", first)
	}
	second := traceOneAttach(t, ws, nil)
	if got := second.attrs["attach.fast_pack_path"]; got["receipt"] != "hit" || got["outcome"] != "fast" {
		t.Fatalf("second attach: %v, want hit/fast", got)
	}
	if n := second.starts["attach.fast_pack_path.resolve_configured"]; n != 0 {
		t.Errorf("the configured packs were resolved %d times on a match", n)
	}
	if n := second.starts["attach.fast_pack_path.load_booted"]; n != 0 {
		t.Errorf("the booted packs were loaded %d times on a match, want 0", n)
	}
}

func TestAttachReceiptMissTakesTheFullPath(t *testing.T) {
	skillGlobalsRestored(t)
	for _, tc := range []struct {
		reason string
		change func(t *testing.T, tree, local string)
	}{
		{"unreadable", func(t *testing.T, tree, _ string) { overwrite(t, attachReceiptPath(tree), []byte("{")) }},
		{"local-packs", func(t *testing.T, _, local string) {
			overwrite(t, filepath.Join(local, "tree", "a.txt"), []byte("changed"))
		}},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			_, ws, tree, local := attachStagingFixture(t)
			laterReceiptClock(t)
			traceOneAttach(t, ws, nil)
			slurp(t, attachReceiptPath(tree)) // the first attach wrote it
			tc.change(t, tree, local)

			got := traceOneAttach(t, ws, nil)
			if a := got.attrs["attach.fast_pack_path"]; a["receipt"] != "miss" || a["receipt_reason"] != tc.reason {
				t.Fatalf("%v, want miss/%s", a, tc.reason)
			}
			if got.starts["attach.fast_pack_path.resolve_configured"] != 1 {
				t.Error("the miss did not take the full path")
			}
			if a := traceOneAttach(t, ws, nil).attrs["attach.fast_pack_path"]; a["receipt"] != "hit" {
				t.Errorf("the full path did not replace the receipt: %v", a)
			}
		})
	}
}

func TestAttachReceiptMatchOutputEqualsFullPath(t *testing.T) {
	skillGlobalsRestored(t)
	_, ws, tree, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)
	if a := traceOneAttach(t, ws, nil).attrs["attach.fast_pack_path"]; a["receipt"] != "hit" {
		t.Fatalf("the compared match leg was not a receipt hit: %v", a)
	}
	match := attachThroughRun(t, ws, nil)
	if err := os.Remove(attachReceiptPath(tree)); err != nil {
		t.Fatal(err)
	}
	full := attachThroughRun(t, ws, nil)
	norm := func(r attachRun) attachRun {
		// Each run has its own session id and temp flake source; nothing else may differ.
		sub := func(x string) string {
			x = regexp.MustCompile(`YOLO_SESSION_ID=[0-9a-f]+`).ReplaceAllString(x, "YOLO_SESSION_ID=ID")
			return regexp.MustCompile(`[^ (]*TestAttachReceiptMatchOutputEqualsFullPath[0-9]+/[0-9]+`).ReplaceAllString(x, "FLAKE")
		}
		r.stdout, r.stderr, r.execArgv = sub(r.stdout), sub(r.stderr), sub(r.execArgv)
		return r
	}
	match, full = norm(match), norm(full)
	if match.stdout != full.stdout || match.stderr != full.stderr || match.execArgv != full.execArgv {
		t.Fatalf("a match changed the output:\nmatch stdout=%q stderr=%q argv=%q\nfull  stdout=%q stderr=%q argv=%q",
			match.stdout, match.stderr, match.execArgv, full.stdout, full.stderr, full.execArgv)
	}
}

func TestAttachReceiptIneligibleLaunch(t *testing.T) {
	skillGlobalsRestored(t)
	_, ws, tree, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	got := traceOneAttach(t, ws, func(o *Options) { o.EnvPacks = []string{} })
	if a := got.attrs["attach.fast_pack_path"]; a["receipt"] != "ineligible" {
		t.Fatalf("%v, want receipt=ineligible", a)
	}
	if _, err := os.Stat(attachReceiptPath(tree)); err == nil {
		t.Error("an ineligible launch wrote a receipt")
	}
}

// TestAttachReceiptSkipsConfigChecksOnSecondAttach: a match on the config verdict runs no
// capability check and no cache key, and reads the config cache entry instead of validating.
func TestAttachReceiptSkipsConfigChecksOnSecondAttach(t *testing.T) {
	skillGlobalsRestored(t)
	_, ws, _, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)
	second := traceOneAttach(t, ws, nil)
	if a := second.attrs["launch.probe.config"]; a["receipt"] != "hit" {
		t.Fatalf("launch.probe.config: %v, want a match", a)
	}
	for _, name := range []string{"launch.probe.config.capabilities", "launch.probe.config.cache_key", "attach.fast_pack_path.load_booted"} {
		if n := second.starts[name]; n != 0 {
			t.Errorf("span %s ran %d times on a config match, want 0", name, n)
		}
	}
}

// writeReceiptNoticeFixture makes the attach print two config notices on every launch: a
// deprecated key in the workspace file (a validation warning, cached with the clean verdict)
// and a workspace `[]` that wipes a user-scope list (printed after the validation warnings).
func writeReceiptNoticeFixture(t *testing.T, home, local, ws string) {
	t.Helper()
	_ = local
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "config.jsonc"), []byte(`{"repo_path": "/home/matt/code/yolo-jail", "security": {"blocked_tools": ["grep"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.toml"), []byte("[security]\nblocked_tools = []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// normAttachRun blanks what differs between two runs of one test: the session id and the
// per-run temp flake path. Nothing else may differ between a match and a full check.
func normAttachRun(r attachRun, test string) attachRun {
	sub := func(x string) string {
		x = regexp.MustCompile(`YOLO_SESSION_ID=[0-9a-f]+`).ReplaceAllString(x, "YOLO_SESSION_ID=ID")
		return regexp.MustCompile(`[^ (]*`+regexp.QuoteMeta(test)+`[0-9]+/[0-9]+`).ReplaceAllString(x, "FLAKE")
	}
	r.stdout, r.stderr, r.execArgv = sub(r.stdout), sub(r.stderr), sub(r.execArgv)
	return r
}

// TestAttachReceiptReprintsNotices: a config match replays the cached validation warning and
// still prints the workspace list reset, in the same order and on the same streams as a full check.
func TestAttachReceiptReprintsNotices(t *testing.T) {
	skillGlobalsRestored(t)
	home, ws, tree, local := attachStagingFixture(t)
	writeReceiptNoticeFixture(t, home, local, ws)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)
	if a := traceOneAttach(t, ws, nil).attrs["launch.probe.config"]; a["receipt"] != "hit" {
		t.Fatalf("launch.probe.config: %v, want a match", a)
	}
	match := attachThroughRun(t, ws, nil)
	if err := os.Remove(attachReceiptPath(tree)); err != nil {
		t.Fatal(err)
	}
	full := attachThroughRun(t, ws, nil)
	const name = "TestAttachReceiptReprintsNotices"
	match, full = normAttachRun(match, name), normAttachRun(full, name)
	for _, want := range []string{"repo_path", "wipes your user-scope"} {
		if !strings.Contains(match.stderr, want) {
			t.Fatalf("the match did not print %q on stderr:\n%s", want, match.stderr)
		}
		if strings.Contains(match.stdout, want) {
			t.Errorf("%q went to stdout, want stderr", want)
		}
	}
	if strings.Index(match.stderr, "repo_path") > strings.Index(match.stderr, "wipes your user-scope") {
		t.Errorf("the validation warning came after the list reset:\n%s", match.stderr)
	}
	if match.stdout != full.stdout || match.stderr != full.stderr || match.execArgv != full.execArgv {
		t.Fatalf("a config match changed the output:\nmatch stdout=%q stderr=%q\nfull  stdout=%q stderr=%q",
			match.stdout, match.stderr, full.stdout, full.stderr)
	}
}

// TestAttachReceiptNeverStoresARefusal: a refused config leaves no receipt, and an unmet
// capability leaves none even when its override is set (the launch then runs, but its verdict
// is not clean enough to store).
func TestAttachReceiptNeverStoresARefusal(t *testing.T) {
	skillGlobalsRestored(t)
	for _, tc := range []struct {
		name     string
		ws       string
		override bool
		refused  bool
	}{
		{"invalid config", "[security]\nblocked_tools = \"grep\"\n", false, true},
		{"unmet capability", "required_capabilities = [\"no-such-capability\"]\n", false, true},
		{"unmet capability with override", "required_capabilities = [\"no-such-capability\"]\n", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ws, tree, _ := attachStagingFixture(t)
			if err := os.WriteFile(filepath.Join(ws, "yolo-jail.toml"), []byte(tc.ws), 0o644); err != nil {
				t.Fatal(err)
			}
			laterReceiptClock(t)
			mutate := func(o *Options) {
				if tc.override {
					o.Getenv = func(k string) string {
						if k == AllowUnmetCapabilitiesEnv {
							return "1"
						}
						return os.Getenv(k)
					}
				}
			}
			for i := 0; i < 2; i++ {
				run := attachThroughRunOr(t, ws, mutate, tc.refused)
				if tc.refused && run.execArgv != "" {
					t.Fatalf("attach %d reached the runtime, want a refusal:\n%s", i+1, run.stderr)
				}
				if _, err := os.Stat(attachReceiptPath(tree)); err == nil {
					t.Fatalf("attach %d stored a receipt for a %s", i+1, tc.name)
				}
			}
		})
	}
}

// TestAttachReceiptConfigEditIsRechecked: a config made invalid after a match is refused, and
// the match does not carry it through.
func TestAttachReceiptConfigEditIsRechecked(t *testing.T) {
	skillGlobalsRestored(t)
	_, ws, tree, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)
	if a := traceOneAttach(t, ws, nil).attrs["attach.fast_pack_path"]; a["receipt"] != "hit" {
		t.Fatalf("the second attach was not a match: %v", a)
	}
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.toml"), []byte("[security]\nblocked_tools = \"grep\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := attachThroughRunOr(t, ws, nil, true)
	if run.execArgv != "" {
		t.Fatalf("an invalid config after a match reached the runtime:\n%s", run.stderr)
	}
	if !strings.Contains(run.stderr, "Invalid jail config") && !strings.Contains(run.stderr, "security") {
		t.Errorf("the refusal did not name the config problem:\n%s", run.stderr)
	}
	if _, err := os.Stat(attachReceiptPath(tree)); err != nil {
		t.Errorf("the refused attach removed the receipt it did not replace: %v", err)
	}
}

// TestAttachReceiptNeedsTheConfigCacheEntry: with the config cache entry deleted after a match,
// the config check reports miss with reason config-cache and validates in full.
func TestAttachReceiptNeedsTheConfigCacheEntry(t *testing.T) {
	skillGlobalsRestored(t)
	_, ws, tree, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)
	r, reason := readAttachReceipt(tree)
	if reason != "" || r.ConfigKey == "" {
		t.Fatalf("the first attach stored no config verdict: reason=%q key=%q", reason, r.ConfigKey)
	}
	if a := traceOneAttach(t, ws, nil).attrs["launch.probe.config"]; a["receipt"] != "hit" {
		t.Fatalf("launch.probe.config: %v, want a match before the cache entry is deleted", a)
	}
	entry := filepath.Join((&Options{}).launchCacheBase(), "config-"+r.ConfigKey+".json")
	if err := os.Remove(entry); err != nil {
		t.Fatalf("removing the config cache entry: %v", err)
	}
	got := traceOneAttach(t, ws, nil)
	if a := got.attrs["launch.probe.config"]; a["receipt"] != "miss" || a["receipt_reason"] != "config-cache" {
		t.Fatalf("launch.probe.config: %v, want miss/config-cache", a)
	}
	if n := got.starts["launch.probe.config.cache_key"]; n != 1 {
		t.Errorf("the cache key was computed %d times on a deleted entry, want 1", n)
	}
}

// TestAttachReceiptNotWrittenForAnUncacheableConfig: configCacheKey is the verdict's only source of
// a key. A launch it cannot key (here a trial layer, which configCacheKey refuses outright) gets no
// key back, so the owed receipt it builds carries none and writeOwedReceipt writes nothing.
func TestAttachReceiptNotWrittenForAnUncacheableConfig(t *testing.T) {
	skillGlobalsRestored(t)
	_, ws, tree, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)
	r, reason := readAttachReceipt(tree)
	if reason != "" {
		t.Fatalf("the first attach wrote no readable receipt: %s", reason)
	}
	if err := os.Remove(attachReceiptPath(tree)); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	o := &Options{Workspace: ws, Stdout: &stdout, Stderr: &stderr, Getenv: func(string) string { return "" }, launchLock: &workspaceLock{}}
	cfg, _, _, err := o.loadConfigFileStage()
	if err != nil {
		t.Fatal(err)
	}
	o.TrialLayer = &config.TrialLayer{}
	key, ok := o.configCacheKey(cfg, "validate")
	if ok || key != "" {
		t.Fatalf("configCacheKey with a trial layer = (%q, %v), want no key", key, ok)
	}
	r.ConfigKey = key
	cname := yoloruntime.JailName(ws, "podman-self")
	if got := o.writeOwedReceipt(cname, tree, &r); got != "config-cache" {
		t.Fatalf("writeOwedReceipt = %q, want config-cache", got)
	}
	if _, err := os.Stat(attachReceiptPath(tree)); err == nil {
		t.Error("an uncacheable config left a receipt")
	}
}

// TestAttachReceiptWithoutASetupName: with no setup in the flag or the user config, the config check
// makes no receipt lookup, prints nothing and leaves the verdict to the full path.
func TestAttachReceiptWithoutASetupName(t *testing.T) {
	skillGlobalsRestored(t)
	_, ws, _, _ := attachStagingFixture(t)
	lookups := 0
	prev := configReceiptTreeLookup
	configReceiptTreeLookup = func(cname, rt string) (string, string) {
		lookups++
		return prev(cname, rt)
	}
	t.Cleanup(func() { configReceiptTreeLookup = prev })
	var stdout, stderr bytes.Buffer
	o := &Options{Workspace: ws, Stdout: &stdout, Stderr: &stderr, Getenv: func(string) string { return "" }}
	cfg, src, _, err := o.loadConfigFileStage()
	if err != nil {
		t.Fatal(err)
	}
	key, _, hit := o.configReceiptCheck(cfg, src)
	if hit || key != "" {
		t.Fatalf("a launch with no setup named matched a receipt (key=%q)", key)
	}
	if lookups != 0 {
		t.Errorf("a launch with no setup named made %d receipt lookups, want 0", lookups)
	}
	if o.configReceiptUse != (receiptUse{}) {
		t.Errorf("a launch with no setup named recorded a receipt use: %+v", o.configReceiptUse)
	}
	if stdout.Len()+stderr.Len() != 0 {
		t.Errorf("the lookup printed output:\nstdout=%q\nstderr=%q", stdout.String(), stderr.String())
	}
}

// TestAttachReceiptHostFactOutputIsUnchanged: deleting a mount's host source after a match prints
// the same bytes as the same attach run with its receipt deleted first. The receipt neither fixes
// nor widens the inherited host-fact gap (attach-receipt.md#43-host-facts-are-left-out).
func TestAttachReceiptHostFactOutputIsUnchanged(t *testing.T) {
	skillGlobalsRestored(t)
	_, ws, tree, _ := attachStagingFixture(t)
	host := filepath.Join(t.TempDir(), "hostfact")
	if err := os.MkdirAll(host, 0o755); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceConfig(t, ws, `{"mounts": [{"host": "`+host+`", "at": "/ctx/hostfact", "mode": "ro"}]}`)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)
	if a := traceOneAttach(t, ws, nil).attrs["launch.probe.config"]; a["receipt"] != "hit" {
		t.Fatalf("launch.probe.config: %v, want a match", a)
	}
	if err := os.RemoveAll(host); err != nil {
		t.Fatal(err)
	}
	const name = "TestAttachReceiptHostFactOutputIsUnchanged"
	match := normAttachRun(attachThroughRun(t, ws, nil), name)
	if err := os.Remove(attachReceiptPath(tree)); err != nil {
		t.Fatal(err)
	}
	full := normAttachRun(attachThroughRun(t, ws, nil), name)
	if match.stdout != full.stdout || match.stderr != full.stderr || match.execArgv != full.execArgv {
		t.Fatalf("a match changed the host-fact output:\nmatch stdout=%q stderr=%q\nfull  stdout=%q stderr=%q",
			match.stdout, match.stderr, full.stdout, full.stderr)
	}
}

// receiptSourceFixture adds a real repository to an already running jail's selection.
func receiptSourceFixture(t *testing.T, clone, repoSources bool) (ws, tree, repo string) {
	t.Helper()
	home, ws, tree, _ := attachStagingFixture(t)
	repo = filepath.Join(t.TempDir(), "sourcepack")
	fpMust(t, os.MkdirAll(repo, 0o755))
	fpGit(t, repo, "init", "-q", "-b", "main")
	manifest := "name = \"sourcepack\"\ndescription = \"source pack\"\n"
	if repoSources {
		manifest += "[[files]]\nfrom = \"//shared\"\nto = \"claude/config\"\n"
	}
	fpMust(t, os.MkdirAll(filepath.Join(repo, "packs/demo"), 0o755))
	fpWrite(t, filepath.Join(repo, "packs/demo/pack.toml"), manifest)
	fpWrite(t, filepath.Join(repo, "shared/data"), "initial")
	fpWrite(t, filepath.Join(repo, "single"), "single")
	fpGit(t, repo, "add", "-A")
	fpGit(t, repo, "commit", "-qm", "initial")
	receiptSourceConfig(t, home, repo, true, clone)
	// The mirror is fetched up front, so the first launch reads a downloaded pack.
	a, err := packsrc.Parse("git+https://github.com/example/sourcepack?ref=main")
	fpMust(t, err)
	store := &packsrc.Store{Dir: paths.PacksDir()}
	commit, err := store.Sync(a)
	fpMust(t, err)
	_, err = store.Materialize(a, commit)
	fpMust(t, err)
	// The pin the install writes beside the user config: a fetched pack's config verdict is keyed
	// on it, so without it no receipt is ever stored for the launch.
	lockPath := packsrc.LockPath(paths.UserConfigPath())
	lock, err := packsrc.LoadLock(lockPath)
	fpMust(t, err)
	lock.Set(packsrc.LockEntry{Name: "sourcepack", Source: "git+https://github.com/example/sourcepack?ref=main", Commit: commit, Ref: "main"})
	fpMust(t, lock.Save(lockPath))
	if clone {
		entries, problems, err := config.LoadPackEntries()
		fpMust(t, err)
		if len(problems) > 0 {
			t.Fatal(problems)
		}
		s := &packsrc.Store{Dir: paths.PacksDir()}
		for _, e := range entries {
			if e.Local != "" {
				fpMust(t, s.SaveLocalCopyRecord(packsrc.LocalCopyDecision{Name: e.Name, Clone: repo, Ref: "main", Copy: packsrc.CopyWorkingTree}))
			}
		}
	}
	return ws, tree, repo
}

// receiptLocalFixture is receiptSourceFixture for a plain local pack: a directory the user names,
// read in place, with its repo-relative sources read from the repository root.
func receiptLocalFixture(t *testing.T, repoSources bool) (ws, tree, repo string) {
	t.Helper()
	home, ws, tree, _ := attachStagingFixture(t)
	repo = filepath.Join(t.TempDir(), "sourcepack")
	fpMust(t, os.MkdirAll(filepath.Join(repo, "packs/demo"), 0o755))
	manifest := "name = \"sourcepack\"\ndescription = \"source pack\"\n"
	if repoSources {
		manifest += "[[files]]\nfrom = \"//shared\"\nto = \"claude/config\"\n"
	}
	fpWrite(t, filepath.Join(repo, "packs/demo/pack.toml"), manifest)
	fpWrite(t, filepath.Join(repo, "shared/data"), "initial")
	fpWrite(t, filepath.Join(repo, "single"), "single")
	receiptSourceConfig(t, home, repo, false, false)
	return ws, tree, repo
}

func receiptSourceConfig(t *testing.T, home, repo string, git, clone bool) {
	t.Helper()
	if git {
		fpWrite(t, filepath.Join(home, ".gitconfig"), "[url \""+repo+"\"]\n\tinsteadOf = https://github.com/example/sourcepack\n")
	}
	if err := os.Remove(filepath.Join(home, ".config/yolo-jail/config.jsonc")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, ".config/yolo-jail/config.toml")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if !git {
		fpWrite(t, filepath.Join(home, ".config/yolo-jail/config.toml"), `packs = ["yolo/claude", "yolo/pi", {local = "`+repo+`", subdir = "packs/demo"}]`)
		return
	}
	// The config accepts only owner/repository git URLs: the URL names a GitHub address that git
	// rewrites to the fixture repository (receiptGitRewrite), so no network is touched.
	entry := `{ git = "https://github.com/example/sourcepack", ref = "main", subdir = "packs/demo"`
	if clone {
		entry += `, local = "` + repo + `"`
	}
	fpWrite(t, filepath.Join(home, ".config/yolo-jail/config.toml"), `packs = ["yolo/claude", "yolo/pi", `+entry+` }]`)
}

func TestAttachReceiptMatchesEveryPackSource(t *testing.T) {
	skillGlobalsRestored(t)
	for _, clone := range []bool{false, true} {
		t.Run(fmt.Sprint("clone=", clone), func(t *testing.T) {
			ws, tree, _ := receiptSourceFixture(t, clone, false)
			laterReceiptClock(t)
			traceOneAttach(t, ws, nil)
			if _, reason := readAttachReceipt(tree); reason != "" {
				t.Fatalf("first attach receipt: %s", reason)
			}
			got := traceOneAttach(t, ws, nil)
			if a := got.attrs["attach.fast_pack_path"]; a["receipt"] != "hit" {
				t.Fatalf("second attach: %v", a)
			}
		})
	}
}

func TestAttachReceiptMissesOnRepoRelativeEdit(t *testing.T) {
	skillGlobalsRestored(t)
	for _, clone := range []bool{false, true} {
		t.Run(fmt.Sprint("clone=", clone), func(t *testing.T) {
			var ws, repo string
			if clone {
				ws, _, repo = receiptSourceFixture(t, true, true)
			} else {
				ws, _, repo = receiptLocalFixture(t, true)
			}
			laterReceiptClock(t)
			traceOneAttach(t, ws, nil)
			if a := traceOneAttach(t, ws, nil).attrs["attach.fast_pack_path"]; a["receipt"] != "hit" {
				t.Fatalf("unchanged: %v", a)
			}
			fpWrite(t, filepath.Join(repo, "shared/data"), "edited")
			if clone {
				fpGit(t, repo, "add", "-A")
				fpGit(t, repo, "commit", "-qm", "shared edit")
			}
			got := traceOneAttach(t, ws, nil)
			if a := got.attrs["attach.fast_pack_path"]; a["receipt"] != "miss" || a["receipt_reason"] != "local-packs" {
				t.Fatalf("changed: %v", a)
			}
			if got.starts["attach.fast_pack_path.resolve_configured"] != 1 {
				t.Fatal("miss skipped resolution")
			}
		})
	}
}

func TestAttachReceiptStampCoversRepoRelativeSources(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		clone, equal, missing bool
		change                func(*testing.T, string)
	}{
		{"local edit", false, false, false, func(t *testing.T, r string) { fpWrite(t, filepath.Join(r, "shared/data"), "edited") }},
		{"local removal", false, false, true, func(t *testing.T, r string) { fpMust(t, os.RemoveAll(filepath.Join(r, "shared"))) }},
		{"clone edit", true, false, false, func(t *testing.T, r string) { fpWrite(t, filepath.Join(r, "shared/data"), "edited") }},
		{"clone executable", true, false, false, func(t *testing.T, r string) {
			fpMust(t, os.Chmod(filepath.Join(r, "single"), 0o755))
			fpWrite(t, filepath.Join(r, "packs/demo/pack.toml"), "name = \"sourcepack\"\n[[files]]\nfrom = \"//single\"\nto = \"claude/config\"\n")
		}},
		{"clone manifest", true, false, false, func(t *testing.T, r string) {
			fpWrite(t, filepath.Join(r, "packs/demo/pack.toml"), "name = \"sourcepack\"\n[[files]]\nfrom = \"//single\"\nto = \"claude/config\"\n")
		}},
		{"clone unrelated", true, true, false, func(t *testing.T, r string) { fpWrite(t, filepath.Join(r, "unrelated"), "edited") }},
		{"clone removal", true, false, true, func(t *testing.T, r string) { fpMust(t, os.RemoveAll(filepath.Join(r, "shared"))) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ws, tree, repo string
			if strings.HasPrefix(tc.name, "local") {
				ws, tree, repo = receiptLocalFixture(t, true)
			} else {
				ws, tree, repo = receiptSourceFixture(t, tc.clone, true)
			}
			o, cname := receiptOptions(t, ws)
			before := stampNow(t, o, cname, tree)
			tc.change(t, repo)
			if tc.clone && tc.name != "clone manifest" {
				fpGit(t, repo, "add", "-A")
				fpGit(t, repo, "commit", "-qm", "change")
			}
			if tc.missing {
				o, cname = receiptOptions(t, ws) // a fresh clone-tree memo, as a launch has
				local, clones, _, ok := stampablePacks(o.loadSharedPacks().entries)
				if ok {
					_, _, ok = o.gatherStamp(stampInputs{CName: cname, Tree: tree, Files: o.configSources.Files(), Local: local, Clones: clones})
				}
				if ok {
					t.Fatal("missing source was stampable")
				}
				return
			}
			// A fresh Options, as a launch has: the clone trees are read once per attach.
			o, cname = receiptOptions(t, ws)
			after := stampNow(t, o, cname, tree)
			diff := firstStampDifference(before, after)
			if tc.equal && diff != "" {
				t.Fatalf("unrelated edit changed %s", diff)
			}
			if !tc.equal && diff == "" {
				t.Fatal("source edit did not change stamp")
			}
		})
	}
}

// TestAttachReceiptInContainerEligibleAndStamped: a nested launch inside a container may use and
// store an attach receipt because its config cache key already carries inContainer, and the
// running-jail stamp row carries inContainer so a host receipt and a nested receipt never match.
func TestAttachReceiptInContainerEligibleAndStamped(t *testing.T) {
	skillGlobalsRestored(t)
	_, ws, tree, _ := attachStagingFixture(t)
	hostOpts, cname := receiptOptions(t, ws)
	hostOpts.PathExists = func(string) bool { return false }
	nestedOpts, _ := receiptOptions(t, ws)
	nestedOpts.PathExists = func(p string) bool { return p == "/run/.containerenv" }

	if !nestedOpts.inContainer() {
		t.Fatal("nestedOpts.inContainer() = false, want true")
	}
	if !nestedOpts.receiptEligibleConfig() {
		t.Fatal("nestedOpts.receiptEligibleConfig() = false, want true")
	}
	hostStamp := stampNow(t, hostOpts, cname, tree)
	nestedStamp := stampNow(t, nestedOpts, cname, tree)
	if diff := firstStampDifference(hostStamp, nestedStamp); diff != "running-jail" {
		t.Fatalf("firstStampDifference(host, nested) = %q, want running-jail", diff)
	}
}
