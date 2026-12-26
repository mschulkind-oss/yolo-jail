package supervisor

// control.go is the admitter's wire: one JSON request and one JSON reply per connection, on an
// owner-only Unix socket in the jail's own /run, and the `yolo-jaild supervise-control` client the
// host runs through the container runtime.
//
// The socket is no boundary against the jail's own uid and claims none: a request can only name
// daemons this jail's launch already authorized (docs/design/attach-daemon-activation.md §3).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// ControlVersion is the protocol's version, in every request and reply.
const ControlVersion = 1

// maxRequestBytes is the largest request accepted.
const maxRequestBytes = 1 << 20

// The operations.
const (
	OpStatus  = "status"
	OpPrepare = "prepare"
	OpCommit  = "commit"
	OpCancel  = "cancel"
)

// The failure codes a reply carries.
const (
	CodeUnsupportedVersion = "unsupported-version"
	CodeMalformed          = "malformed-request"
	CodeTooLarge           = "request-too-large"
	CodeStaleInstance      = "stale-instance"
	CodeUnknownDaemon      = "unknown-daemon"
	CodeConflict           = "conflict"
	CodeAddress            = "address-unavailable"
	CodeUnknownHandle      = "unknown-handle"
	CodeExpired            = "handle-expired"
	CodeCancelled          = "handle-cancelled"
	CodeSnapshot           = "snapshot-invalid"
	CodeIdentity           = "identity-mismatch"
	CodeBusy               = "busy"
	CodeNotReady           = "not-ready"
	CodeShuttingDown       = "shutting-down"
)

// ControlRequest is one request. It has no field for a command or a token, and a request that
// adds one is refused.
type ControlRequest struct {
	Version   int      `json:"version"`
	Instance  string   `json:"instance,omitempty"`
	Op        string   `json:"op"`
	RequestID string   `json:"request_id,omitempty"`
	Daemons   []string `json:"daemons,omitempty"`
	Handle    string   `json:"handle,omitempty"`
	Snapshot  string   `json:"snapshot,omitempty"`
}

// ControlReply is one reply. Failure is set exactly when OK is false.
type ControlReply struct {
	Version  int             `json:"version"`
	Instance string          `json:"instance"`
	OK       bool            `json:"ok"`
	Handle   string          `json:"handle,omitempty"`
	Daemons  []DaemonStatus  `json:"daemons,omitempty"`
	Failure  *ControlFailure `json:"failure,omitempty"`
}

// ControlFailure says why a request was refused or did not end ready.
type ControlFailure struct {
	Code    string `json:"code"`
	Daemon  string `json:"daemon,omitempty"`
	Message string `json:"message"`
}

// DaemonStatus is one daemon's row. It never carries a token.
type DaemonStatus struct {
	Name string `json:"name"`
	// Boot marks a daemon started at boot, which no request can add.
	Boot       bool   `json:"boot,omitempty"`
	State      string `json:"state"`
	PID        int    `json:"pid,omitempty"`
	Generation int    `json:"generation,omitempty"`
	Address    string `json:"address,omitempty"`
	Error      string `json:"error,omitempty"`
	Log        string `json:"log,omitempty"`
}

// parseControlRequest reads exactly one request object. Unknown and repeated keys are refused:
// encoding/json would drop the first and let the last of the second win, and either way the
// supervisor would act on something other than what was sent.
func parseControlRequest(data []byte) (ControlRequest, error) {
	var req ControlRequest
	fields := map[string]any{"version": &req.Version, "instance": &req.Instance, "op": &req.Op,
		"request_id": &req.RequestID, "daemons": &req.Daemons, "handle": &req.Handle, "snapshot": &req.Snapshot}
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil {
		return ControlRequest{}, err
	} else if t != json.Delim('{') {
		return ControlRequest{}, errors.New("not a JSON object")
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return ControlRequest{}, err
		}
		key, _ := t.(string)
		into, ok := fields[key]
		if !ok {
			return ControlRequest{}, fmt.Errorf("unknown or repeated key %q", key)
		}
		delete(fields, key)
		if err := dec.Decode(into); err != nil {
			return ControlRequest{}, fmt.Errorf("%s: %w", key, err)
		}
	}
	if _, err := dec.Token(); err != nil {
		return ControlRequest{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return ControlRequest{}, errors.New("more than one JSON value")
	}
	return req, nil
}

// ControlDir is where the control socket and its lock live: paths.JailSupervisorDir. A variable
// only so tests can relocate it.
var ControlDir = paths.JailSupervisorDir

func controlSocketPath() string { return filepath.Join(ControlDir, "control.sock") }

// errControlHeld is openControl's report that another live supervisor owns the control directory.
var errControlHeld = errors.New("another in-jail supervisor is running")

// openControl takes the jail's single-writer lock and listens on the control socket. The returned
// lock is held for as long as it stays open; no child inherits it, so it ends with this process
// and an orphaned daemon never holds it.
func openControl() (net.Listener, *os.File, error) {
	if err := os.MkdirAll(ControlDir, 0o700); err != nil {
		return nil, nil, err
	}
	if fi, err := os.Lstat(ControlDir); err != nil {
		return nil, nil, err
	} else if !fi.IsDir() {
		return nil, nil, fmt.Errorf("%s is not a directory", ControlDir)
	}
	// Before the socket exists in it, so there is no moment another uid could connect.
	if err := os.Chmod(ControlDir, 0o700); err != nil {
		return nil, nil, err
	}
	lock, err := os.OpenFile(filepath.Join(ControlDir, "lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, nil, errControlHeld
		}
		return nil, nil, err
	}
	// With the lock held, a socket already here is a dead supervisor's.
	if err := os.Remove(controlSocketPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		_ = lock.Close()
		return nil, nil, err
	}
	ln, err := net.Listen("unix", controlSocketPath())
	if err == nil {
		if err = os.Chmod(controlSocketPath(), 0o600); err != nil {
			_ = ln.Close()
		}
	}
	if err != nil {
		_ = lock.Close()
		return nil, nil, err
	}
	return ln, lock, nil
}

// ControlAnswers reports whether a live supervisor is listening on the control socket. It is the
// boot's second witness beside the PID file, which a failed write or a lost race can leave naming
// nobody.
func ControlAnswers() bool {
	conn, err := net.DialTimeout("unix", controlSocketPath(), time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// serve answers connections until ln closes. Each is its own goroutine: a commit waits for its
// daemons, and a status must be answered meanwhile.
func (a *admitter) serve(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-a.closing:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			a.slog.logf("control socket: accept failed: %v", err)
			select {
			case <-a.closing:
				return
			case <-time.After(time.Second):
			}
			continue
		}
		go a.answer(conn)
	}
}

// answer reads one request and writes one reply. A caller that goes away changes nothing: what it
// committed still starts, and a later status says how that ended.
func (a *admitter) answer(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	data, err := io.ReadAll(io.LimitReader(conn, maxRequestBytes+1))
	var reply ControlReply
	if err != nil {
		reply = a.refuse(CodeMalformed, "", "the request did not arrive whole: "+err.Error())
	} else if len(data) > maxRequestBytes {
		reply = a.refuse(CodeTooLarge, "", fmt.Sprintf("a request is at most %d bytes", maxRequestBytes))
	} else if req, err := parseControlRequest(data); err != nil {
		reply = a.refuse(CodeMalformed, "", err.Error())
	} else {
		reply = a.handle(req)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = json.NewEncoder(conn).Encode(reply)
}

// controlTimeout bounds the client: the readiness deadline, the terminate grace and the cleanup
// margin a commit can take, and room for the reply.
const controlTimeout = readyDeadline + 5*time.Second + cleanupMargin + 4*time.Second

const controlUsage = `Usage: yolo-jaild supervise-control < request.json

Sends one JSON request from standard input to this jail's daemon supervisor and prints its JSON
reply. yolo runs it on an attach that needs one more daemon.

  {"version":1,"op":"status"}
  {"version":1,"op":"prepare","instance":"<from status>","request_id":"<yours>","daemons":["<name>"]}
  {"version":1,"op":"commit","instance":"…","handle":"<from prepare>","snapshot":"<session id>"}
  {"version":1,"op":"cancel","instance":"…","handle":"…"}

Exit codes: 0 done, 1 refused or not ready (the reply says why), 2 usage or an oversized request,
3 no reply (ask for status before trying again).
`

// ControlMain is the `yolo-jaild supervise-control` subcommand.
func ControlMain(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprint(stdout, controlUsage)
		return 0
	}
	if len(args) != 0 {
		fmt.Fprint(stderr, controlUsage)
		return 2
	}
	data, err := io.ReadAll(io.LimitReader(stdin, maxRequestBytes+1))
	if err != nil {
		fmt.Fprintf(stderr, "yolo-jaild supervise-control: could not read the request: %v\n", err)
		return 2
	}
	if len(data) > maxRequestBytes {
		fmt.Fprintf(stderr, "yolo-jaild supervise-control: the request is over %d bytes; nothing was sent\n", maxRequestBytes)
		return 2
	}
	noReply := func(err error) int {
		fmt.Fprintf(stderr, "yolo-jaild supervise-control: no reply from this jail's daemon supervisor: %v. "+
			"Send a status request to see what it is running; if that fails too, this jail cannot add a "+
			"daemon, and a fresh launch can.\n", err)
		return 3
	}
	conn, err := net.DialTimeout("unix", controlSocketPath(), 5*time.Second)
	if err != nil {
		return noReply(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))
	if _, err := conn.Write(data); err != nil {
		return noReply(err)
	}
	if err := conn.(*net.UnixConn).CloseWrite(); err != nil {
		return noReply(err)
	}
	var reply ControlReply
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return noReply(err)
	}
	if err := json.NewEncoder(stdout).Encode(reply); err != nil {
		return noReply(err)
	}
	if !reply.OK {
		return 1
	}
	return 0
}
