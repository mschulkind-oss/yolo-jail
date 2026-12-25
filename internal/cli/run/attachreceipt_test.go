package run

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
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
