package macosuser

// provisionperf.go reads the provisioning stage's step timings back into the launch's collector,
// the way bootperf.go does for the bootstrap (docs/design/macos-user-provision-perf.md §2.3,
// MPP-D3). The stage runs as the sandbox account in another process, so it appends one
// `<phase>\t<program>\t<duration_ms>\t<rc>` line per step to
// <workspace>/.yolo/logs/provision-perf.log (provision.ProvisionPerfLog) and the launcher records
// each as a completed child of the macos_user.provision span. Timing only: nothing here can
// refuse or change a launch.

import (
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/provision"
)

// provisionPerfPhases are the phases the stage writes, each the suffix of its span's name
// (macos_user.provision.<phase>).
var provisionPerfPhases = map[string]bool{
	"mise_install":     true,
	"tool_skills":      true,
	"bootstrap":        true,
	"launcher_install": true,
}

// clearProvisionPerf removes a previous stage's timings before this one runs and returns the path
// to read afterwards — "" when the collector records nothing or the stale file could not be
// removed, in which case nothing is read.
func clearProvisionPerf(deps Deps, workspace string) string {
	if !deps.Perf.Enabled() || deps.RemoveFile == nil || deps.ReadFile == nil || workspace == "" {
		return ""
	}
	p := provision.ProvisionPerfLog(workspace)
	if !deps.RemoveFile(p) {
		return ""
	}
	return p
}

// recordProvisionPerf records each valid line of the file at path as a child of parent, on
// success and failure alike. An empty path, an unreadable file and a malformed line are silent.
func recordProvisionPerf(deps Deps, parent *perf.Span, path string) {
	if path == "" || parent == nil || deps.ReadFile == nil {
		return
	}
	body, ok := deps.ReadFile(path)
	if !ok {
		return
	}
	for _, l := range parseProvisionPerf(body) {
		attrs := []perf.Attr{{Key: "phase", Value: l.Phase}}
		if l.Program != "" {
			attrs = append([]perf.Attr{{Key: "program", Value: l.Program}}, attrs...)
		}
		attrs = append(attrs, perf.Attr{Key: "rc", Value: strconv.Itoa(l.RC)})
		parent.RecordChild("macos_user.provision."+l.Phase, l.Dur, attrs...)
	}
}

type provisionPerfLine struct {
	Phase   string
	Program string // "" for a stage-wide step
	Dur     time.Duration
	RC      int
}

// parseProvisionPerf reads the stage's lines. A line that does not parse, names an unknown phase,
// or is a launcher_install with no program is dropped.
func parseProvisionPerf(body string) []provisionPerfLine {
	var out []provisionPerfLine
	for _, line := range strings.Split(body, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(f) != 4 || !provisionPerfPhases[f[0]] {
			continue
		}
		ms, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil || ms < 0 {
			continue
		}
		rc, err := strconv.Atoi(f[3])
		if err != nil {
			continue
		}
		prog := f[1]
		if prog == "-" {
			prog = ""
		}
		if (f[0] == "launcher_install") != (prog != "") {
			continue
		}
		out = append(out, provisionPerfLine{Phase: f[0], Program: prog, Dur: time.Duration(ms) * time.Millisecond, RC: rc})
	}
	return out
}
