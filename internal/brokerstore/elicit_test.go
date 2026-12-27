package brokerstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func elicitFixture(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	return &Store{Dir: filepath.Join(t.TempDir(), "elicit"), Now: func() time.Time { return now }}, &now
}

func formFiling() ElicitationFiling {
	return ElicitationFiling{Kind: KindElicitationForm, Provenance: ProvenanceMCPProxy, OriginLabel: "docs-server", Jail: "j", Start: "s",
		Workspace: "/project", Message: "Create the page?", FormSchema: []byte(goodSchema)}
}

func TestFileElicitationRecordsHostAssertedFields(t *testing.T) {
	s, now := elicitFixture(t)
	q, err := s.FileElicitation(context.Background(), formFiling())
	if err != nil {
		t.Fatal(err)
	}
	if q.State != "pending" || q.Kind != KindElicitationForm || q.Provenance != ProvenanceMCPProxy || q.OriginLabel != "docs-server" || q.ElicitTTL != 5*time.Minute {
		t.Fatalf("filed %+v", q)
	}
	if got := q.Expires(); !got.Equal(now.Add(5 * time.Minute)) {
		t.Errorf("expires %v", got)
	}
	long := formFiling()
	long.TTL = 3 * time.Hour
	q2, err := s.FileElicitation(context.Background(), long)
	if err != nil || q2.Expires().Sub(*now) != PendingLife {
		t.Errorf("ttl cap: %v %v", err, q2.Expires())
	}
	v := s.RequestView(q)
	if v.Kind != KindElicitationForm || v.OriginLabel != "docs-server" || len(v.FormSchema) == 0 || v.Headline != "External prompt (docs-server)" {
		t.Errorf("view %+v", v)
	}
}

func TestFileElicitationRefusesBeforeWriting(t *testing.T) {
	s, _ := elicitFixture(t)
	mut := map[string]func(*ElicitationFiling){
		"password": func(f *ElicitationFiling) {
			f.FormSchema = []byte(`{"type":"object","properties":{"p":{"type":"string","format":"password"}}}`)
		},
		"no origin":     func(f *ElicitationFiling) { f.OriginLabel = "" },
		"control label": func(f *ElicitationFiling) { f.OriginLabel = "a\x1b[31mb" },
		"bad prov":      func(f *ElicitationFiling) { f.Provenance = "broker" },
		"bad kind":      func(f *ElicitationFiling) { f.Kind = KindHostGrant },
		"no jail":       func(f *ElicitationFiling) { f.Jail = "" },
		"empty message": func(f *ElicitationFiling) { f.Message = "  " },
		"long message":  func(f *ElicitationFiling) { f.Message = strings.Repeat("m", 4097) },
		"url with form": func(f *ElicitationFiling) { f.URL = "https://example.com" },
		"bad id":        func(f *ElicitationFiling) { f.ElicitID = "a b" },
		"negative ttl":  func(f *ElicitationFiling) { f.TTL = -time.Second },
	}
	for name, m := range mut {
		f := formFiling()
		m(&f)
		if _, err := s.FileElicitation(context.Background(), f); err == nil {
			t.Errorf("%s: filed", name)
		}
	}
	u := ElicitationFiling{Kind: KindElicitationURL, Provenance: ProvenanceJailClient, OriginLabel: "in-jail client", Jail: "j", Start: "s", Workspace: "/p", Message: "Sign in", URL: "http://example.com"}
	if _, err := s.FileElicitation(context.Background(), u); err == nil {
		t.Error("http url filed")
	}
	u.URL = "https://example.com/login"
	if _, err := s.FileElicitation(context.Background(), u); err != nil {
		t.Errorf("https url: %v", err)
	}
	snap, _ := s.Snapshot()
	if len(snap.Requests) != 1 {
		t.Errorf("a refused filing left %d records", len(snap.Requests))
	}
}

func TestElicitationAnswerNeverMintsAGrant(t *testing.T) {
	s, _ := elicitFixture(t)
	q, _ := s.FileElicitation(context.Background(), formFiling())
	if _, err := s.Decide(q.ID, "pending", Decision{}); !errors.Is(err, ErrRefusedByPolicy) {
		t.Fatalf("Decide on an elicitation: %v", err)
	}
	bad := map[string]any{"name": "bob"}
	var ice *InvalidElicitContentError
	if _, err := s.DecideElicitation(q.ID, ElicitDecision{Action: ActionAccept, Content: bad}); !errors.As(err, &ice) {
		t.Fatalf("invalid content: %v", err)
	}
	if res, done, _ := s.ElicitationOutcome(q.ID); done {
		t.Fatalf("still pending expected, got %+v", res)
	}
	good := map[string]any{"name": "bob", "n": 2.0}
	res, err := s.DecideElicitation(q.ID, ElicitDecision{Action: ActionAccept, Content: good, Via: ViaHost})
	if err != nil || res.Action != ActionAccept || res.Content["name"] != "bob" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := s.DecideElicitation(q.ID, ElicitDecision{Action: ActionDecline}); !errors.Is(err, ErrAlreadyDecided) {
		t.Errorf("second decision: %v", err)
	}
	snap, _ := s.Snapshot()
	if len(snap.Grants) != 0 {
		t.Errorf("grants minted: %+v", snap.Grants)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "grants")); err == nil {
		entries, _ := os.ReadDir(filepath.Join(s.Dir, "grants"))
		if len(entries) != 0 {
			t.Errorf("grant files: %v", entries)
		}
	}
	if got, done, _ := s.ElicitationOutcome(q.ID); !done || got.Action != ActionAccept {
		t.Errorf("outcome %+v", got)
	}
}

func TestElicitationDeclineCancelAndContentRules(t *testing.T) {
	s, _ := elicitFixture(t)
	f := ElicitationFiling{Kind: KindElicitationURL, Provenance: ProvenanceJailClient, OriginLabel: "in-jail client", Jail: "j", Start: "s", Workspace: "/p", Message: "Sign in", URL: "https://example.com"}
	q, _ := s.FileElicitation(context.Background(), f)
	if _, err := s.DecideElicitation(q.ID, ElicitDecision{Action: ActionAccept, Content: map[string]any{"a": 1}}); err == nil {
		t.Error("url accept with content")
	}
	if _, err := s.DecideElicitation(q.ID, ElicitDecision{Action: ActionDecline, Content: map[string]any{}}); err == nil {
		t.Error("decline with content")
	}
	if _, err := s.DecideElicitation(q.ID, ElicitDecision{Action: "maybe"}); err == nil {
		t.Error("unknown action")
	}
	if res, err := s.DecideElicitation(q.ID, ElicitDecision{Action: ActionAccept}); err != nil || res.Action != ActionAccept || res.Content != nil {
		t.Errorf("url accept: %+v %v", res, err)
	}
	q2, _ := s.FileElicitation(context.Background(), f)
	if _, err := s.DecideElicitation(q2.ID, ElicitDecision{Action: ActionDecline}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Status("j", "s", q2.ID)
	if got.State != StateDeclined {
		t.Errorf("state %s", got.State)
	}
}

func TestElicitationCallerCancelAndExpiry(t *testing.T) {
	s, now := elicitFixture(t)
	q, _ := s.FileElicitation(context.Background(), formFiling())
	changed, err := s.CancelElicitation(q.ID, ReasonCallerCancelled)
	if err != nil || !changed {
		t.Fatalf("cancel: %v %v", changed, err)
	}
	got, _ := s.Status("j", "s", q.ID)
	if got.State != StateCanceled || got.Reason != ReasonCallerCancelled || got.ElicitResult.Action != ActionCancel {
		t.Errorf("%+v", got)
	}
	if changed, err := s.CancelElicitation(q.ID, ReasonCallerCancelled); err != nil || changed {
		t.Errorf("second cancel: %v %v", changed, err)
	}
	if _, err := s.DecideElicitation(q.ID, ElicitDecision{Action: ActionDecline}); !errors.Is(err, ErrAlreadyDecided) {
		t.Errorf("decide after cancel: %v", err)
	}
	q2, _ := s.FileElicitation(context.Background(), formFiling())
	if changed, _ := s.CancelElicitation(q2.ID, ReasonCallerCancelled); !changed {
		t.Fatal("cancel 2")
	}
	// decided first: a late cancel is a no-op and keeps the answer
	q3, _ := s.FileElicitation(context.Background(), formFiling())
	s.DecideElicitation(q3.ID, ElicitDecision{Action: ActionDecline})
	if changed, _ := s.CancelElicitation(q3.ID, ReasonCallerCancelled); changed {
		t.Error("cancel overrode a decision")
	}
	q4, _ := s.FileElicitation(context.Background(), formFiling())
	*now = now.Add(5 * time.Minute)
	res, done, err := s.ElicitationOutcome(q4.ID)
	if err != nil || !done || res.Action != ActionCancel {
		t.Errorf("expiry outcome %+v %v %v", res, done, err)
	}
	if _, err := s.DecideElicitation(q4.ID, ElicitDecision{Action: ActionDecline}); !errors.Is(err, ErrAlreadyDecided) {
		t.Errorf("decide after expiry: %v", err)
	}
}

func TestElicitationConcurrentDecisionsHaveOneWinner(t *testing.T) {
	s, _ := elicitFixture(t)
	q, _ := s.FileElicitation(context.Background(), formFiling())
	var wg sync.WaitGroup
	wins, losses := make(chan struct{}, 8), make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var err error
			if i%2 == 0 {
				_, err = s.DecideElicitation(q.ID, ElicitDecision{Action: ActionDecline})
			} else {
				var changed bool
				changed, err = s.CancelElicitation(q.ID, ReasonCallerCancelled)
				if err == nil && !changed {
					err = ErrAlreadyDecided
				}
			}
			if err == nil {
				wins <- struct{}{}
			} else {
				losses <- err
			}
		}(i)
	}
	wg.Wait()
	close(losses)
	if len(wins) != 1 {
		t.Fatalf("%d winners", len(wins))
	}
	n := 0
	for err := range losses {
		n++
		if !errors.Is(err, ErrAlreadyDecided) {
			t.Fatalf("losing decision returned %v, want ErrAlreadyDecided", err)
		}
	}
	if n != 7 {
		t.Fatalf("%d losses, want 7", n)
	}
}

func TestElicitationsDoNotCountAgainstHostGrantLimits(t *testing.T) {
	s, _, input := fixture(t)
	for i := 0; i < 4; i++ {
		f := formFiling()
		f.Jail, f.Start = input.Jail, input.Start
		if _, err := s.FileElicitation(context.Background(), f); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.File(input); err != nil {
		t.Fatalf("a host grant was refused by pending elicitations: %v", err)
	}
}

func TestLegacyHostGrantRecordDecodesAsHostGrant(t *testing.T) {
	s, _, input := fixture(t)
	q, err := s.File(input)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(s.Dir, "requests", q.ID+".json"))
	for _, k := range []string{"kind", "provenance", "elicit_message", "form_schema", "elicit_result"} {
		if strings.Contains(string(raw), `"`+k+`"`) {
			t.Errorf("a host grant record wrote %s", k)
		}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Status(q.Jail, q.Start, q.ID)
	if got.Kind != "" || got.EffectiveKind() != KindHostGrant || got.EffectiveProvenance() != ProvenanceBroker || got.IsElicitation() {
		t.Errorf("%+v", got)
	}
	if v := s.RequestView(got); v.Kind != KindHostGrant || v.Provenance != "" {
		t.Errorf("view %+v", v)
	}
	if _, err := s.Decide(q.ID, "pending", Decision{}); err != nil {
		t.Errorf("legacy decide: %v", err)
	}
}

func TestElicitationSourcesNameNoVendor(t *testing.T) {
	for _, file := range []string{"elicit.go"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		low := strings.ToLower(withoutImports(string(b)))
		for _, v := range vendorNames {
			if strings.Contains(low, v) {
				t.Errorf("%s names %q", file, v)
			}
		}
	}
}

func TestElicitResultEmptyContentRoundTrip(t *testing.T) {
	s, _ := elicitFixture(t)
	f := ElicitationFiling{Kind: KindElicitationForm, Provenance: ProvenanceMCPProxy, OriginLabel: "docs-server", Jail: "j", Start: "s",
		Workspace: "/project", Message: "Optional only?", FormSchema: []byte(`{"type":"object","properties":{"a":{"type":"string"}}}`)}
	q, err := s.FileElicitation(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideElicitation(q.ID, ElicitDecision{Action: ActionAccept, Content: map[string]any{}, Via: ViaHost}); err != nil {
		t.Fatal(err)
	}
	got, done, err := s.ElicitationOutcome(q.ID)
	if err != nil || !done || got.Content == nil || len(got.Content) != 0 {
		t.Fatalf("outcome %+v done=%v err=%v", got, done, err)
	}
	b, err := json.Marshal(got)
	if err != nil || string(b) != `{"action":"accept","content":{}}` {
		t.Fatalf("marshal %s %v", b, err)
	}
	raw, err := os.ReadFile(filepath.Join(s.Dir, "requests", q.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(compact.String(), `"elicit_result":{"action":"accept","content":{}}`) {
		t.Fatalf("persisted record lacks empty accepted content: %s", compact.String())
	}
	stored, _ := s.Status(q.Jail, q.Start, q.ID)
	if v := s.RequestView(stored); v.ElicitResult == nil || v.ElicitResult.Content == nil || len(v.ElicitResult.Content) != 0 {
		t.Fatalf("view lost empty accepted content: %+v", v.ElicitResult)
	}
	for _, r := range []ElicitResult{{Action: ActionDecline}, {Action: ActionCancel}, {Action: ActionAccept}} {
		b, _ := json.Marshal(r)
		if strings.Contains(string(b), "content") {
			t.Errorf("nil content emitted: %s", b)
		}
	}
}
