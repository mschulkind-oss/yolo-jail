package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturegc"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/stores"
	"github.com/mschulkind-oss/yolo-jail/internal/hostcas"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// storegc_test.go exercises the observable automatic store maintenance acceptance criteria
// (docs/design/automatic-store-gc.md#observable-acceptance) offline/nested against isolated
// temporary stores and workspaces.
//
// Platform verification boundary (host/CI-only, never claimed from nested jail tests):
//   - Native macOS `launchd` user agent firing (`~/Library/LaunchAgents/`).
//   - Real Linux `systemd --user` timer firing (`~/.config/systemd/user/`).
//   - Real rootless subordinate-UID cleanup (`Store.InNamespace` on a rootless host).

func admitTestCapture(t *testing.T, store *capture.Store, id, bin, compat string, payloadBytes int, at time.Time) (*capture.Entry, *capture.Obligation) {
	t.Helper()
	staged, err := store.Stage(id)
	if err != nil {
		t.Fatalf("Stage(%q): %v", id, err)
	}
	contentDir := filepath.Join(staged, "tree", "bin")
	if err := os.MkdirAll(contentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("x"), payloadBytes)
	if err := os.WriteFile(filepath.Join(contentDir, bin+"-"+id), payload, 0o755); err != nil {
		t.Fatal(err)
	}
	m := capture.Manifest{
		Schema:   capture.ManifestSchema,
		Home:     "/home/agent",
		Platform: "linux/amd64",
		Surfaces: []string{".local"},
		Entries: []capture.ManifestEntry{
			{Path: "bin/" + bin + "-" + id, Kind: capture.KindFile, Mode: "0755", Size: int64(len(payload))},
		},
	}
	if err := capture.WriteManifest(staged, &m); err != nil {
		t.Fatalf("WriteManifest(%q): %v", id, err)
	}
	entry, pub, err := store.AdmitEntryWithPublication(context.Background(), staged, nil, nil)
	if err != nil {
		t.Fatalf("AdmitEntryWithPublication(%q): %v", id, err)
	}
	if err := store.RecordVerifiedUseAt(context.Background(), entry.Key, at, 0); err != nil {
		t.Fatalf("RecordVerifiedUseAt(%q): %v", entry.Key, err)
	}
	return entry, pub
}

func appendCaptureReceipt(t *testing.T, entry *capture.Entry, bin, compat string, at time.Time) {
	t.Helper()
	rec := map[string]any{
		"schema":        1,
		"kind":          capturerecords.ReceiptKindCapture,
		"act":           capturerecords.ReceiptActRecord,
		"resolved":      entry.Key,
		"bin":           bin,
		"platform":      "linux/amd64",
		"compatibility": compat,
		"time":          at.UTC().Format(capturerecords.ReceiptTimeLayout),
	}
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	path := capture.ReceiptsPath(entry.Root)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
}

func runHostYoloCLI(t *testing.T, home, dir string, args ...string) result {
	t.Helper()
	if yoloBin == "" {
		t.Fatalf("runHostYoloCLI called with empty yoloBin")
	}
	cmd := exec.Command(yoloBin, args...)
	cmd.Dir = dir
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if name == "HOME" || name == "YOLO_VERSION" || strings.HasPrefix(name, "YOLO_TEST_") || slices.Contains(staleInheritedLaunchEnv, name) {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "HOME="+home, "TERM=dumb")
	cmd.Env = env
	awaitDetachedWriters(t, dir, home)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	rc := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			rc = exitErr.ExitCode()
		} else {
			t.Fatalf("exec %v: %v", args, err)
		}
	}
	return result{rc: rc, stdout: stdout.String(), stderr: stderr.String()}
}

func TestStoreGCIdleBacklogDrain(t *testing.T) {
	t.Log("host/CI-only verification: native macOS launchd firing, real Linux systemd --user timer firing, and real rootless subordinate-UID cleanup are not exercised in nested tests")

	store := &capture.Store{Dir: resolvedTempDir(t)}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// Admit two captures for the same identity so the older one is superseded, plus one
	// unpinned unused capture.
	oldSuperseded, pub1 := admitTestCapture(t, store, "superseded-old", "tool", "compat-a", 128, now.Add(-10*24*time.Hour))
	appendCaptureReceipt(t, oldSuperseded, "tool", "compat-a", now.Add(-10*24*time.Hour))
	if err := pub1.Release(); err != nil {
		t.Fatal(err)
	}

	winner, pub2 := admitTestCapture(t, store, "winner", "tool", "compat-a", 128, now.Add(-1*time.Hour))
	appendCaptureReceipt(t, winner, "tool", "compat-a", now.Add(-1*time.Hour))
	if err := pub2.Release(); err != nil {
		t.Fatal(err)
	}

	recentUnused, pub3 := admitTestCapture(t, store, "recent-unused", "other", "compat-b", 128, now.Add(-10*24*time.Hour))
	appendCaptureReceipt(t, recentUnused, "other", "compat-b", now.Add(-10*24*time.Hour))
	if err := pub3.Release(); err != nil {
		t.Fatal(err)
	}

	// Empty store plan is a quiet no-op.
	if emptyPlan := storegc.PlanPass(storegc.Snapshot{}, storegc.DefaultPolicy(), now); !emptyPlan.Quiet || len(emptyPlan.Actions) != 0 {
		t.Fatalf("empty store plan = %+v, want quiet no-op", emptyPlan)
	}

	// Pass 1 at `now`: superseded entry (>7d) is retired; recent unused (10d < 30d) and winner stay.
	snap1, err := capturegc.Measure(store)
	if err != nil {
		t.Fatal(err)
	}
	plan1 := storegc.PlanPass(snap1, storegc.DefaultPolicy(), now)
	if len(plan1.Actions) != 1 || plan1.Actions[0].Key != oldSuperseded.Key {
		t.Fatalf("pass 1 actions = %+v, want only %s", plan1.Actions, oldSuperseded.Key)
	}
	res, err := store.RetireEntryBudgeted(context.Background(), oldSuperseded.Key, capture.RetireOptions{Budget: 0})
	if err != nil || !res.Done {
		t.Fatalf("RetireEntryBudgeted(%s) = %+v, %v", oldSuperseded.Key, res, err)
	}

	// Pass 2 after advancing clock +25 days (no new launches): recentUnused (now 35d > 30d)
	// and winner (now 25d, still < 30d) — recentUnused becomes eligible and drains.
	later := now.Add(25 * 24 * time.Hour)
	snap2, err := capturegc.Measure(store)
	if err != nil {
		t.Fatal(err)
	}
	plan2 := storegc.PlanPass(snap2, storegc.DefaultPolicy(), later)
	var keys2 []string
	for _, a := range plan2.Actions {
		keys2 = append(keys2, a.Key)
	}
	if !slices.Contains(keys2, recentUnused.Key) {
		t.Fatalf("pass 2 actions = %v, want %s eligible after idle aging", keys2, recentUnused.Key)
	}
	if slices.Contains(keys2, winner.Key) {
		t.Fatalf("pass 2 retired %s before its 30d unused window", winner.Key)
	}
}

func TestStoreGCCompatibilityIdentityCap(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	policy := storegc.DefaultPolicy() // HighKeys=1000, TargetKeys=750

	// 1,200 distinct ordinary Compatibility winners (Superseded=false, Reconstructible=true)
	// plus staging and deletion backlog. None of the computed winners are perpetual pins (P4).
	entries := make([]storegc.Entry, 0, 1202)
	for i := range 1200 {
		entries = append(entries, storegc.Entry{
			Key:             fmt.Sprintf("compat-win-%04d", i),
			Kind:            storegc.KindComplete,
			Size:            storegc.KnownSize(1024),
			Reconstructible: true,
			Superseded:      false,
			LastUse:         now.Add(-time.Duration(i+1) * time.Minute),
			LastUseKnown:    true,
		})
	}
	entries = append(entries,
		storegc.Entry{Key: "staging-dead", Kind: storegc.KindStaging, Size: storegc.KnownSize(4096)},
		storegc.Entry{Key: "backlog-1", Kind: storegc.KindBacklog, Size: storegc.KnownSize(2048)},
	)
	// Add a durable pin on the oldest winner to prove pins are never evicted by key/byte caps.
	entries[1199].Pinned = true

	snap := storegc.Snapshot{
		Entries: entries,
		Free:    storegc.FreeSpace{Known: true, Available: 50 * storegc.GiB, Capacity: 100 * storegc.GiB},
	}
	plan := storegc.PlanPass(snap, policy, now)
	if !plan.Pressure.Keys {
		t.Fatalf("expected key-count pressure for 1200 keys > %d", policy.HighKeys)
	}
	if plan.Accounting.CaptureBytes != 1200*1024+4096+2048 {
		t.Fatalf("accounting CaptureBytes = %d, want staging + backlog + entries included", plan.Accounting.CaptureBytes)
	}
	// Policy budget caps RetirementStarts at 16 per pass; verify first batch retires backlog/staging
	// and oldest unpinned winners, never the pinned key.
	if len(plan.Actions) == 0 || len(plan.Actions) > policy.Budget.RetirementStarts {
		t.Fatalf("plan actions len = %d, want 1..%d", len(plan.Actions), policy.Budget.RetirementStarts)
	}
	for _, a := range plan.Actions {
		if a.Key == entries[1199].Key {
			t.Fatalf("durable pin %s was scheduled for eviction", a.Key)
		}
	}

	// With unbounded pass budget, key count converges down to TargetKeys (750).
	unbounded := policy
	unbounded.Budget.RetirementStarts = 2000
	unbounded.Budget.FSOps = 100000
	fullPlan := storegc.PlanPass(snap, unbounded, now)
	retiredComplete := 0
	for _, a := range fullPlan.Actions {
		if strings.HasPrefix(a.Key, "compat-win-") {
			retiredComplete++
		}
		if a.Key == entries[1199].Key {
			t.Fatalf("durable pin %s was scheduled for eviction under unbounded budget", a.Key)
		}
	}
	remaining := 1200 - retiredComplete
	if remaining != policy.TargetKeys {
		t.Fatalf("remaining complete keys = %d, want %d (TargetKeys)", remaining, policy.TargetKeys)
	}
}

func TestStoreGCConcurrentReaderAndAdmissionSafety(t *testing.T) {
	store := &capture.Store{Dir: resolvedTempDir(t)}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// 1. Paused admission: publication obligation held between AdmitEntryWithPublication and receipt append.
	pausedEntry, pubObl := admitTestCapture(t, store, "paused-admit", "tool", "compat-paused", 64, now.Add(-40*24*time.Hour))

	// 2. Active materialization reader obligation.
	matEntry, matPub := admitTestCapture(t, store, "materialize", "tool", "compat-mat", 64, now.Add(-40*24*time.Hour))
	appendCaptureReceipt(t, matEntry, "tool", "compat-mat", now.Add(-40*24*time.Hour))
	if err := matPub.Release(); err != nil {
		t.Fatal(err)
	}
	matRead, err := store.BeginRead(context.Background(), matEntry.Key, "materialize")
	if err != nil {
		t.Fatal(err)
	}

	// 3. Good-build recovery reader obligation.
	goodEntry, goodPub := admitTestCapture(t, store, "good-build", "fork", "compat-good", 64, now.Add(-40*24*time.Hour))
	appendCaptureReceipt(t, goodEntry, "fork", "compat-good", now.Add(-40*24*time.Hour))
	if err := goodPub.Release(); err != nil {
		t.Fatal(err)
	}
	goodRead, err := store.BeginRead(context.Background(), goodEntry.Key, "good-build-recovery")
	if err != nil {
		t.Fatal(err)
	}

	// 4. Lazy handed key protected via ProtectedKeys callback.
	handedEntry, handedPub := admitTestCapture(t, store, "handed-key", "fork", "compat-handed", 64, now.Add(-40*24*time.Hour))
	appendCaptureReceipt(t, handedEntry, "fork", "compat-handed", now.Add(-40*24*time.Hour))
	if err := handedPub.Release(); err != nil {
		t.Fatal(err)
	}

	opts := capture.RetireOptions{
		ProtectedKeys: func() (map[string]bool, error) {
			return map[string]bool{handedEntry.Key: true}, nil
		},
	}

	// Attempt retirement across all four via automatic RetireEntryBudgeted and manual PruneSupersededCapturesWithOptions.
	for _, key := range []string{pausedEntry.Key, matEntry.Key, goodEntry.Key, handedEntry.Key} {
		res, err := store.RetireEntryBudgeted(context.Background(), key, opts)
		if err != nil {
			t.Fatalf("RetireEntryBudgeted(%s): %v", key, err)
		}
		if res.Authorized || res.Done {
			t.Fatalf("protected key %s was retired while obligation/handed-key held: %+v", key, res)
		}
	}

	if _, err := capture.PruneSupersededCapturesWithOptions(context.Background(), store.Dir, capturerecords.Read, true, opts); err != nil {
		t.Fatalf("PruneSupersededCapturesWithOptions: %v", err)
	}
	for _, key := range []string{pausedEntry.Key, matEntry.Key, goodEntry.Key, handedEntry.Key} {
		if _, err := store.Resolve(key); err != nil {
			t.Fatalf("protected key %s missing after prune: %v", key, err)
		}
	}

	// Once obligations release, retirement is authorized and completes.
	if err := pubObl.Release(); err != nil {
		t.Fatal(err)
	}
	if err := matRead.Release(); err != nil {
		t.Fatal(err)
	}
	if err := goodRead.Release(); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{pausedEntry.Key, matEntry.Key, goodEntry.Key} {
		res, err := store.RetireEntryBudgeted(context.Background(), key, opts)
		if err != nil || !res.Done {
			t.Fatalf("RetireEntryBudgeted(%s) after release = %+v, %v", key, res, err)
		}
	}
}

func TestStoreGCCrashRestartAndProtectedOverage(t *testing.T) {
	store := &capture.Store{Dir: resolvedTempDir(t)}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	entry, pub := admitTestCapture(t, store, "crash-resume", "tool", "compat-crash", 64, now.Add(-40*24*time.Hour))
	if err := pub.Release(); err != nil {
		t.Fatal(err)
	}

	// Start retirement with tight budget (1 op) so it records durable retiring intent and stops mid-way.
	res1, err := store.RetireEntryBudgeted(context.Background(), entry.Key, capture.RetireOptions{Budget: 1})
	if err != nil {
		t.Fatalf("RetireEntryBudgeted(budget=1): %v", err)
	}
	if !res1.Authorized || res1.Done {
		t.Fatalf("expected partial authorized retirement, got %+v", res1)
	}

	// Simulate marker loss during crash.
	_ = os.Remove(filepath.Join(entry.Root, ".yolo-capture-complete"))

	// Unknown external protection error retains the retiring entry safely (P1).
	if resumedErr, err := store.ResumeRetirements(context.Background(), capture.RetireOptions{
		ProtectedKeys: func() (map[string]bool, error) {
			return nil, errors.New("runtime unavailable")
		},
	}); err == nil && len(resumedErr) != 0 {
		t.Fatalf("expected ResumeRetirements to retain retiring entry on ProtectedKeys error, resumed=%v", resumedErr)
	}
	retiring, err := store.RetiringKeys()
	if err != nil || !slices.Contains(retiring, entry.Key) {
		t.Fatalf("retiring keys after unknown error = %v (%v), want %s retained", retiring, err, entry.Key)
	}

	// Once protection check succeeds, restart recovery finishes payload cleanup.
	resumed, err := store.ResumeRetirements(context.Background(), capture.RetireOptions{Budget: 512})
	if err != nil || !slices.Contains(resumed, entry.Key) {
		t.Fatalf("ResumeRetirements = %v, %v; want %s resumed", resumed, err, entry.Key)
	}
	if _, err := store.Resolve(entry.Key); err == nil {
		t.Fatalf("expected %s to be removed after resumed retirement", entry.Key)
	}

	// Protected overage: >24 GiB protected entries (GC-D3 high water) stop discretionary Prewarm/Cache admissions,
	// allow Required builds when temporary capacity is available, and fail Required builds safely
	// when temporary capacity cannot be reserved.
	overSnap := storegc.Snapshot{
		Entries: []storegc.Entry{
			{Key: "pinned-over", Kind: storegc.KindComplete, Size: storegc.KnownSize(25 * storegc.GiB), Pinned: true, Reconstructible: true, LastUse: now, LastUseKnown: true},
		},
		Free: storegc.FreeSpace{Known: true, Available: 20 * storegc.GiB, Capacity: 100 * storegc.GiB},
	}
	coord := storegc.New(func() time.Time { return now })
	if dec := coord.Admit(overSnap, storegc.Request{Class: storegc.Prewarm, Expected: storegc.KnownSize(storegc.MiB)}); dec.Allowed || dec.Reason != storegc.RefusalProtectedOverage || dec.NextStep == "" {
		t.Fatalf("Prewarm in protected overage = %+v, want RefusalProtectedOverage with NextStep", dec)
	}
	if dec := coord.Admit(overSnap, storegc.Request{Class: storegc.Cache, Expected: storegc.KnownSize(storegc.MiB)}); dec.Allowed || dec.Reason != storegc.RefusalProtectedOverage {
		t.Fatalf("Cache in protected overage = %+v, want RefusalProtectedOverage", dec)
	}
	if dec := coord.Admit(overSnap, storegc.Request{Class: storegc.Required, Expected: storegc.KnownSize(storegc.MiB)}); !dec.Allowed {
		t.Fatalf("Required build in overage with free space should succeed, got %+v", dec)
	}
	lowFree := overSnap
	lowFree.Free = storegc.FreeSpace{Known: true, Available: 64 * storegc.MiB, Capacity: 100 * storegc.GiB}
	if dec := coord.Admit(lowFree, storegc.Request{Class: storegc.Required, Expected: storegc.KnownSize(512 * storegc.MiB)}); dec.Allowed || dec.NextStep == "" {
		t.Fatalf("Required build without temporary capacity = %+v, want safe refusal with NextStep", dec)
	}
}

func TestStoreGCMixedVersionIsolationAndInspection(t *testing.T) {
	home := resolvedTempDir(t)
	ws := resolvedTempDir(t)
	capturesDir := paths.CapturesDirUnder(home)
	store := &capture.Store{Dir: capturesDir}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// Legacy entry at <store>/<key> (pre-automatic-GC layout) vs automatic entry at <store>/entries/<key>.
	legacyKey := "legacy0123456789"
	legacyDir := store.LegacyEntryDir(legacyKey)
	if err := os.MkdirAll(filepath.Join(legacyDir, "tree"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, ".yolo-capture-complete"), []byte("done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A legacy entry is complete only with a usable manifest (entryComplete), as automatic entries are.
	if err := capture.WriteManifest(legacyDir, &capture.Manifest{Schema: capture.ManifestSchema, Entries: []capture.ManifestEntry{}, AbsoluteRefs: []capture.AbsoluteRef{}}); err != nil {
		t.Fatal(err)
	}
	if !store.IsLegacyEntry(legacyKey) {
		t.Fatalf("IsLegacyEntry(%s) = false, want true", legacyKey)
	}

	autoEntry, pub := admitTestCapture(t, store, "auto-1", "tool", "compat-auto", 256, now.Add(-40*24*time.Hour))
	appendCaptureReceipt(t, autoEntry, "tool", "compat-auto", now.Add(-40*24*time.Hour))
	if err := pub.Release(); err != nil {
		t.Fatal(err)
	}

	// Measurement labels legacy entries as KindLegacy + Protected so automatic GC never evicts them.
	snap, err := capturegc.Measure(store)
	if err != nil {
		t.Fatal(err)
	}
	var sawLegacy, sawAuto bool
	for _, e := range snap.Entries {
		if e.Key == legacyKey {
			sawLegacy = true
			if e.Kind != storegc.KindLegacy || e.Reconstructible {
				t.Fatalf("legacy entry in snapshot = %+v, want KindLegacy + !Reconstructible", e)
			}
		}
		if e.Key == autoEntry.Key {
			sawAuto = true
			if e.Kind != storegc.KindComplete || e.Protected {
				t.Fatalf("auto entry in snapshot = %+v, want KindComplete + !Protected", e)
			}
		}
	}
	if !sawLegacy || !sawAuto {
		t.Fatalf("snapshot missing entries: sawLegacy=%v sawAuto=%v", sawLegacy, sawAuto)
	}

	// Conservative backfill retains unresolved legacy entries (missing manifest/evidence).
	rep, err := store.BackfillLegacy(context.Background(), capture.BackfillOptions{
		Records: capturerecords.Read,
		Evidence: func(string) (capture.LegacyEvidence, error) {
			return capture.LegacyEvidence{Known: true}, nil
		},
	})
	if err != nil {
		t.Fatalf("BackfillLegacy: %v", err)
	}
	if len(rep.Migrated) != 0 || rep.Unknown[legacyKey] == "" {
		t.Fatalf("expected unresolved legacy entry retained as unknown, got %+v", rep)
	}

	t.Setenv("HOME", home)
	// In-process inspection (`stores`) always runs under -short and non-short.
	healthPath := filepath.Join(paths.GlobalStorageUnder(home), "store-maintenance", "health.json")
	if err := (storegc.HealthStore{Path: healthPath}).Save(storegc.Health{
		Scheduler:   storegc.SchedulerState{Mode: storegc.SchedulerActive},
		LastAttempt: now.Add(-time.Hour),
		NextAttempt: now.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	var storesOut, storesErr bytes.Buffer
	stateDir := paths.GlobalStorageUnder(home)
	rc := stores.Run(stores.Options{
		Out:             &storesOut,
		Errs:            &storesErr,
		JSON:            true,
		NoRecord:        true,
		Now:             func() time.Time { return now },
		InJail:          func() bool { return false },
		SelectedRuntime: func() string { return "podman" },
		Sources:         []stores.Source{},
		GlobalStorage:   func() string { return stateDir },
		GlobalCache:     func() string { return filepath.Join(stateDir, "cache") },
		SamplesDir:      func() string { return filepath.Join(stateDir, "stores") },
		NixStore:        filepath.Join(home, "nix-store"),
		Exec:            func([]string, time.Duration) prune.ProbeResult { return prune.ProbeResult{Ran: false} },
		HostCAS:         func() []hostcas.Disposition { return nil },
		HealthPath:      func() string { return healthPath },
		CaptureSnapshot: func() (storegc.Snapshot, error) { return snap, nil },
	})
	if rc != 0 {
		t.Fatalf("stores.Run rc = %d", rc)
	}
	var doc map[string]any
	if err := json.Unmarshal(storesOut.Bytes(), &doc); err != nil {
		t.Fatalf("unmarshaling stores JSON: %v\n%s", err, storesOut.String())
	}
	if doc["maintenance"] == nil {
		t.Fatalf("stores JSON missing maintenance section: %v", doc)
	}

	// When yoloBin is built (non-short), drive the real CLI end-to-end: pin, pins, unpin, stores, check.
	if yoloBin != "" {
		if r := runHostYoloCLI(t, home, ws, "capture", "pin", autoEntry.Key, "acceptance"); r.rc != 0 || !strings.Contains(r.stdout, "pinned "+autoEntry.Key) {
			t.Fatalf("yolo capture pin failed (%d): stdout=%q stderr=%q", r.rc, r.stdout, r.stderr)
		}
		if r := runHostYoloCLI(t, home, ws, "capture", "pins"); r.rc != 0 || !strings.Contains(r.stdout, autoEntry.Key) {
			t.Fatalf("yolo capture pins failed (%d): stdout=%q stderr=%q", r.rc, r.stdout, r.stderr)
		}
		if r := runHostYoloCLI(t, home, ws, "stores", "--format", "json"); r.rc != 0 || !strings.Contains(r.stdout, `"maintenance"`) {
			t.Fatalf("yolo stores --format json failed (%d): stdout=%q stderr=%q", r.rc, r.stdout, r.stderr)
		}
		if r := runHostYoloCLI(t, home, ws, "check", "--no-build"); !strings.Contains(r.stdout+r.stderr, "store maintenance") {
			t.Fatalf("yolo check --no-build missing store maintenance output:\nstdout=%s\nstderr=%s", r.stdout, r.stderr)
		}
		if r := runHostYoloCLI(t, home, ws, "capture", "unpin", autoEntry.Key); r.rc != 0 || !strings.Contains(r.stdout, "unpinned "+autoEntry.Key) {
			t.Fatalf("yolo capture unpin failed (%d): stdout=%q stderr=%q", r.rc, r.stdout, r.stderr)
		}
	}
}
