package paths

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// TempRoot returns the per-user host temporary root for ephemeral yolo-jail scratch files
// and directories (never for AF_UNIX sockets that must stay under sun_path limits).
//
// Resolution order:
//  1. When TMPDIR is explicitly set (non-empty) in the environment — including
//     tmp-leak-gate.py's private TMPDIR during `go test` — os.TempDir() is returned
//     unchanged so test leak gates catch every leftover.
//  2. Otherwise, <os.TempDir()>/yolo-jail-<euid> is created/verified with mode 0700,
//     owned by the effective UID, writable, and not a symlink. Preferring os.TempDir()
//     over $XDG_RUNTIME_DIR keeps large ephemeral pack trees out of small per-user
//     tmpfs mounts (/run/user/<uid>) shared with Wayland/PipeWire/DBus desktop apps.
//  3. Otherwise, if $XDG_RUNTIME_DIR is set (absolute) and $XDG_RUNTIME_DIR/yolo-jail
//     exists or can be created as a mode-0700 directory owned by the effective UID and
//     writable (not a symlink), it is returned.
func TempRoot() (string, error) {
	return tempRootWith(os.Getenv, os.TempDir)
}

func tempRootWith(getenv func(string) string, osTempDir func() string) (string, error) {
	if tmpdir := getenv("TMPDIR"); tmpdir != "" {
		return osTempDir(), nil
	}
	primary := filepath.Join(osTempDir(), "yolo-jail-"+strconv.Itoa(os.Geteuid()))
	primaryErr := ensureOwnedPrivateDir(primary)
	if primaryErr == nil {
		return primary, nil
	}
	if xdg := getenv("XDG_RUNTIME_DIR"); xdg != "" && filepath.IsAbs(xdg) {
		candidate := filepath.Join(xdg, "yolo-jail")
		if err := ensureOwnedPrivateDir(candidate); err == nil {
			return candidate, nil
		}
	}
	return "", primaryErr
}

// MkdirTemp creates a new temporary directory under TempRoot() using os.MkdirTemp
// semantics (mode 0700).
func MkdirTemp(pattern string) (string, error) {
	root, err := TempRoot()
	if err != nil {
		return "", err
	}
	return os.MkdirTemp(root, pattern)
}

// CreateTemp creates a new temporary file under TempRoot() using os.CreateTemp
// semantics (mode 0600).
func CreateTemp(pattern string) (*os.File, error) {
	root, err := TempRoot()
	if err != nil {
		return nil, err
	}
	return os.CreateTemp(root, pattern)
}

func ensureOwnedPrivateDir(dir string) error {
	err := os.Mkdir(dir, 0o700)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	info, lerr := os.Lstat(dir)
	if lerr != nil {
		return lerr
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("temp root %s must not be a symlink", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("temp root %s is not a directory", dir)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("temp root %s: cannot inspect owner", dir)
	}
	if int(stat.Uid) != os.Geteuid() {
		return fmt.Errorf("temp root %s is owned by uid %d, want %d", dir, stat.Uid, os.Geteuid())
	}
	if info.Mode().Perm() != 0o700 {
		if cerr := os.Chmod(dir, 0o700); cerr != nil {
			return cerr
		}
	}
	if aerr := unix.Access(dir, unix.R_OK|unix.W_OK|unix.X_OK); aerr != nil {
		return aerr
	}
	return nil
}
