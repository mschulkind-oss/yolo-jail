package sharedartifacts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func newTestBrokerEnv(t *testing.T, payload []byte) (*Broker, string, string) {
	t.Helper()
	root := t.TempDir()
	defaultRoot := filepath.Join(root, "default")
	tiers := TierConfig{DefaultRoot: defaultRoot}
	st := NewStore(tiers)
	st.Fetch = func(_ context.Context, _ string, dst io.Writer) error {
		_, err := dst.Write(payload)
		return err
	}
	digest := testSHA256(payload)
	b := NewBroker(st, tiers,
		[]DeclaredCatalog{{
			Name:       "public-data",
			URL:        "https://example.com/catalog.json",
			TrustClass: TrustPublic,
		}},
		[]DeclaredArtifact{
			{
				Ref:        "public-weights",
				URL:        "https://example.com/weights.bin",
				SHA256:     digest,
				Format:     FormatRaw,
				Mode:       ModeRO,
				TrustClass: TrustPublic,
			},
			{
				Ref:           "private-weights",
				URL:           "https://example.com/private.bin",
				SHA256:        digest,
				Format:        FormatRaw,
				Mode:          ModeRO,
				RequiresAuth:  true,
				TrustClass:    TrustPrivate,
				NeedsApproval: true,
			},
			{
				Ref:           "approved-private",
				URL:           "https://example.com/approved-private.bin",
				SHA256:        digest,
				Format:        FormatRaw,
				Mode:          ModeRO,
				RequiresAuth:  true,
				TrustClass:    TrustPrivate,
				NeedsApproval: true,
				Approved:      true,
			},
		},
	)
	b.ConsumerID = "/ws/test"
	b.JailID = "jail-1"
	return b, root, digest
}

func TestBrokerTiersAndListRPCs(t *testing.T) {
	payload := []byte("hello-shared-artifact")
	b, _, _ := newTestBrokerEnv(t, payload)

	// GET /v1/tiers
	rec := httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/tiers", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/tiers status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var tiersResp struct {
		Tiers []TierCapability `json:"tiers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tiersResp); err != nil {
		t.Fatalf("unmarshal tiers: %v", err)
	}
	if len(tiersResp.Tiers) != 1 || tiersResp.Tiers[0].Name != TierDefault {
		t.Fatalf("unexpected tiers response: %+v", tiersResp.Tiers)
	}

	// GET /v1/list
	rec = httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/list", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/list status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var listResp BrokerListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(listResp.Catalogs) != 1 || len(listResp.Artifacts) != 3 {
		t.Fatalf("unexpected list counts: catalogs=%d artifacts=%d", len(listResp.Catalogs), len(listResp.Artifacts))
	}
	if listResp.Artifacts[0].Cached {
		t.Fatalf("expected artifact to be uncached initially")
	}
}

func TestBrokerEnsureTrustGateAndPinProtection(t *testing.T) {
	payload := bytes.Repeat([]byte("A"), 2048)
	b, _, digest := newTestBrokerEnv(t, payload)

	// 1. Private unapproved artifact is refused with 403.
	body, _ := json.Marshal(BrokerEnsureRequest{Ref: "private-weights"})
	rec := httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/ensure", bytes.NewReader(body)))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("private unapproved status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		"yolo request artifacts private-weights",
		"yolo allow artifacts on_request private-weights",
		"yolo config apply",
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("refusal lacks %q, got: %s", want, rec.Body.String())
		}
	}

	// 2. Public artifact succeeds with zero approval and pins to jail-1.
	body, _ = json.Marshal(BrokerEnsureRequest{Ref: "public-weights"})
	rec = httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/ensure", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("public ensure status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var ensureResp BrokerEnsureResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ensureResp); err != nil {
		t.Fatalf("unmarshal ensure: %v", err)
	}
	if ensureResp.Digest != digest || !ensureResp.Pinned {
		t.Fatalf("unexpected ensureResp: %+v", ensureResp)
	}

	// 3. Approved private artifact also succeeds.
	body, _ = json.Marshal(BrokerEnsureRequest{Ref: "approved-private"})
	rec = httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/ensure", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("approved private ensure status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// 4. Pin protects against LRU eviction even when MaxBytes = 1.
	b.Store.MaxBytes = 1
	ev, err := b.Store.EvictLRU(context.Background())
	if err != nil {
		t.Fatalf("EvictLRU: %v", err)
	}
	if ev.PinnedSkipped != 1 || len(ev.EvictedDigests) != 0 {
		t.Fatalf("expected pinned artifact to be skipped, got %+v", ev)
	}

	// 5. POST /v1/unpin releases jail-1's pin, allowing eviction.
	unpinBody, _ := json.Marshal(BrokerUnpinRequest{JailID: "jail-1"})
	rec = httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/unpin", bytes.NewReader(unpinBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/unpin status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	ev, err = b.Store.EvictLRU(context.Background())
	if err != nil {
		t.Fatalf("EvictLRU after unpin: %v", err)
	}
	if len(ev.EvictedDigests) != 1 || ev.EvictedDigests[0] != digest {
		t.Fatalf("expected digest %s to be evicted after unpin, got %+v", digest, ev)
	}
}

func TestBrokerEnsureCowRefusalAndFullCopyAttribution(t *testing.T) {
	payload := bytes.Repeat([]byte("B"), 4096)
	b, root, _ := newTestBrokerEnv(t, payload)

	// Force cloneTreeFn to report unsupported so we deterministically test fail-closed cow refusal
	// regardless of whether the test TMPDIR is on XFS/btrfs or tmpfs/ext4.
	origClone := cloneTreeFn
	cloneTreeFn = func(_, _ string) error {
		return errCloneUnsupported
	}
	defer func() { cloneTreeFn = origClone }()

	targetDir := filepath.Join(root, "ws", "exposed-data")
	if err := os.MkdirAll(filepath.Dir(targetDir), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Fail-closed cow refusal without AllowFullCopy.
	body, _ := json.Marshal(BrokerEnsureRequest{
		Ref:        "public-weights",
		Mode:       ModeCOW,
		TargetPath: targetDir,
	})
	rec := httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/ensure", bytes.NewReader(body)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("cow refusal status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	var errResp brokerErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("unmarshal cow refusal: %v", err)
	}
	if errResp.Error != "cow_refusal" || errResp.CowRefusal == nil || errResp.CowRefusal.RequiredBytes != int64(len(payload)) {
		t.Fatalf("unexpected cow refusal payload: %+v", errResp)
	}

	// 2. Explicit AllowFullCopy opt-in succeeds and attributes bytes to ConsumerID.
	allow := true
	body, _ = json.Marshal(BrokerEnsureRequest{
		Ref:           "public-weights",
		Mode:          ModeCOW,
		TargetPath:    targetDir,
		ConsumerID:    "ws-alpha",
		AllowFullCopy: &allow,
	})
	rec = httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/ensure", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("full-copy ensure status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var ensureResp BrokerEnsureResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ensureResp); err != nil {
		t.Fatalf("unmarshal ensure: %v", err)
	}
	if ensureResp.Exposure == nil || !ensureResp.Exposure.FullCopy || ensureResp.Exposure.BytesCopied != int64(len(payload)) {
		t.Fatalf("unexpected exposure: %+v", ensureResp.Exposure)
	}

	// 3. GET /v1/status reflects cached bytes, pin, and consumer attribution.
	rec = httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/status status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var statusResp BrokerStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &statusResp); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	if statusResp.TotalBytes != int64(len(payload)) {
		t.Errorf("status TotalBytes = %d, want %d", statusResp.TotalBytes, len(payload))
	}
	usage, ok := statusResp.Consumers["ws-alpha"]
	if !ok || usage.BytesCopied != int64(len(payload)) || usage.Copies != 1 {
		t.Errorf("unexpected consumer attribution: %+v", statusResp.Consumers)
	}
}

func TestBrokerLoopbackTLSRoundTrip(t *testing.T) {
	payload := []byte("loopback-tls-artifact-bytes")
	b, root, digest := newTestBrokerEnv(t, payload)

	epFile := filepath.Join(root, "run", "shared-artifacts.endpoint")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, err := StartLoopbackTLSBroker(ctx, epFile, "127.0.0.1", b)
	if err != nil {
		t.Fatalf("StartLoopbackTLSBroker: %v", err)
	}
	defer func() { _ = srv.Close() }()

	client := NewLoopbackTLSClient(epFile, 5*time.Second)

	resp, err := client.Get("http://shared-artifacts.local/v1/list")
	if err != nil {
		t.Fatalf("GET /v1/list over loopback-TLS: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/list status = %d, want 200", resp.StatusCode)
	}

	ensureReq, _ := json.Marshal(BrokerEnsureRequest{Ref: "public-weights"})
	resp2, err := client.Post("http://shared-artifacts.local/v1/ensure", "application/json", bytes.NewReader(ensureReq))
	if err != nil {
		t.Fatalf("POST /v1/ensure over loopback-TLS: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/ensure status = %d, want 200", resp2.StatusCode)
	}
	var out BrokerEnsureResponse
	if err := json.NewDecoder(resp2.Body).Decode(&out); err != nil {
		t.Fatalf("decode ensure response: %v", err)
	}
	if out.Digest != digest || !out.Pinned {
		t.Fatalf("unexpected ensure result: %+v", out)
	}
}
