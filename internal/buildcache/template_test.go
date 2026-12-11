package buildcache

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseAndEvalTemplate(t *testing.T) {
	src := t.TempDir()
	lockBytes := []byte(`{"lockfileVersion": 3}`)
	if err := os.WriteFile(filepath.Join(src, "package-lock.json"), lockBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "empty.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	wantSum := sha256.Sum256(lockBytes)
	wantEmptySum := sha256.Sum256(nil)

	tmpl, err := ParseTemplate(`v1-node-{{ .Platform }}-{{ .OS }}-{{ .Arch }}-{{ .Branch }}-{{ .Toolchain }}-{{ checksum "package-lock.json" }}-{{ checksum "empty.lock" }}-{{ checksum "missing.lock" }}`)
	if err != nil {
		t.Fatalf("ParseTemplate: %v", err)
	}
	got, err := tmpl.Eval(EvalContext{
		SrcDir:    src,
		Platform:  "linux/amd64",
		OS:        "linux",
		Arch:      "amd64",
		Branch:    "feat/keyed-cache",
		Toolchain: ToolchainID("img-1", "22"),
	})
	if err != nil {
		t.Fatalf("Eval: %v", err)
	}
	want := "v1-node-linux-amd64-linux-amd64-feat-keyed-cache-" +
		ToolchainID("img-1", "22") + "-" +
		hex.EncodeToString(wantSum[:]) + "-" +
		hex.EncodeToString(wantEmptySum[:]) + "-" +
		AbsentChecksumSentinel
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if hex.EncodeToString(wantEmptySum[:]) == AbsentChecksumSentinel {
		t.Fatal("empty file hash collided with absent sentinel")
	}
}

func TestChecksumRejectsEscapingSymlinkAndDirectory(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	src := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(src, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		tmpl string
	}{
		{"escaping symlink", `v1-{{ checksum "leak.txt" }}`},
		{"directory", `v1-{{ checksum "subdir" }}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := ParseTemplate(tc.tmpl)
			if err != nil {
				t.Fatalf("ParseTemplate: %v", err)
			}
			if _, err := parsed.Eval(EvalContext{SrcDir: src}); err == nil {
				t.Fatal("expected error, got nil")
			}
		})
	}
}

func TestParseTemplateRejectsInvalidInputs(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"unclosed brace", "v1-{{ .Platform"},
		{"nested brace", "v1-{{ .Platform {{ .OS }} }}"},
		{"stray close brace", "v1-}}"},
		{"unknown placeholder", "v1-{{ .Env }}"},
		{"space in literal", "v1 node"},
		{"dollar in literal", "v1-$HOME"},
		{"checksum absolute", `v1-{{ checksum "/etc/passwd" }}`},
		{"checksum dotdot", `v1-{{ checksum "../secret" }}`},
		{"checksum backslash", `v1-{{ checksum "a\\b" }}`},
		{"checksum nul", "v1-{{ checksum \"a\x00b\" }}"},
		{"checksum unquoted", `v1-{{ checksum package-lock.json }}`},
		{"literal too long", strings.Repeat("a", MaxRenderedKeyBytes+1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseTemplate(tc.raw); err == nil {
				t.Fatalf("ParseTemplate(%q) succeeded, want error", tc.raw)
			}
		})
	}
}

func TestEvalEnforcesMaxRenderedKeyBytes(t *testing.T) {
	prefix := strings.Repeat("a", MaxRenderedKeyBytes-10)
	tmpl, err := ParseTemplate(prefix + "{{ .Branch }}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmpl.Eval(EvalContext{Branch: strings.Repeat("b", 20)}); err == nil {
		t.Fatal("expected rendered length error, got nil")
	}
}

func TestSanitizeBranch(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", "detached"},
		{"HEAD", "detached"},
		{"   ", "detached"},
		{"///", "detached"},
		{"main", "main"},
		{"feat/my_branch.v1", "feat-my_branch.v1"},
	}
	for _, tc := range cases {
		if got := SanitizeBranch(tc.in); got != tc.want {
			t.Errorf("SanitizeBranch(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestValidatePath(t *testing.T) {
	valid := []string{
		"node_modules",
		"packages/*/tsconfig.tsbuildinfo",
		"packages/**/dist",
		".npm-cache/foo[0-9].json",
		".github/cache",
	}
	for _, p := range valid {
		if err := ValidatePath(p); err != nil {
			t.Errorf("ValidatePath(%q) unexpected error: %v", p, err)
		}
	}

	invalid := []string{
		"",
		"/etc/passwd",
		"node_modules/",
		"a//b",
		".",
		"..",
		"a/../b",
		"a/./b",
		`a\b`,
		"a\x00b",
		".git",
		".git/config",
		"sub/.git/hooks",
		"packages/[unclosed",
	}
	for _, p := range invalid {
		if err := ValidatePath(p); err == nil {
			t.Errorf("ValidatePath(%q) succeeded, want error", p)
		}
	}
}
