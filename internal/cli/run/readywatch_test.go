package run

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestEventDrivenReadinessFastSocketAndFrontPublication(t *testing.T) {
	t.Run("unix socket binds after wait starts", func(t *testing.T) {
		root, err := os.MkdirTemp(testtmp.ShortDir(), "yj-ready-sock-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(root)
		sockPath := filepath.Join(root, "daemon.sock")

		firstProbe := make(chan struct{})
		var probeOnce sync.Once
		var probes atomic.Int32
		reachable := func() bool {
			probes.Add(1)
			ok := socketConnectable(sockPath, 50*time.Millisecond)
			probeOnce.Do(func() { close(firstProbe) })
			return ok
		}

		lnErr := make(chan error, 1)
		lnDone := make(chan net.Listener, 1)
		go func() {
			<-firstProbe
			ln, err := net.Listen("unix", sockPath)
			if err != nil {
				lnErr <- err
				return
			}
			lnDone <- ln
		}()

		o := &Options{ServiceReadyTimeout: 5 * time.Second}
		failure := o.waitServiceReadyUntilWithEvents(
			time.Now().Add(5*time.Second),
			sockPath,
			nil,
			reachable,
			nil,
			nil,
			nil,
			5*time.Second,
		)
		select {
		case err := <-lnErr:
			t.Fatalf("listen unix: %v", err)
		case ln := <-lnDone:
			_ = ln.Close()
		}
		if failure != "" {
			t.Fatalf("unexpected readiness failure: %s", failure)
		}
		if probes.Load() < 2 {
			t.Fatalf("expected at least 2 probes (initial + event wakeup), got %d", probes.Load())
		}
	})

	t.Run("frontRun publishes endpoint after wait starts", func(t *testing.T) {
		root, err := os.MkdirTemp(testtmp.ShortDir(), "yj-ready-front-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(root)
		upstreamPath := filepath.Join(root, "upstream.sock")
		upLn, err := net.Listen("unix", upstreamPath)
		if err != nil {
			t.Fatalf("listen upstream: %v", err)
		}
		defer upLn.Close()

		epPath := filepath.Join(root, "front.endpoint")
		stop := make(chan struct{})
		frontDone, frontFailed := frontRun(epPath, "127.0.0.1", upstreamPath, stop, svcendpoint.FrontOptions{})
		defer func() {
			close(stop)
			<-frontDone
		}()

		if failure := frontPublishFailure(epPath, 5*time.Second, frontFailed); failure != "" {
			t.Fatalf("frontPublishFailure = %q, want empty", failure)
		}
		if !svcendpoint.Probe(epPath) {
			t.Fatalf("endpoint %s did not probe valid after frontPublishFailure returned", epPath)
		}
	})

	t.Run("channel notification triggers immediate readiness", func(t *testing.T) {
		notify := make(chan struct{}, 1)
		firstProbe := make(chan struct{})
		var probeOnce sync.Once
		var ready atomic.Bool
		reachable := func() bool {
			ok := ready.Load()
			probeOnce.Do(func() { close(firstProbe) })
			return ok
		}

		go func() {
			<-firstProbe
			ready.Store(true)
			notify <- struct{}{}
		}()

		o := &Options{ServiceReadyTimeout: 5 * time.Second}
		failure := o.waitServiceReadyUntilWithEvents(
			time.Now().Add(5*time.Second),
			"",
			notify,
			reachable,
			nil,
			nil,
			nil,
			5*time.Second,
		)
		if failure != "" {
			t.Fatalf("unexpected readiness failure: %s", failure)
		}
	})
}

func TestEventDrivenReadinessRefusal(t *testing.T) {
	t.Run("refused channel ends wait with serviceRefusedStartup", func(t *testing.T) {
		refused := make(chan struct{})
		firstProbe := make(chan struct{})
		var probeOnce sync.Once
		reachable := func() bool {
			probeOnce.Do(func() { close(firstProbe) })
			return false
		}
		go func() {
			<-firstProbe
			close(refused)
		}()

		o := &Options{ServiceReadyTimeout: 5 * time.Second}
		failure := o.waitServiceReadyUntilWithEvents(
			time.Now().Add(5*time.Second),
			"",
			make(chan struct{}),
			reachable,
			nil,
			refused,
			nil,
			5*time.Second,
		)
		if failure != serviceRefusedStartup {
			t.Fatalf("failure = %q, want %q", failure, serviceRefusedStartup)
		}
	})

	t.Run("socket acceptance remains authority over refusal", func(t *testing.T) {
		refused := make(chan struct{})
		close(refused)
		var calls atomic.Int32
		reachable := func() bool {
			// First call (before select) returns false; second call (on refusal)
			// observes the service became reachable.
			return calls.Add(1) >= 2
		}

		o := &Options{ServiceReadyTimeout: 5 * time.Second}
		failure := o.waitServiceReadyUntilWithEvents(
			time.Now().Add(5*time.Second),
			"",
			make(chan struct{}),
			reachable,
			nil,
			refused,
			nil,
			5*time.Second,
		)
		if failure != "" {
			t.Fatalf("failure = %q, want empty when socket is reachable", failure)
		}
	})
}

func TestEventDrivenReadinessEarlyExit(t *testing.T) {
	t.Run("non-zero exit fails immediately", func(t *testing.T) {
		cmd := exec.Command("sh", "-c", "exit 2")
		if err := cmd.Start(); err != nil {
			t.Fatalf("start command: %v", err)
		}
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()

		o := &Options{ServiceReadyTimeout: 5 * time.Second}
		failure := o.waitServiceReadyUntilWithEvents(
			time.Now().Add(5*time.Second),
			"",
			make(chan struct{}),
			func() bool { return false },
			exited,
			nil,
			cmd,
			5*time.Second,
		)
		if !strings.HasPrefix(failure, "exited at startup (") {
			t.Fatalf("failure = %q, want prefix %q", failure, "exited at startup (")
		}
	})

	t.Run("reachable service wins even after exit", func(t *testing.T) {
		cmd := exec.Command("sh", "-c", "exit 2")
		if err := cmd.Start(); err != nil {
			t.Fatalf("start command: %v", err)
		}
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()
		<-exited

		o := &Options{ServiceReadyTimeout: 5 * time.Second}
		failure := o.waitServiceReadyUntilWithEvents(
			time.Now().Add(5*time.Second),
			"",
			make(chan struct{}),
			func() bool { return true },
			exited,
			nil,
			cmd,
			5*time.Second,
		)
		if failure != "" {
			t.Fatalf("failure = %q, want empty when service is reachable", failure)
		}
	})
}

func TestEventDrivenReadinessDaemonizingWrapper(t *testing.T) {
	t.Run("exits 0 while child binds socket later", func(t *testing.T) {
		root, err := os.MkdirTemp(testtmp.ShortDir(), "yj-ready-daemon-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(root)
		sockPath := filepath.Join(root, "child.sock")

		cmd := exec.Command("sh", "-c", "exit 0")
		if err := cmd.Start(); err != nil {
			t.Fatalf("start command: %v", err)
		}
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()
		<-exited

		firstProbe := make(chan struct{})
		var probeOnce sync.Once
		reachable := func() bool {
			ok := socketConnectable(sockPath, 50*time.Millisecond)
			probeOnce.Do(func() { close(firstProbe) })
			return ok
		}

		lnErr := make(chan error, 1)
		lnDone := make(chan net.Listener, 1)
		go func() {
			<-firstProbe
			ln, err := net.Listen("unix", sockPath)
			if err != nil {
				lnErr <- err
				return
			}
			lnDone <- ln
		}()

		o := &Options{ServiceReadyTimeout: 5 * time.Second}
		failure := o.waitServiceReadyUntilWithEvents(
			time.Now().Add(5*time.Second),
			sockPath,
			nil,
			reachable,
			exited,
			nil,
			cmd,
			5*time.Second,
		)
		select {
		case err := <-lnErr:
			t.Fatalf("listen unix: %v", err)
		case ln := <-lnDone:
			_ = ln.Close()
		}
		if failure != "" {
			t.Fatalf("daemonizing wrapper failure = %q, want empty", failure)
		}
	})

	t.Run("exits 0 and child never binds times out with status-0 message", func(t *testing.T) {
		cmd := exec.Command("sh", "-c", "exit 0")
		if err := cmd.Start(); err != nil {
			t.Fatalf("start command: %v", err)
		}
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()
		<-exited

		const timeout = 20 * time.Millisecond
		o := &Options{ServiceReadyTimeout: timeout}
		failure := o.waitServiceReadyUntilWithEvents(
			time.Now().Add(timeout),
			"",
			make(chan struct{}),
			func() bool { return false },
			exited,
			nil,
			cmd,
			timeout,
		)
		want := "exited (status 0) and its service never became reachable within " + timeout.String()
		if failure != want {
			t.Fatalf("failure = %q, want %q", failure, want)
		}
	})
}

func TestEventDrivenReadinessTimeoutAndFrontErrors(t *testing.T) {
	t.Run("waitServiceReadyUntilWithEvents times out cleanly", func(t *testing.T) {
		const timeout = 20 * time.Millisecond
		o := &Options{ServiceReadyTimeout: timeout}
		failure := o.waitServiceReadyUntilWithEvents(
			time.Now().Add(timeout),
			filepath.Join(t.TempDir(), "missing.sock"),
			nil,
			func() bool { return false },
			make(chan struct{}),
			nil,
			&exec.Cmd{},
			timeout,
		)
		want := "did not become reachable within " + timeout.String()
		if failure != want {
			t.Fatalf("failure = %q, want %q", failure, want)
		}
	})

	t.Run("frontPublishFailure reports bind failure immediately", func(t *testing.T) {
		epPath := filepath.Join(t.TempDir(), "front.endpoint")
		failed := make(chan error, 1)
		failed <- errors.New("address already in use")

		failure := frontPublishFailure(epPath, 5*time.Second, failed)
		want := "could not bind its listener: address already in use"
		if failure != want {
			t.Fatalf("failure = %q, want %q", failure, want)
		}
	})

	t.Run("frontPublishFailure times out when nothing publishes", func(t *testing.T) {
		epPath := filepath.Join(t.TempDir(), "front.endpoint")
		const timeout = 20 * time.Millisecond
		failure := frontPublishFailure(epPath, timeout, make(chan error))
		want := "did not publish " + epPath + " within " + timeout.String()
		if failure != want {
			t.Fatalf("failure = %q, want %q", failure, want)
		}
	})
}
