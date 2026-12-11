// Package hostprocesses is the allowlisted host-process viewer daemon. It
// answers ps-style requests from the jail against the process names this launch's
// grant file grants (grants.go), via internal/hostservice (the frame-protocol server).
// Frozen contracts: the DEFAULT_FIELDS, the list/tree/pid mode argv + allowlist
// construction, and the exit codes (64 no grant, or a pid whose name the grant does
// not cover; 2 bad-mode/bad-pid). Each holds per ps dialect: the GNU argv below is
// unchanged, and the BSD arm has its own (see "Two ps dialects").
//
// # Two ps dialects, chosen by the host's OS
//
// The daemon runs the HOST's own `ps`, and a Linux host and a Mac have different ones.
// GNU procps, which this daemon was written against, selects by name with `-C`, draws
// a tree with `--forest`, and names a pid in /proc/<pid>/comm. BSD ps on darwin has
// none of the three (the manifest records `ps -C bash` failing with `ps: illegal
// argument: bash` on macOS 25.5, and there is no /proc). So the BSD arm asks ps only
// for what every BSD ps has, `-ax`, `-o` and `-p`, and does the selecting and the
// tree drawing in Go:
//
//   - list: one `ps -ax -o pid=,ucomm=` snapshot, matched against the allowlist here,
//     then `ps -o <fields> -p <pid,…>` through ExecAllowlisted with exactly those
//     pids on the allowlist (handleListBSD).
//   - pid: the name comes from `ps -o ucomm= -p <pid>` instead of /proc/<pid>/comm.
//   - tree: handleTreeBSD.
//
// Every snapshot is read against a name-free `ps -ax -o pid=` taken just before it,
// because BSD ps prints a process's name raw, and a name holding a newline can forge a
// row for another pid (bsdSnapshot).
//
// Which arm runs is hostOS, which is runtime.GOOS unless a test sets it, and
// BuildHandler reads it once. So a Linux test drives the BSD arm against a fake ps,
// and that arm is compiled, vetted and tested on every platform rather than only on
// the one it serves.
//
// # On darwin a granted name is matched against `ucomm`
//
// An implementation decision, taken under the maintainer's 2026-10-04 delegation
// ("make them and build it … adjust later"); reversible. A granted `view` value is a comm
// name: on Linux, the kernel's task name, at most 15 bytes, which is what
// /proc/<pid>/comm holds. darwin's counterpart is the process's accounting name,
// `p_comm`, at most 16 bytes (MAXCOMLEN), which BSD ps prints as `ucomm`. BSD `comm`
// has the same keyword but not the same meaning. macOS's ps (adv_cmds, print.c
// `just_command`) prints the process's argv[0], which is a full path whenever the
// process was started by one (`/bin/sleep` where ucomm says `sleep`, which
// bsdps_darwin_test.go asserts), and `(<p_comm>)` when ps may not read the process's
// arguments. Matching on it would make the same program match or miss depending on
// how it was started and by whom.
//
// Each mode compares names the way its GNU twin does. GNU list mode selects with `-C`,
// which matches a name of 15 bytes or more on its first 15 (procps-ng 4.0.7, measured
// 2026-10-04: `-C abcdefghijklmnoZZZ` finds a process whose comm is `abcdefghijklmno`),
// so BSD list mode compares the first 15 bytes of both names (listName). A name written
// for Linux list mode therefore finds the same program on a Mac, and so do the full
// program name and the 16 bytes a Mac's ps shows: `chrome-devtools`,
// `chrome-devtools-` and `chrome-devtools-mcp` all find the program whose ucomm is
// `chrome-devtools-`. Pid and tree mode compare the whole name on both, as Linux
// compares /proc/<pid>/comm, so there a long name is written as the host's kernel cut
// it: 15 bytes on Linux, 16 on a Mac. A program that names itself differently on the
// two (node's Linux task name is `MainThread`) needs both names.
//
// For the same reason a `comm` in `fields` is DISPLAYED as `ucomm` on darwin
// (bsdFields), so the column shows the name the allowlist matched, the short name
// Linux shows, rather than a path. Every other field passes through verbatim: `fields`
// is a list of the host ps's own `-o` keywords, and every default exists in both.
//
// # The settings are FROZEN at launch; the grant is the gate's
//
// This daemon used to open the raw workspace `yolo-jail.jsonc` itself, from an
// inherited cwd, ON EVERY REQUEST — which is the only reason editing
// `host_processes.visible` took effect without a restart. That affordance is real
// and it is indistinguishable from the hole: the same property let an AGENT widen
// its own allowlist mid-session, with no launch and therefore no config-approval
// gate, and the config diff was not in that causal path at all.
//
// It now reads ONE file: the grant file yolo writes at launch, holding the settings
// validated against the loophole manifest's declarations (docs/reference/pack-system.md
// OQ-K3) and the reserved `grants` block. The settings (`fields`) are read ONCE, at
// startup. The allowlist is the block's granted `view` values, re-read per request
// (grants.go), and only the launch's gate and `yolo config apply` write that block, so
// widening what yolo-ps may show still goes through the approval gate.
//
// The daemon therefore never parses a config file, never knows where the workspace
// is, and never sees a key it was not handed. What it reads is a flat JSON object
// of already-validated values.
package hostprocesses

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/json5"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/pytext"
)

var DefaultFields = []string{"pid", "comm", "args", "etime", "%cpu", "%mem", "rss"}

// hostOS names the OS whose ps the daemon drives: runtime.GOOS, unless a test sets it
// to drive the other arm. BuildHandler and SelfCheck read it; nothing else may.
var hostOS = runtime.GOOS

// dialect is which ps the daemon speaks.
type dialect int

const (
	gnuPS dialect = iota // GNU procps, on Linux
	bsdPS                // BSD ps, on darwin
)

// dialectFor maps a GOOS to its ps. Only darwin is BSD: yolo runs host daemons on
// Linux and darwin alone, and Linux's is the dialect this daemon was written against.
func dialectFor(goos string) dialect {
	if goos == "darwin" {
		return bsdPS
	}
	return gnuPS
}

// psDeadlineSeconds bounds the ps runs the daemon parses itself outside tree mode
// (treeDeadlineSeconds), TOGETHER rather than each: BSD list mode's name-free listing,
// snapshot and header query share one 30-second context, as do the self-check's probes,
// and BSD pid mode's one lookup has its own. So a timeout names the ps that was running
// when the shared deadline passed, which may itself have run for less. The ps whose
// output ExecAllowlisted streams gets its own 30 seconds.
const psDeadlineSeconds = 30

// bsdListSnapshotArgv is the one question the BSD list mode asks about EVERY process:
// its pid and its name, and nothing else. The name is last because a ucomm may contain
// spaces, so it can only be read as the rest of the line.
var bsdListSnapshotArgv = []string{"ps", "-ax", "-o", "pid=,ucomm="}

// bsdPidListArgv lists every process by its pid ALONE: a column of numbers, which no
// process can write into, so it is the one BSD answer a process name cannot forge. Every
// snapshot is read against it (bsdSnapshot).
var bsdPidListArgv = []string{"ps", "-ax", "-o", "pid="}

// gnuCommMatchLen is how many leading bytes GNU `-C` compares: the 15 a Linux task name
// keeps (TASK_COMM_LEN less its NUL). BSD list mode compares the same (listName).
const gnuCommMatchLen = 15

// listName is a name as list mode compares it, on BSD: its first gnuCommMatchLen bytes,
// which is how GNU `-C` compares a name with a comm (see the package comment). Both the
// allowlisted name and the process's ucomm go through it.
func listName(name string) string {
	if len(name) > gnuCommMatchLen {
		return name[:gnuCommMatchLen]
	}
	return name
}

// Config is the resolved settings this daemon runs on.
type Config struct {
	Fields []string
	// grantPath is the grant file, re-read at every request for the `view` grant
	// (grants.go). Empty, or a file with no `grants` block, grants nothing.
	grantPath string
}

// disabled is the default-fields Config for a settings file that is absent, unreadable
// or malformed: the handler then finds no grant in it (grants.go), so every request is
// refused with the not_allowed text. The alternative — refusing to start — would turn
// a transient read failure into a launch that fails with the daemon's readiness probe
// rather than with a sentence naming the next step.
func disabled(grantPath string) Config {
	return Config{Fields: append([]string(nil), DefaultFields...), grantPath: grantPath}
}

// LoadSettings reads the grant file yolo wrote for this loophole: a JSON object of
// already-validated values, keyed by the names the manifest declares, plus the
// reserved `grants` block, which BuildHandler's handler re-reads per request.
//
// It does NOT parse a yolo-jail.jsonc and does not know one exists. Every value here
// was type-checked against the manifest declaration before it was written, so this
// read is defensive rather than validating: anything of the wrong shape falls back
// to the same place an absent key does.
//
// `fields` falls back to DefaultFields when absent OR EMPTY, which is the one place
// an empty list is not taken literally — an empty `ps -o` column list is not a
// narrower view, it is a broken invocation.
func LoadSettings(settingsPath string) Config {
	cfg, _ := loadSettings(settingsPath)
	return cfg
}

// loadSettings is LoadSettings plus the DIAGNOSIS the health check needs and the
// daemon must not have.
//
// The daemon collapses every failure to `disabled()` on purpose: a running daemon
// with no readable grant has no basis for showing anything, and branching on why
// would only give it more ways to be wrong. `yolo check` has the opposite need — it
// exists to tell a human what is wrong — and the two cases it must not confuse are
// "no jail has launched this loophole yet", which is the normal state of a fresh
// machine, and "the file is there and does not parse", which is a real fault.
//
// ok is false only for the second. A MISSING file returns ok=true with the
// fail-closed Config, because absence is not a failure of anything.
func loadSettings(settingsPath string) (cfg Config, ok bool) {
	if settingsPath == "" {
		return disabled(""), true
	}
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return disabled(settingsPath), true
	}
	decoded, err := json5.Decode(data)
	if err != nil {
		return disabled(settingsPath), false
	}
	root, isMap := decoded.(*jsonx.OrderedMap)
	if !isMap {
		return disabled(settingsPath), false
	}
	// The block, re-read per request, is the allowlist (grants.go). A file with no
	// block grants nothing; one whose block does not read is a fault yolo check
	// reports, and the daemon refuses every request with it.
	ok = true
	if _, grants := root.Get(loopholegrant.ReservedKey); grants {
		_, err := grantBlockAt(settingsPath)
		ok = err == nil
	}
	return Config{
		Fields:    strListOrDefault(root, "fields", DefaultFields),
		grantPath: settingsPath,
	}, ok
}

// strListOrDefault returns the string elements of m[key], defaulting to def.
// The default applies to the RAW value, so an absent/empty/non-list value →
// def (then filtered, a no-op); a NON-EMPTY list → filtered to its str
// elements (which may be []).
func strListOrDefault(m *jsonx.OrderedMap, key string, def []string) []string {
	var raw []any
	if m != nil {
		if v, ok := m.Get(key); ok && v != nil {
			if arr, ok := v.([]any); ok {
				raw = arr
			}
		}
	}
	// empty/absent/non-list raw -> use the default.
	if len(raw) == 0 {
		raw = make([]any, len(def))
		for i, d := range def {
			raw[i] = d
		}
	}
	out := []string{}
	for _, e := range raw {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// BuildHandler returns the hostservice.Handler for an ALREADY-RESOLVED config.
//
// The settings are closed over once, at startup, from the grant file yolo wrote at
// launch (see the package comment for what that trades away and why). The one thing
// a request re-reads is that file's `grants` block, which only the gate writes.
func BuildHandler(cfg Config) hostservice.Handler {
	fields := append([]string(nil), cfg.Fields...)
	// Read once, like the allowlist: a handler never changes dialect or deadline mid-life.
	d := dialectFor(hostOS)
	treeSecs := treeDeadlineSeconds
	grantPath := cfg.grantPath
	return func(s *hostservice.Session) {
		// mode = str(request["mode"] or "list"). A truthy NON-string (e.g. 5,
		// {...}) is stringified and falls through to the unknown-mode exit-2
		// branch — it must NOT silently run list mode. Falsy (absent, "", 0,
		// null, false, []) -> "list".
		mode := pyStrOrList(func() (any, bool) { return s.Get("mode") })

		// The granted names are the allowlist, read afresh for this request
		// (grants.go). No grant refuses before ps runs, naming the next step.
		visible, notCovered, refused := grantedNames(grantPath)
		if refused != "" {
			s.Stderr(refused)
			s.Exit(exitNoGrant)
			return
		}

		format, wide, bad := requestOptions(s)
		if bad != "" {
			s.Stderr(bad)
			s.Exit(2)
			return
		}
		if format == formatJSON {
			switch mode {
			case "list", "tree", "pid":
				handleJSON(s, mode, visible, fields, d, treeSecs, notCovered)
				return
			}
		}

		switch mode {
		case "list":
			handleList(s, visible, fields, d, wide)
		case "tree":
			handleTree(s, visible, d, treeSecs, wide)
		case "pid":
			handlePid(s, visible, fields, d, notCovered, wide)
		default:
			s.Stderr("unknown mode: " + pytext.Repr(mode) + "\n")
			s.Exit(2)
		}
	}
}

// The two optional request keys beside "mode" (YP-D2): "format" and "wide".
const (
	formatTable = "table"
	formatJSON  = "json"
)

// requestOptions reads the optional "format" (absent, null or "" is table; "table" or
// "json") and "wide" (absent or null is false; a boolean). bad is the stderr text for a
// value of any other type or spelling, naming the valid ones; the caller exits 2.
func requestOptions(s *hostservice.Session) (format string, wide bool, bad string) {
	format = formatTable
	if v, ok := s.Get("format"); ok && v != nil {
		str, isStr := v.(string)
		switch {
		case isStr && (str == "" || str == formatTable):
		case isStr && str == formatJSON:
			format = formatJSON
		default:
			return "", false, "unknown format: " + pytext.Repr(pyStr(v)) + " (expected \"table\" or \"json\")\n"
		}
	}
	if v, ok := s.Get("wide"); ok && v != nil {
		b, isBool := v.(bool)
		if !isBool {
			return "", false, "invalid wide: " + pytext.Repr(pyStr(v)) + " (expected true or false)\n"
		}
		wide = b
	}
	return format, wide, ""
}

// wideFields is the field list for a wide table: the same columns with every command
// column (args, command, with or without a `=header`) moved to the END, the only
// position in which ps lets it grow past its fixed width (YP-D4).
func wideFields(fields []string) []string {
	out := make([]string, 0, len(fields))
	var last []string
	for _, f := range fields {
		if k, _, _ := strings.Cut(f, "="); k == "args" || k == "command" {
			last = append(last, f)
			continue
		}
		out = append(out, f)
	}
	return append(out, last...)
}

// pyStrOrList implements str(mode or "list"): if the value is falsy (absent,
// "", 0, 0.0, false, null, empty list/dict) -> "list"; otherwise str(value).
// For a string that's str(value)==value; for other truthy types we produce the
// str() form so a bogus mode still routes to the unknown-mode exit-2 branch
// (e.g. 5 -> "5", true -> "True").
func pyStrOrList(get func() (any, bool)) string {
	v, ok := get()
	if !ok || !pyTruthy(v) {
		return "list"
	}
	return pyStr(v)
}

func pyTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case float64:
		return t != 0
	case []any:
		return len(t) != 0
	case *jsonx.OrderedMap:
		return t.Len() != 0
	default:
		// jsonx integer literal: truthy unless it's zero.
		s, _ := jsonx.DumpsCompact(v)
		s = strings.TrimSpace(s)
		return s != "0" && s != "-0" && s != ""
	}
}

// pyStr renders str(x) for the types a JSON "mode" could decode to.
func pyStr(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case nil:
		return "None"
	default:
		// int / float literal -> its literal text; containers -> the compact
		// JSON form (close enough to route to unknown-mode; real clients never
		// send these).
		s, _ := jsonx.DumpsCompact(v)
		return s
	}
}

// handleList runs `ps -o <fields> -C <comm>...` with an allowlist.
// list branch: argv = ["ps","-o",joined] + ["-C",comm] for each sorted comm;
// allowlist = visible ∪ {"ps","-o","-C",joined}. BSD ps has no -C: handleListBSD.
func handleList(s *hostservice.Session, visible map[string]struct{}, fields []string, d dialect, wide bool) {
	if wide {
		fields = wideFields(fields)
	}
	if d == bsdPS {
		handleListBSD(s, visible, fields, wide)
		return
	}
	joined := strings.Join(fields, ",")
	argv := []string{"ps"}
	if wide {
		argv = append(argv, "-ww")
	}
	argv = append(argv, "-o", joined)
	comms := sortedKeys(visible)
	for _, comm := range comms {
		argv = append(argv, "-C", comm)
	}
	allow := map[string]struct{}{}
	for c := range visible {
		allow[c] = struct{}{}
	}
	for _, k := range []string{"ps", "-o", "-C", joined, "-ww"} {
		allow[k] = struct{}{}
	}
	s.ExecAllowlisted(func(*jsonx.OrderedMap) []string { return argv }, allow, nil, 30_000_000_000)
}

// handleListBSD is list mode on BSD ps, which cannot select by name: the
// bsdListSnapshotArgv snapshot is matched against the allowlist here, and the matching
// pids, and nothing else, go to `ps -o <fields> -p <pid,…>` through ExecAllowlisted,
// whose allowlist is exactly that argv.
//
// MORE THAN ONE EXEC WHERE GNU NEEDS ONE: bsdSnapshot's name-free listing and snapshot,
// then the streamed ps, or the header query when nothing matched. So there is a window
// GNU's `-C` does not have: a pid the snapshot matched can exit and be REUSED before the
// streamed ps runs. It is the window pid mode has always had between reading a name and
// running its own ps, and on darwin it is narrower than it sounds, since pids are handed
// out in sequence and reuse within one request needs the whole pid space to wrap in
// between.
//
// No match keeps GNU's answer, the column header and exit 1, which is what
// `ps -o … -C <comm>` prints when nothing has that name (bsdHeaderOnly).
func handleListBSD(s *hostservice.Session, visible map[string]struct{}, fields []string, wide bool) {
	ctx, cancel := context.WithTimeout(context.Background(), psDeadlineSeconds*time.Second)
	defer cancel()
	procs, notListed, err := bsdSnapshot(ctx, psDeadlineSeconds, bsdListSnapshotArgv, false)
	if err != nil {
		s.Stderr("list mode failed: " + err.Error() + "\n" + checkHostPS)
		s.Exit(1)
		return
	}
	if notListed != "" {
		// `ps -ax` lists at least the daemon itself, so an empty answer with a failing
		// status is a ps that could not do the one thing this mode needs. Said here,
		// because the next step would turn it into a bare exit 1 with no output.
		s.Stderr("list mode failed: " + notListed + "\n" + checkHostPS)
		s.Exit(1)
		return
	}
	joined := strings.Join(bsdFields(fields), ",")
	names := map[string]struct{}{}
	for name := range visible {
		names[listName(name)] = struct{}{}
	}
	var pids []string
	for _, p := range procs {
		if _, ok := names[listName(p.comm)]; ok {
			pids = append(pids, strconv.Itoa(p.pid))
		}
	}
	if len(pids) == 0 {
		header, run, err := bsdHeaderOnly(ctx, joined)
		if err != nil {
			s.Stderr("list mode failed: " + err.Error() + "\n" + checkHostPS)
			s.Exit(1)
			return
		}
		if header != "" {
			s.Stdout(header)
		}
		// GNU's `ps -o <fields> -C x` prints its own error for a column it does not know,
		// and so does a matching BSD list, whose ps streams; this query's words would
		// otherwise be lost, leaving a refused column looking like a quiet no-match.
		if msg := strings.TrimSpace(string(run.stderr)); msg != "" {
			s.Stderr(msg + "\n")
			if run.rc != 0 {
				s.Stderr(checkFields)
			}
		}
		s.Exit(1)
		return
	}
	pidList := strings.Join(pids, ",")
	argv := []string{"ps", "-o", joined, "-p", pidList}
	allow := map[string]struct{}{"ps": {}, "-o": {}, joined: {}, "-p": {}, pidList: {}}
	if wide {
		argv = append([]string{"ps", "-ww"}, argv[1:]...)
		allow["-ww"] = struct{}{}
	}
	s.ExecAllowlisted(func(*jsonx.OrderedMap) []string { return argv }, allow, nil, psDeadlineSeconds*time.Second)
}

// checkHostPS is the next step after a ps the daemon could not use: the self-check
// asks the same ps the same question (psCheck) and says what to change.
const checkHostPS = "Run `yolo check` on the host: it tests the ps this daemon runs and names the fix.\n"

// checkFields is the next step after the host's ps refused list mode's columns. `yolo
// check` does not test the columns, so the step names the setting instead.
const checkFields = "Every entry in loopholes.host-processes.settings.fields must be a column the " +
	"host's `ps -o` accepts: correct the list, then restart the jail.\n"

// bsdHeaderOnly returns the column header BSD ps prints for these fields, or "" when it
// prints none (every field spelled `name=`), for a list that matched nothing, together
// with the run itself, whose stderr and status say whether ps took the fields.
//
// The header is taken from a query about the daemon's OWN pid, the one process certain
// to exist, and the data row under it is discarded. Only a FIRST line followed by a
// second one is a header: with every header suppressed, the first line is that row,
// which nobody asked to see.
func bsdHeaderOnly(ctx context.Context, joined string) (string, psRun, error) {
	run, err := runPS(ctx, psDeadlineSeconds, []string{"ps", "-o", joined, "-p", strconv.Itoa(os.Getpid())})
	if err != nil {
		return "", psRun{}, err
	}
	lines := strings.Split(strings.TrimRight(string(run.stdout), "\n"), "\n")
	if len(lines) < 2 {
		return "", run, nil
	}
	return lines[0] + "\n", run, nil
}

// bsdFields is the `fields` list as BSD ps is asked for it: `comm` becomes `ucomm`, so
// the column shows the name the allowlist matched (see the package comment), and every
// other keyword passes through verbatim. `comm=<header>` keeps its header.
func bsdFields(fields []string) []string {
	out := make([]string, len(fields))
	for i, f := range fields {
		if f == "comm" || strings.HasPrefix(f, "comm=") {
			f = "u" + f
		}
		out[i] = f
	}
	return out
}

// handlePid runs `ps -o <fields> -p <pid>` after verifying the pid's comm is
// allowlisted. The comm comes from /proc/<pid>/comm under GNU and from
// `ps -o ucomm= -p <pid>` under BSD (commOf).
//
// A pid whose name the grant does not cover is refused with notCovered (grants.go),
// exit 64, and its name is not said, since an ungranted name is invisible.
func handlePid(s *hostservice.Session, visible map[string]struct{}, fields []string, d dialect, notCovered string, wide bool) {
	pidV, ok := s.Get("pid")
	pid, isInt := asIntStrict(pidV)
	if !ok || !isInt {
		s.Stderr("pid mode requires integer 'pid' in request\n")
		s.Exit(2)
		return
	}
	comm, found, err := commOf(d, pid)
	if err != nil {
		s.Stderr("pid mode failed: " + err.Error() + "\n" + checkHostPS)
		s.Exit(1)
		return
	}
	if !found {
		s.Stderr("pid " + strconv.Itoa(pid) + " not found\n")
		s.Exit(1)
		return
	}
	if _, allowed := visible[comm]; !allowed {
		s.Stderr(notCovered)
		s.Exit(exitNoGrant)
		return
	}
	if d == bsdPS {
		fields = bsdFields(fields)
	}
	if wide {
		fields = wideFields(fields)
	}
	joined := strings.Join(fields, ",")
	pidStr := strconv.Itoa(pid)
	argv := []string{"ps", "-o", joined, "-p", pidStr}
	allow := map[string]struct{}{
		"ps": {}, "-o": {}, joined: {}, "-p": {}, pidStr: {}, comm: {},
	}
	if wide {
		argv = []string{"ps", "-ww", "-o", joined, "-p", pidStr}
		allow["-ww"] = struct{}{}
	}
	// argv_positions = all positions.
	positions := map[int]struct{}{}
	for i := range argv {
		positions[i] = struct{}{}
	}
	s.ExecAllowlisted(func(*jsonx.OrderedMap) []string { return argv }, allow, positions, 30_000_000_000)
}

// commOf names a pid the way the allowlist matches it. found is false when no such
// process exists. err is set when the BSD lookup's ps could not run, overran its
// deadline, or refused the question, which is a broken daemon rather than an absent pid.
func commOf(d dialect, pid int) (comm string, found bool, err error) {
	if d == gnuPS {
		comm, found = linuxComm(strconv.Itoa(pid))
		return comm, found, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), psDeadlineSeconds*time.Second)
	defer cancel()
	argv := []string{"ps", "-o", "ucomm=", "-p", strconv.Itoa(pid)}
	run, err := runPS(ctx, psDeadlineSeconds, argv)
	if err != nil {
		return "", false, err
	}
	// The name is ALL of the output, not its first line. BSD ps prints ucomm raw, and a
	// file name may hold a newline, so the first line of `sway\nx` is a name the process
	// does not have; whole, it matches nothing, as exactly as Linux compares
	// /proc/<pid>/comm.
	comm = strings.TrimSpace(string(run.stdout))
	// A pid BSD ps does not know prints nothing, says nothing and exits 1: the not-found
	// answer. Saying something as well is a ps that refused the question (a keyword it
	// does not know), and calling that "not found" would hide it behind an answer about
	// the pid. bsdps_darwin_test.go pins the silent form against the real ps.
	if comm == "" && run.rc != 0 && strings.TrimSpace(string(run.stderr)) != "" {
		return "", false, errors.New(notListing(argv, run))
	}
	return comm, comm != "", nil
}

// linuxComm reads /proc/<pid>/comm, the kernel's own name for a process. pid must be
// decimal, so a malformed one can name no other file.
func linuxComm(pid string) (string, bool) {
	if _, err := strconv.Atoi(pid); err != nil {
		return "", false
	}
	b, err := os.ReadFile("/proc/" + pid + "/comm")
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

// psRun is what one ps the daemon parses itself produced.
type psRun struct {
	stdout, stderr []byte
	rc             int // ps's exit status; 0 when it succeeded
}

// psTimeoutError is the deadline passing, worded as tree mode has always worded it:
// "Command '<argv list repr>' timed out after N seconds" (TestTreeTimeoutStderrGolden).
type psTimeoutError struct {
	argv []string
	secs int
}

func (e *psTimeoutError) Error() string {
	return "Command '" + pyReprStrList(e.argv) + "' timed out after " + strconv.Itoa(e.secs) + " seconds"
}

// runPS runs one ps whose output the daemon reads rather than streams. A ps that ran
// and exited non-zero is NOT an error: its stdout is returned regardless, with the
// status in rc, which is how tree mode has always read ps. err is set only when ps
// could not be started, or when ctx's deadline (secs, for the message) passed.
func runPS(ctx context.Context, secs int, argv []string) (psRun, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() == context.DeadlineExceeded {
		return psRun{}, &psTimeoutError{argv: argv, secs: secs}
	}
	run := psRun{stdout: out, stderr: []byte(stderr.String())}
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return psRun{}, err
		}
		run.rc = ee.ExitCode()
	}
	return run, nil
}

// bsdProc is one row of a BSD snapshot.
type bsdProc struct {
	pid, ppid int
	comm      string // ucomm
}

// bsdSnapshot runs a BSD snapshot (bsdListSnapshotArgv or bsdTreeSnapshotArgv) and
// returns the rows it can believe, sorted by pid.
//
// A PROCESS NAME CAN WRITE ROWS INTO A BSD SNAPSHOT. BSD ps prints ucomm raw (adv_cmds
// print.c, ucomm(): a bare printf of p_comm, where args and comm go through strvis),
// and darwin copies p_comm from the executable's file name, which may hold a newline. A
// process run from a file named "a\n600 sway" therefore prints its own row, `500 a`
// when its pid is 500, and then a line claiming that pid 600 is called sway. On macos-user the agent's own processes are in
// the host's `ps -ax`, so a believed forged row would have the host show it any
// process's command line, the very thing Seatbelt denies it. GNU procps escapes control
// characters, so the GNU arm has no such row.
//
// Two rules leave a forged row nothing to select:
//
//   - a pid on two rows is dropped, both rows (parseBSDSnapshot): the kernel holds a pid
//     once, so one row is forged, and nothing tells which.
//   - a pid the name-free listing (bsdPidListArgv), taken just BEFORE the snapshot, did
//     not hold is dropped. Otherwise a forged row could name a pid nobody holds, and
//     select whatever process is born there before the next ps runs. Since darwin hands
//     out pids in sequence, a pid freed between the two listings comes back only after
//     the whole pid space wraps.
//
// A process born between the two listings is missed by this request; the next one sees
// it. The process that forged the rows keeps its own first line, a name it chose, which
// shows nothing it could not show by naming a file `sway`.
//
// err is runPS's: a ps that could not start or overran the deadline (secs names it).
// notListed is set when a ps listed no process and exited non-zero, and says which and
// how; procs is then empty.
func bsdSnapshot(ctx context.Context, secs int, argv []string, withPPID bool) (procs []bsdProc, notListed string, err error) {
	listing, err := runPS(ctx, secs, bsdPidListArgv)
	if err != nil {
		return nil, "", err
	}
	listed := map[int]bool{}
	for _, line := range strings.Split(string(listing.stdout), "\n") {
		pidTok, _ := cutField(line)
		if pid, err := strconv.Atoi(pidTok); err == nil {
			listed[pid] = true
		}
	}
	if len(listed) == 0 && listing.rc != 0 {
		return nil, notListing(bsdPidListArgv, listing), nil
	}
	snap, err := runPS(ctx, secs, argv)
	if err != nil {
		return nil, "", err
	}
	rows := parseBSDSnapshot(snap.stdout, withPPID)
	if len(rows) == 0 && snap.rc != 0 {
		return nil, notListing(argv, snap), nil
	}
	for _, p := range rows {
		if listed[p.pid] {
			procs = append(procs, p)
		}
	}
	return procs, "", nil
}

// notListing says that the ps argv ran, exited non-zero and listed no process.
func notListing(argv []string, run psRun) string {
	return pyReprStrList(argv) + " exited " + strconv.Itoa(run.rc) + " without listing a process: " +
		strings.TrimSpace(string(run.stderr))
}

// parseBSDSnapshot reads the rows of bsdListSnapshotArgv (withPPID false) or
// bsdTreeSnapshotArgv (withPPID true), sorted by pid. The name is the REST of each
// line, trimmed, because it is the last column and may contain spaces. A row whose
// numbers do not parse is skipped, never guessed at, and a pid on two rows is dropped
// with both of them: one is a row a process name forged (bsdSnapshot says how).
func parseBSDSnapshot(out []byte, withPPID bool) []bsdProc {
	var procs []bsdProc
	for _, line := range strings.Split(string(out), "\n") {
		pidTok, rest := cutField(line)
		pid, err := strconv.Atoi(pidTok)
		if err != nil {
			continue
		}
		p := bsdProc{pid: pid}
		if withPPID {
			var ppidTok string
			ppidTok, rest = cutField(rest)
			if p.ppid, err = strconv.Atoi(ppidTok); err != nil {
				continue
			}
		}
		p.comm = strings.TrimSpace(rest)
		procs = append(procs, p)
	}
	rows := map[int]int{}
	for _, p := range procs {
		rows[p.pid]++
	}
	var unique []bsdProc
	for _, p := range procs {
		if rows[p.pid] == 1 {
			unique = append(unique, p)
		}
	}
	sort.Slice(unique, func(i, j int) bool { return unique[i].pid < unique[j].pid })
	return unique
}

// cutField returns the first whitespace-separated field of s and everything after the
// whitespace that ends it.
func cutField(s string) (field, rest string) {
	s = strings.TrimLeft(s, " \t")
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+1:]
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// asIntStrict accepts only an actual JSON integer (a float like 42.0 or a
// string "42" does NOT count).
func asIntStrict(v any) (int, bool) {
	// jsonx decodes JSON integers to its internal integer type (re-encodes with
	// no "."); a float decodes to float64. Distinguish by re-encoding.
	if v == nil {
		return 0, false
	}
	if _, isFloat := v.(float64); isFloat {
		return 0, false // 42.0 is a float, not an int
	}
	if _, isStr := v.(string); isStr {
		return 0, false
	}
	if _, isBool := v.(bool); isBool {
		return 0, false
	}
	s, err := jsonx.DumpsCompact(v)
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, false
	}
	return n, true
}
