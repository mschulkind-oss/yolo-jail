package prune

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/clipimage"
)

func TestPruneCommandSweepsPastedImageStore(t *testing.T) {
	ws := t.TempDir()
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-clipimage.MaxAge - time.Hour)
	payload := []byte("0123456789abcdef")
	oldName, err := clipimage.Save(ws, payload, oldTime, bytes.NewReader([]byte{1, 2, 3, 4}))
	if err != nil {
		t.Fatal(err)
	}
	freshName, err := clipimage.Save(ws, payload, now, bytes.NewReader([]byte{5, 6, 7, 8}))
	if err != nil {
		t.Fatal(err)
	}

	fakeExec := func(argv []string, _ time.Duration) ProbeResult {
		// Return one live container whose workspace mount is ws so FindYoloWorkspaces discovers it.
		if len(argv) >= 2 && argv[1] == "ps" {
			return ProbeResult{Stdout: "yolo-test\n", Ran: true}
		}
		if len(argv) >= 2 && argv[1] == "inspect" {
			return ProbeResult{Stdout: `[{"Destination":"/workspace","Source":"` + ws + `"}]`, Ran: true}
		}
		return ProbeResult{Ran: true}
	}

	// 1. Dry-run reports would remove and leaves file on disk.
	var dryOut bytes.Buffer
	opts, _ := baseOpts(t)
	opts.Exec = fakeExec
	opts.Out = &dryOut
	opts.Now = func() time.Time { return now }
	opts.CacheAge = 30
	if rc := Run(opts); rc != 0 {
		t.Fatalf("dry-run rc = %d, out:\n%s", rc, dryOut.String())
	}
	if !strings.Contains(dryOut.String(), "Pasted image store") || !strings.Contains(dryOut.String(), "would remove:") {
		t.Errorf("dry-run output missing pasted image store section:\n%s", dryOut.String())
	}
	if _, err := os.Stat(filepath.Join(clipimage.StoreDir(ws), oldName)); err != nil {
		t.Fatalf("dry-run deleted %s: %v", oldName, err)
	}

	// 2. --apply removes the expired file and keeps the fresh one.
	var applyOut bytes.Buffer
	opts.Apply = true
	opts.Out = &applyOut
	if rc := Run(opts); rc != 0 {
		t.Fatalf("apply rc = %d, out:\n%s", rc, applyOut.String())
	}
	if !strings.Contains(applyOut.String(), "Pasted image store") || !strings.Contains(applyOut.String(), "removed:") {
		t.Errorf("apply output missing pasted image store removal:\n%s", applyOut.String())
	}
	if _, err := os.Stat(filepath.Join(clipimage.StoreDir(ws), oldName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("apply kept expired %s: %v", oldName, err)
	}
	if _, err := os.Stat(filepath.Join(clipimage.StoreDir(ws), freshName)); err != nil {
		t.Fatalf("apply deleted fresh %s: %v", freshName, err)
	}
}
