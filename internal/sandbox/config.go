package sandbox

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	stageEnv = "_YOLO_SANDBOX_STAGE"
	cfgEnv   = "_YOLO_SANDBOX_CFG"
)

// BindMount maps a host/outer path Src into the sandbox at absolute path Dst.
type BindMount struct {
	Src string `json:"src"`
	Dst string `json:"dst"`
}

// Config configures an isolated empty-directory sub-sandbox.
type Config struct {
	Workdir        string      `json:"workdir"`
	RO             []BindMount `json:"ro,omitempty"`
	RW             []BindMount `json:"rw,omitempty"`
	HomeMode       string      `json:"home_mode"`
	NetMode        string      `json:"net_mode"`
	EnvKeep        []string    `json:"env_keep,omitempty"`
	EnvClear       bool        `json:"env_clear,omitempty"`
	TranscriptsDir string      `json:"transcripts_dir,omitempty"`
	// RunDir is the resolved per-run durable directory created by Run for agent
	// session transcripts in non-inherit home modes.
	RunDir  string   `json:"run_dir,omitempty"`
	Command []string `json:"command"`
}

// RunMetadata records workspace attribution and lineage alongside persisted
// sandbox agent transcripts (sandbox-meta.json).
type RunMetadata struct {
	SchemaVersion int      `json:"schema_version"`
	RunID         string   `json:"run_id"`
	StartedAt     string   `json:"started_at"`
	Workdir       string   `json:"workdir"`
	OuterCWD      string   `json:"outer_cwd,omitempty"`
	HomeMode      string   `json:"home_mode"`
	Command       []string `json:"command"`
	SessionDirs   []string `json:"session_dirs"`
}

// AgentSessionRelPaths returns relative paths under $HOME where coding agents
// write durable session transcripts and usage logs. Each path is bind-mounted
// read-write from a per-run durable directory in non-inherit home modes so
// transcripts survive sandbox teardown and SIGKILL without breaking blind-trial
// isolation between runs.
func AgentSessionRelPaths() []string {
	return []string{
		filepath.Join(".pi", "agent", "sessions"),
		filepath.Join(".claude", "projects"),
		filepath.Join(".codex", "sessions"),
		filepath.Join(".gemini", "tmp"),
		filepath.Join(".gemini", "antigravity-cli", "brain"),
	}
}

// DefaultTranscriptsRoot returns the default durable host directory under which
// per-run sandbox agent transcripts are persisted. Inside a yolo jail it uses
// $YOLO_DURABLE_DIR/sandbox-sessions (host-mounted and persistent across
// container restarts); outside a jail it uses paths.GlobalStorage()/sandbox-sessions.
func DefaultTranscriptsRoot() string {
	if durable := strings.TrimSpace(os.Getenv("YOLO_DURABLE_DIR")); durable != "" {
		return filepath.Join(durable, "sandbox-sessions")
	}
	return filepath.Join(paths.GlobalStorage(), "sandbox-sessions")
}

// IsChild reports whether the current process is the stage-2 namespace child.
func IsChild() bool {
	return os.Getenv(stageEnv) == "child"
}

// ParseBindSpec parses a SRC:DST bind-mount specification.
func ParseBindSpec(raw string) (BindMount, error) {
	src, dst, ok := strings.Cut(raw, ":")
	if !ok || src == "" || dst == "" {
		return BindMount{}, fmt.Errorf("bind spec %q must be SRC:DST with non-empty source and destination", raw)
	}
	if !strings.HasPrefix(dst, "/") {
		return BindMount{}, fmt.Errorf("bind destination %q must be an absolute path", dst)
	}
	cleaned := path.Clean(dst)
	if cleaned == "/" {
		return BindMount{}, fmt.Errorf("bind destination cannot be /")
	}
	for _, seg := range strings.Split(strings.TrimPrefix(dst, "/"), "/") {
		if seg == ".." {
			return BindMount{}, fmt.Errorf("bind destination %q cannot contain '..'", dst)
		}
	}
	return BindMount{Src: src, Dst: cleaned}, nil
}

// Validate checks and normalizes defaults in Config.
func (c *Config) Validate() error {
	if c.Workdir == "" {
		return fmt.Errorf("--workdir is required")
	}
	if c.HomeMode == "" {
		c.HomeMode = "auth-only"
	}
	switch c.HomeMode {
	case "empty", "auth-only", "inherit":
	default:
		return fmt.Errorf("invalid --home-mode %q (expected empty, auth-only, or inherit)", c.HomeMode)
	}
	if c.NetMode == "" {
		c.NetMode = "inherit"
	}
	switch c.NetMode {
	case "inherit", "none":
	default:
		return fmt.Errorf("invalid --net %q (expected inherit or none)", c.NetMode)
	}
	if len(c.Command) == 0 {
		return fmt.Errorf("command is required")
	}
	for _, m := range c.RO {
		if _, err := os.Stat(m.Src); err != nil {
			return fmt.Errorf("--ro source %q: %w", m.Src, err)
		}
	}
	for _, m := range c.RW {
		if _, err := os.Stat(m.Src); err != nil {
			return fmt.Errorf("--rw source %q: %w", m.Src, err)
		}
	}
	return nil
}

var defaultScrubPrefixes = []string{
	"YOLO_",
	"FLAPBOARD_",
	"GIT_BROKER_",
	"GH_BROKER_",
	"_YOLO_SANDBOX_",
}

var envClearAllow = map[string]bool{
	"PATH":                true,
	"TERM":                true,
	"LANG":                true,
	"LC_ALL":              true,
	"USER":                true,
	"SSL_CERT_FILE":       true,
	"NODE_EXTRA_CA_CERTS": true,
}

// BuildEnv constructs the sandboxed process environment from outer.
func BuildEnv(outer []string, home string, cfg Config) []string {
	keep := make(map[string]bool, len(cfg.EnvKeep))
	for _, k := range cfg.EnvKeep {
		keep[k] = true
	}
	out := make([]string, 0, len(outer)+3)
	for _, kv := range outer {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if k == "HOME" || k == "PWD" || k == "YOLO_SANDBOX" || strings.HasPrefix(k, "_YOLO_SANDBOX_") {
			continue
		}
		if cfg.EnvClear {
			if !envClearAllow[k] && !keep[k] {
				continue
			}
			out = append(out, kv)
			continue
		}
		scrubbed := false
		if !keep[k] {
			for _, prefix := range defaultScrubPrefixes {
				if strings.HasPrefix(k, prefix) {
					scrubbed = true
					break
				}
			}
		}
		if !scrubbed {
			out = append(out, kv)
		}
	}
	out = append(out, "HOME="+home, "PWD=/workspace", "YOLO_SANDBOX=1")
	return out
}

// AuthHomeRelPaths returns relative paths under $HOME bound read-only in auth-only mode.
func AuthHomeRelPaths() []string {
	return []string{
		filepath.Join(".local", "bin"),
		filepath.Join(".local", "lib", "yolo-programs"),
		filepath.Join(".yolo", "bin"),
		filepath.Join(".gemini", "antigravity-cli", "bin"),
		".npm-global",
		".yolo-ca-bundle.crt",
		".gemini-shared-credentials",
		".pi-shared-credentials",
		".muse-shared-credentials",
		filepath.Join(".gemini", "google_accounts.json"),
		filepath.Join(".gemini", "oauth_creds.json"),
		filepath.Join(".gemini", "settings.json"),
		filepath.Join(".gemini", "antigravity-cli", "antigravity-oauth-token"),
		filepath.Join(".gemini", "antigravity-cli", "settings.json"),
		filepath.Join(".pi", "agent", "auth.json"),
		filepath.Join(".pi", "agent", "models.json"),
		filepath.Join(".pi", "agent", "settings.json"),
		filepath.Join(".claude", ".credentials.json"),
		".claude.json",
		filepath.Join(".codex", "auth.json"),
	}
}
