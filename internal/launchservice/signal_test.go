package launchservice

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

const (
	launchSignalChildEnv  = "LAUNCHSERVICE_SIGNAL_CHILD"
	launchSignalScriptEnv = "LAUNCHSERVICE_SIGNAL_SCRIPT"
	launchSignalHeldEnv   = "LAUNCHSERVICE_SIGNAL_HELD"
)

// TestASigtermToTheRunAgentProcessEndsTheServicesGrandchild: a service started by Start, run by a launch
// whose RunAgent process gets a SIGTERM alone, ends the group spawn gave it, and so the grandchild the
// service forked. The launch runs in a child process, so the signal reaches it and not this test; the
// child installs its signal channel before Start, so the signal cannot arrive before it is handled.
// The service's own group (spawn's Setpgid) is what lets terminate reach the grandchild: without it the
// grandchild outlives the launch and the FIFO never reaches EOF.
func TestASigtermToTheRunAgentProcessEndsTheServicesGrandchild(t *testing.T) {
	if os.Getenv(launchSignalChildEnv) == "1" {
		runLaunchSignalChild()
	}
	t.Setenv("HOME", t.TempDir())
	h := procgrouptest.NewHolder(t)
	script := filepath.Join(t.TempDir(), "svc")
	procgrouptest.WriteProgram(t, script, h, "printf 'ready svc\\n' >&3\n")
	cmd := exec.Command(os.Args[0], "-test.run=^TestASigtermToTheRunAgentProcessEndsTheServicesGrandchild$")
	cmd.Env = append(os.Environ(), launchSignalChildEnv+"=1", launchSignalScriptEnv+"="+script, launchSignalHeldEnv+"="+h.Path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	procgrouptest.AwaitGrandchildEnd(t, h, func() {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
	}, done)
}

// runLaunchSignalChild is the launch: it starts the service, runs an agent that sleeps until a signal
// kills it, and exits with the agent's status once RunAgent has stopped the service.
func runLaunchSignalChild() {
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	plan := &Plan{Declared: Declared{Service: "svc", Pack: "p", Cmd: []string{os.Getenv(launchSignalScriptEnv)}},
		TokenEnv: paths.ServiceCallerTokenEnv("svc"), Token: strings.Repeat("ab", 32)}
	r, err := Start(plan, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	exe, _ := os.Executable()
	environ := append(os.Environ(), helperEnv+"=agent:sleep")
	os.Exit(RunAgent(exe, []string{"claude"}, environ, nil, nil, io.Discard, []*Running{r}, signals, "yolo host: "))
}
