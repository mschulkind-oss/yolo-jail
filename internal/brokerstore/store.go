// Package brokerstore is the host-only request/grant API of boundary-broker.md §7.
// Broker calls use it only behind required-delivery readiness; production writes
// still refuse without filing a request.
package brokerstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalwait"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
)

// MaxDenialNoteRunes bounds human feedback stored with a denied request.
const MaxDenialNoteRunes = 500

// PendingLife is how long a filed request waits for an answer before it expires.
const PendingLife = time.Hour

// The kinds of refusal a front end reports with its own stable exit code
// (boundary-broker.md §6.6). Match them with errors.Is; the error's text is the message.
var (
	ErrAlreadyDecided  = errors.New("already decided")
	ErrUnknownID       = errors.New("unknown id")
	ErrRefusedByPolicy = errors.New("refused by policy") // the decision asks beyond the set's ceiling
	// ErrNotConfirmed is a pending request the host can no longer vouch for: its jail's
	// launch is gone without having ended it (a broker killed outright), its scope file is
	// missing, or its set or classification changed. No decision can allow it.
	ErrNotConfirmed    = errors.New("not confirmed by the host")
	ErrInvalidDuration = errors.New("give --for a positive duration")
)

// kindError carries its full message and one of the kinds above.
type kindError struct {
	msg  string
	kind error
}

func (e *kindError) Error() string { return e.msg }
func (e *kindError) Unwrap() error { return e.kind }
func refusal(kind error, format string, args ...any) error {
	return &kindError{msg: fmt.Sprintf(format, args...), kind: kind}
}

// The reasons a grant ends, recorded in Grant.EndReason.
const (
	EndExpired = "expired" // its window ran out
	EndUsed    = "used"    // its last use was spent
	EndRevoked = "revoked" // a human revoked it
	// EndStopped is the reason an older yolo recorded when the broker lifetime holding a
	// grant ended. A grant is now held by its workspace and no broker stopping ends it
	// (boundary-broker.md BB-D99), so only a record written before that carries it.
	EndStopped = "stopped"
)

// Policy is the resolved policy, supplied by the HOST broker after
// classification and scope checks, never decoded from a jail's request frame.
type Policy struct {
	Window    time.Duration
	MaxWindow time.Duration
	Uses      int
}
type CallResource struct {
	Type string
	ID   string
}

// CallWrite records each classified write's complete chain for an exact pack
// command digest. Legacy git/GitHub requests leave CallWrites empty.
type CallWrite struct {
	Cell       string
	Chain      []CallResource
	Role       string   `json:",omitempty"`
	Candidates []string `json:",omitempty"`
}

type CallRead struct {
	Cell  string `json:",omitempty"`
	Chain []CallResource
}

type Request struct {
	ID                     string
	LaunchID               string // host launch scope identity
	Jail, Start, Workspace string // host-asserted jail identity and random broker lifetime
	Argv                   []string
	// OriginalArgv is the jail's bounded original invocation, for replaying a
	// pack classifier; it is never an executable path or an approval by itself.
	OriginalArgv []string `json:",omitempty"`
	// HTTP approvals retain only length-delimited intent/canonical digests and
	// selected declaration identity; the original body is resubmitted at act.
	HTTPOriginalDigest, HTTPCanonicalDigest, HTTPDeclarationHash string      `json:",omitempty"`
	CallWrites                                                   []CallWrite `json:",omitempty"`
	CallReads                                                    []CallRead  `json:",omitempty"`
	ContextName, ContextDigest                                   string      `json:",omitempty"`
	Repo, StdinDigest, Digest, Set                               string
	Policy                                                       Policy
	Filed, Decided                                               time.Time
	State                                                        string
	// HookFailure is one line saying the user's on_request failed for this request, such
	// as "hook exited 127: sh: notify-send: not found"; HookOutput is the last of what it
	// printed. Both are terminal-safe, and empty unless it failed (NoteHookFailure).
	HookFailure string `json:",omitempty"`
	HookOutput  string `json:",omitempty"`
	// NeedsApproval is, for a git push, the refs among Argv's that nothing else covered: what
	// a front end marks as the reason the push asks. It is shown, never part of Digest.
	NeedsApproval []string `json:",omitempty"`
	// About is what the request does, for a person, as its filing broker read it; shown,
	// never part of Digest. Empty in a request an older yolo filed.
	About About `json:",omitzero"`
	// Spent is an Allow once whose command already spent it; Lapsed one whose window closed
	// unspent and whose retry was refused once naming it (LapsedAllowError). Neither is part
	// of Digest.
	Spent  bool `json:",omitempty"`
	Lapsed bool `json:",omitempty"`
	// SpentAt is when the command that spent its Allow once ran; zero unless Spent.
	SpentAt time.Time `json:",omitzero"`
	// Answer is how the host answered it (AnswerOnce, AnswerFor, AnswerAdd, AnswerRemember,
	// AnswerDeny), and Via who ran the `yolo approve` that did (ViaOnRequest, ViaHost); Until
	// is when an AnswerFor stops covering its commands. All three are the decision's, empty
	// while pending and in a request an older yolo decided (docs/reference/jail-history.md
	// JH-D11). None is part of Digest.
	Answer string    `json:",omitempty"`
	Via    string    `json:",omitempty"`
	Until  time.Time `json:",omitzero"`
	// HookRan is the user's on_request hook having started for it (NoteHookRan); a hook that
	// then failed says so in HookFailure.
	HookRan bool `json:",omitempty"`
	// Reason is why a request left pending unanswered: ReasonBrokerStopped for one End closed.
	Reason string `json:",omitempty"`
	// Launch is the unified launch id (L-<UTC>-<hash>, JH-D5/JH-D11) of the jail that filed it,
	// distinct from LaunchID (the per-source broker scope key).
	Launch string `json:",omitempty"`
	// DenialNote is optional human feedback, present only when denied; it never changes authority.
	DenialNote string `json:"denial_note,omitempty"`
	// Elicitation fields (elicit.go). Kind "" is a host_grant, so every record written before
	// they existed reads as one. They are set only by FileElicitation, from the host side.
	Kind          string          `json:"kind,omitempty"`
	Provenance    string          `json:"provenance,omitempty"`
	OriginLabel   string          `json:"origin_label,omitempty"`
	ElicitMessage string          `json:"elicit_message,omitempty"`
	FormSchema    json.RawMessage `json:"form_schema,omitempty"`
	ElicitURL     string          `json:"elicit_url,omitempty"`
	ElicitID      string          `json:"elicit_id,omitempty"`
	ElicitTTL     time.Duration   `json:"elicit_ttl,omitempty"`
	ElicitResult  *ElicitResult   `json:"elicit_result,omitempty"`
	// Store-private authority committed with the answer in one request-record rename.
	workingEntries   []WorkingEntry
	currentWorking   []WorkingEntry
	currentTime      time.Time
	hasWorkingState  bool
	executionContext context.Context
}

// How a request was answered (Request.Answer): the jail-readable record's own spellings
// (approvalwait), so the two cannot drift.
const (
	AnswerOnce     = approvalwait.AnswerOnce     // Allow once: one run of the exact command
	AnswerFor      = approvalwait.AnswerFor      // allowed for a time (`--for`), the set or the request's resources
	AnswerAdd      = approvalwait.AnswerAdd      // its resources added to the working set (`--add`)
	AnswerRemember = approvalwait.AnswerRemember // Allow once, its refs remembered in the project's config
	AnswerDeny     = approvalwait.AnswerDeny
)

// Who answered it (Request.Via): `yolo approve` run by the request's own on_request hook (the
// hook's environment names the request, brokerhook.Env), or by the human at a host terminal.
const (
	ViaOnRequest = approvalwait.ViaOnRequest
	ViaHost      = approvalwait.ViaHost
)

// ReasonBrokerStopped is a request End closed: the broker lifetime that filed it stopped.
const ReasonBrokerStopped = approvalwait.ReasonBrokerStopped

// Expires is when the request stops waiting for an answer, whatever its state now.
func (q Request) Expires() time.Time {
	if q.IsElicitation() && q.ElicitTTL > 0 {
		return q.Filed.Add(min(q.ElicitTTL, PendingLife))
	}
	return q.Filed.Add(PendingLife)
}

// Grant is one decision's authority. Its holder is Workspace: every jail of that workspace,
// through broker restarts, jail restarts and relaunches, until it expires, is used up or is
// revoked (boundary-broker.md BB-D99). Jail and Start are the jail and broker lifetime whose
// request it answered, kept for the record; neither limits who may use it.
type Grant struct {
	ID, Request, Jail, Start, Set, Digest string // empty Digest means the whole requested set
	// Workspace is the host workspace path of the request it answered: the grant's holder. A
	// record written before the field existed takes its request's (adoptWorkspaces).
	Workspace string `json:",omitempty"`
	// UsedBy is the jail that spent its latest use, "" until one is spent.
	UsedBy         string `json:",omitempty"`
	Expires, Ended time.Time
	Uses           int
	// EndReason is one of the End* constants once Ended is set. A record written before
	// the field existed has none; EndedBy infers one.
	EndReason string `json:",omitempty"`
	// Issued is the uses the decision granted, so a watch that first sees a grant after it
	// was used can still tell. A record written before the field existed has zero.
	Issued int `json:",omitempty"`
	// Kind and Resource are transient working-set metadata carried to Store.Audit for
	// working-set lifecycle events; they are never persisted on grant records.
	Kind     string `json:"-"`
	Resource string `json:"-"`
}

// EndedBy is why the grant ended, "" while it is live.
func (g Grant) EndedBy() string {
	switch {
	case g.Ended.IsZero():
		return ""
	case g.EndReason != "":
		return g.EndReason
	case g.Ended.Equal(g.Expires):
		return EndExpired
	case g.Uses == 0:
		return EndUsed
	}
	return EndStopped
}

// Decision cannot change the holder, set or command. Zero For means Allow once.
type Decision struct {
	Deny bool
	For  time.Duration
	// InvalidDuration defers CLI parsing failure until the locked request state is checked.
	InvalidDuration bool
	Uses            int
	// Add (DecideWorking only) puts the request's resources into the working set for good, as
	// `yolo approve --add` did before GB-D28 removed it. No answer sets it now: it stays so the
	// lasting entries those answers left are still read, and so a test can record one.
	Add bool
	// Remember (Decide only) records the Allow once as AnswerRemember: the caller has written
	// the request's refs into the project's config. It grants nothing more than Allow once.
	Remember bool
	// DenialNote is human feedback attached only to a denial; it never grants authority or
	// changes the command. Empty means the request was denied without feedback.
	DenialNote string
	// Via is who answered (ViaOnRequest, ViaHost), recorded on the request; it grants nothing.
	Via string
}
type Store struct {
	Dir string
	// Source names the broker source this store serves; empty means the directory's name.
	Source string
	// ApprovalStatus is CLI discovery metadata (selected, removed, or unknown). It never
	// grants authority; Revalidate remains the only gate for an approval.
	ApprovalStatus string
	// ApprovalDiagnostic explains an incomplete source-discovery result to the CLI listing.
	ApprovalDiagnostic string
	// ApprovalCause is the compact "<pack or config>: <error>" behind ApprovalDiagnostic, short
	// enough to ride a hook's failure line.
	ApprovalCause string
	Now           func() time.Time
	// Revalidate is mandatory for approving decisions; it reads current host authority
	// under the transaction lock. Nil fails closed. Deny/revoke need no authority.
	Revalidate Revalidate
	// Audit, when supplied by a host adapter, runs under the shared transaction.
	Audit func(context.Context, string, Request, Grant) error
	// Entries, when set, is the source's answer to "what working-set entries would this
	// request's refs become", for DecideWorking: it fills each entry's Workspace, Repo, Kind,
	// Resource and By, and returns an error naming the next step when a per-resource answer
	// cannot apply to the request. Nil for a source whose requests take Allow once and Deny alone.
	Entries func(q Request) ([]WorkingEntry, error)
	// TimedLimit, when set, is the longest timed answer DecideWorking may record for q, in place
	// of the request's policy window: a pack call's smallest cell max_for (docs/reference/pack-brokers.md
	// BX-D17). It runs inside the decision's transaction, after Revalidate. Nil keeps the
	// policy window, as git and GitHub use.
	TimedLimit func(q Request) (TimedBound, error)
	// NativeTimedPolicy keeps known-write-only native answers on the shipped
	// policy/message branch even when a role-cap hook is installed.
	NativeTimedPolicy bool
	// AfterTransaction, when set, runs after each transaction on this Store value releases
	// the store's lock, with that transaction's error. It is a test seam: a test lands
	// another process's write (a host decision) exactly between two transactions of a caller,
	// which is how an interleaving across transactions is reproduced without timing. Nil in
	// production.
	AfterTransaction func(error)
	// PublishRecords copies every request record written to its workspace's jail-readable
	// approval record (record.go). The host's brokers and `yolo approve` set it; a test store
	// writing fixture workspaces does not.
	PublishRecords bool
	// PublishFailed, when set, hears each record that could not be published.
	PublishFailed func(Request, error)
	// syncDir is the real directory-sync operation used by retention; tests inject
	// failures at that transaction callsite.
	syncDir func(string) error
	// beforeWrite, when set, runs before each record write and fails it with its error: a
	// test seam for a write that fails partway through a transaction. Nil in production.
	beforeWrite func(kind, id string) error
}

// Revalidate must re-read approved scope, current host policy, and live jail/start
// identity for this request. At consumption it must also classify and scope-check
// the ACTUAL invocation captured by the caller (a set grant can cover a different
// command/repository from the filed request). Never scope-check only the parent.
// It must return an error for unknown/stale authority,
// must not acquire the transaction lock, and must never trust jail-provided policy.
type Revalidate func(Request) (Policy, error)

func currentPolicy(q Request, gate Revalidate) (Policy, error) {
	if q.HasOperationMetadata() {
		if err := ValidateOperationBinding(q); err != nil {
			return Policy{}, err
		}
	}
	if gate == nil {
		return Policy{}, errors.New("yolo cannot check the host's current policy, so nothing ran. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	p, err := gate(q)
	if err != nil {
		return Policy{}, err
	}
	if err = validatePolicy(p); err != nil {
		return Policy{}, err
	}
	return p, nil
}

// SourceName is Source, or the store directory's name.
func (s *Store) SourceName() string {
	if s.Source != "" {
		return s.Source
	}
	return filepath.Base(s.Dir)
}

func (s *Store) audit(ctx context.Context, kind string, q Request, g Grant) error {
	if s.Audit != nil {
		return s.Audit(ctx, kind, q, g)
	}
	return nil
}

func grantParentRequest(r *records, g Grant) Request {
	for _, q := range r.requests {
		if q.ID == g.Request {
			return q
		}
	}
	return Request{
		ID:        g.Request,
		Jail:      g.Jail,
		Start:     g.Start,
		Workspace: g.Workspace,
		Set:       g.Set,
		Digest:    g.Digest,
	}
}

func (s *Store) auditWorking(ctx context.Context, event string, q Request, w WorkingEntry) error {
	if q.Workspace == "" {
		q.Workspace = w.Workspace
	}
	if q.Repo == "" {
		q.Repo = w.Repo
	}
	if q.Reason == "" {
		q.Reason = w.EndReason
	}
	return s.audit(ctx, event, q, Grant{
		ID:        w.ID,
		Request:   q.ID,
		Jail:      q.Jail,
		Start:     q.Start,
		Workspace: w.Workspace,
		Set:       q.Set,
		Expires:   w.Expires,
		EndReason: w.EndReason,
		Kind:      kindOf(w),
		Resource:  w.Resource,
	})
}

// CommandDigest binds canonical argv, repository and stdin digest, never a policy.
func CommandDigest(q Request) string { return digest(q) }

// Status reveals a request only to its exact authenticated holder and broker start.
func (s *Store) Status(jail, start, id string) (Request, error) {
	return s.StatusContext(context.Background(), jail, start, id)
}
func (s *Store) StatusContext(ctx context.Context, jail, start, id string) (Request, error) {
	var out Request
	err := s.transactionContext(ctx, func(r *records, _ time.Time) error {
		for _, q := range r.requests {
			if q.ID == id && q.Jail == jail && q.Start == start {
				out = q
				return nil
			}
		}
		return errors.New("the running broker did not file this request, so nothing changed. Run the command again to file a new request")
	})
	return out, err
}

type records struct {
	requests []Request
	grants   []Grant
	working  []WorkingEntry
	// Revisions on disk outside request commits; needed when retiring an old
	// request without deleting the record that currently backs its authority.
	standaloneWorking map[string]int
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("store directory is not a real directory: %s", path)
	}
	return os.Chmod(path, 0700)
}

// transaction serializes mutations and readers of the store. Legacy command grants
// remain usable only after their parent request is durably allowed; per-resource
// decisions commit their entries with their answer in one request-record rename.
func (s *Store) transaction(fn func(*records, time.Time) error) error {
	return s.transactionContext(context.Background(), fn)
}
func (s *Store) transactionContext(ctx context.Context, fn func(*records, time.Time) error) (err error) {
	if s.AfterTransaction != nil {
		defer func() { s.AfterTransaction(err) }()
	}
	if err := privateDir(s.Dir); err != nil {
		return err
	}
	return brokerlock.WithTransactionContext(ctx, s.Dir, func() error {
		var err error
		for _, name := range []string{"requests", "grants", "working"} {
			if err := privateDir(filepath.Join(s.Dir, name)); err != nil {
				return err
			}
		}
		var r records
		if err = readStoreRecords(s.Dir, &r); err != nil {
			return err
		}
		adoptWorkspaces(&r)
		now := s.now()
		for i := range r.requests {
			q := &r.requests[i]
			if q.State == "pending" && !now.Before(q.Expires()) {
				q.State = "expired"
				q.Decided = q.Expires()
				if q.IsElicitation() {
					q.ElicitResult = &ElicitResult{Action: ActionCancel}
				}
				if err = s.write("requests", q.ID, q); err != nil {
					return err
				}
				s.emitRequestEvent(*q, jailhistory.KindRequestExpired, "", "", "run the command again to file a new request")
			}
		}
		for i := range r.grants {
			g := &r.grants[i]
			if g.Ended.IsZero() && !now.Before(g.Expires) {
				g.Ended = g.Expires
				g.EndReason = EndExpired
				if err = s.audit(ctx, "grant-ended", grantParentRequest(&r, *g), *g); err != nil {
					return err
				}
				if err = s.write("grants", g.ID, g); err != nil {
					return err
				}
			}
		}
		for i := len(r.grants) - 1; i >= 0; i-- {
			g := r.grants[i]
			if !g.Ended.IsZero() && !now.Before(g.Ended.Add(7*24*time.Hour)) {
				if err = os.Remove(filepath.Join(s.Dir, "grants", g.ID+".json")); err != nil {
					return err
				}
				r.grants = append(r.grants[:i], r.grants[i+1:]...)
			}
		}
		for i := len(r.requests) - 1; i >= 0; i-- {
			q := r.requests[i]
			if q.Decided.IsZero() || now.Before(q.Decided.Add(7*24*time.Hour)) {
				continue
			}
			needed := false
			for _, g := range r.grants {
				if g.Request == q.ID {
					needed = true
				}
			}
			for _, committed := range q.workingEntries {
				for _, w := range r.working {
					if w.ID == committed.ID && w.Revision == committed.Revision &&
						r.standaloneWorking[w.ID] < committed.Revision && w.Live() &&
						(!w.Timed() || now.Before(w.Expires.Add(7*24*time.Hour))) {
						needed = true
					}
				}
			}
			if !needed {
				if err = os.Remove(filepath.Join(s.Dir, "requests", q.ID+".json")); err != nil {
					return err
				}
				r.requests = append(r.requests[:i], r.requests[i+1:]...)
			}
		}
		// An ended standalone record is still the durable barrier against any
		// older embedded entry in a retained request. Delete requests first;
		// then their no-longer-needed barriers can be reaped in this transaction.
		requestsDirSynced := false
		for i := len(r.working) - 1; i >= 0; i-- {
			w := r.working[i]
			if (!w.Live() && !now.Before(w.Ended.Add(7*24*time.Hour))) || (w.Timed() && w.Live() && !now.Before(w.Expires.Add(7*24*time.Hour))) {
				if !w.Live() {
					retained := false
					for _, q := range r.requests {
						for _, embedded := range q.workingEntries {
							if embedded.ID == w.ID {
								retained = true
							}
						}
					}
					if retained {
						continue
					}
					if !requestsDirSynced {
						if err = s.syncDirectory(filepath.Join(s.Dir, "requests")); err != nil {
							return fmt.Errorf("sync requests directory before pruning ended working entry %s: %w", w.ID, err)
						}
						requestsDirSynced = true
					}
				}
				if err = pruneWorkingFile(s.Dir, w.ID); err != nil {
					return err
				}
				r.working = append(r.working[:i], r.working[i+1:]...)
			}
		}
		return fn(&r, now)
	})
}

// adoptWorkspaces gives each grant written before grants carried a workspace the workspace of
// the request it answered, which the store keeps while it keeps the grant (BB-D99's
// migration). It changes only the records read; the grant's next write stores it. A grant
// whose request is gone keeps no workspace, and so no workspace holds it.
func adoptWorkspaces(r *records) {
	filedIn := map[string]string{}
	for _, q := range r.requests {
		filedIn[q.ID] = q.Workspace
	}
	for i := range r.grants {
		if g := &r.grants[i]; g.Workspace == "" {
			g.Workspace = filedIn[g.Request]
		}
	}
}

// ResolveWorkspace is a grant holder's identity for a host workspace path: absolute, with its
// symlinks resolved, the rule runtime.ResolveWorkspace applies to the jail id, so `~/link` and
// the directory it names are one holder. A path that cannot be resolved (gone, or unreadable)
// keeps its lexical absolute form. "" stays "", which names no workspace.
func ResolveWorkspace(path string) string {
	if path == "" {
		return ""
	}
	resolved, err := filepath.Abs(path)
	if err != nil {
		resolved = filepath.Clean(path)
	}
	if evaled, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = evaled
	}
	return resolved
}

// SameWorkspace reports whether two recorded workspace paths name one workspace, compared by
// ResolveWorkspace, so a record minted under a symlinked spelling, or before grants resolved
// one, still matches. An empty path names none.
func SameWorkspace(a, b string) bool {
	return a != "" && b != "" && (filepath.Clean(a) == filepath.Clean(b) || ResolveWorkspace(a) == ResolveWorkspace(b))
}

func validID(id, prefix string) bool {
	if !strings.HasPrefix(id, prefix) || len(id) != 34 {
		return false
	}
	_, err := hex.DecodeString(id[2:])
	return err == nil
}
func readRecords[T any](dir string, out *[]T) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if !validID(id, recordPrefix(filepath.Base(dir))) {
			return fmt.Errorf("invalid store record name %q", e.Name())
		}
		f, err := os.OpenFile(filepath.Join(dir, e.Name()), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			f.Close()
			return fmt.Errorf("store record is not a regular file: %s", e.Name())
		}
		b, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
		f.Close()
		if err != nil {
			return err
		}
		if len(b) > 1<<20 {
			return errors.New("store record exceeds 1 MiB")
		}
		var v T
		if err = json.Unmarshal(b, &v); err != nil {
			return err
		}
		*out = append(*out, v)
	}
	return nil
}

func (s *Store) syncDirectory(path string) error {
	if s.syncDir != nil {
		return s.syncDir(path)
	}
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// recordPrefix is the id prefix of a record kind's directory: r- requests, g- grants and
// w- working-set entries.
func recordPrefix(kind string) string {
	switch kind {
	case "grants":
		return "g-"
	case "working":
		return "w-"
	}
	return "r-"
}

func (s *Store) write(kind, id string, v any) error {
	if !validID(id, recordPrefix(kind)) {
		return errors.New("invalid record identity")
	}
	if s.beforeWrite != nil {
		if err := s.beforeWrite(kind, id); err != nil {
			return err
		}
	}
	q, isRequest := requestOf(v)
	if isRequest && kind == "requests" {
		v = requestRecord{Request: q, WorkingEntries: q.workingEntries}
	}
	if kind == "working" {
		if w, ok := v.(*WorkingEntry); ok && w.Revision > 0 {
			w.Revision++
		}
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > 1<<20 {
		return errors.New("store record exceeds 1 MiB")
	}
	dir := filepath.Join(s.Dir, kind)
	f, err := os.CreateTemp(dir, ".write-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), filepath.Join(dir, id+".json")); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("yolo could not confirm that request %s was saved (%w). Run yolo approve to check the request before you answer it again", id, err)
	}
	defer d.Close()
	if err = d.Sync(); err != nil {
		return fmt.Errorf("yolo could not confirm that request %s was saved (%w). Run yolo approve to check the request before you answer it again", id, err)
	}
	if isRequest && kind == "requests" {
		s.publish(q)
	}
	return nil
}

// NewStartID draws the host broker lifetime identity (BB-D27).
func NewStartID() (string, error) { return newID("") }

func newID(prefix string) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}
func digest(q Request) string {
	// Existing git/GitHub digests must remain byte-identical. A classified pack
	// call additionally binds every write's cell and full parent chain, so an
	// approval for the same argv on another resource cannot join or spend it.
	input := []any{q.Argv, q.Repo, q.StdinDigest}
	if q.HTTPOriginalDigest != "" {
		input = append(input, "http", q.HTTPOriginalDigest, q.HTTPCanonicalDigest, q.HTTPDeclarationHash, q.CallWrites)
	} else if len(q.CallWrites) != 0 || len(q.CallReads) != 0 {
		input = append(input, q.CallWrites, q.OriginalArgv)
	}
	if len(q.CallReads) != 0 || q.ContextDigest != "" || q.ContextName != "" {
		input = append(input, "broker-operation/1", q.CallReads, q.ContextName, q.ContextDigest)
	}
	b, _ := json.Marshal(input)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func validatePolicy(p Policy) error {
	if p.Window <= 0 || p.MaxWindow <= 0 || p.Window > p.MaxWindow || p.Uses <= 0 {
		return errors.New("invalid resolved policy")
	}
	return nil
}

// File joins an identical pending command only in this jail, lifetime and set.
func (s *Store) File(input Request) (Request, error) {
	return s.FileContext(context.Background(), input)
}
func (s *Store) FileContext(ctx context.Context, input Request) (Request, error) {
	var out Request
	if err := checkFiling(input); err != nil {
		return out, err
	}
	err := s.transactionContext(ctx, func(r *records, now time.Time) error {
		var err error
		out, err = s.fileIn(ctx, r, now, input)
		return err
	})
	return out, err
}

// checkFiling refuses a request that lacks what filing it needs.
func checkFiling(input Request) error {
	if input.HasOperationMetadata() {
		if err := ValidateOperationBinding(input); err != nil {
			return err
		}
	}
	if input.Jail == "" || input.Start == "" || input.Workspace == "" || input.Set == "" || input.Repo == "" || len(input.Argv) == 0 || input.StdinDigest == "" {
		return errors.New("yolo could not tell which jail, workspace and command this request is for, so it filed nothing. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	if input.HTTPOriginalDigest == "" && (input.HTTPCanonicalDigest != "" || input.HTTPDeclarationHash != "") {
		return errors.New("this web request is missing details yolo needs to ask for approval, so it filed nothing. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	if input.HTTPOriginalDigest != "" && (len(input.CallWrites)+len(input.CallReads) == 0 || len(input.OriginalArgv) != 0 || len(input.Argv) != 1 || input.Argv[0] != "http" || input.StdinDigest != input.HTTPOriginalDigest || !validHTTPDigest(input.HTTPOriginalDigest) || !validHTTPDigest(input.HTTPCanonicalDigest) || !validHTTPDigest(input.HTTPDeclarationHash)) {
		return errors.New("this web request carries details yolo cannot ask approval for, so it filed nothing. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	return validatePolicy(input.Policy)
}

func validHTTPDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' && char < 'a' || char > 'f' {
			return false
		}
	}
	return true
}

// fileIn joins input to an identical pending request of the same jail, lifetime and set, or
// files it new, inside the caller's transaction.
func (s *Store) fileIn(ctx context.Context, r *records, now time.Time, input Request) (Request, error) {
	if s.Revalidate != nil {
		if _, err := currentPolicy(revalidationRequest(input, r, now), s.Revalidate); err != nil {
			return Request{}, err
		}
	}
	input.Digest = digest(input)
	input.About = input.About.safe()
	for _, q := range r.requests {
		if q.Jail == input.Jail && q.Start == input.Start && q.Set == input.Set && q.Digest == input.Digest && q.State == "pending" {
			return q, nil
		}
	}
	if q, lapsed, err := s.lapsedIn(r, input, now); err != nil {
		return Request{}, err
	} else if lapsed {
		return Request{}, &LapsedAllowError{Request: q.ID}
	}
	if err := filingLimit(r, input, now); err != nil {
		return Request{}, err
	}
	id, err := newID("r-")
	if err != nil {
		return Request{}, err
	}
	input.ID = id
	input.Filed = now
	input.Decided = time.Time{}
	input.State = "pending"
	// The decision's facts are the store's to record, never the filer's to supply.
	input.Answer, input.Via, input.Until, input.Reason, input.DenialNote = "", "", time.Time{}, "", ""
	input.SpentAt, input.HookRan = time.Time{}, false
	if err := s.audit(ctx, "request", input, Grant{}); err != nil {
		return Request{}, err
	}
	if err := s.write("requests", id, input); err != nil {
		return Request{}, err
	}
	s.emitRequestEvent(input, jailhistory.KindRequestFiled, "", "", "wait for approval with `yolo wait "+id+"`")
	return input, nil
}

// FilingError is a failure of SpendExactOrFileContext while it joined or filed a request,
// after it found no grant to spend. Unwrap gives the cause: a *PendingLimitError, a
// *DenialCooldownError, or another failure.
type FilingError struct{ Err error }

func (e *FilingError) Error() string { return e.Err.Error() }
func (e *FilingError) Unwrap() error { return e.Err }

// SpendExactOrFileContext is ConsumeExactDispatchContext followed, when no grant covers the
// invocation, by FileContext, in ONE transaction. It spends a live exact grant for input (its
// workspace, jail, set and canonical digest) through revalidate, then runs dispatch under the
// same lock, as ConsumeExactDispatchContext does, and returns the grant with spent true.
// Otherwise it joins input to an identical pending request of the same jail, lifetime and set,
// or files it new, as FileContext does, and returns that request.
//
// Run as two transactions, an answer landing between them was lost: the request it allowed was
// no longer pending, so the filing made a new request, and nobody spent the grant the answer
// issued. In one transaction no decision can land between finding no grant and joining the
// request. A failure while joining or filing is a *FilingError; any other error is the spend's.
func (s *Store) SpendExactOrFileContext(ctx context.Context, input Request, revalidate Revalidate, dispatch func() error) (Grant, bool, Request, error) {
	return s.SpendExactOrFilePreparedContext(ctx, input, revalidate, nil, dispatch)
}

// SpendExactOrFilePreparedContext runs prepare under the source transaction,
// after exact eligibility and current revalidation but before a grant is spent.
// It must not acquire this store lock or transmit request bytes. Once the use
// commits, dispatch runs at most once without refund even on a transport error.
func (s *Store) SpendExactOrFilePreparedContext(ctx context.Context, input Request, revalidate Revalidate, prepare, dispatch func() error) (Grant, bool, Request, error) {
	var (
		g     Grant
		spent bool
		filed Request
	)
	if input.Workspace == "" || input.Jail == "" {
		return g, false, filed, errors.New("yolo could not tell which workspace and jail this command came from, so nothing ran. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	input.Digest = digest(input)
	err := s.transactionContext(ctx, func(r *records, now time.Time) error {
		var err error
		g, spent, err = s.spendInPrepared(ctx, r, now, input.Workspace, input.Jail, input.Set, input.Digest, revalidate, true, prepare)
		if err != nil || spent {
			return afterSpend(ctx, spent, err, dispatch)
		}
		if err = checkFiling(input); err == nil {
			filed, err = s.fileIn(ctx, r, now, input)
		}
		if err != nil {
			return &FilingError{err}
		}
		return nil
	})
	return g, spent, filed, err
}

// FileIfStillAsksContext files an approval without spending any grant. Under one store
// transaction it revalidates the command's current host policy, checks whether a live grant
// arrived since evaluation, and otherwise joins/files through the ordinary limits and
// deduplication path. A covered result is advisory only: the later real invocation decides
// again and may spend the grant then.
func (s *Store) FileIfStillAsksContext(ctx context.Context, input Request, revalidate Revalidate) (Request, Grant, bool, error) {
	return s.FileIfStillAsksWithCoverageContext(ctx, input, revalidate, nil)
}

// FileIfStillAsksWithCoverageContext adds source-specific standing coverage to the same
// transaction that revalidates policy and checks brokerstore grants. The callback receives
// the transaction's live working-set snapshot and clock; it must not acquire this store lock.
func (s *Store) FileIfStillAsksWithCoverageContext(ctx context.Context, input Request, revalidate Revalidate,
	coverage func([]WorkingEntry, time.Time) (bool, error)) (Request, Grant, bool, error) {
	var out Request
	var coveredGrant Grant
	if err := checkFiling(input); err != nil {
		return out, Grant{}, false, err
	}
	input.Digest = digest(input)
	covered := false
	err := s.transactionContext(ctx, func(r *records, now time.Time) error {
		if revalidate == nil {
			return errors.New("yolo could not confirm the host's current policy, so it filed no request. Run the same command again. If it fails the same way, restart the jail")
		}
		if _, err := currentPolicy(revalidationRequest(input, r, now), revalidate); err != nil {
			return err
		}
		if coverage != nil {
			var coverageErr error
			covered, coverageErr = coverage(r.working, now)
			if coverageErr != nil || covered {
				return coverageErr
			}
		}
		grant, _, _, _, found, err := eligibleGrantIn(r, now, input.Workspace, input.Set, input.Digest, revalidate, false)
		covered = found
		if found {
			coveredGrant = grant
		}
		if err != nil || covered {
			return err
		}
		// Pre-ask predicts the first lapsed Allow-once refusal without consuming its
		// marker: only the later real ACT retry may mark it lapsed.
		if id := lapsedRequestIn(r, input, now); id != "" {
			return &LapsedAllowError{Request: id}
		}
		out, err = s.fileIn(ctx, r, now, input)
		return err
	})
	return out, coveredGrant, covered, err
}

// InspectContext reads the store's current records under its transaction lock without expiring,
// pruning, creating or rewriting any record. It is for broker decisions that must predict
// without spending a grant or changing the store.
func (s *Store) InspectContext(ctx context.Context) ([]Request, []Grant, []WorkingEntry, time.Time, error) {
	out, now, err := s.inspectContext(ctx, nil)
	if err != nil {
		return nil, nil, nil, time.Time{}, err
	}
	return out.requests, out.grants, out.working, now, nil
}

// ExactInspection is one non-mutating store view and its exact-grant eligibility result.
type ExactInspection struct {
	LapsedRequest    string
	Requests         []Request
	Grants           []Grant
	Working          []WorkingEntry
	Now              time.Time
	Grant            Grant
	Eligible         bool
	EligibilityErr   error
	CoveringGrant    Grant
	HasCoveringGrant bool
	CoveringErr      error
}

// InspectExactGrantContext returns one existing-store snapshot and determines exact-grant
// eligibility against that same snapshot and clock while its existing lock is held. Revalidate
// must be read-only and must not acquire this store lock.
func (s *Store) InspectExactGrantContext(ctx context.Context, input Request, revalidate Revalidate) (ExactInspection, error) {
	if input.Workspace == "" || input.Jail == "" {
		return ExactInspection{}, errors.New("yolo could not tell which workspace and jail this command came from, so nothing ran. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	input.Digest = digest(input)
	var result ExactInspection
	out, now, err := s.inspectContext(ctx, func(r *records, at time.Time) error {
		result.Now = at
		result.Requests, result.Grants, result.Working = r.requests, r.grants, r.working
		result.LapsedRequest = lapsedRequestIn(r, input, at)
		result.Grant, _, _, _, result.Eligible, result.EligibilityErr = eligibleGrantIn(
			r, at, input.Workspace, input.Set, input.Digest, revalidate, true)
		result.CoveringGrant, _, _, _, result.HasCoveringGrant, result.CoveringErr = eligibleGrantIn(
			r, at, input.Workspace, input.Set, input.Digest, revalidate, false)
		return nil
	})
	if err != nil {
		return ExactInspection{}, err
	}
	// The callback owns a decoded snapshot, not records held by the store. Use the final
	// adopted view returned by the inspection helper for all subsequent local decisions.
	result.Requests, result.Grants, result.Working, result.Now = out.requests, out.grants, out.working, now
	return result, nil
}

func (s *Store) inspectContext(ctx context.Context, inspect func(*records, time.Time) error) (records, time.Time, error) {
	var out records
	var now time.Time
	err := brokerlock.WithInspectionContext(ctx, s.Dir, func() error {
		for _, name := range []string{"requests", "grants", "working"} {
			dir := filepath.Join(s.Dir, name)
			fi, err := os.Lstat(dir)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("store directory is not a real directory: %s", dir)
			}
		}
		if err := readStoreRecords(s.Dir, &out); err != nil {
			return err
		}
		adoptWorkspaces(&out)
		now = s.now()
		if inspect != nil {
			return inspect(&out, now)
		}
		return nil
	})
	if s.AfterTransaction != nil {
		s.AfterTransaction(err)
	}
	if err != nil {
		return records{}, time.Time{}, err
	}
	return out, now, nil
}

func (s *Store) List() ([]Request, []Grant, error) {
	var out records
	err := s.transaction(func(r *records, _ time.Time) error { out = *r; return nil })
	return out.requests, out.grants, err
}

func validateDenialNote(d Decision) error {
	if d.DenialNote == "" {
		return nil
	}
	if !d.Deny {
		return errors.New("a denial note is only valid with --deny; remove it or deny the request")
	}
	if !utf8.ValidString(d.DenialNote) || strings.TrimSpace(d.DenialNote) == "" {
		return errors.New("a denial note must be non-empty valid text; provide human feedback or omit the note")
	}
	if utf8.RuneCountInString(d.DenialNote) > MaxDenialNoteRunes {
		return fmt.Errorf("a denial note must be at most %d characters; shorten the feedback and try again", MaxDenialNoteRunes)
	}
	return nil
}

// Decide compares the state seen by the frontend; only pending can transition.
func (s *Store) Decide(id, expected string, d Decision) (Grant, error) {
	if err := validateDenialNote(d); err != nil {
		return Grant{}, err
	}
	var out Grant
	err := s.transaction(func(r *records, now time.Time) error {
		for i := range r.requests {
			q := &r.requests[i]
			if q.ID != id {
				continue
			}
			if q.State != expected || q.State != "pending" {
				return refusal(ErrAlreadyDecided, "request %s is already %s", id, q.State)
			}
			if q.IsElicitation() {
				return refusal(ErrRefusedByPolicy, "request %s is a prompt from outside yolo, not a host permission, so no allow or deny applies. Answer it with `yolo approve %s --accept-json '<json>'`, `--decline` or `--cancel`.", id, id)
			}
			if d.InvalidDuration {
				return ErrInvalidDuration
			}
			if err := validatePolicy(q.Policy); err != nil {
				return refusal(ErrNotConfirmed, "%v", err)
			}
			kind := "decision"
			if d.Deny {
				if d.For != 0 || d.Uses != 0 {
					return errors.New("deny cannot also grant")
				}
				if err := s.audit(context.Background(), kind, *q, Grant{}); err != nil {
					return err
				}
				q.State = "denied"
				q.Decided = now
				q.Answer, q.Via = AnswerDeny, d.Via
				q.DenialNote = d.DenialNote
				return s.write("requests", q.ID, q)
			}
			current, err := currentPolicy(revalidationRequest(*q, r, now), s.Revalidate)
			if err != nil {
				return refusal(ErrNotConfirmed, "%v", err)
			}
			// Frontends cannot widen either the filed request or today's ceiling.
			q.Policy.Window = min(q.Policy.Window, current.Window)
			q.Policy.MaxWindow = min(q.Policy.MaxWindow, current.MaxWindow)
			q.Policy.Uses = min(q.Policy.Uses, current.Uses)
			duration := min(15*time.Minute, q.Policy.MaxWindow)
			uses := 1
			command := q.Digest
			if d.For < 0 {
				return errors.New("grant duration must be positive")
			}
			if d.For != 0 {
				duration = d.For
				if duration <= 0 || duration > q.Policy.MaxWindow {
					return refusal(ErrRefusedByPolicy, "That duration is longer than this request allows, so nothing changed. Use a shorter --for, or run yolo approve %s to allow it once.", id)
				}
				uses = q.Policy.Uses
				command = ""
			}
			if d.Uses != 0 {
				if d.Uses < 1 || d.Uses > uses {
					return refusal(ErrRefusedByPolicy, "That is more uses than this request allows, so nothing changed. Ask for fewer uses.")
				}
				uses = d.Uses
			}
			gid, err := newID("g-")
			if err != nil {
				return err
			}
			out = Grant{ID: gid, Request: q.ID, Jail: q.Jail, Start: q.Start, Workspace: ResolveWorkspace(q.Workspace), Set: q.Set, Digest: command, Expires: now.Add(duration), Uses: uses, Issued: uses}
			if err = s.audit(context.Background(), kind, *q, out); err != nil {
				return err
			}
			if err = s.write("grants", gid, out); err != nil {
				return err
			}
			q.State = "allowed"
			q.Decided = now
			q.Via = d.Via
			switch {
			case command == "":
				q.Answer, q.Until = AnswerFor, out.Expires
			case d.Remember:
				q.Answer = AnswerRemember
			default:
				q.Answer = AnswerOnce
			}
			if err := s.write("requests", q.ID, q); err != nil {
				return err
			}
			next := "run the refused command again, once"
			if q.Answer == AnswerDeny {
				next = "denied by host"
			} else if q.Answer == AnswerFor {
				next = "covered for the time you gave; nothing waits on you"
			}
			s.emitRequestEvent(*q, jailhistory.KindRequestAnswered, "", q.DenialNote, next)
			return nil
		}
		return refusal(ErrUnknownID, "request %q not found", id)
	})
	return out, err
}

// FormatTimedDuration is d as `yolo approve --for` takes it: 1h, not 1h0m0s.
func FormatTimedDuration(d time.Duration) string {
	out := d.String()
	if strings.HasSuffix(out, "m0s") {
		out = strings.TrimSuffix(out, "0s")
	}
	if strings.HasSuffix(out, "h0m") {
		out = strings.TrimSuffix(out, "0m")
	}
	return out
}

// TimedGrantDefault is how long an Allow push to <ref> for a time lasts when the host gives no
// duration (boundary-broker.md §6.4).
const TimedGrantDefault = 15 * time.Minute

// DecideWorking answers a pending request with a per-resource grant instead of a command
// grant: d.Add puts the resources the request asks for into the workspace's working set, and
// otherwise d.For (TimedGrantDefault when zero) lets the workspace write to them for that long
// (boundary-broker.md BB-D76, git-broker.md GB-D26). The resources are the store's Entries
// hook's, so the source says what a request's resources are and refuses a request whose
// resources cannot be added (a tag). The request becomes allowed and no command grant is
// recorded; every jail of the workspace is covered through the entries. It returns the entries
// now holding those resources.
func (s *Store) DecideWorking(id string, d Decision) ([]WorkingEntry, error) {
	if err := validateDenialNote(d); err != nil {
		return nil, err
	}
	if s.Entries == nil {
		return nil, refusal(ErrRefusedByPolicy, "This kind of request can only be allowed once or denied, so nothing changed. Run yolo approve %s to allow it once, or yolo approve %s --deny.", id, id)
	}
	var out []WorkingEntry
	err := s.transaction(func(r *records, now time.Time) error {
		for i := range r.requests {
			q := &r.requests[i]
			if q.ID != id {
				continue
			}
			if q.State != "pending" {
				return refusal(ErrAlreadyDecided, "request %s is already %s", id, q.State)
			}
			if d.InvalidDuration {
				return ErrInvalidDuration
			}
			if err := validatePolicy(q.Policy); err != nil {
				return refusal(ErrNotConfirmed, "%v", err)
			}
			if d.Deny || d.Uses != 0 || d.For < 0 || (d.Add && d.For != 0) {
				return refusal(ErrRefusedByPolicy, "A per-resource answer takes only a positive --for duration, so nothing changed. Run yolo approve %s --for <duration>, run yolo approve %s to allow it once, or run yolo approve %s --deny.", id, id, id)
			}
			current, err := currentPolicy(revalidationRequest(*q, r, now), s.Revalidate)
			if err != nil {
				return refusal(ErrNotConfirmed, "%v", err)
			}
			duration := d.For
			if duration == 0 {
				duration = TimedGrantDefault
			}
			if !d.Add {
				bound, err := s.timedMaximum(revalidationRequest(*q, r, now), current)
				if err != nil {
					return refusal(ErrNotConfirmed, "%v", err)
				}
				if duration > bound.Maximum {
					if s.TimedLimit == nil || s.NativeTimedPolicy && !q.HasScopedRoles() {
						return refusal(ErrRefusedByPolicy, "That duration is longer than the %s this request allows, so nothing changed. Use a shorter --for, or run yolo approve %s to allow it once.", bound.Maximum, id)
					}
					return refusal(ErrRefusedByPolicy, "That duration is longer than the %s this pack allows for %s, so nothing changed. Run yolo approve %s --for %s, or run yolo approve %s to allow it once.", FormatTimedDuration(bound.Maximum), bound.Cell, id, FormatTimedDuration(bound.Maximum), id)
				}
			}
			entries, err := s.Entries(*q)
			if err != nil {
				return refusal(ErrRefusedByPolicy, "%v", err)
			}
			if len(entries) == 0 {
				return refusal(ErrRefusedByPolicy, "request %s names no resource a per-resource grant can cover", id)
			}
			var expires time.Time
			if !d.Add {
				expires = now.Add(duration)
			}
			out, q.workingEntries, err = planWorkingDecision(r, now, *q, entries, expires, d.Add)
			if err != nil {
				return refusal(ErrRefusedByPolicy, "%v", err)
			}
			if err := s.audit(context.Background(), "decision", *q, Grant{ID: out[0].ID, Request: q.ID, Jail: q.Jail, Start: q.Start, Workspace: ResolveWorkspace(q.Workspace), Set: q.Set, Expires: expires}); err != nil {
				return err
			}
			pending := *q
			pending.workingEntries = nil
			q.State = "allowed"
			q.Decided = now
			q.Via = d.Via
			if d.Add {
				q.Answer = AnswerAdd
			} else {
				q.Answer, q.Until = AnswerFor, expires
			}
			if err := s.write("requests", q.ID, q); err != nil {
				return err
			}
			next := "covered for the time you gave; nothing waits on you"
			if q.Answer == AnswerAdd {
				next = "its resources can now be written to without asking; nothing waits on you"
			}
			s.emitRequestEvent(*q, jailhistory.KindRequestAnswered, "", "", next)
			// The request record above is the answer's commit. A running host broker may be
			// older than this yolo and read coverage from working/ records alone; without a
			// record there, it sees the request allowed and nothing covering its command. So
			// each entry the answer committed is also written as its own record, one revision
			// BELOW the committed one: a current reader still takes the committed copy
			// (overlayCommittedWorking) and still retains the request that holds it, exactly
			// as before, while an older broker reads the same entry from working/.
			//
			// The answer is stored for every resource or for none (docs/reference/pack-brokers.md BX-D18):
			// every reader takes the store's lock, so a failure on any of these records is
			// undone inside this transaction, the records already written restored and the
			// request put back to pending, before any reader sees the store.
			var written []priorRecord
			for _, e := range q.workingEntries {
				e.Revision--
				prior, err := s.readPriorRecord("working", e.ID)
				if err == nil {
					written = append(written, prior)
					err = s.write("working", e.ID, e)
				}
				if err != nil {
					return s.undoWorkingAnswer(*q, pending, written, err)
				}
			}
			for _, e := range q.workingEntries {
				if err := s.auditWorking(context.Background(), "working-set-joined", *q, e); err != nil {
					return err
				}
			}
			return nil
		}
		return refusal(ErrUnknownID, "request %q not found", id)
	})
	return out, err
}

// Consume revalidates current authority inside the same transaction immediately
// before matching/spending. A missing gate fails closed for an otherwise live grant.
// Spending is persisted before execution: a crash cannot refund a use.
//
// A grant matches by workspace, never by jail or broker lifetime (boundary-broker.md BB-D99):
// any jail of the workspace whose request it answered may spend it, under any broker. jail is
// the jail spending it, recorded on the grant (Grant.UsedBy) and so in the grant-used audit.
func (s *Store) Consume(workspace, jail, set, commandDigest string, revalidate Revalidate) (Grant, bool, error) {
	return s.ConsumeContext(context.Background(), workspace, jail, set, commandDigest, revalidate)
}
func (s *Store) ConsumeContext(ctx context.Context, workspace, jail, set, commandDigest string, revalidate Revalidate) (Grant, bool, error) {
	return s.ConsumeDispatchContext(ctx, workspace, jail, set, commandDigest, revalidate, nil)
}

// ConsumeDispatchContext durably spends and audits before invoking dispatch under
// the same source lock. Dispatch must honor ctx and never nest a store/scope lock.
// Scope removal/revocation that wins this lock prevents dispatch; one that follows
// waits for bounded dispatch. A crash or dispatch failure never refunds the use.
// The gate receives the grant's parent request, whose jail and broker lifetime may be gone,
// so it must check the invocation being authorized against current host authority rather
// than the parent's holder.
func (s *Store) ConsumeDispatchContext(ctx context.Context, workspace, jail, set, commandDigest string, revalidate Revalidate, dispatch func() error) (Grant, bool, error) {
	return s.consumeDispatchContext(ctx, workspace, jail, set, commandDigest, revalidate, dispatch, false)
}

// ConsumeExactDispatchContext spends only a nonempty digest-bound grant whose parent request
// and granted digest match this invocation. Sources with legacy set-wide grants can opt into
// this path without changing ConsumeDispatchContext semantics for other sources.
func (s *Store) ConsumeExactDispatchContext(ctx context.Context, workspace, jail, set, commandDigest string, revalidate Revalidate, dispatch func() error) (Grant, bool, error) {
	if commandDigest == "" {
		return Grant{}, false, errors.New("yolo could not identify the exact command, so nothing ran. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	return s.consumeDispatchContext(ctx, workspace, jail, set, commandDigest, revalidate, dispatch, true)
}

// SpendExactPreparedContext is SpendExactOrFilePreparedContext without the filing: a call that
// waited for its own request's answer spends that answer or learns it is gone, and never files
// a second request (the loser of two calls that joined one request finds its answer used). The
// prepare and dispatch rules are the same as SpendExactOrFilePreparedContext's.
func (s *Store) SpendExactPreparedContext(ctx context.Context, input Request, revalidate Revalidate, prepare, dispatch func() error) (Grant, bool, error) {
	var (
		g     Grant
		spent bool
	)
	if input.Workspace == "" || input.Jail == "" {
		return g, false, errors.New("yolo could not tell which workspace and jail this command came from, so nothing ran. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	input.Digest = digest(input)
	err := s.transactionContext(ctx, func(r *records, now time.Time) error {
		var err error
		g, spent, err = s.spendInPrepared(ctx, r, now, input.Workspace, input.Jail, input.Set, input.Digest, revalidate, true, prepare)
		if err != nil || !spent {
			return err
		}
		return afterSpend(ctx, spent, err, dispatch)
	})
	return g, spent, err
}

func (s *Store) consumeDispatchContext(ctx context.Context, workspace, jail, set, commandDigest string, revalidate Revalidate, dispatch func() error, exactOnly bool) (Grant, bool, error) {
	var out Grant
	found := false
	if workspace == "" || jail == "" {
		return out, false, errors.New("yolo could not tell which workspace and jail this command came from, so nothing ran. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	err := s.transactionContext(ctx, func(r *records, now time.Time) error {
		var err error
		out, found, err = s.spendIn(ctx, r, now, workspace, jail, set, commandDigest, revalidate, exactOnly)
		return afterSpend(ctx, found, err, dispatch)
	})
	return out, found, err
}

// afterSpend runs dispatch, still under the store's lock, once a use was durably spent and
// audited; err is the spend's.
func afterSpend(ctx context.Context, found bool, err error, dispatch func() error) error {
	if err != nil || !found {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dispatch != nil {
		return dispatch()
	}
	return nil
}

// spendIn spends and audits one use of the first live grant covering the invocation, inside
// the caller's transaction, and reports whether it found one.
func (s *Store) spendIn(ctx context.Context, r *records, now time.Time, workspace, jail, set, commandDigest string, revalidate Revalidate, exactOnly bool) (Grant, bool, error) {
	return s.spendInPrepared(ctx, r, now, workspace, jail, set, commandDigest, revalidate, exactOnly, nil)
}

func (s *Store) spendInPrepared(ctx context.Context, r *records, now time.Time, workspace, jail, set, commandDigest string, revalidate Revalidate, exactOnly bool, prepare func() error) (Grant, bool, error) {
	_, parent, grantAt, parentAt, found, err := eligibleGrantIn(r, now, workspace, set, commandDigest, revalidate, exactOnly)
	if err != nil || !found {
		return Grant{}, false, err
	}
	if prepare != nil {
		if err := prepare(); err != nil {
			return Grant{}, false, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Grant{}, false, err
	}
	stored := &r.grants[grantAt]
	stored.Uses--
	stored.UsedBy = jail
	if stored.Uses == 0 {
		stored.Ended = now
		stored.EndReason = EndUsed
	}
	if err := s.write("grants", stored.ID, *stored); err != nil {
		return Grant{}, false, err
	}
	if stored.Uses == 0 && stored.Digest != "" && !parent.Spent {
		q := &r.requests[parentAt]
		q.Spent, q.SpentAt = true, now
		if err := s.write("requests", q.ID, *q); err != nil {
			return Grant{}, false, err
		}
		s.emitRequestEvent(*q, jailhistory.KindRequestSpent, "", "", "nothing to do: it ran")
	}
	if err := s.audit(ctx, "grant-used", parent, *stored); err != nil {
		return Grant{}, false, err
	}
	if stored.Uses == 0 {
		if err := s.audit(ctx, "grant-ended", parent, *stored); err != nil {
			return Grant{}, false, err
		}
	}
	return *stored, true, nil
}

// eligibleGrantIn is the shared, non-mutating eligibility check used by prediction and spendIn.
func eligibleGrantIn(r *records, now time.Time, workspace, set, commandDigest string,
	revalidate Revalidate, exactOnly bool) (Grant, Request, int, int, bool, error) {
	for grantAt := range r.grants {
		g := &r.grants[grantAt]
		if !SameWorkspace(g.Workspace, workspace) || g.Set != set || !g.Ended.IsZero() || g.Uses <= 0 ||
			!now.Before(g.Expires) || (g.Digest != "" && g.Digest != commandDigest) || (exactOnly && g.Digest == "") {
			continue
		}
		for parentAt, q := range r.requests {
			if q.ID != g.Request || q.State != "allowed" || !SameWorkspace(q.Workspace, workspace) || q.Set != set ||
				(exactOnly && (q.Digest != commandDigest || q.Digest != g.Digest)) {
				continue
			}
			current, err := currentPolicy(revalidationRequest(q, r, now), revalidate)
			if err != nil {
				return Grant{}, Request{}, 0, 0, false, err
			}
			if current.MaxWindow < q.Policy.MaxWindow || current.Window < q.Policy.Window || current.Uses < q.Policy.Uses {
				return Grant{}, Request{}, 0, 0, false, errors.New("the host's rules for this command changed after it was filed, so nothing ran. Run the command again to file a new request")
			}
			return *g, q, grantAt, parentAt, true, nil
		}
	}
	return Grant{}, Request{}, 0, 0, false, nil
}

// ExactGrantEligibleContext reports whether spendIn would consume an exact grant, without effects.
func (s *Store) ExactGrantEligibleContext(ctx context.Context, input Request, revalidate Revalidate) (Grant, bool, error) {
	if input.Workspace == "" || input.Jail == "" {
		return Grant{}, false, errors.New("yolo could not tell which workspace and jail this command came from, so nothing ran. This is a yolo bug. Restart the jail and report it at the issues page with yolo --version")
	}
	input.Digest = digest(input)
	var grant Grant
	var eligible bool
	var eligibilityErr error
	_, _, err := s.inspectContext(ctx, func(r *records, now time.Time) error {
		grant, _, _, _, eligible, eligibilityErr = eligibleGrantIn(r, now, input.Workspace, input.Set, input.Digest, revalidate, true)
		return nil
	})
	if err != nil {
		return Grant{}, false, err
	}
	return grant, eligible, eligibilityErr
}

// Revoke ends one grant or working-set entry by its id, or with "all" every live grant
// (RevokeIn says what `all` leaves).
func (s *Store) Revoke(id string) error {
	_, err := s.RevokeIn(id, "")
	return err
}

// NoteHookRan records that the user's on_request hook started for request id. Like
// NoteHookFailure it decides nothing and is not audited.
func (s *Store) NoteHookRan(id string) error {
	return s.transaction(func(r *records, _ time.Time) error {
		for i := range r.requests {
			q := &r.requests[i]
			if q.ID != id {
				continue
			}
			if q.HookRan {
				return nil
			}
			q.HookRan = true
			if err := s.write("requests", q.ID, q); err != nil {
				return err
			}
			s.emitRequestEvent(*q, jailhistory.KindRequestHook, "ran", "", "")
			return nil
		}
		return refusal(ErrUnknownID, "request %q not found", id)
	})
}

// NoteHookFailure records that the user's on_request failed for request id, with a one-line
// failure and the tail of its output, so every listing of the request shows it. It decides
// nothing and is not audited: the hook's output never moves a request's state.
func (s *Store) NoteHookFailure(id, failure, output string) error {
	return s.transaction(func(r *records, _ time.Time) error {
		for i := range r.requests {
			q := &r.requests[i]
			if q.ID != id {
				continue
			}
			q.HookFailure, q.HookOutput = failure, output
			if err := s.write("requests", q.ID, q); err != nil {
				return err
			}
			s.emitRequestEvent(*q, jailhistory.KindRequestHook, "failed", failure, "")
			return nil
		}
		return refusal(ErrUnknownID, "request %q not found", id)
	})
}

// End closes this broker lifetime for jail: each request it filed that is still pending is
// refused, since the call waiting on it is gone. It ends no grant: a grant is held by its
// workspace and outlives every broker lifetime (boundary-broker.md BB-D99). Report and retry
// an incomplete teardown.
func (s *Store) End(jail, start string) error {
	return s.transaction(func(r *records, now time.Time) error {
		for i := range r.requests {
			q := &r.requests[i]
			if q.Jail == jail && q.Start == start && q.State == "pending" {
				q.State = "refused"
				q.Decided = now
				q.Reason = ReasonBrokerStopped
				if err := s.write("requests", q.ID, q); err != nil {
					return err
				}
				s.emitRequestEvent(*q, jailhistory.KindRequestRefused, "", ReasonBrokerStopped, "run the command again in the new jail")
			}
		}
		return nil
	})
}
