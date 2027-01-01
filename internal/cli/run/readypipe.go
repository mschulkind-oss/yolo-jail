package run

// readypipe.go is the launch's half of the readiness pipe (hostservice/readypipe.go): one of yolo's
// own daemons writes to it as soon as its listener is bound, and the readiness wait wakes on that.

import (
	"os"
	"os/exec"
	"strconv"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
)

// readyPipe is one spawn's pipe. A nil one is a spawn without it, whose wait watches the path
// instead, so every method accepts nil.
type readyPipe struct {
	r, w *os.File
}

// newReadyPipe makes a pipe, or returns nil when the host is out of descriptors: the wait then
// watches the path, as it does for any other command.
func newReadyPipe() *readyPipe {
	r, w, err := os.Pipe()
	if err != nil {
		return nil
	}
	return &readyPipe{r: r, w: w}
}

// attach hands cmd the write end and path, the one its bind is to signal for. It comes after every
// other extra file and the environment are in place.
func (p *readyPipe) attach(cmd *exec.Cmd, path string) {
	if p == nil {
		return
	}
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	fd := 3 + len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(cmd.ExtraFiles, p.w)
	cmd.Env = append(cmd.Env, hostservice.ReadyFDEnv+"="+strconv.Itoa(fd), hostservice.ReadyPathEnv+"="+path)
}

// started closes this process's write end, so the daemon's exit ends the pipe.
func (p *readyPipe) started() {
	if p != nil {
		_ = p.w.Close()
	}
}

// notify is the wait's event, nil without a pipe. Called once.
func (p *readyPipe) notify() <-chan struct{} {
	if p == nil {
		return nil
	}
	return hostservice.WatchReadyPipe(p.r)
}

// close ends the watch. started may already have closed the write end.
func (p *readyPipe) close() {
	if p != nil {
		_ = p.r.Close()
		_ = p.w.Close()
	}
}

// isInternalDaemonCommand reports whether a declared command is one of yolo's own daemons
// (`["yolo", "internal", "daemon", <name>, …]`), which adopt the pipe in internaldaemon.Run. The
// declared form is asked, before "yolo" becomes the pinned binary's path: another program is never
// handed a descriptor it does not know about.
func isInternalDaemonCommand(command []any) bool {
	return len(command) >= 4 && command[0] == "yolo" && command[1] == "internal" && command[2] == "daemon"
}
