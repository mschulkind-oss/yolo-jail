package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

const cliSchema = `{"type":"object","required":["name"],"properties":{
 "name":{"type":"string","title":"Name"},
 "n":{"type":"integer","minimum":1,"maximum":9,"default":2},
 "go":{"type":"boolean"},
 "color":{"type":"string","enum":["red","blue"]},
 "tags":{"type":"array","items":{"type":"string","enum":["a","b"]}}}}`

func elicitStore(t *testing.T, f brokerstore.ElicitationFiling) (*brokerstore.Store, brokerstore.Request) {
	t.Helper()
	s := &brokerstore.Store{Dir: t.TempDir(), Revalidate: func(q brokerstore.Request) (brokerstore.Policy, error) { return q.Policy, nil }}
	f.Jail, f.Start, f.Workspace = "j", "s", "/w"
	q, err := s.FileElicitation(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return s, q
}

func formPrompt() brokerstore.ElicitationFiling {
	return brokerstore.ElicitationFiling{Kind: brokerstore.KindElicitationForm, Provenance: brokerstore.ProvenanceMCPProxy, OriginLabel: "docs-server",
		Message: "Create page?\x1b[2J", FormSchema: []byte(cliSchema)}
}

func urlPrompt() brokerstore.ElicitationFiling {
	return brokerstore.ElicitationFiling{Kind: brokerstore.KindElicitationURL, Provenance: brokerstore.ProvenanceJailClient, OriginLabel: "in-jail client",
		Message: "Sign in", URL: "https://example.com/login"}
}

func runApproveWith(t *testing.T, s *brokerstore.Store, stdin string, args ...string) (int, string, string) {
	t.Helper()
	old := approveStdin
	approveStdin = strings.NewReader(stdin)
	defer func() { approveStdin = old }()
	var out, errs bytes.Buffer
	rc := approveMain(context.Background(), args, false, s, &out, &errs)
	return rc, out.String(), errs.String()
}

func TestApproveElicitationFlagsAnswerWithoutAGrant(t *testing.T) {
	s, q := elicitStore(t, formPrompt())
	rc, out, errs := runApproveWith(t, s, "", q.ID, "--accept-json", `{"name":"bob"}`)
	if rc != 0 {
		t.Fatalf("rc %d out %q err %q", rc, out, errs)
	}
	for _, want := range []string{"EXTERNAL PROMPT · mcp:docs-server", "NOT a yolo permission", "Do not enter passwords, tokens, or secrets", "no yolo host capability was granted"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("escape reached the terminal: %q", out)
	}
	res, done, _ := s.ElicitationOutcome(q.ID)
	if !done || res.Action != "accept" || res.Content["name"] != "bob" {
		t.Errorf("outcome %+v", res)
	}
	if _, grants, _ := s.List(); len(grants) != 0 {
		t.Errorf("grants: %+v", grants)
	}
	if rc, _, errs := runApproveWith(t, s, "", q.ID, "--decline"); rc != approveExitAlreadyDecided {
		t.Errorf("second answer rc %d %q", rc, errs)
	}
}

func TestApproveElicitationDeclineCancelAndBadJSON(t *testing.T) {
	s, q := elicitStore(t, formPrompt())
	if rc, _, errs := runApproveWith(t, s, "", q.ID, "--accept-json", `{"n":3}`); rc != approveExitUsage || !strings.Contains(errs, "still waiting") {
		t.Errorf("missing required: rc %d %q", rc, errs)
	}
	if rc, _, _ := runApproveWith(t, s, "", q.ID, "--accept-json", `[1]`); rc != approveExitUsage {
		t.Errorf("array json rc %d", rc)
	}
	if rc, _, errs := runApproveWith(t, s, "", q.ID, "--deny"); rc != approveExitUsage || !strings.Contains(errs, "--decline") {
		t.Errorf("--deny rc %d %q", rc, errs)
	}
	if rc, _, _ := runApproveWith(t, s, "", q.ID, "--for", "15m"); rc != approveExitUsage {
		t.Errorf("--for rc %d", rc)
	}
	if rc, _, errs := runApproveWith(t, s, "", q.ID, "--decline", "--cancel"); rc != approveExitUsage {
		t.Errorf("two answers rc %d %q", rc, errs)
	}
	if rc, _, _ := runApproveWith(t, s, "", q.ID, "--decline"); rc != 0 {
		t.Fatal("decline")
	}
	got, _ := s.Status("j", "s", q.ID)
	if got.State != brokerstore.StateDeclined {
		t.Errorf("state %s", got.State)
	}
	s2, q2 := elicitStore(t, urlPrompt())
	if rc, _, _ := runApproveWith(t, s2, "", q2.ID, "--cancel"); rc != 0 {
		t.Fatal("cancel")
	}
	if got, _ := s2.Status("j", "s", q2.ID); got.State != brokerstore.StateCanceled {
		t.Errorf("state %s", got.State)
	}
}

func TestApproveElicitationFlagsRefuseAHostGrant(t *testing.T) {
	s, r := approvalFixture(t)
	if rc, _, errs := runApproveWith(t, s, "", r.ID, "--decline"); rc != approveExitUsage || !strings.Contains(errs, "not one") {
		t.Errorf("rc %d %q", rc, errs)
	}
	if reqs, _, _ := s.List(); reqs[0].State != "pending" {
		t.Errorf("state %s", reqs[0].State)
	}
}

func TestApproveInteractiveFormReprompts(t *testing.T) {
	s, q := elicitStore(t, formPrompt())
	in := strings.Join([]string{
		"3",   // color out of range
		"2",   // color blue
		"yes", // go
		"99",  // n out of range
		"4",   // n
		"",    // name: required, blank
		"bob", // name
		"1,2", // tags
		"a",   // accept
	}, "\n") + "\n"
	rc, out, errs := runApproveWith(t, s, in, q.ID)
	if rc != 0 {
		t.Fatalf("rc %d out %s err %s", rc, out, errs)
	}
	res, _, _ := s.ElicitationOutcome(q.ID)
	b, _ := json.Marshal(res.Content)
	if res.Action != "accept" || string(b) != `{"color":"blue","go":true,"n":4,"name":"bob","tags":["a","b"]}` {
		t.Errorf("answer %+v %s", res, b)
	}
	for _, want := range []string{"this field is required", "must be at most 9", "choose a number from 1 to 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("no re-prompt %q:\n%s", want, out)
		}
	}
}

func TestApproveInteractiveFormDefaultsAndDecline(t *testing.T) {
	s, q := elicitStore(t, formPrompt())
	rc, _, errs := runApproveWith(t, s, "\n\n\nbob\n\nd\n", q.ID)
	if rc != 0 {
		t.Fatalf("rc %d %s", rc, errs)
	}
	if got, _ := s.Status("j", "s", q.ID); got.State != brokerstore.StateDeclined {
		t.Errorf("state %s", got.State)
	}
}

func TestApproveInteractiveEndOfInputDecidesNothing(t *testing.T) {
	s, q := elicitStore(t, formPrompt())
	rc, _, errs := runApproveWith(t, s, "bob\n", q.ID)
	if rc != approveExitUsage || !strings.Contains(errs, "still waiting") {
		t.Errorf("rc %d %q", rc, errs)
	}
	if got, _ := s.Status("j", "s", q.ID); got.State != "pending" {
		t.Errorf("state %s", got.State)
	}
}

func TestApproveURLPromptOpensOnlyOnExplicitOpen(t *testing.T) {
	var opened []string
	old := approveOpenURL
	approveOpenURL = func(u string) error { opened = append(opened, u); return nil }
	defer func() { approveOpenURL = old }()
	s, q := elicitStore(t, urlPrompt())
	rc, out, _ := runApproveWith(t, s, "x\no\na\n", q.ID)
	if rc != 0 {
		t.Fatalf("rc %d", rc)
	}
	if len(opened) != 1 || opened[0] != "https://example.com/login" {
		t.Errorf("opened %v", opened)
	}
	for _, want := range []string{"IN-JAIL PROMPT · in-jail client", "Site: https://example.com", "URL:  https://example.com/login"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	if res, _, _ := s.ElicitationOutcome(q.ID); res.Action != "accept" || res.Content != nil {
		t.Errorf("%+v", res)
	}
	s2, q2 := elicitStore(t, urlPrompt())
	opened = nil
	runApproveWith(t, s2, "d\n", q2.ID)
	if len(opened) != 0 {
		t.Errorf("opened without being asked: %v", opened)
	}
	s3, q3 := elicitStore(t, urlPrompt())
	if rc, _, errs := runApproveWith(t, s3, "", q3.ID, "--accept-json", `{"a":1}`); rc != approveExitUsage {
		t.Errorf("url content rc %d %q", rc, errs)
	}
	if rc, _, _ := runApproveWith(t, s3, "", q3.ID, "--accept-json", `{}`); rc != 0 {
		t.Error("url accept {}")
	}
}

func TestApproveListSeparatesPromptsAndJSONCarriesTheFields(t *testing.T) {
	s, q := elicitStore(t, formPrompt())
	_, err := s.File(brokerstore.Request{Jail: "j", Start: "s", Workspace: "/w", Argv: []string{"pr", "merge", "1"}, Repo: "o/r", StdinDigest: "stdin", Set: "read-write", Policy: brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: time.Hour, Uses: 25}})
	if err != nil {
		t.Fatal(err)
	}
	rc, out, _ := runApproveWith(t, s, "")
	if rc != 0 || !strings.Contains(out, "Prompts from outside yolo") || !strings.Contains(out, "[EXTERNAL PROMPT · mcp:docs-server]") || !strings.Contains(out, "pr merge 1") {
		t.Fatalf("list rc %d:\n%s", rc, out)
	}
	if strings.Count(out, q.ID) != 1 {
		t.Errorf("the prompt is listed %d times", strings.Count(out, q.ID))
	}
	rc, out, _ = runApproveWith(t, s, "", "--json")
	var v struct {
		Requests []map[string]any `json:"requests"`
	}
	if rc != 0 || json.Unmarshal([]byte(out), &v) != nil || len(v.Requests) != 2 {
		t.Fatalf("json rc %d: %s", rc, out)
	}
	kinds := map[string]map[string]any{}
	for _, r := range v.Requests {
		kinds[r["kind"].(string)] = r
	}
	e, h := kinds["elicitation_form"], kinds["host_grant"]
	if e == nil || h == nil || e["provenance"] != "mcp_proxy" || e["origin_label"] != "docs-server" || e["form_schema"] == nil || e["elicit_message"] == nil {
		t.Errorf("elicitation json %v", e)
	}
	if _, has := h["form_schema"]; has || h["provenance"] != nil {
		t.Errorf("host grant json grew elicitation fields: %v", h)
	}
}

func TestApproveJSONCarriesURLElicitationFields(t *testing.T) {
	s, q := elicitStore(t, urlPrompt())
	rc, out, _ := runApproveWith(t, s, "", "--json")
	var v struct {
		Requests []map[string]any `json:"requests"`
	}
	if rc != 0 || json.Unmarshal([]byte(out), &v) != nil || len(v.Requests) != 1 {
		t.Fatalf("json rc %d: %s", rc, out)
	}
	r := v.Requests[0]
	if r["id"] != q.ID || r["kind"] != "elicitation_url" || r["provenance"] != "jail_client" || r["origin_label"] != "in-jail client" ||
		r["elicit_url"] != "https://example.com/login" || r["elicit_message"] != "Sign in" {
		t.Errorf("url elicitation json %v", r)
	}
	if a, has := r["answers"]; has && len(a.([]any)) != 0 {
		t.Errorf("answers %v", a)
	}
	if _, has := r["form_schema"]; has {
		t.Errorf("url elicitation carries form_schema: %v", r)
	}
}

func TestApproveElicitationSourceNamesNoVendor(t *testing.T) {
	b, err := os.ReadFile("approveelicit.go")
	if err != nil {
		t.Fatal(err)
	}
	low := strings.ToLower(withoutImports(string(b)))
	for _, v := range vendorNames {
		if strings.Contains(low, v) {
			t.Errorf("approveelicit.go names %q", v)
		}
	}
}

func withoutImports(src string) string {
	var keep []string
	for _, l := range strings.Split(src, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), `"github.com/`) {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}

func TestElicitationNeverAdvertisesHostGrantAnswers(t *testing.T) {
	s, q := elicitStore(t, formPrompt())
	for _, st := range []*brokerstore.Store{s} {
		snap, _ := st.Snapshot()
		v := mergedStateWithEnded([]*brokerstore.Store{st}, []brokerstore.Snapshot{snap}, nil, false)
		if len(v.Requests) != 1 || v.Requests[0].ID != q.ID {
			t.Fatalf("requests %+v", v.Requests)
		}
		if got := v.Requests[0].Answers; len(got) != 0 {
			t.Errorf("elicitation advertises host-grant answers %v", got)
		}
	}
	if got := requestAnswersForStore(s, "pending", brokerstore.KindElicitationURL); len(got) != 0 {
		t.Errorf("url prompt answers %v", got)
	}
	if got := requestAnswersForStore(s, "pending", brokerstore.KindHostGrant); len(got) == 0 {
		t.Errorf("host grant lost its answers")
	}
}

func TestApprovePickIgnoresHostGrantKeysOnAnElicitation(t *testing.T) {
	s, q := elicitStore(t, formPrompt())
	stores := []*brokerstore.Store{s}
	var out, errs bytes.Buffer
	var decided [][]string
	deps := approvePickDeps{
		in:      strings.NewReader("\rofdq"),
		out:     &out,
		errs:    &errs,
		isTTY:   func() bool { return true },
		makeRaw: func() (func(), error) { return func() {}, nil },
		decide: func(_ context.Context, args []string, _, _ io.Writer) int {
			decided = append(decided, args)
			return 0
		},
	}
	if rc := approvePickWithDeps(context.Background(), stores, "", "", deps); rc != 0 {
		t.Fatalf("rc %d err %q", rc, errs.String())
	}
	if len(decided) != 0 {
		t.Errorf("pick ran a decision for an elicitation: %v", decided)
	}
	if strings.Contains(out.String(), "allow once") || strings.Contains(out.String(), "[d] deny") {
		t.Errorf("pick offers host-grant keys:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "yolo approve "+q.ID) {
		t.Errorf("pick does not point at yolo approve %s:\n%s", q.ID, out.String())
	}
	if res, done, _ := s.ElicitationOutcome(q.ID); done {
		t.Errorf("prompt answered by pick: %+v", res)
	}
}

func TestApproveListOffersNoTimedLineForElicitation(t *testing.T) {
	s, q := elicitStore(t, formPrompt())
	s.TimedLimit = func(brokerstore.Request) (brokerstore.TimedBound, error) {
		return brokerstore.TimedBound{Maximum: 10 * time.Minute, Cell: "cell", Role: "role"}, nil
	}
	h, err := s.File(brokerstore.Request{Jail: "j", Start: "s", Workspace: "/w", Argv: []string{"pr", "merge", "1"}, Repo: "o/r", StdinDigest: "stdin", Set: "read-write", Policy: brokerstore.Policy{Window: 15 * time.Minute, MaxWindow: time.Hour, Uses: 25}})
	if err != nil {
		t.Fatal(err)
	}
	_, out, _ := runApproveWith(t, s, "")
	var hostLine bool
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, "timed maximum") {
			continue
		}
		if strings.Contains(line, q.ID) {
			t.Errorf("timed-offer line for an elicitation: %s", line)
		}
		if strings.Contains(line, h.ID) {
			hostLine = true
		}
	}
	if !hostLine {
		t.Errorf("host grant lost its timed offer:\n%s", out)
	}
}

func TestApproveAcceptedEmptyFormJSONCarriesEmptyContent(t *testing.T) {
	f := formPrompt()
	f.FormSchema = []byte(`{"type":"object","properties":{"a":{"type":"string"}}}`)
	f.ElicitID = "caller-correlation-1"
	s, q := elicitStore(t, f)
	if rc, out, errs := runApproveWith(t, s, "", q.ID, "--accept-json", "{}"); rc != 0 {
		t.Fatalf("rc %d out %q err %q", rc, out, errs)
	}
	rc, out, _ := runApproveWith(t, s, "", "--json", "--ended")
	if rc != 0 || !strings.Contains(out, `"elicit_id":"caller-correlation-1"`) || !strings.Contains(out, `"elicit_result"`) || !strings.Contains(out, `"content":{}`) {
		t.Fatalf("json --ended rc %d: %s", rc, out)
	}
}

// vendorNames is the zero-vendor rule's shared 15-name list (see brokerstore's elicitschema_test.go).
var vendorNames = []string{"github", "gitlab", "slack", "jira", "atlassian", "linear", "notion", "google", "openai", "anthropic", "claude", "stripe", "salesforce", "figma", "sentry"}
