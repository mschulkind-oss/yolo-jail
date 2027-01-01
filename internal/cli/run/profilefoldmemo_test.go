package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// memoTestConfig is a config whose profile fold has something to fold: a profile key naming claude.
func memoTestConfig(t *testing.T, extra string) *jsonx.OrderedMap {
	t.Helper()
	src := `{"agents": ["claude"], "profile": {"claude": "bedrock"}` + extra + `}`
	v, err := jsonx.Decode([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return v.(*jsonx.OrderedMap)
}

func memoTestOptions(t *testing.T) *Options {
	t.Helper()
	o := goldenOptions("/ws", t.TempDir())
	o.ensureProfileMemo()
	return o
}

func foldTable(t *testing.T, table *jsonx.OrderedMap) string {
	t.Helper()
	s, err := jsonx.DumpsCompact(table)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestProfileFoldMemoHitsOnEqualInputs(t *testing.T) {
	o := memoTestOptions(t)
	packs := claudePackFixture(t)
	cfg := memoTestConfig(t, "")
	first := o.profileFold(cfg, packs)
	second := o.profileFold(memoTestConfig(t, ""), packs)
	if o.profileMemo.computes != 1 {
		t.Fatalf("equal inputs folded %d times, want one fold and one memo hit", o.profileMemo.computes)
	}
	if foldTable(t, first.Table) != foldTable(t, second.Table) {
		t.Fatalf("memo hit returned a different table")
	}
}

func TestProfileFoldMemoMissesWhenAnInputChanges(t *testing.T) {
	packs := claudePackFixture(t)
	cases := map[string]func(o *Options, cfg **jsonx.OrderedMap, ps *[]*packload.Pack){
		"runtime": func(o *Options, _ **jsonx.OrderedMap, _ *[]*packload.Pack) { o.runtime = "apple-container" },
		"config": func(_ *Options, cfg **jsonx.OrderedMap, _ *[]*packload.Pack) {
			*cfg = memoTestConfig(t, `, "profile_note": "changed"`)
		},
		"-p flag": func(o *Options, _ **jsonx.OrderedMap, _ *[]*packload.Pack) { o.ProfileName = "zai" },
		"pack declaration": func(_ *Options, _ **jsonx.OrderedMap, ps *[]*packload.Pack) {
			changed := *(*ps)[0]
			decl := *changed.Decl
			decl.LegacySpellings = append([]string(nil), decl.LegacySpellings...)
			decl.LegacySpellings = append(decl.LegacySpellings, "changed-spelling")
			changed.Decl = &decl
			out := append([]*packload.Pack{&changed}, (*ps)[1:]...)
			*ps = out
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			o := memoTestOptions(t)
			cfg := memoTestConfig(t, "")
			ps := append([]*packload.Pack(nil), packs...)
			o.profileFold(cfg, ps)
			mutate(o, &cfg, &ps)
			o.profileFold(cfg, ps)
			if o.profileMemo.computes != 2 {
				t.Fatalf("changed %s folded %d times in total, want 2 (a miss)", name, o.profileMemo.computes)
			}
		})
	}
}

func TestProfileFoldMemoIsSharedWithTheEarlyCheckCopy(t *testing.T) {
	o := goldenOptions("/ws", t.TempDir())
	o.ensureProfileMemo()
	probe := *o
	cfg := memoTestConfig(t, "")
	packs := claudePackFixture(t)
	probe.profileFold(cfg, packs)
	o.profileFold(cfg, packs)
	if o.profileMemo.computes != 1 {
		t.Fatalf("the launch folded again after the early check's copy did (%d folds)", o.profileMemo.computes)
	}
}

func TestProfileFoldMemoReturnsACopy(t *testing.T) {
	o := memoTestOptions(t)
	cfg := memoTestConfig(t, "")
	packs := claudePackFixture(t)
	want := foldTable(t, o.profileFold(cfg, packs).Table)
	got := o.profileFold(cfg, packs)
	got.Table.Set("claude", "mutated")
	got.Table.Set("injected", "x")
	got.Origins["injected"] = got.Origins["claude"]
	got.Whole = append(got.Whole, "mutated")
	if again := foldTable(t, o.profileFold(cfg, packs).Table); again != want {
		t.Fatalf("mutating a returned fold changed the memo: got %s, want %s", again, want)
	}
}

func TestProfileFoldKeyCoversEachPackDeclaration(t *testing.T) {
	o := memoTestOptions(t)
	packs := claudePackFixture(t)
	a, ok := o.profileFoldKey(memoTestConfig(t, ""), packs)
	if !ok {
		t.Fatal("key refused for real packs")
	}
	renamed := *packs[0]
	renamed.Name = "renamed-" + renamed.Name
	b, _ := o.profileFoldKey(memoTestConfig(t, ""), append([]*packload.Pack{&renamed}, packs[1:]...))
	if a == b {
		t.Fatal("a pack under another name shares the memo key")
	}
	var empty packdecl.Manifest
	withEmpty := *packs[0]
	withEmpty.Decl = &empty
	c, _ := o.profileFoldKey(memoTestConfig(t, ""), append([]*packload.Pack{&withEmpty}, packs[1:]...))
	if a == c {
		t.Fatal("a pack with another declaration shares the memo key")
	}
}

// The early check and the launch both read env_sources from the file on every call: an edit made
// while config approval waits is seen by the next composition, memo or not.
func TestComposePackChannelReReadsTheEnvFileEachCall(t *testing.T) {
	o := goldenOptions("/ws", t.TempDir())
	o.ensureProfileMemo()
	envFile := filepath.Join(t.TempDir(), "live.env")
	if err := os.WriteFile(envFile, []byte("YOLO_MEMO_TEST=first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := memoTestConfig(t, `, "env_sources": ["`+envFile+`"]`)
	packs := claudePackFixture(t)
	read := func() string {
		t.Helper()
		ch, err := o.composePackChannel(cfg, packs, nil)
		if err != nil {
			t.Fatal(err)
		}
		v, _ := ch.userEnv.Values().Get("YOLO_MEMO_TEST")
		s, _ := v.(string)
		return s
	}
	if got := read(); got != "first" {
		t.Fatalf("first composition read %q, want first", got)
	}
	if err := os.WriteFile(envFile, []byte("YOLO_MEMO_TEST=second\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != "second" {
		t.Fatalf("second composition read %q, want the edited file's second", got)
	}
}
