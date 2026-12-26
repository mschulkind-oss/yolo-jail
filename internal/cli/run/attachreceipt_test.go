package run

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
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
func TestAttachReceiptVersionMismatch(t *testing.T) {
	tree := filepath.Join(t.TempDir(), "tree")
	if err := writeAttachReceipt(tree, attachReceipt{Stamp: []receiptRow{{"config", "1"}}}); err != nil {
		t.Fatal(err)
	}
	p := attachReceiptPath(tree)
	overwrite(t, p, bytes.Replace(slurp(t, p), []byte(`"version":1`), []byte(`"version":2`), 1))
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
	local, ok := stampablePacks(sp.entries)
	if !ok {
		t.Fatal("the fixture's packs are not stampable")
	}
	rows, _, ok := o.gatherStamp(stampInputs{CName: cname, Tree: tree, Files: o.configSources.Files(), Local: local})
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
			if _, ok := stampablePacks([]config.PackEntry{tc.entry}); ok {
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
	if len(got.Stamp) != 9 || len(got.Local) != 1 || len(got.Configured) < 3 {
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
	if n := second.starts["attach.fast_pack_path.load_booted"]; n != 1 {
		t.Errorf("the booted packs were loaded %d times on a match, want 1", n)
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
