//go:build linux

package run

import (
	"strconv"
	"strings"
	"syscall"
	"time"
)

// keeperSelfExe is what the keeper is spawned from, and what it spawns its own later self-execs
// from: the running binary's inode, which /proc/self/exe names even after `just install` has
// replaced the file at its path (docs/reference/jail-keeper.md JL-D5). Not
// execx.SelfExecArgv, which re-resolves os.Executable() to a path, and a keeper's scratch remover
// runs at a teardown days after the launch.
func keeperSelfExe() string { return "/proc/self/exe" }

// setChildDeathSignal gives a child the keeper starts an end of its own: the kernel sends it SIGTERM
// when the keeper dies, however it dies (JL-D32). Every socat forward and fronted daemon of a jail
// would otherwise run on unowned after a SIGKILLed keeper, reached by no pane close and killed by no
// reaper. The signal follows the THREAD that forked the child; the Go runtime ends a thread only
// when a goroutine locked to it exits, which nothing in a keeper does.
func setChildDeathSignal(attr *syscall.SysProcAttr) { attr.Pdeathsig = syscall.SIGTERM }

// keeperScopeTimeout bounds the scope move's one D-Bus call.
const keeperScopeTimeout = 5 * time.Second

// keeperScopeTimeoutStopUSec bounds systemd's wait when stopping yolo-jail-keeper-*.scope
// (15s instead of systemd's 90s default TimeoutStopSec).
const keeperScopeTimeoutStopUSec uint64 = 15 * 1000 * 1000

// keeperSessionShutdownCheckTimeout bounds the systemctl query that checks whether the user's
// systemd session is stopping.
const keeperSessionShutdownCheckTimeout = 2 * time.Second

// moveKeeperIntoScope moves this process into a transient systemd user scope of its own, before it
// starts anything, so the terminal's scope going (a logout under KillUserProcesses, systemd-oomd
// acting on the terminal's cgroup) does not take the jail's host services with it (§9.1). Every
// child started afterwards lands in the scope too.
//
// THROUGH busctl, systemd's own D-Bus client: StartTransientUnit with this pid in the unit's PIDs,
// the call podman makes for conmon. Not `systemd-run --user --scope`, which would exec the keeper
// in its own process and stop it being the launch's child. Where there is no user bus, no busctl,
// or the call fails, the keeper keeps the session of its own that its spawn gave it, and the
// returned line, which the keeper logs, says which (JL-D61).
func (o *Options) moveKeeperIntoScope(cname, slice string) (scope, line string) {
	if o.inContainer() {
		return "", "The background yolo process runs in a session of its own and no scope of its own, because there is no systemd user bus inside a container."
	}
	busctl, ok := o.LookPath("busctl")
	if !ok {
		return "", "The background yolo process runs in a session of its own and no scope of its own, because busctl is not on PATH."
	}
	pid := strconv.Itoa(o.Getpid())
	unit := "yolo-jail-keeper-" + cname + "-" + pid + ".scope"
	timeoutUSec := strconv.FormatUint(keeperScopeTimeoutStopUSec, 10)
	// A launch placed in a resource group's agent child slice puts the keeper's scope there too, so
	// the host services' I/O is inside the group's io.max; with no group the scope is unchanged.
	props := []string{"3", "PIDs", "au", "1", pid, "TimeoutStopUSec", "t", timeoutUSec}
	if slice != "" {
		props = []string{"4", "PIDs", "au", "1", pid, "Slice", "s", slice, "TimeoutStopUSec", "t", timeoutUSec}
	}
	argv := append([]string{busctl, "--user", "call", "org.freedesktop.systemd1",
		"/org/freedesktop/systemd1", "org.freedesktop.systemd1.Manager", "StartTransientUnit",
		"ssa(sv)a(sa(sv))", unit, "fail"}, props...)
	argv = append(argv, "Description", "s", "yolo jail keeper for "+cname, "0")
	res := o.Exec(argv, "", nil, keeperScopeTimeout)
	if !res.Ran || res.Timeout || res.RC != 0 {
		why := strings.TrimSpace(res.Stderr)
		if why == "" {
			why = execFailure(res)
		}
		return "", "The background yolo process could not move into a systemd user scope (" + why + "), so it runs in a session of its own and no scope of its own."
	}
	if slice != "" {
		return unit, "The background yolo process moved into the systemd user scope " + unit + " in the resource group's slice " + slice + "."
	}
	return unit, "The background yolo process moved into the systemd user scope " + unit + "."
}

// systemdSessionShuttingDown reports whether the user's systemd session is stopping (e.g.
// logout or host shutdown). During session shutdown, systemd is simultaneously tearing down
// podman-pause and libcontainer-*.scope; running podman CLI teardown commands from the keeper
// would spawn a fresh catatonit pause process inside the keeper's dying .scope and contend on
// podman's DB lock across N keepers.
func (o *Options) systemdSessionShuttingDown() bool {
	if o.inContainer() {
		return false
	}
	systemctl, ok := o.LookPath("systemctl")
	if !ok {
		return false
	}
	res := o.Exec([]string{systemctl, "--user", "is-system-running"}, "", nil, keeperSessionShutdownCheckTimeout)
	return res.Ran && strings.TrimSpace(res.Stdout) == "stopping"
}
