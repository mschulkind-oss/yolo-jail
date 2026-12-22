package httpauthproxy

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
)

const (
	pairTestHeader = "X-Grant-Projects"
	pairTestAlias  = "X-Projects-Alias"
)

// upstreamSeen is everything the fake upstream received for one request.
type upstreamSeen struct {
	mu        sync.Mutex
	assertion []string // all values of the injected assertion header, in order
	alias     []string // all values of the strip alias header
	reached   bool
}

// pairTestProxy builds a proxy whose only injected header is the valued pair grant
// `{grant.projects}`, with the given strip aliases and grant block. The returned send
// function runs one request through ServeHTTP and reports the status code plus the full
// upstream view. Every value is captured, not just the first, so a mixed-role or
// unrelated second value fails the assertion.
func pairTestProxy(t *testing.T, grants *loopholegrant.Block, strip []string, req *http.Request) (int, *upstreamSeen) {
	t.Helper()
	tokenPath := writeTestTokenFile(t, realTempDir(t), "pair-token")
	seen := &upstreamSeen{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.mu.Lock()
		seen.reached = true
		seen.assertion = append([]string(nil), r.Header.Values(pairTestHeader)...)
		seen.alias = append([]string(nil), r.Header.Values(pairTestAlias)...)
		seen.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)
	proxy := NewProxy(Policy{
		UpstreamURL:   mustParseURL(t, upstream.URL),
		TokenFile:     tokenPath,
		StripHeaders:  strip,
		InjectHeaders: []loopholedecl.HTTPProxyInjectHeader{{Name: pairTestHeader, Value: "{grant.projects}"}},
		Grants:        grants,
	})
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)
	seen.mu.Lock()
	defer seen.mu.Unlock()
	return rec.Code, &upstreamSeen{assertion: seen.assertion, alias: seen.alias, reached: seen.reached}
}

func pairGET() *http.Request {
	return httptest.NewRequest(http.MethodGet, "http://proxy.local/v1/projects", nil)
}

// TestProxyPairGrantConcurrentProjectsReachUpstreamIntact pins c1: a valued pair grant
// injected via {grant.<kind>} keeps each project:role binding intact upstream, as exactly
// one assertion value.
func TestProxyPairGrantConcurrentProjectsReachUpstreamIntact(t *testing.T) {
	grants := &loopholegrant.Block{
		Pack: "flapboard",
		Kinds: map[string]loopholegrant.Kind{
			"projects": {Standing: loopholegrant.Granted, Values: []string{"payments:writer", "platform:reader"}},
		},
	}
	code, seen := pairTestProxy(t, grants, nil, pairGET())
	if code != http.StatusOK || !seen.reached {
		t.Fatalf("status=%d reached=%v, want 200 and upstream reached", code, seen.reached)
	}
	want := []string{"payments:writer,platform:reader"}
	if !reflect.DeepEqual(seen.assertion, want) {
		t.Fatalf("%s upstream = %q, want exactly %q", pairTestHeader, seen.assertion, want)
	}
}

// TestProxyPairGrantStripsSpoofedAssertionAndAliases pins c2: spoofed incoming assertion
// headers and configured strip_headers aliases never reach the upstream, even when the
// projects kind is pending and the request only reaches upstream because another kind is
// granted. Only the host-injected value (here: omitted) may appear.
func TestProxyPairGrantStripsSpoofedAssertionAndAliases(t *testing.T) {
	t.Run("spoofed assertion and alias stripped when pair omitted", func(t *testing.T) {
		grants := &loopholegrant.Block{
			Pack: "flapboard",
			Kinds: map[string]loopholegrant.Kind{
				"projects": {Standing: loopholegrant.Pending, Values: []string{"payments:writer"}},
				"other":    {Standing: loopholegrant.Granted},
			},
		}
		req := pairGET()
		req.Header.Add(pairTestHeader, "platform:admin")
		req.Header.Add(pairTestHeader, "payments:admin")
		req.Header.Set(pairTestAlias, "platform:admin")
		code, seen := pairTestProxy(t, grants, []string{pairTestAlias}, req)
		if code != http.StatusOK || !seen.reached {
			t.Fatalf("status=%d reached=%v, want 200 and upstream reached", code, seen.reached)
		}
		if len(seen.assertion) != 0 {
			t.Fatalf("spoofed %s reached upstream: %q", pairTestHeader, seen.assertion)
		}
		if len(seen.alias) != 0 {
			t.Fatalf("strip alias %s reached upstream: %q", pairTestAlias, seen.alias)
		}
	})
	t.Run("spoofed assertion replaced by host value and alias stripped", func(t *testing.T) {
		grants := &loopholegrant.Block{
			Pack: "flapboard",
			Kinds: map[string]loopholegrant.Kind{
				"projects": {Standing: loopholegrant.Granted, Values: []string{"payments:writer"}},
			},
		}
		req := pairGET()
		req.Header.Add(pairTestHeader, "platform:admin")
		req.Header.Add(pairTestHeader, "payments:admin")
		req.Header.Set(pairTestAlias, "platform:admin")
		code, seen := pairTestProxy(t, grants, []string{pairTestAlias}, req)
		if code != http.StatusOK {
			t.Fatalf("status = %d, want 200", code)
		}
		if want := []string{"payments:writer"}; !reflect.DeepEqual(seen.assertion, want) {
			t.Fatalf("%s upstream = %q, want exactly %q", pairTestHeader, seen.assertion, want)
		}
		if len(seen.alias) != 0 {
			t.Fatalf("strip alias %s reached upstream: %q", pairTestAlias, seen.alias)
		}
	})
}

// TestProxyPairGrantUngrantedOrPendingOmitsHeader pins c3: ungranted or pending pair
// grants expand to "" and omit the assertion header, and zero granted kinds return 403.
func TestProxyPairGrantUngrantedOrPendingOmitsHeader(t *testing.T) {
	cases := map[string]loopholegrant.Standing{
		"pending":     loopholegrant.Pending,
		"requestable": loopholegrant.Requestable,
		"not_allowed": loopholegrant.NotAllowed,
	}
	for name, standing := range cases {
		t.Run(name+" pair omits header while another kind is granted", func(t *testing.T) {
			grants := &loopholegrant.Block{
				Pack: "flapboard",
				Kinds: map[string]loopholegrant.Kind{
					"projects": {Standing: standing, Values: []string{"payments:writer"}},
					"other":    {Standing: loopholegrant.Granted},
				},
			}
			code, seen := pairTestProxy(t, grants, nil, pairGET())
			if code != http.StatusOK || !seen.reached {
				t.Fatalf("status=%d reached=%v, want 200 and upstream reached", code, seen.reached)
			}
			if len(seen.assertion) != 0 {
				t.Fatalf("%s present upstream: %q, want omitted", pairTestHeader, seen.assertion)
			}
		})
	}
	t.Run("zero granted kinds return 403", func(t *testing.T) {
		grants := &loopholegrant.Block{
			Pack: "flapboard",
			Kinds: map[string]loopholegrant.Kind{
				"projects": {Standing: loopholegrant.Pending, Values: []string{"payments:writer"}},
			},
		}
		code, seen := pairTestProxy(t, grants, nil, pairGET())
		if code != http.StatusForbidden || seen.reached {
			t.Fatalf("status = %d reached=%v, want 403 without reaching upstream", code, seen.reached)
		}
	})
}

// TestProxyPairGrantIgnoresUnrelatedGrants pins c4: Git / broker grants neither leak into
// nor widen the HTTP proxy's injected pair header.
func TestProxyPairGrantIgnoresUnrelatedGrants(t *testing.T) {
	t.Run("granted git and broker kinds do not leak into pair header", func(t *testing.T) {
		grants := &loopholegrant.Block{
			Pack: "flapboard",
			Kinds: map[string]loopholegrant.Kind{
				"projects": {Standing: loopholegrant.Granted, Values: []string{"payments:writer"}},
				"git":      {Standing: loopholegrant.Granted, Values: []string{"repo-a", "repo-b"}},
				"broker":   {Standing: loopholegrant.Granted, Values: []string{"token-x"}},
			},
		}
		code, seen := pairTestProxy(t, grants, nil, pairGET())
		if code != http.StatusOK {
			t.Fatalf("status = %d, want 200", code)
		}
		if want := []string{"payments:writer"}; !reflect.DeepEqual(seen.assertion, want) {
			t.Fatalf("%s upstream = %q, want exactly %q", pairTestHeader, seen.assertion, want)
		}
	})
	t.Run("only unrelated grants granted does not widen pair header", func(t *testing.T) {
		grants := &loopholegrant.Block{
			Pack: "flapboard",
			Kinds: map[string]loopholegrant.Kind{
				"projects": {Standing: loopholegrant.Pending, Values: []string{"payments:writer"}},
				"git":      {Standing: loopholegrant.Granted, Values: []string{"repo-a"}},
				"broker":   {Standing: loopholegrant.Granted, Values: []string{"token-x"}},
			},
		}
		code, seen := pairTestProxy(t, grants, nil, pairGET())
		if code != http.StatusOK || !seen.reached {
			t.Fatalf("status=%d reached=%v, want 200 and upstream reached", code, seen.reached)
		}
		if len(seen.assertion) != 0 {
			t.Fatalf("%s widened upstream: %q, want omitted", pairTestHeader, seen.assertion)
		}
	})
}
