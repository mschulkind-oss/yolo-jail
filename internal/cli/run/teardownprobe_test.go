package run

import (
	"os"
	"sync"
	"testing"
	"time"
)

func TestTeardownProbesExistingContainerOnceAcrossLoopholesAndTracking(t *testing.T) {
	cases := []struct {
		name     string
		probeRes ExecResult
		wantGone bool
	}{
		{
			name:     "gone",
			probeRes: ExecResult{Ran: true, RC: 0, Stdout: ""},
			wantGone: true,
		},
		{
			name:     "present",
			probeRes: ExecResult{Ran: true, RC: 0, Stdout: "deadbeef1234\n"},
			wantGone: false,
		},
		{
			name:     "unknown",
			probeRes: ExecResult{Ran: true, RC: 125},
			wantGone: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cname := "yolo-teardown-probe-" + tc.name
			o, trackFile, _ := trackingFixture(t, cname, tc.probeRes)
			skeleton := buildSkeletonForTest(t, cname, nil, nil, nil)
			socketsDir := t.TempDir()

			var mu sync.Mutex
			probeCalls := 0
			baseExec := o.Exec
			o.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
				if len(argv) >= 2 && argv[0] == "podman" && argv[1] == "ps" {
					mu.Lock()
					probeCalls++
					mu.Unlock()
				}
				return baseExec(argv, dir, env, timeout)
			}

			o.teardownAfterExit(nil, "", nil, socketsDir, cname, "podman", skeleton, 0)

			mu.Lock()
			gotProbes := probeCalls
			mu.Unlock()
			if gotProbes != 1 {
				t.Fatalf("podman ps probe calls = %d, want 1", gotProbes)
			}

			_, sockErr := os.Stat(socketsDir)
			_, trackErr := os.Stat(trackFile)
			_, skelErr := os.Stat(skeleton)
			if tc.wantGone {
				if !os.IsNotExist(sockErr) {
					t.Errorf("socketsDir survived gone teardown (err=%v)", sockErr)
				}
				if !os.IsNotExist(trackErr) {
					t.Errorf("tracking file survived gone teardown (err=%v)", trackErr)
				}
				if !os.IsNotExist(skelErr) {
					t.Errorf("skeleton survived gone teardown (err=%v)", skelErr)
				}
			} else {
				if sockErr != nil {
					t.Errorf("socketsDir missing after %s teardown: %v", tc.name, sockErr)
				}
				if trackErr != nil {
					t.Errorf("tracking file missing after %s teardown: %v", tc.name, trackErr)
				}
				if skelErr != nil {
					t.Errorf("skeleton missing after %s teardown: %v", tc.name, skelErr)
				}
			}
		})
	}
}
