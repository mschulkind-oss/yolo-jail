package run

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestValidHerdrSessionID(t *testing.T) {
	valid := []string{
		"abc123",
		"550e8400-e29b-41d4-a716-446655440000",
		"sess_2026.12.02:pane-1",
		strings.Repeat("a", 128),
	}
	for _, id := range valid {
		if !ValidHerdrSessionID(id) {
			t.Errorf("ValidHerdrSessionID(%q) = false, want true", id)
		}
	}
	invalid := []string{
		"",
		"-leading-dash",
		".leading-dot",
		"has space",
		"has;semicolon",
		"$(whoami)",
		"a'b",
		"a/b",
		"../escape",
		"line1\nline2",
		strings.Repeat("a", 129),
	}
	for _, id := range invalid {
		if ValidHerdrSessionID(id) {
			t.Errorf("ValidHerdrSessionID(%q) = true, want false", id)
		}
	}
}

func TestBuildHerdrResumeArgv(t *testing.T) {
	t.Run("claude with launch flags", func(t *testing.T) {
		o := &Options{
			SetupName:   "podman-self",
			Network:     "bridge",
			ProfileName: "glm",
			Verbose:     true,
			Timing:      true,
			// One-shot flags must not be carried into resume.
			FreshHome:           true,
			Update:              true,
			AcceptConfigChanges: true,
		}
		got, ok := BuildHerdrResumeArgv(herdrResumeLaunchFlags(o), "claude", []string{"--resume", "{id}"}, "sess-123")
		if !ok {
			t.Fatal("BuildHerdrResumeArgv failed for valid claude resume")
		}
		want := []string{"yolo", "--setup", "podman-self", "--network", "bridge", "--profile", "glm", "--verbose", "--timing", "--", "claude", "--resume", "sess-123"}
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("codex and pi templates from shipped packs", func(t *testing.T) {
		for _, tc := range []struct {
			pack string
			bin  string
			want []string
		}{
			{"claude", "claude", []string{"yolo", "--", "claude", "--resume", "id-1"}},
			{"codex", "codex", []string{"yolo", "--", "codex", "resume", "id-1"}},
			{"pi", "pi", []string{"yolo", "--", "pi", "--session", "id-1"}},
		} {
			p := officialPack(t, tc.pack)
			tmpl, ok := p.ResumeArgsFor(tc.bin)
			if !ok {
				t.Fatalf("shipped pack %s did not declare resume_args for %s", tc.pack, tc.bin)
			}
			got, ok := BuildHerdrResumeArgv(nil, tc.bin, tmpl, "id-1")
			if !ok || !slices.Equal(got, tc.want) {
				t.Errorf("%s: BuildHerdrResumeArgv = (%q, %v), want (%q, true)", tc.pack, got, ok, tc.want)
			}
		}
	})

	t.Run("rejects unsafe inputs", func(t *testing.T) {
		if _, ok := BuildHerdrResumeArgv(nil, "claude", []string{"--resume", "{id}"}, "bad;rm -rf /"); ok {
			t.Error("must reject shell metacharacters in session id")
		}
		if _, ok := BuildHerdrResumeArgv(nil, "/usr/bin/claude", []string{"--resume", "{id}"}, "ok-1"); ok {
			t.Error("must reject path in bin")
		}
		if _, ok := BuildHerdrResumeArgv(nil, "claude", []string{"--continue"}, "ok-1"); ok {
			t.Error("must reject template without {id}")
		}
		if _, ok := BuildHerdrResumeArgv([]string{"--profile", "a'b"}, "claude", []string{"--resume", "{id}"}, "ok-1"); ok {
			t.Error("must reject apostrophe in launch flag")
		}
	})
}

func TestReadHerdrSessionIDNoFollow(t *testing.T) {
	ws := t.TempDir()
	resumeDir := filepath.Join(paths.WorkspaceStateDir(ws), herdrResumeDirName)
	if err := os.MkdirAll(resumeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Regular file with valid session id.
	if err := os.WriteFile(filepath.Join(resumeDir, "s1"), []byte("conv-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := readHerdrSessionIDNoFollow(ws, "s1"); !ok || got != "conv-123" {
		t.Fatalf("regular file = (%q, %v), want (conv-123, true)", got, ok)
	}

	// Symlinked session file must be refused.
	target := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(target, []byte("conv-symlink\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(resumeDir, "s-link")); err != nil {
		t.Fatal(err)
	}
	if got, ok := readHerdrSessionIDNoFollow(ws, "s-link"); ok {
		t.Errorf("symlinked session file must be refused, got %q", got)
	}

	// Oversized file must be refused.
	if err := os.WriteFile(filepath.Join(resumeDir, "s-big"), []byte(strings.Repeat("a", maxHerdrSessionIDFileBytes+10)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := readHerdrSessionIDNoFollow(ws, "s-big"); ok {
		t.Errorf("oversized session file must be refused, got %q", got)
	}

	// Invalid content must be refused.
	if err := os.WriteFile(filepath.Join(resumeDir, "s-bad"), []byte("$(evil)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := readHerdrSessionIDNoFollow(ws, "s-bad"); ok {
		t.Errorf("invalid session id must be refused, got %q", got)
	}

	// Symlinked herdr-resume directory must be refused.
	ws2 := t.TempDir()
	if err := os.MkdirAll(paths.WorkspaceStateDir(ws2), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(resumeDir, filepath.Join(paths.WorkspaceStateDir(ws2), herdrResumeDirName)); err != nil {
		t.Fatal(err)
	}
	if got, ok := readHerdrSessionIDNoFollow(ws2, "s1"); ok {
		t.Errorf("symlinked herdr-resume dir must be refused, got %q", got)
	}
}

func TestHerdrResumeReportsHostBuiltCommandAndCleansUp(t *testing.T) {
	ws := t.TempDir()
	o, rec, _ := herdrOptions(ExecResult{Ran: true})
	o.Workspace = ws
	o.ProfileName = "glm"
	o.herdrSessionKey = "sesskey-1"
	o.herdrResumePoll = time.Hour // event-driven: driven explicitly via syncHerdrResume

	packs := []*packload.Pack{officialPack(t, "claude")}
	o.registerHerdrAgent(packs, []string{"claude"})

	// Before any session id file exists, syncHerdrResume reports nothing.
	if o.syncHerdrResume() {
		t.Fatal("syncHerdrResume reported with no session id file")
	}

	resumeDir := filepath.Join(paths.WorkspaceStateDir(ws), herdrResumeDirName)
	if err := os.MkdirAll(resumeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	idFile := filepath.Join(resumeDir, "sesskey-1")
	if err := os.WriteFile(idFile, []byte("conv-abc-123\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if !o.syncHerdrResume() {
		t.Fatal("syncHerdrResume did not report valid session id")
	}
	// Duplicate sync with unchanged id reports nothing.
	if o.syncHerdrResume() {
		t.Fatal("syncHerdrResume re-reported unchanged session id")
	}
	// Updated id increments --seq.
	if err := os.WriteFile(idFile, []byte("conv-def-456\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !o.syncHerdrResume() {
		t.Fatal("syncHerdrResume did not report updated session id")
	}

	o.releaseHerdrAgent()

	// Session id file is cleaned up on release.
	if _, err := os.Lstat(idFile); !os.IsNotExist(err) {
		t.Errorf("expected session id file to be removed on release, lstat err = %v", err)
	}

	got := herdrCalls(*rec)
	wantSession1 := "herdr pane report-agent-session" + herdrID + " --seq 1 -- yolo --profile glm -- claude --resume conv-abc-123"
	wantSession2 := "herdr pane report-agent-session" + herdrID + " --seq 2 -- yolo --profile glm -- claude --resume conv-def-456"
	if !slices.Contains(got, wantSession1) {
		t.Errorf("missing first report-agent-session call:\ngot:  %q\nwant: %q", got, wantSession1)
	}
	if !slices.Contains(got, wantSession2) {
		t.Errorf("missing second report-agent-session call:\ngot:  %q\nwant: %q", got, wantSession2)
	}
}
