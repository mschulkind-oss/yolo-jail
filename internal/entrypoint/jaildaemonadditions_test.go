package entrypoint

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const laterAddition = `[{"name":"later","cmd":["later","--listen","{listen}"],"listen":"127.0.0.1:1461"}]`

// additionsBoot runs the boot step with a stand-in supervisor that reports what it was told of the
// additions, and returns that report, "" when none was started.
func additionsBoot(t *testing.T, daemons, additions string, sessionPass bool, orphans ...orphanedJailDaemon) (string, error) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "started")
	bin := writeSupervisor(t, `printf 'additions=%s\n' "$`+paths.JailDaemonAdditionsEnv+`" > "`+out+`"; printf 'ready boot\n' >&3`)
	t.Setenv("PATH", filepath.Dir(bin))
	t.Setenv(paths.JailDaemonAdditionsEnv, additions)
	oldPID, oldLegacy, oldFind := supervisorPIDFile, legacySupervisorPIDFiles, findJailDaemonOrphans
	supervisorPIDFile, legacySupervisorPIDFiles = filepath.Join(t.TempDir(), "yolo-jaild.pid"), nil
	findJailDaemonOrphans = func(_, got string) ([]orphanedJailDaemon, error) {
		if got != additions {
			t.Errorf("the orphan check was given additions %q", got)
		}
		return orphans, nil
	}
	t.Cleanup(func() {
		supervisorPIDFile, legacySupervisorPIDFiles, findJailDaemonOrphans = oldPID, oldLegacy, oldFind
	})
	// Waiting on a required daemon's answer is what makes the stand-in's report complete to read.
	e := NewEnv(map[string]string{"YOLO_JAIL_DAEMONS": daemons, paths.JailDaemonAdditionsEnv: additions,
		paths.JailDaemonReadyNamesEnv: "boot"})
	e.Stderr = &bytes.Buffer{}
	startJailDaemons(&bootRun{e: e, target: bootContainer, sessionPass: sessionPass})
	if _, err := os.Stat(supervisorPIDFile); err != nil {
		return "", genFailuresError(e)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), genFailuresError(e)
}

// ONLY THE JAIL'S OWN BOOT starts a supervisor for eligible additions, and one a session's pass
// starts for the boot daemons is not told of any.
func TestOnlyTheMainBootStartsASupervisorForAdditions(t *testing.T) {
	const boot = `[{"name":"boot","cmd":["boot"]}]`
	for _, tc := range []struct {
		name, daemons, additions string
		session                  bool
		want                     string
	}{
		{"boot, additions alone", "", laterAddition, false, "additions=" + laterAddition + "\n"},
		{"boot, neither", "", "", false, ""},
		{"boot, no valid addition", "", `[{"name":"x"}]`, false, ""},
		{"session, additions alone", "", laterAddition, true, ""},
		{"session, boot daemons too", boot, laterAddition, true, "additions=\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := additionsBoot(t, tc.daemons, tc.additions, tc.session)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("supervisor started with %q, want %q", got, tc.want)
			}
		})
	}
}

// AN ADDED DAEMON WHOSE SUPERVISOR DIED IS AN ORPHAN, on a session's pass too: that is the only
// pass that can ever meet one.
func TestAnOrphanedAdditionRefusesASession(t *testing.T) {
	got, err := additionsBoot(t, "", laterAddition, true, orphanedJailDaemon{Name: "later", PID: 4242})
	if err == nil || !strings.Contains(err.Error(), "later (pid 4242)") || got != "" {
		t.Errorf("started %q, refusal %v", got, err)
	}
}

func TestFindOrphanedAdditionAtWhateverAddressItWasGiven(t *testing.T) {
	old := procRoot
	procRoot = t.TempDir()
	t.Cleanup(func() { procRoot = old })
	for pid, cmdline := range map[string]string{
		"101": "/opt/later\x00--listen\x00127.0.0.1:40123\x00",
		"102": "later\x00--listen\x00not-an-address\x00",
		"103": "other\x00--listen\x00127.0.0.1:40123\x00",
	} {
		if err := os.Mkdir(filepath.Join(procRoot, pid), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(procRoot, pid, "cmdline"), []byte(cmdline), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := findOrphanedJailDaemons("", laterAddition)
	if err != nil || len(got) != 1 || got[0] != (orphanedJailDaemon{Name: "later", PID: 101}) {
		t.Errorf("orphans = %+v, %v", got, err)
	}
}

func TestASupervisorAnsweringItsSocketIsAlive(t *testing.T) {
	oldPID, oldLegacy, oldAnswers := supervisorPIDFile, legacySupervisorPIDFiles, supervisorAnswers
	supervisorPIDFile, legacySupervisorPIDFiles = filepath.Join(t.TempDir(), "absent"), nil
	t.Cleanup(func() { supervisorPIDFile, legacySupervisorPIDFiles, supervisorAnswers = oldPID, oldLegacy, oldAnswers })
	for _, answers := range []bool{true, false} {
		supervisorAnswers = func() bool { return answers }
		if got := anyJailDaemonSupervisorAlive(); got != answers {
			t.Errorf("alive = %v with the socket answering %v", got, answers)
		}
	}
}
