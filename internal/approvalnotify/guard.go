package approvalnotify

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// GuardVerb is the hidden `yolo internal` verb of the guardian: a detached process that
// closes a posted notification by id when the notifier that posted it dies without running
// a handler (SIGKILL, OOM), or its process group is SIGKILLed after the stop grace.
const GuardVerb = "approval-notify-guard"

// releaseByte is what a notifier writes after it closed its own notification.
const releaseByte = 'r'

// spawnGuard starts the guardian in its own session, so the SIGKILL the broker sends the
// hook's process group does not reach it. It holds the id until stdin closes with no
// release byte: the kernel closes the pipe when the notifier dies, however it dies.
func spawnGuard(bin, address string, owner string, id uint32) (func(), error) {
	cmd := exec.Command(bin, "internal", GuardVerb)
	cmd.Env = append(os.Environ(), "DBUS_SESSION_BUS_ADDRESS="+address)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	w, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	go func() { _ = cmd.Wait() }()
	if _, err = fmt.Fprintf(w, "%s %d\n", owner, id); err != nil {
		_ = w.Close()
		return nil, err
	}
	return func() { _, _ = w.Write([]byte{releaseByte}); _ = w.Close() }, nil
}

// GuardMain is the guardian entry point.
func GuardMain(args []string) int {
	return guardRun(context.Background(), os.Stdin, os.Stderr, os.Getenv("DBUS_SESSION_BUS_ADDRESS"), connectBus)
}

// guardRun reads "<owner> <id>\n", then waits for the notifier: a release byte means it
// withdrew itself and nothing is left to do; end of input with none means it died.
func guardRun(ctx context.Context, in io.Reader, errout io.Writer, address string, dial func(context.Context, string) (Bus, error)) int {
	r := bufio.NewReader(in)
	line, err := r.ReadString('\n')
	if err != nil {
		return 1
	}
	f := strings.Fields(line)
	var n uint64
	var perr error = errors.New("fields")
	if len(f) == 2 {
		n, perr = strconv.ParseUint(f[1], 10, 32)
	}
	if perr != nil || n == 0 || !strings.HasPrefix(f[0], ":") {
		fmt.Fprintln(errout, "approval-notify-guard: malformed handoff")
		return 1
	}
	owner, id := f[0], uint32(n)
	if b, rerr := r.ReadByte(); rerr == nil && b == releaseByte {
		return 0
	} else if rerr != nil && !errors.Is(rerr, io.EOF) {
		return 1
	}
	if address == "" {
		return 1
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	bus, err := dial(c, address)
	if err != nil {
		fmt.Fprintln(errout, failure(err))
		return 1
	}
	defer bus.Close()
	// A replacement daemon must never receive an old numeric id.
	if current, err := bus.Owner(c); err != nil || current != owner {
		return 0
	}
	if err := bus.CloseNotification(c, owner, id); err != nil {
		fmt.Fprintln(errout, failure(fmt.Errorf("withdraw: %w", err)))
		return 1
	}
	return 0
}
