//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func readSelfProcs() ([]selfProc, error) {
	return readProcFS("/proc", uint64(os.Getpagesize()))
}

func readProcFS(procRoot string, pageSize uint64) ([]selfProc, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", procRoot, err)
	}
	totalMemBytes := readProcMemTotalBytes(filepath.Join(procRoot, "meminfo"))
	out := make([]selfProc, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(ent.Name())
		if err != nil || pid <= 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(procRoot, ent.Name(), "stat"))
		if err != nil {
			// Process exited mid-scan or unreadable; skip.
			continue
		}
		p, ok := parseProcStat(pid, string(data), pageSize, totalMemBytes)
		if !ok {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func parseProcStat(pid int, stat string, pageSize uint64, totalMemBytes uint64) (selfProc, bool) {
	openParen := strings.IndexByte(stat, '(')
	closeParen := strings.LastIndexByte(stat, ')')
	if openParen < 0 || closeParen <= openParen {
		return selfProc{}, false
	}
	comm := stat[openParen+1 : closeParen]
	rest := strings.TrimSpace(stat[closeParen+1:])
	fields := strings.Fields(rest)
	if len(fields) <= 21 {
		return selfProc{}, false
	}
	if fields[0] == "Z" {
		return selfProc{}, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return selfProc{}, false
	}
	rssPages, err := strconv.ParseInt(fields[21], 10, 64)
	if err != nil || rssPages < 0 {
		return selfProc{}, false
	}
	rssBytes := rssPages * int64(pageSize)
	return selfProc{
		PID:    pid,
		PPID:   ppid,
		RSSKiB: bytesToKiB(rssBytes),
		MemPct: calcMemPct(rssBytes, totalMemBytes),
		Comm:   comm,
	}, true
}

func readProcMemTotalBytes(meminfoPath string) uint64 {
	data, err := os.ReadFile(meminfoPath)
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(line, "MemTotal:"))
		if len(fields) == 0 {
			return 0
		}
		kib, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return 0
		}
		return kib * 1024
	}
	return 0
}
