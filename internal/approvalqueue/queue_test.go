package approvalqueue

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/fakeyolo"
	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/model"
)

// envRunMain makes the test binary act as `yolo approve --web`: it runs Main on the process's real
// standard streams and exits with its code. TestMainRefusesWhenStandardOutputIsNotATerminal
// re-executes the binary this way, so the terminal check in Main is reached for real.
const envRunMain = "APPROVALQUEUE_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if fakeyolo.MaybeRun() {
		return
	}
	if os.Getenv(envRunMain) != "" {
		os.Exit(Main(nil))
	}
	os.Exit(m.Run())
}

const guard = 60 * time.Second

func td(name string) string {
	p, _ := filepath.Abs(filepath.Join("testdata", name))
	return p
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
	ch chan string // every complete line
}

func newSyncBuf() *syncBuf { return &syncBuf{ch: make(chan string, 1000)} }

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.b.Write(p)
	for _, l := range strings.SplitAfter(string(p), "\n") {
		if strings.HasSuffix(l, "\n") {
			select {
			case s.ch <- strings.TrimRight(l, "\n"):
			default:
			}
		}
	}
	return len(p), nil
}
func (s *syncBuf) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func waitLine(t *testing.T, s *syncBuf, prefix string) string {
	t.Helper()
	timeout := time.After(guard)
	for {
		select {
		case l := <-s.ch:
			if strings.HasPrefix(l, prefix) {
				return l
			}
		case <-timeout:
			t.Fatalf("no line starting %q; output:\n%s", prefix, s.String())
		}
	}
}

func TestRefusesNonLoopbackListen(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", "192.168.1.5:8080", ":0", "[::]:0", "example.com:80", "nonsense"} {
		out, errb := newSyncBuf(), newSyncBuf()
		err := run(context.Background(), Env{Args: []string{"--listen", addr}, Stdin: strings.NewReader(""), Stdout: out, Stderr: errb, StdoutIsTerminal: true})
		if err == nil || !strings.Contains(err.Error(), "--listen") || !strings.Contains(err.Error(), "127.0.0.1:0") {
			t.Errorf("%q: %v", addr, err)
		}
		if strings.Contains(out.String(), "#code=") {
			t.Errorf("%q printed a link", addr)
		}
	}
	// Other spellings of loopback are refused with their own explanation.
	err := run(context.Background(), Env{Args: []string{"--listen", "[::1]:0"}, Stdin: strings.NewReader(""), Stdout: newSyncBuf(), Stderr: newSyncBuf(), StdoutIsTerminal: true})
	if err == nil || !strings.Contains(err.Error(), "loopback but not 127.0.0.1") {
		t.Fatalf("::1: %v", err)
	}
}

func TestRefusesToStartWhenStandardOutputIsNotATerminal_T12(t *testing.T) {
	out, errb := newSyncBuf(), newSyncBuf()
	err := run(context.Background(), Env{Args: nil, Stdin: strings.NewReader(""), Stdout: out, Stderr: errb, StdoutIsTerminal: false})
	if err == nil || !strings.Contains(err.Error(), "not a terminal") || !strings.Contains(err.Error(), "run `yolo approve --web` directly in a terminal") {
		t.Fatalf("%v", err)
	}
	if strings.Contains(out.String()+errb.String(), "#code=") || strings.Contains(out.String(), "http://") {
		t.Fatalf("a link was printed:\n%s%s", out.String(), errb.String())
	}
}

func TestStartupErrors(t *testing.T) {
	err := run(context.Background(), Env{Yolo: filepath.Join(t.TempDir(), "nope"), Stdin: strings.NewReader(""), Stdout: newSyncBuf(), Stderr: newSyncBuf(), StdoutIsTerminal: true})
	if err == nil || !strings.Contains(err.Error(), "yolo approve --json") {
		t.Fatalf("missing yolo: %v", err)
	}
	refusal, _ := os.ReadFile(td("injail-approve-refusal.stderr.txt"))
	fake := fakeyolo.Install(t, fakeyolo.Script{JSON: []fakeyolo.Run{{Exit: 2, Stderr: string(refusal)}}})
	out := newSyncBuf()
	err = run(context.Background(), Env{Yolo: fake, Stdin: strings.NewReader(""), Stdout: out, Stderr: newSyncBuf(), StdoutIsTerminal: true})
	if err == nil || !strings.Contains(err.Error(), "host-only") {
		t.Fatalf("in-jail refusal must be the startup error: %v", err)
	}
	if strings.Contains(out.String(), "#code=") {
		t.Fatal("printed a link despite the refusal")
	}
}

// watchOpening turns the recorded snapshot into the "state" line that opens a watch.
func watchOpening(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(td("approve-json-populated.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m["event"] = "state"
	line, _ := json.Marshal(m)
	p := filepath.Join(dir, "watch-open.jsonl")
	if err := os.WriteFile(p, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEndToEndAgainstTheFakeYolo(t *testing.T) {
	dir := t.TempDir()
	rec := filepath.Join(dir, "rec.jsonl")
	fake := fakeyolo.Install(t, fakeyolo.Script{Record: rec,
		JSON:  []fakeyolo.Run{{Stdout: td("approve-json-populated.json")}},
		Watch: []fakeyolo.Run{{Stdout: watchOpening(t, dir), Block: true}}})
	out, errb := newSyncBuf(), newSyncBuf()
	stdinR, stdinW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, Env{Yolo: fake, Args: []string{"--reconcile", "50ms", "--no-open"}, Stdin: stdinR, Stdout: out, Stderr: errb, StdoutIsTerminal: true})
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("run returned %v", err)
			}
		case <-time.After(guard):
			t.Error("run did not return after cancel")
		}
	}()

	link := waitLine(t, out, "Open: ")
	m := regexp.MustCompile(`^Open: (http://127\.0\.0\.1:\d+)/#code=([A-Za-z0-9_-]{22})$`).FindStringSubmatch(link)
	if m == nil {
		t.Fatalf("link line %q", link)
	}
	origin, code := m[1], m[2]
	cli := &http.Client{Timeout: guard}
	do := func(method, path string, hdr map[string]string, body string) (int, string) {
		req, _ := http.NewRequest(method, origin+path, strings.NewReader(body))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	session := func(c string) (int, string) {
		return do("POST", "/api/session", map[string]string{"Origin": origin, "Content-Type": "application/json"}, `{"code":"`+c+`"}`)
	}
	st, body := session(code)
	if st != 200 {
		t.Fatalf("exchange: %d", st)
	}
	var tok struct{ Token string }
	json.Unmarshal([]byte(body), &tok)

	// Wait, by polling the model through the API, until the queue is Live with six pending.
	var pub model.Published
	deadline := time.Now().Add(guard)
	for {
		st, body := do("GET", "/api/state", map[string]string{"Authorization": "Bearer " + tok.Token}, "")
		if st != 200 {
			t.Fatalf("state: %d", st)
		}
		pub = model.Published{}
		if err := json.Unmarshal([]byte(body), &pub); err != nil {
			t.Fatal(err)
		}
		if pub.Freshness.State == model.FreshLive && len(pub.Pending) == 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never live with 6 pending: %+v", pub.Freshness)
		}
		time.Sleep(10 * time.Millisecond) // polling cadence only; the pass condition is the state
	}
	if len(pub.Sources) != 3 {
		t.Fatalf("sources: %d", len(pub.Sources))
	}

	// Enter mints a new link and burns the old one.
	stdinW.Write([]byte("\n"))
	var link2 string
	for {
		link2 = waitLine(t, out, "Open: ")
		if link2 != link {
			break
		}
	}
	code2 := link2[strings.Index(link2, "#code=")+6:]
	if code2 == code {
		t.Fatal("Enter did not mint a fresh code")
	}
	if st, _ := session(code2); st != 200 {
		t.Fatalf("fresh code: %d", st)
	}

	// Five failed exchanges print one warning on the terminal and burn nothing: the right code
	// still works afterwards.
	stdinW.Write([]byte("\n"))
	var link3 string
	for {
		link3 = waitLine(t, out, "Open: ")
		if link3 != link2 {
			break
		}
	}
	code3 := link3[strings.Index(link3, "#code=")+6:]
	for i := 0; i < 5; i++ {
		if st, _ := session("wrong-code"); st != 401 {
			t.Fatalf("bad code: %d", st)
		}
	}
	if w := waitLine(t, out, "5 failed attempts"); !strings.Contains(w, "128-bit") || !strings.Contains(w, "press Enter") {
		t.Fatalf("warning text: %q", w)
	}
	if st, _ := session(code3); st != 200 {
		t.Fatalf("the right code after five failures: %d", st)
	}

	// Wait for at least two more --json children after the exchange, then check that neither
	// the code nor the token reached a child's argv or environment, or any output but the
	// one line that prints the code.
	n0 := len(fakeyolo.Calls(t, rec))
	for len(fakeyolo.Calls(t, rec)) < n0+3 {
		time.Sleep(10 * time.Millisecond)
		if time.Now().After(deadline.Add(guard)) {
			t.Fatal("no further children")
		}
	}
	recBytes, _ := os.ReadFile(rec)
	for _, secret := range []string{code, code2, code3, tok.Token} {
		if bytes.Contains(recBytes, []byte(secret)) {
			t.Fatalf("a secret reached a child's argv or environment")
		}
		if strings.Contains(errb.String(), secret) {
			t.Fatalf("a secret was logged:\n%s", errb.String())
		}
	}
	for _, l := range strings.Split(out.String(), "\n") {
		if !strings.HasPrefix(l, "Open: ") && (strings.Contains(l, code) || strings.Contains(l, code2) || strings.Contains(l, tok.Token)) {
			t.Fatalf("secret printed outside the link line: %q", l)
		}
	}
	for _, c := range fakeyolo.Calls(t, rec) {
		if len(c.Args) < 2 || c.Args[0] != "approve" || c.Args[1] == "allow" || len(c.Args) > 3 {
			t.Fatalf("a child ran with unexpected arguments %v: the queue must only list and watch", c.Args)
		}
	}
	cmdline, _ := os.ReadFile("/proc/self/cmdline")
	if bytes.Contains(cmdline, []byte(tok.Token)) {
		t.Fatal("token in argv")
	}
}

func scanTreeForSecrets(t *testing.T, roots []string, allowPath string, secrets ...string) {
	t.Helper()
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if allowPath != "" && path == allowPath {
				return nil
			}
			b, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			for _, s := range secrets {
				if s != "" && bytes.Contains(b, []byte(s)) {
					t.Errorf("secret %q found in %s", s, path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", root, err)
		}
	}
}

func TestNoSecretResidueEndToEnd(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	logsDir := filepath.Join(home, ".local", "share", "yolo-jail", "logs")
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	for _, d := range []string{logsDir, cfgDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(logsDir, "launch.log"), []byte("existing log\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ws := filepath.Join(base, "workspace")
	if err := os.MkdirAll(filepath.Join(ws, ".yolo", "logs"), 0o700); err != nil {
		t.Fatal(err)
	}

	tmpDir := filepath.Join(base, "tmp")
	launchRoot := filepath.Join(tmpDir, "launch")
	if err := os.MkdirAll(launchRoot, 0o700); err != nil {
		t.Fatal(err)
	}

	scriptDir := filepath.Join(base, "script")
	if err := os.MkdirAll(scriptDir, 0o700); err != nil {
		t.Fatal(err)
	}
	populated := td("approve-json-populated.json")
	watchFile := watchOpening(t, scriptDir)

	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", tmpDir)
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Chdir(ws)

	rec := filepath.Join(base, "rec.jsonl")
	jsonRuns := []fakeyolo.Run{{Stdout: populated}}
	var jsonPipe string
	if runtime.GOOS == "linux" {
		jsonPipe = filepath.Join(base, "json2.fifo")
		if err := syscall.Mkfifo(jsonPipe, 0o600); err != nil {
			t.Fatalf("mkfifo %s: %v", jsonPipe, err)
		}
		// Run 0 is the pre-server startup snapshot (must exit before "Open:" is printed).
		// Run 1 is held open on jsonPipe so /proc/<pid>/environ is inspected deterministically.
		jsonRuns = []fakeyolo.Run{
			{Stdout: populated},
			{Stdout: populated, WaitExitPipe: jsonPipe},
			{Stdout: populated},
		}
	}
	fake := fakeyolo.Install(t, fakeyolo.Script{
		Record: rec,
		JSON:   jsonRuns,
		Watch:  []fakeyolo.Run{{Stdout: watchFile, Block: true}},
	})

	out, errb := newSyncBuf(), newSyncBuf()
	opened := make(chan string, 4)
	stdinR, _ := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	fixedNow := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	go func() {
		done <- run(ctx, Env{
			Yolo:             fake,
			Args:             []string{"--reconcile", "50ms"},
			LaunchRoot:       launchRoot,
			Open:             func(path string) error { opened <- path; return nil },
			Now:              func() time.Time { return fixedNow },
			Stdin:            stdinR,
			Stdout:           out,
			Stderr:           errb,
			StdoutIsTerminal: true,
		})
	}()
	stopped := false
	stopQueue := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("run returned %v", err)
			}
		case <-time.After(guard):
			t.Error("run did not return after cancel")
		}
	}
	defer stopQueue()

	link := waitLine(t, out, "Open: ")
	m := regexp.MustCompile(`^Open: (http://127\.0\.0\.1:\d+)/#code=([A-Za-z0-9_-]{22})$`).FindStringSubmatch(link)
	if m == nil {
		t.Fatalf("link line %q", link)
	}
	origin, code := m[1], m[2]

	var launchPath string
	select {
	case launchPath = <-opened:
	case <-time.After(guard):
		t.Fatal("opener was never called")
	}
	if strings.Contains(launchPath, code) {
		t.Fatalf("launcher path %q contains code", launchPath)
	}

	roots := []string{home, ws, tmpDir}
	// Before exchange: only the launcher file may hold the code.
	scanTreeForSecrets(t, roots, launchPath, code)

	cli := &http.Client{Timeout: guard}
	do := func(method, path string, hdr map[string]string, body string) (int, string) {
		req, _ := http.NewRequest(method, origin+path, strings.NewReader(body))
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	st, body := do("POST", "/api/session", map[string]string{"Origin": origin, "Content-Type": "application/json"}, `{"code":"`+code+`"}`)
	if st != 200 {
		t.Fatalf("exchange: %d", st)
	}
	var tok struct{ Token string }
	if err := json.Unmarshal([]byte(body), &tok); err != nil || tok.Token == "" {
		t.Fatalf("bad session response: %v %q", err, body)
	}

	// Wait until the queue is Live (watch child has emitted its opening state) via SSE rather
	// than polling, and also carry secrets in query/header to verify the server log omits them.
	streamCtx, streamCancel := context.WithTimeout(ctx, guard)
	defer streamCancel()
	sreq, err := http.NewRequestWithContext(streamCtx, "GET", origin+"/api/stream?token="+tok.Token+"&code="+code, nil)
	if err != nil {
		t.Fatal(err)
	}
	sreq.Header.Set("Authorization", "Bearer "+tok.Token)
	sresp, err := (&http.Client{}).Do(sreq)
	if err != nil {
		t.Fatal(err)
	}
	if sresp.StatusCode != 200 {
		sresp.Body.Close()
		t.Fatalf("stream: %d", sresp.StatusCode)
	}
	br := bufio.NewReader(sresp.Body)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			sresp.Body.Close()
			t.Fatalf("reading stream before live: %v", err)
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var pub model.Published
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &pub); err != nil {
			sresp.Body.Close()
			t.Fatal(err)
		}
		if pub.Freshness.State == model.FreshLive {
			break
		}
	}
	sresp.Body.Close()
	streamCancel()

	// Also exercise /api/state with secrets in query and header to verify the server log omits them.
	if st, _ := do("GET", "/api/state?token="+tok.Token+"&code="+code, map[string]string{"Authorization": "Bearer " + tok.Token}, ""); st != 200 {
		t.Fatalf("state: %d", st)
	}

	// After exchange: the launcher file must be gone and neither code nor token may appear
	// anywhere on disk.
	if _, err := os.Stat(launchPath); !os.IsNotExist(err) {
		t.Fatalf("launcher file survived exchange: %v", err)
	}
	scanTreeForSecrets(t, roots, "", code, tok.Token)

	// Wait for at least one watch child and two json children so all child paths are exercised.
	deadline := time.Now().Add(guard)
	var calls []fakeyolo.Call
	for {
		calls = fakeyolo.Calls(t, rec)
		var watches, jsons int
		for _, c := range calls {
			switch c.Mode {
			case "watch":
				watches++
			case "json":
				jsons++
			}
		}
		if watches >= 1 && jsons >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected watch and json children, got %+v", calls)
		}
		time.Sleep(10 * time.Millisecond)
	}

	for _, c := range calls {
		for _, a := range c.Args {
			if strings.Contains(a, code) || strings.Contains(a, tok.Token) {
				t.Fatalf("secret in child args %v", c.Args)
			}
		}
		for _, e := range c.Env {
			if strings.Contains(e, code) || strings.Contains(e, tok.Token) {
				t.Fatalf("secret in child env")
			}
		}
	}

	if runtime.GOOS == "linux" {
		checkProc := func(pid int) {
			for _, name := range []string{"cmdline", "environ"} {
				p := filepath.Join("/proc", strconv.Itoa(pid), name)
				b, err := os.ReadFile(p)
				if err != nil {
					t.Fatalf("reading %s: %v", p, err)
				}
				for _, s := range []string{code, tok.Token} {
					if bytes.Contains(b, []byte(s)) {
						t.Fatalf("secret found in %s", p)
					}
				}
			}
		}
		checkProc(os.Getpid())
		watchChecked := false
		jsonCount := 0
		secondJSONChecked := false
		for _, c := range calls {
			switch c.Mode {
			case "watch":
				checkProc(c.Pid)
				watchChecked = true
			case "json":
				jsonCount++
				if jsonCount == 2 {
					checkProc(c.Pid)
					secondJSONChecked = true
				}
			}
		}
		f, err := os.OpenFile(jsonPipe, os.O_WRONLY, 0)
		if err != nil {
			t.Fatalf("opening release pipe %s: %v", jsonPipe, err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("closing release pipe %s: %v", jsonPipe, err)
		}
		if !watchChecked {
			t.Fatal("did not inspect any watch child in /proc")
		}
		if !secondJSONChecked {
			t.Fatal("did not inspect second json child in /proc")
		}
	}

	// Shut down and verify no residue remains on disk or in LaunchRoot.
	stopQueue()
	scanTreeForSecrets(t, roots, "", code, tok.Token)
	entries, err := os.ReadDir(launchRoot)
	if err != nil {
		t.Fatalf("reading launchRoot: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("launchRoot not empty after shutdown: %v", entries)
	}

	for _, secret := range []string{code, tok.Token} {
		if strings.Contains(errb.String(), secret) {
			t.Fatalf("secret logged to stderr:\n%s", errb.String())
		}
	}
	for _, l := range strings.Split(out.String(), "\n") {
		if !strings.HasPrefix(l, "Open: ") && (strings.Contains(l, code) || strings.Contains(l, tok.Token)) {
			t.Fatalf("secret printed outside Open line: %q", l)
		}
	}
}
