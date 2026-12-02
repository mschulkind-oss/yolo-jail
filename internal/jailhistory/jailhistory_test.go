package jailhistory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewLaunchID(t *testing.T) {
	ts := time.Date(2026, 11, 3, 3, 38, 19, 0, time.UTC)
	got := NewLaunchID(ts, "ae3a2fd4")
	want := "L-20261103T033819Z-ae3a2fd4"
	if got != want {
		t.Fatalf("NewLaunchID = %q, want %q", got, want)
	}
}

func TestAppendAndReadRoundTripAndClosedCatalogue(t *testing.T) {
	ws := t.TempDir()

	if err := Append(ws, Event{Kind: "not.in.catalogue"}); err == nil {
		t.Fatal("expected unknown kind to be rejected")
	}

	ev1 := Event{
		T:          "2026-11-03T03:38:19.100Z",
		Launch:     "L-20261103T033819Z-ae3a2fd4",
		By:         SideHost,
		Kind:       KindLaunchStarted,
		Invocation: "yolo -- claude",
	}
	ev2 := Event{
		T:       "2026-11-03T03:40:29.313Z",
		Launch:  "L-20261103T033819Z-ae3a2fd4",
		By:      SideHost,
		Kind:    KindRequestAnswered,
		ID:      "r-66da45603d63de9d13bfdb1d4427d0b3",
		Source:  "github",
		Answer:  "once",
		Via:     "on_request",
		Command: "workflow run release-request.yml",
		Next:    "run the refused command again, once",
	}
	// Write ev2 first to verify Read sorts by timestamp.
	if err := Append(ws, ev2); err != nil {
		t.Fatalf("Append ev2: %v", err)
	}
	if err := Append(ws, ev1); err != nil {
		t.Fatalf("Append ev1: %v", err)
	}

	res, err := Read(ws)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !res.Exists {
		t.Fatal("expected Exists=true")
	}
	if res.Unreadable != 0 {
		t.Fatalf("Unreadable = %d, want 0", res.Unreadable)
	}
	if len(res.Events) != 2 {
		t.Fatalf("len(Events) = %d, want 2", len(res.Events))
	}
	if res.Events[0].Kind != KindLaunchStarted || res.Events[1].Kind != KindRequestAnswered {
		t.Fatalf("unexpected order: %+v", res.Events)
	}
}

func TestReadMissingAndUnreadable(t *testing.T) {
	ws := t.TempDir()
	res, err := Read(ws)
	if err != nil {
		t.Fatalf("Read missing: %v", err)
	}
	if res.Exists || len(res.Events) != 0 {
		t.Fatalf("expected missing empty result, got %+v", res)
	}

	yoloDir := filepath.Join(ws, ".yolo")
	if err := os.MkdirAll(yoloDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "not json\n" +
		`{"t":"2026-11-03T03:38:19.100Z","launch":"L-1","by":"host","kind":"launch.started"}` + "\n" +
		`{"t":"2026-11-03T03:38:20.000Z"}` + "\n" // missing kind
	if err := os.WriteFile(filepath.Join(yoloDir, EventsFileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err = Read(ws)
	if err != nil {
		t.Fatalf("Read with unreadable: %v", err)
	}
	if !res.Exists {
		t.Fatal("expected Exists=true")
	}
	if res.Unreadable != 2 {
		t.Fatalf("Unreadable = %d, want 2", res.Unreadable)
	}
	if len(res.Events) != 1 || res.Events[0].Kind != KindLaunchStarted {
		t.Fatalf("Events = %+v", res.Events)
	}
}

func TestAppendTruncatesOversizedLine(t *testing.T) {
	ws := t.TempDir()
	big := strings.Repeat("x", MaxLineBytes*2)
	err := Append(ws, Event{
		Launch:  "L-20261103T033819Z-ae3a2fd4",
		By:      SideHost,
		Kind:    KindCallRan,
		Source:  "github",
		Command: big,
		Next:    big,
	})
	if err != nil {
		t.Fatalf("Append oversized: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(ws, ".yolo", EventsFileName))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(raw))
	if len(line) > MaxLineBytes {
		t.Fatalf("line len = %d > MaxLineBytes (%d)", len(line), MaxLineBytes)
	}
	res, err := Read(ws)
	if err != nil || len(res.Events) != 1 {
		t.Fatalf("Read = %+v, err=%v", res, err)
	}
	if !res.Events[0].Truncated {
		t.Fatal("expected Truncated=true")
	}
}

func TestAppendRefusesSymlink(t *testing.T) {
	ws := t.TempDir()
	yoloDir := filepath.Join(ws, ".yolo")
	if err := os.MkdirAll(yoloDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(target, []byte("untouched"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(yoloDir, EventsFileName)); err != nil {
		t.Fatal(err)
	}
	if err := Append(ws, Event{Kind: KindLaunchStarted}); err == nil {
		t.Fatal("expected symlink append to fail")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "untouched" {
		t.Fatalf("symlink target modified: %q", string(got))
	}
}

func TestCurrentLaunchWindow(t *testing.T) {
	events := []Event{
		{T: "2026-11-03T03:00:00.000Z", Launch: "L-1", Kind: KindLaunchStarted},
		{T: "2026-11-03T03:01:00.000Z", Launch: "L-1", Kind: KindBootReady},
		{T: "2026-11-03T03:10:00.000Z", Launch: "L-2", Kind: KindLaunchStarted},
		{T: "2026-11-03T03:11:00.000Z", Launch: "L-2", Kind: KindBootReady},
	}
	id, win := CurrentLaunchWindow(events)
	if id != "L-2" {
		t.Fatalf("launchID = %q, want L-2", id)
	}
	if len(win) != 2 || win[0].Launch != "L-2" {
		t.Fatalf("window = %+v", win)
	}
}
