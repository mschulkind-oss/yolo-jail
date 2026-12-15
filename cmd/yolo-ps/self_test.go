package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestSelfReportsCurrentProcessWithPositiveRSS(t *testing.T) {
	// --self must work even when host-processes is inert, ungranted, or has no endpoint.
	t.Setenv("YOLO_LOOPHOLE_INERT_HOST_PROCESSES", "the container backend admits no host service")
	t.Setenv("YOLO_LOOPHOLE_NO_GRANT_HOST_PROCESSES", "1")
	t.Setenv("YOLO_SERVICE_HOST_PROCESSES_ENDPOINT", "")

	var rc int
	stdout, stderr := captureStdio(t, func() {
		rc = runArgs([]string{"--self", "--format", "json", "--pid", strconv.Itoa(os.Getpid())})
	})
	if rc != 0 {
		t.Fatalf("yolo-ps --self --format json --pid %d exited %d\nstdout:\n%s\nstderr:\n%s",
			os.Getpid(), rc, stdout, stderr)
	}
	if stderr != "" {
		t.Errorf("unexpected stderr: %q", stderr)
	}
	var doc struct {
		Processes []selfProc `json:"processes"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, stdout)
	}
	if len(doc.Processes) != 1 {
		t.Fatalf("len(processes) = %d, want 1\n%s", len(doc.Processes), stdout)
	}
	got := doc.Processes[0]
	if got.PID != os.Getpid() {
		t.Errorf("pid = %d, want %d", got.PID, os.Getpid())
	}
	if got.PPID != os.Getppid() {
		t.Errorf("ppid = %d, want %d", got.PPID, os.Getppid())
	}
	if got.RSSKiB <= 0 {
		t.Errorf("rss_kib = %d, want > 0", got.RSSKiB)
	}
	if got.Comm == "" {
		t.Errorf("comm is empty")
	}
}

func TestSelfTableTreeWideAndPidFiltering(t *testing.T) {
	longComm := "abcdefghijklmnopqrstuvwxyz0123456789"
	sample := []selfProc{
		{PID: 30, PPID: 20, RSSKiB: 2048, MemPct: 0.2, Comm: "worker-b"},
		{PID: 10, PPID: 1, RSSKiB: 16384, MemPct: 1.5, Comm: longComm},
		{PID: 20, PPID: 10, RSSKiB: 4096, MemPct: 0.4, Comm: "worker-a"},
		{PID: 25, PPID: 10, RSSKiB: 1024, MemPct: 0.1, Comm: "postgres"},
	}
	read := func() ([]selfProc, error) {
		return append([]selfProc(nil), sample...), nil
	}

	t.Run("default table sorts by PID and truncates comm", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		rc := runSelfWith(&out, &errBuf, false, 0, false, "table", false, read)
		if rc != 0 || errBuf.Len() != 0 {
			t.Fatalf("rc=%d stderr=%q", rc, errBuf.String())
		}
		got := out.String()
		if !strings.Contains(got, "PID") || !strings.Contains(got, "%MEM") || !strings.Contains(got, "RSS") {
			t.Errorf("missing expected columns:\n%s", got)
		}
		if strings.Contains(got, longComm) {
			t.Errorf("comm was not truncated without --wide:\n%s", got)
		}
		if !strings.Contains(got, "abcdefghijklmnopqrstuvwxyz012...") {
			t.Errorf("missing truncated comm:\n%s", got)
		}
		if strings.Index(got, "10") > strings.Index(got, "30") {
			t.Errorf("rows not sorted by PID:\n%s", got)
		}
	})

	t.Run("wide preserves full comm", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		rc := runSelfWith(&out, &errBuf, false, 0, false, "table", true, read)
		if rc != 0 || errBuf.Len() != 0 {
			t.Fatalf("rc=%d stderr=%q", rc, errBuf.String())
		}
		if !strings.Contains(out.String(), longComm) {
			t.Errorf("--wide truncated comm:\n%s", out.String())
		}
	})

	t.Run("tree indents children under parent", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		rc := runSelfWith(&out, &errBuf, false, 0, true, "table", true, read)
		if rc != 0 || errBuf.Len() != 0 {
			t.Fatalf("rc=%d stderr=%q", rc, errBuf.String())
		}
		got := out.String()
		for _, want := range []string{"├─ worker-a", "│  └─ worker-b", "└─ postgres"} {
			if !strings.Contains(got, want) {
				t.Errorf("tree missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("pid filter match and miss", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		rc := runSelfWith(&out, &errBuf, true, 25, false, "json", false, read)
		if rc != 0 || errBuf.Len() != 0 {
			t.Fatalf("rc=%d stderr=%q", rc, errBuf.String())
		}
		var doc struct {
			Processes []selfProc `json:"processes"`
		}
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Processes) != 1 || doc.Processes[0].PID != 25 || doc.Processes[0].Comm != "postgres" {
			t.Errorf("unexpected pid match: %+v", doc.Processes)
		}

		out.Reset()
		errBuf.Reset()
		rc = runSelfWith(&out, &errBuf, true, 999999, false, "table", false, read)
		if rc != exitRuntime {
			t.Errorf("missing pid rc = %d, want %d", rc, exitRuntime)
		}
		if !strings.Contains(errBuf.String(), "999999") {
			t.Errorf("missing pid stderr = %q", errBuf.String())
		}
	})

	t.Run("reader error exits runtime", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		rc := runSelfWith(&out, &errBuf, false, 0, false, "table", false, func() ([]selfProc, error) {
			return nil, errors.New("boom")
		})
		if rc != exitRuntime || !strings.Contains(errBuf.String(), "boom") {
			t.Errorf("rc=%d stderr=%q", rc, errBuf.String())
		}
	})
}

func TestSelfInvalidFormatExits2(t *testing.T) {
	var rc int
	_, stderr := captureStdio(t, func() {
		rc = runArgs([]string{"--self", "--format", "yaml"})
	})
	if rc != 2 {
		t.Errorf("rc = %d, want 2", rc)
	}
	if !strings.Contains(stderr, `"table"`) || !strings.Contains(stderr, `"json"`) {
		t.Errorf("stderr = %q", stderr)
	}
}

func TestSelfDocsIncludesSelfFlag(t *testing.T) {
	var rc int
	stdout, stderr := captureStdio(t, func() {
		rc = runArgs([]string{"--docs", "--json"})
	})
	if rc != 0 || stderr != "" {
		t.Fatalf("rc=%d stderr=%q", rc, stderr)
	}
	if !strings.Contains(stdout, `"--self"`) {
		t.Errorf("--docs --json does not list --self:\n%s", stdout)
	}
}
