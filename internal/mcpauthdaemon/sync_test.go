package mcpauthdaemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func syncTestFixture(t *testing.T, stateDir, jail, workspace string, writtenAt time.Time) (mcpauth.Share, string) {
	t.Helper()
	codexDir := filepath.Join(workspace, ".yolo", "home", "codex")
	if err := os.MkdirAll(filepath.Join(codexDir, "mcp-oauth-locks"), 0o700); err != nil {
		t.Fatal(err)
	}
	deriveFile, err := filepath.Abs(filepath.Join("..", "..", "packs", "codex", "derive.lua"))
	if err != nil {
		t.Fatal(err)
	}
	url := "https://mcp.example/linear"
	idSum := sha256.Sum256([]byte(`{"client_id":"","headers":{},"transport":"http","url":"https://mcp.example/linear"}`))
	identity := hex.EncodeToString(idSum[:])
	keySum := sha256.Sum256([]byte(`{"headers":{},"type":"http","url":"https://mcp.example/linear"}`))
	key := "linear|" + hex.EncodeToString(keySum[:8])

	decl := packdecl.MCPAuth{
		Format:     "json",
		Store:      ".codex/.credentials.json",
		EmptyStore: "delete",
		Lock:       &packdecl.MCPAuthLock{Protocol: "flock", Path: "mcp-oauth-locks/file-store.lock"},
		Fields: packdecl.MCPAuthFields{
			AccessToken:  "access_token",
			RefreshToken: "refresh_token",
			ExpiresAt:    packdecl.MCPAuthExpiryField{Path: "expires_at", Unit: "ms"},
			ClientID:     "client_id",
		},
	}
	share := mcpauth.Share{
		Version:   1,
		Jail:      jail,
		Workspace: workspace,
		WrittenAt: writtenAt,
		Replicas: []mcpauth.Replica{{
			Pack:       "codex",
			DeriveFile: deriveFile,
			Root:       []string{"home", "codex"},
			Store:      ".credentials.json",
			Lock:       *decl.Lock,
			Decl:       decl,
			Shared: []mcpauth.SharedEntry{{
				Name:     "linear",
				Identity: identity,
				URL:      url,
				Key:      key,
			}},
		}},
	}
	replicasDir := filepath.Join(stateDir, "replicas")
	if err := os.MkdirAll(replicasDir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(share)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(replicasDir, jail+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return share, key
}

func holdLivenessLock(t *testing.T, stateDir, jail string) {
	t.Helper()
	lockPath := filepath.Join(stateDir, "replicas", jail+".lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		t.Fatalf("flock %s: %v", lockPath, err)
	}
	t.Cleanup(func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	})
}

func TestSyncSignOutPropagatesBetweenRunningDaemonsAndPreservesNativeOrigin(t *testing.T) {
	stateDir := t.TempDir()
	ws1, ws2 := t.TempDir(), t.TempDir()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	share1, key := syncTestFixture(t, stateDir, "jail-1", ws1, now)
	share2, _ := syncTestFixture(t, stateDir, "jail-2", ws2, now)
	holdLivenessLock(t, stateDir, "jail-1")
	holdLivenessLock(t, stateDir, "jail-2")

	canonical, err := mcpauth.NewCanonicalStore(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	entry := json.RawMessage(`{"server_url":"https://mcp.example/linear","access_token":"fake-access-1","refresh_token":"fake-refresh-1","expires_at":9999999999999,"client_id":"fake-client"}`)
	if err := canonical.WithLock(func(f *mcpauth.CanonicalFile) error {
		f.Records = []mcpauth.Record{{
			Server:       "linear",
			Identity:     share1.Replicas[0].Shared[0].Identity,
			URL:          "https://mcp.example/linear",
			Generation:   1,
			State:        "live",
			Entry:        entry,
			AccessToken:  "fake-access-1",
			RefreshToken: "fake-refresh-1",
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	auditPath := filepath.Join(t.TempDir(), "audit.jsonl")
	audit := brokeraudit.Open(auditPath, func(msg string) { t.Fatalf("audit error: %s", msg) })

	passed1 := make(chan struct{}, 8)
	watchReady1 := make(chan struct{})
	ticks1 := make(chan time.Time, 1)
	b1 := broker{
		share:         share1,
		canonical:     canonical,
		audit:         audit,
		seeded:        map[string]uint64{},
		syncNow:       func() time.Time { return now },
		newSyncTicks:  func() (<-chan time.Time, func()) { return ticks1, func() {} },
		onWatchReady:  func() { close(watchReady1) },
		afterSyncPass: func() { passed1 <- struct{}{} },
		syncLog:       func(msg string) { t.Logf("b1: %s", msg) },
	}
	if err := b1.loadScripts(); err != nil {
		t.Fatal(err)
	}
	if err := b1.seed(); err != nil {
		t.Fatal(err)
	}

	b2 := broker{
		share:     share2,
		canonical: canonical,
		audit:     audit,
		seeded:    map[string]uint64{},
	}
	if err := b2.loadScripts(); err != nil {
		t.Fatal(err)
	}
	if err := b2.seed(); err != nil {
		t.Fatal(err)
	}

	cred1 := filepath.Join(ws1, ".yolo", "home", "codex", ".credentials.json")
	cred2 := filepath.Join(ws2, ".yolo", "home", "codex", ".credentials.json")
	if _, err := os.Stat(cred2); err != nil {
		t.Fatalf("replica 2 was not seeded: %v", err)
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { b1.runSync(stop); close(done) }()
	defer func() {
		close(stop)
		<-done
	}()
	<-watchReady1

	// Write an unknown native entry in replica 1: must be preserved, never promoted or shared.
	unknown := []byte(`{"` + key + `":{"server_url":"https://mcp.example/linear","access_token":"fake-access-1","expires_at":9999999999999,"client_id":"fake-client"},"unknown|1111111111111111":{"server_url":"https://unknown.example/mcp","access_token":"unknown-access","refresh_token":"unknown-refresh"}}`)
	if err := os.WriteFile(cred1, unknown, 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		ticks1 <- now
	}
	select {
	case <-passed1:
	case <-time.After(10 * time.Second):
		t.Fatal("directory watch did not trigger sync pass on unknown native write")
	}
	data2, err := os.ReadFile(cred2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data2), "unknown-access") || strings.Contains(string(data2), "unknown-refresh") {
		t.Fatal("unknown native entry leaked to sibling replica")
	}

	// Sign out linear in replica 1 (remove the linear key, leaving only the unknown native entry).
	signedOut := []byte(`{"unknown|1111111111111111":{"server_url":"https://unknown.example/mcp","access_token":"unknown-access","refresh_token":"unknown-refresh"}}`)
	if err := os.WriteFile(cred1, signedOut, 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		ticks1 <- now
	}
	select {
	case <-passed1:
	case <-time.After(10 * time.Second):
		t.Fatal("directory watch did not trigger sync pass on sign-out")
	}

	// Canonical must have removed linear, and replica 2 must have removed linear (and deleted empty store).
	cur, err := canonical.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(cur.Records) != 0 {
		t.Fatalf("sign-out did not remove canonical record: %+v", cur.Records)
	}
	if _, err := os.Stat(cred2); !os.IsNotExist(err) {
		t.Fatalf("sign-out did not propagate to sibling replica 2: %v", err)
	}

	// Verify event order: sign-out (adopt pass) before seed-remove (propagate pass).
	auditBytes, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(auditBytes)), "\n")
	signOutIdx, seedRemoveIdx := -1, -1
	for i, line := range lines {
		if strings.Contains(line, `"event":"sign-out"`) {
			signOutIdx = i
		}
		if strings.Contains(line, `"event":"seed-remove"`) {
			seedRemoveIdx = i
		}
	}
	if signOutIdx < 0 || seedRemoveIdx < 0 || signOutIdx > seedRemoveIdx {
		t.Fatalf("expected sign-out before seed-remove in audit, got:\n%s", string(auditBytes))
	}
}

func TestSyncBackoffLoggedOnceAndStaleFreshShareHandling(t *testing.T) {
	stateDir := t.TempDir()
	ws1, ws2, wsFresh, wsStale := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()

	var mu sync.Mutex
	curTime := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		curTime = curTime.Add(d)
	}

	share1, _ := syncTestFixture(t, stateDir, "jail-1", ws1, curTime)
	share2, _ := syncTestFixture(t, stateDir, "jail-2", ws2, curTime)
	// Fresh free-lock share (5m old, no lock held) -> must be skipped, not removed.
	_, _ = syncTestFixture(t, stateDir, "jail-fresh", wsFresh, curTime.Add(-5*time.Minute))
	// Stale free-lock share (11m old, no lock held) -> must be removed.
	_, _ = syncTestFixture(t, stateDir, "jail-stale", wsStale, curTime.Add(-11*time.Minute))

	holdLivenessLock(t, stateDir, "jail-1")
	holdLivenessLock(t, stateDir, "jail-2")

	canonical, err := mcpauth.NewCanonicalStore(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	entry := json.RawMessage(`{"server_url":"https://mcp.example/linear","access_token":"fake-access-1","refresh_token":"fake-refresh-1","expires_at":9999999999999,"client_id":"fake-client"}`)
	if err := canonical.WithLock(func(f *mcpauth.CanonicalFile) error {
		f.Records = []mcpauth.Record{{
			Server:       "linear",
			Identity:     share1.Replicas[0].Shared[0].Identity,
			URL:          "https://mcp.example/linear",
			Generation:   1,
			State:        "live",
			Entry:        entry,
			AccessToken:  "fake-access-1",
			RefreshToken: "fake-refresh-1",
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Override storeLockNow/storeLockSleep so ErrStoreBusy triggers fast without real sleeps.
	origLockNow, origLockSleep := mcpauth.ExportLockHooksForTest(getNow, func(d time.Duration) { advance(d) })
	defer mcpauth.ExportLockHooksForTest(origLockNow, origLockSleep)

	// Hold replica 2's agent lock so propagation cannot write without the lock.
	agentLock2Path := filepath.Join(ws2, ".yolo", "home", "codex", "mcp-oauth-locks", "file-store.lock")
	agentLock2, err := os.OpenFile(agentLock2Path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(agentLock2.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		agentLock2.Close()
		t.Fatal(err)
	}
	defer func() {
		_ = syscall.Flock(int(agentLock2.Fd()), syscall.LOCK_UN)
		_ = agentLock2.Close()
	}()

	ticks := make(chan time.Time, 1)
	passed := make(chan struct{}, 16)
	watchReady := make(chan struct{})
	var retryDelays []time.Duration
	var retryChans []chan time.Time
	var retryMu sync.Mutex
	var logs []string
	var logMu sync.Mutex

	b1 := broker{
		share:        share1,
		canonical:    canonical,
		seeded:       map[string]uint64{},
		propLockWait: 10 * time.Millisecond,
		syncNow:      getNow,
		newSyncTicks: func() (<-chan time.Time, func()) { return ticks, func() {} },
		newRetryTimer: func(d time.Duration) (<-chan time.Time, func()) {
			retryMu.Lock()
			defer retryMu.Unlock()
			ch := make(chan time.Time, 1)
			retryDelays = append(retryDelays, d)
			retryChans = append(retryChans, ch)
			return ch, func() {}
		},
		onWatchReady:  func() { close(watchReady) },
		afterSyncPass: func() { passed <- struct{}{} },
		syncLog: func(msg string) {
			logMu.Lock()
			defer logMu.Unlock()
			logs = append(logs, msg)
		},
	}
	if err := b1.loadScripts(); err != nil {
		t.Fatal(err)
	}
	if err := b1.seed(); err != nil {
		t.Fatal(err)
	}

	b2 := broker{share: share2, canonical: canonical, seeded: map[string]uint64{}}
	if err := b2.loadScripts(); err != nil {
		t.Fatal(err)
	}

	// Set up replica 2 as previously seeded so sign-out or poll triggers propagation.
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { b1.runSync(stop); close(done) }()
	defer func() {
		close(stop)
		<-done
	}()
	<-watchReady

	// Trigger sign-out in replica 1 to initiate propagation to replica 2 (whose agent lock is held).
	cred1 := filepath.Join(ws1, ".yolo", "home", "codex", ".credentials.json")
	if err := os.Remove(cred1); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		ticks <- getNow()
	}
	select {
	case <-passed:
	case <-time.After(10 * time.Second):
		t.Fatal("sync pass did not run after sign-out")
	}

	// Verify stale share was removed and fresh free-lock share was skipped (still exists).
	if _, err := os.Stat(filepath.Join(stateDir, "replicas", "jail-stale.json")); !os.IsNotExist(err) {
		t.Fatalf("stale free-lock share was not cleaned up: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "replicas", "jail-fresh.json")); err != nil {
		t.Fatalf("fresh free-lock share was unexpectedly removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wsFresh, ".yolo", "home", "codex", ".credentials.json")); !os.IsNotExist(err) {
		t.Fatal("fresh free-lock share was written to without liveness lock")
	}

	// Drive the 1, 2, 4, 8, 16, 32, 60, 60 s backoff sequence using the injected clock.
	expected := []time.Duration{
		1 * time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		32 * time.Second,
		60 * time.Second,
		60 * time.Second,
	}
	for i := 0; i < len(expected)-1; i++ {
		retryMu.Lock()
		ch := retryChans[i]
		d := retryDelays[i]
		retryMu.Unlock()
		if d != expected[i] {
			t.Fatalf("step %d: got backoff %s, want %s", i, d, expected[i])
		}
		advance(d)
		ch <- getNow()
		select {
		case <-passed:
		case <-time.After(10 * time.Second):
			t.Fatalf("retry pass %d did not complete", i)
		}
	}
	retryMu.Lock()
	lastDelay := retryDelays[len(expected)-1]
	lastCh := retryChans[len(expected)-1]
	retryMu.Unlock()
	if lastDelay != expected[len(expected)-1] {
		t.Fatalf("last step: got backoff %s, want %s", lastDelay, expected[len(expected)-1])
	}

	// Verify locked-replica backoff was logged only ONCE across all 8 failures.
	logMu.Lock()
	busyLogs := 0
	for _, l := range logs {
		if strings.Contains(l, "replica store lock busy") {
			busyLogs++
		}
	}
	logMu.Unlock()
	if busyLogs != 1 {
		t.Fatalf("expected locked-replica backoff to be logged once, got %d (%v)", busyLogs, logs)
	}

	// Release replica 2's agent lock, fire the next retry, and verify propagation now succeeds.
	_ = syscall.Flock(int(agentLock2.Fd()), syscall.LOCK_UN)
	advance(lastDelay)
	lastCh <- getNow()
	select {
	case <-passed:
	case <-time.After(10 * time.Second):
		t.Fatal("final retry pass did not complete")
	}
	// Verify poll floor channel works too (30s poll).
	advance(syncInterval)
	ticks <- getNow()
	select {
	case <-passed:
	case <-time.After(10 * time.Second):
		t.Fatal("poll pass did not complete")
	}
}

func TestAcquireLiveOwnerLockWaitsOutBriefSiblingProbe(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "jail-1.lock")
	probe, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Close()
	if err := syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	owner, err := os.OpenFile(lockPath, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()

	// The sibling's probe releases its lock on the first retry pause, as checkReplicaLiveness does.
	origStep, origSleep := replicaLockStep, replicaLockSleep
	defer func() { replicaLockStep, replicaLockSleep = origStep, origSleep }()
	pauses := 0
	replicaLockSleep = func(time.Duration) {
		pauses++
		_ = syscall.Flock(int(probe.Fd()), syscall.LOCK_UN)
	}
	if err := acquireLiveOwnerLock(owner.Fd()); err != nil {
		t.Fatalf("launch refused by a brief sibling probe: %v", err)
	}
	if pauses != 1 {
		t.Fatalf("expected one retry pause, got %d", pauses)
	}
	_ = syscall.Flock(int(owner.Fd()), syscall.LOCK_UN)
}

func TestAcquireLiveOwnerLockRefusesLiveOwnerAfterBound(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "jail-1.lock")
	live, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if err := syscall.Flock(int(live.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	contender, err := os.OpenFile(lockPath, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer contender.Close()

	origSleep := replicaLockSleep
	defer func() { replicaLockSleep = origSleep }()
	pauses := 0
	replicaLockSleep = func(time.Duration) { pauses++ }
	if err := acquireLiveOwnerLock(contender.Fd()); err == nil {
		t.Fatal("a live owner's lock was granted")
	}
	if pauses != replicaLockAttempts-1 {
		t.Fatalf("expected %d bounded retries, got %d", replicaLockAttempts-1, pauses)
	}
}

func TestRemoveStaleShareKeepsLockFileAndRereadsWrittenAt(t *testing.T) {
	stateDir := t.TempDir()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	syncTestFixture(t, stateDir, "jail-stale", t.TempDir(), now.Add(-11*time.Minute))
	syncTestFixture(t, stateDir, "jail-rewritten", t.TempDir(), now)
	for _, jail := range []string{"jail-stale", "jail-rewritten"} {
		f, err := os.OpenFile(filepath.Join(stateDir, "replicas", jail+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	root, err := paths.OpenStateDirRoot(filepath.Join(stateDir, "replicas"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	removeStaleShare(root, "jail-rewritten.json", "jail-rewritten.lock", now)
	if _, err := os.Stat(filepath.Join(stateDir, "replicas", "jail-rewritten.json")); err != nil {
		t.Fatalf("a fresh share was removed: %v", err)
	}

	removeStaleShare(root, "jail-stale.json", "jail-stale.lock", now)
	if _, err := os.Stat(filepath.Join(stateDir, "replicas", "jail-stale.json")); !os.IsNotExist(err) {
		t.Fatalf("stale share was not removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "replicas", "jail-stale.lock")); err != nil {
		t.Fatalf("stale cleanup unlinked the liveness lock file: %v", err)
	}
}

// A native sign-in whose entry carries no proven seed identity is the Codex native-origin
// boundary: it is never promoted into canonical and never shared to a sibling replica.
func TestSyncUnprovedNativeSignInIsNeverPromotedOrShared(t *testing.T) {
	stateDir := t.TempDir()
	ws1, ws2 := t.TempDir(), t.TempDir()
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

	share1, key := syncTestFixture(t, stateDir, "jail-1", ws1, now)
	syncTestFixture(t, stateDir, "jail-2", ws2, now)
	holdLivenessLock(t, stateDir, "jail-1")
	holdLivenessLock(t, stateDir, "jail-2")

	canonical, err := mcpauth.NewCanonicalStore(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := canonical.WithLock(func(f *mcpauth.CanonicalFile) error { return nil }); err != nil {
		t.Fatal(err)
	}

	passed := make(chan struct{}, 8)
	watchReady := make(chan struct{})
	ticks := make(chan time.Time, 1)
	b1 := broker{
		share:         share1,
		canonical:     canonical,
		seeded:        map[string]uint64{},
		syncNow:       func() time.Time { return now },
		newSyncTicks:  func() (<-chan time.Time, func()) { return ticks, func() {} },
		onWatchReady:  func() { close(watchReady) },
		afterSyncPass: func() { passed <- struct{}{} },
		syncLog:       func(msg string) { t.Logf("b1: %s", msg) },
	}
	if err := b1.loadScripts(); err != nil {
		t.Fatal(err)
	}
	if err := b1.seed(); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { b1.runSync(stop); close(done) }()
	defer func() {
		close(stop)
		<-done
	}()
	<-watchReady

	// Publish the sign-in with one rename, so the watch's single pass reads a complete file.
	cred1 := filepath.Join(ws1, ".yolo", "home", "codex", ".credentials.json")
	cred2 := filepath.Join(ws2, ".yolo", "home", "codex", ".credentials.json")
	signIn := []byte(`{"` + key + `":{"server_url":"https://mcp.example/linear","access_token":"fake-access-new","refresh_token":"fake-refresh-new","expires_at":9999999999999,"client_id":"fake-client"}}`)
	tmp := cred1 + ".tmp"
	if err := os.WriteFile(tmp, signIn, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, cred1); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "linux" {
		ticks <- now
	}
	select {
	case <-passed:
	case <-time.After(10 * time.Second):
		t.Fatal("directory watch did not trigger sync pass on native sign-in")
	}

	cur, err := canonical.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(cur.Records) != 0 {
		t.Fatalf("unproved native sign-in was promoted into canonical: %+v", cur.Records)
	}
	if _, err := os.Stat(cred2); !os.IsNotExist(err) {
		t.Fatalf("unproved native sign-in reached sibling replica 2: %v", err)
	}
}
