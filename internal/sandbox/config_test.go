package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseBindSpec(t *testing.T) {
	m, err := ParseBindSpec("/src/file:/inputs/file")
	if err != nil {
		t.Fatalf("ParseBindSpec valid: %v", err)
	}
	if m.Src != "/src/file" || m.Dst != "/inputs/file" {
		t.Fatalf("unexpected mount: %+v", m)
	}

	for _, bad := range []string{
		"nocolon",
		":/dst",
		"/src:",
		"/src:relative/dst",
		"/src:/",
		"/src:/inputs/../escape",
	} {
		if _, err := ParseBindSpec(bad); err == nil {
			t.Fatalf("ParseBindSpec(%q) succeeded, want error", bad)
		}
	}
}

func TestConfigValidate(t *testing.T) {
	tmp := t.TempDir()
	roFile := filepath.Join(tmp, "ref.txt")
	if err := os.WriteFile(roFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := Config{
		Workdir: tmp,
		RO:      []BindMount{{Src: roFile, Dst: "/inputs/ref.txt"}},
		Command: []string{"true"},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if cfg.HomeMode != "auth-only" || cfg.NetMode != "inherit" {
		t.Fatalf("unexpected defaults: home=%q net=%q", cfg.HomeMode, cfg.NetMode)
	}

	bad := cfg
	bad.HomeMode = "bogus"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for invalid home mode")
	}

	bad = cfg
	bad.NetMode = "bogus"
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for invalid net mode")
	}

	bad = cfg
	bad.RO = []BindMount{{Src: filepath.Join(tmp, "missing"), Dst: "/inputs/missing"}}
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for missing --ro source")
	}
}

func TestBuildEnv(t *testing.T) {
	outer := []string{
		"PATH=/usr/bin",
		"YOLO_VERSION=1",
		"YOLO_DURABLE_DIR=/workspace/.yolo/durable",
		"FLAPBOARD_ACTOR=project:yolo-jail/agent",
		"OPENAI_API_KEY=sk-test",
		"HOME=/outer/home",
	}
	got := BuildEnv(outer, "/home/agent", Config{
		EnvKeep: []string{"YOLO_VERSION"},
	})
	m := make(map[string]string)
	for _, kv := range got {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	if m["HOME"] != "/home/agent" || m["PWD"] != "/workspace" || m["YOLO_SANDBOX"] != "1" {
		t.Fatalf("missing sandbox env defaults: %v", m)
	}
	if m["YOLO_VERSION"] != "1" {
		t.Fatalf("expected kept YOLO_VERSION, got %v", m)
	}
	if _, ok := m["YOLO_DURABLE_DIR"]; ok {
		t.Fatal("expected YOLO_DURABLE_DIR scrubbed")
	}
	if _, ok := m["FLAPBOARD_ACTOR"]; ok {
		t.Fatal("expected FLAPBOARD_ACTOR scrubbed")
	}
	if m["OPENAI_API_KEY"] != "sk-test" {
		t.Fatal("expected OPENAI_API_KEY preserved without --env-clear")
	}

	cleared := BuildEnv(outer, "/home/agent", Config{
		EnvClear: true,
		EnvKeep:  []string{"OPENAI_API_KEY"},
	})
	cm := make(map[string]string)
	for _, kv := range cleared {
		k, v, _ := strings.Cut(kv, "=")
		cm[k] = v
	}
	if cm["PATH"] != "/usr/bin" || cm["OPENAI_API_KEY"] != "sk-test" {
		t.Fatalf("env-clear dropped expected vars: %v", cm)
	}
	if _, ok := cm["YOLO_VERSION"]; ok {
		t.Fatal("env-clear kept unrequested YOLO_VERSION")
	}
}

func TestDefaultTranscriptsRoot(t *testing.T) {
	durable := filepath.Join(t.TempDir(), "durable")
	t.Setenv("YOLO_DURABLE_DIR", durable)
	if got := DefaultTranscriptsRoot(); got != filepath.Join(durable, "sandbox-sessions") {
		t.Fatalf("DefaultTranscriptsRoot with YOLO_DURABLE_DIR = %q, want %q", got, filepath.Join(durable, "sandbox-sessions"))
	}

	fakeHome := filepath.Join(t.TempDir(), "fake-home")
	t.Setenv("YOLO_DURABLE_DIR", "")
	t.Setenv("HOME", fakeHome)
	want := filepath.Join(fakeHome, ".local", "share", "yolo-jail", "sandbox-sessions")
	if got := DefaultTranscriptsRoot(); got != want {
		t.Fatalf("DefaultTranscriptsRoot without YOLO_DURABLE_DIR = %q, want %q", got, want)
	}
}

func TestAgentSessionRelPathsCoversKnownAgents(t *testing.T) {
	got := AgentSessionRelPaths()
	want := []string{
		filepath.Join(".pi", "agent", "sessions"),
		filepath.Join(".claude", "projects"),
		filepath.Join(".codex", "sessions"),
		filepath.Join(".gemini", "tmp"),
	}
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("AgentSessionRelPaths() = %v, missing %q", got, w)
		}
	}
}
