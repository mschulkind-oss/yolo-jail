package approvalqueue

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const browserFixtureProcessEnv = "APPROVALQUEUE_BROWSER_FIXTURE_PROCESS"

// A real child outlives the launcher and writes Default only when the test
// releases it. No sleep or shutdown-speed assumption arranges this ordering.
func TestBrowserFixtureProcess(t *testing.T) {
	switch os.Getenv(browserFixtureProcessEnv) {
	case "fork-after-census":
		var b [1]byte
		if _, err := os.NewFile(3, "release").Read(b[:]); err != nil {
			os.Exit(7)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestBrowserFixtureProcess$")
		cmd.Env = replaceEnv(os.Environ(), browserFixtureProcessEnv, "forked-writer")
		cmd.ExtraFiles = []*os.File{os.NewFile(3, "release"), os.NewFile(4, "ready")}
		if err := cmd.Start(); err != nil {
			os.Exit(8)
		}
		os.Exit(0)
	case "forked-writer":
		if _, err := fmt.Fprintln(os.NewFile(4, "ready"), os.Getpid()); err != nil {
			os.Exit(9)
		}
		fallthrough
	case "writer":
		browserFixtureWriteProfile()
	case "leader":
		cmd := exec.Command(os.Args[0], "-test.run=^TestBrowserFixtureProcess$")
		cmd.Env = replaceEnv(os.Environ(), browserFixtureProcessEnv, "writer")
		cmd.Stderr = os.Stderr
		cmd.ExtraFiles = []*os.File{os.NewFile(3, "release")}
		if err := cmd.Start(); err != nil {
			os.Exit(2)
		}
		os.Exit(0) // Deliberately does not wait for its descendant.
	}
}

func browserFixtureWriteProfile() {
	release := os.NewFile(3, "release")
	_, _ = io.WriteString(os.Stderr, "writer ready\n")
	var b [1]byte
	if _, err := release.Read(b[:]); err != nil {
		os.Exit(3)
	}
	if os.Getenv("BROWSER_FIXTURE_SILENT") == "1" {
		os.Stderr.Close()
		if _, err := release.Read(b[:]); err != nil {
			os.Exit(6)
		}
	}
	if err := os.MkdirAll(filepath.Join(os.Getenv("BROWSER_FIXTURE_PROFILE"), "Default"), 0700); err != nil {
		os.Exit(4)
	}
	if err := os.WriteFile(os.Getenv("BROWSER_FIXTURE_WRITTEN"), b[:], 0600); err != nil {
		os.Exit(5)
	}
	os.Exit(0)
}

func TestBrowserCleanupDrainsLateDescendantBeforeReapingLeader(t *testing.T) {
	for _, tc := range []struct {
		name          string
		force, silent bool
	}{
		{name: "graceful"},
		{name: "failure guard kills only owned group", force: true},
		{name: "stderr EOF is not process exit", silent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			profile := filepath.Join(dir, "profile")
			if err := os.Mkdir(profile, 0700); err != nil {
				t.Fatal(err)
			}
			written := filepath.Join(dir, "written")
			release, send, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer release.Close()
			defer send.Close()
			stderr, stderrWriter, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestBrowserFixtureProcess$")
			cmd.Env = append(replaceEnv(os.Environ(), browserFixtureProcessEnv, "leader"),
				"BROWSER_FIXTURE_PROFILE="+profile, "BROWSER_FIXTURE_WRITTEN="+written)
			if tc.silent {
				cmd.Env = append(cmd.Env, "BROWSER_FIXTURE_SILENT=1")
			}
			cmd.ExtraFiles = []*os.File{release}
			cmd.Stderr = stderrWriter
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				stderr.Close()
				stderrWriter.Close()
				t.Fatal(err)
			}
			stderrWriter.Close()
			reaped := false
			defer func() {
				if !reaped {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
					_ = cmd.Wait()
				}
			}()
			ready, stderrDone := make(chan struct{}), make(chan struct{})
			var readErr error
			go func() {
				defer close(stderrDone)
				defer stderr.Close()
				sc := bufio.NewScanner(stderr)
				for sc.Scan() {
					if sc.Text() == "writer ready" {
						close(ready)
					}
				}
				readErr = sc.Err()
			}()
			select {
			case <-ready:
			case <-time.After(guard):
				t.Fatal("descendant did not report readiness")
			}

			watching := make(chan struct{}, 1)
			previousWatching := browserGroupExitWatching
			browserGroupExitWatching = func() {
				select {
				case watching <- struct{}{}:
				default:
				}
			}
			defer func() { browserGroupExitWatching = previousWatching }()
			closeRequested := false
			type stopResult struct {
				stopped bool
				err     error
			}
			finished := make(chan stopResult, 1)
			go func() {
				stopped, stopErr := stopHeadlessBrowserProcess(cmd, func() error { closeRequested = true; return nil }, func() (bool, error) {
					if !closeRequested {
						t.Error("stderr drain preceded graceful close request")
					}
					if cmd.ProcessState != nil {
						t.Error("leader reaped before descendant stderr drained; PGID no longer reserved")
					}
					if _, err := os.Stat(profile); err != nil {
						t.Errorf("profile removed before descendant finished: %v", err)
					}
					expired := make(chan time.Time, 1)
					if tc.force {
						expired <- time.Now() // Inject the failure event; do not wait out a short budget.
					} else if _, err := send.Write([]byte{1}); err != nil {
						t.Error(err)
					}
					return drainHeadlessBrowserStderr(cmd, stderrDone, func() error { return readErr }, expired)
				})
				finished <- stopResult{stopped, stopErr}
			}()
			if tc.silent {
				select {
				case <-watching:
				case result := <-finished:
					finished <- result
					t.Error("shutdown returned on stderr EOF before silent descendant exited")
				case <-time.After(guard):
					t.Error("process-exit observer was not armed")
				}
				if _, err := send.Write([]byte{2}); err != nil {
					t.Error(err)
				}
			}
			var result stopResult
			select {
			case result = <-finished:
			case <-time.After(guard):
				t.Fatal("browser fixture did not finish shutdown")
			}
			stopped, stopErr := result.stopped, result.err
			reaped = stopped
			if !stopped || (!tc.force && stopErr != nil) || (tc.force && (stopErr == nil || !strings.Contains(stopErr.Error(), "graceful shutdown"))) {
				t.Fatalf("stopped=%t error=%v", stopped, stopErr)
			}
			if tc.force {
				if _, err := os.Stat(written); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("forced descendant wrote after shutdown: %v", err)
				}
			} else if _, err := os.Stat(written); err != nil {
				t.Fatalf("descendant write was not completed before shutdown returned: %v", err)
			}
			if err := os.RemoveAll(profile); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(profile); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("profile retained after complete shutdown: %v", err)
			}
		})
	}
}
