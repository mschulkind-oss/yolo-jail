package cli

// hostcredview.go implements managed host credential views for non-brokered `shared_credentials`
// packs at `yolo host -- <agent>` (docs/design/universal-login-sharing.md §4.1–§4.3, ULS-D1, ULS-D2).
//
// When user config sets `host_shared_credentials = true` (default false, user-scope only), a
// selected pack whose `shared_credentials` hook declares `host_view` gets a yolo-managed host
// view under `paths.HostAgentStoreDir(<pack>)` (mode 0700, never mounted by any jail):
//
//   - Launch-boundary seed: under a host-only flock (`paths.HostCredLockPath(<pack>)`, 5s
//     timeout), validate the machine store file (`O_NOFOLLOW`, regular file, <= 1 MiB) and
//     atomically copy it (`0600`) into the host view, recording its (sha256, mtime) snapshot.
//     An absent or 0-byte machine store clears any stale view file so the agent runs its normal
//     login flow.
//   - Redirection: `mode = "session_home"` overrides the declared credential entry inside the
//     per-launch session home to link to the host view instead of `$HOME`; `mode = "env"` exports
//     `host_view.env = <host-view-dir>`. The user's real-home credential file is never read,
//     symlinked, or overwritten.
//   - Exit-boundary harvest: `yolo host --` stays resident while a non-brokered host view is
//     active; on child exit, under the same host-only flock, a changed host view file is
//     validated and atomically written back to the machine store (`0600`). Concurrent updates
//     (where the machine store also changed while the host session ran) resolve last-writer-wins
//     by mtime, keeping the machine store on equal mtimes with a stderr warning naming both paths.
//   - Never fatal: any seed failure degrades cleanly to the user's real-home login with a
//     warning naming the cause and `yolo config set host_shared_credentials false --user`; any
//     harvest failure warns naming the retained host view path and preserves the child's exit code.
//   - Packs declaring `shared_credentials` without `host_view` (and not handled by the brokered
//     Claude host view) disclose why host sharing was skipped and run on their real-home login.

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// hostCredLockTimeout bounds waiting on the host-only flock during seed and harvest (ULS-D1 §4.2).
// A var so tests can exercise timeout degradation deterministically without waiting 5 seconds.
var hostCredLockTimeout = 5 * time.Second

// maxHostCredBytes is the 1 MiB boundary validation cap on credential files (ULS-D1 §4.2).
const maxHostCredBytes = 1 << 20

// hostCredViewEntry is one active non-brokered managed host credential view for this launch.
type hostCredViewEntry struct {
	pack         string
	agent        string
	hook         packdecl.Hook
	machineStore string
	viewDir      string
	viewFile     string
	lockPath     string
	hadSeed      bool
	seedHash     [32]byte
}

// hostCredViews holds the active non-brokered host credential views for a `yolo host --` launch.
type hostCredViews struct {
	entries []hostCredViewEntry
	// sessionHomeOverrides maps "<pack>\x00<clean-dir>" -> map[basename]viewFilePath.
	sessionHomeOverrides map[string]map[string]string
}

// Active reports whether at least one non-brokered host credential view is active and requires
// `yolo host --` to stay resident so exit-boundary harvest runs when the child exits.
func (v *hostCredViews) Active() bool {
	return v != nil && len(v.entries) > 0
}

// SessionHomeOverrides returns the entry -> target overrides for a pack's session home directory,
// or nil when no credential view targets it.
func (v *hostCredViews) SessionHomeOverrides(pack, rel string) map[string]string {
	if v == nil || len(v.sessionHomeOverrides) == 0 {
		return nil
	}
	return v.sessionHomeOverrides[sessionHomeOverrideKey(pack, rel)]
}

func sessionHomeOverrideKey(pack, rel string) string {
	clean := path.Clean(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rel)), "./"))
	return pack + "\x00" + clean
}

// prepareHostCredViews seeds non-brokered host credential views for the launched agent's pack
// when `host_shared_credentials = true`, returning the active views and updated child environ.
func prepareHostCredViews(launch *hostComposition, environ []string, errw io.Writer) (*hostCredViews, []string) {
	if config.InJail() || !config.HostSharedCredentialsEnabled() {
		return nil, environ
	}
	pack := hostInstallingPack(launch.packs, launch.agent)
	if pack == nil {
		return nil, environ
	}
	// Claude's host view is brokered live by hostClaudeView (CL-D27), not launch-boundary
	// seed/harvest.
	if run.ClaudeSharedCredentialDir([]*packload.Pack{pack}) != "" {
		return nil, environ
	}

	views := &hostCredViews{
		sessionHomeOverrides: map[string]map[string]string{},
	}
	for _, h := range pack.Decl.HookContributions() {
		if h.Name != "shared_credentials" {
			continue
		}
		if h.HostView == nil {
			fmt.Fprintf(errw, "yolo host: pack %q declares shared_credentials (%s) without a "+
				"host_view redirection target, so %s starts on its own real-home login "+
				"(host_shared_credentials = true)\n",
				pack.Name, h.File, launch.agent)
			continue
		}

		base := filepath.Base(h.File)
		machineStore := filepath.Join(paths.GlobalHome(), h.SharedDir, base)
		viewDir := paths.HostAgentStoreDir(pack.Name)
		viewFile := filepath.Join(viewDir, base)
		lockPath := paths.HostCredLockPath(pack.Name)

		entry, err := seedHostCredView(pack.Name, launch.agent, h, machineStore, viewDir, viewFile, lockPath)
		if err != nil {
			fmt.Fprintf(errw, "yolo host: Warning: could not prepare managed host credential view "+
				"for %s (%v), so it starts on its own real-home login. Run `yolo config set "+
				"host_shared_credentials false --user` to disable host credential sharing.\n",
				launch.agent, err)
			continue
		}

		views.entries = append(views.entries, entry)
		switch h.HostView.Mode {
		case packdecl.HostViewModeEnv:
			environ = setEnviron(environ, h.HostView.Env, viewDir)
		case packdecl.HostViewModeSessionHome:
			dir := path.Dir(strings.TrimPrefix(filepath.ToSlash(h.File), "./"))
			key := sessionHomeOverrideKey(pack.Name, dir)
			if views.sessionHomeOverrides[key] == nil {
				views.sessionHomeOverrides[key] = map[string]string{}
			}
			views.sessionHomeOverrides[key][base] = viewFile
		}

		fmt.Fprintf(errw, "yolo host: %s uses managed host credential view %s (machine store %s); "+
			"your real-home login is not touched\n",
			launch.agent, homeTilde(viewFile), homeTilde(machineStore))
	}

	if len(views.entries) == 0 {
		return nil, environ
	}
	return views, environ
}

func seedHostCredView(pack, agent string, h packdecl.Hook, machineStore, viewDir, viewFile, lockPath string) (hostCredViewEntry, error) {
	lock, err := acquireHostCredLock(lockPath, hostCredLockTimeout)
	if err != nil {
		return hostCredViewEntry{}, err
	}
	defer releaseHostCredLock(lock)

	if err := ensureHostViewDir(viewDir); err != nil {
		return hostCredViewEntry{}, err
	}

	data, _, exists, err := readCredFileBounded(machineStore)
	if err != nil {
		return hostCredViewEntry{}, fmt.Errorf("read machine store %s: %w", homeTilde(machineStore), err)
	}

	entry := hostCredViewEntry{
		pack:         pack,
		agent:        agent,
		hook:         h,
		machineStore: machineStore,
		viewDir:      viewDir,
		viewFile:     viewFile,
		lockPath:     lockPath,
	}

	if !exists || len(data) == 0 {
		// Remove any stale view file from an earlier launch so the agent runs its normal login
		// flow and writes a fresh file if the user logs in.
		if err := os.Remove(viewFile); err != nil && !os.IsNotExist(err) {
			return hostCredViewEntry{}, fmt.Errorf("clear stale host view %s: %w", homeTilde(viewFile), err)
		}
		return entry, nil
	}

	if err := writeCredFileAtomic(viewFile, data); err != nil {
		return hostCredViewEntry{}, fmt.Errorf("write host view %s: %w", homeTilde(viewFile), err)
	}
	entry.hadSeed = true
	entry.seedHash = sha256.Sum256(data)
	return entry, nil
}

// Harvest copies any changed host view files back to their canonical machine stores on child exit.
// Safe on nil. Never panics or modifies the child's exit code.
func (v *hostCredViews) Harvest(errw io.Writer) {
	if v == nil || len(v.entries) == 0 {
		return
	}
	for _, entry := range v.entries {
		if err := harvestHostCredView(entry, errw); err != nil {
			fmt.Fprintf(errw, "yolo host: Warning: could not harvest updated credential for %s "+
				"(%v); your login is retained at %s\n",
				entry.agent, err, homeTilde(entry.viewFile))
		}
	}
}

func harvestHostCredView(entry hostCredViewEntry, errw io.Writer) error {
	lock, err := acquireHostCredLock(entry.lockPath, hostCredLockTimeout)
	if err != nil {
		return err
	}
	defer releaseHostCredLock(lock)

	viewData, viewMtime, viewExists, err := readCredFileBounded(entry.viewFile)
	if err != nil {
		return fmt.Errorf("validate host view %s: %w", homeTilde(entry.viewFile), err)
	}
	if !viewExists || len(viewData) == 0 {
		return nil
	}

	viewHash := sha256.Sum256(viewData)
	if entry.hadSeed && viewHash == entry.seedHash {
		// Unchanged since launch: no-op.
		return nil
	}

	storeData, storeMtime, storeExists, err := readCredFileBounded(entry.machineStore)
	if err != nil {
		return fmt.Errorf("validate machine store %s: %w", homeTilde(entry.machineStore), err)
	}

	// Determine whether the machine store changed concurrently while the host session ran.
	storeUnchanged := !storeExists || len(storeData) == 0 ||
		(entry.hadSeed && sha256.Sum256(storeData) == entry.seedHash)

	if !storeUnchanged {
		// Both the host view and the machine store changed while the session ran:
		// last-writer-wins by mtime; on equal mtimes, keep the machine store and warn.
		if viewMtime.Before(storeMtime) {
			return nil
		}
		if viewMtime.Equal(storeMtime) {
			fmt.Fprintf(errw, "yolo host: Warning: both %s and %s changed with equal mtimes; "+
				"keeping the machine store so a concurrent jail refresh is not overwritten\n",
				homeTilde(entry.viewFile), homeTilde(entry.machineStore))
			return nil
		}
	}

	if err := writeCredFileAtomic(entry.machineStore, viewData); err != nil {
		return fmt.Errorf("write machine store %s: %w", homeTilde(entry.machineStore), err)
	}
	return nil
}

// ensureHostViewDir creates dir with mode 0700 and refuses a symlink at dir.
func ensureHostViewDir(dir string) error {
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link", homeTilde(dir))
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", homeTilde(dir))
		}
		if info.Mode().Perm() != 0o700 {
			if err := os.Chmod(dir, 0o700); err != nil {
				return fmt.Errorf("chmod 0700 %s: %w", homeTilde(dir), err)
			}
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// readCredFileBounded reads path with O_NOFOLLOW, refusing symlinks (including on the parent
// directory), non-regular files, and files exceeding maxHostCredBytes (1 MiB).
func readCredFileBounded(filePath string) (data []byte, modTime time.Time, exists bool, err error) {
	parent := filepath.Dir(filePath)
	if pInfo, pErr := os.Lstat(parent); pErr == nil {
		if pInfo.Mode()&os.ModeSymlink != 0 {
			return nil, time.Time{}, false, fmt.Errorf("parent directory %s is a symbolic link", homeTilde(parent))
		}
	} else if os.IsNotExist(pErr) {
		return nil, time.Time{}, false, nil
	} else {
		return nil, time.Time{}, false, pErr
	}

	f, err := os.OpenFile(filePath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, time.Time{}, false, nil
		}
		if errors.Is(err, syscall.ELOOP) {
			return nil, time.Time{}, false, fmt.Errorf("refusing symbolic link")
		}
		return nil, time.Time{}, false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, time.Time{}, false, fmt.Errorf("not a regular file (mode %s)", info.Mode())
	}
	if info.Size() > maxHostCredBytes {
		return nil, time.Time{}, false, fmt.Errorf("file size %d exceeds %d-byte limit", info.Size(), maxHostCredBytes)
	}

	buf, err := io.ReadAll(io.LimitReader(f, maxHostCredBytes+1))
	if err != nil {
		return nil, time.Time{}, false, err
	}
	if len(buf) > maxHostCredBytes {
		return nil, time.Time{}, false, fmt.Errorf("file exceeds %d-byte limit", maxHostCredBytes)
	}
	return buf, info.ModTime(), true, nil
}

// writeCredFileAtomic writes data to filePath with mode 0600 using temp + fsync + rename inside
// a 0700 directory, refusing a symlink at the parent directory.
func writeCredFileAtomic(filePath string, data []byte) error {
	dir := filepath.Dir(filePath)
	if err := ensureHostViewDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".yolo-cred-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, filePath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func acquireHostCredLock(lockPath string, timeout time.Duration) (*os.File, error) {
	if err := ensureHostViewDir(filepath.Dir(lockPath)); err != nil {
		return nil, fmt.Errorf("create lock dir: %w", err)
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock %s: %w", homeTilde(lockPath), err)
	}
	deadline := time.Now().Add(timeout)
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = f.Close()
			return nil, fmt.Errorf("flock %s: %w", homeTilde(lockPath), err)
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, fmt.Errorf("timed out after %s waiting for host credential lock %s", timeout, homeTilde(lockPath))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func releaseHostCredLock(f *os.File) {
	if f == nil {
		return
	}
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	_ = f.Close()
}
