package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// pinFixture is a temp capture store holding one stored entry, with the pin verbs pointed at it.
func pinFixture(t *testing.T) (*capture.Store, string) {
	t.Helper()
	store := &capture.Store{Dir: t.TempDir()}
	entry := admitBuildFixture(t, store, "pin1", "tool", "src", "", "rev1", "recipe", "bytes", time.Now())
	old := captureStoreForPins
	captureStoreForPins = func() *capture.Store { return store }
	t.Cleanup(func() { captureStoreForPins = old })
	return store, entry.Key
}

func runPinVerb(args ...string) (int, string, string) {
	var out, errw bytes.Buffer
	rc := captureHost(args, &out, &errw, false)
	return rc, out.String(), errw.String()
}

func TestCapturePinUnpinListRoundTrip(t *testing.T) {
	store, key := pinFixture(t)

	if rc, out, _ := runPinVerb("pins"); rc != 0 || !strings.Contains(out, "no durable pins") {
		t.Fatalf("empty pins = %d %q", rc, out)
	}
	if rc, out, errw := runPinVerb("pin", key, "keep", "for", "release"); rc != 0 || !strings.Contains(out, "pinned "+key) {
		t.Fatalf("pin = %d %q %q", rc, out, errw)
	}
	if pinned, err := store.IsPinned(key); err != nil || !pinned {
		t.Fatalf("store does not hold the pin: %v %v", pinned, err)
	}
	if _, out, _ := runPinVerb("pins"); !strings.Contains(out, key+"\tpinned") {
		t.Fatalf("pins = %q", out)
	}
	if rc, out, _ := runPinVerb("unpin", key); rc != 0 || !strings.Contains(out, "unpinned "+key) {
		t.Fatalf("unpin = %d %q", rc, out)
	}
	if pinned, _ := store.IsPinned(key); pinned {
		t.Fatal("unpin left the pin")
	}
	if _, out, _ := runPinVerb("pins", "--all"); !strings.Contains(out, key+"\tunpinned") {
		t.Fatalf("pins --all = %q", out)
	}
	if rc, out, _ := runPinVerb("unpin", key); rc != 0 || !strings.Contains(out, "was not pinned") {
		t.Fatalf("a second unpin is a quiet no-op: %d %q", rc, out)
	}
}

func TestCapturePinRefusesUnknownAndInvalidKeysWithANextStep(t *testing.T) {
	pinFixture(t)
	for _, key := range []string{"no-such-key", "../escape", "a/b", ".."} {
		rc, _, errw := runPinVerb("pin", key)
		if rc != 1 || !strings.Contains(errw, "yolo capture pins --all") {
			t.Errorf("pin %q = %d %q, want a refusal naming `yolo capture pins --all`", key, rc, errw)
		}
	}
	if rc, _, errw := runPinVerb("unpin", "no-such-key"); rc != 1 || !strings.Contains(errw, "yolo capture pins") {
		t.Errorf("unpin unknown = %d %q", rc, errw)
	}
	if rc, _, errw := runPinVerb("pin"); rc != 2 || !strings.Contains(errw, "yolo capture pins --all") {
		t.Errorf("bare pin = %d %q", rc, errw)
	}
}

func TestCapturePinnedKeyIsNeverEvictedByPressureAndShowsInAccounting(t *testing.T) {
	store, key := pinFixture(t)
	if rc, _, errw := runPinVerb("pin", key); rc != 0 {
		t.Fatal(errw)
	}
	snap, err := measureCaptureStore(store)
	if err != nil {
		t.Fatal(err)
	}
	for i := range snap.Entries {
		snap.Entries[i].LastUse = time.Now().Add(-365 * 24 * time.Hour)
		snap.Entries[i].LastUseKnown = true
	}
	p := storegc.DefaultPolicy()
	p.HighBytes, p.TargetBytes = 1, 0
	plan := storegc.PlanPass(snap, p, time.Now())
	for _, a := range plan.Actions {
		if a.Key == key {
			t.Fatalf("pressure retired the pinned key: %+v", a)
		}
	}
	if plan.Accounting.PinnedKeys != 1 || plan.Accounting.PinnedBytes == 0 {
		t.Fatalf("the pin is not in accounting: %+v", plan.Accounting)
	}
	if err := store.Unpin(context.Background(), key); err != nil {
		t.Fatal(err)
	}
}
