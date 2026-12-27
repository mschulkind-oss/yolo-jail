package sharedartifacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// brokerjail_test.go pins what a jail-facing broker refuses and ignores (shared-data-artifacts.md
// SDA-D3): the artifact reference is the only part of a request it acts on.

func jailBroker(t *testing.T) (b *Broker, root, digest string) {
	t.Helper()
	b, root, digest = newTestBrokerEnv(t, []byte("payload"))
	b.JailFacing = true
	return b, root, digest
}

func call(t *testing.T, b *Broker, method, route string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	b.ServeHTTP(rec, httptest.NewRequest(method, route, bytes.NewReader(raw)))
	return rec
}

func TestAJailFacingBrokerRefusesEveryExposureAndWritesNothing(t *testing.T) {
	fullCopy := true
	outside := filepath.Join(t.TempDir(), "host-file")
	for _, c := range []struct {
		name string
		tune func(*DeclaredArtifact)
		req  BrokerEnsureRequest
	}{
		{"an absolute target in the request", nil, BrokerEnsureRequest{TargetPath: outside}},
		{"a relative target in the request", nil, BrokerEnsureRequest{TargetPath: "data/weights"}},
		{"a target in the declaration", func(a *DeclaredArtifact) { a.Target = outside }, BrokerEnsureRequest{}},
		{"mode cow in the request", nil, BrokerEnsureRequest{Mode: ModeCOW, AllowFullCopy: &fullCopy}},
		{"mode cow in the declaration", func(a *DeclaredArtifact) { a.Mode = ModeCOW }, BrokerEnsureRequest{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, root, _ := jailBroker(t)
			if c.tune != nil {
				c.tune(&b.Artifacts[0])
			}
			c.req.Ref = "public-weights"
			rec := call(t, b, http.MethodPost, "/v1/ensure", c.req)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "yolo artifacts ensure public-weights` on the host") {
				t.Errorf("answer = %d %s, want a 403 naming the host command", rec.Code, rec.Body)
			}
			if _, err := os.Lstat(outside); !os.IsNotExist(err) {
				t.Errorf("the target was written: %v", err)
			}
			if entries, _ := os.ReadDir(root); len(entries) != 0 {
				t.Errorf("a refused request touched the store: %v", entries)
			}
		})
	}
}

func TestAJailFacingBrokerIgnoresTheRequestsIdentity(t *testing.T) {
	b, _, digest := jailBroker(t)
	rec := call(t, b, http.MethodPost, "/v1/ensure",
		map[string]any{"ref": "public-weights", "jail_id": "someone-else", "consumer_id": "/ws/other"})
	if rec.Code != http.StatusOK {
		t.Fatalf("ensure = %d %s", rec.Code, rec.Body)
	}
	status, err := b.Store.Status()
	if err != nil {
		t.Fatal(err)
	}
	if got := status.PinnedDigests[digest]; !slices.Equal(got, []string{"jail-1"}) {
		t.Errorf("pinned by %v, want the broker's own jail alone", got)
	}
	// Nor can it drop another jail's pin, or read that jail's name.
	if err := b.Store.Pin("someone-else", digest); err != nil {
		t.Fatal(err)
	}
	call(t, b, http.MethodPost, "/v1/unpin", map[string]any{"digest": digest, "jail_id": "someone-else"})
	if status, _ = b.Store.Status(); !slices.Contains(status.PinnedDigests[digest], "someone-else") {
		t.Errorf("a jail dropped another jail's pin: %v", status.PinnedDigests)
	}
	if rec = call(t, b, http.MethodGet, "/v1/status", nil); strings.Contains(rec.Body.String(), "someone-else") ||
		strings.Contains(rec.Body.String(), "/ws/") {
		t.Errorf("status names another jail or a workspace: %s", rec.Body)
	}
}

func TestAJailFacingBrokerStillRefusesPrivateAndHidesHostData(t *testing.T) {
	b, _, _ := jailBroker(t)
	b.Artifacts[0].Headers = map[string]string{"X-Key": "host-secret"}
	b.Catalogs[0].Headers = map[string]string{"X-Key": "host-secret"}
	if rec := call(t, b, http.MethodPost, "/v1/ensure", BrokerEnsureRequest{Ref: "private-weights"}); rec.Code != http.StatusForbidden {
		t.Errorf("a private artifact = %d %s, want 403", rec.Code, rec.Body)
	}
	if rec := call(t, b, http.MethodGet, "/v1/list", nil); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "host-secret") {
		t.Errorf("list = %d %s, want no header values", rec.Code, rec.Body)
	}
	if b.Artifacts[0].Headers["X-Key"] == "" || b.Catalogs[0].Headers["X-Key"] == "" {
		t.Error("listing dropped the headers the fetch needs")
	}
	if rec := call(t, b, http.MethodGet, "/v1/tiers?target=/etc", nil); rec.Code != http.StatusForbidden {
		t.Errorf("a host path probe = %d %s, want 403", rec.Code, rec.Body)
	}
}

func TestDeclarationsAreReadOnEveryListAndEnsure(t *testing.T) {
	b, _, _ := jailBroker(t)
	declared, reads := b.Artifacts, 0
	var failure error
	b.Artifacts, b.Catalogs = nil, nil
	b.LoadDeclarations = func() ([]DeclaredCatalog, []DeclaredArtifact, error) {
		reads++
		return nil, declared, failure
	}
	ensure := func() int {
		return call(t, b, http.MethodPost, "/v1/ensure", BrokerEnsureRequest{Ref: "public-weights"}).Code
	}
	if code := ensure(); code != http.StatusOK || reads != 1 {
		t.Fatalf("ensure = %d after %d reads", code, reads)
	}
	declared = nil
	if code := ensure(); code != http.StatusNotFound || reads != 2 {
		t.Errorf("an artifact no longer declared = %d after %d reads, want 404", code, reads)
	}
	failure = errors.New("line 3 does not parse")
	if code := ensure(); code != http.StatusInternalServerError {
		t.Errorf("ensure over a config that does not read = %d, want 500", code)
	}
	if rec := call(t, b, http.MethodGet, "/v1/list", nil); rec.Code != http.StatusInternalServerError ||
		!strings.Contains(rec.Body.String(), "line 3 does not parse") {
		t.Errorf("list over a config that does not read = %d %s", rec.Code, rec.Body)
	}
}
