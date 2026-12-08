package messagegallery

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// SanitizeEnv holds the host environment values that must never leak into a
// committed capture unless DeclPathSubstituted is declared (D3).
type SanitizeEnv struct {
	HomeDir  string
	UserName string
	HostName string
	TempRoot string
}

var defaultSanitizeEnv = captureDefaultSanitizeEnv()

func captureDefaultSanitizeEnv() SanitizeEnv {
	home := os.Getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	user := os.Getenv("USER")
	host, _ := os.Hostname()
	temp := os.TempDir()
	return SanitizeEnv{
		HomeDir:  home,
		UserName: user,
		HostName: host,
		TempRoot: temp,
	}
}

// DefaultSanitizeEnv returns the host environment values captured at process
// startup before any test-local scrubbing ran.
func DefaultSanitizeEnv() SanitizeEnv {
	return defaultSanitizeEnv
}

var (
	tokenPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{16,}\b`),
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`),
		regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
		regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
		regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{20,}`),
		regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	}
	emailPattern      = regexp.MustCompile(`[a-zA-Z0-9._%+-]+@([a-zA-Z0-9.-]+\.[a-zA-Z]{2,})`)
	opaqueBlobPattern = regexp.MustCompile(`[A-Za-z0-9+/=_-]{64,}`)
)

// SanitizeCapture enforces refuse-first sanitization on c using DefaultSanitizeEnv()
// before capture write or generation (D3, D4, C8).
func SanitizeCapture(c Capture) error {
	return SanitizeCaptureWithEnv(c, defaultSanitizeEnv)
}

// SanitizeCaptureWithEnv enforces refuse-first sanitization on c against env.
func SanitizeCaptureWithEnv(c Capture, env SanitizeEnv) error {
	var errs []string
	add := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }

	capPathSub := slices.Contains(c.Declarations, DeclPathSubstituted)
	capHostile := slices.Contains(c.Declarations, DeclHostileInput)

	checkText := func(where, text string, pathSub, hostile bool) {
		if text == "" {
			return
		}
		if !pathSub {
			if msg := checkEnvLeaks(text, env); msg != "" {
				add("%s: %s (declare %q if intentional)", where, msg, DeclPathSubstituted)
			}
		}
		if msg := checkSecretsAndBlobs(text); msg != "" {
			add("%s: %s", where, msg)
		}
		if !hostile {
			if msg := checkAllowedControls(text); msg != "" {
				add("%s: %s (declare %q to exercise termsafe)", where, msg, DeclHostileInput)
			}
		}
	}

	checkText("title", c.Title, capPathSub, capHostile)
	checkText("story", c.Story, capPathSub, capHostile)
	for k, v := range c.ConfigOrigin {
		checkText("config_origin."+k, v, capPathSub, capHostile)
	}

	for vi, v := range c.Variants {
		vPathSub := capPathSub || slices.Contains(v.Declarations, DeclPathSubstituted)
		vHostile := capHostile || slices.Contains(v.Declarations, DeclHostileInput)
		vp := fmt.Sprintf("variants[%d](%s)", vi, v.Name)

		for k, val := range v.ConfigOrigin {
			checkText(vp+".config_origin."+k, val, vPathSub, vHostile)
		}
		for mi, m := range v.Marks {
			checkText(fmt.Sprintf("%s.marks[%d]", vp, mi), m.Name, vPathSub, vHostile)
		}
		for si, s := range v.Segments {
			sp := fmt.Sprintf("%s.segments[%d]", vp, si)
			checkText(sp+".text", s.Text, vPathSub, vHostile)
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("sanitization failed: %s", strings.Join(errs, "; "))
	}
	return nil
}

func checkEnvLeaks(text string, env SanitizeEnv) string {
	checkNeedle := func(label, needle string) string {
		if needle == "" || needle == "/" {
			return ""
		}
		if strings.Contains(text, needle) {
			return fmt.Sprintf("contains real %s (%q)", label, needle)
		}
		if resolved, err := filepath.EvalSymlinks(needle); err == nil && resolved != needle && resolved != "" && resolved != "/" {
			if strings.Contains(text, resolved) {
				return fmt.Sprintf("contains real %s (%q)", label, resolved)
			}
		}
		return ""
	}

	if msg := checkNeedle("home directory", env.HomeDir); msg != "" {
		return msg
	}
	if env.UserName != "" && env.UserName != "dev" && env.UserName != "root" {
		if strings.Contains(text, env.UserName) {
			return fmt.Sprintf("contains real user name (%q)", env.UserName)
		}
	}
	if env.HostName != "" && env.HostName != "localhost" {
		if strings.Contains(text, env.HostName) {
			return fmt.Sprintf("contains real host name (%q)", env.HostName)
		}
	}
	if msg := checkNeedle("temp root", env.TempRoot); msg != "" {
		return msg
	}
	return ""
}

func checkSecretsAndBlobs(text string) string {
	for _, re := range tokenPatterns {
		if re.MatchString(text) {
			return "contains token-shaped string"
		}
	}
	for _, m := range emailPattern.FindAllStringSubmatch(text, -1) {
		domain := strings.ToLower(m[1])
		if !isExampleEmailDomain(domain) {
			return fmt.Sprintf("contains non-example e-mail domain %q", domain)
		}
	}
	if opaqueBlobPattern.MatchString(text) {
		return "contains opaque blob (>=64 unbroken token/base64 characters)"
	}
	return ""
}

func isExampleEmailDomain(domain string) bool {
	for _, allowed := range []string{"example.com", "example.org", "example.net", "example.test"} {
		if domain == allowed || strings.HasSuffix(domain, "."+allowed) {
			return true
		}
	}
	return false
}

// checkAllowedControls verifies that text contains only the supported ANSI subset
// (SGR \x1b[...m, erase-line \x1b[K / \x1b[2K, cursor-up \x1b[<N>A) and safe whitespace
// (\t, \n, \r). All other ESC/OSC sequences or control bytes are rejected (D-SMG4, C8).
func checkAllowedControls(text string) string {
	for i := 0; i < len(text); i++ {
		b := text[i]
		if b == '\t' || b == '\n' || b == '\r' {
			continue
		}
		if b == 0x1b {
			end, ok := matchSupportedEscape(text[i:])
			if !ok {
				return "contains unsupported ANSI/OSC escape sequence"
			}
			i += end - 1
			continue
		}
		if b < 0x20 || b == 0x7f {
			return fmt.Sprintf("contains control byte 0x%02x", b)
		}
	}
	return ""
}

func matchSupportedEscape(s string) (length int, ok bool) {
	if len(s) < 3 || s[0] != 0x1b || s[1] != '[' {
		return 0, false
	}
	// Scan CSI parameter bytes ('0'-'9', ';') up to the final byte.
	j := 2
	for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == ';') {
		j++
	}
	if j >= len(s) {
		return 0, false
	}
	params := s[2:j]
	final := s[j]
	switch final {
	case 'm':
		// SGR: digits and semicolons only.
		return j + 1, true
	case 'K':
		// Erase line: \x1b[K, \x1b[0K, \x1b[1K, \x1b[2K.
		if params == "" || params == "0" || params == "1" || params == "2" {
			return j + 1, true
		}
	case 'A':
		// Cursor up: \x1b[<N>A with one or more digits.
		if len(params) > 0 && !strings.Contains(params, ";") {
			return j + 1, true
		}
	}
	return 0, false
}
