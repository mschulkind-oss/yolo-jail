package brokerscope

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
)

func committedSnapshotFixture(t *testing.T) (File, PolicySnapshot, string) {
	t.Helper()
	f, p, path := snapshotFixture(t)
	f.PolicySnapshot = prepareSnapshot(t, f, p)
	if _, err := Write(f); err != nil {
		t.Fatal(err)
	}
	read, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return read, p, path
}

// A replacement commits the new sidecar locator and the mirrored roots in one scope
// write, and the next read of the scope sees only the new snapshot.
func TestReplacePolicyCommitsSidecarAndRootsTogether(t *testing.T) {
	f, p, path := committedSnapshotFixture(t)
	next := p
	next.Sequence, next.Roots = 2, []string{"team:alpha", "team:beta"}
	err := ReplacePolicyContext(context.Background(), path, f, func(live File) (PolicySnapshot, error) {
		if live.PolicySnapshot == nil || live.PolicySnapshot.Sequence != 1 {
			t.Fatalf("build must see the file as read under the lock: %+v", live.PolicySnapshot)
		}
		return next, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	read, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if read.PolicySnapshot.Sequence != 2 || len(read.Repos) != 2 {
		t.Fatalf("locator and roots must commit together: %+v %v", read.PolicySnapshot, read.Repos)
	}
	if got, err := ReadPolicy(read, p.Binding.DeclarationHash, p.Binding.InputDigest); err != nil || got.Sequence != 2 {
		t.Fatalf("committed snapshot unreadable: %+v %v", got, err)
	}
}

// A refusal from build, or a replacement that does not advance the sequence, leaves the
// scope file byte-identical: the old snapshot stays the only authority.
func TestReplacePolicyRefusalLeavesTheScopeUntouched(t *testing.T) {
	f, p, path := committedSnapshotFixture(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	refuse := errors.New("no live consuming daemon")
	for name, build := range map[string]func(File) (PolicySnapshot, error){
		"build refuses": func(File) (PolicySnapshot, error) { return PolicySnapshot{}, refuse },
		"stale sequence": func(File) (PolicySnapshot, error) {
			stale := p
			stale.Roots = []string{"team:beta"}
			return stale, nil
		},
	} {
		if err := ReplacePolicyContext(context.Background(), path, f, build); err == nil {
			t.Fatalf("%s: replacement must fail", name)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("%s: a refused replacement changed the scope file: %v", name, err)
		}
	}
}

func TestReplacePolicyRefusesAFileWithNoSnapshot(t *testing.T) {
	f, _, path := snapshotFixture(t)
	if err := ReplacePolicyContext(context.Background(), path, f, func(File) (PolicySnapshot, error) {
		t.Fatal("build must not run for a file with no snapshot")
		return PolicySnapshot{}, nil
	}); err == nil {
		t.Fatal("a legacy scope has no snapshot to replace")
	}
}

// The first commit gives a launch's scope file its sequence 1 snapshot, with the roots
// mirrored, in one scope write; the next read sees that snapshot and nothing else.
func TestFirstCommitWritesSequenceOneAndTheRootsTogether(t *testing.T) {
	f, p, path := snapshotFixture(t)
	p.Sequence = 1
	err := CommitFirstPolicy(context.Background(), path, f, func(live File) (PolicySnapshot, error) {
		if live.PolicySnapshot != nil {
			t.Fatal("the first commit must see a file with no snapshot")
		}
		return p, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	read, err := ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if read.PolicySnapshot == nil || read.PolicySnapshot.Sequence != 1 || len(read.Repos) != 1 || read.Repos[0] != "team:alpha" {
		t.Fatalf("first commit must write sequence 1 with mirrored roots: %+v %v", read.PolicySnapshot, read.Repos)
	}
	if got, err := ReadPolicy(read, p.Binding.DeclarationHash, p.Binding.InputDigest); err != nil || got.Sequence != 1 {
		t.Fatalf("committed first snapshot unreadable: %+v %v", got, err)
	}
}

// A file that already carries a snapshot is never first-committed over: build does not run,
// and the scope file keeps its bytes.
func TestFirstCommitRefusesAFileThatAlreadyHasASnapshot(t *testing.T) {
	f, p, path := committedSnapshotFixture(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p.Sequence = 0
	if err := CommitFirstPolicy(context.Background(), path, f, func(File) (PolicySnapshot, error) {
		t.Fatal("build must not run for a file that already has a snapshot")
		return PolicySnapshot{}, nil
	}); err == nil {
		t.Fatal("a first commit over an existing snapshot must fail")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("a refused first commit changed the scope file: %v", err)
	}
}

// build must return sequence 1: a first snapshot at 0 or 2 is refused, and the scope file keeps
// its bytes.
func TestFirstCommitRefusesAnySequenceButOne(t *testing.T) {
	f, p, path := snapshotFixture(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, seq := range []uint64{0, 2} {
		bad := p
		bad.Sequence = seq
		if err := CommitFirstPolicy(context.Background(), path, f, func(File) (PolicySnapshot, error) { return bad, nil }); err == nil {
			t.Fatalf("a first snapshot at sequence %d must be refused", seq)
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("sequence %d: a refused first commit changed the scope file: %v", seq, err)
		}
	}
}

// A build refusal leaves a scope file with no snapshot exactly as it was.
func TestFirstCommitRefusalLeavesTheScopeUntouched(t *testing.T) {
	f, _, path := snapshotFixture(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := CommitFirstPolicy(context.Background(), path, f, func(File) (PolicySnapshot, error) {
		return PolicySnapshot{}, errors.New("no gate-approved asks")
	}); err == nil {
		t.Fatal("a refused build must fail the first commit")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("a refused first commit changed the scope file: %v", err)
	}
}
