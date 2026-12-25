package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunUsageHelpAndValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if rc := runUsageWith(nil, true, func(string) string { return "" }, &stdout, &stderr); rc != 2 {
		t.Fatalf("empty args rc = %d, want 2", rc)
	}
	if !strings.Contains(stderr.String(), "yolo usage <claude|codex|agy>") {
		t.Fatalf("stderr = %q, want usage text", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := runUsageWith([]string{"--help"}, false, func(string) string { return "" }, &stdout, &stderr); rc != 0 {
		t.Fatalf("--help rc = %d, want 0", rc)
	}
	if !strings.Contains(stdout.String(), "yolo usage codex") {
		t.Fatalf("stdout = %q, want examples", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := runUsageWith([]string{"bogus"}, true, func(string) string { return "" }, &stdout, &stderr); rc != 2 {
		t.Fatalf("unknown provider rc = %d, want 2", rc)
	}
	if !strings.Contains(stderr.String(), `unknown provider "bogus"`) {
		t.Fatalf("stderr = %q, want unknown provider error", stderr.String())
	}
}

func TestRunUsageInJailDelegatesToProviderHandlers(t *testing.T) {
	var stdout, stderr bytes.Buffer
	rc := runUsageWith([]string{"codex"}, true, func(string) string { return "" }, &stdout, &stderr)
	if rc != 1 || !strings.Contains(stderr.String(), "Codex usage broker unavailable") {
		t.Fatalf("codex in-jail rc=%d stderr=%q, want broker unavailable", rc, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	rc = runUsageWith([]string{"claude"}, true, func(string) string { return "" }, &stdout, &stderr)
	if rc != 1 || !strings.Contains(stderr.String(), "Claude usage broker unavailable") {
		t.Fatalf("claude in-jail rc=%d stderr=%q, want broker unavailable", rc, stderr.String())
	}
}
