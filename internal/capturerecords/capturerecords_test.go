package capturerecords

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
)

func TestReadFiltersByActKindAndKey(t *testing.T) {
	dir := t.TempDir()
	key := "deadbeef01234567"
	entryDir := filepath.Join(dir, key)
	if err := os.MkdirAll(entryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "" +
		`{"schema":1,"kind":"capture","bin":"claude","declared":"https://example.com","resolved":"` + key + `","sha256":"abc","bytes":10,"platform":"linux/amd64","compatibility":"compat1","act":"record","time":"2026-12-01T10:00:00Z"}` + "\n" +
		`{"schema":1,"kind":"capture","bin":"claude","declared":"https://example.com","resolved":"otherkey00000000","sha256":"abc","bytes":10,"platform":"linux/amd64","act":"record","time":"2026-12-01T10:00:00Z"}` + "\n" +
		`{"schema":1,"kind":"capture","bin":"claude","declared":"https://example.com","resolved":"` + key + `","sha256":"abc","bytes":10,"platform":"linux/amd64","act":"materialize","time":"2026-12-01T11:00:00Z"}` + "\n" +
		`{"schema":1,"kind":"build","bin":"pi","declared":"git+https://example.com/repo","resolved":"` + key + `","sha256":"def","bytes":20,"platform":"linux/amd64+host","revision":"rev1","recipe":"rec1","fork":"f/pi","series":"s1","patch_branch":"pb1","tree":"t1","tag":"v1","version":"1.0","act":"record","time":"2026-12-01T12:00:00Z"}` + "\n" +
		`not valid json` + "\n"
	if err := os.WriteFile(capture.ReceiptsPath(entryDir), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	recs, err := Read(entryDir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if len(recs) != 2 {
		t.Fatalf("Read got %d records, want 2: %+v", len(recs), recs)
	}
	if recs[0].Bin != "claude" || recs[0].Compatibility != "compat1" || recs[0].Platform != "linux/amd64" {
		t.Errorf("capture record mismatch: %+v", recs[0])
	}
	if recs[1].Bin != "pi" || recs[1].Source != "git+https://example.com/repo" || recs[1].Fork != "f/pi" || recs[1].Series != "s1" || recs[1].PatchBranch != "pb1" || recs[1].Platform != "linux/amd64+host" {
		t.Errorf("build record mismatch: %+v", recs[1])
	}

	floorRecs, err := FloorRead(entryDir)
	if err != nil {
		t.Fatalf("FloorRead: %v", err)
	}
	if floorRecs[1].Platform != "linux/amd64" {
		t.Errorf("FloorRead did not strip +host: %q", floorRecs[1].Platform)
	}

	absent, err := Read(filepath.Join(dir, "missing"))
	if err != nil || len(absent) != 0 {
		t.Errorf("absent Read = (%v, %v), want (nil, nil)", absent, err)
	}
}
