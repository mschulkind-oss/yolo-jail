package entrypoint

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// TestLoadJailPacksParsesOncePerKey pins CBT-D3: a second call with the same inputs reads
// nothing, and a changed input (the key) reads again.
func TestLoadJailPacksParsesOncePerKey(t *testing.T) {
	old := loadJailPacksOverride
	t.Cleanup(func() { loadJailPacksOverride = old })
	reads := 0
	loadJailPacksOverride = func(root, ws string, _ *packdecl.InstructionsSelection) ([]*packload.Pack, []string, []string, error) {
		reads++
		return []*packload.Pack{{}}, nil, nil, nil
	}
	e := NewEnv(map[string]string{"JAIL_HOME": t.TempDir(), "YOLO_PACK_ROOT": "/a"})
	first, err := LoadJailPacks(e)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := LoadJailPacks(e)
	if reads != 1 || first[0] != second[0] {
		t.Fatalf("same key must parse once and share the result: reads=%d", reads)
	}
	e.Vars["YOLO_PACK_ROOT"] = "/b"
	if _, err := LoadJailPacks(e); err != nil || reads != 2 {
		t.Fatalf("a changed YOLO_PACK_ROOT must read again: reads=%d err=%v", reads, err)
	}
}
