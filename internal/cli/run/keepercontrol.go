package run

// keepercontrol.go is the keeper's CONTROL SOCKET: the host-private AF_UNIX socket `yolo config
// apply` asks a running jail's background yolo process to start and stop brokers over
// (keeperlive.go). One JSON object and a newline each way, one request per connection.
//
// It is never mounted in a jail. Its directory is 0700 and the socket 0600, and the user behind each
// accepted connection is checked against this process's own, so a wrong mode is not the only thing
// between another user and a keeper.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	liveOpStatus     = "status"
	liveOpActivate   = "activate-broker"
	liveOpCancel     = "cancel-activation"
	liveOpDeactivate = "deactivate-broker"

	// maxControlLine bounds one request or reply. A request carries the merged config.
	maxControlLine = 8 << 20
	// maxUnixSocketPath is darwin's sun_path less its NUL, the smaller of the two platforms'.
	maxUnixSocketPath = 103
	// controlReadTimeout bounds a client that connects and sends nothing.
	controlReadTimeout = 5 * time.Second
)

// liveRequest is the control protocol's one request shape.
type liveRequest struct {
	Op           string          `json:"op"`
	Name         string          `json:"name,omitempty"`
	RequestID    string          `json:"request_id,omitempty"`
	ActivationID string          `json:"activation_id,omitempty"`
	Spec         *liveBrokerSpec `json:"spec,omitempty"`
}

// parseLiveRequest decodes one request line, refusing unknown fields and trailing data.
func parseLiveRequest(line []byte) (liveRequest, error) {
	var req liveRequest
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return liveRequest{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return liveRequest{}, errors.New("more than one value in the request")
	}
	switch req.Op {
	case liveOpStatus:
	case liveOpActivate:
		if req.Spec == nil || !liveNameRE.MatchString(req.Spec.Name) || !liveRequestIDRE.MatchString(req.RequestID) {
			return liveRequest{}, errors.New("activate-broker needs a request_id and a spec with a broker name")
		}
	case liveOpCancel:
		if !liveNameRE.MatchString(req.Name) || !liveRequestIDRE.MatchString(req.RequestID) {
			return liveRequest{}, errors.New("cancel-activation needs a name and a request_id")
		}
	case liveOpDeactivate:
		if !liveNameRE.MatchString(req.Name) {
			return liveRequest{}, errors.New("deactivate-broker needs a name")
		}
	default:
		return liveRequest{}, fmt.Errorf("unknown operation %q", req.Op)
	}
	return req, nil
}

// serve answers one parsed request.
func (l *keeperLive) serve(req liveRequest) liveReply {
	ctx, cancel := context.WithTimeout(context.Background(), liveKeeperStopBudget)
	defer cancel()
	switch req.Op {
	case liveOpStatus:
		return l.status()
	case liveOpActivate:
		// Not the connection's life: a client that went away cancels by request ID.
		return l.activate(context.Background(), req.RequestID, *req.Spec)
	case liveOpCancel:
		return l.cancelActivation(ctx, req.Name, req.RequestID)
	case liveOpDeactivate:
		return l.deactivate(ctx, req.Name, req.ActivationID)
	}
	return liveRefusal("unknown operation")
}

// keeperControl is a listening control socket.
type keeperControl struct {
	ln   *net.UnixListener
	path string
	live *keeperLive
	// peerUID reads a connection's user and ownUID is who may ask; fields so a test can be another.
	peerUID func(*net.UnixConn) (int, error)
	ownUID  int
}

// ensureOwnPrivateDir makes dir as a 0700 directory of this user's, refusing one that is a symlink,
// another user's, or open to anyone else.
func ensureOwnPrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Geteuid() {
		return fmt.Errorf("%s belongs to uid %d, not to this user", dir, sys.Uid)
	}
	if st.Mode().Perm() != 0o700 {
		return fmt.Errorf("%s has mode %#o, want 0700", dir, st.Mode().Perm())
	}
	return nil
}

// listenKeeperControl binds the control socket. The caller holds the jail's liveness lock, so a
// socket already at path is a dead keeper's. A path too long to bind is refused by name, never
// shortened: a shortened one could be another jail's.
func listenKeeperControl(path string, live *keeperLive) (*keeperControl, error) {
	if len(path) > maxUnixSocketPath {
		return nil, fmt.Errorf("the control socket path %s is longer than the %d bytes a Unix socket allows", path, maxUnixSocketPath)
	}
	if err := ensureOwnPrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	// The 0700 directory already keeps everyone else out between the bind and this.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return &keeperControl{ln: ln, path: path, live: live, peerUID: unixPeerUID, ownUID: os.Geteuid()}, nil
}

// run accepts until the listener is closed.
func (c *keeperControl) run() {
	for {
		conn, err := c.ln.AcceptUnix()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			time.Sleep(50 * time.Millisecond) // out of descriptors: do not spin
			continue
		}
		go c.handle(conn)
	}
}

func (c *keeperControl) handle(conn *net.UnixConn) {
	defer conn.Close()
	if uid, err := c.peerUID(conn); err != nil || uid != c.ownUID {
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(controlReadTimeout))
	line, err := readControlLine(conn)
	if err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	req, err := parseLiveRequest(line)
	var reply liveReply
	if err != nil {
		reply = liveRefusal("malformed request: " + err.Error())
	} else {
		reply = c.live.serve(req)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(controlReadTimeout))
	_ = json.NewEncoder(conn).Encode(reply)
}

// readControlLine reads one newline-ended line. A connection that ends before the newline is an
// error, so half a message is never acted on.
func readControlLine(r io.Reader) ([]byte, error) {
	line, err := bufio.NewReader(io.LimitReader(r, maxControlLine)).ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	return line, nil
}

// close stops accepting and removes the socket.
func (c *keeperControl) close() {
	_ = c.ln.Close()
	_ = os.Remove(c.path)
}

// callKeeper makes one request of the keeper at path. An error means no reply was read, which says
// nothing about whether the request ran.
func callKeeper(ctx context.Context, path string, req liveRequest) (liveReply, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return liveReply{}, err
	}
	d := net.Dialer{Timeout: liveConnectBudget}
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return liveReply{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if _, err := conn.Write(append(body, '\n')); err != nil {
		return liveReply{}, err
	}
	line, err := readControlLine(conn)
	if err != nil {
		return liveReply{}, fmt.Errorf("the background yolo process sent no reply: %w", err)
	}
	var reply liveReply
	if err := json.Unmarshal(line, &reply); err != nil {
		return liveReply{}, fmt.Errorf("the background yolo process sent an unreadable reply: %w", err)
	}
	return reply, nil
}

const liveConnectBudget = 2 * time.Second
