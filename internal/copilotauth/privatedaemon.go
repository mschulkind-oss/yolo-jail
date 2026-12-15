package copilotauth

// privatedaemon.go is the GitHub Copilot credential daemon of a launch with NO JAIL (`yolo host -- pi`,
// HD-R1). Each launch spawns its own copilot-auth-broker daemon at a private socket no other launch
// shares and ends it on exit, while sharing the host-only canonical store and refresh.lock.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/helperpin"
	"github.com/mschulkind-oss/yolo-jail/internal/logcap"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
)

// BrokerName is the loophole/daemon name for the Copilot credential broker.
const BrokerName = LoopholeName

// privateStartTimeout bounds the wait for a spawned daemon's private socket to answer.
const privateStartTimeout = 5 * time.Second

// PrivateLogPath is the log a jail-less launch's daemon writes under global storage.
func PrivateLogPath() string {
	return filepath.Join(paths.GlobalStorage(), "logs", "host-service-"+BrokerName+".log")
}

func privateSocket() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return filepath.Join(paths.HostSingletonDir,
		fmt.Sprintf("yolo-copilot-host-%d-%s.sock", os.Getpid(), hex.EncodeToString(b))), nil
}

// HelperPin resolves the pinned yolo a launch starts its helpers from.
type HelperPin func() (*helperpin.Pin, error)

type execFunc func() (string, error)

func pinnedExec(pin HelperPin) execFunc {
	return func() (string, error) {
		if pin == nil {
			return "", fmt.Errorf("this launch resolved no host yolo to start the Copilot credential service from. %s",
				reporoot.ReinstallSteps)
		}
		p, err := pin()
		if err != nil {
			return "", err
		}
		if p == nil || p.Path == "" {
			return "", fmt.Errorf("this launch resolved no host yolo to start the Copilot credential service from. %s",
				reporoot.ReinstallSteps)
		}
		if !p.Unchanged() {
			return "", fmt.Errorf("the yolo this launch pinned is no longer at %s (an upgrade removed or replaced it). %s",
				p.Path, reporoot.ReinstallSteps)
		}
		return p.Path, nil
	}
}

// StartPrivate spawns this launch's own copilot-auth-broker daemon and returns its private
// host-to-host socket once /v1/status answers, and an idempotent stop function that ends it.
func StartPrivate(stderr io.Writer, pin HelperPin, jail string) (string, func(), error) {
	return startPrivate(stderr, pinnedExec(pin), jail, DefaultStatePath())
}

// StartAccess spawns a launch-owned copilot-auth-broker daemon in --access-only
// mode and returns its private host-to-host socket.
func StartAccess(stderr io.Writer, pin HelperPin, jail string) (string, func(), error) {
	return startPrivateMode(stderr, pinnedExec(pin), jail, DefaultStatePath(), true)
}

func startPrivate(stderr io.Writer, exe execFunc, jail, statePath string) (string, func(), error) {
	return startPrivateMode(stderr, exe, jail, statePath, false)
}

func startPrivateMode(_ io.Writer, exe execFunc, jail, statePath string, accessOnly bool) (string, func(), error) {
	yolo, err := exe()
	if err != nil {
		return "", nil, err
	}
	fronted, err := privateSocket()
	if err != nil {
		return "", nil, fmt.Errorf("name the Copilot credential service's socket: %w", err)
	}
	hostSocket := HostSocketPath(fronted)
	if statePath == "" {
		statePath = filepath.Join(loopholes.StateDirFor(BrokerName), StateFileName)
	}
	argv := []string{yolo, "internal", "daemon", BrokerName,
		"--socket", fronted, "--state-file", statePath, "--end-with-pid", strconv.Itoa(os.Getpid())}
	if accessOnly {
		argv = append(argv, "--access-only")
	}
	logPath := PrivateLogPath()
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	cmd := exec.Command(argv[0], argv[1:]...)
	if lf, lerr := logcap.Open(logPath, 0o644); lerr == nil {
		cmd.Stdout, cmd.Stderr = lf, lf
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if jail != "" {
		cmd.Env = append(os.Environ(), helperpin.EnvJail+"="+jail)
	}
	if err := cmd.Start(); err != nil {
		return "", nil, fmt.Errorf("start the Copilot credential service: %w", err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	pid := cmd.Process.Pid
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	if err := waitPrivateStatus(hostSocket, exited); err != nil {
		stop()
		<-exited
		return "", nil, fmt.Errorf("the Copilot credential service did not start (%v); see %s", err, logPath)
	}
	return hostSocket, stop, nil
}

func waitPrivateStatus(socket string, exited <-chan struct{}) error {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socket)
			},
		},
		Timeout: time.Second,
	}
	defer client.CloseIdleConnections()

	deadline := time.Now().Add(privateStartTimeout)
	for {
		resp, err := client.Get("http://unix/v1/status")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("unexpected status %d", resp.StatusCode)
		}
		select {
		case <-exited:
			return fmt.Errorf("it exited at startup")
		default:
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("its socket did not answer within %s: %w", privateStartTimeout, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
