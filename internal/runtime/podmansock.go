package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"
)

// DefaultPodmanSocketPath returns the default Linux rootless Podman user socket
// path ($XDG_RUNTIME_DIR/podman/podman.sock) when running on Linux and no
// explicit CONTAINER_HOST or CONTAINER_CONNECTION override is set. Returns ""
// otherwise.
func DefaultPodmanSocketPath(getenv func(string) string) string {
	if goruntime.GOOS != "linux" {
		return ""
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	if strings.TrimSpace(getenv("CONTAINER_HOST")) != "" ||
		strings.TrimSpace(getenv("CONTAINER_CONNECTION")) != "" {
		return ""
	}
	xdg := strings.TrimSpace(getenv("XDG_RUNTIME_DIR"))
	if xdg == "" {
		return ""
	}
	return filepath.Join(xdg, "podman", "podman.sock")
}

// PodmanSocketClient queries Podman's libpod HTTP API over a local Unix socket
// for read-only inspection (ping, info, container inspect), avoiding the ~0.8-1.2s
// per-call CLI startup overhead on busy hosts.
type PodmanSocketClient struct {
	socketPath string
	httpClient *http.Client
}

// NewPodmanSocketClient constructs a client bound to socketPath.
func NewPodmanSocketClient(socketPath string) *PodmanSocketClient {
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socketPath)
		},
	}
	return &PodmanSocketClient{
		socketPath: socketPath,
		httpClient: &http.Client{Transport: tr},
	}
}

// SocketPath returns the Unix socket path the client dials.
func (c *PodmanSocketClient) SocketPath() string {
	return c.socketPath
}

func (c *PodmanSocketClient) get(ctx context.Context, path string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://d"+path, nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, attemptOutputCap))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}

// Ping checks whether the Podman service socket responds on /_ping.
func (c *PodmanSocketClient) Ping(ctx context.Context) error {
	status, body, err := c.get(ctx, "/_ping")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("podman socket /_ping returned HTTP %d: %s", status, strings.TrimSpace(string(body)))
	}
	return nil
}

const libpodAPIPrefix = "/v5.0.0/libpod"

// InfoJSON queries /v5.0.0/libpod/info and returns the raw JSON object body compatible
// with `podman info --format json`.
func (c *PodmanSocketClient) InfoJSON(ctx context.Context) (string, error) {
	status, body, err := c.get(ctx, libpodAPIPrefix+"/info")
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("podman socket /libpod/info returned HTTP %d: %s", status, strings.TrimSpace(string(body)))
	}
	s := string(body)
	if !isJSONObject(s) {
		return "", errors.New("podman socket /libpod/info did not return a JSON object")
	}
	return s, nil
}

// PodmanContainerInspect holds the read-only fields extracted from
// `/libpod/containers/<name>/json`.
type PodmanContainerInspect struct {
	Exists      bool
	ID          string
	Running     bool
	EnvLines    []string
	EnvKnown    bool
	MountsJSON  string
	MountsKnown bool
}

// isLibpodContainerNotFound checks Podman's structured JSON ErrorModel 404
// response so a router/prefix 404 ("404 page not found") is never misread as
// "container does not exist".
func isLibpodContainerNotFound(body []byte) bool {
	var apiErr struct {
		Cause    string `json:"cause"`
		Message  string `json:"message"`
		Response int    `json:"response"`
	}
	if err := json.Unmarshal(body, &apiErr); err != nil {
		return false
	}
	if apiErr.Response != http.StatusNotFound {
		return false
	}
	text := strings.ToLower(apiErr.Cause + " " + apiErr.Message)
	return strings.Contains(text, "no such container") ||
		strings.Contains(text, "no such object") ||
		strings.Contains(text, "not found")
}

// InspectContainer queries `/v5.0.0/libpod/containers/<cname>/json`. A structured
// libpod 404 returns Exists=false with nil error. Any transport, prefix-404, or
// schema error returns a non-nil error so callers fall back to the podman CLI.
func (c *PodmanSocketClient) InspectContainer(ctx context.Context, cname string) (PodmanContainerInspect, error) {
	status, body, err := c.get(ctx, libpodAPIPrefix+"/containers/"+url.PathEscape(cname)+"/json")
	if err != nil {
		return PodmanContainerInspect{}, err
	}
	if status == http.StatusNotFound {
		if isLibpodContainerNotFound(body) {
			return PodmanContainerInspect{Exists: false}, nil
		}
		return PodmanContainerInspect{}, fmt.Errorf("podman socket inspect returned unexpected 404: %s", strings.TrimSpace(string(body)))
	}
	if status != http.StatusOK {
		return PodmanContainerInspect{}, fmt.Errorf("podman socket inspect returned HTTP %d: %s", status, strings.TrimSpace(string(body)))
	}
	var raw struct {
		ID    string `json:"Id"`
		State *struct {
			Running *bool `json:"Running"`
		} `json:"State"`
		Config *struct {
			Env json.RawMessage `json:"Env"`
		} `json:"Config"`
		Mounts json.RawMessage `json:"Mounts"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return PodmanContainerInspect{}, fmt.Errorf("podman socket inspect decode: %w", err)
	}
	if raw.State == nil || raw.State.Running == nil {
		return PodmanContainerInspect{}, errors.New("podman socket inspect missing State.Running")
	}
	out := PodmanContainerInspect{
		Exists:  true,
		ID:      raw.ID,
		Running: *raw.State.Running,
	}
	if raw.Config != nil && len(raw.Config.Env) > 0 {
		out.EnvLines, out.EnvKnown = InspectEnvironmentFromJSON(raw.Config.Env)
	}
	var mounts []json.RawMessage
	if len(raw.Mounts) > 0 && json.Unmarshal(raw.Mounts, &mounts) == nil && mounts != nil {
		out.MountsJSON = string(raw.Mounts)
		out.MountsKnown = true
	}
	return out, nil
}

// RunningContainerID returns the container's ID if it exists and is running,
// "" if it does not exist or is stopped, or an error if the socket failed.
func (c *PodmanSocketClient) RunningContainerID(ctx context.Context, cname string) (string, error) {
	ins, err := c.InspectContainer(ctx, cname)
	if err != nil {
		return "", err
	}
	if ins.Exists && ins.Running {
		return ins.ID, nil
	}
	return "", nil
}
