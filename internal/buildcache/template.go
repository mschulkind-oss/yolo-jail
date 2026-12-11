// Package buildcache implements pure, linear-time CircleCI-style build cache key template
// parsing, evaluation, and path/glob validation for declarative pack build_caches.
package buildcache

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// MaxRenderedKeyBytes is the maximum byte length of a rendered cache key or restore_key.
const MaxRenderedKeyBytes = 512

// AbsentChecksumSentinel is rendered by {{ checksum "<relpath>" }} when the target file does not
// exist, keeping it distinct from a 0-byte file's SHA-256 digest.
const AbsentChecksumSentinel = "absent"

type segmentKind int

const (
	segLiteral segmentKind = iota
	segChecksum
	segPlatform
	segOS
	segArch
	segBranch
	segToolchain
)

type segment struct {
	kind  segmentKind
	value string
}

// Template is a compiled build cache key or restore_key template.
type Template struct {
	raw      string
	segments []segment
}

// EvalContext supplies the inputs used to evaluate a compiled Template against a checkout root.
type EvalContext struct {
	SrcDir    string
	Platform  string
	OS        string
	Arch      string
	Branch    string
	Toolchain string
}

// ParseTemplate parses and validates a cache key or restore_key template without using
// text/template or reading host environment variables.
func ParseTemplate(raw string) (*Template, error) {
	if raw == "" {
		return nil, errors.New("cache key template must not be empty")
	}
	var segments []segment
	literalBytes := 0
	i := 0
	for i < len(raw) {
		openIdx := strings.Index(raw[i:], "{{")
		if openIdx < 0 {
			lit := raw[i:]
			if err := validateLiteral(lit); err != nil {
				return nil, err
			}
			literalBytes += len(lit)
			segments = append(segments, segment{kind: segLiteral, value: lit})
			break
		}
		if openIdx > 0 {
			lit := raw[i : i+openIdx]
			if err := validateLiteral(lit); err != nil {
				return nil, err
			}
			literalBytes += len(lit)
			segments = append(segments, segment{kind: segLiteral, value: lit})
		}
		exprStart := i + openIdx + 2
		closeIdx := strings.Index(raw[exprStart:], "}}")
		if closeIdx < 0 {
			return nil, errors.New("unclosed {{ in cache key template")
		}
		expr := raw[exprStart : exprStart+closeIdx]
		if strings.Contains(expr, "{{") {
			return nil, errors.New("nested {{ in cache key template")
		}
		seg, err := parsePlaceholder(expr)
		if err != nil {
			return nil, err
		}
		segments = append(segments, seg)
		i = exprStart + closeIdx + 2
	}
	if literalBytes > MaxRenderedKeyBytes {
		return nil, fmt.Errorf("cache key template literal length %d exceeds %d bytes", literalBytes, MaxRenderedKeyBytes)
	}
	return &Template{raw: raw, segments: segments}, nil
}

// ValidateTemplate checks that raw is a valid cache key or restore_key template.
func ValidateTemplate(raw string) error {
	_, err := ParseTemplate(raw)
	return err
}

func validateLiteral(lit string) error {
	for i := 0; i < len(lit); i++ {
		if !isAllowedLiteralByte(lit[i]) {
			return fmt.Errorf("cache key template contains disallowed literal character %q (allowed: [A-Za-z0-9._:@/-])", lit[i])
		}
	}
	return nil
}

func isAllowedLiteralByte(b byte) bool {
	return (b >= 'A' && b <= 'Z') ||
		(b >= 'a' && b <= 'z') ||
		(b >= '0' && b <= '9') ||
		b == '.' || b == '_' || b == ':' || b == '@' || b == '/' || b == '-'
}

func parsePlaceholder(expr string) (segment, error) {
	trimmed := strings.Trim(expr, " \t")
	switch trimmed {
	case ".Platform":
		return segment{kind: segPlatform}, nil
	case ".OS":
		return segment{kind: segOS}, nil
	case ".Arch":
		return segment{kind: segArch}, nil
	case ".Branch":
		return segment{kind: segBranch}, nil
	case ".Toolchain":
		return segment{kind: segToolchain}, nil
	}
	if rest, ok := strings.CutPrefix(trimmed, "checksum"); ok {
		if len(rest) == 0 || (rest[0] != ' ' && rest[0] != '\t') {
			return segment{}, fmt.Errorf("unknown placeholder {{ %s }}", trimmed)
		}
		arg := strings.Trim(rest, " \t")
		if len(arg) < 2 || arg[0] != '"' || arg[len(arg)-1] != '"' {
			return segment{}, fmt.Errorf("checksum placeholder requires a double-quoted relative path: {{ %s }}", trimmed)
		}
		rel := arg[1 : len(arg)-1]
		if strings.Contains(rel, "\"") {
			return segment{}, fmt.Errorf("checksum path %q must not contain quotes", rel)
		}
		if err := validateRelativeSegments(rel); err != nil {
			return segment{}, fmt.Errorf("invalid checksum path %q: %w", rel, err)
		}
		return segment{kind: segChecksum, value: rel}, nil
	}
	return segment{}, fmt.Errorf("unknown placeholder {{ %s }}", trimmed)
}

// Eval renders the template against ctx and enforces MaxRenderedKeyBytes.
func (t *Template) Eval(ctx EvalContext) (string, error) {
	if t == nil {
		return "", errors.New("nil cache key template")
	}
	var b strings.Builder
	for _, seg := range t.segments {
		switch seg.kind {
		case segLiteral:
			b.WriteString(seg.value)
		case segPlatform:
			p := strings.ReplaceAll(ctx.Platform, "/", "-")
			if p == "" && ctx.OS != "" && ctx.Arch != "" {
				p = ctx.OS + "-" + ctx.Arch
			}
			if p == "" {
				return "", errors.New("cache key template requires Platform")
			}
			b.WriteString(p)
		case segOS:
			if ctx.OS == "" {
				return "", errors.New("cache key template requires OS")
			}
			b.WriteString(ctx.OS)
		case segArch:
			if ctx.Arch == "" {
				return "", errors.New("cache key template requires Arch")
			}
			b.WriteString(ctx.Arch)
		case segBranch:
			b.WriteString(SanitizeBranch(ctx.Branch))
		case segToolchain:
			if ctx.Toolchain == "" {
				return "", errors.New("cache key template requires Toolchain")
			}
			b.WriteString(ctx.Toolchain)
		case segChecksum:
			sum, err := checksumFileInRoot(ctx.SrcDir, seg.value)
			if err != nil {
				return "", fmt.Errorf("checksum %q: %w", seg.value, err)
			}
			b.WriteString(sum)
		}
		if b.Len() > MaxRenderedKeyBytes {
			return "", fmt.Errorf("rendered cache key exceeds %d bytes", MaxRenderedKeyBytes)
		}
	}
	return b.String(), nil
}

// SanitizeBranch normalizes a git ref or branch name to [A-Za-z0-9._-], returning "detached"
// when the input is empty, "HEAD", or sanitizes to nothing.
func SanitizeBranch(ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || ref == "HEAD" {
		return "detached"
	}
	var b strings.Builder
	b.Grow(len(ref))
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "detached"
	}
	return out
}

// ToolchainID returns a 16-hex-char SHA-256 digest of the build jail image identity and declared
// node_floor so native-addon caches bust when either changes.
func ToolchainID(imageIdentity, nodeFloor string) string {
	sum := sha256.Sum256([]byte(imageIdentity + "\x00" + nodeFloor))
	return hex.EncodeToString(sum[:8])
}

func checksumFileInRoot(srcDir, relpath string) (string, error) {
	if srcDir == "" {
		return "", errors.New("source directory is required")
	}
	root, err := os.OpenRoot(srcDir)
	if err != nil {
		return "", err
	}
	defer root.Close()

	info, err := root.Lstat(relpath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return AbsentChecksumSentinel, nil
		}
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("symlink not permitted at %q", relpath)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory, not a regular file", relpath)
	}
	f, err := root.Open(relpath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return AbsentChecksumSentinel, nil
		}
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
