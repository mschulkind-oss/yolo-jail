package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

// BG-D13 (Tasks 11 and 12): a pre-build host or runtime failure writes no cooldown record, a genuine
// in-build failure writes one and the same boot honors it, and a record from another boot is ignored.
// The clock and the boot identity are injected; nothing sleeps.

// withPackTreeBoot injects the host's boot identity for one test.
func withPackTreeBoot(t *testing.T, boot string) {
	t.Helper()
	prev := packTreeBootID
	packTreeBootID = func() string { return boot }
	t.Cleanup(func() { packTreeBootID = prev })
}

func packTreeFailureFixture(t *testing.T) forkBuild {
	t.Helper()
	f, digest := packTreeBuildFixture(t, "exit 3")
	b := forkBuild{Fork: f, Commit: digest, Platform: "linux/amd64"}
	if err := os.MkdirAll(filepath.Dir(packTreeFailurePath(b)), 0o755); err != nil {
		t.Fatal(err)
	}
	return b
}

// Pre-build failures (nix, the runtime, staging, a source, a deferral) write no record, and the
// earlier record, if there is one, stands.
func TestAPreBuildFailureWritesNoPackTreeCooldown(t *testing.T) {
	withPackTreeBoot(t, "boot-a")
	b := packTreeFailureFixture(t)
	cases := map[string]error{
		"the jail stopped before its build line": errForkBuildNotStarted,
		"a staging error":                        forkStagingError{errors.New("stage: no space")},
		"a source that did not reach the jail":   forkSourceError{errors.New("checkout failed")},
		"a retained workspace":                   errForkBuildWorkspaceRetained,
		"placement failed with positive status":  forkBuildLineFailed{line: 3},
		"an interrupted build line":              forkBuildLineFailed{started: true, line: -1},
		"a driver failed after the build":        forkBuildLineFailed{started: true, line: 0},
		"an Apple Container deferral":            appleBuildDeferred{reason: "busy"},
		"an Apple Container pending build":       &appleBuildPending{},
	}
	for name, err := range cases {
		recordPackTreeOutcome(b, buildMode{}, err)
		if _, serr := os.Stat(packTreeFailurePath(b)); serr == nil {
			t.Errorf("%s wrote a cooldown record; a pre-build failure must not", name)
		}
	}
}

// A genuine in-build failure writes the record, the same boot honors it, and a pre-build failure
// after it leaves that record standing.
func TestAnInBuildFailureWritesAndHonorsTheCooldownInTheSameBoot(t *testing.T) {
	withPackTreeBoot(t, "boot-a")
	b := packTreeFailureFixture(t)
	now := time.Now()
	prevNow := packTreeNow
	packTreeNow = func() time.Time { return now }
	t.Cleanup(func() { packTreeNow = prevNow })

	recordPackTreeOutcome(b, buildMode{}, forkBuildLineFailed{started: true, line: 3})
	rec := backedOffPackTreeFailure(b, now)
	if rec == nil {
		t.Fatal("an in-build failure wrote no record the same boot honors")
	}
	if rec.BootID != "boot-a" {
		t.Errorf("the record's boot_id is %q, want the boot it was written in", rec.BootID)
	}
	if rec := waitedPackTreeFailure(b, now.Add(-time.Second)); rec == nil {
		t.Error("a waiter in the same boot does not take the in-build failure")
	}

	recordPackTreeOutcome(b, buildMode{}, errForkBuildNotStarted)
	if backedOffPackTreeFailure(b, now) == nil {
		t.Error("a later pre-build failure removed the earlier in-build record")
	}
}

// A record from another boot, or a legacy one with no boot identity, is ignored by both readers once
// the current boot is known, so a pre-reboot failure does not block a post-reboot launch.
func TestAPackTreeRecordFromAnotherBootIsIgnoredAfterReboot(t *testing.T) {
	b := packTreeFailureFixture(t)
	now := time.Now()
	for _, old := range []string{"boot-old", ""} {
		withPackTreeBoot(t, "boot-a")
		rec := packTreeFailure{PID: 1, Time: now, Error: "exit status 3", BootID: old}
		data := mustMarshalFailure(t, rec)
		if err := os.WriteFile(packTreeFailurePath(b), data, 0o644); err != nil {
			t.Fatal(err)
		}
		withPackTreeBoot(t, "boot-new")
		if got := backedOffPackTreeFailure(b, now); got != nil {
			t.Errorf("record from boot %q honored after reboot by the back-off", old)
		}
		if got := waitedPackTreeFailure(b, now.Add(-time.Second)); got != nil {
			t.Errorf("record from boot %q taken by a waiter after reboot", old)
		}
	}
}

func mustMarshalFailure(t *testing.T, rec packTreeFailure) []byte {
	t.Helper()
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Run the real placement script inside the substituted jail, retaining its real installer status.
// This pins buildFork's classification and record writer, not only the cooldown helper.
func TestPackTreePreBuildFailureRetriesAndInBuildFailureBacksOff(t *testing.T) {
	for _, failure := range []string{"startup", "mkdir", "cp", "cd", "build", "missing output"} {
		t.Run(failure, func(t *testing.T) {
			boot := "boot-a"
			prevBoot := packTreeBootID
			packTreeBootID = func() string { return boot }
			t.Cleanup(func() { packTreeBootID = prevBoot })
			build := "exit 3"
			if failure == "missing output" {
				build = "true"
			}
			f, digest := packTreeBuildFixture(t, build)
			b := forkBuild{Fork: f, Commit: digest, Platform: "linux/amd64"}
			runs := 0
			withFakeCaptureJail(t, func(o run.Options) int {
				runs++
				if failure == "startup" {
					return 125
				}
				writeFile(t, filepath.Join(o.Workspace, forkToolchainLeaf), "toolchain\n")
				home := t.TempDir()
				script := strings.ReplaceAll(o.Args[len(o.Args)-1], containerWorkspace, o.Workspace)
				switch failure {
				case "mkdir":
					writeFile(t, filepath.Join(home, ".local"), "not a directory")
				case "cp":
					if err := os.RemoveAll(filepath.Join(o.Workspace, forkSourceLeaf)); err != nil {
						t.Fatal(err)
					}
				case "cd":
					// Bash's cd builtin deterministically fails after the real mkdir and cp succeeded.
					script = "cd() { return 9; }; " + script
				}
				cmd := exec.Command("bash", "-c", script)
				cmd.Env = append(os.Environ(), "HOME="+home)
				out, err := cmd.CombinedOutput()
				status := capture.InstallerExitStatus(err)
				if status <= 0 {
					t.Fatalf("expected placement/build failure: %s", out)
				}
				if err := capture.WriteInstallerStatus(filepath.Join(o.Workspace, capture.InstallerStatusLeaf), status); err != nil {
					t.Fatal(err)
				}
				_, witnessErr := os.Stat(filepath.Join(o.Workspace, capture.BuildStartedLeaf))
				started := failure == "build" || failure == "missing output"
				if (witnessErr == nil) != started {
					t.Fatalf("build-start witness present = %v, want %v", witnessErr == nil, started)
				}
				return 1 // the capture driver reports 1, independently of the installer's status
			})
			mode := buildMode{lock: pidlock.Mode{Wait: true, Bound: time.Minute}, runJail: func(staging string, b forkBuild, s captureStreams) int {
				return forkBuildRunJail(staging, b, s, false)
			}}
			_, err := buildFork(b, mode, io.Discard, io.Discard, false)
			if err == nil || runs != 1 {
				t.Fatalf("first build: %v, %d runs", err, runs)
			}
			cacheable := failure == "build" || failure == "missing output"
			_, statErr := os.Stat(packTreeFailurePath(b))
			if cacheable && statErr != nil {
				t.Fatalf("build failure wrote no cooldown: %v", statErr)
			}
			if !cacheable && !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("pre-build failure wrote a cooldown: %v", statErr)
			}
			_, err = buildFork(b, mode, io.Discard, io.Discard, false)
			var backoff packTreeBackoff
			if cacheable {
				if !errors.As(err, &backoff) || runs != 1 {
					t.Fatalf("same boot: %v, %d runs, want cooldown", err, runs)
				}
				boot = "boot-b"
				_, err = buildFork(b, mode, io.Discard, io.Discard, false)
				if err == nil || errors.As(err, &backoff) || runs != 2 {
					t.Fatalf("new boot: %v, %d runs, want retry", err, runs)
				}
			} else if err == nil || errors.As(err, &backoff) || runs != 2 {
				t.Fatalf("next launch: %v, %d runs, want immediate retry", err, runs)
			}
		})
	}
}

func TestPackTreeCooldownWithoutBootIdentityUsesTimestampChecks(t *testing.T) {
	withPackTreeBoot(t, "")
	b := packTreeFailureFixture(t)
	now := time.Now()
	rec := packTreeFailure{Time: now, Error: "build failed", BootID: "unavailable-old-boot"}
	if err := os.WriteFile(packTreeFailurePath(b), mustMarshalFailure(t, rec), 0o644); err != nil {
		t.Fatal(err)
	}
	if backedOffPackTreeFailure(b, now) == nil || waitedPackTreeFailure(b, now.Add(-time.Second)) == nil {
		t.Fatal("unavailable boot identity must preserve timestamp-eligible records")
	}
	if backedOffPackTreeFailure(b, now.Add(packTreeBackoffTTL)) != nil || waitedPackTreeFailure(b, now.Add(time.Second)) != nil {
		t.Fatal("unavailable boot identity must still reject timestamp-ineligible records")
	}
}
