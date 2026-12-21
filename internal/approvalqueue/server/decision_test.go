package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/decider"
	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/hub"
	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/model"
	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/supervisor"
	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

const (
	reqA = "r-0123456789abcdef0123456789abcdef"
	reqB = "r-fedcba9876543210fedcba9876543210"
)

// fakeDecider counts invocations and answers with a fixed outcome; it never runs yolo.
type fakeDecider struct {
	mu    sync.Mutex
	calls []string
	out   decider.Outcome
}

func (f *fakeDecider) Decide(_ context.Context, id, action string, note *string) decider.Outcome {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := id + " " + action
	if note != nil {
		line += " note=" + *note
	}
	f.calls = append(f.calls, line)
	return f.out
}

func (f *fakeDecider) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.calls) }

// fakeState is what the fake yolo store currently holds; refresh reads it like a snapshot.
type fakeState struct {
	mu  sync.Mutex
	st  model.StateView
	err bool
}

func (f *fakeState) refresh(h *hub.Hub) func(context.Context) model.Input {
	return func(context.Context) model.Input {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.err {
			return nil
		}
		in := model.SnapshotOK{State: f.st, FetchStart: h.Now()}
		h.Apply(in)
		return in
	}
}

func pendingReq(id, source string, argv ...string) model.RequestView {
	return model.RequestView{
		Schema: 1, ID: id, Source: source, State: "pending", Jail: "jail", Workspace: "/ws", Set: "set",
		Argv: argv, Repo: "o/r", CommandDigest: "cd", StdinDigest: "sd",
		Filed: time.Now(), Expires: time.Now().Add(time.Hour),
	}
}

type decisionEnv struct {
	t      *testing.T
	srv    *Server
	h      *hub.Hub
	fake   *fakeState
	dec    *fakeDecider
	logs   *bytes.Buffer
	tok    string
	origin string
	host   string
}

func newDecisionEnv(t *testing.T, st model.StateView, out decider.Outcome) *decisionEnv {
	t.Helper()
	h := hub.New(model.Options{Loc: time.UTC}, time.Now)
	auth := NewAuth(nil)
	logs := &bytes.Buffer{}
	fake := &fakeState{st: st}
	dec := &fakeDecider{out: out}
	e := &decisionEnv{t: t, h: h, fake: fake, dec: dec, logs: logs}
	srv := New(Config{Hub: h, Auth: auth, Assets: nil, StreamInterval: time.Hour, Decider: dec,
		Logger: log.New(logs, "", 0)})
	srv.cfg.Refresh = fake.refresh(h)
	e.srv = srv
	e.host = "127.0.0.1:8123"
	e.origin = "http://" + e.host
	e.tok, _ = auth.Exchange(auth.NewCode())
	fake.refresh(h)(context.Background())
	t.Cleanup(srv.Close)
	return e
}

// call posts body to the decision route and returns the status and body.
func (e *decisionEnv) call(body string, hdr map[string]string) (int, []byte) {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/decision", strings.NewReader(body))
	req.Host = e.host
	req.Header.Set("Origin", e.origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.tok)
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	e.srv.Handler(8123).ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// view fetches /api/state and returns the pending request with the given id.
func (e *decisionEnv) view(id string) model.PendingOut {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	req.Host = e.host
	req.Header.Set("Authorization", "Bearer "+e.tok)
	rec := httptest.NewRecorder()
	e.srv.Handler(8123).ServeHTTP(rec, req)
	var p model.Published
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		e.t.Fatalf("state: %v", err)
	}
	for _, r := range p.Pending {
		if r.ID == id {
			return r
		}
	}
	e.t.Fatalf("request %s not in state", id)
	return model.PendingOut{}
}

func decBody(id, action, digest, nonce string, note *string) string {
	m := map[string]any{"id": id, "action": action, "view_digest": digest, "nonce": nonce}
	if note != nil {
		m["note"] = *note
	}
	b, _ := json.Marshal(m)
	return string(b)
}

type outcomeBody struct {
	Outcome string `json:"outcome"`
	Exit    int    `json:"exit"`
	Message string `json:"message"`
	View    struct {
		Pending []struct {
			ID    string `json:"id"`
			Nonce string `json:"nonce"`
		} `json:"pending"`
	} `json:"view"`
}

func parseOutcome(t *testing.T, b []byte) outcomeBody {
	t.Helper()
	var o outcomeBody
	if err := json.Unmarshal(b, &o); err != nil {
		t.Fatalf("response %q: %v", b, err)
	}
	return o
}

func coreState(reqs ...model.RequestView) model.StateView {
	return model.StateView{Schema: 1, Requests: reqs, Sources: []model.SourceView{{Source: "github", Status: "ok", Authority: "core"}}}
}

// T15: the request changed between display and click, so the route answers 409 with a fresh
// view and invokes nothing.
func TestChangedRequestIs409FreshViewAndRunsNothing_T15(t *testing.T) {
	e := newDecisionEnv(t, coreState(pendingReq(reqA, "github", "pr", "view")), decider.Outcome{Kind: "exit"})
	v := e.view(reqA)
	e.fake.mu.Lock()
	e.fake.st = coreState(pendingReq(reqA, "github", "pr", "merge"))
	e.fake.mu.Unlock()
	code, body := e.call(decBody(reqA, "allow-once", v.ViewDigest, v.Nonce, nil), nil)
	if code != http.StatusConflict {
		t.Fatalf("status %d, want 409", code)
	}
	if o := parseOutcome(t, body); o.Outcome != "stale" || len(o.View.Pending) != 1 || o.View.Pending[0].Nonce == "" || o.View.Pending[0].Nonce == v.Nonce {
		t.Fatalf("409 body %+v: want stale with a fresh nonce", o)
	}
	if n := e.dec.count(); n != 0 {
		t.Fatalf("%d invocations, want 0", n)
	}
}

// T16: a deny-only source (anything but core) gets no allow; a forged allow is 409 and runs
// nothing, while deny still runs.
func TestDenyOnlySourceRefusesAllowAndRunsNothing_T16(t *testing.T) {
	st := model.StateView{Schema: 1, Requests: []model.RequestView{pendingReq(reqA, "github", "pr")},
		Sources: []model.SourceView{{Source: "github", Status: "removed", Authority: "deny-only"}}}
	e := newDecisionEnv(t, st, decider.Outcome{Kind: "exit"})
	v := e.view(reqA)
	code, body := e.call(decBody(reqA, "allow-once", v.ViewDigest, v.Nonce, nil), nil)
	if code != http.StatusConflict || parseOutcome(t, body).Outcome != "stale" {
		t.Fatalf("forged allow: %d %s", code, body)
	}
	if e.dec.count() != 0 {
		t.Fatal("a forged allow invoked yolo")
	}
	v2 := e.view(reqA)
	if code, _ := e.call(decBody(reqA, "deny", v2.ViewDigest, v2.Nonce, nil), nil); code != http.StatusOK {
		t.Fatalf("deny on deny-only: %d, want 200", code)
	}
	if e.dec.count() != 1 {
		t.Fatalf("deny did not invoke yolo once")
	}
}

// T17: invalid ids, actions, notes, bodies and headers are 400 with zero invocations.
func TestInvalidInputIsRefusedBeforeAnyInvocation_T17(t *testing.T) {
	e := newDecisionEnv(t, coreState(pendingReq(reqA, "github", "pr")), decider.Outcome{Kind: "exit"})
	v := e.view(reqA)
	long := strings.Repeat("x", 501)
	blank := "   "
	note := "fine"
	bad := []string{
		decBody("--deny", "allow-once", v.ViewDigest, v.Nonce, nil),
		decBody("r-"+strings.Repeat("a", 31), "allow-once", v.ViewDigest, v.Nonce, nil),
		decBody("r-"+strings.Repeat("a", 33), "allow-once", v.ViewDigest, v.Nonce, nil),
		decBody("r-"+strings.Repeat("A", 32), "allow-once", v.ViewDigest, v.Nonce, nil),
		decBody("r-../"+strings.Repeat("a", 29), "allow-once", v.ViewDigest, v.Nonce, nil),
		decBody(reqA, "--for=session", v.ViewDigest, v.Nonce, nil),
		decBody(reqA, "allow-once", "", v.Nonce, nil),
		decBody(reqA, "allow-once", v.ViewDigest, "", nil),
		decBody(reqA, "allow-once", v.ViewDigest, v.Nonce, &note),
		decBody(reqA, "deny", v.ViewDigest, v.Nonce, &blank),
		decBody(reqA, "deny", v.ViewDigest, v.Nonce, &long),
		`{"id":"` + reqA + `","action":"allow-once","view_digest":"d","nonce":"n","extra":1}`,
		`{"id":"` + reqA + `"`,
		`{"id":"` + reqA + `","action":"allow-once","view_digest":"d","nonce":"n"}{}`,
		"{\"id\":\"" + reqA + "\",\"action\":\"deny\",\"note\":\"\xff\",\"view_digest\":\"d\",\"nonce\":\"n\"}",
	}
	for i, b := range bad {
		if code, body := e.call(b, nil); code != http.StatusBadRequest {
			t.Fatalf("case %d: status %d (%s), want 400", i, code, body)
		}
	}
	if n := e.dec.count(); n != 0 {
		t.Fatalf("%d invocations on invalid input, want 0", n)
	}
	if code, _ := e.call(decBody(reqA, "allow-once", v.ViewDigest, v.Nonce, nil), map[string]string{"Content-Type": "text/plain"}); code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-JSON content type: %d", code)
	}
	if code, _ := e.call(decBody(reqA, "allow-once", v.ViewDigest, v.Nonce, nil), map[string]string{"Authorization": ""}); code != http.StatusUnauthorized {
		t.Fatalf("no bearer: %d, want 401", code)
	}
	if code, _ := e.call(decBody(reqA, "allow-once", v.ViewDigest, v.Nonce, nil), map[string]string{"Origin": "http://evil.example"}); code != http.StatusForbidden {
		t.Fatalf("foreign origin: %d, want 403", code)
	}
	if e.dec.count() != 0 {
		t.Fatal("a refused request invoked yolo")
	}
}

// T20: the same nonce twice runs yolo once and returns the first answer.
func TestSameNonceTwiceRunsOnceAndReturnsTheFirstAnswer_T20(t *testing.T) {
	e := newDecisionEnv(t, coreState(pendingReq(reqA, "github", "pr")), decider.Outcome{Kind: "exit", Exit: 0, Message: "done"})
	v := e.view(reqA)
	code1, body1 := e.call(decBody(reqA, "allow-once", v.ViewDigest, v.Nonce, nil), nil)
	code2, body2 := e.call(decBody(reqA, "allow-once", v.ViewDigest, v.Nonce, nil), nil)
	if code1 != http.StatusOK || code2 != http.StatusOK || !bytes.Equal(body1, body2) {
		t.Fatalf("first %d %s; second %d %s", code1, body1, code2, body2)
	}
	if n := e.dec.count(); n != 1 {
		t.Fatalf("%d invocations, want 1", n)
	}
}

// A nonce is bound to the request id and digest it was rendered with: the same digest on a
// different id, or a fresh digest that differs from the recorded one, is refused.
func TestNonceIsBoundToItsIDAndRecordedDigest(t *testing.T) {
	e := newDecisionEnv(t, coreState(pendingReq(reqA, "github", "pr"), pendingReq(reqB, "github", "pr")), decider.Outcome{Kind: "exit"})
	va := e.view(reqA)
	if code, _ := e.call(decBody(reqB, "allow-once", va.ViewDigest, va.Nonce, nil), nil); code != http.StatusConflict {
		t.Fatalf("nonce of %s used for %s: %d, want 409", reqA, reqB, code)
	}
	if e.dec.count() != 0 {
		t.Fatal("a nonce for another id invoked yolo")
	}

	// Recorded digest D1; the store changes so the fresh digest D2 equals what the forger sends.
	e2 := newDecisionEnv(t, coreState(pendingReq(reqA, "github", "pr")), decider.Outcome{Kind: "exit"})
	old := e2.view(reqA)
	e2.fake.mu.Lock()
	e2.fake.st = coreState(pendingReq(reqA, "github", "pr", "changed"))
	e2.fake.mu.Unlock()
	e2.fake.refresh(e2.h)(context.Background())
	newView := e2.view(reqA)
	if newView.ViewDigest == old.ViewDigest {
		t.Fatal("fixture: digest did not change")
	}
	if code, _ := e2.call(decBody(reqA, "allow-once", newView.ViewDigest, old.Nonce, nil), nil); code != http.StatusConflict {
		t.Fatalf("nonce with a digest it was not issued for: %d, want 409", code)
	}
	if e2.dec.count() != 0 {
		t.Fatal("a mismatched digest invoked yolo")
	}
}

// T18 (logs): the queue logs id, action and exit, and never the note text.
func TestDecisionLogsHoldNoNoteText_T18(t *testing.T) {
	const secret = "SECRET-NOTE-7f3a"
	e := newDecisionEnv(t, coreState(pendingReq(reqA, "github", "pr")), decider.Outcome{Kind: "exit", Exit: 0})
	v := e.view(reqA)
	note := secret
	if code, _ := e.call(decBody(reqA, "deny", v.ViewDigest, v.Nonce, &note), nil); code != http.StatusOK {
		t.Fatalf("deny: %d", code)
	}
	logged := e.logs.String()
	if strings.Contains(logged, secret) || strings.Contains(logged, "Bearer") {
		t.Fatalf("log leaks note or token: %q", logged)
	}
	if !strings.Contains(logged, "decision id="+reqA+" action=deny exit=0") {
		t.Fatalf("log %q lacks the (id, action, exit) line", logged)
	}
}

// buildYolo returns a yolo binary for the real-store tests: YOLO_TEST_MATCHED_YOLO if set, else
// a fresh go build of ../../cmd/yolo. It runs before any test sets HOME, so the Go cache resolves.
func buildYolo(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("YOLO_TEST_MATCHED_YOLO"); p != "" {
		return p
	}
	bin := filepath.Join(t.TempDir(), "yolo")
	cmd := exec.Command("go", "build", "-o", bin, "../../../cmd/yolo")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build cmd/yolo: %v\n%s", err, out)
	}
	return bin
}

// realStore sets up a throwaway HOME with live core authority for github and one filed request,
// exactly as internal/cli's approve tests do, and returns the request id and the store.
func realStore(t *testing.T) (string, *brokerstore.Store, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_USER_LAYER", "")
	cfg := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "config.jsonc"), []byte(`{"packs":["github"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sf := brokerscope.File{Source: "github", LaunchID: "bt5-launch", PID: os.Getpid(), Container: "bt5-jail",
		Workspace: filepath.Join(t.TempDir(), "workspace"), Repos: []string{"o/r"},
		Grants: []brokerscope.Grant{{Kind: brokerscope.KindRead, Repo: "*"}}}
	if err := os.MkdirAll(filepath.Join(sf.Workspace, ".yolo"), 0o700); err != nil {
		t.Fatal(err)
	}
	path, err := brokerscope.Write(sf)
	if err != nil {
		t.Fatal(err)
	}
	authority, err := ghbroker.BindAuthority(path, sf, "bt5-start")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { authority.Close() })
	d, policy, err := authority.Classify([]string{"pr", "comment", "1", "--body", "hi"}, "o/r")
	if err != nil {
		t.Fatal(err)
	}
	store := &brokerstore.Store{Dir: paths.BrokerSourceDir(ghbroker.Source), Source: ghbroker.Source, PublishRecords: true}
	q, err := store.File(brokerstore.Request{Jail: paths.JailShortHash(sf.Container), Start: "bt5-start", Workspace: sf.Workspace,
		LaunchID: sf.LaunchID, Argv: d.Argv, Repo: "o/r", Set: d.Set, Policy: policy, StdinDigest: "stdin"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authority.Revalidate(q); err != nil {
		t.Fatalf("fixture lacks core authority: %v", err)
	}
	return q.ID, store, home
}

// realEnv is the production wiring against a real store: the compiled yolo for the refresh
// snapshot and the decision, and the same hub and handler the queue runs.
func realEnv(t *testing.T, yolo, home string) *decisionEnv {
	t.Helper()
	h := hub.New(model.Options{Loc: time.Local}, time.Now)
	sup := supervisor.New(supervisor.Config{Yolo: yolo, Reconcile: time.Hour, NoInitialSnapshot: true, Now: time.Now,
		Logf: func(string, ...any) {}}, h.Apply)
	logs := &bytes.Buffer{}
	auth := NewAuth(nil)
	dec := &decider.Runner{Yolo: yolo, Home: home}
	refresh := func(ctx context.Context) model.Input {
		res := sup.Snapshot(ctx)
		if res.Input == nil {
			return nil
		}
		h.Apply(res.Input)
		return res.Input
	}
	srv := New(Config{Hub: h, Auth: auth, Assets: nil, StreamInterval: time.Hour, Logger: log.New(io.MultiWriter(logs), "", 0),
		Decider: dec, Refresh: refresh})
	t.Cleanup(srv.Close)
	e := &decisionEnv{t: t, srv: srv, h: h, logs: logs, host: "127.0.0.1:8123", origin: "http://127.0.0.1:8123"}
	e.tok, _ = auth.Exchange(auth.NewCode())
	if _, isOK := refresh(context.Background()).(model.SnapshotOK); !isOK {
		t.Fatal("first snapshot failed")
	}
	return e
}

// T14: a browser allow-once and a terminal "yolo approve <id>" race on one request. Exactly one
// decision lands in the store and the audit log; the loser sees exit 3 or a 409 fresh view.
func TestBrowserAndTerminalRaceDecidesOnce_T14(t *testing.T) {
	yolo := buildYolo(t)
	id, store, home := realStore(t)
	e := realEnv(t, yolo, home)
	v := e.view(id)

	var termCode int
	var termOut []byte
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		cmd := exec.Command(yolo, "approve", id)
		cmd.Dir = home
		termOut, _ = cmd.CombinedOutput()
		termCode = cmd.ProcessState.ExitCode()
	}()
	code, body := e.call(decBody(id, "allow-once", v.ViewDigest, v.Nonce, nil), nil)
	wg.Wait()

	grants := 0
	reqs, gs, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gs {
		if g.Request == id {
			grants++
		}
	}
	decided := false
	for _, q := range reqs {
		if q.ID == id && q.State != "pending" {
			decided = true
		}
	}
	if !decided {
		t.Fatalf("request not decided; browser %d %s; terminal %d %s", code, body, termCode, termOut)
	}
	browserWon := code == http.StatusOK && parseOutcome(t, body).Exit == 0
	terminalWon := termCode == 0
	if browserWon == terminalWon {
		t.Fatalf("both or neither won: browser %d %s; terminal %d %s", code, body, termCode, termOut)
	}
	if browserWon && termCode != 3 {
		t.Fatalf("terminal loser exit %d, want 3 (already decided)", termCode)
	}
	if terminalWon && !(code == http.StatusConflict || (code == http.StatusOK && parseOutcome(t, body).Exit == 3)) {
		t.Fatalf("browser loser %d %s, want 409 or exit 3", code, body)
	}
	if code == http.StatusConflict {
		var stale struct {
			Outcome string `json:"outcome"`
			View    *struct {
				Pending *[]struct {
					ID string `json:"id"`
				} `json:"pending"`
			} `json:"view"`
		}
		if err := json.Unmarshal(body, &stale); err != nil {
			t.Fatalf("409 body %q: %v", body, err)
		}
		if stale.Outcome != "stale" {
			t.Fatalf("409 outcome %q, want stale", stale.Outcome)
		}
		if stale.View == nil || stale.View.Pending == nil {
			t.Fatalf("409 body %q has no fresh view with a pending list", body)
		}
		for _, p := range *stale.View.Pending {
			if p.ID == id {
				t.Fatalf("409 fresh view still lists %s as pending", id)
			}
		}
	}
	if grants > 1 {
		t.Fatalf("%d grants for one request", grants)
	}
	recs, _, err := brokeraudit.Read(paths.BrokerAuditLog())
	if err != nil {
		t.Fatalf("audit log: %v", err)
	}
	decisions := 0
	for _, r := range recs {
		if r.Event == "decision" && r.Request == id {
			decisions++
		}
	}
	if decisions != 1 {
		t.Fatalf("%d audit decision records for %s, want exactly 1", decisions, id)
	}
}

// T19 (end to end): the browser's decision runs with YOLO_REQUEST_ID set in the queue's own
// environment, yet the store records the decision as made by the host.
func TestBrowserDecisionRecordsViaHost_T19(t *testing.T) {
	yolo := buildYolo(t)
	id, store, home := realStore(t)
	t.Setenv("YOLO_REQUEST_ID", id)
	e := realEnv(t, yolo, home)
	v := e.view(id)
	if code, body := e.call(decBody(id, "allow-once", v.ViewDigest, v.Nonce, nil), nil); code != http.StatusOK || parseOutcome(t, body).Exit != 0 {
		t.Fatalf("decision: %d %s", code, body)
	}
	reqs, _, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range reqs {
		if q.ID == id {
			if q.Via != brokerstore.ViaHost {
				t.Fatalf("via %q, want %q", q.Via, brokerstore.ViaHost)
			}
			return
		}
	}
	t.Fatalf("request %s not in store", id)
}
