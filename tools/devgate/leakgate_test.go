package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestLeakGateDropsInheritedGOTMPDIR(t *testing.T) {
	t.Setenv("GOTMPDIR", "/var/tmp")
	var out, errb bytes.Buffer
	rc := runLeakGateCmd([]string{"sh", "-c", `
		test "${GOTMPDIR+set}" != set &&
		test -n "$TMPDIR" &&
		test "$TMPDIR" = "$TMP_LEAK_GATE_DIR"
	`}, &out, &errb)
	if rc != 0 {
		t.Fatalf("gated child must drop GOTMPDIR and retain private TMPDIR: exit %d (%s)", rc, errb.String())
	}
	if got := os.Getenv("GOTMPDIR"); got != "/var/tmp" {
		t.Errorf("parent GOTMPDIR = %q, want /var/tmp", got)
	}
}

func TestPrivateTmpBase(t *testing.T) {
	for _, tt := range []struct {
		name      string
		tmp       uint64
		varTmp    uint64
		tmpErr    error
		varTmpErr error
		want      string
	}{
		{name: "more space in var tmp", tmp: 10, varTmp: 20, want: "/var/tmp"},
		{name: "more space in tmp", tmp: 20, varTmp: 10, want: "/tmp"},
		{name: "tie", tmp: 10, varTmp: 10, want: "/tmp"},
		{name: "var tmp absent", tmp: 10, varTmpErr: os.ErrNotExist, want: "/tmp"},
		{name: "var tmp unwritable", tmp: 10, varTmp: 20, varTmpErr: os.ErrPermission, want: "/tmp"},
		{name: "tmp unwritable", tmpErr: os.ErrPermission, varTmp: 10, want: "/var/tmp"},
		{name: "neither usable", tmpErr: os.ErrNotExist, varTmpErr: os.ErrPermission, want: ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			available := func(dir string) (uint64, error) {
				switch dir {
				case "/tmp":
					return tt.tmp, tt.tmpErr
				case "/var/tmp":
					return tt.varTmp, tt.varTmpErr
				default:
					t.Fatalf("unexpected directory %q", dir)
					return 0, os.ErrNotExist
				}
			}
			if got := privateTmpBase(available); got != tt.want {
				t.Errorf("privateTmpBase = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAvailBytes(t *testing.T) {
	dir := t.TempDir()
	if _, err := availBytes(dir); err != nil {
		t.Fatalf("available space for writable directory: %v", err)
	}
	if _, err := availBytes(filepath.Join(dir, "missing")); !os.IsNotExist(err) {
		t.Errorf("missing directory error = %v, want not exist", err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := availBytes(file); err == nil {
		t.Error("regular file accepted as a writable directory")
	}
}
