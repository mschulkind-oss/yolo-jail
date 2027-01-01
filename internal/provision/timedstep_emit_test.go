package provision

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestTimedSubphasesWriteTheirPerfRecords runs the real subphase steps the container's provisioning
// stage composes (StepPruneStore, StepRunVenvPrecreate, StepRunBootstrap) under bash, with the perf
// log set, and reads back the record each one leaves. A subphase whose step writes no record is time
// the provisioning record cannot attribute.
func TestTimedSubphasesWriteTheirPerfRecords(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on PATH; the subphase records are written by a shell")
	}
	for _, tc := range []struct{ phase, step string }{
		{"prune", StepPruneStore},
		{"venv", StepRunVenvPrecreate},
		{"bootstrap", StepRunBootstrap},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			home := t.TempDir()
			perf := filepath.Join(home, "provision-perf.log")
			cmd := exec.Command(bash, "-c", tc.step)
			cmd.Env = []string{"HOME=" + home, "MISE_DATA_DIR=" + home, PerfLogEnv + "=" + perf, "PATH=" + os.Getenv("PATH")}
			// The step's own status is not under test: a subphase whose tool is absent still records its line.
			_ = cmd.Run()
			b, err := os.ReadFile(perf)
			if err != nil {
				t.Fatalf("no perf record written: %v", err)
			}
			lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
			if len(lines) != 1 || !strings.HasPrefix(lines[0], tc.phase+"\t-\t") {
				t.Errorf("perf records = %q, want one %q record", lines, tc.phase)
			}
		})
	}
}
