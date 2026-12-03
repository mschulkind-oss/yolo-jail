package entrypoint

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/listeners"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
)

const (
	// bootSnapshotMaxBytes is the hard ceiling for one boot snapshot (64 KiB,
	// docs/reference/diagnostics-past-the-boundary.md DB-D2).
	bootSnapshotMaxBytes = 65536

	// bootSnapshotLogTailLines is the number of trailing lines included from each daemon
	// log and from yolo-jaild.log.
	bootSnapshotLogTailLines = 20

	// bootSnapshotTruncMarker is appended whenever the snapshot exceeds bootSnapshotMaxBytes,
	// so a reader never mistakes a truncated dump for a complete one.
	bootSnapshotTruncMarker = "\n[boot snapshot truncated at 65536 bytes]\n"

	// bootSnapshotReadTailBytes caps how many bytes are read from the end of any single log
	// file when extracting its last bootSnapshotLogTailLines lines.
	bootSnapshotReadTailBytes = 64 * 1024
)

// writeBootSnapshot writes an always-on, bounded diagnostic snapshot to boot.log (e.LogOnly,
// never the terminal) right before blog.finish(err) closes it on a refused boot or readiness
// failure (docs/reference/diagnostics-past-the-boundary.md DB-D2).
//
// Non-fatal by construction: every component degrades to one explanatory line on error, takes
// no locks, performs no retries, and spawns no subprocesses.
func writeBootSnapshot(e *Env) {
	if e == nil || e.LogOnly == nil {
		return
	}
	body := renderBootSnapshot(e)
	if len(body) > bootSnapshotMaxBytes {
		cut := bootSnapshotMaxBytes - len(bootSnapshotTruncMarker)
		if cut < 0 {
			cut = 0
		}
		body = body[:cut] + bootSnapshotTruncMarker
	}
	_, _ = io.WriteString(e.LogOnly, body)
}

func renderBootSnapshot(e *Env) string {
	var b strings.Builder
	b.WriteString("=== boot snapshot ===\n")

	// 1. Listener inventory FIRST so truncation loses the least valuable component.
	snap := collectBootSnapshotListeners()
	b.WriteString(listeners.Render(snap))

	// 2. Daemon roster (YOLO_JAIL_DAEMONS + yolo-jaild.log).
	writeDaemonRoster(&b, e)

	// 3. Boundary delta — bootLogFacts is already at the head of boot.log; nothing changes
	// after header write today, so this section starts empty and exists to be extended.

	b.WriteString("=== end boot snapshot ===\n")
	return b.String()
}

func collectBootSnapshotListeners() listeners.Snapshot {
	if procRoot == listeners.ProcRoot && !listeners.Supported() {
		return listeners.Collect()
	}
	return listeners.CollectFrom(listeners.DirSource(procRoot), listeners.Options{})
}

func writeDaemonRoster(b *strings.Builder, e *Env) {
	specs := supervisor.ParseEnv(e.Getenv("YOLO_JAIL_DAEMONS"))
	logDir := filepath.Join(e.Home, filepath.FromSlash(paths.JailDaemonLogsRel()))

	if len(specs) == 0 {
		b.WriteString("daemon roster: none (YOLO_JAIL_DAEMONS unset or empty)\n")
	} else {
		b.WriteString("daemon roster:\n")
		pidMap, procErr := findLiveDaemonPIDs(specs)
		for _, spec := range specs {
			var pidText string
			switch {
			case procErr != nil:
				pidText = "pid=unknown (" + procErr.Error() + ")"
			case len(pidMap[spec.Name]) > 0:
				parts := make([]string, len(pidMap[spec.Name]))
				for i, p := range pidMap[spec.Name] {
					parts[i] = strconv.Itoa(p)
				}
				pidText = "pid=" + strings.Join(parts, ",")
			default:
				pidText = "not running"
			}

			epEnv := paths.ServiceEnvVarPrefix +
				strings.ToUpper(strings.ReplaceAll(spec.Name, "-", "_")) +
				paths.ServiceEnvVarSuffix
			epPath := e.Getenv(epEnv)
			var epText string
			if epPath == "" {
				epText = "endpoint=unset"
			} else if info, err := os.Stat(epPath); err != nil {
				epText = fmt.Sprintf("endpoint=%s (absent: %v)", epPath, err)
			} else {
				epText = fmt.Sprintf("endpoint=%s (present, mtime=%s)", epPath, info.ModTime().UTC().Format(time.RFC3339))
			}

			fmt.Fprintf(b, "  - %s: %s; %s\n", spec.Name, pidText, epText)
			writeLogTail(b, "    ", spec.Name+".log", filepath.Join(logDir, spec.Name+".log"), false)
		}
	}

	// Include yolo-jaild.log tail whenever present (DB-D5).
	supLog := filepath.Join(logDir, supervisor.SupervisorLogName)
	if _, err := os.Stat(supLog); err == nil {
		writeLogTail(b, "  ", supervisor.SupervisorLogName, supLog, true)
	}
}

func findLiveDaemonPIDs(specs []supervisor.Spec) (map[string][]int, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]int, len(specs))
	selfPID := os.Getpid()
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == selfPID {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join(procRoot, entry.Name(), "cmdline"))
		if err != nil || len(cmdline) == 0 {
			continue
		}
		argv := strings.Split(strings.TrimSuffix(string(cmdline), "\x00"), "\x00")
		for _, spec := range specs {
			if daemonCommandMatches(argv, spec.Cmd) {
				out[spec.Name] = append(out[spec.Name], pid)
				break
			}
		}
	}
	return out, nil
}

func writeLogTail(b *strings.Builder, indent, label, path string, omitMissing bool) {
	lines, err := readLastLines(path, bootSnapshotLogTailLines)
	if err != nil {
		if omitMissing && os.IsNotExist(err) {
			return
		}
		fmt.Fprintf(b, "%slog %s: unavailable (%v)\n", indent, label, err)
		return
	}
	if len(lines) == 0 {
		fmt.Fprintf(b, "%slog %s: (empty)\n", indent, label)
		return
	}
	fmt.Fprintf(b, "%slog %s (last %d lines):\n", indent, label, len(lines))
	for _, line := range lines {
		fmt.Fprintf(b, "%s  %s\n", indent, line)
	}
}

func readLastLines(path string, maxLines int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size == 0 {
		return nil, nil
	}
	offset := int64(0)
	if size > bootSnapshotReadTailBytes {
		offset = size - bootSnapshotReadTailBytes
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return nil, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, bootSnapshotReadTailBytes))
	if err != nil {
		return nil, err
	}
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return nil, nil
	}
	lines := strings.Split(text, "\n")
	if offset > 0 && len(lines) > 1 {
		// Drop the partial first line when we seeked mid-file.
		lines = lines[1:]
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines, nil
}
