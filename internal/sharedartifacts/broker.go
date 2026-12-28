package sharedartifacts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// BrokerName names the shared-artifact broker everywhere it is named: its host daemon
// (`yolo internal daemon`), its place in a jail's live doorway, and its endpoint file there.
const BrokerName = "shared-artifacts"

const (
	maxBrokerRequestBytes = 1 << 20
	defaultBrokerTimeout  = 30 * time.Second
)

// DeclaredCatalog is one [[artifact_catalogs]] declaration visible to the host broker.
type DeclaredCatalog struct {
	Name          string            `json:"name"`
	URL           string            `json:"url"`
	RequiresAuth  bool              `json:"requires_auth,omitempty"`
	CredentialRef string            `json:"credential_ref,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	TrustClass    TrustClass        `json:"trust_class"`
	NeedsApproval bool              `json:"needs_approval"`
	Approved      bool              `json:"approved,omitempty"`
}

// DeclaredArtifact is one [[artifacts]] declaration visible to the host broker.
type DeclaredArtifact struct {
	Ref           string            `json:"ref,omitempty"`
	URL           string            `json:"url,omitempty"`
	SHA256        string            `json:"sha256,omitempty"`
	Format        ArchiveFormat     `json:"format,omitempty"`
	Target        string            `json:"target,omitempty"`
	Mode          ExposureMode      `json:"mode,omitempty"`
	TierHint      string            `json:"tier_hint,omitempty"`
	RequiresAuth  bool              `json:"requires_auth,omitempty"`
	CredentialRef string            `json:"credential_ref,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	AllowFullCopy bool              `json:"allow_full_copy,omitempty"`
	TrustClass    TrustClass        `json:"trust_class"`
	NeedsApproval bool              `json:"needs_approval"`
	Approved      bool              `json:"approved,omitempty"`
}

// BrokerListItem is one artifact entry returned by GET /v1/list.
type BrokerListItem struct {
	DeclaredArtifact
	Cached      bool     `json:"cached"`
	CachedTier  TierName `json:"cached_tier,omitempty"`
	CachedBytes int64    `json:"cached_bytes,omitempty"`
}

// BrokerListResponse is the JSON payload returned by GET /v1/list.
type BrokerListResponse struct {
	Catalogs  []DeclaredCatalog `json:"catalogs"`
	Artifacts []BrokerListItem  `json:"artifacts"`
}

// BrokerStatusResponse is the JSON payload returned by GET /v1/status.
type BrokerStatusResponse struct {
	StoreStatus
	Consumers map[string]ConsumerUsage `json:"consumers"`
}

// BrokerEnsureRequest is the JSON payload accepted by POST /v1/ensure.
type BrokerEnsureRequest struct {
	Ref           string       `json:"ref"`
	Mode          ExposureMode `json:"mode,omitempty"`
	TargetPath    string       `json:"target_path,omitempty"`
	ConsumerID    string       `json:"consumer_id,omitempty"`
	JailID        string       `json:"jail_id,omitempty"`
	AllowFullCopy *bool        `json:"allow_full_copy,omitempty"`
}

// BrokerEnsureResponse is the JSON payload returned by POST /v1/ensure.
type BrokerEnsureResponse struct {
	Ref        string        `json:"ref"`
	Digest     string        `json:"digest"`
	Tier       TierName      `json:"tier"`
	Path       string        `json:"path"`
	SizeBytes  int64         `json:"size_bytes"`
	CacheHit   bool          `json:"cache_hit"`
	Pinned     bool          `json:"pinned"`
	TrustClass TrustClass    `json:"trust_class"`
	Exposure   *ExposeResult `json:"exposure,omitempty"`
}

// BrokerUnpinRequest is the JSON payload accepted by POST /v1/unpin.
type BrokerUnpinRequest struct {
	JailID string `json:"jail_id"`
}

// BrokerUnpinResponse is the JSON payload returned by POST /v1/unpin.
type BrokerUnpinResponse struct {
	JailID   string `json:"jail_id"`
	Unpinned bool   `json:"unpinned"`
}

type brokerErrorResponse struct {
	Error      string           `json:"error"`
	Message    string           `json:"message"`
	CowRefusal *CowRefusalError `json:"cow_refusal,omitempty"`
}

// Broker serves the host-side shared data artifacts RPCs over HTTP/loopback-TLS
// (OQ-SDA1..OQ-SDA3, SDA-D3, SDA-D6, SDA-D9).
type Broker struct {
	Store      *Store
	Tiers      TierConfig
	Ledger     *ConsumerLedger
	Catalogs   []DeclaredCatalog
	Artifacts  []DeclaredArtifact
	ConsumerID string
	JailID     string
	// LoadDeclarations, when set, is asked for the current declarations on every list and ensure
	// in place of Catalogs and Artifacts, so an edited config is live without a restart (SDA-D3).
	// Its error is the request's answer: a stale declaration is never served in its place.
	LoadDeclarations func() ([]DeclaredCatalog, []DeclaredArtifact, error)
	// LiveGrant, when set, re-checks at the moment of an ensure whether a private artifact is still
	// granted, so a revoked approval stops the next ensure with no restart (OQ-SDA2). Its error
	// fails the request closed.
	LiveGrant func(a DeclaredArtifact) (bool, error)
	// JailFacing says the callers are processes in the jail JailID names, so nothing in a request is
	// trusted but the artifact it asks for. The request's own jail and consumer names are ignored,
	// nothing is placed at a host path (exposure), and no other jail's data is answered.
	JailFacing bool
}

// declarations is what this request may list or ensure.
func (b *Broker) declarations() ([]DeclaredCatalog, []DeclaredArtifact, error) {
	if b.LoadDeclarations == nil {
		return b.Catalogs, b.Artifacts, nil
	}
	return b.LoadDeclarations()
}

// requestJailID is the jail a request acts for: the broker's own when its caller is not trusted.
func (b *Broker) requestJailID(asked string) string {
	if id := strings.TrimSpace(asked); id != "" && !b.JailFacing {
		return id
	}
	return strings.TrimSpace(b.JailID)
}

func writeDeclarationsError(w http.ResponseWriter, err error) {
	writeBrokerJSON(w, http.StatusInternalServerError, brokerErrorResponse{
		Error: "declarations_failed",
		Message: "could not read the declared artifacts: " + err.Error() +
			"; fix [[artifacts]] and [[artifact_catalogs]] in the config, then ask again",
	})
}

// NewBroker constructs a host artifact Broker.
func NewBroker(store *Store, tiers TierConfig, catalogs []DeclaredCatalog, artifacts []DeclaredArtifact) *Broker {
	if store == nil {
		store = NewStore(tiers)
	}
	return &Broker{
		Store:     store,
		Tiers:     tiers,
		Ledger:    &ConsumerLedger{Root: tiers.DefaultRoot},
		Catalogs:  catalogs,
		Artifacts: artifacts,
	}
}

func (b *Broker) store() *Store {
	if b.Store != nil {
		return b.Store
	}
	return NewStore(b.Tiers)
}

func (b *Broker) ledger() *ConsumerLedger {
	if b.Ledger != nil {
		return b.Ledger
	}
	return &ConsumerLedger{Root: b.Tiers.DefaultRoot}
}

// Handler returns the http.Handler exposing tiers, list, ensure, status, and unpin.
func (b *Broker) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/tiers", b.handleTiers)
	mux.HandleFunc("/v1/list", b.handleList)
	mux.HandleFunc("/v1/status", b.handleStatus)
	mux.HandleFunc("/v1/ensure", b.handleEnsure)
	mux.HandleFunc("/v1/unpin", b.handleUnpin)
	return mux
}

// ServeHTTP implements http.Handler.
func (b *Broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.Handler().ServeHTTP(w, r)
}

func (b *Broker) handleTiers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeBrokerJSON(w, http.StatusMethodNotAllowed, brokerErrorResponse{
			Error:   "method_not_allowed",
			Message: "GET required",
		})
		return
	}
	target := strings.TrimSpace(r.URL.Query().Get("target"))
	if target != "" && b.JailFacing {
		writeBrokerJSON(w, http.StatusForbidden, brokerErrorResponse{
			Error:   "host_only",
			Message: "a jail cannot probe a host path; run `yolo artifacts tiers --target <path>` on the host",
		})
		return
	}
	caps, err := ProbeTierCapabilities(b.Tiers, target)
	if err != nil {
		writeBrokerJSON(w, http.StatusInternalServerError, brokerErrorResponse{
			Error:   "probe_failed",
			Message: err.Error(),
		})
		return
	}
	writeBrokerJSON(w, http.StatusOK, map[string]any{"tiers": caps})
}

func (b *Broker) handleList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeBrokerJSON(w, http.StatusMethodNotAllowed, brokerErrorResponse{
			Error:   "method_not_allowed",
			Message: "GET required",
		})
		return
	}
	catalogs, artifacts, err := b.declarations()
	if err != nil {
		writeDeclarationsError(w, err)
		return
	}
	status, err := b.store().Status()
	if err != nil {
		writeBrokerJSON(w, http.StatusInternalServerError, brokerErrorResponse{
			Error:   "status_failed",
			Message: err.Error(),
		})
		return
	}
	byDigest := make(map[string]ArtifactRecord, len(status.Artifacts))
	for _, rec := range status.Artifacts {
		byDigest[rec.Digest] = rec
	}

	items := make([]BrokerListItem, 0, len(artifacts))
	for _, a := range artifacts {
		item := BrokerListItem{DeclaredArtifact: a}
		if b.JailFacing {
			item.Headers = nil // a header can carry a host credential
		}
		if rec, ok := byDigest[a.SHA256]; ok {
			item.Cached = true
			item.CachedTier = rec.Tier
			item.CachedBytes = rec.SizeBytes
		}
		items = append(items, item)
	}
	listed := make([]DeclaredCatalog, 0, len(catalogs))
	for _, c := range catalogs {
		if b.JailFacing {
			c.Headers = nil
		}
		listed = append(listed, c)
	}
	writeBrokerJSON(w, http.StatusOK, BrokerListResponse{
		Catalogs:  listed,
		Artifacts: items,
	})
}

func (b *Broker) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeBrokerJSON(w, http.StatusMethodNotAllowed, brokerErrorResponse{
			Error:   "method_not_allowed",
			Message: "GET required",
		})
		return
	}
	status, err := b.store().Status()
	if err != nil {
		writeBrokerJSON(w, http.StatusInternalServerError, brokerErrorResponse{
			Error:   "status_failed",
			Message: err.Error(),
		})
		return
	}
	consumers, err := b.ledger().AllUsage()
	if err != nil {
		writeBrokerJSON(w, http.StatusInternalServerError, brokerErrorResponse{
			Error:   "ledger_failed",
			Message: err.Error(),
		})
		return
	}
	if b.JailFacing {
		// Consumer names are other workspaces' host paths, and pins name other jails.
		consumers = nil
		status.PinnedDigests = onlyPinsOf(status.PinnedDigests, strings.TrimSpace(b.JailID))
	}
	writeBrokerJSON(w, http.StatusOK, BrokerStatusResponse{
		StoreStatus: status,
		Consumers:   consumers,
	})
}

// onlyPinsOf is pins with every jail but jailID left out.
func onlyPinsOf(pins map[string][]string, jailID string) map[string][]string {
	out := map[string][]string{}
	for digest, jails := range pins {
		if slices.Contains(jails, jailID) {
			out[digest] = []string{jailID}
		}
	}
	return out
}

func (b *Broker) handleEnsure(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeBrokerJSON(w, http.StatusMethodNotAllowed, brokerErrorResponse{
			Error:   "method_not_allowed",
			Message: "POST required",
		})
		return
	}
	var req BrokerEnsureRequest
	if err := decodeBrokerJSON(r.Body, &req); err != nil {
		writeBrokerJSON(w, http.StatusBadRequest, brokerErrorResponse{
			Error:   "invalid_request",
			Message: err.Error(),
		})
		return
	}
	ref := strings.TrimSpace(req.Ref)
	if ref == "" {
		writeBrokerJSON(w, http.StatusBadRequest, brokerErrorResponse{
			Error:   "invalid_request",
			Message: "ref is required",
		})
		return
	}

	_, artifacts, err := b.declarations()
	if err != nil {
		writeDeclarationsError(w, err)
		return
	}
	var matched *DeclaredArtifact
	for i := range artifacts {
		a := &artifacts[i]
		if a.Ref == ref || a.URL == ref || a.SHA256 == ref {
			matched = a
			break
		}
	}
	if matched == nil {
		writeBrokerJSON(w, http.StatusNotFound, brokerErrorResponse{
			Error:   "not_found",
			Message: fmt.Sprintf("artifact %q not found in [[artifacts]]", ref),
		})
		return
	}

	// Enforce OQ-SDA2: public HTTP(S) runs with zero approval; private requires host allow.
	needsApproval := matched.NeedsApproval || matched.TrustClass == TrustPrivate
	if matched.URL != "" {
		cls, err := ClassifyArtifact(ArtifactSource{
			URL:           matched.URL,
			SHA256:        matched.SHA256,
			RequiresAuth:  matched.RequiresAuth,
			CredentialRef: matched.CredentialRef,
			Headers:       matched.Headers,
		})
		if err != nil {
			writeBrokerJSON(w, http.StatusBadRequest, brokerErrorResponse{
				Error:   "invalid_artifact",
				Message: err.Error(),
			})
			return
		}
		if cls.NeedsApproval {
			needsApproval = true
		}
	}
	if needsApproval && b.LiveGrant != nil {
		granted, err := b.LiveGrant(*matched)
		if err != nil {
			writeBrokerJSON(w, http.StatusInternalServerError, brokerErrorResponse{
				Error:   "approval_check_failed",
				Message: fmt.Sprintf("could not re-check the approval for artifact %q: %v", ref, err),
			})
			return
		}
		matched.Approved = matched.Approved && granted
	}
	if needsApproval && !matched.Approved {
		writeBrokerJSON(w, http.StatusForbidden, brokerErrorResponse{
			Error: "approval_required",
			Message: fmt.Sprintf("artifact %q is private and not approved for this workspace (default-off). "+
				"Request it with `yolo request artifacts %s`, have the host run `yolo allow artifacts on_request %s`, then `yolo config apply`.", ref, ref, ref),
		})
		return
	}

	// An exposure writes at a path of the host's as the host user. Refused before the store is
	// touched, whether the request or the declaration (a file the jail can edit) names it.
	if b.JailFacing && (strings.TrimSpace(req.TargetPath) != "" || strings.TrimSpace(matched.Target) != "" ||
		req.Mode == ModeCOW || (req.Mode == "" && matched.Mode == ModeCOW)) {
		writeBrokerJSON(w, http.StatusForbidden, brokerErrorResponse{
			Error: "exposure_refused",
			Message: fmt.Sprintf("a jail cannot place artifact %q at a target path or copy it (mode cow); "+
				"run `yolo artifacts ensure %s` on the host, in this workspace", ref, shquote.Quote(ref)),
		})
		return
	}
	if b.JailFacing && req.Mode != "" && req.Mode != ModeRO {
		writeBrokerJSON(w, http.StatusBadRequest, brokerErrorResponse{
			Error:   "invalid_mode",
			Message: fmt.Sprintf("invalid mode %q (a jail can only ask for \"ro\")", req.Mode),
		})
		return
	}

	jailID := b.requestJailID(req.JailID)

	ensureRes, err := b.store().Ensure(r.Context(), EnsureRequest{
		Ref:      matched.Ref,
		URL:      matched.URL,
		SHA256:   matched.SHA256,
		Format:   matched.Format,
		TierHint: matched.TierHint,
		JailID:   jailID,
		Approved: matched.Approved,
	})
	if err != nil {
		var mismatch *DigestMismatchError
		if errors.As(err, &mismatch) {
			writeBrokerJSON(w, http.StatusUnprocessableEntity, brokerErrorResponse{
				Error:   "digest_mismatch",
				Message: mismatch.Error(),
			})
			return
		}
		writeBrokerJSON(w, http.StatusBadGateway, brokerErrorResponse{
			Error:   "ensure_failed",
			Message: err.Error(),
		})
		return
	}

	mode := req.Mode
	if mode == "" {
		mode = matched.Mode
	}
	if mode == "" {
		mode = ModeRO
	}
	if mode != ModeRO && mode != ModeCOW {
		writeBrokerJSON(w, http.StatusBadRequest, brokerErrorResponse{
			Error:   "invalid_mode",
			Message: fmt.Sprintf("invalid mode %q (expected \"ro\" or \"cow\")", mode),
		})
		return
	}

	targetPath := strings.TrimSpace(req.TargetPath)
	if targetPath == "" {
		targetPath = strings.TrimSpace(matched.Target)
	}

	var exposure *ExposeResult
	if targetPath != "" || mode == ModeCOW {
		if targetPath == "" {
			writeBrokerJSON(w, http.StatusBadRequest, brokerErrorResponse{
				Error:   "target_required",
				Message: "target_path is required for exposure",
			})
			return
		}
		allowFullCopy := matched.AllowFullCopy
		if req.AllowFullCopy != nil {
			allowFullCopy = *req.AllowFullCopy
		}
		consumerID := strings.TrimSpace(req.ConsumerID)
		if consumerID == "" {
			consumerID = strings.TrimSpace(b.ConsumerID)
		}
		if consumerID == "" {
			consumerID = filepath.Dir(targetPath)
		}

		res, err := ExposeArtifact(r.Context(), ExposeRequest{
			Digest:        ensureRes.Digest,
			SourcePath:    ensureRes.Path,
			TargetPath:    targetPath,
			Mode:          mode,
			ConsumerID:    consumerID,
			AllowFullCopy: allowFullCopy,
			Tiers:         b.Tiers,
			Ledger:        b.ledger(),
		})
		if err != nil {
			var cowErr *CowRefusalError
			if errors.As(err, &cowErr) {
				writeBrokerJSON(w, http.StatusConflict, brokerErrorResponse{
					Error:      "cow_refusal",
					Message:    cowErr.Error(),
					CowRefusal: cowErr,
				})
				return
			}
			writeBrokerJSON(w, http.StatusInternalServerError, brokerErrorResponse{
				Error:   "expose_failed",
				Message: err.Error(),
			})
			return
		}
		exposure = &res
	}

	writeBrokerJSON(w, http.StatusOK, BrokerEnsureResponse{
		Ref:        ref,
		Digest:     ensureRes.Digest,
		Tier:       ensureRes.Tier,
		Path:       ensureRes.Path,
		SizeBytes:  ensureRes.SizeBytes,
		CacheHit:   ensureRes.CacheHit,
		Pinned:     ensureRes.Pinned,
		TrustClass: ensureRes.TrustClass,
		Exposure:   exposure,
	})
}

func (b *Broker) handleUnpin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeBrokerJSON(w, http.StatusMethodNotAllowed, brokerErrorResponse{
			Error:   "method_not_allowed",
			Message: "POST required",
		})
		return
	}
	var req BrokerUnpinRequest
	if err := decodeBrokerJSON(r.Body, &req); err != nil && !errors.Is(err, io.EOF) {
		writeBrokerJSON(w, http.StatusBadRequest, brokerErrorResponse{
			Error:   "invalid_request",
			Message: err.Error(),
		})
		return
	}
	jailID := b.requestJailID(req.JailID)
	if jailID == "" {
		writeBrokerJSON(w, http.StatusBadRequest, brokerErrorResponse{
			Error:   "invalid_request",
			Message: "jail_id is required",
		})
		return
	}
	if err := b.store().UnpinJail(jailID); err != nil {
		writeBrokerJSON(w, http.StatusInternalServerError, brokerErrorResponse{
			Error:   "unpin_failed",
			Message: err.Error(),
		})
		return
	}
	writeBrokerJSON(w, http.StatusOK, BrokerUnpinResponse{
		JailID:   jailID,
		Unpinned: true,
	})
}

func decodeBrokerJSON(r io.Reader, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r, maxBrokerRequestBytes+1))
	if err != nil {
		return fmt.Errorf("read request body: %w", err)
	}
	if len(body) > maxBrokerRequestBytes {
		return fmt.Errorf("request body exceeds %d bytes", maxBrokerRequestBytes)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return io.EOF
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return fmt.Errorf("invalid JSON request body: %w", err)
	}
	return nil
}

func writeBrokerJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// LoopbackTLSBroker runs a Broker behind an authenticated svcendpoint loopback-TLS listener.
type LoopbackTLSBroker struct {
	Listener *svcendpoint.Listener
	Server   *http.Server
	done     chan struct{}
}

// StartLoopbackTLSBroker binds 127.0.0.1:0 via svcendpoint.Listen, publishes the
// endpoint file to publishPath, and serves broker RPCs until ctx is cancelled or Close is called.
func StartLoopbackTLSBroker(ctx context.Context, publishPath, advertiseHost string, broker *Broker) (*LoopbackTLSBroker, error) {
	if broker == nil {
		return nil, fmt.Errorf("broker is required")
	}
	ln, err := svcendpoint.Listen(publishPath, advertiseHost)
	if err != nil {
		return nil, err
	}
	srv := &http.Server{
		Handler:           broker.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	b := &LoopbackTLSBroker{
		Listener: ln,
		Server:   srv,
		done:     make(chan struct{}),
	}
	go func() {
		defer close(b.done)
		_ = srv.Serve(&preambleStripListener{Listener: ln})
	}()
	if ctx != nil {
		go func() {
			select {
			case <-ctx.Done():
				_ = b.Close()
			case <-b.done:
			}
		}()
	}
	return b, nil
}

// preambleStripListener consumes the svcendpoint connection preamble before
// handing the authenticated TLS stream to net/http.Server.
type preambleStripListener struct {
	net.Listener
}

func (l *preambleStripListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if _, err := svcendpoint.ReadPreamble(c); err != nil {
			_ = c.Close()
			continue
		}
		return c, nil
	}
}

// Close shuts down the HTTP server and closes the svcendpoint listener.
func (b *LoopbackTLSBroker) Close() error {
	if b == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err1 := b.Server.Shutdown(ctx)
	err2 := b.Listener.Close()
	<-b.done
	return errors.Join(err1, err2)
}

// NewLoopbackTLSClient returns an *http.Client that dials endpointPath through
// svcendpoint.Dial (TLS + bearer-token + preamble).
func NewLoopbackTLSClient(endpointPath string, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultBrokerTimeout
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return svcendpoint.Dial(endpointPath, timeout)
			},
		},
	}
}
