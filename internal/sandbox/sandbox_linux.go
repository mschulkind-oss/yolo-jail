//go:build linux

package sandbox

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	prSetNoNewPrivs = 38
	rootEnv         = "_YOLO_SANDBOX_ROOT"
)

// Run executes cfg inside an isolated Linux user+mount namespace and returns the child exit code.
func Run(cfg Config) (int, error) {
	if err := cfg.Validate(); err != nil {
		return 1, err
	}
	if err := os.MkdirAll(cfg.Workdir, 0o755); err != nil {
		return 1, fmt.Errorf("create workdir %q: %w", cfg.Workdir, err)
	}
	absWorkdir, err := filepath.EvalSymlinks(cfg.Workdir)
	if err != nil {
		return 1, fmt.Errorf("resolve workdir %q: %w", cfg.Workdir, err)
	}
	cfg.Workdir = absWorkdir

	resolveMounts := func(list []BindMount) ([]BindMount, error) {
		out := make([]BindMount, len(list))
		for i, m := range list {
			resolved, err := filepath.EvalSymlinks(m.Src)
			if err != nil {
				return nil, fmt.Errorf("resolve mount source %q: %w", m.Src, err)
			}
			out[i] = BindMount{Src: resolved, Dst: m.Dst}
		}
		return out, nil
	}
	if cfg.RO, err = resolveMounts(cfg.RO); err != nil {
		return 1, err
	}
	if cfg.RW, err = resolveMounts(cfg.RW); err != nil {
		return 1, err
	}

	var runDir string
	if cfg.HomeMode != "inherit" {
		runDir, err = prepareTranscriptRunDir(cfg)
		if err != nil {
			return 1, fmt.Errorf("prepare sandbox transcripts dir: %w", err)
		}
		cfg.RunDir = runDir
	}

	rawCfg, err := json.Marshal(cfg)
	if err != nil {
		return 1, fmt.Errorf("encode sandbox config: %w", err)
	}

	newRoot, err := paths.MkdirTemp("yolo-sandbox-root-")
	if err != nil {
		return 1, fmt.Errorf("create staging root: %w", err)
	}
	// The child mounts tmpfs over this directory in its private namespace.
	// Only the parent can remove the underlying empty directory after pivot_root
	// and exec (or a setup failure or signal) have ended the child process.
	defer os.Remove(newRoot)

	cloneFlags := uintptr(syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS)
	if cfg.NetMode == "none" {
		cloneFlags |= syscall.CLONE_NEWNET
	}

	cmd := exec.Command("/proc/self/exe")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(), stageEnv+"=child", cfgEnv+"="+string(rawCfg), rootEnv+"="+newRoot)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: cloneFlags,
		UidMappings: []syscall.SysProcIDMap{
			{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1},
		},
		GidMappings: []syscall.SysProcIDMap{
			{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1},
		},
		GidMappingsEnableSetgroups: false,
	}

	err = cmd.Run()
	if runDir != "" {
		pruneEmptyTranscriptRunDir(runDir)
	}
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 1, fmt.Errorf("sandbox namespace launch failed (user+mount namespaces required): %w", err)
}

// RunChild sets up the isolated rootfs via pivot_root and execs the target command.
func RunChild() error {
	raw := os.Getenv(cfgEnv)
	if raw == "" {
		return errors.New("missing sandbox config in child")
	}
	var cfg Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return fmt.Errorf("decode sandbox config: %w", err)
	}

	newRoot := os.Getenv(rootEnv)
	if newRoot == "" {
		return errors.New("missing sandbox staging root in child")
	}

	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make / private: %w", err)
	}
	if err := syscall.Mount("tmpfs", newRoot, "tmpfs", 0, "mode=0755"); err != nil {
		return fmt.Errorf("mount tmpfs root: %w", err)
	}

	// System trees bound into the sandbox so installed toolchains, certs, and binaries work.
	for _, sysDir := range []string{"/nix", "/usr", "/bin", "/sbin", "/lib", "/lib64", "/etc", "/opt/yolo-jail", "/mise", "/run/yolo/packages"} {
		if _, err := os.Stat(sysDir); err != nil {
			continue
		}
		dst := filepath.Join(newRoot, strings.TrimPrefix(sysDir, "/"))
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", dst, err)
		}
		if err := syscall.Mount(sysDir, dst, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
			return fmt.Errorf("bind %s: %w", sysDir, err)
		}
		// Best-effort read-only remount on top-level system mount (ignore EPERM on submounts).
		_ = remountReadOnly(dst)
	}
	for _, devProc := range []string{"/dev", "/proc", "/sys"} {
		if _, err := os.Stat(devProc); err != nil {
			continue
		}
		dst := filepath.Join(newRoot, strings.TrimPrefix(devProc, "/"))
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", dst, err)
		}
		if err := syscall.Mount(devProc, dst, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
			return fmt.Errorf("bind %s: %w", devProc, err)
		}
		if devProc == "/sys" {
			_ = remountReadOnly(dst)
		}
	}

	// Mount trial workdir at /workspace.
	wsDst := filepath.Join(newRoot, "workspace")
	if err := os.MkdirAll(wsDst, 0o755); err != nil {
		return err
	}
	if err := syscall.Mount(cfg.Workdir, wsDst, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
		return fmt.Errorf("bind workdir %s: %w", cfg.Workdir, err)
	}

	for _, m := range cfg.RO {
		if err := bindPath(m.Src, filepath.Join(newRoot, strings.TrimPrefix(m.Dst, "/")), true); err != nil {
			return fmt.Errorf("mount --ro %s:%s: %w", m.Src, m.Dst, err)
		}
	}
	for _, m := range cfg.RW {
		if err := bindPath(m.Src, filepath.Join(newRoot, strings.TrimPrefix(m.Dst, "/")), false); err != nil {
			return fmt.Errorf("mount --rw %s:%s: %w", m.Src, m.Dst, err)
		}
	}

	// Fresh /tmp.
	tmpDst := filepath.Join(newRoot, "tmp")
	if err := os.MkdirAll(tmpDst, 0o1777); err != nil {
		return err
	}
	_ = os.Chmod(tmpDst, 0o1777)

	// Configure $HOME inside the sandbox.
	outerHome, err := os.UserHomeDir()
	if err != nil || outerHome == "" {
		outerHome = "/home/agent"
	}
	homeDst := filepath.Join(newRoot, strings.TrimPrefix(outerHome, "/"))
	if err := os.MkdirAll(homeDst, 0o755); err != nil {
		return err
	}
	switch cfg.HomeMode {
	case "empty":
		// Nothing to mount into homeDst.
	case "auth-only":
		for _, rel := range AuthHomeRelPaths() {
			src := filepath.Join(outerHome, rel)
			if _, err := os.Stat(src); err != nil {
				continue
			}
			resolved, err := filepath.EvalSymlinks(src)
			if err != nil {
				continue
			}
			dst := filepath.Join(homeDst, rel)
			if err := bindPath(resolved, dst, true); err != nil {
				return fmt.Errorf("bind auth path %s: %w", rel, err)
			}
		}
	case "inherit":
		if err := syscall.Mount(outerHome, homeDst, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
			return fmt.Errorf("bind home %s: %w", outerHome, err)
		}
	}

	// Bind-mount per-run durable agent session directories read-write into $HOME
	// for non-inherit modes so transcripts survive sandbox exit and SIGKILL.
	if cfg.HomeMode != "inherit" && cfg.RunDir != "" {
		for _, rel := range AgentSessionRelPaths() {
			src := filepath.Join(cfg.RunDir, rel)
			dst := filepath.Join(homeDst, rel)
			if err := bindPath(src, dst, false); err != nil {
				return fmt.Errorf("bind agent session dir %s: %w", rel, err)
			}
		}
	}

	oldRoot := filepath.Join(newRoot, ".old-root")
	if err := os.MkdirAll(oldRoot, 0o755); err != nil {
		return err
	}
	if err := syscall.PivotRoot(newRoot, oldRoot); err != nil {
		return fmt.Errorf("pivot_root: %w", err)
	}
	if err := os.Chdir("/"); err != nil {
		return err
	}
	if err := syscall.Unmount("/.old-root", syscall.MNT_DETACH); err != nil {
		return fmt.Errorf("unmount old root: %w", err)
	}
	_ = os.Remove("/.old-root")

	_, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0)
	if errno != 0 {
		return fmt.Errorf("prctl PR_SET_NO_NEW_PRIVS: %w", errno)
	}

	if err := os.Chdir("/workspace"); err != nil {
		return err
	}
	env := BuildEnv(os.Environ(), outerHome, cfg)
	// Ensure LookPath uses the sandbox PATH, with /usr/bin:/bin fallback when
	// outer PATH entries lived under a hidden $HOME or non-bound prefix.
	sandboxPath := envValue(env, "PATH")
	if sandboxPath == "" {
		sandboxPath = "/usr/bin:/bin"
	} else {
		for _, fallback := range []string{"/usr/bin", "/bin"} {
			if !pathContains(sandboxPath, fallback) {
				sandboxPath += ":" + fallback
			}
		}
	}
	env = setEnvValue(env, "PATH", sandboxPath)
	_ = os.Setenv("PATH", sandboxPath)
	binPath, err := exec.LookPath(cfg.Command[0])
	if err != nil {
		return fmt.Errorf("look up %q: %w", cfg.Command[0], err)
	}
	return syscall.Exec(binPath, cfg.Command, env)
}

func bindPath(src, dst string, readOnly bool) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_ = f.Close()
	}
	if err := syscall.Mount(src, dst, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
		return err
	}
	if readOnly {
		return remountReadOnly(dst)
	}
	return nil
}

func remountReadOnly(dst string) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dst, &st); err != nil {
		return err
	}
	const preserveMask = uintptr(syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC |
		syscall.MS_NOATIME | syscall.MS_NODIRATIME | syscall.MS_RELATIME)
	flags := (uintptr(st.Flags) & preserveMask) | syscall.MS_BIND | syscall.MS_REMOUNT | syscall.MS_RDONLY
	return syscall.Mount("", dst, "", flags, "")
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return strings.TrimPrefix(kv, prefix)
		}
	}
	return ""
}

func pathContains(pathVal, dir string) bool {
	for _, entry := range filepath.SplitList(pathVal) {
		if entry == dir {
			return true
		}
	}
	return false
}

func setEnvValue(env []string, key, val string) []string {
	prefix := key + "="
	for i, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			env[i] = prefix + val
			return env
		}
	}
	return append(env, prefix+val)
}

func prepareTranscriptRunDir(cfg Config) (string, error) {
	root := strings.TrimSpace(cfg.TranscriptsDir)
	if root == "" {
		root = DefaultTranscriptsRoot()
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", fmt.Errorf("create transcripts root %q: %w", root, err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve transcripts root %q: %w", root, err)
	}
	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", fmt.Errorf("generate run id: %w", err)
	}
	now := time.Now().UTC()
	runID := fmt.Sprintf("%s-%d-%s", now.Format("20060102-150405Z"), os.Getpid(), hex.EncodeToString(rnd[:]))
	runDir := filepath.Join(resolvedRoot, runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return "", fmt.Errorf("create run dir %q: %w", runDir, err)
	}
	relPaths := AgentSessionRelPaths()
	for _, rel := range relPaths {
		if err := os.MkdirAll(filepath.Join(runDir, rel), 0o755); err != nil {
			return "", fmt.Errorf("create session dir %q: %w", rel, err)
		}
	}
	outerCWD, _ := os.Getwd()
	meta := RunMetadata{
		SchemaVersion: 1,
		RunID:         runID,
		StartedAt:     now.Format(time.RFC3339Nano),
		Workdir:       cfg.Workdir,
		OuterCWD:      outerCWD,
		HomeMode:      cfg.HomeMode,
		Command:       append([]string(nil), cfg.Command...),
		SessionDirs:   relPaths,
	}
	rawMeta, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode sandbox metadata: %w", err)
	}
	rawMeta = append(rawMeta, '\n')
	metaTmp := filepath.Join(runDir, ".sandbox-meta.json.tmp")
	metaDst := filepath.Join(runDir, "sandbox-meta.json")
	if err := os.WriteFile(metaTmp, rawMeta, 0o644); err != nil {
		return "", fmt.Errorf("write sandbox metadata: %w", err)
	}
	if err := os.Rename(metaTmp, metaDst); err != nil {
		_ = os.Remove(metaTmp)
		return "", fmt.Errorf("commit sandbox metadata: %w", err)
	}
	return runDir, nil
}

// pruneEmptyTranscriptRunDir removes runDir after a normal exit if no files
// were written under any agent session directory, avoiding empty-directory
// clutter for non-LLM shell commands while keeping all transcripts and
// sandbox-meta.json intact whenever any transcript file exists.
func pruneEmptyTranscriptRunDir(runDir string) {
	for _, rel := range AgentSessionRelPaths() {
		found := false
		_ = filepath.WalkDir(filepath.Join(runDir, rel), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if !d.IsDir() {
				found = true
				return fs.SkipAll
			}
			return nil
		})
		if found {
			return
		}
	}
	_ = os.RemoveAll(runDir)
}
