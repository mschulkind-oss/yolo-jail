package httpauthproxy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

type stringListFlag []string

func (f *stringListFlag) String() string { return strings.Join(*f, ",") }
func (f *stringListFlag) Set(v string) error {
	if v == "" {
		return errors.New("header name must not be empty")
	}
	*f = append(*f, v)
	return nil
}

type injectHeaderFlag []loopholedecl.HTTPProxyInjectHeader

func (f *injectHeaderFlag) String() string { return "" }
func (f *injectHeaderFlag) Set(v string) error {
	name, val, ok := strings.Cut(v, "=")
	if !ok || name == "" || val == "" {
		return fmt.Errorf("inject-header %q must have the form Name=Value", v)
	}
	*f = append(*f, loopholedecl.HTTPProxyInjectHeader{Name: name, Value: val})
	return nil
}

// Main is the host-side `yolo internal daemon http-auth-proxy` entry point.
func Main(argv []string) int {
	return MainWithServiceTokenProvider(argv, nil, nil)
}

// MainWithServiceTokenProvider is Main with a host-only [auth_services.<name>] token provider.
func MainWithServiceTokenProvider(argv []string, provider func(ctx context.Context, service string) (string, error), live func(workspace, service string) error) int {
	fs := flag.NewFlagSet("yolo-http-auth-proxy", flag.ContinueOnError)
	socket := fs.String("socket", "", "Unix socket to bind (behind yolo's svcendpoint front)")
	settingsPath := fs.String("settings", "", "Resolved settings JSON file written by yolo ({settings})")
	workspaceFlag := fs.String("workspace", "", "Host workspace path for header expansion")
	actorFlag := fs.String("actor", "", "Host actor name for header expansion")
	var stripHeaders stringListFlag
	var injectHeaders injectHeaderFlag
	fs.Var(&stripHeaders, "strip-header", "HTTP header name to strip from jail requests (repeatable)")
	fs.Var(&injectHeaders, "inject-header", "Host-injected header Name=Value rule (repeatable)")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	if *socket == "" || *settingsPath == "" || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "yolo-http-auth-proxy: --socket and --settings are required")
		return 2
	}

	policy, err := LoadPolicyFromSettings(*settingsPath, PolicyOverrides{
		StripHeaders:         stripHeaders,
		InjectHeaders:        injectHeaders,
		Actor:                *actorFlag,
		Workspace:            *workspaceFlag,
		ServiceTokenProvider: provider,
		LiveAuthServiceGrant: live,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "yolo-http-auth-proxy:", err)
		return 1
	}

	stop := make(chan struct{})
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)
	go func() {
		<-signals
		close(stop)
	}()

	if err := ServeUnix(*socket, policy, stop); err != nil {
		fmt.Fprintln(os.Stderr, "yolo-http-auth-proxy:", err)
		return 1
	}
	return 0
}

// PolicyOverrides supplies manifest-level and launch-level overrides not stored inside
// the `{settings}` flat map.
type PolicyOverrides struct {
	StripHeaders         []string
	InjectHeaders        []loopholedecl.HTTPProxyInjectHeader
	Actor                string
	Workspace            string
	Transport            http.RoundTripper
	ServiceTokenProvider func(ctx context.Context, service string) (string, error)
	GrantedAuthServices  []string
	LiveAuthServiceGrant func(workspace, service string) error
}

// LoadPolicyFromSettings reads the resolved `{settings}` file (with optional `grants`
// block) and constructs a validated Policy.
func LoadPolicyFromSettings(settingsPath string, overrides PolicyOverrides) (Policy, error) {
	settings, grants, err := loopholegrant.Read(settingsPath)
	if err != nil {
		return Policy{}, err
	}

	rawURL, _ := settings[loopholedecl.SettingKeyHTTPProxyURL].(string)
	upstreamURL, err := ValidateUpstreamURL(rawURL)
	if err != nil {
		return Policy{}, err
	}

	tokenFile, _ := settings[loopholedecl.SettingKeyHTTPProxyTokenFile].(string)
	authService, _ := settings[loopholedecl.SettingKeyHTTPProxyAuthService].(string)
	if tokenFile != "" && authService != "" {
		return Policy{}, errors.New("token_file and auth_service are mutually exclusive")
	}
	if authService != "" {
		if !isValidAuthServiceName(authService) {
			return Policy{}, fmt.Errorf("auth_service %q is not a valid [auth_services.<name>] identifier", authService)
		}
	} else if err := ValidateTokenFilePath(tokenFile); err != nil {
		return Policy{}, err
	}

	var allowedRoutes []string
	var allowedRoutesSet bool
	if rawRoutes, ok := settings[loopholedecl.SettingKeyHTTPProxyAllowedRoutes]; ok && rawRoutes != nil {
		list, err := decodeStringSlice(rawRoutes)
		if err != nil {
			return Policy{}, fmt.Errorf("%s: %w", loopholedecl.SettingKeyHTTPProxyAllowedRoutes, err)
		}
		if len(list) > 0 {
			if err := ValidateRoutePatterns(list); err != nil {
				return Policy{}, fmt.Errorf("%s: %w", loopholedecl.SettingKeyHTTPProxyAllowedRoutes, err)
			}
			allowedRoutes = list
			allowedRoutesSet = true
		}
	}

	var allowedMethods []string
	var allowedMethodsSet bool
	if rawMethods, ok := settings[loopholedecl.SettingKeyHTTPProxyAllowedMethods]; ok && rawMethods != nil {
		list, err := decodeStringSlice(rawMethods)
		if err != nil {
			return Policy{}, fmt.Errorf("%s: %w", loopholedecl.SettingKeyHTTPProxyAllowedMethods, err)
		}
		if len(list) > 0 {
			norm, err := ValidateHTTPMethods(list)
			if err != nil {
				return Policy{}, fmt.Errorf("%s: %w", loopholedecl.SettingKeyHTTPProxyAllowedMethods, err)
			}
			allowedMethods = norm
			allowedMethodsSet = true
		}
	}

	actor := overrides.Actor
	if actor == "" {
		actor = defaultActor()
	}
	workspace := overrides.Workspace
	if workspace == "" && grants != nil {
		workspace = grants.Workspace
	}
	if workspace == "" {
		if wd, err := os.Getwd(); err == nil {
			workspace = wd
		}
	}

	return Policy{
		UpstreamURL:          upstreamURL,
		TokenFile:            tokenFile,
		AuthService:          authService,
		ServiceTokenProvider: overrides.ServiceTokenProvider,
		GrantedAuthServices:  overrides.GrantedAuthServices,
		LiveAuthServiceGrant: overrides.LiveAuthServiceGrant,
		AllowedRoutes:        allowedRoutes,
		AllowedRoutesSet:     allowedRoutesSet,
		AllowedMethods:       allowedMethods,
		AllowedMethodsSet:    allowedMethodsSet,
		StripHeaders:         overrides.StripHeaders,
		InjectHeaders:        overrides.InjectHeaders,
		Actor:                actor,
		Workspace:            workspace,
		Grants:               grants,
		Transport:            overrides.Transport,
	}, nil
}

func isValidAuthServiceName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			continue
		}
		if i > 0 && (c == '_' || c == '-') {
			continue
		}
		return false
	}
	return true
}

func decodeStringSlice(v any) ([]string, error) {
	switch s := v.(type) {
	case []string:
		return s, nil
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			str, ok := item.(string)
			if !ok {
				return nil, errors.New("expected a list of strings")
			}
			out = append(out, str)
		}
		return out, nil
	default:
		return nil, errors.New("expected a list of strings")
	}
}

func defaultActor() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	return "host"
}

// ServeUnix binds socketPath behind svcendpoint's connection preamble and serves the
// HTTP/SSE reverse proxy until stop is closed.
func ServeUnix(socketPath string, policy Policy, stop <-chan struct{}) error {
	ln, err := bindUnixSocket(socketPath)
	if err != nil {
		return err
	}
	return ServeListener(ln, policy, stop)
}

// ServeListener serves the HTTP/SSE reverse proxy over ln (expecting svcendpoint's
// connection preamble on each accepted connection) until stop is closed.
func ServeListener(ln net.Listener, policy Policy, stop <-chan struct{}) error {
	proxy := NewProxy(policy)
	srv := &http.Server{
		Handler:           proxy,
		ReadHeaderTimeout: 30 * time.Second,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			if pc, ok := c.(*preambleConn); ok {
				return WithConnectionIdentityProvider(ctx, pc.identity)
			}
			return ctx
		},
	}

	var stopOnce sync.Once
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-stop
		stopOnce.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = srv.Shutdown(ctx)
			_ = srv.Close()
		})
	}()

	err := srv.Serve(&preambleListener{Listener: ln})
	select {
	case <-stop:
		<-shutdownDone
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return nil
	default:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

type preambleListener struct {
	net.Listener
}

func (l *preambleListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &preambleConn{Conn: c}, nil
}

type preambleConn struct {
	net.Conn
	once     sync.Once
	err      error
	preamble atomic.Pointer[svcendpoint.Preamble]
}

func (c *preambleConn) Read(p []byte) (int, error) {
	c.once.Do(func() {
		pre, err := svcendpoint.ReadPreamble(c.Conn)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				c.err = io.EOF
			} else {
				c.err = err
			}
			return
		}
		c.preamble.Store(&pre)
	})
	if c.err != nil {
		return 0, c.err
	}
	return c.Conn.Read(p)
}

func (c *preambleConn) identity() ConnectionIdentity {
	if p := c.preamble.Load(); p != nil {
		return ConnectionIdentity{JailID: p.JailID, Service: p.Service}
	}
	return ConnectionIdentity{}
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
	hostservice.MarkStartupTraceReady()
	return ln, nil
}

func stagingSocketPath(socketPath string) string {
	dir, base := filepath.Split(socketPath)
	if len(base) < 2 {
		return socketPath
	}
	b := make([]byte, (len(base)+1)/2)
	if _, err := rand.Read(b); err == nil {
		candidate := filepath.Join(dir, "."+hex.EncodeToString(b)[:len(base)-1])
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return socketPath
}
