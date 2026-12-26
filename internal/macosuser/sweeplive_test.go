package macosuser

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestSweepLiveDirsUsesLockedRecordLaunchID(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[fail], func(t *testing.T) {
			dir := t.TempDir()
			cname := cnameFor("/Users/Shared/yolo/proj", "")
			gone := SessionKey(cname, "0123456789abcdef")
			path := freeRecord(t, dir, gone)
			if err := os.WriteFile(path, []byte("L-ended\n"), 0600); err != nil {
				t.Fatal(err)
			}
			live := SessionKey(cname, "1111111111111111")
			heldRecord(t, dir, live)
			if err := os.WriteFile(filepath.Join(dir, live+sessionRecordSuffix), []byte("L-live\n"), 0600); err != nil {
				t.Fatal(err)
			}
			freeRecord(t, dir, SessionKey(cname, "2222222222222222"))
			unparseable := freeRecord(t, dir, "unparseable-key")
			if err := os.WriteFile(unparseable, []byte("L-unknown\n"), 0600); err != nil {
				t.Fatal(err)
			}
			bad := freeRecord(t, dir, SessionKey(cname, "3333333333333333"))
			if err := os.WriteFile(bad, []byte("../escape\n"), 0600); err != nil {
				t.Fatal(err)
			}
			var rec []string
			deps := mockDeps(&rec)
			cmd := LiveDirsRemoveCommands(cname, "L-ended", "")[0]
			expected := "run:" + strings.Join(cmd, " ")
			run := deps.Run
			deps.Run = func(argv []string) int {
				code := run(argv)
				if fail && slices.Equal(argv, cmd) {
					return 1
				}
				return code
			}
			var out bytes.Buffer
			sweepGoneSessions(deps, printer{w: &out}, dir)
			if !slices.Contains(rec, expected) {
				t.Fatalf("missing %q in %v", expected, rec)
			}
			for _, line := range rec {
				if strings.Contains(line, "live-files") && line != expected {
					t.Fatalf("unexpected live removal %q", line)
				}
			}
			if _, err := os.Stat(path); fail != (err == nil) {
				t.Fatalf("failure=%v record stat=%v", fail, err)
			}
			if _, err := os.Stat(filepath.Join(dir, live+sessionRecordSuffix)); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(unparseable); err != nil {
				t.Fatalf("unparseable key was touched: %v", err)
			}
			// The exact live removal above is the only anchor cleanup, even for empty/invalid records.
			var want [][]string
			for _, key := range []string{gone, SessionKey(cname, "2222222222222222"), SessionKey(cname, "3333333333333333")} {
				want = append(want, SessionCleanupCommands(key, "")...)
			}
			want = append(want, []string(cmd))
			for _, line := range rec {
				if !strings.HasPrefix(line, "run:") {
					t.Fatalf("unexpected operation %q", line)
				}
				found := false
				for _, c := range want {
					if line == "run:"+strings.Join(c, " ") {
						found = true
					}
				}
				if !found {
					t.Fatalf("unexpected cleanup %q", line)
				}
			}
		})
	}
}

func TestSessionRecordStoresValidatedLiveLaunch(t *testing.T) {
	dir := t.TempDir()
	key := SessionKey(cnameFor("/Users/Shared/yolo/proj", ""), "0123456789abcdef")
	rec, err := openSessionRecord(dir, key, "L-owned")
	if err != nil {
		t.Fatal(err)
	}
	defer rec.close()
	body, err := os.ReadFile(rec.path)
	if err != nil || strings.TrimSpace(string(body)) != "L-owned" {
		t.Fatalf("%q %v", body, err)
	}
	fi, err := os.Stat(rec.path)
	if err != nil || fi.Mode().Perm() != 0600 {
		t.Fatalf("%v %v", fi, err)
	}
}

func TestRunMacosUserOwnsOnlyKeeperlessLiveAnchors(t *testing.T) {
	for _, kept := range []bool{false, true} {
		var rec []string
		deps := mockDeps(&rec)
		dir := t.TempDir()
		deps.SessionRecordDir = func() string { return dir }
		opts := Options{Workspace: t.TempDir(), Config: jsonx.NewOrderedMap(), DryRun: false, LaunchID: "L-owned", KeeperOwnedLiveDirs: kept}
		deps.RunWithProxy = func([]string) int { return 0 }
		if rc := RunMacosUser(deps, opts); rc != 0 {
			t.Fatalf("rc=%d\n%s", rc, strings.Join(rec, "\n"))
		}
		cmd := LiveDirsRemoveCommands(cnameFor(resolvePathAbs(opts.Workspace), ""), "L-owned", "")[0]
		if got := slices.Contains(rec, "run:"+strings.Join(cmd, " ")); got == kept {
			t.Fatalf("keeper=%v removed=%v", kept, got)
		}
	}
}

func TestSessionTeardownKeepsRecordWhenLiveRemovalFails(t *testing.T) {
	dir := t.TempDir()
	key := SessionKey(cnameFor("/Users/Shared/yolo/proj", ""), "0123456789abcdef")
	record, err := openSessionRecord(dir, key, "L-owned")
	if err != nil {
		t.Fatal(err)
	}
	td := sessionTeardown{deps: Deps{RemovePath: func(string, bool) error { return errors.New("denied") }}}
	td.remove(LiveDirsRemoveCommands("workspace", "L-owned", t.TempDir()))
	var out bytes.Buffer
	td.finish(printer{w: &out}, record, key, "")
	if _, err := os.Stat(record.path); err != nil {
		t.Fatal(err)
	}
	held, state := claimGoneSessionRecord(record.path)
	if held != nil {
		held.Close()
	}
	if state != sessionGone {
		t.Fatalf("record not released: %v", state)
	}
}
