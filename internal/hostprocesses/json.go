package hostprocesses

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
)

// --format json (YP-D3, YP-D4).
//
// A name and a command line may both hold spaces, so no single whitespace-delimited
// `ps -o` row can be split back into columns. The JSON arm therefore asks ps up to
// three questions per request, every one a pid column plus ONE free-text column (or
// only whitespace-free ones), all under one deadline:
//
//  1. identity: which pids, and their names (and parents, in tree mode);
//  2. `ps -ww -o pid=,args= -p <pids>`, when `args` is emitted;
//  3. `ps -ww -o pid=,<scalars>= -p <pids>`, when a scalar column is emitted.
//
// A pid that answers one question and not the next has exited in between and is left
// out, never emitted half-filled.

// jsonProc is one emitted process. A nil field is not emitted, and the order here is
// the output's key order.
type jsonProc struct {
	Pid     *int     `json:"pid,omitempty"`
	Ppid    *int     `json:"ppid,omitempty"`
	Comm    *string  `json:"comm,omitempty"`
	Args    *string  `json:"args,omitempty"`
	Elapsed *string  `json:"elapsed,omitempty"`
	CPUPct  *float64 `json:"cpu_pct,omitempty"`
	MemPct  *float64 `json:"mem_pct,omitempty"`
	RSSKB   *int64   `json:"rss_kb,omitempty"`
}

// jsonKeyOf maps one `ps -o` keyword (any `=header` already stripped) to its JSON key,
// or "" for a keyword JSON mode does not carry.
func jsonKeyOf(keyword string) string {
	switch keyword {
	case "pid":
		return "pid"
	case "ppid":
		return "ppid"
	case "comm", "ucomm":
		return "comm"
	case "args", "command":
		return "args"
	case "etime":
		return "elapsed"
	case "%cpu", "pcpu":
		return "cpu_pct"
	case "%mem", "pmem":
		return "mem_pct"
	case "rss":
		return "rss_kb"
	}
	return ""
}

// jsonKeys is the set of JSON keys `settings.fields` lets through: each field's keyword,
// header suffix stripped, mapped through jsonKeyOf. Unknown keywords are omitted.
func jsonKeys(fields []string) map[string]bool {
	keys := map[string]bool{}
	for _, f := range fields {
		kw, _, _ := strings.Cut(f, "=")
		if k := jsonKeyOf(kw); k != "" {
			keys[k] = true
		}
	}
	return keys
}

// scalarKeywords is the question-3 column list for the emitted keys, in a fixed order.
// Each is whitespace-free on both GNU procps and BSD ps. ppid is asked here only when
// the identity query did not already give it.
func scalarKeywords(keys map[string]bool, askPpid bool) (kws, order []string) {
	for _, c := range []struct{ key, kw string }{
		{"ppid", "ppid"}, {"elapsed", "etime"}, {"cpu_pct", "%cpu"}, {"mem_pct", "%mem"}, {"rss_kb", "rss"},
	} {
		if !keys[c.key] || (c.key == "ppid" && !askPpid) {
			continue
		}
		kws = append(kws, c.kw)
		order = append(order, c.key)
	}
	return kws, order
}

// jsonID is what the identity question answers for one process.
type jsonID struct {
	pid, ppid int
	comm      string
}

// jsonFail is a ps the JSON arm could not use: the mode's own failure words, then the
// next step. msg is the full stderr.
type jsonFail struct{ msg string }

// handleJSON answers list, tree or pid in JSON. Refusals (no grant, an ungranted pid)
// keep table mode's words and exit codes.
func handleJSON(s *hostservice.Session, mode string, visible map[string]struct{}, fields []string, d dialect, treeSecs int, notCovered string) {
	secs := psDeadlineSeconds
	if mode == "tree" {
		secs = treeSecs
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(secs)*time.Second)
	defer cancel()

	keys := jsonKeys(fields)
	if mode == "tree" {
		keys = map[string]bool{"pid": true, "ppid": true, "comm": true, "args": true}
	}

	var ids []jsonID
	switch mode {
	case "list":
		var fail *jsonFail
		ids, fail = identifyList(ctx, secs, visible, d)
		if fail != nil {
			s.Stderr(fail.msg)
			s.Exit(1)
			return
		}
	case "tree":
		var fail *jsonFail
		ids, fail = identifyTree(ctx, secs, visible, d)
		if fail != nil {
			s.Stderr(fail.msg)
			s.Exit(1)
			return
		}
	case "pid":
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
		ids = []jsonID{{pid: pid, comm: comm}}
	}

	procs, fail := fillJSON(ctx, secs, mode, ids, keys, modeFailed(mode))
	if fail != nil {
		s.Stderr(fail.msg)
		s.Exit(1)
		return
	}

	switch mode {
	case "pid":
		if len(procs) == 0 {
			s.Stderr("pid " + strconv.Itoa(ids[0].pid) + " not found\n")
			s.Exit(1)
			return
		}
		out, err := encodeJSON(procs[0])
		if err != nil {
			s.Stderr("pid mode failed: " + err.Error() + "\n")
			s.Exit(1)
			return
		}
		s.Stdout(out)
		s.Exit(0)
	default:
		out, err := encodeJSON(procs)
		if err != nil {
			s.Stderr(mode + " mode failed: " + err.Error() + "\n")
			s.Exit(1)
			return
		}
		s.Stdout(out)
		if mode == "list" && len(procs) == 0 {
			s.Exit(1)
			return
		}
		s.Exit(0)
	}
}

// modeFailed words a ps failure for the mode, tree's with its frozen deadline form.
func modeFailed(mode string) func(error) string {
	if mode == "tree" {
		return treeFailed
	}
	return func(err error) string { return mode + " mode failed: " + err.Error() + "\n" + checkHostPS }
}

// encodeJSON encodes v as one JSON value and a newline, without HTML escaping: a
// command line holding <, > or & is emitted verbatim.
func encodeJSON(v any) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return b.String(), nil
}

// identifyList is question 1 for list mode: the granted processes, by pid, with names.
func identifyList(ctx context.Context, secs int, visible map[string]struct{}, d dialect) ([]jsonID, *jsonFail) {
	if d == bsdPS {
		// bsdSnapshot keeps the forged-row protection; names compare as table list mode's
		// do, on their first 15 bytes.
		procs, notListed, err := bsdSnapshot(ctx, secs, bsdListSnapshotArgv, false)
		if err != nil {
			return nil, &jsonFail{modeFailed("list")(err)}
		}
		if notListed != "" {
			return nil, &jsonFail{"list mode failed: " + notListed + "\n" + checkHostPS}
		}
		names := map[string]struct{}{}
		for name := range visible {
			names[listName(name)] = struct{}{}
		}
		var ids []jsonID
		for _, p := range procs {
			if _, ok := names[listName(p.comm)]; ok {
				ids = append(ids, jsonID{pid: p.pid, comm: p.comm})
			}
		}
		return ids, nil
	}
	argv := []string{"ps", "-o", "pid="}
	for _, comm := range sortedKeys(visible) {
		argv = append(argv, "-C", comm)
	}
	run, err := runPS(ctx, secs, argv)
	if err != nil {
		return nil, &jsonFail{modeFailed("list")(err)}
	}
	var pids []int
	for _, line := range strings.Split(string(run.stdout), "\n") {
		if pid, err := strconv.Atoi(strings.TrimSpace(line)); err == nil {
			pids = append(pids, pid)
		}
	}
	// The name is /proc/<pid>/comm, as pid and tree mode read it; a pid without one
	// (no procfs entry) is named by one more ps, and a pid neither knows has exited.
	var ids []jsonID
	var missing []string
	known := map[int]bool{}
	for _, pid := range pids {
		if comm, ok := linuxComm(strconv.Itoa(pid)); ok {
			ids = append(ids, jsonID{pid: pid, comm: comm})
			known[pid] = true
		} else {
			missing = append(missing, strconv.Itoa(pid))
		}
	}
	if len(missing) > 0 {
		want := map[int]bool{}
		for _, m := range missing {
			pid, _ := strconv.Atoi(m)
			want[pid] = true
		}
		run, err := runPS(ctx, secs, []string{"ps", "-ww", "-o", "pid=,comm=", "-p", strings.Join(missing, ",")})
		if err != nil {
			return nil, &jsonFail{modeFailed("list")(err)}
		}
		for _, line := range strings.Split(string(run.stdout), "\n") {
			tok, rest := cutField(line)
			if pid, err := strconv.Atoi(tok); err == nil && want[pid] && !known[pid] {
				known[pid] = true
				ids = append(ids, jsonID{pid: pid, comm: strings.TrimSpace(rest)})
			}
		}
	}
	return ids, nil
}

// identifyTree is question 1 for tree mode: the granted processes and every descendant,
// with parents and names.
func identifyTree(ctx context.Context, secs int, visible map[string]struct{}, d dialect) ([]jsonID, *jsonFail) {
	var procs []bsdProc
	if d == bsdPS {
		var err error
		// A ps that listed nothing is table tree mode's exit 0 with nothing to show.
		procs, _, err = bsdSnapshot(ctx, secs, bsdTreeSnapshotArgv, true)
		if err != nil {
			return nil, &jsonFail{treeFailed(err)}
		}
	} else {
		run, err := runPS(ctx, secs, []string{"ps", "-eo", "pid=,ppid="})
		if err != nil {
			return nil, &jsonFail{treeFailed(err)}
		}
		for _, line := range strings.Split(string(run.stdout), "\n") {
			f := strings.Fields(line)
			if len(f) != 2 {
				continue
			}
			pid, err1 := strconv.Atoi(f[0])
			ppid, err2 := strconv.Atoi(f[1])
			if err1 != nil || err2 != nil {
				continue
			}
			// The name comes from /proc/<pid>/comm, as table tree mode's does; a process
			// with none has exited and is left out.
			if comm, ok := linuxComm(f[0]); ok {
				procs = append(procs, bsdProc{pid: pid, ppid: ppid, comm: comm})
			}
		}
	}
	kept := keptPids(procs, visible)
	var ids []jsonID
	for _, p := range procs {
		if kept[p.pid] {
			ids = append(ids, jsonID{pid: p.pid, ppid: p.ppid, comm: p.comm})
		}
	}
	return ids, nil
}

// fillJSON is questions 2 and 3: it attaches the emitted fields to each identified
// process and drops any that a later question no longer finds. Output is sorted by pid.
func fillJSON(ctx context.Context, secs int, mode string, ids []jsonID, keys map[string]bool, failed func(error) string) ([]jsonProc, *jsonFail) {
	procs := []jsonProc{}
	if len(ids) == 0 {
		return procs, nil
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].pid < ids[j].pid })
	wanted := map[int]bool{}
	var pidStrs []string
	for _, id := range ids {
		wanted[id.pid] = true
		pidStrs = append(pidStrs, strconv.Itoa(id.pid))
	}
	pidList := strings.Join(pidStrs, ",")

	var argsOf map[int]string
	if keys["args"] {
		run, err := runPS(ctx, secs, []string{"ps", "-ww", "-o", "pid=,args=", "-p", pidList})
		if err != nil {
			return nil, &jsonFail{failed(err)}
		}
		argsOf = map[int]string{}
		for _, line := range strings.Split(string(run.stdout), "\n") {
			tok, rest := cutField(line)
			if pid, err := strconv.Atoi(tok); err == nil && wanted[pid] {
				if _, dup := argsOf[pid]; !dup {
					argsOf[pid] = strings.TrimSpace(rest)
				}
			}
		}
	}

	// tree mode already knows every parent; list and pid ask for it.
	kws, order := scalarKeywords(keys, mode != "tree")
	var scalars map[int][]string
	if len(kws) > 0 {
		cols := "pid=" + "," + strings.Join(kws, "=,") + "="
		run, err := runPS(ctx, secs, []string{"ps", "-ww", "-o", cols, "-p", pidList})
		if err != nil {
			return nil, &jsonFail{failed(err)}
		}
		scalars = map[int][]string{}
		for _, line := range strings.Split(string(run.stdout), "\n") {
			f := strings.Fields(line)
			if len(f) != 1+len(kws) {
				continue
			}
			if pid, err := strconv.Atoi(f[0]); err == nil && wanted[pid] {
				if _, dup := scalars[pid]; !dup {
					scalars[pid] = f[1:]
				}
			}
		}
	}

	for _, id := range ids {
		p := jsonProc{}
		if keys["pid"] {
			pid := id.pid
			p.Pid = &pid
		}
		if keys["comm"] {
			comm := id.comm
			p.Comm = &comm
		}
		if mode == "tree" && keys["ppid"] {
			ppid := id.ppid
			p.Ppid = &ppid
		}
		if argsOf != nil {
			a, ok := argsOf[id.pid]
			if !ok {
				continue // exited before the args question
			}
			p.Args = &a
		}
		if scalars != nil {
			vals, ok := scalars[id.pid]
			if !ok {
				continue // exited before the scalar question
			}
			for i, key := range order {
				v := vals[i]
				switch key {
				case "ppid":
					if n, err := strconv.Atoi(v); err == nil {
						p.Ppid = &n
					}
				case "elapsed":
					p.Elapsed = &v
				case "cpu_pct":
					if f, err := strconv.ParseFloat(v, 64); err == nil {
						p.CPUPct = &f
					}
				case "mem_pct":
					if f, err := strconv.ParseFloat(v, 64); err == nil {
						p.MemPct = &f
					}
				case "rss_kb":
					if n, err := strconv.ParseInt(v, 10, 64); err == nil {
						p.RSSKB = &n
					}
				}
			}
		}
		procs = append(procs, p)
	}
	return procs, nil
}
