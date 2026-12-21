package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/decider"
	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/model"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// Decider runs one decision; decider.Runner is the production implementation.
type Decider interface {
	Decide(ctx context.Context, id, action string, note *string) decider.Outcome
}

// The decision route's bounds (browser-trust-boundary.md §6).
const (
	maxDecisionBody = 8 << 10
	maxNonces       = 1024
	decisionTimeout = 60 * time.Second // the decider's 30 s bound plus the two re-reads
)

// idPattern is the only shape a request id may have on the way to yolo's argv (§6 step 2): it
// is the guard against an id read as a flag.
var idPattern = regexp.MustCompile(`^r-[0-9a-f]{32}$`)

// issuedNonce is one single-use token. It is bound to the request and digest it was rendered
// with, and once used it keeps the response, so a repeat returns the first result (§6 step 3).
type issuedNonce struct {
	id, digest string
	used       bool
	status     int
	body       []byte
}

// nonceTable holds the outstanding nonces, oldest first, bounded to maxNonces.
type nonceTable struct {
	mu    sync.Mutex
	m     map[string]*issuedNonce
	order []string
}

func (t *nonceTable) issue(id, digest string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("nonce: " + err.Error()) // crypto/rand failing is not recoverable
	}
	n := base64.RawURLEncoding.EncodeToString(b[:])
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]*issuedNonce{}
	}
	t.m[n] = &issuedNonce{id: id, digest: digest}
	t.order = append(t.order, n)
	for len(t.order) > maxNonces {
		delete(t.m, t.order[0])
		t.order = t.order[1:]
	}
	return n
}

// stamp gives every rendered pending request a fresh nonce. It takes the published copy, so the
// hub's model is never touched.
func (s *Server) stamp(p model.Published) model.Published {
	for i := range p.Pending {
		p.Pending[i].Nonce = s.nonces.issue(p.Pending[i].ID, p.Pending[i].ViewDigest)
	}
	return p
}

// render is the view a response carries: the hub's current model, stamped.
func (s *Server) render() model.Published { return s.stamp(s.cfg.Hub.Published()) }

// reread refreshes the model from yolo's store, the same snapshot the page's reconcile takes.
func (s *Server) reread(ctx context.Context) model.Input {
	return s.cfg.Refresh(ctx)
}

// decideRequest is the body of POST /api/decision.
type decideRequest struct {
	ID         string  `json:"id"`
	Action     string  `json:"action"`
	Note       *string `json:"note"`
	ViewDigest string  `json:"view_digest"`
	Nonce      string  `json:"nonce"`
}

// decide is POST /api/decision. The caller has already run the request checks and the bearer
// check. Nothing here runs yolo until every check has passed.
func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Decider == nil || s.cfg.Refresh == nil {
		writeStatus(w, http.StatusServiceUnavailable)
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeStatus(w, http.StatusUnsupportedMediaType)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDecisionBody))
	if err != nil || !utf8.Valid(raw) {
		writeStatus(w, http.StatusBadRequest)
		return
	}
	var req decideRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeStatus(w, http.StatusBadRequest)
		return
	}
	if dec.More() {
		writeStatus(w, http.StatusBadRequest)
		return
	}
	if !validDecision(req) {
		writeStatus(w, http.StatusBadRequest)
		return
	}

	s.decideMu.Lock()
	defer s.decideMu.Unlock()

	// Step 3: the nonce. A repeat returns the first result, and nothing runs.
	s.nonces.mu.Lock()
	rec := s.nonces.m[req.Nonce]
	if rec != nil && rec.used {
		status, body := rec.status, rec.body
		s.nonces.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write(body)
		return
	}
	if rec == nil {
		s.nonces.mu.Unlock()
		s.respondStale(w, "This view is out of date: its nonce is not one the queue issued or still holds.")
		return
	}
	rec.used = true // single use from here on, whatever the outcome
	s.nonces.mu.Unlock()

	status, body := s.runDecision(r, req, rec)
	rec.status, rec.body = status, body
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(body)
}

// validDecision is §6 step 2 for the fields the route itself reads.
func validDecision(req decideRequest) bool {
	if !idPattern.MatchString(req.ID) {
		return false
	}
	if req.Action != "allow-once" && req.Action != "deny" {
		return false
	}
	if req.ViewDigest == "" || req.Nonce == "" {
		return false
	}
	if req.Note != nil {
		if req.Action != "deny" {
			return false
		}
		if strings.TrimSpace(*req.Note) == "" || utf8.RuneCountInString(*req.Note) > brokerstore.MaxDenialNoteRunes {
			return false
		}
	}
	return true
}

// runDecision is steps 4 to 6 for a nonce that has been consumed. It returns the status and
// the JSON body the nonce keeps.
func (s *Server) runDecision(r *http.Request, req decideRequest, rec *issuedNonce) (int, []byte) {
	ctx, cancel := context.WithTimeout(s.base, decisionTimeout)
	defer cancel()

	// Step 4: revalidate against a fresh "yolo approve --json".
	in := s.reread(ctx)
	ok, isOK := in.(model.SnapshotOK)
	if !isOK {
		return http.StatusServiceUnavailable, EncodeJSON(map[string]any{
			"outcome": "unavailable", "message": "could not re-read yolo's store; nothing was run", "view": s.render()})
	}
	authority := map[string]string{}
	for _, src := range ok.State.Sources {
		authority[src.Source] = src.Authority
	}
	var found *model.RequestView
	for i := range ok.State.Requests {
		if ok.State.Requests[i].ID == req.ID {
			found = &ok.State.Requests[i]
			break
		}
	}
	reason := ""
	switch {
	case found == nil:
		reason = "The request is no longer listed."
	case found.State != "pending":
		reason = "The request is no longer pending: it is " + found.State + "."
	case req.Action == "allow-once" && authority[found.Source] != "core":
		reason = "This request's source can only be denied: allow is not offered for it."
	case model.ViewDigest(*found, authority[found.Source]) != req.ViewDigest || rec.id != req.ID || rec.digest != req.ViewDigest:
		reason = "The request changed after it was shown."
	}
	if reason != "" {
		return http.StatusConflict, EncodeJSON(map[string]any{"outcome": "stale", "message": reason, "view": s.stamp(s.cfg.Hub.Published())})
	}

	// Step 5 and 6: one invocation, no retry, then a re-read.
	note := req.Note
	if req.Action != "deny" {
		note = nil
	}
	out := s.cfg.Decider.Decide(ctx, req.ID, req.Action, note)
	s.cfg.Logger.Printf("decision id=%s action=%s exit=%s", req.ID, req.Action, out.Label())
	s.reread(ctx)
	return http.StatusOK, EncodeJSON(map[string]any{
		"outcome": out.Kind, "exit": out.Exit, "message": out.Message, "view": s.render(),
	})
}

// respondStale answers 409 with a freshly stamped view and runs nothing.
func (s *Server) respondStale(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	w.Write(EncodeJSON(map[string]any{"outcome": "stale", "message": msg, "view": s.render()}))
}

func writeStatus(w http.ResponseWriter, code int) {
	w.WriteHeader(code)
}
