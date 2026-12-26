package supervisor

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// fakeClock is time the test moves. Timers fire only from advance.
type fakeClock struct {
	mu     sync.Mutex
	cond   *sync.Cond
	now    time.Duration
	timers []fakeTimer
}

type fakeTimer struct {
	at, d time.Duration
	c     chan time.Time
}

func newFakeClock() *fakeClock {
	f := &fakeClock{}
	f.cond = sync.NewCond(&f.mu)
	return f
}

func (f *fakeClock) After(d time.Duration) <-chan time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := make(chan time.Time, 1)
	f.timers = append(f.timers, fakeTimer{f.now + d, d, c})
	f.cond.Broadcast()
	return c
}

func (f *fakeClock) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now += d
	f.timers = slices.DeleteFunc(f.timers, func(t fakeTimer) bool {
		if t.at <= f.now {
			t.c <- time.Time{}
			return true
		}
		return false
	})
}

// awaitTimers blocks until n timers of length d are running: the event that says the code under
// test has reached the waits they bound.
func (f *fakeClock) awaitTimers(n int, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for {
		running := 0
		for _, t := range f.timers {
			if t.d == d {
				running++
			}
		}
		if running >= n {
			return
		}
		f.cond.Wait()
	}
}

// fixture is a daemon with no credentials. It announces each start on $STARTS with its pid, then
// does what each line on its own gate says: `exit` ends it, anything else is its readiness line.
const fixture = `echo "$$" >> "$STARTS"; env > "$OUT/$0.env"; echo "$1" > "$OUT/$0.arg"; exec 4<"$OUT/$0.gate"
while read -r line <&4; do case "$line" in exit) exit 1;; *) printf '%s\n' "$line" >&3;; esac; done`

const tokenA, tokenB = "aaaa", "bbbb" // the supervisor treats a token as opaque; its reader checks the shape

type rig struct {
	t      *testing.T
	clk    *fakeClock
	adm    *admitter
	out    string
	starts *bufio.Reader
	gates  map[string]*os.File
	stop   func()
	mu     sync.Mutex
	snaps  map[string]Inputs
}

func fifo(t *testing.T, path string) *os.File {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0) // both ends, so neither side ever sees EOF
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func useControlDir(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "ys")
	if err != nil {
		t.Fatal(err)
	}
	old := ControlDir
	ControlDir = filepath.Join(dir, "s")
	t.Cleanup(func() { ControlDir = old; os.RemoveAll(dir) })
}

// newRig runs a supervisor holding additions, answering on a real socket.
func newRig(t *testing.T, boot []Spec, additions ...map[string]any) *rig {
	t.Helper()
	r := &rig{t: t, clk: newFakeClock(), out: t.TempDir(), gates: map[string]*os.File{}, snaps: map[string]Inputs{
		"snap": {Tokens: map[string]string{}},
	}}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("JAIL_HOME", "")
	t.Setenv(paths.LaunchIDEnv, "launch-1")
	t.Setenv("OUT", r.out)
	t.Setenv("STARTS", filepath.Join(r.out, "starts"))
	r.starts = bufio.NewReader(fifo(t, filepath.Join(r.out, "starts")))
	useControlDir(t)
	for _, a := range additions {
		name := a["name"].(string)
		if r.gates[name] == nil {
			r.gates[name] = fifo(t, filepath.Join(r.out, name+".gate"))
		}
	}
	raw, err := json.Marshal(additions)
	if err != nil {
		t.Fatal(err)
	}
	adds, conflicts, _ := ParseAdditions(string(raw), boot)
	ln, lock, err := openControl()
	if err != nil {
		t.Fatal(err)
	}
	r.adm = newAdmitter(adds, conflicts, func(_, snapshot string) (Inputs, error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		in, ok := r.snaps[snapshot]
		if !ok {
			return Inputs{}, errors.New("no such snapshot")
		}
		return in, nil
	}, r.clk)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { run(boot, r.adm, ln, stop); close(done) }()
	var once sync.Once
	r.stop = func() { once.Do(func() { close(stop); <-done; lock.Close() }) }
	t.Cleanup(r.stop)
	return r
}

func daemon(name string, extra ...any) map[string]any {
	d := map[string]any{"name": name, "cmd": []string{"/bin/sh", "-c", fixture, name}, "restart": "always"}
	for i := 0; i < len(extra); i += 2 {
		d[extra[i].(string)] = extra[i+1]
	}
	return d
}

func (r *rig) say(name, line string) {
	r.t.Helper()
	if _, err := r.gates[name].WriteString(line + "\n"); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) nextStart() {
	r.t.Helper()
	if _, err := r.starts.ReadString('\n'); err != nil {
		r.t.Fatal(err)
	}
}

// send is one request through the client subcommand.
func send(t *testing.T, body string) (ControlReply, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	rc := ControlMain(nil, strings.NewReader(body), &out, &errOut)
	var reply ControlReply
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		t.Errorf("no reply to %.200s: rc %d, %s", body, rc, errOut.String())
	}
	return reply, rc
}

func (r *rig) ask(req ControlRequest) ControlReply {
	r.t.Helper()
	req.Version = ControlVersion
	if req.Instance == "" {
		req.Instance = "launch-1"
	}
	b, _ := json.Marshal(req)
	reply, rc := send(r.t, string(b))
	if (rc == 0) != reply.OK || reply.OK != (reply.Failure == nil) {
		r.t.Errorf("exit %d disagrees with the reply %+v", rc, reply)
	}
	return reply
}

func (r *rig) prepare(id string, names ...string) string {
	r.t.Helper()
	reply := r.ask(ControlRequest{Op: OpPrepare, RequestID: id, Daemons: names})
	if !reply.OK || reply.Handle == "" {
		r.t.Fatalf("prepare %v: %+v", names, reply.Failure)
	}
	return reply.Handle
}

func (r *rig) commit(handle string) <-chan ControlReply {
	c := make(chan ControlReply, 1)
	go func() { c <- r.ask(ControlRequest{Op: OpCommit, Handle: handle, Snapshot: "snap"}) }()
	return c
}

func (r *rig) row(name string) DaemonStatus {
	r.t.Helper()
	for _, d := range r.ask(ControlRequest{Op: OpStatus}).Daemons {
		if d.Name == name {
			return d
		}
	}
	r.t.Fatalf("status has no row for %s", name)
	return DaemonStatus{}
}

// until asks for status until ok accepts the row. Each round is a whole request, so it does not
// spin, and the go test deadline is its only bound.
func (r *rig) until(name string, ok func(DaemonStatus) bool) DaemonStatus {
	r.t.Helper()
	for {
		if d := r.row(name); ok(d) {
			return d
		}
	}
}

func inState(state string) func(DaemonStatus) bool {
	return func(d DaemonStatus) bool { return d.State == state }
}

func wantCode(t *testing.T, reply ControlReply, code string) {
	t.Helper()
	if reply.OK || reply.Failure == nil || reply.Failure.Code != code {
		t.Errorf("want refusal %q, got %+v (failure %+v)", code, reply, reply.Failure)
	}
}

func freeAddress(t *testing.T) string {
	t.Helper()
	r, err := reserveAddress("127.0.0.1:1", true)
	if err != nil {
		t.Fatal(err)
	}
	r.release()
	return r.addr
}

func bindable(addr string) bool {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

// PREPARE STARTS NOTHING AND HOLDS THE ADDRESS, until 30 seconds pass with no commit.
func TestPrepareReservesAndExpires(t *testing.T) {
	addr := freeAddress(t)
	r := newRig(t, nil, daemon("fix", "cmd", []string{"/bin/sh", "-c", fixture, "fix", "{listen}"}, "listen", addr))
	h := r.prepare("one", "fix", "fix")
	if again := r.prepare("one", "fix"); again != h {
		t.Errorf("repeating prepare made another handle: %s, %s", h, again)
	}
	if d := r.row("fix"); d.State != StatePrepared || d.Address != addr || d.PID != 0 || d.Generation != 0 {
		t.Errorf("row = %+v, want prepared at %s with no process", d, addr)
	}
	if bindable(addr) {
		t.Error("the reserved address could be bound by someone else")
	}
	r.clk.advance(reservationTTL - 1)
	if d := r.row("fix"); d.State != StatePrepared {
		t.Errorf("state before the deadline = %s", d.State)
	}
	r.clk.advance(1)
	r.until("fix", inState(StateEligible))
	if !bindable(addr) {
		t.Error("an expired reservation still holds the address")
	}
	wantCode(t, r.ask(ControlRequest{Op: OpCommit, Handle: h, Snapshot: "snap"}), CodeExpired)

	h = r.prepare("two", "fix")
	for range 2 {
		if reply := r.ask(ControlRequest{Op: OpCancel, Handle: h}); !reply.OK {
			t.Errorf("cancel: %+v", reply.Failure)
		}
	}
	if !bindable(addr) {
		t.Error("a cancelled reservation still holds the address")
	}
	wantCode(t, r.ask(ControlRequest{Op: OpCommit, Handle: h, Snapshot: "snap"}), CodeCancelled)
}

// THE DAEMON GETS THE SHARED INPUTS AND ITS OWN TOKEN, the address it was promised, and a second
// commit of the handle starts nothing.
func TestCommitGivesOnlySharedInputsAndItsOwnToken(t *testing.T) {
	t.Setenv("LAUNCHED", "launch")
	t.Setenv("YOLO_SERVICE_BOOT_TOKEN", "boot-secret")
	declared := freeAddress(t)
	r := newRig(t, nil, daemon("fix", "cmd", []string{"/bin/sh", "-c", fixture, "fix", "--listen={listen}"},
		"listen", declared, "any_port", true, "caller_token", true))
	h := r.prepare("one", "fix")
	addr := r.row("fix").Address
	if addr == "" || addr == declared {
		t.Fatalf("any_port reserved %q for declared %q", addr, declared)
	}
	served, _ := json.Marshal(map[string]string{declared: addr})
	r.snaps["snap"] = Inputs{
		Exports: map[string]string{"SHARED": "entry", paths.ServedAddressesEnv: string(served),
			"YOLO_SERVICE_OTHER_TOKEN": "other-secret"},
		Defaults: map[string]string{"LAUNCHED": "default", "FROM_FILE": "file", "YOLO_CONTRACT": "no"},
		Tokens:   map[string]string{"YOLO_SERVICE_FIX_TOKEN": tokenA, "YOLO_SERVICE_OTHER_TOKEN": "other-secret"},
	}
	done := r.commit(h)
	r.nextStart()
	r.say("fix", "ready fix")
	if reply := <-done; !reply.OK || reply.Daemons[0].State != StateReady || reply.Daemons[0].Address != addr {
		t.Fatalf("commit = %+v, %+v", reply, reply.Failure)
	}
	first := r.row("fix")
	if reply := <-r.commit(h); !reply.OK {
		t.Errorf("repeated commit: %+v", reply.Failure)
	}
	if again := r.row("fix"); again != first {
		t.Errorf("repeating commit changed the daemon: %+v, then %+v", first, again)
	}
	env, _ := os.ReadFile(filepath.Join(r.out, "fix.env"))
	for _, want := range []string{"SHARED=entry\n", "LAUNCHED=launch\n", "FROM_FILE=file\n",
		"YOLO_SERVICE_FIX_TOKEN=" + tokenA + "\n"} {
		if !strings.Contains(string(env), want) {
			t.Errorf("the daemon's environment lacks %q", want)
		}
	}
	// Never print the environment: it holds whatever the machine running the test exports.
	for _, no := range []string{"boot-secret\n", "other-secret\n", "\nYOLO_CONTRACT=no\n"} {
		if strings.Contains(string(env), no) {
			t.Errorf("the daemon's environment holds %q", no)
		}
	}
	if arg, _ := os.ReadFile(filepath.Join(r.out, "fix.arg")); string(arg) != "--listen="+addr+"\n" {
		t.Errorf("argv names %q, want %s", arg, addr)
	}

	// Its identity is fixed: a later entry with another token or address is refused, not obeyed.
	h = r.prepare("two", "fix")
	good := r.snaps["snap"]
	r.snaps["token"] = Inputs{Exports: good.Exports, Tokens: map[string]string{"YOLO_SERVICE_FIX_TOKEN": tokenB}}
	r.snaps["address"] = Inputs{Tokens: good.Tokens}
	for _, snap := range []string{"token", "address"} {
		wantCode(t, r.ask(ControlRequest{Op: OpCommit, Handle: h, Snapshot: snap}), CodeIdentity)
	}
	if again := r.row("fix"); again != first {
		t.Errorf("a refused commit changed the daemon: %+v, then %+v", first, again)
	}
}

func TestTwoConcurrentCommitsStartOneChild(t *testing.T) {
	r := newRig(t, nil, daemon("fix"))
	a, b := r.commit(r.prepare("one", "fix")), r.commit(r.prepare("two", "fix"))
	r.nextStart()
	r.say("fix", "ready fix")
	ra, rb := <-a, <-b
	if !ra.OK || !rb.OK || ra.Daemons[0].PID != rb.Daemons[0].PID || ra.Daemons[0].Generation != 1 {
		t.Errorf("the two commits did not share one child: %+v, %+v", ra, rb)
	}
}

// A RESTARTED CHILD IS NOT READY ON ITS PREDECESSOR'S ANSWER.
func TestARestartLosesReadiness(t *testing.T) {
	r := newRig(t, nil, daemon("fix"))
	done := r.commit(r.prepare("one", "fix"))
	r.nextStart()
	r.say("fix", "ready fix")
	<-done
	r.say("fix", "exit")
	r.clk.awaitTimers(1, time.Second) // the restart backoff: the exit has been seen
	if d := r.row("fix"); d.State != StateStarting || d.PID != 0 {
		t.Errorf("after its exit: %+v, want starting with no process", d)
	}
	r.clk.advance(time.Second)
	r.nextStart()
	r.until("fix", func(d DaemonStatus) bool { return d.Generation == 2 })
	r.adm.daemons["fix"].cur.answered(1, "ready fix")
	if d := r.row("fix"); d.State != StateStarting {
		t.Errorf("the first process's answer certified the second: %+v", d)
	}
	// Its first deadline has nothing left to stop.
	r.clk.advance(readyDeadline)
	r.say("fix", "ready fix")
	if d := r.until("fix", inState(StateReady)); d.Generation != 2 {
		t.Errorf("ready again as %+v", d)
	}
}

// ONLY A CHILD THAT NEVER BECAME READY IS STOPPED at the deadline, with the five-second grace.
func TestADaemonThatNeverAnswersIsStoppedAlone(t *testing.T) {
	mute := daemon("mute", "cmd", []string{"/bin/sh", "-c", "trap '' TERM\n" + fixture, "mute"})
	r := newRig(t, nil, daemon("fix"), mute)
	h := r.prepare("one", "fix", "mute")
	done := r.commit(h)
	r.nextStart()
	r.nextStart()
	r.say("fix", "ready fix")
	fix := r.until("fix", inState(StateReady))
	pid := r.until("mute", func(d DaemonStatus) bool { return d.PID != 0 }).PID
	r.clk.advance(readyDeadline)
	r.clk.awaitTimers(1, childTerminateGrace)
	if d := r.row("mute"); d.State != StateStopping || d.PID != pid {
		t.Errorf("inside the grace: %+v", d)
	}
	wantCode(t, r.ask(ControlRequest{Op: OpPrepare, RequestID: "early", Daemons: []string{"mute"}}), CodeBusy)
	r.clk.advance(childTerminateGrace)
	reply := <-done
	wantCode(t, reply, CodeNotReady)
	if d := r.row("mute"); d.State != StateFailed || d.PID != 0 || !strings.Contains(d.Error, "did not report ready") {
		t.Errorf("mute = %+v", d)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("mute's process %d is still there: %v", pid, err)
	}
	r.ask(ControlRequest{Op: OpCancel, Handle: h})
	if d := r.row("fix"); d != fix {
		t.Errorf("a sibling's failure or a cancel touched a ready daemon: %+v, then %+v", fix, d)
	}
	// The same handle does not start it again; a new preparation does.
	wantCode(t, <-r.commit(h), CodeNotReady)
	done = r.commit(r.prepare("two", "mute"))
	r.nextStart()
	r.say("mute", "ready mute")
	if reply := <-done; !reply.OK {
		t.Errorf("the retry: %+v", reply.Failure)
	}
	r.until("mute", inState(StateReady))
	// mute ignores SIGTERM, so teardown needs its grace to pass; fix's is armed beside it.
	go func() { r.clk.awaitTimers(2, childTerminateGrace); r.clk.advance(childTerminateGrace) }()
	r.stop()
}

func TestAReportedFailureStopsAtOnceAndKeepsTheAddress(t *testing.T) {
	addr := freeAddress(t)
	r := newRig(t, nil, daemon("fix", "listen", addr),
		daemon("absent", "cmd", []string{"/nonexistent/yolo-no-such-binary"}),
		daemon("once", "restart", "no"))
	for i, line := range []string{"failed fix port 9 is taken", "nonsense", "ready other"} {
		done := r.commit(r.prepare(fmt.Sprint(i), "fix"))
		r.nextStart()
		r.say("fix", line)
		reply := <-done
		wantCode(t, reply, CodeNotReady)
		d := reply.Daemons[0]
		if d.State != StateFailed || d.Address != addr || !strings.Contains(d.Error, strings.TrimPrefix(line, "failed fix ")) {
			t.Errorf("%q: %+v", line, d)
		}
	}
	reply := <-r.commit(r.prepare("absent", "absent"))
	wantCode(t, reply, CodeNotReady)
	if d := reply.Daemons[0]; !strings.Contains(d.Error, "yolo-no-such-binary") {
		t.Errorf("a spawn failure is not named: %+v", d)
	}
	done := r.commit(r.prepare("once", "once"))
	r.nextStart()
	r.say("once", "exit")
	reply = <-done
	wantCode(t, reply, CodeNotReady)
	if d := reply.Daemons[0]; d.State != StateFailed || !strings.Contains(d.Error, "exited before") {
		t.Errorf("once = %+v", d)
	}
}

// A LOST REPLY LOSES NOTHING: the caller that went away finds the outcome in status.
func TestALostCommitReplyIsAnsweredByStatus(t *testing.T) {
	r := newRig(t, nil, daemon("fix"))
	h := r.prepare("one", "fix")
	conn, err := net.Dial("unix", controlSocketPath())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(ControlRequest{Version: ControlVersion, Instance: "launch-1", Op: OpCommit, Handle: h, Snapshot: "snap"})
	if _, err := conn.Write(b); err != nil {
		t.Fatal(err)
	}
	conn.(*net.UnixConn).CloseWrite()
	r.nextStart()
	conn.Close()
	r.say("fix", "ready fix")
	first := r.until("fix", inState(StateReady))
	if reply := <-r.commit(h); !reply.OK || reply.Daemons[0] != first {
		t.Errorf("the retry changed the daemon: %+v, then %+v", first, reply)
	}
}

// EVERY REFUSAL COMES BEFORE ANYTHING STARTS.
func TestRefusalsStartNothing(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	boot := []Spec{{Name: "boot", Cmd: []string{"/bin/sh", "-c", "exit 0"}, Restart: "no"}}
	r := newRig(t, boot, daemon("fix"), daemon("tok", "caller_token", true), daemon("boot"),
		daemon("twice"), daemon("twice", "restart", "no"),
		daemon("held", "listen", taken.Addr().String()))
	h, tok := r.prepare("one", "fix"), r.prepare("tok", "tok")
	big := `{"version":1,"op":"status","instance":"` + strings.Repeat("x", maxRequestBytes) + `"}`
	raw := func(body string) ControlReply {
		conn, err := net.Dial("unix", controlSocketPath())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		// The supervisor stops reading past the limit, so the tail of this may not be taken.
		go func() { _, _ = conn.Write([]byte(body)); _ = conn.(*net.UnixConn).CloseWrite() }()
		var reply ControlReply
		if err := json.NewDecoder(conn).Decode(&reply); err != nil {
			t.Errorf("no reply to %.80s: %v", body, err)
		}
		return reply
	}
	prepare := func(id string, names ...string) ControlReply {
		return r.ask(ControlRequest{Op: OpPrepare, RequestID: id, Daemons: names})
	}
	for _, tc := range []struct {
		name, code string
		reply      ControlReply
	}{
		{"unknown name beside a known one", CodeUnknownDaemon, prepare("a", "fix", "nobody")},
		{"stale instance", CodeStaleInstance, r.ask(ControlRequest{Op: OpCommit, Instance: "launch-0", Handle: h, Snapshot: "snap"})},
		{"no instance", CodeStaleInstance, raw(`{"version":1,"op":"prepare","request_id":"b","daemons":["fix"]}`)},
		{"conflicting definitions", CodeConflict, prepare("c", "twice")},
		{"a boot daemon's name", CodeConflict, prepare("d", "boot")},
		{"a request id reused", CodeConflict, prepare("one", "tok")},
		{"a key given twice", CodeMalformed, raw(`{"version":1,"op":"status","op":"commit"}`)},
		{"over 1 MiB", CodeTooLarge, raw(big)},
		{"a command", CodeMalformed, raw(`{"version":1,"instance":"launch-1","op":"prepare","request_id":"e","daemons":["fix"],"cmd":["sh"]}`)},
		{"a daemon that is not a name", CodeMalformed, raw(`{"version":1,"instance":"launch-1","op":"prepare","request_id":"e","daemons":[{"name":"fix"}]}`)},
		{"two requests", CodeMalformed, raw(`{"version":1,"op":"status"}{}`)},
		{"another version", CodeUnsupportedVersion, raw(`{"version":2,"op":"status"}`)},
		{"another operation", CodeMalformed, r.ask(ControlRequest{Op: "stop"})},
		{"commit naming daemons", CodeMalformed, r.ask(ControlRequest{Op: OpCommit, Handle: h, Snapshot: "snap", Daemons: []string{"fix"}})},
		{"unknown handle", CodeUnknownHandle, r.ask(ControlRequest{Op: OpCommit, Handle: "h", Snapshot: "snap"})},
		{"unreadable snapshot", CodeSnapshot, r.ask(ControlRequest{Op: OpCommit, Handle: h, Snapshot: "gone"})},
		{"no token in the snapshot", CodeSnapshot, <-r.commit(tok)},
		{"address in use", CodeAddress, prepare("f", "held")},
	} {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, tc.reply, tc.code) })
	}
	for _, d := range r.ask(ControlRequest{Op: OpStatus}).Daemons {
		if !d.Boot && (d.Generation != 0 || d.State != StateEligible && d.State != StatePrepared) {
			t.Errorf("a refused request started something: %+v", d)
		}
	}
	// The client refuses an oversized request itself, and sends nothing.
	var out, errOut bytes.Buffer
	if rc := ControlMain(nil, strings.NewReader(big), &out, &errOut); rc != 2 || out.Len() != 0 {
		t.Errorf("client: rc %d, stdout %q", rc, out.String())
	}
}

// TEARDOWN COVERS AN ADDED DAEMON, and the socket goes with the supervisor.
func TestStoppingTheSupervisorStopsAddedDaemons(t *testing.T) {
	r := newRig(t, nil, daemon("fix"))
	done := r.commit(r.prepare("one", "fix"))
	r.nextStart()
	r.say("fix", "ready fix")
	pid := (<-done).Daemons[0].PID
	r.stop()
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("process %d outlived its supervisor: %v", pid, err)
	}
	if ControlAnswers() {
		t.Error("the control socket still answers")
	}
	var out, errOut bytes.Buffer
	if rc := ControlMain(nil, strings.NewReader(`{"version":1,"op":"status"}`), &out, &errOut); rc != 3 ||
		!strings.Contains(errOut.String(), "fresh launch") {
		t.Errorf("a client with no supervisor: rc %d, %q", rc, errOut.String())
	}
}

func TestTheControlSocketIsTheOwnersAndOneSupervisors(t *testing.T) {
	useControlDir(t)
	if err := os.Mkdir(ControlDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ln, lock, err := openControl()
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{ControlDir: 0o700, controlSocketPath(): 0o600} {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want mode %o", path, fi.Mode(), err, want)
		}
	}
	if _, _, err := openControl(); !errors.Is(err, errControlHeld) {
		t.Errorf("a second supervisor: %v", err)
	}
	// A dead supervisor leaves its socket behind and its lock free.
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	lock.Close()
	ln, lock, err = openControl()
	if err != nil {
		t.Fatalf("after a dead supervisor: %v", err)
	}
	ln.Close()
	lock.Close()
}

func TestParseAdditions(t *testing.T) {
	adds, conflicts, problems := ParseAdditions(`[
		{"name":"a","cmd":["x","{listen}"],"listen":"127.0.0.1:9","caller_token":true,"any_port":true},
		{"name":"a","cmd":["x","{listen}"],"listen":"127.0.0.1:9","caller_token":true,"any_port":true},
		{"name":"boot","cmd":["x"]}, {"name":"b","cmd":["x"]}, {"name":"b","cmd":["y"]},
		{"name":"public","cmd":["x"],"listen":"0.0.0.0:9"}, {"name":"fixed","cmd":["x"],"listen":"127.0.0.1:9","any_port":true},
		{"name":"nowhere","cmd":["{listen}"]}, {"name":"two words","cmd":["x"]}, {"name":"typed","cmd":["x"],"listen":9}, 7]`,
		[]Spec{{Name: "boot"}})
	if len(adds) != 1 || adds[0].Name != "a" || !adds[0].CallerToken || !adds[0].AnyPort || adds[0].Restart != "on-failure" {
		t.Errorf("additions = %+v", adds)
	}
	if !conflicts["boot"] || !conflicts["b"] || conflicts["a"] {
		t.Errorf("conflicts = %v", conflicts)
	}
	if len(problems) != 8 {
		t.Errorf("problems = %q", problems)
	}
}

// What the boot hydrated from ITS entry is not the launch's, so a later entry's values replace it.
func TestTheBootEntrysValuesAreNotTheLaunchs(t *testing.T) {
	env := launchEnviron([]string{"PATH=/bin", "OLD=boot", "KEPT=launch"}, "/h", func(home, snapshot string) (Inputs, error) {
		if home != "/h" || snapshot != "" {
			t.Errorf("read %q, %q", home, snapshot)
		}
		return Inputs{Exports: map[string]string{"GONE": "x"}, Defaults: map[string]string{"OLD": "boot", "KEPT": "file"}}, nil
	})
	if len(env) != 2 || env["PATH"] != "/bin" || env["KEPT"] != "launch" {
		t.Errorf("env = %v", env)
	}
}

func FuzzParseControlRequest(f *testing.F) {
	for _, s := range []string{`{"version":1,"op":"status"}`, `{"op":"a","op":"b"}`, `{"OP":"status"}`, `[]`, `{`, `{} {}`,
		`{"version":1,"op":"prepare","instance":"i","request_id":"r","daemons":["a","a"]}`, `{"daemons":null}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		req, err := parseControlRequest(data)
		if err != nil {
			return
		}
		b, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		again, err := parseControlRequest(b)
		if err != nil || fmt.Sprint(again) != fmt.Sprint(req) {
			t.Errorf("%q read as %+v, which reads back as %+v (%v)", data, req, again, err)
		}
	})
}
