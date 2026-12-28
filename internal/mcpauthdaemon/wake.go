package mcpauthdaemon

// wake.go is the per-launch wake socket of `yolo host -- <agent>` (OQ-HMA1, HMA-D5). The resident
// session binds a Unix domain socket in a private 0700 directory, guarded by a random 32-byte hex
// token that only the child agent's environment carries. An agent's `yolo mcp-auth header` call
// that finds its access token expired after a sleep sends one wake request over it; the session
// submits that server to its own poll owner (oncePoll.request), so the same runOnce path as the
// in-jail broker renews it, and the caller waits at most wakeWait for the durable commit. The
// token, the socket path, and the caller's request never reach argv, a file name, or a log line.

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	// WakeSocketEnv and WakeTokenEnv name the wake socket and its caller token in the child
	// agent's environment.
	WakeSocketEnv = "YOLO_HOST_MCP_AUTH_WAKE_SOCKET"
	WakeTokenEnv  = "YOLO_HOST_MCP_AUTH_WAKE_TOKEN"

	// WakeWait is the most a wake request waits on its renewal's durable commit (the 5-second
	// wake budget inside the 8-second header deadline).
	WakeWait = 5 * time.Second

	wakeConnDeadline = 10 * time.Second
	wakeMaxRequest   = 4 << 10
)

// errWakeNotReady and errWakeStopped are the token-free reasons a wake request can be refused for.
var (
	errWakeNotReady = errors.New("this launch's sign-in renewal is not ready yet")
	errWakeStopped  = errors.New("this launch's sign-in renewal has stopped")
	errWakePending  = errors.New("the renewal is still pending")
)

// Renewer submits server's renewal to the session's poll owner and waits at most wait for its
// durable commit; ready hands one to the wake socket.
type Renewer func(server string, wait time.Duration) error

type wakeRequest struct {
	Token  string `json:"token"`
	Server string `json:"server"`
}

type wakeReply struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
}

// WakeListener is one session's wake socket.
type WakeListener struct {
	dir, socket, token string
	ln                 net.Listener
	log                func(string)
	mu                 sync.Mutex
	renew              Renewer
	// wait is how long one wake request waits on its renewal (WakeWait); a test shortens it.
	wait      time.Duration
	conns     sync.WaitGroup
	done      chan struct{}
	closeOnce sync.Once
}

// ListenWake binds the wake socket in a fresh 0700 directory with a random caller token. log takes
// token-free lines.
func ListenWake(log func(string)) (*WakeListener, error) {
	dir, err := paths.MkdirTemp("yolo-mcp-wake-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	socket := filepath.Join(dir, "wake.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		_ = ln.Close()
		_ = os.RemoveAll(dir)
		return nil, err
	}
	w := &WakeListener{dir: dir, socket: socket, token: hex.EncodeToString(raw), ln: ln, log: log, done: make(chan struct{}), wait: WakeWait}
	go w.accept()
	return w, nil
}

// Socket and Token are the values the child agent's environment carries.
func (w *WakeListener) Socket() string { return w.socket }
func (w *WakeListener) Token() string  { return w.token }

// SetRenewer hands the listener the renewal it serves; before it is set, a wake is refused.
func (w *WakeListener) SetRenewer(renew Renewer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.renew = renew
}

// setWait sets how long a wake request waits on its renewal before it answers pending.
func (w *WakeListener) setWait(d time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wait = d
}

// Close stops accepting, waits for requests in flight, and removes the socket directory.
func (w *WakeListener) Close() {
	w.closeOnce.Do(func() {
		_ = w.ln.Close()
		<-w.done
		w.conns.Wait()
		_ = os.RemoveAll(w.dir)
	})
}

func (w *WakeListener) accept() {
	defer close(w.done)
	for {
		conn, err := w.ln.Accept()
		if err != nil {
			return
		}
		w.conns.Add(1)
		go func() {
			defer w.conns.Done()
			w.serve(conn)
		}()
	}
}

func (w *WakeListener) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(wakeConnDeadline))
	line, err := bufio.NewReader(io.LimitReader(conn, wakeMaxRequest+1)).ReadBytes('\n')
	if err != nil || len(line) > wakeMaxRequest {
		writeWakeReply(conn, wakeReply{Reason: "the wake request was not readable"})
		return
	}
	var req wakeRequest
	if json.Unmarshal(line, &req) != nil {
		writeWakeReply(conn, wakeReply{Reason: "the wake request was not readable"})
		return
	}
	if subtle.ConstantTimeCompare([]byte(req.Token), []byte(w.token)) != 1 {
		w.logLine("a wake request with an unrecognized caller token was refused")
		writeWakeReply(conn, wakeReply{Reason: "the caller token was refused"})
		return
	}
	w.mu.Lock()
	renew, wait := w.renew, w.wait
	w.mu.Unlock()
	if renew == nil {
		writeWakeReply(conn, wakeReply{Reason: errWakeNotReady.Error()})
		return
	}
	if err := renew(req.Server, wait); err != nil {
		writeWakeReply(conn, wakeReply{Reason: err.Error()})
		return
	}
	writeWakeReply(conn, wakeReply{OK: true})
}

func (w *WakeListener) logLine(line string) {
	if w.log != nil {
		w.log("mcp-auth wake: " + line)
	}
}

func writeWakeReply(conn net.Conn, reply wakeReply) {
	body, _ := json.Marshal(reply)
	_, _ = conn.Write(append(body, '\n'))
}

// WakeRequest asks the session at socket to renew server now and waits for its answer, at most
// WakeWait and never past ctx. A nil error means the renewal committed; the caller then reads the
// canonical store itself. Its errors never carry the token.
func WakeRequest(ctx context.Context, socket, token, server string) error {
	deadline := time.Now().Add(WakeWait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn, err := net.DialTimeout("unix", socket, time.Until(deadline))
	if err != nil {
		return fmt.Errorf("the session's wake socket is unreachable (%v)", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)
	body, _ := json.Marshal(wakeRequest{Token: token, Server: server})
	if _, err := conn.Write(append(body, '\n')); err != nil {
		return fmt.Errorf("the session did not take the wake request (%v)", err)
	}
	line, err := bufio.NewReader(io.LimitReader(conn, wakeMaxRequest+1)).ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("the session's answer did not arrive in time (%v)", err)
	}
	var reply wakeReply
	if json.Unmarshal(line, &reply) != nil {
		return errors.New("the session's answer was not readable")
	}
	if !reply.OK {
		if reply.Reason == "" {
			return errors.New("the session refused the wake request")
		}
		return errors.New(reply.Reason)
	}
	return nil
}

// ServeOnceWake is ServeOnce for a session that takes wake requests: it gives its poll owner of
// its own (newOncePoll) and hands ready the renewal bound to that owner before the first pass.
func ServeOnceWake(stateDir string, share mcpauth.Share, warn func(string), stop <-chan struct{}, ready func(Renewer)) error {
	if len(share.Once) == 0 {
		return nil
	}
	b, err := launcherBroker(stateDir, share, warn)
	if err != nil {
		return err
	}
	b.poll = newOncePoll(len(share.Once))
	ready(b.renew)
	b.runOnce(stop)
	return nil
}

// renew submits one server's renewal to this session's poll owner and waits at most wait for its
// durable commit. The poll itself runs to its own 30-second bound even when the waiter gives up.
func (b *broker) renew(name string, wait time.Duration) error {
	var server *mcpauth.OnceServer
	for i := range b.share.Once {
		if b.share.Once[i].Name == name {
			server = &b.share.Once[i]
		}
	}
	if server == nil {
		return fmt.Errorf("%q is not a one-sign-in server of this launch", name)
	}
	work := b.poll.request(*server)
	if work == nil {
		return errWakeStopped
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-work.done:
		if work.err != nil {
			return fmt.Errorf("the renewal did not commit (%v)", work.err)
		}
		return nil
	case <-timer.C:
		return errWakePending
	}
}
