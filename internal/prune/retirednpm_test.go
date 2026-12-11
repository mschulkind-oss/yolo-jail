package prune

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestPruneRetiredNpmCachesReclaimsByAge(t *testing.T) {
	ws := t.TempDir()
	npm := filepath.Join(ws, ".yolo", "home", ".npm")
	now := time.Now()
	old := filepath.Join(npm, paths.RetiredNpmCachePrefix+strconv.FormatInt(now.Add(-30*24*time.Hour).Unix(), 10))
	fresh := filepath.Join(npm, paths.RetiredNpmCachePrefix+strconv.FormatInt(now.Unix(), 10))
	live := filepath.Join(npm, "_cacache")
	for _, d := range []string{old, fresh, live} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "f"), []byte("xxxx"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, n := PruneRetiredNpmCaches([]string{ws}, RetiredNpmCacheAge, false, now)
	if n != 1 || b == 0 {
		t.Fatalf("dry run = (%d, %d), want one dir with bytes", b, n)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("dry run removed the copy")
	}
	if _, n := PruneRetiredNpmCaches([]string{ws}, RetiredNpmCacheAge, true, now); n != 1 {
		t.Fatalf("apply removed %d, want 1", n)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the aged retired copy survived --apply")
	}
	for _, d := range []string{fresh, live} {
		if _, err := os.Stat(d); err != nil {
			t.Errorf("%s was removed: %v", d, err)
		}
	}
}

// Run is the call site: deleting its retired-cache section fails this.
func TestPruneRunReclaimsRetiredNpmCaches(t *testing.T) {
	for _, apply := range []bool{false, true} {
		o, _ := baseOpts(t)
		ws := t.TempDir()
		o.Workspace = ws
		o.Apply = apply
		old := filepath.Join(ws, ".yolo", "home", ".npm",
			paths.RetiredNpmCachePrefix+strconv.FormatInt(o.Now().Add(-30*24*time.Hour).Unix(), 10))
		if err := os.MkdirAll(old, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(old, "f"), []byte("xxxx"), 0o644); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		o.Out = &buf
		Run(o)
		verb := "would remove"
		if apply {
			verb = "removed"
		}
		if !bytes.Contains(buf.Bytes(), []byte("Retired npm caches")) || !bytes.Contains(buf.Bytes(), []byte(verb+": ")) {
			t.Errorf("apply=%v: no retired-cache report:\n%s", apply, buf.String())
		}
		_, err := os.Stat(old)
		if apply == (err == nil) {
			t.Errorf("apply=%v: stat err=%v", apply, err)
		}
	}
}
