// Package procgroup ends a cancelled child together with the children it started.
//
// GOOD-CITIZEN rule for unattended work (docs/design/goldfish-compliance.md §4.5): a cancelled or
// timed-out child is ended with its own children, so a grandchild cannot outlive the command that
// started it. Own makes the child lead a process group of its own and, when its context ends, sends
// SIGTERM to the group, waits up to Grace for the group to empty, then SIGKILLs it.
//
// A child that owns the user's terminal or a daemon meant to outlive its parent must not use Own.
package procgroup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

// Grace is how long a terminated group has to empty before it is killed.
const Grace = 2 * time.Second

// Own configures cmd, built with exec.CommandContext and not yet started, to lead its own process
// group and to end that whole group when its context ends. WaitDelay bounds a descendant that left
// the group and still holds the command's pipes; zero leaves WaitDelay unset.
func Own(cmd *exec.Cmd, waitDelay time.Duration) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		End(cmd.Process.Pid)
		return nil
	}
	if waitDelay > 0 {
		cmd.WaitDelay = waitDelay
	}
}

// End ends every process in group pgid: SIGTERM, up to Grace for the group to empty, then SIGKILL.
// A group that is already gone is done.
func End(pgid int) {
	gone := func() bool { return errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) }
	if err := syscall.Kill(-pgid, syscall.SIGTERM); errors.Is(err, syscall.ESRCH) {
		return
	}
	deadline := time.Now().Add(Grace)
	for !gone() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !gone() {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
}

// InterruptContext is parent cancelled by Ctrl-C (os.Interrupt) as well. A child run under it ends with
// its group when the terminal's interrupt reaches this process, not only when parent is cancelled: a
// function that starts a child outside the terminal's group passes its context through this first.
// stop releases the handler.
func InterruptContext(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, os.Interrupt)
}

// PipeDelay bounds how long a command's Wait blocks on output pipes that a descendant which left the
// group still holds. Command uses it so a covered child never blocks yolo on such a pipe.
const PipeDelay = 5 * time.Second

// Command is exec.CommandContext with Own applied: the child leads its own group, ends with its
// children when ctx ends, and its Wait is bounded by PipeDelay. A caller that can be interrupted must
// pass a context that the interrupt cancels; the group does not receive the terminal's Ctrl-C.
func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	Own(cmd, PipeDelay)
	return cmd
}

// OwnInterrupt is Own except that cancellation sends os.Interrupt to the group first, so a child that
// handles the interrupt can finish the write it is in. The caller must call Kill on the group after
// Wait when the context ended, since the group may still hold children after the interrupt.
func OwnInterrupt(cmd *exec.Cmd, waitDelay time.Duration) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
	}
	if waitDelay > 0 {
		cmd.WaitDelay = waitDelay
	}
}

// Kill ends every process still in group pgid with SIGKILL. A group that is already gone is done.
func Kill(pgid int) {
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}

// ContainerRuntime reports whether argv0's base name is `podman` or `container`: a container
// runtime whose grandchildren are the container's own processes, which the runtime ends itself.
// Such a command keeps the process-only kill at its timeout (docs/design/goldfish-compliance.md §4.5.1,
// amendment amend-item-part-end-timed-out-probes-mise-1).
func ContainerRuntime(argv0 string) bool {
	switch filepath.Base(argv0) {
	case "podman", "container":
		return true
	}
	return false
}

// LeadGroup makes the not-yet-started cmd lead its own process group, so KillTree and a signal
// to the group reach its grandchildren. It does nothing for a container runtime (ContainerRuntime).
func LeadGroup(cmd *exec.Cmd) {
	if len(cmd.Args) == 0 || ContainerRuntime(cmd.Args[0]) {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// KillTree ends a started cmd's process group with SIGKILL when the command leads one (LeadGroup),
// and the process alone otherwise. A timed-out child's grandchildren end with it.
func KillTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid {
		Kill(cmd.Process.Pid)
		return
	}
	_ = cmd.Process.Kill()
}
