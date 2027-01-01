// Package telemetryd implements the host-side daemon for the `telemetry`
// loophole (YOLO-JAIL-26, Scope A — Self-Profiling Only).
//
// Security invariant: the caller's cgroup identity (container name, cgroup v2
// relative path, and cgroup_id) is derived strictly from the host-private
// `--launch-input` file written by yolo at launch and host-side container
// inspection. Any cgroup/container targeting field in a jail request is
// explicitly rejected.
package telemetryd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup"
)

const (
	LoopholeName = "telemetry"
	ClientBin    = "yolo-telemetry"
	GrantSelf    = "self"
	AccessLine   = "read this jail's own cgroup telemetry and run bounded self-profiles"

	LaunchInputVersion = "yolo.telemetry-cgroup/1"

	ProtocolMetrics = "hurld/v1"
	ProtocolProbe   = "hurld-deep-probe/v1"

	DefaultProbeDurationMS = 3000
	MaxProbeDurationMS     = 10000
	DefaultProbeFreq       = 499
	MaxProbeFreq           = 499
	DefaultProbeTop        = 15
	MaxProbeTop            = 15

	DefaultMetricsTail = 20
	MaxMetricsTail     = 500

	exitUsage        = 2
	exitNoGrant      = loopholegrant.RefusedExit // 64
	exitUnavailable  = 127
	exitDaemonFailed = 1
)

// LaunchInput is the host-private JSON file written by yolo's core
// `telemetry-cgroup` launch-input producer and passed via `--launch-input`.
type LaunchInput struct {
	Version   string `json:"version"`
	Container string `json:"container"`
	Runtime   string `json:"runtime"`
}

// ReadLaunchInput reads and validates the host-private launch-input file.
func ReadLaunchInput(path string) (LaunchInput, error) {
	if path == "" {
		return LaunchInput{}, errors.New("telemetry: --launch-input is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return LaunchInput{}, fmt.Errorf("telemetry: cannot read launch input: %w", err)
	}
	var li LaunchInput
	if err := json.Unmarshal(data, &li); err != nil {
		return LaunchInput{}, fmt.Errorf("telemetry: invalid launch input JSON: %w", err)
	}
	if li.Version != LaunchInputVersion {
		return LaunchInput{}, fmt.Errorf("telemetry: unsupported launch input version %q", li.Version)
	}
	if li.Container == "" || li.Runtime == "" {
		return LaunchInput{}, errors.New("telemetry: launch input missing container or runtime")
	}
	return li, nil
}

// CallerIdentity is the host-resolved cgroup identity of the calling jail.
type CallerIdentity struct {
	ContainerName string `json:"container"`
	CgroupRelPath string `json:"cgroup_path"`
	CgroupFSPath  string `json:"-"`
	CgroupID      uint64 `json:"cgroup_id,omitempty"`
}

// CgroupResolver resolves the caller container's host-side cgroup identity.
type CgroupResolver func(LaunchInput) (CallerIdentity, error)

// ProbeRequest is the bounded Stage 2 probe parameters.
type ProbeRequest struct {
	CgroupRelPath string
	DurationMS    int
	Freq          int
	Top           int
}

// ProbeRunner executes Stage 2 (`hurld-deep-probe/v1`) and returns raw JSON output.
type ProbeRunner func(ctx context.Context, scriptPath string, req ProbeRequest) ([]byte, error)

// Config configures the telemetry host daemon handler.
type Config struct {
	SettingsPath    string
	LaunchInputPath string
	MetricsPath     string
	DeepProbeScript string
	YeetBin         string
	Resolver        CgroupResolver
	ProbeRunner     ProbeRunner
}

// DefaultMetricsPath returns ~/.local/state/hurld/metrics.ndjson for the current host user.
func DefaultMetricsPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "state", "hurld", "metrics.ndjson")
}

// DefaultDeepProbeScript returns ~/.local/share/hurld/yeet/deep_probe.js for the current host user.
func DefaultDeepProbeScript() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "share", "hurld", "yeet", "deep_probe.js")
}

func normalizeCgroupRelPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = strings.TrimPrefix(p, "/sys/fs/cgroup")
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return filepath.Clean(p)
}

func checkGrant(settingsPath string) (string, int) {
	if settingsPath == "" {
		return loopholegrant.Refusal{
			Client:   ClientBin,
			Pack:     LoopholeName,
			Access:   AccessLine,
			Kind:     GrantSelf,
			Standing: loopholegrant.NotAllowed,
		}.Text(), exitNoGrant
	}
	_, block, err := loopholegrant.Read(settingsPath)
	if err != nil {
		return ClientBin + ": this launch's grant file cannot be read, so nothing ran.\n" +
			"  The human restarts the jail, which writes it again.\n", exitDaemonFailed
	}
	if block == nil {
		block = &loopholegrant.Block{}
	}
	if block.Kinds[GrantSelf].Standing == loopholegrant.Granted {
		return "", 0
	}
	standing := block.Kinds[GrantSelf].Standing
	if !standing.Valid() {
		standing = loopholegrant.NotAllowed
	}
	pack := block.Pack
	if pack == "" {
		pack = LoopholeName
	}
	access := block.Access
	if access == "" {
		access = AccessLine
	}
	return loopholegrant.Refusal{
		Client:   ClientBin,
		Pack:     pack,
		Access:   access,
		Kind:     GrantSelf,
		Standing: standing,
	}.Text(), exitNoGrant
}

var forbiddenTargetingKeys = []string{
	"cgroup",
	"cgroup_path",
	"cgroup_id",
	"container",
	"container_name",
	"pid",
}

func hasForbiddenTargetingKey(s *hostservice.Session) (string, bool) {
	for _, k := range forbiddenTargetingKeys {
		if _, ok := s.Get(k); ok {
			return k, true
		}
	}
	return "", false
}

func parseOptionalBoundedInt(s *hostservice.Session, key string, def, minVal, maxVal int) (int, error) {
	v, ok := s.Get(key)
	if !ok || v == nil {
		return def, nil
	}
	var n int
	if iv, ok := jsonx.AsInt(v); ok {
		n = int(iv)
	} else {
		switch val := v.(type) {
		case float64:
			if val != float64(int(val)) {
				return 0, fmt.Errorf("%s must be an integer", key)
			}
			n = int(val)
		case int:
			n = val
		case int64:
			n = int(val)
		case json.Number:
			parsed, err := val.Int64()
			if err != nil {
				return 0, fmt.Errorf("%s must be an integer", key)
			}
			n = int(parsed)
		default:
			return 0, fmt.Errorf("%s must be an integer", key)
		}
	}
	if n == 0 {
		return def, nil
	}
	if n < minVal || n > maxVal {
		return 0, fmt.Errorf("%s=%d out of bounds: must be between %d and %d", key, n, minVal, maxVal)
	}
	return n, nil
}

// MatchMetricsRow returns true iff raw is a valid JSON object whose present
// cgroup/container identity fields match caller strictly (fail-closed).
func MatchMetricsRow(raw json.RawMessage, caller CallerIdentity) (bool, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return false, err
	}
	if obj == nil {
		return false, errors.New("not an object")
	}

	matchedAny := false

	if v, ok := obj["cgroup_id"]; ok && v != nil {
		rowID, okID := parseUint64(v)
		if !okID || rowID == 0 || caller.CgroupID == 0 || rowID != caller.CgroupID {
			return false, nil
		}
		matchedAny = true
	}

	for _, key := range []string{"cgroup_path", "cgroup"} {
		if v, ok := obj[key]; ok && v != nil {
			str, okStr := v.(string)
			if !okStr || strings.TrimSpace(str) == "" || caller.CgroupRelPath == "" {
				return false, nil
			}
			if normalizeCgroupRelPath(str) != caller.CgroupRelPath {
				return false, nil
			}
			matchedAny = true
		}
	}

	for _, key := range []string{"container", "container_name"} {
		if v, ok := obj[key]; ok && v != nil {
			str, okStr := v.(string)
			if !okStr || strings.TrimSpace(str) == "" || caller.ContainerName == "" {
				return false, nil
			}
			if str != caller.ContainerName {
				return false, nil
			}
			matchedAny = true
		}
	}

	return matchedAny, nil
}

func parseUint64(v any) (uint64, bool) {
	switch t := v.(type) {
	case json.Number:
		n, err := strconv.ParseUint(t.String(), 10, 64)
		return n, err == nil
	case float64:
		if t < 0 {
			return 0, false
		}
		return uint64(t), true
	case string:
		n, err := strconv.ParseUint(strings.TrimSpace(t), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

// FilterMetricsNDJSON reads a hurld/v1 NDJSON file and returns up to tail
// matching snapshots strictly belonging to caller.
func FilterMetricsNDJSON(path string, caller CallerIdentity, tail int) ([]json.RawMessage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	if tail <= 0 {
		tail = DefaultMetricsTail
	}
	if tail > MaxMetricsTail {
		tail = MaxMetricsTail
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var matches []json.RawMessage
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		raw := json.RawMessage(append([]byte(nil), line...))
		ok, err := MatchMetricsRow(raw, caller)
		if err != nil || !ok {
			continue
		}
		matches = append(matches, raw)
		if len(matches) > tail {
			// Keep bounded tail in memory.
			copy(matches, matches[len(matches)-tail:])
			matches = matches[:tail]
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if matches == nil {
		matches = []json.RawMessage{}
	}
	return matches, nil
}

func defaultProbeRunner(yeetBin string) ProbeRunner {
	return func(ctx context.Context, scriptPath string, req ProbeRequest) ([]byte, error) {
		// Ctrl-C ends the probe and its children too, as the timeout does (GOOD-CITIZEN §4.5).
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		args := []string{
			"run", scriptPath,
			"--",
			"--cgroup-path", req.CgroupRelPath,
			"--duration-ms", strconv.Itoa(req.DurationMS),
			"--freq", strconv.Itoa(req.Freq),
			"--top", strconv.Itoa(req.Top),
		}
		cmd := procgroup.Command(ctx, yeetBin, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg != "" {
				return nil, fmt.Errorf("%w: %s", err, msg)
			}
			return nil, err
		}
		return bytes.TrimSpace(stdout.Bytes()), nil
	}
}

// BuildHandler builds the frameproto handler for `yolo internal daemon telemetry`.
func BuildHandler(cfg Config) hostservice.Handler {
	if cfg.MetricsPath == "" {
		cfg.MetricsPath = DefaultMetricsPath()
	}
	if cfg.DeepProbeScript == "" {
		cfg.DeepProbeScript = DefaultDeepProbeScript()
	}
	if cfg.YeetBin == "" {
		cfg.YeetBin = "yeet"
	}
	if cfg.Resolver == nil {
		cfg.Resolver = resolveContainerCgroupHost
	}
	if cfg.ProbeRunner == nil {
		cfg.ProbeRunner = defaultProbeRunner(cfg.YeetBin)
	}

	var (
		mu       sync.Mutex
		cachedID *CallerIdentity
	)

	resolveIdentity := func() (CallerIdentity, error) {
		mu.Lock()
		defer mu.Unlock()
		if cachedID != nil {
			return *cachedID, nil
		}
		li, err := ReadLaunchInput(cfg.LaunchInputPath)
		if err != nil {
			return CallerIdentity{}, err
		}
		id, err := cfg.Resolver(li)
		if err != nil {
			return CallerIdentity{}, err
		}
		if id.CgroupRelPath == "" && id.CgroupID == 0 && id.ContainerName == "" {
			return CallerIdentity{}, errors.New("telemetry: resolved caller identity is empty")
		}
		cachedID = &id
		return id, nil
	}

	return func(s *hostservice.Session) {
		// 1. Re-read grant file at every request.
		if msg, rc := checkGrant(cfg.SettingsPath); rc != 0 {
			s.Stderr(msg)
			s.Exit(rc)
			return
		}

		// 2. Reject any caller-supplied cgroup/container targeting fields.
		if badKey, found := hasForbiddenTargetingKey(s); found {
			s.Stderr(fmt.Sprintf("%s: caller-supplied %q is forbidden; telemetry scope is bound strictly to this jail's host-resolved cgroup\n", ClientBin, badKey))
			s.Exit(exitUsage)
			return
		}

		// 3. Resolve host-side caller identity (fail-closed).
		caller, err := resolveIdentity()
		if err != nil {
			s.Stderr(fmt.Sprintf("%s: cannot resolve host-side cgroup identity: %v\n", ClientBin, err))
			s.Exit(exitDaemonFailed)
			return
		}

		op := "metrics"
		if v, ok := s.Get("op"); ok && v != nil {
			str, okStr := v.(string)
			if !okStr {
				s.Stderr(ClientBin + ": op must be a string (\"metrics\" or \"probe\")\n")
				s.Exit(exitUsage)
				return
			}
			if str != "" {
				op = str
			}
		}

		switch op {
		case "metrics":
			tail, err := parseOptionalBoundedInt(s, "tail", DefaultMetricsTail, 1, MaxMetricsTail)
			if err != nil {
				s.Stderr(fmt.Sprintf("%s: %v\n", ClientBin, err))
				s.Exit(exitUsage)
				return
			}
			if cfg.MetricsPath == "" {
				s.Stderr(ClientBin + ": hurld metrics stream path is not configured\n")
				s.Exit(exitUnavailable)
				return
			}
			snapshots, err := FilterMetricsNDJSON(cfg.MetricsPath, caller, tail)
			if err != nil {
				if os.IsNotExist(err) {
					s.Stderr(fmt.Sprintf("%s: hurld/v1 metrics stream not found at %s (is hurld installed and running on the host?)\n", ClientBin, cfg.MetricsPath))
					s.Exit(exitUnavailable)
					return
				}
				s.Stderr(fmt.Sprintf("%s: failed to read hurld/v1 metrics: %v\n", ClientBin, err))
				s.Exit(exitDaemonFailed)
				return
			}
			resp := struct {
				Protocol   string            `json:"protocol"`
				Container  string            `json:"container"`
				CgroupPath string            `json:"cgroup_path"`
				CgroupID   uint64            `json:"cgroup_id,omitempty"`
				Snapshots  []json.RawMessage `json:"snapshots"`
			}{
				Protocol:   ProtocolMetrics,
				Container:  caller.ContainerName,
				CgroupPath: caller.CgroupRelPath,
				CgroupID:   caller.CgroupID,
				Snapshots:  snapshots,
			}
			out, err := json.Marshal(resp)
			if err != nil {
				s.Stderr(fmt.Sprintf("%s: failed to encode metrics response: %v\n", ClientBin, err))
				s.Exit(exitDaemonFailed)
				return
			}
			s.Stdout(string(out) + "\n")
			s.Exit(0)

		case "probe":
			durationMS, err := parseOptionalBoundedInt(s, "duration_ms", DefaultProbeDurationMS, 1, MaxProbeDurationMS)
			if err != nil {
				s.Stderr(fmt.Sprintf("%s: %v\n", ClientBin, err))
				s.Exit(exitUsage)
				return
			}
			freq, err := parseOptionalBoundedInt(s, "freq", DefaultProbeFreq, 1, MaxProbeFreq)
			if err != nil {
				s.Stderr(fmt.Sprintf("%s: %v\n", ClientBin, err))
				s.Exit(exitUsage)
				return
			}
			top, err := parseOptionalBoundedInt(s, "top", DefaultProbeTop, 1, MaxProbeTop)
			if err != nil {
				s.Stderr(fmt.Sprintf("%s: %v\n", ClientBin, err))
				s.Exit(exitUsage)
				return
			}
			if caller.CgroupRelPath == "" {
				s.Stderr(ClientBin + ": host-side cgroup path unavailable for deep probe\n")
				s.Exit(exitDaemonFailed)
				return
			}
			yeetPath, err := exec.LookPath(cfg.YeetBin)
			if err != nil {
				s.Stderr(fmt.Sprintf("%s: hurld-deep-probe/v1 unavailable: %q not found on host PATH\n", ClientBin, cfg.YeetBin))
				s.Exit(exitUnavailable)
				return
			}
			if cfg.DeepProbeScript == "" {
				s.Stderr(ClientBin + ": hurld-deep-probe/v1 unavailable: deep_probe.js path not configured\n")
				s.Exit(exitUnavailable)
				return
			}
			if _, err := os.Stat(cfg.DeepProbeScript); err != nil {
				s.Stderr(fmt.Sprintf("%s: hurld-deep-probe/v1 unavailable: %s not found on host\n", ClientBin, cfg.DeepProbeScript))
				s.Exit(exitUnavailable)
				return
			}

			timeout := time.Duration(durationMS)*time.Millisecond + 10*time.Second
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()

			rawOut, err := cfg.ProbeRunner(ctx, cfg.DeepProbeScript, ProbeRequest{
				CgroupRelPath: caller.CgroupRelPath,
				DurationMS:    durationMS,
				Freq:          freq,
				Top:           top,
			})
			if err != nil {
				s.Stderr(fmt.Sprintf("%s: hurld-deep-probe/v1 failed (%s): %v\n", ClientBin, yeetPath, err))
				s.Exit(exitDaemonFailed)
				return
			}

			var probeJSON json.RawMessage
			if json.Valid(rawOut) {
				probeJSON = rawOut
			} else {
				encoded, _ := json.Marshal(string(rawOut))
				probeJSON = encoded
			}
			resp := struct {
				Protocol   string          `json:"protocol"`
				Container  string          `json:"container"`
				CgroupPath string          `json:"cgroup_path"`
				DurationMS int             `json:"duration_ms"`
				Freq       int             `json:"freq"`
				Top        int             `json:"top"`
				Result     json.RawMessage `json:"result"`
			}{
				Protocol:   ProtocolProbe,
				Container:  caller.ContainerName,
				CgroupPath: caller.CgroupRelPath,
				DurationMS: durationMS,
				Freq:       freq,
				Top:        top,
				Result:     probeJSON,
			}
			out, err := json.Marshal(resp)
			if err != nil {
				s.Stderr(fmt.Sprintf("%s: failed to encode probe response: %v\n", ClientBin, err))
				s.Exit(exitDaemonFailed)
				return
			}
			s.Stdout(string(out) + "\n")
			s.Exit(0)

		default:
			s.Stderr(fmt.Sprintf("%s: unknown op %q (want \"metrics\" or \"probe\")\n", ClientBin, op))
			s.Exit(exitUsage)
		}
	}
}
