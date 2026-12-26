package supervisor

// additions.go is the ELIGIBLE ADDITIONS payload (docs/design/attach-daemon-activation.md §3): the
// daemons this jail's launch froze as startable later, and the loopback address each one is
// promised before it starts.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// Addition is one eligible addition: a YOLO_JAIL_DAEMONS entry plus what admitting it later needs.
// On the wire (paths.JailDaemonAdditionsEnv) the extra keys are `listen`, `caller_token` and
// `any_port`, each optional.
type Addition struct {
	Spec
	// Listen is the declared loopback `host:port`, or the user's explicit override of it; "" for a
	// daemon that listens on none. Cmd names it as `{listen}` (loopholedecl.TokenListen), which is
	// resolved to the reserved address when the daemon starts.
	Listen string
	// CallerToken says the daemon demands a caller token, so a commit whose snapshot carries none
	// for it is refused.
	CallerToken bool
	// AnyPort says to reserve a free port on Listen's host rather than Listen's own port: the
	// launch sets it for a jail that shares its network namespace, except for an address the user
	// chose (§4.3).
	AnyPort bool
}

// ParseAdditions parses paths.JailDaemonAdditionsEnv. As in ParseEnv one bad entry drops itself
// alone; problems says why for each, because a dropped entry otherwise shows up only as an
// "unknown daemon" refusal much later. Identical duplicates collapse. A name given two different
// definitions, or one that initial already runs, is in conflicts and in no other result: nothing
// can say which of them was authorized.
func ParseAdditions(raw string, initial []Spec) (additions []Addition, conflicts map[string]bool, problems []string) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil, nil
	}
	var elems []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &elems); err != nil {
		return nil, nil, []string{"the payload is not a JSON list: " + err.Error()}
	}
	conflicts = map[string]bool{}
	for _, s := range initial {
		conflicts[s.Name] = true
	}
	seen := map[string]Addition{}
	var order []string
	for i, elem := range elems {
		specs := ParseEnv("[" + string(elem) + "]")
		if len(specs) != 1 {
			problems = append(problems, fmt.Sprintf("entry %d is not a daemon entry", i))
			continue
		}
		var extra struct {
			Listen      string `json:"listen"`
			CallerToken bool   `json:"caller_token"`
			AnyPort     bool   `json:"any_port"`
		}
		if err := json.Unmarshal(elem, &extra); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", specs[0].Name, err))
			continue
		}
		a := Addition{Spec: specs[0], Listen: extra.Listen, CallerToken: extra.CallerToken, AnyPort: extra.AnyPort}
		if why := a.problem(); why != "" {
			problems = append(problems, a.Name+": "+why)
			continue
		}
		if prev, dup := seen[a.Name]; dup {
			if !reflect.DeepEqual(prev, a) {
				conflicts[a.Name] = true
			}
			continue
		}
		seen[a.Name] = a
		order = append(order, a.Name)
	}
	for _, name := range order {
		if conflicts[name] {
			problems = append(problems, name+": defined more than once, differently, or already started at boot")
			continue
		}
		additions = append(additions, seen[name])
	}
	return additions, conflicts, problems
}

// problem says why a cannot be admitted later, or "".
func (a Addition) problem() string {
	if strings.ContainsAny(a.Name, " \t\r\n/") {
		// The readiness line is split on spaces, and the name is a log file's.
		return "a name with a space or a slash cannot report readiness"
	}
	named := false
	for _, arg := range a.Cmd {
		named = named || strings.Contains(arg, loopholedecl.TokenListen)
	}
	if a.Listen == "" {
		if named || a.AnyPort {
			return "it has no listen address to give the daemon"
		}
	} else if why := loopholedecl.ListenAddressProblem(a.Listen); why != "" {
		return "listen " + why
	} else if a.AnyPort && !named {
		return "its command never names " + loopholedecl.TokenListen + ", so its port cannot move"
	}
	if a.CallerToken && paths.ServiceCallerTokenEnv(a.Name) == "" {
		return "its name makes no caller-token variable"
	}
	return ""
}

// at is a's Spec with `{listen}` resolved to the address it was promised.
func (a Addition) at(address string) Spec {
	s := a.Spec
	s.Cmd = make([]string, len(a.Cmd))
	for i, arg := range a.Cmd {
		s.Cmd[i] = strings.ReplaceAll(arg, loopholedecl.TokenListen, address)
	}
	return s
}

// reservation holds a loopback port by a socket bound to it and never listened on, so nothing
// else can bind the port and a connection to it is refused. internal/launchservice's Reserved is
// the host's twin; this one also takes a named port, and importing that package here would be a
// cycle through internal/entrypoint.
type reservation struct {
	addr string
	f    *os.File
	once sync.Once
}

func (r *reservation) release() {
	if r != nil {
		r.once.Do(func() { _ = r.f.Close() })
	}
}

// reserveAddress reserves addr, a loopback IP literal and port, or any free port on its host.
func reserveAddress(addr string, anyPort bool) (*reservation, error) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return nil, err
	}
	if anyPort {
		port = 0
	}
	// Strictly first: without SO_REUSEADDR no other socket can share the port. That bind also
	// refuses a port whose only trace is a closed connection in TIME_WAIT, so a port in use is
	// tried once more with the option, which still refuses one that something listens on.
	r, err := bindLoopback(host, port, false)
	if errors.Is(err, syscall.EADDRINUSE) {
		r, err = bindLoopback(host, port, true)
	}
	return r, err
}

func bindLoopback(host string, port int, reuse bool) (*reservation, error) {
	ip := net.ParseIP(host)
	if ip == nil {
		return nil, fmt.Errorf("%q is not an IP literal", host)
	}
	family, sa := syscall.AF_INET6, syscall.Sockaddr(nil)
	if ip4 := ip.To4(); ip4 != nil {
		v4 := &syscall.SockaddrInet4{Port: port}
		copy(v4.Addr[:], ip4)
		family, sa = syscall.AF_INET, v4
	} else {
		v6 := &syscall.SockaddrInet6{Port: port}
		copy(v6.Addr[:], ip.To16())
		sa = v6
	}
	// Close-on-exec under the fork lock: no daemon may inherit another's reservation.
	syscall.ForkLock.RLock()
	fd, err := syscall.Socket(family, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, fmt.Errorf("socket: %w", err)
	}
	f := os.NewFile(uintptr(fd), "reserved port")
	if reuse {
		if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("setsockopt: %w", err)
		}
	}
	if err := syscall.Bind(fd, sa); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("bind: %w", err)
	}
	bound, err := syscall.Getsockname(fd)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("getsockname: %w", err)
	}
	switch b := bound.(type) {
	case *syscall.SockaddrInet4:
		port = b.Port
	case *syscall.SockaddrInet6:
		port = b.Port
	}
	return &reservation{addr: net.JoinHostPort(host, strconv.Itoa(port)), f: f}, nil
}
