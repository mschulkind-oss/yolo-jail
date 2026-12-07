package copilotauth

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestMain(m *testing.M) {
	if os.Getenv("GO_TEST_COPILOT_DAEMON") == "1" {
		args := os.Args[1:]
		if len(args) >= 3 && args[0] == "internal" && args[1] == "daemon" && args[2] == BrokerName {
			args = args[3:]
		}
		os.Exit(Main(args))
	}
	if os.Getenv("GO_TEST_COPILOT_WATCH_TARGET") == "1" {
		// Exit as soon as stdin closes.
		_, _ = os.Stdin.Read(make([]byte, 1))
		os.Exit(0)
	}
	release := testtmp.Isolate()
	os.Exit(release(m.Run()))
}

func TestMainRefusesRelativeStatePath(t *testing.T) {
	t.Chdir(t.TempDir())
	if rc := Main([]string{"--self-check", "--state-file", "relative/credentials.json"}); rc != 2 {
		t.Fatalf("Main relative state path rc = %d, want 2", rc)
	}
}

func TestSelfCheckStates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, StateFileName)

	// Missing state -> NOTE, rc=0.
	var buf bytes.Buffer
	if rc := SelfCheck(statePath, &buf); rc != 0 {
		t.Fatalf("missing SelfCheck rc = %d, want 0; out=%s", rc, buf.String())
	}
	if !strings.HasPrefix(buf.String(), "NOTE:") ||
		!strings.Contains(buf.String(), "yolo copilot-auth login") ||
		!strings.Contains(buf.String(), "yolo copilot-auth import") {
		t.Errorf("unexpected missing output: %s", buf.String())
	}

	// Valid state -> OK, rc=0, zero secrets.
	b := Broker{StatePath: statePath, LockPath: filepath.Join(dir, LockFileName)}
	const secretGH = "ghu_selfcheck_secret"
	const secretCopilot = "tid=selfcheck_copilot;proxy-ep=proxy.individual.githubcopilot.com"
	if _, err := b.Replace(secretGH, "", ExchangedToken{
		CopilotToken: secretCopilot,
		ExpiresAt:    time.Now().Add(30 * time.Minute).Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if rc := SelfCheck(statePath, &buf); rc != 0 {
		t.Fatalf("valid SelfCheck rc = %d, want 0; out=%s", rc, buf.String())
	}
	if !strings.HasPrefix(buf.String(), "OK:") {
		t.Errorf("unexpected valid output: %s", buf.String())
	}
	if strings.Contains(buf.String(), secretGH) || strings.Contains(buf.String(), secretCopilot) {
		t.Fatalf("SelfCheck leaked secret: %s", buf.String())
	}

	// Bad file permissions -> FAIL, rc=1.
	if err := os.Chmod(statePath, 0o644); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if rc := SelfCheck(statePath, &buf); rc != 1 || !strings.HasPrefix(buf.String(), "FAIL:") {
		t.Errorf("bad perm SelfCheck rc=%d out=%s", rc, buf.String())
	}
	_ = os.Chmod(statePath, 0o600)

	// Corrupt JSON -> FAIL, rc=1.
	if err := os.WriteFile(statePath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if rc := SelfCheck(statePath, &buf); rc != 1 || !strings.HasPrefix(buf.String(), "FAIL:") {
		t.Errorf("corrupt SelfCheck rc=%d out=%s", rc, buf.String())
	}
}

func TestDualSocketsAndGracefulShutdownFinishInFlight(t *testing.T) {
	shortDir, err := os.MkdirTemp(testtmp.ShortDir(), "yj-cwb-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortDir) })

	stateDir := filepath.Join(shortDir, "state")
	statePath := filepath.Join(stateDir, StateFileName)
	lockPath := filepath.Join(stateDir, LockFileName)
	frontedSock := filepath.Join(shortDir, "broker.sock")
	endpointPath := filepath.Join(shortDir, "broker.endpoint")

	upstreamStarted := make(chan struct{})
	releaseUpstream := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(upstreamStarted)
		<-releaseUpstream
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"tid=inflight;proxy-ep=proxy.individual.githubcopilot.com","expires_at":1900000000}`))
	}))
	defer upstream.Close()

	b := Broker{
		StatePath: statePath,
		LockPath:  lockPath,
		Exchanger: Upstream{TokenURL: upstream.URL},
	}
	if _, err := b.Replace("ghu_secret", "", ExchangedToken{
		CopilotToken: "tid=init;proxy-ep=proxy.individual.githubcopilot.com",
		ExpiresAt:    time.Now().Add(30 * time.Minute).Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	var stopOnce sync.Once
	shutdown := func() { stopOnce.Do(func() { close(stop) }) }

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- serveHTTPDual(NewHandler(b), frontedSock, HostSocketPath(frontedSock), stop, shutdown)
	}()

	// Wait for host socket to listen.
	for range 200 {
		if _, err := os.Stat(HostSocketPath(frontedSock)); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	frontDone := make(chan error, 1)
	go func() {
		frontDone <- svcendpoint.ServeFront(endpointPath, "127.0.0.1", frontedSock, stop)
	}()
	for range 200 {
		if _, err := os.Stat(endpointPath); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// 1. Query GET /v1/status over the fronted loopback-TLS endpoint.
	frontedClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return svcendpoint.DialLocal(endpointPath, 5*time.Second)
			},
		},
	}
	resp, err := frontedClient.Get("http://copilot-auth-broker/v1/status")
	if err != nil {
		t.Fatalf("fronted GET /v1/status: %v", err)
	}
	var st StatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if !st.LoggedIn || st.Generation != 1 {
		t.Errorf("fronted status = %+v", st)
	}

	// 2. Start POST /v1/token (force_refresh) over the private host socket,
	// trigger shutdown mid-flight, then release upstream and confirm finish-in-flight.
	hostClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return net.DialTimeout("unix", HostSocketPath(frontedSock), 5*time.Second)
			},
		},
	}
	type postRes struct {
		code int
		tok  TokenResult
		err  error
	}
	postCh := make(chan postRes, 1)
	go func() {
		r, err := hostClient.Post("http://copilot-auth-broker/v1/token", "application/json", strings.NewReader(`{"force_refresh":true}`))
		if err != nil {
			postCh <- postRes{err: err}
			return
		}
		defer r.Body.Close()
		var tr TokenResult
		_ = json.NewDecoder(r.Body).Decode(&tr)
		postCh <- postRes{code: r.StatusCode, tok: tr}
	}()

	<-upstreamStarted
	shutdown()
	close(releaseUpstream)

	pr := <-postCh
	if pr.err != nil || pr.code != http.StatusOK || pr.tok.Generation != 2 {
		t.Fatalf("in-flight POST /v1/token = %+v", pr)
	}
	if err := <-serveDone; err != nil {
		t.Fatalf("serveHTTPDual err: %v", err)
	}
	_ = <-frontDone
}

func TestEndWithPIDRemovesSockets(t *testing.T) {
	shortDir, err := os.MkdirTemp(testtmp.ShortDir(), "yj-pid-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortDir) })

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	// Start a watch-target child that exits when its stdin pipe is closed.
	target := exec.Command(exe)
	target.Env = append(os.Environ(), "GO_TEST_COPILOT_WATCH_TARGET=1")
	pipeIn, err := target.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := target.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = pipeIn.Close()
		_ = target.Wait()
	})

	sock := filepath.Join(shortDir, "broker.sock")
	statePath := filepath.Join(shortDir, "state", StateFileName)
	daemon := exec.Command(exe,
		"--socket", sock,
		"--state-file", statePath,
		"--end-with-pid", itoa(target.Process.Pid),
	)
	daemon.Env = append(os.Environ(), "GO_TEST_COPILOT_DAEMON=1")
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	daemonDone := make(chan error, 1)
	go func() { daemonDone <- daemon.Wait() }()

	// Wait for both sockets to appear.
	for range 200 {
		if _, err1 := os.Stat(sock); err1 == nil {
			if _, err2 := os.Stat(HostSocketPath(sock)); err2 == nil {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}

	// End the target process; the daemon must exit and remove both sockets.
	_ = pipeIn.Close()
	_ = target.Wait()

	select {
	case err := <-daemonDone:
		if err != nil {
			t.Fatalf("daemon exit err: %v", err)
		}
	case <-time.After(10 * time.Second):
		_ = daemon.Process.Kill()
		t.Fatal("daemon did not exit after --end-with-pid target exited")
	}

	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Errorf("fronted socket still exists after exit: %v", err)
	}
	if _, err := os.Stat(HostSocketPath(sock)); !os.IsNotExist(err) {
		t.Errorf("host socket still exists after exit: %v", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
