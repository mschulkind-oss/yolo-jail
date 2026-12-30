package entrypoint

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// TestShimArgvFilterContract executes the generated blocked-tool shims and
// asserts the frozen argv-filter contract (message/suggestion text + exit code
// 127). The tree golden pins the shim BYTES; this pins what those bytes DO when
// run.
func TestShimArgvFilterContract(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not found")
	}

	t.Run("grep_blocks_only_recursive", func(t *testing.T) {
		home := t.TempDir()
		e := NewEnv(map[string]string{
			"JAIL_HOME": home,
			"YOLO_BLOCK_CONFIG": `[{"name":"grep","message":"grep -r is blocked",` +
				`"suggestion":"Use rg","block_flags":["--recursive","-r","-R","-*[rR]*"]}]`,
		})
		if err := GenerateShims(e); err != nil {
			t.Fatal(err)
		}
		shim := filepath.Join(e.BlockDir(), "grep")

		// Recursive forms -> blocked (127) with the message.
		for _, argv := range [][]string{
			{"-r", "foo", "."}, {"-R", "foo", "."}, {"--recursive", "foo"},
			{"-rn", "foo", "."}, {"-Rn", "foo", "."}, {"-inRw", "foo"},
		} {
			rc, _, stderr := runShim(t, shim, argv, "")
			if rc != 127 {
				t.Errorf("argv %v: rc=%d, want 127", argv, rc)
			}
			if !strings.Contains(stderr, "blocked") && !strings.Contains(stderr, "rg") {
				t.Errorf("argv %v: stderr missing message: %q", argv, stderr)
			}
		}
		// --regexp must NOT be blocked (long option that contains r/R).
		if rc, _, _ := runShim(t, shim, []string{"--regexp=foo", "/dev/null"}, ""); rc == 127 {
			t.Errorf("--regexp must not be blocked")
		}
		// Plain pipe-filter usage must NOT be blocked.
		if rc, _, _ := runShim(t, shim, []string{"foo"}, "bar\nfoo\nbaz\n"); rc == 127 {
			t.Errorf("plain grep must not be blocked")
		}
		// Short non-recursive flag must NOT be blocked.
		if rc, _, _ := runShim(t, shim, []string{"-n", "foo", "/dev/null"}, ""); rc == 127 {
			t.Errorf("-n must not be blocked")
		}
		// Suggestion text present on a blocked path.
		_, _, stderr := runShim(t, shim, []string{"-r", "x"}, "")
		if !strings.Contains(stderr, "Suggestion: Use rg") {
			t.Errorf("missing suggestion line: %q", stderr)
		}
	})

	t.Run("unconditional_block_no_fallthrough", func(t *testing.T) {
		home := t.TempDir()
		e := NewEnv(map[string]string{
			"JAIL_HOME":         home,
			"YOLO_BLOCK_CONFIG": `[{"name":"curl","message":"curl is blocked","suggestion":"Use wget"}]`,
		})
		if err := GenerateShims(e); err != nil {
			t.Fatal(err)
		}
		shim := filepath.Join(e.BlockDir(), "curl")
		body, _ := os.ReadFile(shim)
		if strings.Contains(string(body), "exec ") {
			t.Errorf("curl shim (no real_bin) must not exec-fallthrough:\n%s", body)
		}
		rc, _, stderr := runShim(t, shim, []string{"http://x"}, "")
		if rc != 127 {
			t.Errorf("curl rc=%d, want 127", rc)
		}
		if !strings.Contains(stderr, "curl is blocked") || !strings.Contains(stderr, "Suggestion: Use wget") {
			t.Errorf("curl stderr=%q", stderr)
		}
	})

	t.Run("bypass_env_lets_through", func(t *testing.T) {
		home := t.TempDir()
		e := NewEnv(map[string]string{
			"JAIL_HOME":         home,
			"YOLO_BLOCK_CONFIG": `[{"name":"grep","message":"grep blocked","suggestion":"Try rg"}]`,
		})
		if err := GenerateShims(e); err != nil {
			t.Fatal(err)
		}
		shim := filepath.Join(e.BlockDir(), "grep")
		body, _ := os.ReadFile(shim)
		// Unconditional grep block still fatthroughs to /bin/grep (real_bin set).
		if !strings.Contains(string(body), "exec /bin/grep") {
			t.Errorf("grep unconditional shim should exec /bin/grep:\n%s", body)
		}
	})
}

// runShim executes the shim under /bin/sh with argv and stdin, returning the
// exit code, stdout, and stderr. Runs with a clean-ish env (no YOLO_BYPASS_SHIMS).
func runShim(t *testing.T, shim string, argv []string, stdin string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(shim, argv...)
	cmd.Env = []string{"PATH=/bin:/usr/bin"}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	rc := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			rc = ee.ExitCode()
		} else {
			t.Fatalf("run shim %s %v: %v", shim, argv, err)
		}
	}
	return rc, stdout.String(), stderr.String()
}

// TestShimRefusalPrintsTheGuardrailLineOnBothStreams pins the louder refusal on an
// unconditional block: the guardrail prefix leads the message on stdout AND stderr, and
// the call exits 127.
func TestShimRefusalPrintsTheGuardrailLineOnBothStreams(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not found")
	}
	e := NewEnv(map[string]string{
		"JAIL_HOME":         t.TempDir(),
		"YOLO_BLOCK_CONFIG": `[{"name":"curl","message":"use the broker.","suggestion":"Try: yolo-git"}]`,
	})
	if err := GenerateShims(e); err != nil {
		t.Fatal(err)
	}
	rc, stdout, stderr := runShim(t, filepath.Join(e.BlockDir(), "curl"), []string{"https://example.invalid"}, "")
	if rc != 127 {
		t.Errorf("rc=%d, want 127", rc)
	}
	const want = "YOLO GUARDRAIL BLOCKED: use the broker.\nSuggestion: Try: yolo-git\n"
	if stdout != want || stderr != want {
		t.Errorf("refusal lines differ.\n stdout: %q\n stderr: %q\n want:   %q", stdout, stderr, want)
	}
}

// TestShimDoubleDashEndsTheFlagScan pins the narrowing: after `--` a dash-prefixed
// argument is a pattern or a path, so it neither blocks nor exempts the call. The
// recursive forms before `--` still block.
func TestShimDoubleDashEndsTheFlagScan(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not found")
	}
	e := NewEnv(map[string]string{
		"JAIL_HOME": t.TempDir(),
		"YOLO_BLOCK_CONFIG": `[{"name":"grep","message":"grep -r is blocked",` +
			`"suggestion":"Use rg","block_flags":["--recursive","-r","-R","-*[rR]*"]}]`,
	})
	if err := GenerateShims(e); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(e.BlockDir(), "grep")
	file := filepath.Join(t.TempDir(), "log.txt")
	if err := os.WriteFile(file, []byte("-retry here\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// After `--`, `-retry` is the pattern and `-r` is a pattern too: neither blocks.
	for _, argv := range [][]string{
		{"--", "-retry", file},
		{"-n", "--", "-r", file},
	} {
		if rc, _, stderr := runShim(t, shim, argv, ""); rc == 127 {
			t.Errorf("argv %v after `--` was blocked: %q", argv, stderr)
		}
	}
	// Before `--`, the recursive flags still block.
	for _, argv := range [][]string{
		{"-r", "--", file},
		{"-rn", file},
		{"--recursive", file},
	} {
		if rc, _, _ := runShim(t, shim, argv, ""); rc != 127 {
			t.Errorf("argv %v: rc=%d, want 127", argv, rc)
		}
	}
}

// TestShippedFindAllowsMaxdepthOnly pins the shipped `find` rule, read from the embedded
// pack and not a copy: `find <dir> -maxdepth 1` runs the real find, and `find <dir>`
// is still refused.
func TestShippedFindAllowsMaxdepthOnly(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not found")
	}
	var shipped []map[string]any
	for _, b := range packload.BlockedTools(packload.Embedded()) {
		if b.Name != "find" {
			continue
		}
		shipped = append(shipped, map[string]any{
			"name": b.Name, "message": b.Message, "suggestion": b.Suggestion,
			"allow_flags": b.AllowFlags,
		})
	}
	if len(shipped) != 1 {
		t.Fatalf("want exactly one shipped find rule, got %d", len(shipped))
	}
	raw, err := json.Marshal(shipped)
	if err != nil {
		t.Fatal(err)
	}
	e := NewEnv(map[string]string{"JAIL_HOME": t.TempDir(), "YOLO_BLOCK_CONFIG": string(raw)})
	if err := GenerateShims(e); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(e.BlockDir(), "find")
	dir := t.TempDir()

	if rc, _, stderr := runShim(t, shim, []string{dir, "-maxdepth", "1"}, ""); rc != 0 {
		t.Errorf("find <dir> -maxdepth 1: rc=%d, want 0 (passthrough): %q", rc, stderr)
	}
	if rc, stdout, _ := runShim(t, shim, []string{dir}, ""); rc != 127 {
		t.Errorf("find <dir>: rc=%d, want 127 (blocked); stdout=%q", rc, stdout)
	}
}
