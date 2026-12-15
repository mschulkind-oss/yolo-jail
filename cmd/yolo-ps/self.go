package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// selfProc is one same-sandbox (or same-container) process's identity and resident memory.
type selfProc struct {
	PID    int     `json:"pid"`
	PPID   int     `json:"ppid"`
	RSSKiB int64   `json:"rss_kib"`
	MemPct float64 `json:"pmem"`
	Comm   string  `json:"comm"`
}

// selfProcReader is the OS-specific process/memory reader, swappable in tests.
var selfProcReader = readSelfProcs

func runSelf(stdout, stderr io.Writer, pidSet bool, pid int, tree bool, format string, wide bool) int {
	return runSelfWith(stdout, stderr, pidSet, pid, tree, format, wide, selfProcReader)
}

func runSelfWith(stdout, stderr io.Writer, pidSet bool, pid int, tree bool, format string, wide bool, read func() ([]selfProc, error)) int {
	procs, err := read()
	if err != nil {
		fmt.Fprintf(stderr, "yolo-ps: cannot read local process memory: %v\n", err)
		return exitRuntime
	}

	sort.Slice(procs, func(i, j int) bool {
		return procs[i].PID < procs[j].PID
	})

	if pidSet {
		var matched []selfProc
		for _, p := range procs {
			if p.PID == pid {
				matched = append(matched, p)
				break
			}
		}
		if len(matched) == 0 {
			fmt.Fprintf(stderr, "yolo-ps: pid %d not found in this sandbox.\n", pid)
			return exitRuntime
		}
		procs = matched
	}

	if format == "json" {
		if procs == nil {
			procs = []selfProc{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(struct {
			Processes []selfProc `json:"processes"`
		}{Processes: procs}); err != nil {
			fmt.Fprintf(stderr, "yolo-ps: failed to encode json: %v\n", err)
			return exitRuntime
		}
		return 0
	}

	renderSelfTable(stdout, procs, tree, wide)
	return 0
}

func renderSelfTable(w io.Writer, procs []selfProc, tree bool, wide bool) {
	fmt.Fprintf(w, "%7s %7s %6s %10s  %s\n", "PID", "PPID", "%MEM", "RSS", "COMM")
	if tree {
		for _, row := range buildSelfTree(procs) {
			comm := row.prefix + formatSelfComm(row.proc.Comm, wide)
			fmt.Fprintf(w, "%7d %7d %6.1f %10d  %s\n",
				row.proc.PID, row.proc.PPID, row.proc.MemPct, row.proc.RSSKiB, comm)
		}
		return
	}
	for _, p := range procs {
		fmt.Fprintf(w, "%7d %7d %6.1f %10d  %s\n",
			p.PID, p.PPID, p.MemPct, p.RSSKiB, formatSelfComm(p.Comm, wide))
	}
}

func formatSelfComm(comm string, wide bool) string {
	const maxComm = 32
	if wide || len(comm) <= maxComm {
		return comm
	}
	return comm[:maxComm-3] + "..."
}

type selfTreeRow struct {
	proc   selfProc
	prefix string
}

func buildSelfTree(procs []selfProc) []selfTreeRow {
	byPID := make(map[int]selfProc, len(procs))
	children := make(map[int][]selfProc, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	var roots []selfProc
	for _, p := range procs {
		if p.PPID != p.PID {
			if _, ok := byPID[p.PPID]; ok {
				children[p.PPID] = append(children[p.PPID], p)
				continue
			}
		}
		roots = append(roots, p)
	}
	var out []selfTreeRow
	var walk func(p selfProc, indent string, isLast bool, isRoot bool)
	walk = func(p selfProc, indent string, isLast bool, isRoot bool) {
		var prefix string
		var childIndent string
		if isRoot {
			prefix = ""
			childIndent = ""
		} else if isLast {
			prefix = indent + "└─ "
			childIndent = indent + "   "
		} else {
			prefix = indent + "├─ "
			childIndent = indent + "│  "
		}
		out = append(out, selfTreeRow{proc: p, prefix: prefix})
		kids := children[p.PID]
		for i, k := range kids {
			walk(k, childIndent, i == len(kids)-1, false)
		}
	}
	for i, r := range roots {
		walk(r, "", i == len(roots)-1, true)
	}
	return out
}

func calcMemPct(rssBytes int64, totalMemBytes uint64) float64 {
	if totalMemBytes == 0 || rssBytes <= 0 {
		return 0
	}
	return float64(rssBytes) * 100.0 / float64(totalMemBytes)
}

func bytesToKiB(b int64) int64 {
	if b <= 0 {
		return 0
	}
	return (b + 1023) / 1024
}

func commFromBytes(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return strings.TrimSpace(string(b[:i]))
		}
	}
	return strings.TrimSpace(string(b))
}
