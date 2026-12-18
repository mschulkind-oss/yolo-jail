// Package agenthome prepares named isolated agent home buckets under
// $YOLO_DURABLE_DIR/agent-homes/<bucket>/ for callers opting in via YOLO_AGENT_HOME.
package agenthome

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

const (
	// EnvVar selects a named isolated agent home bucket at program launch.
	EnvVar = "YOLO_AGENT_HOME"
	// SubdirName is the subdirectory under $YOLO_DURABLE_DIR holding isolated buckets.
	SubdirName = "agent-homes"
)

var validBucketRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidateBucket checks that bucket is a safe single-component name.
func ValidateBucket(bucket string) error {
	if !validBucketRe.MatchString(bucket) {
		return fmt.Errorf("invalid %s bucket %q: must match %s", EnvVar, bucket, validBucketRe.String())
	}
	return nil
}

// BucketDir returns <durableDir>/agent-homes/<bucket> after validating inputs.
func BucketDir(durableDir, bucket string) (string, error) {
	if strings.TrimSpace(durableDir) == "" {
		return "", fmt.Errorf("durable dir is required")
	}
	if err := ValidateBucket(bucket); err != nil {
		return "", err
	}
	return filepath.Join(filepath.Clean(durableDir), SubdirName, bucket), nil
}

// Prepare idempotently initializes an isolated home bucket under durableDir/agent-homes/<bucket>
// according to spec, symlinking .local/bin, .local/state/yolo, spec.SharedHome, and spec.Shared
// to realHome without deleting or clobbering existing files.
func Prepare(realHome, durableDir, bucket string, spec packdecl.IsolatedHome) (string, error) {
	if strings.TrimSpace(realHome) == "" {
		return "", fmt.Errorf("real home dir is required")
	}
	if strings.TrimSpace(spec.Dir) == "" {
		return "", fmt.Errorf("isolated_home.dir is required")
	}
	cleanReal := filepath.Clean(realHome)
	bucketDir, err := BucketDir(durableDir, bucket)
	if err != nil {
		return "", err
	}
	if bucketDir == cleanReal {
		return "", fmt.Errorf("isolated bucket %q resolves to real home %q", bucketDir, cleanReal)
	}

	if err := os.MkdirAll(bucketDir, 0o700); err != nil {
		return "", fmt.Errorf("create bucket dir %q: %w", bucketDir, err)
	}

	// Preserve launcher REAL_BIN and once-per-jail-start markers when HOME=<bucketDir>.
	for _, rel := range []string{".local/bin", ".local/state/yolo"} {
		if err := ensureSymlink(filepath.Join(bucketDir, rel), filepath.Join(cleanReal, rel)); err != nil {
			return "", err
		}
	}

	for _, rel := range spec.SharedHome {
		cleanRel := filepath.Clean(strings.TrimSuffix(rel, "/"))
		if err := ensureSymlink(filepath.Join(bucketDir, cleanRel), filepath.Join(cleanReal, cleanRel)); err != nil {
			return "", err
		}
	}

	isolatedDir := filepath.Join(bucketDir, filepath.Clean(strings.TrimSuffix(spec.Dir, "/")))
	realIsolatedDir := filepath.Join(cleanReal, filepath.Clean(strings.TrimSuffix(spec.Dir, "/")))
	if err := os.MkdirAll(isolatedDir, 0o700); err != nil {
		return "", fmt.Errorf("create isolated dir %q: %w", isolatedDir, err)
	}

	for _, d := range spec.LocalDirs {
		cleanSub := filepath.Clean(strings.TrimSuffix(d, "/"))
		subPath := filepath.Join(isolatedDir, cleanSub)
		if err := os.MkdirAll(subPath, 0o700); err != nil {
			return "", fmt.Errorf("create local dir %q: %w", subPath, err)
		}
	}

	for _, s := range spec.Shared {
		cleanShared := filepath.Clean(strings.TrimSuffix(s, "/"))
		if err := ensureSymlink(filepath.Join(isolatedDir, cleanShared), filepath.Join(realIsolatedDir, cleanShared)); err != nil {
			return "", err
		}
	}

	return bucketDir, nil
}

func ensureSymlink(linkPath, target string) error {
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o700); err != nil {
		return fmt.Errorf("create parent dir for %q: %w", linkPath, err)
	}
	info, err := os.Lstat(linkPath)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			existing, rerr := os.Readlink(linkPath)
			if rerr == nil && existing == target {
				return nil
			}
			if rerr := os.Remove(linkPath); rerr != nil {
				return fmt.Errorf("replace symlink %q: %w", linkPath, rerr)
			}
		} else {
			return fmt.Errorf("refusing to replace existing non-symlink %q", linkPath)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat %q: %w", linkPath, err)
	}
	if err := os.Symlink(target, linkPath); err != nil {
		return fmt.Errorf("symlink %q -> %q: %w", linkPath, target, err)
	}
	return nil
}
