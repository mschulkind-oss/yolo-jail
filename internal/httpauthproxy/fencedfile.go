package httpauthproxy

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"

	"golang.org/x/sys/unix"
)

// MaxTokenFileSize is the maximum allowed size in bytes for a fenced token_file (8 KiB).
const MaxTokenFileSize = 8 << 10

// ValidateTokenFilePath performs pure syntactic validation of a user-configured token_file
// path without touching the filesystem or leaking the path in any error message.
func ValidateTokenFilePath(raw string) error {
	if raw == "" {
		return errors.New("token_file must be a non-empty path")
	}
	if strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return errors.New("token_file must not contain control characters")
	}
	if raw == "~" {
		return errors.New("token_file must name a file, not the home directory")
	}
	var check string
	if strings.HasPrefix(raw, "~/") {
		rest := strings.TrimPrefix(raw, "~/")
		if rest == "" {
			return errors.New("token_file must name a file inside the home directory")
		}
		check = "/" + rest
	} else {
		if !filepath.IsAbs(raw) {
			return errors.New("token_file must be an absolute path or start with ~/")
		}
		check = raw
	}
	for _, seg := range strings.Split(check, "/") {
		if seg == ".." {
			return errors.New("token_file must not contain '..' path segments")
		}
	}
	return nil
}

// ExpandTokenFilePath validates and expands a leading "~/" in a token_file path to an
// absolute host path. Error messages never include the raw or expanded path.
func ExpandTokenFilePath(raw string) (string, error) {
	if err := ValidateTokenFilePath(raw); err != nil {
		return "", err
	}
	if strings.HasPrefix(raw, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", errors.New("yolo cannot resolve the host user's home directory for token_file")
		}
		joined := filepath.Join(home, strings.TrimPrefix(raw, "~/"))
		return filepath.Clean(joined), nil
	}
	return filepath.Clean(raw), nil
}

// ReadFencedTokenFile reads a host-owned bearer token file using the same fenced-file rules
// as readFencedHTTPCredential: O_NOFOLLOW descriptor-relative walk from "/", regular file,
// owned by the current host UID, mode 0600, at most 8 KiB, non-empty, and free of ASCII
// control characters. One conventional trailing line ending (LF or CRLF) is trimmed, matching
// token files written by ordinary tools and the Flapboard CLI. Neither the path nor the token
// bytes are ever included in errors.
func ReadFencedTokenFile(rawPath string, afterParentValidated ...func()) (string, error) {
	path, err := ExpandTokenFilePath(rawPath)
	if err != nil {
		return "", err
	}
	const dirFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	fd, err := unix.Open("/", dirFlags, 0)
	if err != nil {
		return "", errors.New("yolo cannot safely open the folder that holds this pack's token file, so nothing was sent")
	}
	defer func() { _ = unix.Close(fd) }()

	trimmed := strings.TrimPrefix(path, string(os.PathSeparator))
	if trimmed == "" {
		return "", errors.New("this pack's token file must name a regular file, not the root directory")
	}
	components := strings.Split(trimmed, string(os.PathSeparator))
	for _, component := range components[:len(components)-1] {
		if component == "" || component == "." || component == ".." {
			return "", errors.New("this pack's token file path is not valid")
		}
		next, openErr := unix.Openat(fd, component, dirFlags, 0)
		if openErr != nil {
			return "", errors.New("the folder that holds this pack's token file is missing or is a link, so nothing was sent. Ask the human to check the file on the host")
		}
		_ = unix.Close(fd)
		fd = next
	}
	if len(afterParentValidated) != 0 && afterParentValidated[0] != nil {
		afterParentValidated[0]()
	}
	leafName := components[len(components)-1]
	if leafName == "" || leafName == "." || leafName == ".." {
		return "", errors.New("this pack's token file path is not valid")
	}
	leaf, err := unix.Openat(fd, leafName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", errors.New("yolo cannot safely open this pack's token file, so nothing was sent. Ask the human to check the file on the host")
	}
	file := os.NewFile(uintptr(leaf), "token_file")
	defer file.Close()

	info, err := file.Stat()
	owner, ok := infoOwner(info)
	if err != nil || !ok || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() < 0 || info.Size() > MaxTokenFileSize || owner != os.Getuid() {
		return "", errors.New("this pack's token file must belong to the host user, be a regular file with mode 0600, and be at most 8 KiB, so nothing was sent. Ask the human to fix the file's owner and permissions")
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxTokenFileSize+1))
	if err != nil || len(data) > MaxTokenFileSize {
		return "", errors.New("this pack's token file is larger than 8 KiB, so nothing was sent. Ask the human to shorten the file on the host")
	}
	value := string(data)
	if strings.HasSuffix(value, "\n") {
		value = strings.TrimSuffix(value, "\n")
		value = strings.TrimSuffix(value, "\r")
	}
	if value == "" || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return "", errors.New("this pack's token file is empty or contains control characters, so nothing was sent. Ask the human to fix the token file on the host")
	}
	return value, nil
}

// ValidateFencedTokenFile validates a host-side token_file without returning the token bytes.
func ValidateFencedTokenFile(rawPath string, afterParentValidated ...func()) error {
	_, err := ReadFencedTokenFile(rawPath, afterParentValidated...)
	return err
}

func infoOwner(info os.FileInfo) (int, bool) {
	if info == nil {
		return 0, false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(stat.Uid), true
}
