package brokerstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

// elicit.go is the store's side of typed-form and URL elicitation
// (docs/design/generic-mcp-elicitation.md §3.3). An elicitation is a prompt from something
// outside yolo that wants a person's typed answer. Its Kind and Provenance are asserted by the
// host component that files it, never decoded from jail input, and answering one never
// creates a Grant: the answer goes back to the caller as {action, content?} and nowhere else.

// Request kinds. A Request.Kind of "" is KindHostGrant, so every record written before
// elicitation existed reads as one.
const (
	KindHostGrant       = "host_grant"
	KindElicitationForm = "elicitation_form"
	KindElicitationURL  = "elicitation_url"
)

// Provenance says who authored a prompt. "" reads as ProvenanceBroker.
const (
	ProvenanceBroker     = "broker"
	ProvenanceMCPProxy   = "mcp_proxy"
	ProvenanceJailClient = "jail_client"
)

// The actions an elicitation can end with.
const (
	ActionAccept  = "accept"
	ActionDecline = "decline"
	ActionCancel  = "cancel"
)

// ReasonCallerCancelled is Request.Reason for an elicitation its caller withdrew.
const ReasonCallerCancelled = "caller_cancelled"

// ElicitationLife is how long an elicitation waits for a person unless its caller asks for
// less or more (never more than PendingLife): its caller usually blocks on the answer.
const ElicitationLife = 5 * time.Minute

// The states an elicitation can end in, beside "pending" and "expired". None is "allowed",
// which belongs to a host grant.
const (
	StateAnswered = "answered" // accepted
	StateDeclined = "declined"
	StateCanceled = "canceled"
)

// ElicitResult is the answer returned to the caller.
type ElicitResult struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// MarshalJSON keeps the distinction omitempty erases: a non-nil Content (an accepted form with
// every field optional, answered with {}) is written as "content":{}, while a nil Content (a
// URL prompt, a decline, or a cancel) omits the key.
func (r ElicitResult) MarshalJSON() ([]byte, error) {
	type wire struct {
		Action  string          `json:"action"`
		Content *map[string]any `json:"content,omitempty"`
	}
	w := wire{Action: r.Action}
	if r.Content != nil {
		w.Content = &r.Content
	}
	return json.Marshal(w)
}

// EffectiveKind is the request's kind, reading "" as a host grant.
func (q Request) EffectiveKind() string {
	if q.Kind == "" {
		return KindHostGrant
	}
	return q.Kind
}

// EffectiveProvenance is the request's provenance, reading "" as the broker's own.
func (q Request) EffectiveProvenance() string {
	if q.Provenance == "" {
		return ProvenanceBroker
	}
	return q.Provenance
}

// IsElicitation reports a typed-form or URL prompt, which never grants anything.
func (q Request) IsElicitation() bool {
	return q.Kind == KindElicitationForm || q.Kind == KindElicitationURL
}

// elicitHeadline is the short title every surface shows, kept apart from a host grant's.
func (q Request) elicitHeadline() string {
	label := termsafe.Visible(q.OriginLabel)
	if q.EffectiveProvenance() == ProvenanceJailClient {
		return "In-jail prompt (" + label + ")"
	}
	return "External prompt (" + label + ")"
}

// ElicitationFiling is what the host-side filer supplies. The store never reads a kind,
// provenance or label from a jail.
type ElicitationFiling struct {
	Kind        string // KindElicitationForm or KindElicitationURL
	Provenance  string // ProvenanceMCPProxy or ProvenanceJailClient
	OriginLabel string // host-asserted: the configured server's name, or "in-jail client"
	// Jail, Start and Workspace are the host-asserted identity the answer's caller is bound to.
	Jail, Start, Workspace, Launch string
	Message                        string
	FormSchema                     []byte // KindElicitationForm only
	URL                            string // KindElicitationURL only
	ElicitID                       string
	// TTL is how long to wait: zero means ElicitationLife, and more than PendingLife is PendingLife.
	TTL time.Duration
}

// FileElicitation validates f and files it as a pending elicitation. Nothing is persisted when
// any part is refused.
func (s *Store) FileElicitation(ctx context.Context, f ElicitationFiling) (Request, error) {
	q := Request{Kind: f.Kind, Provenance: f.Provenance, OriginLabel: f.OriginLabel, Jail: f.Jail, Start: f.Start,
		Workspace: f.Workspace, Launch: f.Launch, ElicitMessage: f.Message, ElicitURL: f.URL, ElicitID: f.ElicitID}
	switch f.Kind {
	case KindElicitationForm:
		if f.URL != "" {
			return Request{}, errors.New("a form prompt carries no url")
		}
		schema, err := ValidateFormSchema(f.FormSchema)
		if err != nil {
			return Request{}, err
		}
		q.FormSchema = schema
	case KindElicitationURL:
		if len(f.FormSchema) != 0 {
			return Request{}, errors.New("a url prompt carries no form_schema")
		}
		if err := ValidateElicitationURL(f.URL); err != nil {
			return Request{}, err
		}
	default:
		return Request{}, fmt.Errorf("unknown elicitation kind %q", f.Kind)
	}
	if f.Provenance != ProvenanceMCPProxy && f.Provenance != ProvenanceJailClient {
		return Request{}, fmt.Errorf("unknown elicitation provenance %q", f.Provenance)
	}
	if f.OriginLabel == "" || len(f.OriginLabel) > 128 || !utf8.ValidString(f.OriginLabel) || termsafe.Visible(f.OriginLabel) != f.OriginLabel {
		return Request{}, errors.New("an elicitation needs a short, plain origin label the host asserts")
	}
	if f.Jail == "" || f.Start == "" || f.Workspace == "" {
		return Request{}, errors.New("yolo could not tell which jail and workspace this prompt is for, so it filed nothing. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	if err := ValidateElicitMessage(f.Message); err != nil {
		return Request{}, err
	}
	if err := ValidateElicitationID(f.ElicitID); err != nil {
		return Request{}, err
	}
	if f.TTL < 0 {
		return Request{}, errors.New("an elicitation's wait must be positive")
	}
	q.ElicitTTL = f.TTL
	if q.ElicitTTL == 0 {
		q.ElicitTTL = ElicitationLife
	}
	q.ElicitTTL = min(q.ElicitTTL, PendingLife)
	id, err := newID("r-")
	if err != nil {
		return Request{}, err
	}
	q.ID = id
	q.State = "pending"
	err = s.transactionContext(ctx, func(_ *records, now time.Time) error {
		q.Filed = now
		return s.write("requests", id, q)
	})
	return q, err
}

// ElicitDecision is a person's answer to an elicitation.
type ElicitDecision struct {
	Action  string
	Content map[string]any
	// Via is who answered (ViaOnRequest, ViaHost).
	Via string
}

// InvalidElicitContentError is an accepted form whose content does not fit its schema. The
// request stays pending so the person can fix the input.
type InvalidElicitContentError struct{ Err error }

func (e *InvalidElicitContentError) Error() string {
	return "that answer does not fit the form: " + e.Err.Error()
}
func (e *InvalidElicitContentError) Unwrap() error { return e.Err }

func elicitationIn(r *records, id string) (*Request, error) {
	for i := range r.requests {
		q := &r.requests[i]
		if q.ID != id {
			continue
		}
		if !q.IsElicitation() {
			return nil, refusal(ErrRefusedByPolicy, "request %s is a host permission request, not an elicitation prompt", id)
		}
		return q, nil
	}
	return nil, refusal(ErrUnknownID, "request %q not found", id)
}

// DecideElicitation records a person's answer to a pending elicitation: first decision wins,
// and an accepted form's content must pass ValidateFormContent. It never creates a Grant.
func (s *Store) DecideElicitation(id string, d ElicitDecision) (ElicitResult, error) {
	var out ElicitResult
	err := s.transaction(func(r *records, now time.Time) error {
		q, err := elicitationIn(r, id)
		if err != nil {
			return err
		}
		if q.State != "pending" {
			return refusal(ErrAlreadyDecided, "request %s is already %s", id, q.State)
		}
		res := ElicitResult{Action: d.Action}
		switch d.Action {
		case ActionAccept:
			if q.Kind == KindElicitationForm {
				if err := ValidateFormContent(q.FormSchema, d.Content); err != nil {
					return &InvalidElicitContentError{Err: err}
				}
				res.Content = d.Content
			} else if d.Content != nil {
				return &InvalidElicitContentError{Err: errors.New("a url prompt takes no content")}
			}
			q.State = StateAnswered
		case ActionDecline, ActionCancel:
			if d.Content != nil {
				return &InvalidElicitContentError{Err: errors.New("only an accepted form carries content")}
			}
			q.State = StateDeclined
			if d.Action == ActionCancel {
				q.State = StateCanceled
			}
		default:
			return fmt.Errorf("unknown elicitation action %q", d.Action)
		}
		q.Decided, q.Via, q.ElicitResult = now, d.Via, &res
		out = res
		return s.write("requests", q.ID, q)
	})
	return out, err
}

// CancelElicitation is the caller withdrawing its prompt (a cancelled upstream call, a closed
// connection). A pending one becomes canceled with reason, and true is returned so a watcher
// drops it; one already decided is left alone and false is returned.
func (s *Store) CancelElicitation(id, reason string) (bool, error) {
	changed := false
	err := s.transaction(func(r *records, now time.Time) error {
		q, err := elicitationIn(r, id)
		if err != nil {
			return err
		}
		if q.State != "pending" {
			return nil
		}
		q.State, q.Decided, q.Reason = StateCanceled, now, reason
		q.ElicitResult = &ElicitResult{Action: ActionCancel}
		changed = true
		return s.write("requests", q.ID, q)
	})
	return changed, err
}

// ElicitationOutcome is what a waiting caller reads: the answer once there is one. A pending
// elicitation returns (nil, false). One that expired or was canceled reads as {action: "cancel"}.
func (s *Store) ElicitationOutcome(id string) (*ElicitResult, bool, error) {
	var res *ElicitResult
	err := s.transaction(func(r *records, _ time.Time) error {
		q, err := elicitationIn(r, id)
		if err != nil {
			return err
		}
		if q.State != "pending" {
			if q.ElicitResult != nil {
				c := *q.ElicitResult
				res = &c
			} else {
				res = &ElicitResult{Action: ActionCancel}
			}
		}
		return nil
	})
	return res, res != nil, err
}
