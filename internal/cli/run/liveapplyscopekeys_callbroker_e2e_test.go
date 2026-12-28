package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// The workspace config each call-broker end-to-end case changes. The source is `tasks`, the
// call-broker of callBrokerApplyFixture.
const (
	// callRootsWidenTOML adds team:beta to the tasks source's call roots (a widening).
	callRootsWidenTOML = "[call_roots]\ntasks=['team:alpha','team:beta']\n"
	// scopeWithdrawTOML is a scoped ask that withdraws the `all` cell on team:alpha.
	scopeWithdrawTOML = "[scopes.withdraw]\nsource='tasks'\nresource='team:alpha'\n[scopes.withdraw.requests.all]\nupdate=false\n"
	// scopeWidenTOML is a scoped ask that grants the `all` cell on team:alpha (a widening).
	scopeWidenTOML = "[scopes.widen]\nsource='tasks'\nresource='team:alpha'\n[scopes.widen.requests.working_set]\nupdate=true\n[scopes.widen.requests.all]\nupdate=true\n"
)

// callRootsPriorJSON is the raw `call_roots` the previous launch recorded: the tasks source held team:alpha.
const callRootsPriorJSON = `{"call_roots":{"tasks":["team:alpha"]}}`

// callScopeApply is one end-to-end call-broker apply: the tasks source with a snapshot scope file on
// disk at sequence 1 (its consumer proof written when withProof), and a workspace whose config is the
// change the apply sees. The gate's answer is the caller's to set.
type callScopeApply struct {
	t    *testing.T
	o    *Options
	buf  *strings.Builder
	path string
	file brokerscope.File
	// before is the scope file's bytes before the apply, for the cases that must leave them alone.
	before []byte
}

func newCallScopeApply(t *testing.T, workspaceTOML, baseline string, withProof bool) *callScopeApply {
	t.Helper()
	callBrokerApplyFixture(t)
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeUserConfigOf(t, jsonx.NewOrderedMap())
	if err := os.WriteFile(filepath.Join(ws, config.WorkspaceTOMLConfigName), []byte(workspaceTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	// The baseline is the raw workspace config the previous launch wrote (the launch writes it from
	// LoadWorkspaceConfig, before the call_roots lowering), so the workspace's edit is the change.
	if _, err := config.WriteWorkspaceBootBaseline(ws, "podman-self", mustPolicyJSON(t, baseline)); err != nil {
		t.Fatal(err)
	}
	path, file := consumingSnapshotScope(t, ws, withProof)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	buf := &strings.Builder{}
	o := &Options{}
	fillDefaults(o)
	o.Workspace, o.Stdout, o.Stderr = ws, buf, buf
	o.IsTTYStdout = func() bool { return false }
	o.IsMacOS = false
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if len(argv) > 1 && argv[0] == "podman" && argv[1] == "ps" {
			return ExecResult{Ran: true, Stdout: "abc123\n"}
		}
		return ExecResult{Ran: false}
	}
	c := &callScopeApply{t: t, o: o, buf: buf, path: path, file: file, before: before}
	c.swapScopeFiles(path)
	return c
}

// swapScopeFiles makes the tasks source's live scope file the one on disk at writePath, read at each
// discovery from readPath. A writePath that is not the file on disk makes the scope step fail while
// it runs: the step has a file to plan from, and cannot write to it.
func (c *callScopeApply) swapScopeFiles(writePath string) {
	c.t.Helper()
	swapSeam(c.t, &liveScopeFilesSeam, func(_ context.Context, source, _, _ string) ([]liveScopeFile, error) {
		if source != "tasks" {
			return nil, nil
		}
		read, err := brokerscope.ReadFile(c.path)
		if err != nil {
			return nil, err
		}
		return []liveScopeFile{{Path: writePath, File: read, LiveScope: true}}, nil
	})
}

// failSnapshotWrite makes the snapshot write of the scope step fail with an error that is not an
// older-build refusal, so the step is an ordinary failure and the keys it governs must be held back
// by foldApplied's scope-step link, not by the step's own refusal outcome.
func failSnapshotWrite(t *testing.T) {
	t.Helper()
	swapSeam(t, &replacePolicySeam, func(context.Context, string, brokerscope.File, []brokerscope.ApprovedRemote, func(brokerscope.File) (brokerscope.PolicySnapshot, error)) error {
		return errors.New("write refused")
	})
}

// apply runs liveApply for the workspace and returns the exit code.
func (c *callScopeApply) apply() int {
	return c.o.liveApply(namedRepoLaunchConfig(c.t, c.o), "podman", "yolo-ws", nil, applyMode{running: true})
}

// snapshot is the committed policy snapshot the scope file holds now.
func (c *callScopeApply) snapshot() brokerscope.PolicySnapshot {
	c.t.Helper()
	read, err := brokerscope.ReadFile(c.path)
	if err != nil {
		c.t.Fatal(err)
	}
	got, err := brokerscope.ReadPolicy(read, c.file.PolicySnapshot.DeclarationHash, c.file.PolicySnapshot.InputDigest)
	if err != nil {
		c.t.Fatal(err)
	}
	return got
}

// foldedAsCurrent reports whether the effective-config record holds key as the composed config holds
// it now: the same value, or no value on either side. A raw call_roots the composed config has lowered
// to brokered.<source>.roots has no value there, so its fold is the record losing the raw entry.
func foldedAsCurrent(t *testing.T, o *Options, cur *jsonx.OrderedMap, key string) bool {
	t.Helper()
	boot, ok, _ := config.ReadWorkspaceBootBaseline(o.Workspace, "podman-self")
	if !ok {
		t.Fatal("no effective-config record")
	}
	bv, bp, err := config.ConfigValueAtPath(boot, key)
	if err != nil {
		t.Fatal(err)
	}
	cv, cp, err := config.ConfigValueAtPath(cur, key)
	if err != nil {
		t.Fatal(err)
	}
	if bp != cp {
		return false
	}
	return !bp || sameConfigValue(bv, cv)
}

// sameConfigValue compares two config values by their canonical JSON, so the record's decoded
// tables and the composed config's compare by content, not by Go type.
func sameConfigValue(a, b any) bool {
	am, aok := a.(*jsonx.OrderedMap)
	bm, bok := b.(*jsonx.OrderedMap)
	if aok && bok {
		as, aerr := jsonx.DumpsSnapshot(am)
		bs, berr := jsonx.DumpsSnapshot(bm)
		return aerr == nil && berr == nil && as == bs
	}
	return reflect.DeepEqual(a, b)
}

// unchanged reports whether the scope file still holds the bytes it had before the apply.
func (c *callScopeApply) unchanged() bool {
	c.t.Helper()
	now, err := os.ReadFile(c.path)
	if err != nil {
		c.t.Fatal(err)
	}
	return string(now) == string(c.before)
}

// TestACallRootsChangeAppliesAndFoldsWhenTheSnapshotIsCommitted is c6's applied and folded case for
// call_roots: the approved roots are committed as the next snapshot sequence, and the key folds.
func TestACallRootsChangeAppliesAndFoldsWhenTheSnapshotIsCommitted(t *testing.T) {
	c := newCallScopeApply(t, callRootsWidenTOML, callRootsPriorJSON, true)
	answer(c.o, "y")
	if rc := c.apply(); rc != 0 {
		t.Fatalf("rc = %d, want 0\n%s", rc, c.buf.String())
	}
	got := c.snapshot()
	if got.Sequence != 2 || len(got.Roots) != 2 || got.Roots[1] != "team:beta" {
		t.Errorf("the snapshot did not take the approved roots: %+v", got)
	}
	if !foldedAsCurrent(t, c.o, namedRepoLaunchConfig(t, c.o), "call_roots") {
		t.Errorf("call_roots did not fold into the effective-config record:\n%s", c.buf.String())
	}
}

// TestACallRootsWideningAnsweredNWritesNothing is c6's widening case for call_roots: a N answer leaves
// the scope file's snapshot at its sequence and folds nothing.
func TestACallRootsWideningAnsweredNWritesNothing(t *testing.T) {
	c := newCallScopeApply(t, callRootsWidenTOML, callRootsPriorJSON, true)
	answer(c.o, "n")
	if rc := c.apply(); rc != 1 || !strings.Contains(c.buf.String(), "Broker scope changes rejected") {
		t.Fatalf("rc = %d, want 1 with the rejection message\n%s", rc, c.buf.String())
	}
	if got := c.snapshot(); got.Sequence != 1 {
		t.Errorf("a declined widening committed snapshot sequence %d", got.Sequence)
	}
	if foldedAsCurrent(t, c.o, namedRepoLaunchConfig(t, c.o), "call_roots") {
		t.Errorf("a declined widening folded call_roots:\n%s", c.buf.String())
	}
}

// TestACallRootsWithoutAProofWaitsForRestart is c6's missing-proof case for call_roots: the daemon has
// not proved it reads its snapshot, so the scope file keeps its bytes, call_roots stays at the next
// restart, and the apply exits 3.
func TestACallRootsWithoutAProofWaitsForRestart(t *testing.T) {
	c := newCallScopeApply(t, callRootsWidenTOML, callRootsPriorJSON, false)
	answer(c.o, "y")
	if rc := c.apply(); rc != 3 {
		t.Fatalf("rc = %d, want 3\n%s", rc, c.buf.String())
	}
	if !c.unchanged() {
		t.Errorf("an unproved broker's scope file was rewritten")
	}
	if foldedAsCurrent(t, c.o, namedRepoLaunchConfig(t, c.o), "call_roots") {
		t.Errorf("call_roots folded without a proof:\n%s", c.buf.String())
	}
}

// TestACallRootsWhoseScopeStepFailsIsNotFolded is c6's failing-step case for call_roots: the scope
// step cannot write, so call_roots is not folded even though its plan line said applied now, and the
// apply exits 3.
func TestACallRootsWhoseScopeStepFailsIsNotFolded(t *testing.T) {
	c := newCallScopeApply(t, callRootsWidenTOML, callRootsPriorJSON, true)
	failSnapshotWrite(t)
	answer(c.o, "y")
	if rc := c.apply(); rc != 3 {
		t.Fatalf("rc = %d, want 3\n%s", rc, c.buf.String())
	}
	if foldedAsCurrent(t, c.o, namedRepoLaunchConfig(t, c.o), "call_roots") {
		t.Errorf("call_roots folded after its scope step failed:\n%s", c.buf.String())
	}
}

// TestAScopesWithdrawalAppliesAndFoldsWhenTheSnapshotIsCommitted is c6's applied and folded case for
// scopes: the scoped ask is committed in the snapshot, and the key folds.
func TestAScopesWithdrawalAppliesAndFoldsWhenTheSnapshotIsCommitted(t *testing.T) {
	c := newCallScopeApply(t, scopeWithdrawTOML, `{}`, true)
	answer(c.o, "y")
	if rc := c.apply(); rc != 0 {
		t.Fatalf("rc = %d, want 0\n%s", rc, c.buf.String())
	}
	got := c.snapshot()
	if got.Sequence != 2 || len(got.Asks.Scopes) != 1 || got.Asks.Scopes[0].Alias != "withdraw" {
		t.Errorf("the snapshot did not take the scoped ask: %+v", got)
	}
	if !foldedAsCurrent(t, c.o, namedRepoLaunchConfig(t, c.o), "scopes") {
		t.Errorf("scopes did not fold into the effective-config record:\n%s", c.buf.String())
	}
}

// TestAScopesWideningAnsweredNWritesNothing is c6's widening case for scopes: a N answer to a scoped
// grant leaves the snapshot at its sequence and folds nothing.
func TestAScopesWideningAnsweredNWritesNothing(t *testing.T) {
	c := newCallScopeApply(t, scopeWidenTOML, `{}`, true)
	answer(c.o, "n")
	if rc := c.apply(); rc != 1 || !strings.Contains(c.buf.String(), "Config changes rejected") {
		t.Fatalf("rc = %d, want 1 with the rejection message\n%s", rc, c.buf.String())
	}
	if got := c.snapshot(); got.Sequence != 1 {
		t.Errorf("a declined scoped widening committed snapshot sequence %d", got.Sequence)
	}
	if foldedAsCurrent(t, c.o, namedRepoLaunchConfig(t, c.o), "scopes") {
		t.Errorf("a declined scoped widening folded scopes:\n%s", c.buf.String())
	}
}

// TestAScopesWithoutAProofWaitsForRestart is c6's missing-proof case for scopes.
func TestAScopesWithoutAProofWaitsForRestart(t *testing.T) {
	c := newCallScopeApply(t, scopeWithdrawTOML, `{}`, false)
	answer(c.o, "y")
	if rc := c.apply(); rc != 3 {
		t.Fatalf("rc = %d, want 3\n%s", rc, c.buf.String())
	}
	if !c.unchanged() {
		t.Errorf("an unproved broker's scope file was rewritten")
	}
	if foldedAsCurrent(t, c.o, namedRepoLaunchConfig(t, c.o), "scopes") {
		t.Errorf("scopes folded without a proof:\n%s", c.buf.String())
	}
}

// TestAScopesWhoseScopeStepFailsIsNotFolded is c6's failing-step case for scopes.
func TestAScopesWhoseScopeStepFailsIsNotFolded(t *testing.T) {
	c := newCallScopeApply(t, scopeWithdrawTOML, `{}`, true)
	failSnapshotWrite(t)
	answer(c.o, "y")
	if rc := c.apply(); rc != 3 {
		t.Fatalf("rc = %d, want 3\n%s", rc, c.buf.String())
	}
	if foldedAsCurrent(t, c.o, namedRepoLaunchConfig(t, c.o), "scopes") {
		t.Errorf("scopes folded after its scope step failed:\n%s", c.buf.String())
	}
}
