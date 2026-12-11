package macosuser

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func makeStaged(t *testing.T, sd, leaf, name string, mtime time.Time) string {
	t.Helper()
	root := filepath.Join(sd, leaf, name)
	inner := filepath.Join(root, "sub")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inner, "f"), []byte("data"), 0o444); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{inner, root} {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(root, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return root
}

func emptyTable() ([]GuestProc, error) { return []GuestProc{{PID: 1}}, nil }

func TestReapStagedDirLiveKeptDeadReclaimedAndNewSiblingGated(t *testing.T) {
	for _, leaf := range []string{homeOverlayLeaf, ctxLeaf} {
		sd := t.TempDir()
		unsealOnCleanup(t, sd)
		old := time.Now().Add(-time.Hour)
		live := makeStaged(t, sd, leaf, "yolo-a", old)
		liveNew := makeStaged(t, sd, leaf, "yolo-a.new", old)
		dead := makeStaged(t, sd, leaf, "yolo-b", old)
		deadNew := makeStaged(t, sd, leaf, "yolo-b.new", old)
		sessions := t.TempDir()
		rec, err := openSessionRecord(sessions, SessionKey("yolo-a", "0123456789abcdef"))
		if err != nil {
			t.Fatal(err)
		}
		defer rec.close()

		dry := reapStagedDir(sd, leaf, sessions, emptyTable, hostRun(t), os.Geteuid(), false)
		if !dry.Applicable || dry.Declined != "" || len(dry.Removed) != 2 || len(dry.Kept) != 2 {
			t.Fatalf("%s dry: %+v", leaf, dry)
		}
		for _, p := range []string{live, liveNew, dead, deadNew} {
			if _, err := os.Stat(p); err != nil {
				t.Fatalf("dry run removed %s: %v", p, err)
			}
		}
		r := reapStagedDir(sd, leaf, sessions, emptyTable, hostRun(t), os.Geteuid(), true)
		for _, p := range []string{dead, deadNew} {
			if _, err := os.Lstat(p); !os.IsNotExist(err) {
				t.Errorf("%s not reclaimed (%v): %+v", p, err, r)
			}
		}
		for _, p := range []string{live, liveNew} {
			if _, err := os.Stat(p); err != nil {
				t.Errorf("live %s removed: %v", p, err)
			}
		}
		if r.Bytes() <= 0 {
			t.Errorf("bytes %d", r.Bytes())
		}
	}
}

func TestReapStagedDirKeepsATreeAnEscapedGuestMayRead(t *testing.T) {
	sd := t.TempDir()
	unsealOnCleanup(t, sd)
	p := makeStaged(t, sd, ctxLeaf, "yolo-a", time.Now().Add(-time.Minute))
	table := func() ([]GuestProc, error) {
		return []GuestProc{{PID: 1}, {PID: 88, PPID: 1, Sandbox: true, Start: time.Now()}}, nil
	}
	r := reapStagedDir(sd, ctxLeaf, "", table, hostRun(t), os.Geteuid(), true)
	if len(r.Removed) != 0 || len(r.Kept) != 1 {
		t.Errorf("removed %+v kept %+v", r.Removed, r.Kept)
	}
	if _, err := os.Stat(p); err != nil {
		t.Errorf("removed: %v", err)
	}
}

func TestReapStagedDirDeclinesWhenLivenessIsUnknown(t *testing.T) {
	sd := t.TempDir()
	unsealOnCleanup(t, sd)
	p := makeStaged(t, sd, ctxLeaf, "yolo-a", time.Now().Add(-time.Hour))

	r := reapStagedDir(sd, ctxLeaf, "", func() ([]GuestProc, error) { return nil, syscall.EPERM },
		hostRun(t), os.Geteuid(), true)
	if r.Declined == "" || len(r.Removed) != 0 {
		t.Errorf("procs error: declined %q removed %+v", r.Declined, r.Removed)
	}

	// A session record that cannot be asked: a record file that is a directory fails to open.
	sessions := t.TempDir()
	bad := filepath.Join(sessions, SessionKey("yolo-z", "0123456789abcdef")+sessionRecordSuffix)
	if err := os.Mkdir(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	r = reapStagedDir(sd, ctxLeaf, sessions, emptyTable, hostRun(t), os.Geteuid(), true)
	if r.Declined == "" || len(r.Removed) != 0 {
		t.Errorf("session records: declined %q removed %+v", r.Declined, r.Removed)
	}
	if _, err := os.Stat(p); err != nil {
		t.Errorf("removed: %v", err)
	}

	// The directory cannot be read: it is a file.
	sd2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(sd2, ctxLeaf), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if r := reapStagedDir(sd2, ctxLeaf, "", emptyTable, nil, os.Geteuid(), true); !r.Applicable || r.Declined == "" {
		t.Errorf("unreadable dir: %+v", r)
	}
}

func TestReapStagedDirKeepsAnotherUIDsAndIgnoresAnAbsentDir(t *testing.T) {
	sd := t.TempDir()
	unsealOnCleanup(t, sd)
	p := makeStaged(t, sd, homeOverlayLeaf, "yolo-a", time.Now().Add(-time.Hour))
	r := reapStagedDir(sd, homeOverlayLeaf, "", emptyTable, hostRun(t), os.Geteuid()+1, true)
	if len(r.Removed) != 0 || len(r.Kept) != 1 || r.Kept[0].Reason != "another account's" {
		t.Errorf("%+v", r)
	}
	if _, err := os.Stat(p); err != nil {
		t.Errorf("removed: %v", err)
	}
	if none := reapStagedDir(t.TempDir(), ctxLeaf, "", nil, nil, 0, true); none.Applicable || none.Declined != "" {
		t.Errorf("absent dir: %+v", none)
	}
}
