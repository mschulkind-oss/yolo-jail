package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// attemptOutputCap bounds how much of an attempt's stdout or stderr is read back. A
// `podman info --format json` answer is a few kilobytes; the cap only keeps a runaway
// stream from being read into memory whole.
const attemptOutputCap = 4 << 20

// RunPodmanAttempt is the real AttemptRunner (PR-D3 of podman-readiness.md). Three
// properties, each for a measured reason:
//
//   - OUTPUT GOES TO UNLINKED TEMP FILES, NEVER PIPES. With pipes, os/exec's Wait does not
//     return until every process holding them has closed them, which includes a podman
//     child that outlived its parent (measured: a 1 s timeout on `sh -c 'sleep 30 & sleep
//     100'` returned after 100 s). A file has no reader to wait for, and closing yolo's end
//     can never SIGPIPE a refresh half-way.
//   - ITS OWN PROCESS GROUP (Setpgid), so a Ctrl-C at the terminal reaches yolo, which stops
//     waiting, and not podman, which may be doing the refresh every later client needs.
//   - NEVER KILLED. At the deadline or on an interrupt this returns with Exited false and
//     the pid, and the process runs on. A goroutine keeps waiting for it so it is reaped
//     if it ends while yolo is still alive, and closes yolo's copies of the files then.
func RunPodmanAttempt(argv []string, deadline time.Time, interrupt <-chan struct{}) Attempt {
	start := time.Now()
	if len(argv) == 0 {
		return Attempt{StartErr: errEmptyArgv}
	}
	if len(argv) == 4 && argv[0] == "podman" && argv[1] == "info" && argv[2] == "--format" && argv[3] == "json" {
		if sock := DefaultPodmanSocketPath(os.Getenv); sock != "" {
			if rem := time.Until(deadline); rem > 0 {
				if rem > 3*time.Second {
					rem = 3 * time.Second
				}
				ctx, cancel := context.WithTimeout(context.Background(), rem)
				if interrupt != nil {
					go func() {
						select {
						case <-interrupt:
							cancel()
						case <-ctx.Done():
						}
					}()
				}
				body, err := NewPodmanSocketClient(sock).InfoJSON(ctx)
				cancel()
				if err == nil {
					return Attempt{Exited: true, RC: 0, Stdout: body, Duration: time.Since(start)}
				}
			}
		}
	}
	stdout, err := unlinkedTemp("yolo-podman-ready-*.out")
	if err != nil {
		return Attempt{StartErr: &ProbeScratchError{Err: err}}
	}
	stderr, err := unlinkedTemp("yolo-podman-ready-*.err")
	if err != nil {
		_ = stdout.Close()
		return Attempt{StartErr: &ProbeScratchError{Err: err}}
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		_ = stderr.Close()
		return Attempt{StartErr: err}
	}
	done := make(chan struct{})
	var rc int
	go func() {
		_ = cmd.Wait()
		if cmd.ProcessState != nil {
			rc = cmd.ProcessState.ExitCode()
		}
		close(done)
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-done:
		a := Attempt{Exited: true, RC: rc, Pid: cmd.Process.Pid, Duration: time.Since(start),
			Stdout: readBack(stdout), Stderr: readBack(stderr)}
		_ = stdout.Close()
		_ = stderr.Close()
		return a
	case <-timer.C:
		go closeWhenDone(done, stdout, stderr)
		return Attempt{Pid: cmd.Process.Pid, Duration: time.Since(start)}
	case <-interrupt:
		go closeWhenDone(done, stdout, stderr)
		return Attempt{Pid: cmd.Process.Pid, Duration: time.Since(start), Interrupted: true}
	}
}

// errEmptyArgv is the probe asked to run nothing: a yolo bug, which nothing will clear.
var errEmptyArgv = errors.New("empty argv")

// ProbeScratchError is a start error of yolo's own, not podman's: the attempt could not
// create the scratch files that hold podman's answer (unlinkedTemp), so podman never ran.
// ClassifyStartError reports it as that, with its own fix, never as a podman that could not
// be started.
type ProbeScratchError struct{ Err error }

func (e *ProbeScratchError) Error() string {
	return "yolo could not create the scratch file for podman's answer: " + e.Err.Error()
}

func (e *ProbeScratchError) Unwrap() error { return e.Err }

// tryMemfdTemp and createTempFile are package seams so tests can exercise the
// fallback and scratch-error paths without filling /tmp or breaking the host.
var (
	tryMemfdTemp   = memfdTemp
	createTempFile = os.CreateTemp
)

// unlinkedTemp creates an anonymous or unlinked scratch file for one probe stream.
// On Linux it prefers memfd_create so /tmp exhaustion never wedges readiness probes;
// otherwise it creates an unlinked temp file in TMPDIR (/tmp) and falls back to
// yolo's disk-backed storage dir on ENOSPC/EDQUOT. Only the two descriptors (yolo's
// and the child's) keep an unlinked file alive, so nothing is left behind whichever
// way either process ends.
func unlinkedTemp(pattern string) (*os.File, error) {
	if f, err := tryMemfdTemp(pattern); err == nil {
		return f, nil
	} else if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) {
		return nil, err
	}
	f, err := unlinkedTempIn("", pattern)
	if err == nil {
		return f, nil
	}
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		if dir, dirErr := fallbackScratchDir(); dirErr == nil {
			if fb, fbErr := unlinkedTempIn(dir, pattern); fbErr == nil {
				return fb, nil
			}
		}
	}
	return nil, err
}

func unlinkedTempIn(dir, pattern string) (*os.File, error) {
	f, err := createTempFile(dir, pattern)
	if err != nil {
		return nil, err
	}
	_ = os.Remove(f.Name())
	return f, nil
}

func fallbackScratchDir() (string, error) {
	dir := filepath.Join(paths.GlobalStorage(), "podman-ready")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// readBack reads a file from its start, up to attemptOutputCap. ReadAt, because the child
// shared this descriptor's offset and left it at the end.
func readBack(f *os.File) string {
	b, _ := io.ReadAll(io.NewSectionReader(f, 0, attemptOutputCap))
	return string(b)
}

func closeWhenDone(done <-chan struct{}, files ...*os.File) {
	<-done
	for _, f := range files {
		_ = f.Close()
	}
}
