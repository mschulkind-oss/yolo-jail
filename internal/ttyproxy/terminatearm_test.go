//go:build linux

package ttyproxy

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"testing"
	"time"
)

const armRaceRoleEnv = "YOLO_TTYPROXY_ARM_RACE_ROLE"

// TestTheTerminateArmOwnsTheExit pins the race CI hit on 2026-09-28 (run 36443241222,
// TestSignalArmReleasesTheFallbackTree): killing the child must not let RunWithProxy
// return before the terminate arm's os.Exit. SIGTERM is raised from the pump's first
// stdin read, after the arm is registered. The arm then waits until the killed child
// has been reaped and the pump has reached a no-return boundary. Only the parent
// releases the arm, so neither a timeout nor scheduler speed can stand in for that
// observation. StageDrainDone cannot be the barrier: termination forbids that drain.
func TestTheTerminateArmOwnsTheExit(t *testing.T) {
	if os.Getenv(armRaceRoleEnv) == "proxy" {
		ready := os.NewFile(3, "arm-held-ready")
		release := os.NewFile(4, "arm-release")
		master, slave, err := openPty()
		if err != nil {
			os.Stdout.WriteString("SKIP-NO-PTY\n")
			os.Exit(0)
		}
		defer syscall.Close(master)
		os.Stdin = os.NewFile(uintptr(slave), "pty-slave")

		terminationBlocked := make(chan struct{})
		var parkOnce, raiseOnce sync.Once
		beforeTerminateExit = func() {
			select {
			case <-terminationBlocked:
			case <-time.After(childDeadline):
				os.Stdout.WriteString("pump never reached a no-return boundary\n")
				os.Exit(2)
			}
			if _, err := ready.Write([]byte{'A'}); err != nil {
				os.Exit(2)
			}
			var b [1]byte
			if _, err := io.ReadFull(release, b[:]); err != nil || b[0] != 'R' {
				os.Exit(2)
			}
		}
		obs := Observer{
			Input: func(int, string) {
				raiseOnce.Do(func() { _ = syscall.Kill(os.Getpid(), syscall.SIGTERM) })
			},
			terminationBlocked: func() {
				parkOnce.Do(func() { close(terminationBlocked) })
			},
		}
		// Typed before the run starts: it waits in the terminal until the pump reads it.
		if _, err := syscall.Write(master, []byte("x")); err != nil {
			os.Stdout.WriteString("write to the fake terminal: " + err.Error() + "\n")
			os.Exit(2)
		}
		_, _ = RunWithProxyObserved([]string{"sleep", "5"}, nil, nil, obs)
		os.Stdout.WriteString("RETURNED\n")
		os.Exit(3)
	}
	ready, readyWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ready.Close()
	defer readyWriter.Close()
	releaseReader, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseReader.Close()
	defer release.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestTheTerminateArmOwnsTheExit$", "-test.count=1")
	cmd.Env = append(os.Environ(), armRaceRoleEnv+"=proxy")
	cmd.ExtraFiles = []*os.File{readyWriter, releaseReader}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = readyWriter.Close()
	_ = releaseReader.Close()
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	observed := make(chan error, 1)
	go func() {
		var b [1]byte
		_, err := io.ReadFull(ready, b[:])
		if err == nil && b[0] != 'A' {
			err = errors.New("unexpected arm barrier receipt")
		}
		observed <- err
	}()
	select {
	case err := <-observed:
		if err != nil {
			waitErr := cmd.Wait()
			waited = true
			if out.String() == "SKIP-NO-PTY\n" {
				t.Skip("no pty available")
			}
			t.Fatalf("arm did not reach the held termination barrier: %v, wait=%v\n%s", err, waitErr, out.String())
		}
	case <-time.After(childDeadline):
		t.Fatal("arm did not reach the held termination barrier")
	}
	if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("proxy exited before parent released the terminate arm: %v", err)
	}
	if _, err := release.Write([]byte{'R'}); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	waited = true
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 128+int(syscall.SIGTERM) || bytes.Contains(out.Bytes(), []byte("RETURNED")) {
		t.Fatalf("proxy exit = %v, want %d from the terminate arm (RunWithProxy must not return once the arm has begun)\n%s",
			err, 128+int(syscall.SIGTERM), out.String())
	}
}
