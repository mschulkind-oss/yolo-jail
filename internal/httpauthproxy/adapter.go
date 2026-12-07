package httpauthproxy

import (
	"context"
	"crypto/subtle"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

const adapterDialTimeout = 5 * time.Second

// EndpointEnv returns the environment variable carrying loophole's published
// loopback-TLS endpoint file (`YOLO_SERVICE_<SLUG>_ENDPOINT`).
func EndpointEnv(loophole string) string {
	slug := paths.ServiceEnvSlug(loophole)
	if slug == "" {
		return ""
	}
	return paths.ServiceEnvVarPrefix + slug + paths.ServiceEnvVarSuffix
}

// CallerTokenEnv returns the environment variable carrying loophole's per-launch
// caller token (`YOLO_SERVICE_<SLUG>_TOKEN`).
func CallerTokenEnv(loophole string) string {
	return paths.ServiceCallerTokenEnv(loophole)
}

// AdapterOptions configures the loopback HTTP/SSE adapter.
type AdapterOptions struct {
	Loophole           string
	Endpoint           string
	RequireCallerToken bool
	CallerToken        string
	DialEndpoint       func(ctx context.Context, endpointPath string) (net.Conn, error)
}

// NewAdapterHandler returns an http.Handler that optionally enforces a per-launch
// caller token and forwards HTTP and SSE requests over the authenticated svcendpoint
// front to the host-side http-auth-proxy daemon.
func NewAdapterHandler(opts AdapterOptions) http.Handler {
	dial := opts.DialEndpoint
	if dial == nil {
		dial = func(_ context.Context, endpointPath string) (net.Conn, error) {
			return svcendpoint.Dial(endpointPath, adapterDialTimeout)
		}
	}

	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dial(ctx, opts.Endpoint)
		},
		DisableCompression: true,
	}

	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: "http", Host: "http-auth-proxy.local"})
			pr.Out.Host = pr.In.Host
			if opts.RequireCallerToken {
				pr.Out.Header.Del("Authorization")
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
			if r.Context().Err() != nil {
				return
			}
			http.Error(w, "http-auth-proxy: host service unavailable", http.StatusBadGateway)
		},
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if opts.RequireCallerToken {
			if reason := checkCallerToken(r, opts.CallerToken); reason != "" {
				http.Error(w, "http-auth-proxy: "+reason+" caller token", http.StatusUnauthorized)
				return
			}
		}
		if opts.Endpoint == "" {
			http.Error(w, "http-auth-proxy: host service endpoint is not configured", http.StatusServiceUnavailable)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

func checkCallerToken(r *http.Request, callerToken string) string {
	values := r.Header.Values("Authorization")
	if len(values) == 0 {
		return "missing"
	}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if scheme, rest, ok := strings.Cut(v, " "); ok && strings.EqualFold(scheme, "Bearer") {
			v = strings.TrimSpace(rest)
		}
		if callerToken != "" && subtle.ConstantTimeCompare([]byte(v), []byte(callerToken)) == 1 {
			return ""
		}
	}
	return "invalid"
}

// ServeAdapter serves NewAdapterHandler(opts) on ln until stop is closed (or ln is
// closed). WriteTimeout is intentionally 0 so SSE streams stay open.
func ServeAdapter(ln net.Listener, opts AdapterOptions, stop <-chan struct{}) error {
	if opts.RequireCallerToken && !svcendpoint.IsToken(opts.CallerToken) {
		return errors.New("refusing to serve http-auth-proxy adapter without a valid caller token")
	}
	srv := &http.Server{
		Handler:           NewAdapterHandler(opts),
		ReadHeaderTimeout: 30 * time.Second,
	}
	if stop != nil {
		var once sync.Once
		done := make(chan struct{})
		go func() {
			defer close(done)
			<-stop
			once.Do(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = srv.Shutdown(ctx)
				_ = srv.Close()
			})
		}()
		err := srv.Serve(ln)
		select {
		case <-stop:
			<-done
			return nil
		default:
			if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
	}
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func callerTokenLookup(loophole string, getenv func(string) string) func(string) string {
	tokenVar := CallerTokenEnv(loophole)
	return func(key string) string {
		if v := getenv(key); v != "" || key != tokenVar {
			return v
		}
		home := getenv("HOME")
		if home == "" {
			return ""
		}
		return readScopedCallerToken(home, tokenVar)
	}
}

func readScopedCallerToken(home, tokenVar string) string {
	data, err := os.ReadFile(filepath.Join(home, ".config", "yolo-user-env.sh"))
	if err != nil {
		return ""
	}
	inChannel := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "# --- yolo channel ---" {
			inChannel = true
			continue
		}
		if !inChannel {
			continue
		}
		rest, ok := strings.CutPrefix(line, "# yolo-scoped-caller-token: ")
		if !ok {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimSpace(rest), "=")
		if ok && k == tokenVar && svcendpoint.IsToken(v) {
			return v
		}
	}
	return ""
}

func callerTokenFrom(loophole string, getenv func(string) string) (string, string) {
	tokenVar := CallerTokenEnv(loophole)
	tok := getenv(tokenVar)
	if tok == "" {
		return "", "this launch handed the adapter no caller token ($" + tokenVar + " is unset)"
	}
	if !svcendpoint.IsToken(tok) {
		return "", "$" + tokenVar + " is not a valid caller token"
	}
	return tok, ""
}

var idleUntilStopped = func() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	<-ctx.Done()
}

// JailMain is the jail-side `yolo-jaild http-auth-proxy` entry point.
func JailMain(args []string) int {
	fs := flag.NewFlagSet("yolo-jaild-http-auth-proxy", flag.ContinueOnError)
	listen := fs.String("listen", "", "loopback address to listen on")
	loophole := fs.String("loophole", "", "loophole name")
	endpoint := fs.String("endpoint", "", "override host service endpoint file path")
	callerTokenFlag := fs.Bool("caller-token", false, "require per-launch caller token on requests")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *listen == "" || *loophole == "" || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "yolo-jaild http-auth-proxy: --listen and --loophole are required")
		return 2
	}

	var callerToken string
	if *callerTokenFlag {
		var why string
		callerToken, why = callerTokenFrom(*loophole, callerTokenLookup(*loophole, os.Getenv))
		if why != "" {
			fmt.Fprintf(os.Stderr, "yolo-jaild http-auth-proxy (%s): idling: %s\n", *loophole, why)
			idleUntilStopped()
			return 0
		}
	}

	ep := *endpoint
	if ep == "" {
		ep = os.Getenv(EndpointEnv(*loophole))
	}

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintf(os.Stderr, "yolo-jaild http-auth-proxy (%s): %v\n", *loophole, err)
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

	err = ServeAdapter(ln, AdapterOptions{
		Loophole:           *loophole,
		Endpoint:           ep,
		RequireCallerToken: *callerTokenFlag,
		CallerToken:        callerToken,
	}, stop)
	if err != nil {
		fmt.Fprintf(os.Stderr, "yolo-jaild http-auth-proxy (%s): %v\n", *loophole, err)
		return 1
	}
	return 0
}

// ParseDoorwayArgs parses `yolo internal daemon http-auth-proxy-adapter` flags.
func ParseDoorwayArgs(args []string) (listen, loophole, endpoint string, rc int) {
	fs := flag.NewFlagSet("http-auth-proxy-adapter", flag.ContinueOnError)
	listenFlag := fs.String("listen", "", "the loopback address the launch picked")
	loopholeFlag := fs.String("loophole", "", "loophole name")
	endpointFlag := fs.String("endpoint", "", "override host service endpoint file path")
	_ = fs.Bool("caller-token", true, "require per-launch caller token on requests")
	if err := fs.Parse(args); err != nil {
		return "", "", "", 2
	}
	if *loopholeFlag == "" || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "http-auth-proxy-adapter: --loophole is required")
		return "", "", "", 2
	}
	return *listenFlag, *loopholeFlag, *endpointFlag, 0
}

// DoorwayPrepare returns a launchservice.Prepare function for the macOS/shared-loopback
// http-auth-proxy-adapter doorway.
func DoorwayPrepare(loophole, endpointOverride string) func(func(string) string) (func(net.Listener) error, error) {
	return func(getenv func(string) string) (func(net.Listener) error, error) {
		token, why := callerTokenFrom(loophole, getenv)
		if why != "" {
			return nil, errors.New(why)
		}
		ep := endpointOverride
		if ep == "" {
			ep = getenv(EndpointEnv(loophole))
		}
		opts := AdapterOptions{
			Loophole:           loophole,
			Endpoint:           ep,
			RequireCallerToken: true,
			CallerToken:        token,
		}
		return func(ln net.Listener) error {
			return ServeAdapter(ln, opts, nil)
		}, nil
	}
}
