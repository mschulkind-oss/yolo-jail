package messagegallery

import (
	"strings"
	"testing"
)

func TestSanitizeEnvLeaksAndPathSubstituted(t *testing.T) {
	env := SanitizeEnv{
		HomeDir:  "/home/alice",
		UserName: "alice",
		HostName: "workstation-9",
		TempRoot: "/var/folders/xx/yy",
	}

	for _, tc := range []struct {
		name string
		text string
		want string
	}{
		{"home", "reading /home/alice/project", "home directory"},
		{"user", "owned by alice in workspace", "user name"},
		{"host", "connected to workstation-9", "host name"},
		{"temp", "wrote /var/folders/xx/yy/tmp1", "temp root"},
	} {
		c := baseCapture()
		c.Declarations = nil
		c.Variants[0].Segments[0].Text = tc.text
		err := SanitizeCaptureWithEnv(c, env)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: expected error containing %q, got: %v", tc.name, tc.want, err)
		}

		c.Declarations = []string{DeclPathSubstituted}
		if err := SanitizeCaptureWithEnv(c, env); err != nil {
			t.Fatalf("%s: expected path-substituted to allow, got: %v", tc.name, err)
		}
	}
}

func TestSanitizeSecretsEmailsAndOpaqueBlobs(t *testing.T) {
	env := SanitizeEnv{}

	for _, tc := range []struct {
		name string
		text string
		ok   bool
	}{
		{"github token", "token ghp_abcdefghijklmnopqrstuvwxyz123456", false},
		{"openai/anthropic key", "key sk-ant-api03-abcdefghijklmnopqrstuvwxyz", false},
		{"aws key", "AKIAIOSFODNN7EXAMPLE", false},
		{"bearer", "Authorization: Bearer abcdefghijklmnopqrstuvwxyz12345", false},
		{"non-example email", "contact alice@corp-internal.io for access", false},
		{"example email", "contact dev@example.test or user@example.org", true},
		{"opaque blob", "payload=" + strings.Repeat("AbCd0123", 9), false},
		{"normal text", "yolo config set allow_network true", true},
	} {
		c := baseCapture()
		c.Declarations = nil
		c.Variants[0].Segments[0].Text = tc.text
		err := SanitizeCaptureWithEnv(c, env)
		if tc.ok && err != nil {
			t.Fatalf("%s: expected ok, got: %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("%s: expected rejection, got nil", tc.name)
		}
	}
}

func TestSanitizeANSIAndHostileInput(t *testing.T) {
	env := SanitizeEnv{}

	// Supported SGR, erase-line, cursor-up, \r, \n, \t should pass.
	c := baseCapture()
	c.Declarations = nil
	c.Variants[0].Segments[0].Text = "\x1b[1mBold\x1b[0m\r\x1b[2K\x1b[2A\tline\n"
	if err := SanitizeCaptureWithEnv(c, env); err != nil {
		t.Fatalf("expected supported ANSI to pass, got: %v", err)
	}

	// Unknown OSC sequence must be rejected unless hostile-input is declared (C8).
	c.Variants[0].Segments[0].Text = "clipboard \x1b]52;c;SGVsbG8=\x07"
	if err := SanitizeCaptureWithEnv(c, env); err == nil {
		t.Fatal("expected OSC sequence to be rejected")
	}

	c.Declarations = []string{DeclHostileInput}
	if err := SanitizeCaptureWithEnv(c, env); err != nil {
		t.Fatalf("expected hostile-input to allow OSC sequence, got: %v", err)
	}
}
