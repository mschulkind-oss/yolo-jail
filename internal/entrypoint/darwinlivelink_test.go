package entrypoint

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWithLiveProgramsLinkLaysBinLiveToTheDir pins the link: ~/.yolo/bin/live points at the
// host-owned live-programs dir, and an empty dir lays nothing (LPU-D4).
func TestWithLiveProgramsLinkLaysBinLiveToTheDir(t *testing.T) {
	home := t.TempDir()
	live := filepath.Join(t.TempDir(), "live-programs")
	l := DarwinHomeLayout{Home: home}
	got := l.WithLiveProgramsLink(live)
	if len(got.Links) != 1 || got.Links[0].Path != filepath.Join(home, ".yolo", "bin", "live") || got.Links[0].Target != live {
		t.Fatalf("link = %+v, want ~/.yolo/bin/live -> %s", got.Links, live)
	}
	if n := len(l.WithLiveProgramsLink("").Links); n != 0 {
		t.Fatalf("empty dir laid %d links, want 0", n)
	}
}

// TestApplyLaysTheLiveProgramsLink pins that the link is laid on disk and re-laying it is
// idempotent, so a relaunch does not refuse its own link.
func TestApplyLaysTheLiveProgramsLink(t *testing.T) {
	home := t.TempDir()
	live := filepath.Join(t.TempDir(), "live-programs")
	if err := os.MkdirAll(live, 0o755); err != nil {
		t.Fatal(err)
	}
	l := DarwinHomeLayout{Home: home}.WithLiveProgramsLink(live)
	for i := 0; i < 2; i++ {
		if err := l.Apply(); err != nil {
			t.Fatalf("Apply call %d: %v", i, err)
		}
	}
	got, err := os.Readlink(filepath.Join(home, ".yolo", "bin", "live"))
	if err != nil || got != live {
		t.Fatalf("readlink = %q, %v; want %q", got, err, live)
	}
}
