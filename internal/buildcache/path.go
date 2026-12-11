package buildcache

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// ValidatePath validates a declared build_caches path or glob pattern relative to src/.
// It allows slash-separated relative paths and filepath.Glob-style patterns (including **
// segments) while rejecting absolute paths, empty segments, "." or ".." segments, backslashes,
// NUL bytes, malformed glob brackets, and anything targeting .git.
func ValidatePath(pattern string) error {
	if err := validateRelativeSegments(pattern); err != nil {
		return err
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == ".git" {
			return errors.New("must not target .git")
		}
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, ""); err != nil {
			return fmt.Errorf("invalid glob segment %q: %w", seg, err)
		}
	}
	return nil
}

func validateRelativeSegments(p string) error {
	if p == "" {
		return errors.New("must not be empty")
	}
	if strings.ContainsRune(p, '\x00') {
		return errors.New("must not contain NUL bytes")
	}
	if strings.ContainsRune(p, '\\') {
		return errors.New("must use forward slashes, not backslashes")
	}
	if strings.HasPrefix(p, "/") {
		return errors.New("must be relative, not absolute")
	}
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "":
			return errors.New("must not contain empty path segments or trailing slashes")
		case ".", "..":
			return fmt.Errorf("must not contain %q segment", seg)
		}
	}
	return nil
}
