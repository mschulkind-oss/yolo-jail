//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseProcStatHandlesSpacesAndParens(t *testing.T) {
	// Field 4 = ppid (100), field 24 = rss pages (256 -> 1024 KiB at 4 KiB page size).
	stat := "4242 (Web Content (1)) S 100 100 100 0 -1 4194304 10 0 0 0 1 2 0 0 20 0 1 0 12345 10485760 256 18446744073709551615 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0"
	p, ok := parseProcStat(4242, stat, 4096, 1024*1024*1024)
	if !ok {
		t.Fatal("parseProcStat returned ok=false")
	}
	if p.PID != 4242 || p.PPID != 100 || p.RSSKiB != 1024 || p.Comm != "Web Content (1)" {
		t.Errorf("got %+v", p)
	}
	if p.MemPct <= 0 {
		t.Errorf("MemPct = %v, want > 0", p.MemPct)
	}

	zombie := "4243 (defunct) Z 100 100 100 0 -1 4194304 10 0 0 0 1 2 0 0 20 0 1 0 12345 0 0 0"
	if _, ok := parseProcStat(4243, zombie, 4096, 1024*1024*1024); ok {
		t.Errorf("zombie process should be skipped")
	}
}

func TestReadProcFSReadsSyntheticProc(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "meminfo"), []byte("MemTotal:        1048576 kB\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "123"), 0o700); err != nil {
		t.Fatal(err)
	}
	stat := "123 (postgres) S 1 1 1 0 -1 4194304 10 0 0 0 1 2 0 0 20 0 1 0 12345 10485760 512 0"
	if err := os.WriteFile(filepath.Join(root, "123", "stat"), []byte(stat), 0o600); err != nil {
		t.Fatal(err)
	}
	procs, err := readProcFS(root, 4096)
	if err != nil {
		t.Fatalf("readProcFS: %v", err)
	}
	if len(procs) != 1 || procs[0].PID != 123 || procs[0].RSSKiB != 2048 || procs[0].Comm != "postgres" {
		t.Fatalf("got %+v", procs)
	}
}
