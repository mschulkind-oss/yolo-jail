package entrypoint

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
)

func TestBootSnapshotCapturesListenersDaemonRosterAndLogsInBootLogOnly(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	root := t.TempDir()

	// Seed fixture /proc with port 8214 held by pid 4242 and a live daemon at pid 5151.
	writeHolderProc(t, root, "2016", 4242, "socat", "socat TCP-LISTEN:8214,bind=127.0.0.1 UNIX-CONNECT:/tmp/fwd.sock")
	pidDir := filepath.Join(root, "5151")
	if err := os.MkdirAll(pidDir, 0o755); err != nil {
		t.Fatalf("mkdir pid dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pidDir, "cmdline"), []byte("yolo-jaild\x00wire-bridge\x00"), 0o644); err != nil {
		t.Fatalf("write cmdline: %v", err)
	}
	withFixtureProc(t, root)

	// Seed endpoint file for wire-bridge (present) and absent path for dead-svc.
	epFile := filepath.Join(t.TempDir(), "wire-bridge.endpoint")
	if err := os.WriteFile(epFile, []byte("http://127.0.0.1:8214\n"), 0o644); err != nil {
		t.Fatalf("write endpoint: %v", err)
	}
	absentEP := filepath.Join(t.TempDir(), "dead-svc.endpoint")

	// Seed daemon logs (25 lines in wire-bridge.log so only the last 20 appear) + yolo-jaild.log.
	logDir := filepath.Join(home, filepath.FromSlash(paths.JailDaemonLogsRel()))
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("mkdir logDir: %v", err)
	}
	var wbLines strings.Builder
	for i := 1; i <= 25; i++ {
		fmt.Fprintf(&wbLines, "wb-line-%02d\n", i)
	}
	if err := os.WriteFile(filepath.Join(logDir, "wire-bridge.log"), []byte(wbLines.String()), 0o644); err != nil {
		t.Fatalf("write wire-bridge.log: %v", err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "dead-svc.log"), []byte("fatal: bind failed\n"), 0o644); err != nil {
		t.Fatalf("write dead-svc.log: %v", err)
	}
	if err := os.WriteFile(filepath.Join(logDir, supervisor.SupervisorLogName), []byte("2026-12-02 [yolo-jaild] supervisor starting\n"), 0o644); err != nil {
		t.Fatalf("write yolo-jaild.log: %v", err)
	}

	daemonsJSON := `[{"name":"wire-bridge","cmd":["yolo-jaild","wire-bridge"]},{"name":"dead-svc","cmd":["yolo-jaild","dead-svc"]}]`
	envMap := map[string]string{
		"YOLO_JAIL_DAEMONS":                 daemonsJSON,
		"YOLO_SERVICE_WIRE_BRIDGE_ENDPOINT": epFile,
		"YOLO_SERVICE_DEAD_SVC_ENDPOINT":    absentEP,
	}
	var termBuf, logBuf bytes.Buffer
	e := NewEnv(envMap)
	e.Home = home
	e.Workspace = ws
	e.Stderr = &termBuf
	e.LogOnly = &logBuf

	writeBootSnapshot(e)

	if termBuf.Len() != 0 {
		t.Errorf("boot snapshot leaked to terminal stderr: %q", termBuf.String())
	}
	got := logBuf.String()
	for _, want := range []string{
		"=== boot snapshot ===",
		"127.0.0.1:8214",
		"4242",
		"socat",
		"daemon roster:",
		"- wire-bridge: pid=5151;",
		"present, mtime=",
		"wb-line-06",
		"wb-line-25",
		"- dead-svc: not running;",
		"absent:",
		"fatal: bind failed",
		"log yolo-jaild.log (last 1 lines):",
		"supervisor starting",
		"=== end boot snapshot ===",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("boot snapshot missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "wb-line-05") {
		t.Errorf("boot snapshot included more than 20 lines of wire-bridge.log:\n%s", got)
	}
}

func TestBootSnapshotReportsEmptyDaemonRosterExplicitly(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	root := t.TempDir()
	withFixtureProc(t, root)

	var termBuf, logBuf bytes.Buffer
	e := NewEnv(nil)
	e.Home = home
	e.Workspace = ws
	e.Stderr = &termBuf
	e.LogOnly = &logBuf

	writeBootSnapshot(e)

	if termBuf.Len() != 0 {
		t.Errorf("boot snapshot wrote to terminal: %q", termBuf.String())
	}
	got := logBuf.String()
	if !strings.Contains(got, "daemon roster: none (YOLO_JAIL_DAEMONS unset or empty)") {
		t.Errorf("empty daemon roster was not stated explicitly:\n%s", got)
	}
}

func TestBootSnapshotDegradesCleanlyWhenProcUnreadable(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	withFixtureProc(t, filepath.Join(t.TempDir(), "does-not-exist"))

	var logBuf bytes.Buffer
	e := NewEnv(map[string]string{
		"YOLO_JAIL_DAEMONS": `[{"name":"wire-bridge","cmd":["yolo-jaild","wire-bridge"]}]`,
	})
	e.Home = home
	e.Workspace = ws
	e.LogOnly = &logBuf

	writeBootSnapshot(e)

	got := logBuf.String()
	for _, want := range []string{
		"listening sockets: UNAVAILABLE",
		"daemon roster:",
		"- wire-bridge: pid=unknown",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("snapshot with unreadable /proc missing %q:\n%s", want, got)
		}
	}
}

func TestBootSnapshotTruncatesAt64KiBWithExplicitMarkerAndKeepsListenersFirst(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	root := t.TempDir()
	writeHolderProc(t, root, "2016", 4242, "socat", "socat TCP-LISTEN:8214")
	withFixtureProc(t, root)

	// Create 4 daemons each with 20 lines of 2 KiB (> 160 KiB total) to force truncation.
	logDir := filepath.Join(home, filepath.FromSlash(paths.JailDaemonLogsRel()))
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatalf("mkdir logDir: %v", err)
	}
	bigLine := strings.Repeat("x", 2048) + "\n"
	bigLog := strings.Repeat(bigLine, 20)
	var specs []string
	for i := 0; i < 4; i++ {
		name := "svc-" + strconv.Itoa(i)
		if err := os.WriteFile(filepath.Join(logDir, name+".log"), []byte(bigLog), 0o644); err != nil {
			t.Fatalf("write %s.log: %v", name, err)
		}
		specs = append(specs, fmt.Sprintf(`{"name":%q,"cmd":["yolo-jaild",%q]}`, name, name))
	}
	daemonsJSON := "[" + strings.Join(specs, ",") + "]"

	var logBuf bytes.Buffer
	e := NewEnv(map[string]string{"YOLO_JAIL_DAEMONS": daemonsJSON})
	e.Home = home
	e.Workspace = ws
	e.LogOnly = &logBuf

	writeBootSnapshot(e)

	got := logBuf.String()
	if len(got) > bootSnapshotMaxBytes {
		t.Errorf("boot snapshot exceeded 64 KiB cap: got %d bytes", len(got))
	}
	if !strings.Contains(got, "[boot snapshot truncated at 65536 bytes]") {
		t.Errorf("truncated boot snapshot missing explicit truncation marker")
	}
	if !strings.Contains(got, "127.0.0.1:8214") {
		t.Errorf("listener inventory was lost under truncation (must be written first)")
	}
}

// TestBootSnapshotWiredOnRefusalAndNotHealthyBoot pins DB-D2 at boot.go's production call sites.
func TestBootSnapshotWiredOnRefusalAndNotHealthyBoot(t *testing.T) {
	src, err := os.ReadFile("boot.go")
	if err != nil {
		t.Fatalf("read boot.go: %v", err)
	}
	text := string(src)
	snap := strings.Index(text, "\t\twriteBootSnapshot(e)")
	finErr := strings.Index(text, "\t\tblog.finish(err)")
	finNil := strings.Index(text, "\tblog.finish(nil)")
	if snap < 0 {
		t.Fatal("boot.go does not call writeBootSnapshot(e)")
	}
	if !(snap < finErr) {
		t.Errorf("writeBootSnapshot(e) (pos %d) must precede blog.finish(err) (pos %d)", snap, finErr)
	}
	if strings.Count(text, "writeBootSnapshot(e)") != 1 || snap > finNil {
		t.Errorf("writeBootSnapshot(e) must run only on the refusal path, not on healthy boot (finNil=%d)", finNil)
	}
}

func TestBootLogHeaderRecordsJailDiagEnv(t *testing.T) {
	ws := t.TempDir()
	e := NewEnv(map[string]string{paths.JailDiagEnv: "1"})
	e.Home = t.TempDir()
	e.Workspace = ws
	var term bytes.Buffer
	blog := attachBootLog(e, &term)
	blog.finish(nil)

	raw, err := os.ReadFile(BootLogPath(ws))
	if err != nil {
		t.Fatalf("read boot.log: %v", err)
	}
	if !strings.Contains(string(raw), paths.JailDiagEnv+"=1") {
		t.Errorf("boot.log header missing %s=1:\n%s", paths.JailDiagEnv, string(raw))
	}
}

func TestNoteSelectionClearsEchoesToStderrOnlyUnderJailDiag(t *testing.T) {
	surface := manifest.Surface{Agent: "pi", Name: "settings"}
	cleared := []agentcfg.SelectionClear{{Key: "defaultModel", Value: "claude-opus"}}

	t.Run("default writes boot.log only", func(t *testing.T) {
		var term, logBuf bytes.Buffer
		e := NewEnv(nil)
		e.Home = t.TempDir()
		e.Workspace = t.TempDir()
		e.Stderr = &term
		e.LogOnly = &logBuf
		noteSelectionClears(e, surface, cleared)

		if term.Len() != 0 {
			t.Errorf("noteSelectionClears printed to terminal without %s: %q", paths.JailDiagEnv, term.String())
		}
		if !strings.Contains(logBuf.String(), "selection: cleared pi/settings defaultModel") {
			t.Errorf("noteSelectionClears did not write to boot.log: %q", logBuf.String())
		}
	})

	t.Run("YOLO_JAIL_DIAG=1 echoes to stderr", func(t *testing.T) {
		var term, logBuf bytes.Buffer
		e := NewEnv(map[string]string{paths.JailDiagEnv: "1"})
		e.Home = t.TempDir()
		e.Workspace = t.TempDir()
		e.Stderr = &term
		e.LogOnly = &logBuf
		noteSelectionClears(e, surface, cleared)

		if !strings.Contains(term.String(), "selection: cleared pi/settings defaultModel") {
			t.Errorf("noteSelectionClears did not echo to stderr under %s=1: %q", paths.JailDiagEnv, term.String())
		}
	})
}

func TestSupervisorReuseNoticeIsAlwaysOnInBootLogWithoutVerboseOrTiming(t *testing.T) {
	// Point supervisorPIDFile at a temp file holding our own PID so anyJailDaemonSupervisorAlive() is true.
	pidFile := filepath.Join(t.TempDir(), "supervisor.pid")
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}
	orig := supervisorPIDFile
	supervisorPIDFile = pidFile
	t.Cleanup(func() { supervisorPIDFile = orig })

	var term, logBuf bytes.Buffer
	e := NewEnv(map[string]string{
		"YOLO_JAIL_DAEMONS": `[{"name":"wire-bridge","cmd":["yolo-jaild","wire-bridge"]}]`,
	})
	e.Home = t.TempDir()
	e.Workspace = t.TempDir()
	e.Stderr = &term
	e.LogOnly = &logBuf

	if err := startJailDaemonSupervisor(e, false); err != nil {
		t.Fatalf("startJailDaemonSupervisor: %v", err)
	}
	if term.Len() != 0 {
		t.Errorf("supervisor reuse printed to terminal: %q", term.String())
	}
	if !strings.Contains(logBuf.String(), "reusing the live in-jail daemon supervisor") {
		t.Errorf("supervisor reuse missing from boot.log: %q", logBuf.String())
	}
}

func TestRuntimeDoesNotReadHostVerboseEnv(t *testing.T) {
	src, err := os.ReadFile("runtime.go")
	if err != nil {
		t.Fatalf("read runtime.go: %v", err)
	}
	if strings.Contains(string(src), "VerboseEnv") {
		t.Error("runtime.go still references paths.VerboseEnv (dead conjunct, DB-D1)")
	}
}
