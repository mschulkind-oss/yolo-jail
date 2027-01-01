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
	"os/exec"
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
