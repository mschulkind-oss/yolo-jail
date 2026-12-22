package integration

import (
	"strings"
	"testing"
)

// THE DISK GUARD OF THE APPLE CONTAINER PARITY JOB, pinned on Linux under -short. The parity job
// runs on a Mac that is a person's laptop, so nothing reclaims the space TestMacArchive* leaves
// behind. Two facts keep that from being silently dropped:
//
//   - a pre-job floor check runs BEFORE the parity tests, so a full disk stops the job loudly
//     instead of failing a launch somewhere less legible;
//   - an `if: always()` cleanup removes the throwaway probe refs and prunes, after the tests,
//     whatever their result.
//
// A step that is removed, reordered after the tests, or loses its `if: always()` turns this red.
func TestAppleContainerParityJobGuardsTheDisk(t *testing.T) {
	job, ok := workflowJobs(t, readWorkflow(t, acWorkflow))["apple-container"]
	if !ok {
		t.Fatalf("%s has no %q job; the disk guard is attached to nothing", acWorkflow, "apple-container")
	}

	guard, ok := stepContaining(job, "df -Pk /")
	if !ok {
		t.Fatalf("%s: the Apple Container job has no step that reads free space with `df -Pk /`", acWorkflow)
	}
	if !strings.Contains(guard, "container image prune") {
		t.Errorf("%s: the disk floor step never prunes Apple Container images before failing", acWorkflow)
	}
	if !strings.Contains(guard, "exit 1") {
		t.Errorf("%s: the disk floor step does not fail when the floor is still not met", acWorkflow)
	}
	if !strings.Contains(guard, "container image prune --all && container volume prune") {
		t.Errorf("%s: the disk floor failure does not name the recovery command", acWorkflow)
	}

	parity := strings.Index(job, "name: Apple Container parity tests")
	if parity < 0 {
		t.Fatalf("%s: the Apple Container job has no parity step", acWorkflow)
	}
	if strings.Index(job, guard) > parity {
		t.Errorf("%s: the disk floor step runs after the parity tests, not before them", acWorkflow)
	}

	cleanup, ok := stepContaining(job, "yolo-jail:failclosed-")
	if !ok {
		t.Fatalf("%s: the Apple Container job has no step removing the throwaway probe refs", acWorkflow)
	}
	if !strings.Contains(cleanup, "if: always()") {
		t.Errorf("%s: the probe-ref cleanup step is not `if: always()`, so a failed test leaves its image behind", acWorkflow)
	}
	if !strings.Contains(cleanup, "container image prune") {
		t.Errorf("%s: the cleanup step does not run `container image prune`", acWorkflow)
	}
}
