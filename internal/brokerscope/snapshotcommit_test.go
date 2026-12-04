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
