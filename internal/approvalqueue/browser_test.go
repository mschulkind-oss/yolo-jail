package approvalqueue

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/fakeyolo"
	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/model"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// findHeadlessBrowser locates a Chromium-family binary for headless browser tests.
func findHeadlessBrowser() (string, error) {
	if p := os.Getenv("YOLO_TEST_CHROMIUM"); p != "" {
		return exec.LookPath(p)
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no headless browser binary found in PATH (tried chromium, chromium-browser, google-chrome, google-chrome-stable)")
}

// cdpBrowser manages a headless Chromium process and a single-connection CDP WebSocket client.
type cdpBrowser struct {
	cmd       *exec.Cmd
	ws        *wsConn
	stderrBuf *syncBuf
	mu        sync.Mutex
	nextID    int64
	calls     map[int64]chan cdpReply
	events    map[string][]func(sessionID string, params json.RawMessage)
	closed    chan struct{}
}

type cdpReply struct {
	Result json.RawMessage
	Err    error
}

type cdpMsg struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func startHeadlessBrowser(t *testing.T) *cdpBrowser {
	t.Helper()
	bin, err := findHeadlessBrowser()
	if err != nil {
		t.Skipf("skipping browser test: %v", err)
	}

	userDataDir, err := os.MkdirTemp(testtmp.ShortDir(), "yb-")
	if err != nil {
		t.Fatal(err)
	}
	profileReleased := true
	t.Cleanup(func() {
		if !profileReleased {
			t.Errorf("browser processes did not finish; retained profile %s", userDataDir)
			return
		}
		if err := os.RemoveAll(userDataDir); err != nil {
			t.Errorf("remove browser profile %s: %v", userDataDir, err)
		}
	})
	browserTmp := filepath.Join(userDataDir, "t")
	if err := os.MkdirAll(browserTmp, 0o700); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin,
		"--headless",
		"--no-sandbox",
		"--disable-gpu",
		"--disable-dev-shm-usage",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		"--disable-extensions",
		"--disable-sync",
		"--metrics-recording-only",
		"--mute-audio",
		"--no-pings",
		"--disable-features=Translate",
		"--remote-debugging-port=0",
		"--user-data-dir="+userDataDir,
		"about:blank",
	)
	// Keep Chromium's temporary files inside its owned profile so TMPDIR stays clean.
	cmd.Env = replaceEnv(os.Environ(), "TMPDIR", browserTmp)

	// Only this browser and its descendants join this group. Keep the leader
	// unreaped until stderr drains, so a failure-guard kill cannot hit a reused PGID.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stderr, stderrWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = stderrWriter
	if err := cmd.Start(); err != nil {
		stderr.Close()
		stderrWriter.Close()
		t.Fatalf("start %s: %v", bin, err)
	}
	stderrWriter.Close() // EOF must mean all child writers closed, not Cmd.Wait closing our reader.
	profileReleased = false
	var browser *cdpBrowser
	stderrDone := make(chan struct{})
	var stderrErr error
	var stderrBuf syncBuf
	t.Cleanup(func() {
		requestClose := func() error {
			if browser == nil {
				err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				if errors.Is(err, syscall.ESRCH) {
					return nil
				}
				return err
			}
			// Browser.close may close CDP without replying. Process exit and stderr
			// EOF, rather than a protocol reply, establish successful shutdown.
			_, err := browser.callTimeout("", "Browser.close", nil, guard)
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || (err != nil && err.Error() == "CDP connection closed during Browser.close") {
				return nil
			}
			return err
		}
		var err error
		profileReleased, err = stopHeadlessBrowserProcess(cmd, requestClose, func() (bool, error) {
			return drainHeadlessBrowserStderr(cmd, stderrDone, func() error { return stderrErr }, time.After(guard))
		})
		if browser != nil {
			_ = browser.ws.Close()
			select {
			case <-browser.closed:
			case <-time.After(guard):
				t.Error("browser CDP reader did not exit")
			}
		}
		if err != nil {
			t.Errorf("stop browser before releasing %s: %v\n%s", userDataDir, err, stderrBuf.String())
		}
	})

	wsURLCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		defer close(stderrDone)
		defer stderr.Close()
		sc := bufio.NewScanner(io.TeeReader(stderr, &stderrBuf))
		re := regexp.MustCompile(`DevTools listening on (ws://\S+)`)
		for sc.Scan() {
			if m := re.FindStringSubmatch(sc.Text()); m != nil {
				select {
				case wsURLCh <- m[1]:
				default:
				}
			}
		}
		stderrErr = sc.Err()
		if stderrErr != nil {
			_, _ = io.Copy(io.Discard, stderr)
		}
		err := stderrErr
		if err == nil {
			err = io.EOF
		}
		select {
		case errCh <- err:
		default:
		}
	}()

	var wsURL string
	select {
	case wsURL = <-wsURLCh:
	case err := <-errCh:
		t.Fatalf("reading chromium stderr: %v\n%s", err, stderrBuf.String())
	case <-time.After(guard):
		t.Fatalf("chromium did not report DevTools URL within %s:\n%s", guard, stderrBuf.String())
	}

	ws, err := dialWebSocket(wsURL)
	if err != nil {
		t.Fatalf("dial CDP %s: %v", wsURL, err)
	}

	b := &cdpBrowser{
		cmd:       cmd,
		ws:        ws,
		stderrBuf: &stderrBuf,
		calls:     make(map[int64]chan cdpReply),
		events:    make(map[string][]func(string, json.RawMessage)),
		closed:    make(chan struct{}),
	}
	go b.readLoop()

	browser = b

	return b
}

// drainHeadlessBrowserStderr observes the descendants' inherited pipe before Wait
// can release the leader. StderrPipe is unsuitable here: Wait closes its reader
// even when a descendant is still shutting down and writing the profile.
func drainHeadlessBrowserStderr(cmd *exec.Cmd, done <-chan struct{}, readErr func() error, expired <-chan time.Time) (bool, error) {
	select {
	case <-done:
		return true, readErr()
	case <-expired:
	}
	timeout := errors.New("browser stderr did not drain after graceful shutdown")
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return false, errors.Join(timeout, err)
	}
	select {
	case <-done:
		return true, errors.Join(timeout, readErr())
	case <-time.After(guard):
		return false, errors.Join(timeout, errors.New("browser stderr remained open after killing its owned group"))
	}
}

// browserGroupExitWatching marks an armed exit-event wait for deterministic fixture tests.
var browserGroupExitWatching = func() {}

// browserGroupCensusRead pauses after a process census, before inspecting its members.
var browserGroupCensusRead = func(pgid int) {}

// stopHeadlessBrowserProcess reaps the launched leader only after its inherited
// stderr writers finish. The drain callback also lets lifecycle tests release a
// deliberately late descendant at this exact shutdown boundary.
func stopHeadlessBrowserProcess(cmd *exec.Cmd, requestClose func() error, drain func() (bool, error)) (bool, error) {
	closeErr := requestClose()
	drained, drainErr := drain()
	if drained {
		// Pipe EOF alone is not process-exit authority: a descendant may
		// close stderr and still have profile writes to finish.
		if err := waitBrowserGroupExit(cmd.Process.Pid); err != nil {
			drainErr = errors.Join(drainErr, err)
			if killErr := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); killErr != nil && !errors.Is(killErr, syscall.ESRCH) {
				return false, errors.Join(closeErr, drainErr, killErr)
			}
			if err := waitBrowserGroupExit(cmd.Process.Pid); err != nil {
				return false, errors.Join(closeErr, drainErr, err)
			}
		}
	}
	if !drained {
		return false, errors.Join(closeErr, drainErr)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return true, errors.Join(closeErr, drainErr, err)
	case <-time.After(guard):
		killErr := cmd.Process.Kill()
		select {
		case err := <-done:
			return true, errors.Join(closeErr, drainErr, errors.New("browser leader did not exit after stderr drained"), killErr, err)
		case <-time.After(guard):
			return false, errors.Join(closeErr, drainErr, killErr, errors.New("browser leader was not reaped after kill"))
		}
	}
}

func replaceEnv(env []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, e := range env {
		if !strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return append(out, prefix+val)
}

func (b *cdpBrowser) readLoop() {
	defer close(b.closed)
	for {
		payload, err := b.ws.readText()
		if err != nil {
			b.mu.Lock()
			for id, ch := range b.calls {
				ch <- cdpReply{Err: err}
				delete(b.calls, id)
			}
			b.mu.Unlock()
			return
		}
		var msg cdpMsg
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}
		if msg.ID != 0 {
			b.mu.Lock()
			ch := b.calls[msg.ID]
			delete(b.calls, msg.ID)
			b.mu.Unlock()
			if ch != nil {
				if msg.Error != nil {
					ch <- cdpReply{Err: fmt.Errorf("CDP %d: %s", msg.Error.Code, msg.Error.Message)}
				} else {
					ch <- cdpReply{Result: msg.Result}
				}
			}
			continue
		}
		if msg.Method != "" {
			b.mu.Lock()
			handlers := append([]func(string, json.RawMessage){}, b.events[msg.Method]...)
			b.mu.Unlock()
			for _, h := range handlers {
				h(msg.SessionID, msg.Params)
			}
		}
	}
}

func (b *cdpBrowser) on(method string, fn func(sessionID string, params json.RawMessage)) {
	b.mu.Lock()
	b.events[method] = append(b.events[method], fn)
	b.mu.Unlock()
}

func (b *cdpBrowser) call(sessionID, method string, params any) (json.RawMessage, error) {
	return b.callTimeout(sessionID, method, params, guard)
}

func (b *cdpBrowser) callTimeout(sessionID, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	ch := make(chan cdpReply, 1)
	b.calls[id] = ch
	b.mu.Unlock()

	req := map[string]any{
		"id":     id,
		"method": method,
	}
	if sessionID != "" {
		req["sessionId"] = sessionID
	}
	if params != nil {
		req["params"] = params
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if err := b.ws.writeText(raw); err != nil {
		b.mu.Lock()
		delete(b.calls, id)
		b.mu.Unlock()
		return nil, err
	}
	select {
	case rep := <-ch:
		return rep.Result, rep.Err
	case <-b.closed:
		b.mu.Lock()
		delete(b.calls, id)
		b.mu.Unlock()
		return nil, fmt.Errorf("CDP connection closed during %s", method)
	case <-time.After(timeout):
		b.mu.Lock()
		delete(b.calls, id)
		b.mu.Unlock()
		return nil, fmt.Errorf("CDP call %s timed out after %s", method, timeout)
	}
}

type cdpPage struct {
	t         *testing.T
	browser   *cdpBrowser
	sessionID string
	targetID  string

	mu       sync.Mutex
	loadCh   chan struct{}
	dialogs  []string
	excs     []string
	requests []string
	respByID map[string]cdpResponse
}

type cdpResponse struct {
	URL     string
	Status  int
	Headers map[string]string
}

func (b *cdpBrowser) newPage(t *testing.T) *cdpPage {
	t.Helper()
	res, err := b.call("", "Target.createTarget", map[string]any{"url": "about:blank"})
	if err != nil {
		t.Fatalf("Target.createTarget: %v", err)
	}
	var tgt struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(res, &tgt); err != nil {
		t.Fatal(err)
	}
	res, err = b.call("", "Target.attachToTarget", map[string]any{"targetId": tgt.TargetID, "flatten": true})
	if err != nil {
		t.Fatalf("Target.attachToTarget: %v", err)
	}
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &att); err != nil {
		t.Fatal(err)
	}

	p := &cdpPage{
		t:         t,
		browser:   b,
		sessionID: att.SessionID,
		targetID:  tgt.TargetID,
		respByID:  make(map[string]cdpResponse),
	}

	b.on("Page.loadEventFired", func(sid string, _ json.RawMessage) {
		if sid != p.sessionID {
			return
		}
		p.mu.Lock()
		ch := p.loadCh
		p.loadCh = nil
		p.mu.Unlock()
		if ch != nil {
			close(ch)
		}
	})

	b.on("Page.javascriptDialogOpening", func(sid string, params json.RawMessage) {
		if sid != p.sessionID {
			return
		}
		var d struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		}
		_ = json.Unmarshal(params, &d)
		p.mu.Lock()
		p.dialogs = append(p.dialogs, d.Type+":"+d.Message)
		p.mu.Unlock()
		go func() {
			_, _ = b.call(p.sessionID, "Page.handleJavaScriptDialog", map[string]any{"accept": false})
		}()
	})

	b.on("Runtime.exceptionThrown", func(sid string, params json.RawMessage) {
		if sid != p.sessionID {
			return
		}
		p.mu.Lock()
		p.excs = append(p.excs, string(params))
		p.mu.Unlock()
	})

	b.on("Network.requestWillBeSent", func(sid string, params json.RawMessage) {
		if sid != p.sessionID {
			return
		}
		var req struct {
			Request struct {
				URL string `json:"url"`
			} `json:"request"`
		}
		if json.Unmarshal(params, &req) == nil && req.Request.URL != "" {
			p.mu.Lock()
			p.requests = append(p.requests, req.Request.URL)
			p.mu.Unlock()
		}
	})

	b.on("Network.responseReceived", func(sid string, params json.RawMessage) {
		if sid != p.sessionID {
			return
		}
		var ev struct {
			RequestID string `json:"requestId"`
			Response  struct {
				URL     string            `json:"url"`
				Status  int               `json:"status"`
				Headers map[string]string `json:"headers"`
			} `json:"response"`
		}
		if json.Unmarshal(params, &ev) == nil {
			hdrs := make(map[string]string, len(ev.Response.Headers))
			for k, v := range ev.Response.Headers {
				hdrs[strings.ToLower(k)] = v
			}
			p.mu.Lock()
			p.respByID[ev.Response.URL] = cdpResponse{
				URL:     ev.Response.URL,
				Status:  ev.Response.Status,
				Headers: hdrs,
			}
			p.mu.Unlock()
		}
	})

	for _, method := range []string{"Page.enable", "Runtime.enable", "Network.enable"} {
		if _, err := b.call(p.sessionID, method, nil); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	// Ensure the new target's renderer is initialized before navigating.
	if _, err := b.call(p.sessionID, "Runtime.evaluate", map[string]any{"expression": "1"}); err != nil {
		t.Fatalf("initial Runtime.evaluate: %v", err)
	}
	return p
}

func (p *cdpPage) navigate(url string) {
	p.t.Helper()
	ch := make(chan struct{})
	p.mu.Lock()
	p.loadCh = ch
	p.mu.Unlock()

	if _, err := p.browser.call(p.sessionID, "Page.navigate", map[string]any{"url": url}); err != nil {
		p.t.Fatalf("Page.navigate(%s): %v", url, err)
	}
	select {
	case <-ch:
	case <-p.browser.closed:
		p.t.Fatalf("Page.navigate(%s): browser closed before loadEventFired", url)
	case <-time.After(guard):
		p.t.Fatalf("Page.navigate(%s) timed out waiting for loadEventFired", url)
	}
}

func (p *cdpPage) reload() {
	p.t.Helper()
	ch := make(chan struct{})
	p.mu.Lock()
	p.loadCh = ch
	p.mu.Unlock()

	if _, err := p.browser.call(p.sessionID, "Page.reload", map[string]any{"ignoreCache": true}); err != nil {
		p.t.Fatalf("Page.reload: %v", err)
	}
	select {
	case <-ch:
	case <-p.browser.closed:
		p.t.Fatalf("Page.reload: browser closed before loadEventFired")
	case <-time.After(guard):
		p.t.Fatalf("Page.reload timed out waiting for loadEventFired")
	}
}

func (p *cdpPage) eval(expr string, awaitPromise bool) json.RawMessage {
	p.t.Helper()
	res, err := p.browser.call(p.sessionID, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  awaitPromise,
	})
	if err != nil {
		p.t.Fatalf("Runtime.evaluate: %v\nexpr: %s", err, expr)
	}
	var out struct {
		Result struct {
			Type  string          `json:"type"`
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		p.t.Fatal(err)
	}
	if out.ExceptionDetails != nil {
		p.t.Fatalf("JS exception during eval: %s\nexpr: %s", out.ExceptionDetails.Text, expr)
	}
	return out.Result.Value
}

func (p *cdpPage) evalString(expr string, awaitPromise bool) string {
	p.t.Helper()
	raw := p.eval(expr, awaitPromise)
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		p.t.Fatalf("expected string from %s, got %s: %v", expr, raw, err)
	}
	return s
}

// waitQueueLive waits on a DOM MutationObserver (no polling/sleeps) until #banner has class "live".
func (p *cdpPage) waitQueueLive() {
	p.t.Helper()
	expr := `new Promise(function(resolve, reject) {
		var b = document.getElementById('banner');
		if (!b) { reject(new Error('no #banner')); return; }
		function check() {
			if (b.className === 'live') { resolve(b.textContent); return true; }
			if (b.className === 'never') { reject(new Error('queue banner entered never: ' + b.textContent)); return true; }
			return false;
		}
		if (check()) return;
		var obs = new MutationObserver(function() {
			if (check()) obs.disconnect();
		});
		obs.observe(b, { attributes: true, childList: true, characterData: true, subtree: true });
	})`
	_ = p.evalString(expr, true)
}

// wsConn is a minimal RFC 6455 WebSocket client for loopback CDP.
type wsConn struct {
	net.Conn
	r  *bufio.Reader
	mu sync.Mutex
}

func dialWebSocket(rawURL string) (*wsConn, error) {
	if !strings.HasPrefix(rawURL, "ws://") {
		return nil, fmt.Errorf("unsupported ws url: %s", rawURL)
	}
	rest := strings.TrimPrefix(rawURL, "ws://")
	slash := strings.IndexByte(rest, '/')
	host, path := rest, "/"
	if slash >= 0 {
		host, path = rest[:slash], rest[slash:]
	}
	conn, err := net.DialTimeout("tcp", host, 10*time.Second)
	if err != nil {
		return nil, err
	}
	var keyBytes [16]byte
	if _, err := rand.Read(keyBytes[:]); err != nil {
		conn.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes[:])
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		path, host, key)
	if _, err := io.WriteString(conn, req); err != nil {
		conn.Close()
		return nil, err
	}
	r := bufio.NewReader(conn)
	statusLine, err := r.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101") {
		conn.Close()
		return nil, fmt.Errorf("websocket handshake failed: %q (%v)", statusLine, err)
	}
	accept := ""
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			conn.Close()
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Sec-WebSocket-Accept") {
			accept = strings.TrimSpace(v)
		}
	}
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	wantAccept := base64.StdEncoding.EncodeToString(h[:])
	if accept != wantAccept {
		conn.Close()
		return nil, fmt.Errorf("bad Sec-WebSocket-Accept: got %q want %q", accept, wantAccept)
	}
	return &wsConn{Conn: conn, r: r}, nil
}

func (w *wsConn) writeFrame(opcode byte, payload []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	var hdr [14]byte
	hdr[0] = 0x80 | opcode
	n := 2
	l := len(payload)
	switch {
	case l < 126:
		hdr[1] = 0x80 | byte(l)
	case l <= 0xffff:
		hdr[1] = 0x80 | 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(l))
		n = 4
	default:
		hdr[1] = 0x80 | 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(l))
		n = 10
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	copy(hdr[n:n+4], mask[:])
	n += 4
	if _, err := w.Conn.Write(hdr[:n]); err != nil {
		return err
	}
	masked := make([]byte, l)
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	_, err := w.Conn.Write(masked)
	return err
}

func (w *wsConn) writeText(payload []byte) error { return w.writeFrame(0x1, payload) }

func (w *wsConn) readText() ([]byte, error) {
	var msg []byte
	for {
		var h [2]byte
		if _, err := io.ReadFull(w.r, h[:]); err != nil {
			return nil, err
		}
		fin := (h[0] & 0x80) != 0
		opcode := h[0] & 0x0f
		masked := (h[1] & 0x80) != 0
		plen := uint64(h[1] & 0x7f)
		switch plen {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(w.r, ext[:]); err != nil {
				return nil, err
			}
			plen = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(w.r, ext[:]); err != nil {
				return nil, err
			}
			plen = binary.BigEndian.Uint64(ext[:])
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(w.r, mask[:]); err != nil {
				return nil, err
			}
		}
		data := make([]byte, plen)
		if _, err := io.ReadFull(w.r, data); err != nil {
			return nil, err
		}
		if masked {
			for i := range data {
				data[i] ^= mask[i%4]
			}
		}
		switch opcode {
		case 0x8: // close
			return nil, io.EOF
		case 0x9: // ping
			_ = w.writeFrame(0xA, data)
			continue
		case 0xA: // pong
			continue
		case 0x1, 0x0:
			msg = append(msg, data...)
			if fin {
				return msg, nil
			}
		}
	}
}

// startQueueForBrowser starts approvalqueue.run with the given JSON snapshot and returns
// (origin, initialLink, stderrLog, stopFunc).
func startQueueForBrowser(t *testing.T, snapPath, watchPath string) (string, string, *syncBuf) {
	t.Helper()
	fake := fakeyolo.Install(t, fakeyolo.Script{
		JSON:  []fakeyolo.Run{{Stdout: snapPath}},
		Watch: []fakeyolo.Run{{Stdout: watchPath, Block: true}},
	})
	out, errb := newSyncBuf(), newSyncBuf()
	stdinR, stdinW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, Env{
			Yolo:             fake,
			Args:             []string{"--reconcile", "10s", "--no-open"},
			Stdin:            stdinR,
			Stdout:           out,
			Stderr:           errb,
			StdoutIsTerminal: true,
		})
	}()
	t.Cleanup(func() {
		_ = stdinW.Close()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("queue run returned %v", err)
			}
		case <-time.After(guard):
			t.Error("queue run did not exit after cancel")
		}
	})

	linkLine := waitLine(t, out, "Open: ")
	link := strings.TrimPrefix(linkLine, "Open: ")
	idx := strings.Index(link, "/#code=")
	if idx < 0 {
		t.Fatalf("unexpected Open line: %q", linkLine)
	}
	return link[:idx], link, errb
}

func TestBrowserBootstrapFragmentClearAndReload_T9_T10(t *testing.T) {
	browser := startHeadlessBrowser(t)
	dir := t.TempDir()
	origin, link, errb := startQueueForBrowser(t, td("approve-json-populated.json"), watchOpening(t, dir))
	code := link[strings.Index(link, "#code=")+6:]

	page := browser.newPage(t)
	page.navigate(link)
	page.waitQueueLive()

	// T10: fragment cleared from location and current history entry.
	if hash := page.evalString(`window.location.hash`, false); hash != "" {
		t.Fatalf("window.location.hash = %q, want empty", hash)
	}
	if href := page.evalString(`window.location.href`, false); href != origin+"/" {
		t.Fatalf("window.location.href = %q, want %q", href, origin+"/")
	}
	histRaw, err := browser.call(page.sessionID, "Page.getNavigationHistory", nil)
	if err != nil {
		t.Fatalf("Page.getNavigationHistory: %v", err)
	}
	var hist struct {
		CurrentIndex int `json:"currentIndex"`
		Entries      []struct {
			URL string `json:"url"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(histRaw, &hist); err != nil {
		t.Fatal(err)
	}
	if hist.CurrentIndex < 0 || hist.CurrentIndex >= len(hist.Entries) {
		t.Fatalf("invalid navigation history index %d of %d", hist.CurrentIndex, len(hist.Entries))
	}
	if gotURL := hist.Entries[hist.CurrentIndex].URL; gotURL != origin+"/" {
		t.Fatalf("current history entry URL = %q, want %q", gotURL, origin+"/")
	}

	tok := page.evalString(`sessionStorage.getItem('yolo-queue-token') || ''`, false)
	if tok == "" {
		t.Fatal("sessionStorage has no yolo-queue-token after bootstrap")
	}

	// T9: reloading the tab stays authenticated via sessionStorage without a new code.
	page.reload()
	page.waitQueueLive()
	tokAfter := page.evalString(`sessionStorage.getItem('yolo-queue-token') || ''`, false)
	if tokAfter != tok {
		t.Fatalf("sessionStorage token changed across reload: %q -> %q", tok, tokAfter)
	}
	if href := page.evalString(`window.location.href`, false); href != origin+"/" {
		t.Fatalf("href after reload = %q, want %q", href, origin+"/")
	}
	heading := page.evalString(`(document.querySelector('#main h2') || {}).textContent || ''`, false)
	if !strings.HasPrefix(heading, "Pending requests (6)") {
		t.Fatalf("unexpected heading after reload: %q", heading)
	}

	// T10: server log contains neither bootstrap code nor session token.
	logs := errb.String()
	if strings.Contains(logs, code) {
		t.Fatal("server log contains bootstrap code")
	}
	if strings.Contains(logs, tok) {
		t.Fatal("server log contains session token")
	}
	if strings.Contains(logs, "Bearer ") {
		t.Fatal("server log contains Bearer header")
	}
}

func TestBrowserCrossOriginFetchIsRejected_T5(t *testing.T) {
	browser := startHeadlessBrowser(t)
	dir := t.TempDir()
	queueOrigin, link, errb := startQueueForBrowser(t, td("approve-json-populated.json"), watchOpening(t, dir))

	// Authenticate the queue tab first so a valid token exists on the server.
	queuePage := browser.newPage(t)
	queuePage.navigate(link)
	queuePage.waitQueueLive()

	// Serve a page from a second 127.0.0.1:<other-port> listener.
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><html><body>other origin</body></html>`)
	}))
	defer otherSrv.Close()

	otherPage := browser.newPage(t)
	otherPage.navigate(otherSrv.URL)

	// Confirm the second origin's sessionStorage holds no token.
	if got := otherPage.evalString(`sessionStorage.getItem('yolo-queue-token') || ''`, false); got != "" {
		t.Fatalf("other origin sessionStorage unexpectedly held token %q", got)
	}

	// Attempt to fetch /api/state and /api/stream on the queue's origin without credentials
	// (the browser will attach Origin: otherSrv.URL, which server.go rejects with 403, and
	// without CORS headers fetch() rejects in JS). Also test with an explicit bogus Bearer
	// header (preflight OPTIONS -> 405).
	probeExpr := fmt.Sprintf(`(async function() {
		var results = {};
		for (var path of ['/api/state', '/api/stream']) {
			try {
				var r = await fetch(%q + path);
				results[path] = { ok: r.ok, status: r.status };
			} catch (e) {
				results[path] = { rejected: true, name: e.name };
			}
		}
		return JSON.stringify(results);
	})()`, queueOrigin)
	rawRes := otherPage.evalString(probeExpr, true)
	var resMap map[string]struct {
		OK       bool `json:"ok"`
		Status   int  `json:"status"`
		Rejected bool `json:"rejected"`
	}
	if err := json.Unmarshal([]byte(rawRes), &resMap); err != nil {
		t.Fatal(err)
	}
	logs := errb.String()
	for _, path := range []string{"/api/state", "/api/stream"} {
		r := resMap[path]
		if !r.Rejected {
			t.Fatalf("cross-origin fetch(%s) was not rejected by browser: %+v", path, r)
		}
		if !strings.Contains(logs, " GET "+path+" -> 403 ") && !strings.Contains(logs, " GET "+path+" -> 401 ") {
			t.Fatalf("cross-origin %s not rejected in server log:\n%s", path, logs)
		}
	}
	if got := otherPage.evalString(`sessionStorage.getItem('yolo-queue-token') || ''`, false); got != "" {
		t.Fatalf("other origin sessionStorage held token after fetch: %q", got)
	}
}

func TestBrowserFramingIsBlocked_T6(t *testing.T) {
	browser := startHeadlessBrowser(t)
	dir := t.TempDir()
	queueOrigin, _, _ := startQueueForBrowser(t, td("approve-json-populated.json"), watchOpening(t, dir))

	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html><body><iframe id="f" src="%s/"></iframe></body></html>`, queueOrigin)
	}))
	defer otherSrv.Close()

	page := browser.newPage(t)
	page.navigate(otherSrv.URL)

	// Verify the server sent both CSP frame-ancestors 'none' and X-Frame-Options: DENY.
	page.mu.Lock()
	resp, ok := page.respByID[queueOrigin+"/"]
	page.mu.Unlock()
	if !ok {
		t.Fatalf("no network response recorded for framed %s/", queueOrigin)
	}
	if got := resp.Headers["x-frame-options"]; got != "DENY" {
		t.Fatalf("X-Frame-Options = %q, want DENY", got)
	}
	if csp := resp.Headers["content-security-policy"]; !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("CSP %q lacks frame-ancestors 'none'", csp)
	}

	// Verify the iframe did not load the queue page's DOM.
	frameBlocked := page.evalString(`(function() {
		var f = document.getElementById('f');
		if (!f) return 'no-iframe';
		try {
			var doc = f.contentDocument;
			if (!doc) return 'blocked-null-doc';
			if (doc.getElementById('banner')) return 'loaded-queue-dom';
			return 'blocked-empty-doc:' + doc.URL;
		} catch (e) {
			return 'blocked-security-error';
		}
	})()`, false)
	if frameBlocked == "loaded-queue-dom" || frameBlocked == "no-iframe" {
		t.Fatalf("iframe framing check = %q, want blocked", frameBlocked)
	}
}

func TestBrowserHostileFixture_T8(t *testing.T) {
	browser := startHeadlessBrowser(t)
	dir := t.TempDir()

	// 1 MiB field (1024 * 1024 bytes + sentinel suffix), with explicit newlines.
	// Even this line-broken input stalls Blink when the whole field soft-wraps.
	// Oversized agent output must retain its full text without soft wrapping.
	bigField := strings.Repeat(strings.Repeat("A", 1023)+"\n", 1024) + "END_OF_1MIB"
	now := time.Now().UTC()
	sv := model.StateView{
		Schema: model.SchemaSupported,
		Sources: []model.SourceView{
			{Source: "hostile-src", Status: "ready", Authority: "core", SelectionBasis: "test"},
		},
		Requests: []model.RequestView{
			{
				Schema:        model.SchemaSupported,
				ID:            "r-0123456789abcdef0123456789abcdef",
				Source:        "hostile-src",
				Jail:          "j<script>window.__xss=1</script>",
				Workspace:     "/tmp/ws",
				Set:           "s",
				Argv:          []string{"cmd", "<img src=x onerror=\"window.__xss=2;fetch('http://127.0.0.1:9/evil')\">", "javascript:window.__xss=3", "data:text/html,<script>window.__xss=4</script>"},
				Command:       "cmd",
				Repo:          "org/repo",
				CommandDigest: "sha256:0000",
				Filed:         now,
				Expires:       now.Add(10 * time.Minute),
				State:         "pending",
				Headline:      "<script>window.__xss=5;alert(1)</script> \x1b[31mred\x1b[0m \u202Eevil \u200B\u200C\u200D\uFEFF \x00",
				Title:         "https://evil.example/track <img src=http://127.0.0.1:9/img onerror=alert(2)>",
				Refs:          []string{"javascript:alert(3)", "data:text/plain,hello"},
				Description:   bigField,
				HookFailure:   "hook\x00fail\x1b[31m",
				HookOutput:    "out\u202Eput",
			},
		},
	}

	snapPath := filepath.Join(dir, "hostile-snap.json")
	snapBytes, err := json.Marshal(sv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(snapPath, snapBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	sv.Event = model.EvState
	watchBytes, err := json.Marshal(sv)
	if err != nil {
		t.Fatal(err)
	}
	watchPath := filepath.Join(dir, "hostile-watch.jsonl")
	if err := os.WriteFile(watchPath, append(watchBytes, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	origin, link, _ := startQueueForBrowser(t, snapPath, watchPath)
	page := browser.newPage(t)
	page.navigate(link)
	page.waitQueueLive()

	// render() updates #banner and #main synchronously, so the pending card is already in the DOM.
	if hasCard := page.evalString(`document.querySelector('#main section.card') ? 'yes' : 'no'`, false); hasCard != "yes" {
		bannerTxt := page.evalString(`document.getElementById('banner').textContent`, false)
		mainTxt := page.evalString(`document.getElementById('main').textContent`, false)
		t.Fatalf("pending card not rendered; banner=%q main=%q", bannerTxt, mainTxt)
	}

	// T8 with the decision controls present: the core hostile request draws Allow once and Deny.
	if ctl := page.evalString(`JSON.stringify({ allow: !!document.querySelector('#main section.card .decide-allow'), deny: !!document.querySelector('#main section.card .decide-deny') })`, false); ctl != `{"allow":true,"deny":true}` {
		t.Fatalf("hostile core request lacks decision controls: %s", ctl)
	}

	// 1. No script executed (sentinel global stays unset) and no JS exceptions.
	if xss := page.evalString(`String(window.__xss)`, false); xss != "undefined" {
		t.Fatalf("sentinel window.__xss was set to %q", xss)
	}
	page.mu.Lock()
	dialogs := append([]string{}, page.dialogs...)
	excs := append([]string{}, page.excs...)
	reqs := append([]string{}, page.requests...)
	page.mu.Unlock()
	if len(dialogs) != 0 {
		t.Fatalf("unexpected JS dialogs triggered: %v", dialogs)
	}
	if len(excs) != 0 {
		t.Fatalf("unexpected JS exceptions: %v", excs)
	}

	// 2. No off-origin request.
	for _, u := range reqs {
		if !strings.HasPrefix(u, origin+"/") {
			t.Fatalf("off-origin request observed: %q", u)
		}
	}

	// 3. Zero links or active elements rendered from data.
	countsJSON := page.evalString(`JSON.stringify({
		a: document.querySelectorAll('a').length,
		img: document.querySelectorAll('img').length,
		iframe: document.querySelectorAll('iframe').length,
		scripts: document.querySelectorAll('script').length
	})`, false)
	var counts struct {
		A       int `json:"a"`
		Img     int `json:"img"`
		Iframe  int `json:"iframe"`
		Scripts int `json:"scripts"`
	}
	if err := json.Unmarshal([]byte(countsJSON), &counts); err != nil {
		t.Fatal(err)
	}
	if counts.A != 0 || counts.Img != 0 || counts.Iframe != 0 || counts.Scripts != 1 {
		t.Fatalf("unexpected DOM element counts: %+v", counts)
	}

	// 4. Controls displayed as visible markers and full 1 MiB field preserved.
	mainText := page.evalString(`document.getElementById('main').textContent`, false)
	for _, marker := range []string{
		"⟨U+001B⟩[31m",
		"⟨U+202E⟩",
		"⟨U+200B⟩",
		"⟨U+200C⟩",
		"⟨U+200D⟩",
		"⟨U+FEFF⟩",
		"⟨U+0000⟩",
		"<script>window.__xss=5;alert(1)</script>",
	} {
		if !strings.Contains(mainText, marker) {
			t.Errorf("rendered text missing visible marker %q", marker)
		}
	}
	if !strings.Contains(mainText, bigField) {
		t.Fatalf("rendered text did not preserve full 1 MiB field (mainText len=%d)", len(mainText))
	}
}

// browser-trust-boundary.md §7 T16 (UI half): a deny-only request renders no Allow control, a
// core request renders Allow once and Deny, and a forged Allow is refused with 409 before any
// decision runs. T8 (TestBrowserHostileFixture_T8) runs with these controls present too.
func TestBrowserDecisionControlsAndForgedAllow_T16(t *testing.T) {
	browser := startHeadlessBrowser(t)
	dir := t.TempDir()
	now := time.Now().UTC()
	const coreID = "r-11111111111111111111111111111111"
	const denyID = "r-22222222222222222222222222222222"
	req := func(id, src string) model.RequestView {
		return model.RequestView{
			Schema: model.SchemaSupported, ID: id, Source: src, Jail: "j", Workspace: "/tmp/ws", Set: "s",
			Argv: []string{"cmd"}, Command: "cmd", Repo: "org/repo", CommandDigest: "sha256:0000",
			Filed: now, Expires: now.Add(10 * time.Minute), State: "pending", Headline: "request " + id,
		}
	}
	sv := model.StateView{
		Schema: model.SchemaSupported,
		Sources: []model.SourceView{
			{Source: "core-src", Status: "ready", Authority: "core", SelectionBasis: "test"},
			{Source: "deny-src", Status: "ready", Authority: "deny-only", SelectionBasis: "test"},
		},
		Requests: []model.RequestView{req(coreID, "core-src"), req(denyID, "deny-src")},
	}
	snapBytes, err := json.Marshal(sv)
	if err != nil {
		t.Fatal(err)
	}
	snapPath := filepath.Join(dir, "t16-snap.json")
	if err := os.WriteFile(snapPath, snapBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	sv.Event = model.EvState
	watchBytes, err := json.Marshal(sv)
	if err != nil {
		t.Fatal(err)
	}
	watchPath := filepath.Join(dir, "t16-watch.jsonl")
	if err := os.WriteFile(watchPath, append(watchBytes, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	_, link, errb := startQueueForBrowser(t, snapPath, watchPath)
	page := browser.newPage(t)
	page.navigate(link)
	page.waitQueueLive()

	cardsJSON := page.evalString(`JSON.stringify(Array.from(document.querySelectorAll('#main section.card.host-grant')).map(function (c) {
		return { id: c.querySelector('dd').textContent, allow: !!c.querySelector('.decide-allow'), deny: !!c.querySelector('.decide-deny') };
	}))`, false)
	var cards []struct {
		ID    string `json:"id"`
		Allow bool   `json:"allow"`
		Deny  bool   `json:"deny"`
	}
	if err := json.Unmarshal([]byte(cardsJSON), &cards); err != nil {
		t.Fatalf("cards %s: %v", cardsJSON, err)
	}
	seen := map[string]bool{}
	for _, c := range cards {
		seen[c.ID] = true
		switch c.ID {
		case coreID:
			if !c.Allow || !c.Deny {
				t.Errorf("core request %s lacks Allow once or Deny: %+v", c.ID, c)
			}
		case denyID:
			if c.Allow {
				t.Errorf("deny-only request %s renders an Allow control", c.ID)
			}
			if !c.Deny {
				t.Errorf("deny-only request %s lacks Deny", c.ID)
			}
		}
	}
	if !seen[coreID] || !seen[denyID] {
		t.Fatalf("expected both pending cards, got %s", cardsJSON)
	}

	// Forge an Allow on the deny-only request with its real digest and nonce from /api/state,
	// and an Allow with a nonce the queue never issued. Both must be refused with 409.
	forge := func(id, nonceExpr string) string {
		return page.evalString(`(async function () {
			var t = sessionStorage.getItem('yolo-queue-token');
			var st = await (await fetch('/api/state', { headers: { 'Authorization': 'Bearer ' + t } })).json();
			var r = st.pending.filter(function (x) { return x.id === '`+id+`'; })[0];
			var res = await fetch('/api/decision', {
				method: 'POST',
				headers: { 'Authorization': 'Bearer ' + t, 'Content-Type': 'application/json' },
				body: JSON.stringify({ id: '`+id+`', action: 'allow-once', view_digest: r.view_digest, nonce: `+nonceExpr+` })
			});
			return String(res.status);
		})()`, true)
	}
	if got := forge(denyID, "r.nonce"); got != "409" {
		t.Errorf("forged Allow on a deny-only request returned %s, want 409", got)
	}
	if got := forge(coreID, "'bogus-nonce'"); got != "409" {
		t.Errorf("forged Allow with an unissued nonce returned %s, want 409", got)
	}
	if log := errb.String(); strings.Contains(log, "decision id=") {
		t.Fatalf("a refused forged Allow ran a decision; log:\n%s", log)
	}
}

// browser-trust-boundary.md §6: a 200 whose body cannot be read establishes no result, so the page
// reports "Outcome unknown", sends exactly one decision POST, and retries nothing.
func TestBrowserUnreadableDecisionAnswer_OutcomeUnknown(t *testing.T) {
	browser := startHeadlessBrowser(t)
	dir := t.TempDir()
	now := time.Now().UTC()
	const coreID = "r-33333333333333333333333333333333"
	sv := model.StateView{
		Schema:  model.SchemaSupported,
		Sources: []model.SourceView{{Source: "core-src", Status: "ready", Authority: "core", SelectionBasis: "test"}},
		Requests: []model.RequestView{{
			Schema: model.SchemaSupported, ID: coreID, Source: "core-src", Jail: "j", Workspace: "/tmp/ws", Set: "s",
			Argv: []string{"cmd"}, Command: "cmd", Repo: "org/repo", CommandDigest: "sha256:0000",
			Filed: now, Expires: now.Add(10 * time.Minute), State: "pending", Headline: "request " + coreID,
		}},
	}
	snapBytes, err := json.Marshal(sv)
	if err != nil {
		t.Fatal(err)
	}
	snapPath := filepath.Join(dir, "unreadable-snap.json")
	if err := os.WriteFile(snapPath, snapBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	sv.Event = model.EvState
	watchBytes, err := json.Marshal(sv)
	if err != nil {
		t.Fatal(err)
	}
	watchPath := filepath.Join(dir, "unreadable-watch.jsonl")
	if err := os.WriteFile(watchPath, append(watchBytes, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	_, link, _ := startQueueForBrowser(t, snapPath, watchPath)
	page := browser.newPage(t)
	page.navigate(link)
	page.waitQueueLive()

	// Replace fetch for the decision route only: a 200 whose body read fails. The page's own
	// text() rejection is the only path to the answer, so the result must come from it.
	got := page.evalString(`new Promise(function (resolve) {
		window.__decisionCalls = 0;
		var orig = window.fetch;
		window.fetch = function (u, o) {
			if (String(u) === '/api/decision') {
				window.__decisionCalls++;
				return Promise.resolve({ status: 200, text: function () { return Promise.reject(new Error('cut')); } });
			}
			return orig.apply(this, arguments);
		};
		function check() {
			var r = document.querySelector('.decide-result');
			if (r && r.textContent.indexOf('Sending') !== 0) {
				obs.disconnect();
				resolve(r.textContent + '|' + window.__decisionCalls);
				return true;
			}
			return false;
		}
		var obs = new MutationObserver(function () { check(); });
		obs.observe(document.body, { childList: true, subtree: true, characterData: true });
		document.querySelector('#main section.card .decide-allow').click();
		check();
	})`, true)
	if !strings.HasPrefix(got, "Outcome unknown") {
		t.Fatalf("unreadable 200 answer reported %q, want Outcome unknown", got)
	}
	if !strings.HasSuffix(got, "|1") {
		t.Fatalf("expected exactly one decision POST, got %q", got)
	}
}

// README §10: Switching to the --ended history view (<details> card) and simulating a tab switch
// (visibilitychange) re-masks revealed values.
func TestBrowserEndedHistoryAndTabSwitch_README10(t *testing.T) {
	browser := startHeadlessBrowser(t)
	dir := t.TempDir()
	rec := filepath.Join(dir, "rec.jsonl")
	script := endedScript(t, rec)
	script.Watch = []fakeyolo.Run{{Stdout: watchOpening(t, dir), Block: true}}
	fake := fakeyolo.Install(t, script)
	origin, code, stop := startQueue(t, fake, []string{"--no-open", "--ended"})
	defer stop()

	page := browser.newPage(t)
	page.navigate(origin + "/#code=" + code)
	page.waitQueueLive()

	rawRes := page.evalString(`JSON.stringify((function() {
		var main = document.getElementById('main');
		var cards = Array.prototype.filter.call(main.children, function(el) {
			return el.tagName === 'SECTION' && el.className === 'card';
		});
		var endedInPending = cards.some(function(c) {
			return c.textContent.indexOf('r-ended0000000000000000000000000001') >= 0;
		});
		var txt = main.textContent || '';
		var details = Array.prototype.find.call(main.querySelectorAll('details'), function(d) {
			return d.textContent.indexOf('r-ended0000000000000000000000000001') >= 0;
		});
		if (!details) return { endedInPending: endedInPending, hasEndedReq: false };
		var summary = details.querySelector('summary');
		summary.click();
		var btn = details.querySelector('button');
		var mask = details.querySelector('span.mask');
		var maskedBefore = mask ? mask.textContent : '';
		var btnBefore = btn ? btn.textContent : '';
		if (btn) btn.click();
		var btnAfterShow = btn ? btn.textContent : '';
		var revealedText = mask ? mask.textContent : '';
		Object.defineProperty(document, 'hidden', { configurable: true, value: true });
		document.dispatchEvent(new Event('visibilitychange'));
		var detailsAfter = Array.prototype.find.call(main.querySelectorAll('details'), function(d) {
			return d.textContent.indexOf('r-ended0000000000000000000000000001') >= 0;
		});
		var btnAfter = detailsAfter ? detailsAfter.querySelector('button') : null;
		var maskAfter = detailsAfter ? detailsAfter.querySelector('span.mask') : null;
		return {
			endedInPending: endedInPending,
			hasEndedReq: txt.indexOf('r-ended0000000000000000000000000001') >= 0,
			hasEndedGrant: txt.indexOf('g-ended0000000000000000000000000001') >= 0,
			hasEndedWork: txt.indexOf('w-ended00000000000000000000000001') >= 0,
			detailsOpen: details.open,
			maskedBefore: maskedBefore,
			btnBefore: btnBefore,
			btnAfterShow: btnAfterShow,
			revealedText: revealedText,
			btnAfterHide: btnAfter ? btnAfter.textContent : '',
			remaskedText: maskAfter ? maskAfter.textContent : ''
		};
	})())`, false)

	var res struct {
		EndedInPending bool   `json:"endedInPending"`
		HasEndedReq    bool   `json:"hasEndedReq"`
		HasEndedGrant  bool   `json:"hasEndedGrant"`
		HasEndedWork   bool   `json:"hasEndedWork"`
		DetailsOpen    bool   `json:"detailsOpen"`
		MaskedBefore   string `json:"maskedBefore"`
		BtnBefore      string `json:"btnBefore"`
		BtnAfterShow   string `json:"btnAfterShow"`
		RevealedText   string `json:"revealedText"`
		BtnAfterHide   string `json:"btnAfterHide"`
		RemaskedText   string `json:"remaskedText"`
	}
	if err := json.Unmarshal([]byte(rawRes), &res); err != nil {
		t.Fatal(err)
	}
	if res.EndedInPending {
		t.Error("ended request appeared in pending cards")
	}
	if !res.HasEndedReq || !res.HasEndedGrant || !res.HasEndedWork {
		t.Errorf("missing ended history entries: %+v", res)
	}
	if !res.DetailsOpen {
		t.Error("clicking summary did not open ended request <details>")
	}
	if !strings.HasPrefix(res.MaskedBefore, "[hidden:") || res.BtnBefore != "Show" {
		t.Errorf("expected masked secret before Show: %+v", res)
	}
	if res.BtnAfterShow != "Hide" || strings.HasPrefix(res.RevealedText, "[hidden:") {
		t.Errorf("clicking Show did not reveal secret: %+v", res)
	}
	if res.BtnAfterHide != "Show" || !strings.HasPrefix(res.RemaskedText, "[hidden:") {
		t.Errorf("tab switch (visibilitychange) did not re-mask secret: %+v", res)
	}
}
