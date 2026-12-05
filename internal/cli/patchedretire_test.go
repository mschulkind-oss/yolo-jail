package cli

// patchedretire_test.go pins that a patched fork's writer retirement (reapOthers/reapOne) runs
// through the capture store's one guarded retirement protocol: an earlier move's interrupted
// retirement is continued by the next move, and a build another jail was handed is never
// removed by that continuation.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func admitForkBuild(t *testing.T, s *capture.Store, id, body string) *capture.Entry {
	t.Helper()
	staged, err := s.Stage(id)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(staged, "out")
	if err := os.MkdirAll(filepath.Join(out, "tree"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "tree", "b"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capture.ManifestPath(out), []byte(`{"schema":1,"home":"/home/agent","platform":"linux/amd64","refScan":"x","relocatable":true,"entries":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	e, pub, err := s.AdmitEntryWithPublication(context.Background(), out, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"schema":1,"kind":"build","bin":"b","declared":"https://example.com/src","resolved":%q,"sha256":%q,"platform":"linux/amd64","fork":"p/b","revision":"r1","recipe":"c","act":"record","time":"2026-12-01T10:00:00Z"}`+"\n",
		e.Key, capture.DigestHash(e.Digest))
	if err := os.WriteFile(capture.ReceiptsPath(e.Root), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pub.Release(); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestWriterRetirementResumesAnInterruptedRetirement(t *testing.T) {
	home := testtmp.ShortDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	store := &capture.Store{Dir: t.TempDir()}
	keep := admitForkBuild(t, store, "keep", "KEEP")
	lost := admitForkBuild(t, store, "lost", "LOST")
	// An earlier move was interrupted: the intent is durable and the marker gone.
	res, err := store.RetireEntryBudgeted(context.Background(), lost.Key, capture.RetireOptions{Budget: 2})
	if err != nil || !res.Authorized || res.Done {
		t.Fatalf("setup: %+v %v", res, err)
	}
	a := &advance{f: packload.Fork{Pack: "p", Bin: "b"}, o: advanceOptions{platform: "linux/amd64"}, store: store}
	a.reapOthers(keep.Key)
	if _, err := os.Stat(capture.TreeDir(lost.Root)); !os.IsNotExist(err) {
		t.Fatalf("the interrupted retirement's payload survived the next move: %v", err)
	}
	if keys, _ := store.RetiringKeys(); len(keys) != 0 {
		t.Fatalf("retirement left an intent behind: %v", keys)
	}
	if _, err := store.Resolve(keep.Key); err != nil {
		t.Fatalf("the kept build left the store: %v", err)
	}
}
