package copilotauth

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// HostSocketPath derives the private host-to-host socket from the daemon's
// fronted socket. The fronted socket sits behind svcendpoint.ServeFront and
// receives yolo's connection preamble; this sibling accepts plain HTTP over
// AF_UNIX protected by mode 0600.
func HostSocketPath(frontedSocket string) string { return frontedSocket + ".host" }

// Main is the copilot-auth-broker host daemon entry point.
func Main(argv []string) int {
	fs := flag.NewFlagSet("yolo-copilot-auth-broker", flag.ContinueOnError)
	socket := fs.String("socket", "", "Unix socket to bind")
	statePath := fs.String("state-file", DefaultStatePath(), "Canonical Copilot credential state")
	tokenURL := fs.String("token-url", "", "Override Copilot token exchange URL (for tests)")
	selfCheckFlag := fs.Bool("self-check", false, "Validate and report canonical state without refreshing")
	accessOnly := fs.Bool("access-only", false, "Serve only renewable access tokens")
	endWithPID := fs.Int("end-with-pid", 0,
		"Exit once this process is gone, and remove the sockets: a jail-less launch's own daemon")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	if !filepath.IsAbs(*statePath) {
		fmt.Fprintln(os.Stderr, "yolo-copilot-auth-broker: --state-file must be an absolute path")
		return 2
	}
	if *selfCheckFlag {
		return SelfCheck(*statePath, os.Stdout)
	}
	if *socket == "" {
		fmt.Fprintln(os.Stderr, "yolo-copilot-auth-broker: --socket is required")
		return 2
	}

	stateDir := filepath.Dir(*statePath)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "yolo-copilot-auth-broker: create the state directory:", err)
		return 1
	}

	broker := Broker{
		StatePath:   *statePath,
		LockPath:    filepath.Join(stateDir, LockFileName),
		Exchanger:   Upstream{TokenURL: *tokenURL},
		NoCreateDir: true,
	}

	stop := make(chan struct{})
	var stopOnce sync.Once
	shutdown := func() { stopOnce.Do(func() { close(stop) }) }
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		select {
		case <-signals:
			shutdown()
		case <-stop:
		}
	}()
	defer signal.Stop(signals)

	var retired atomic.Bool
	if err := hostservice.WatchStateDir(stateDir, stop, func(reason string) {
		fmt.Fprintln(os.Stderr, hostservice.StateDirGoneExitLine("yolo-copilot-auth-broker", reason))
		retired.Store(true)
		shutdown()
	}); err != nil {
		fmt.Fprintln(os.Stderr, "yolo-copilot-auth-broker: watch the state directory:", err)
		return 1
	}

	if *endWithPID > 0 {
		defer func() {
			_ = os.Remove(*socket)
			_ = os.Remove(HostSocketPath(*socket))
		}()
		hostservice.WatchProcess(*endWithPID, stop, func(reason string) {
			fmt.Fprintln(os.Stderr, hostservice.ProcessGoneExitLine("yolo-copilot-auth-broker", reason))
			shutdown()
		})
	}

	handler := NewHandler(broker)
	if *accessOnly {
		handler = NewAccessHandler(broker)
	}
	if err := serveHTTPDual(handler, *socket, HostSocketPath(*socket), stop, shutdown); err != nil {
		fmt.Fprintln(os.Stderr, "yolo-copilot-auth-broker:", err)
		return 1
	}
	if retired.Load() {
		return hostservice.ExitStateDirRetired
	}
	return 0
}

// SelfCheck validates directory/file permissions and presence of a readable
// credentials.json without refreshing or printing secret values.
func SelfCheck(statePath string, output io.Writer) int {
	dir := filepath.Dir(statePath)
	if dirInfo, err := os.Stat(dir); err == nil {
		if perm := dirInfo.Mode().Perm(); perm&0o077 != 0 {
			fmt.Fprintf(output, "FAIL: Copilot credential directory %s has permissions %04o (must not be group/world accessible; run `chmod 0700 %s`).\n",
				dir, perm, dir)
			return 1
		}
	}

	fileInfo, err := os.Stat(statePath)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(output, "NOTE: no GitHub Copilot login on this machine yet (no "+
			"credential state at "+statePath+"). Run `yolo copilot-auth login` to "+
			"authenticate with GitHub, or `yolo copilot-auth import` to adopt an "+
			"existing pi GitHub Copilot login.")
		return 0
	}
	if err != nil {
		fmt.Fprintln(output, "FAIL: Copilot credential state at "+statePath+" is unusable: "+
			err.Error()+". Run `yolo copilot-auth login` or `yolo copilot-auth import`.")
		return 1
	}
	if perm := fileInfo.Mode().Perm(); perm&0o077 != 0 {
		fmt.Fprintf(output, "FAIL: Copilot credential state %s has permissions %04o (must be 0600; run `chmod 0600 %s`).\n",
			statePath, perm, statePath)
		return 1
	}

	state, err := ReadState(statePath)
	if err != nil {
		fmt.Fprintln(output, "FAIL: Copilot credential state at "+statePath+" is unusable: "+
			err.Error()+". Run `yolo copilot-auth login` or `yolo copilot-auth import`.")
		return 1
	}

	domain := state.EnterpriseDomain
	if domain == "" {
		domain = "github.com"
	}
	expiry := "not cached"
	if state.CopilotExpiresAt > 0 {
		expiry = time.Unix(state.CopilotExpiresAt, 0).UTC().Format(time.RFC3339)
	}
	fmt.Fprintf(output, "OK: logged in (%s, api_base_url %s, generation %d, copilot token expires %s)\n",
		domain, state.APIBaseURL, state.Generation, expiry)
	return 0
}

func serveHTTPDual(handler http.Handler, frontedSocket, hostSocket string, stop <-chan struct{}, shutdown func()) error {
	frontedLn, err := bindUnixSocket(frontedSocket)
	if err != nil {
		return err
	}
	hostLn, err := bindUnixSocket(hostSocket)
	if err != nil {
		_ = frontedLn.Close()
		return err
	}
	hostservice.MarkStartupTraceReady()

	srvFronted := &http.Server{Handler: handler}
	srvHost := &http.Server{Handler: handler}

	errs := make(chan error, 2)
	go func() {
		err := srvFronted.Serve(preambleListener{Listener: frontedLn})
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errs <- err
	}()
	go func() {
		err := srvHost.Serve(hostLn)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errs <- err
	}()

	// Wait for either stop signal or an unexpected serve error.
	var firstErr error
	select {
	case <-stop:
	case firstErr = <-errs:
		shutdown()
		// Wait for graceful shutdown of the remaining server.
		ctx, cancel := context.WithTimeout(context.Background(), DefaultUpstreamTimeout+5*time.Second)
		_ = srvFronted.Shutdown(ctx)
		_ = srvHost.Shutdown(ctx)
		cancel()
		secondErr := <-errs
		if firstErr != nil {
			return firstErr
		}
		return secondErr
	}

	// Graceful shutdown: allow in-flight token exchanges (up to 15s upstream timeout)
	// to finish and persist before returning.
	ctx, cancel := context.WithTimeout(context.Background(), DefaultUpstreamTimeout+5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = srvFronted.Shutdown(ctx)
	}()
	go func() {
		defer wg.Done()
		_ = srvHost.Shutdown(ctx)
	}()
	wg.Wait()

	err1 := <-errs
	err2 := <-errs
	if err1 != nil {
		return err1
	}
	return err2
}

type preambleListener struct {
	net.Listener
}

func (l preambleListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &preambleConn{Conn: c}, nil
}

type preambleConn struct {
	net.Conn
	once sync.Once
	err  error
}

func (c *preambleConn) Read(b []byte) (int, error) {
	c.once.Do(func() {
		_, c.err = svcendpoint.ReadPreamble(c.Conn)
	})
	if c.err != nil {
		return 0, c.err
	}
	return c.Conn.Read(b)
}

func bindUnixSocket(socketPath string) (*net.UnixListener, error) {
	if _, err := os.Stat(socketPath); err == nil {
		_ = os.Remove(socketPath)
	}
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o755); err != nil {
		return nil, err
	}
	staged := stagingSocketPath(socketPath)
	old := syscall.Umask(0o077)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: staged, Net: "unix"})
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	ln.SetUnlinkOnClose(false)
	_ = os.Chmod(staged, 0o600)
	if staged != socketPath {
		if err := os.Rename(staged, socketPath); err != nil {
			_ = ln.Close()
			_ = os.Remove(staged)
			return nil, err
		}
	}
	hostservice.NotifyReady(socketPath)
	return ln, nil
}

func stagingSocketPath(socketPath string) string {
	dir, base := filepath.Split(socketPath)
	if len(base) < 2 {
		return socketPath
	}
	for range 8 {
		b := make([]byte, len(base))
		if _, err := rand.Read(b); err != nil {
			break
		}
		name := make([]byte, len(base))
		name[0] = '.'
		for i := 1; i < len(name); i++ {
			name[i] = "0123456789abcdef"[b[i]%16]
		}
		candidate := filepath.Join(dir, string(name))
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return socketPath
}
