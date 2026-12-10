package packsrc

import (
	"context"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A WAIT ON A SIBLING IN THIS PROCESS IS SILENT ON A DEFAULT VIEW until it outlasts the slow threshold, and
// --verbose (YOLO_VERBOSE) announces it at once. Red with the waitNotice gate removed.
func TestSameProcessLockWaitIsQuietUntilSlow(t *testing.T) {
	t.Setenv(paths.VerboseEnv, "")
	path := t.TempDir() + "/x.lock"
	hold, err := flockPath(path, "x", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hold()

	prev := sameProcessWaitNoticeAfter
	defer func() { sameProcessWaitNoticeAfter = prev }()

	// Fast wait: the holder lets go before the threshold, so nothing is said.
	sameProcessWaitNoticeAfter = time.Hour
	said := make(chan string, 4)
	go func() { time.Sleep(100 * time.Millisecond); hold() }()
	unlock, err := flockPath(path, "x", func(l string) { said <- l })
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	select {
	case l := <-said:
		t.Errorf("a fast same-process wait said %q on the default view", l)
	default:
	}

	// Slow wait: the threshold passes while the lock is held, so the line is said.
	hold2, err := flockPath(path, "x", nil)
	if err != nil {
		t.Fatal(err)
	}
	sameProcessWaitNoticeAfter = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { <-said; cancel() }()
	if _, err := flockPathContext(ctx, path, "x", func(l string) { said <- l }); err == nil {
		t.Fatal("lock granted while held")
	}
	hold2()
}
