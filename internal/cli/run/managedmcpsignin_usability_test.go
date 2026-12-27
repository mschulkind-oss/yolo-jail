package run

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpsignin"
)

// HMA-D2 / OQ-HMA1: a usable record is a live record that has a refresh token (the renewal path
// can mint a fresh access token from it), or one whose access token is still unexpired. A live
// record with an expired access token and no refresh token, a dead record, a missing record, and a
// record of another identity fail closed. Treating an expired live record without a refresh token
// as usable would fail the "expired live record" case below.
func TestAddManagedRecordUsabilityFailsClosedWithoutAUsableLiveRecord(t *testing.T) {
	identity, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	now := time.Now()
	for _, tc := range []struct {
		name     string
		record   *mcpauth.Record
		identity string
		usable   bool
	}{
		{"unexpired live record", &mcpauth.Record{State: "live", AccessToken: "at", ExpiresAtMS: now.Add(time.Hour).UnixMilli()}, identity, true},
		{"expired live record with a refresh token", &mcpauth.Record{State: "live", AccessToken: "at", RefreshToken: "rt", ExpiresAtMS: now.Add(-time.Minute).UnixMilli()}, identity, true},
		{"live record with a refresh token and no access token", &mcpauth.Record{State: "live", RefreshToken: "rt"}, identity, true},
		{"expired live record without a refresh token", &mcpauth.Record{State: "live", AccessToken: "at", ExpiresAtMS: now.Add(-time.Minute).UnixMilli()}, identity, false},
		{"live record without a refresh token or access token", &mcpauth.Record{State: "live", ExpiresAtMS: now.Add(time.Hour).UnixMilli()}, identity, false},
		{"dead record with a refresh token", &mcpauth.Record{State: "dead", RefreshToken: "rt", ExpiresAtMS: now.Add(time.Hour).UnixMilli()}, identity, false},
		{"dead record", &mcpauth.Record{State: "dead", ExpiresAtMS: now.Add(time.Hour).UnixMilli()}, identity, false},
		{"no record", nil, identity, false},
		{"other identity", &mcpauth.Record{State: "live", AccessToken: "at", ExpiresAtMS: now.Add(time.Hour).UnixMilli()}, other, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			prev := loopholes.StateDirFor
			loopholes.StateDirFor = func(string) string { return state }
			t.Cleanup(func() { loopholes.StateDirFor = prev })
			if tc.record != nil {
				store, err := mcpauth.NewOnceStore(state + "/once")
				if err != nil {
					t.Fatal(err)
				}
				rec := *tc.record
				rec.Server, rec.Identity, rec.URL, rec.Generation = "slack", identity, "https://mcp.slack.com/mcp", 1
				rec.Entry = json.RawMessage(`{}`)
				if err := store.WithLock(func(f *mcpauth.CanonicalFile) error {
					f.Version = 1
					f.Records = []mcpauth.Record{rec}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			facts := &mcpsignin.Launch{Decisions: []mcpsignin.Decision{{Server: "slack", Agent: "claude"}}}
			servers := []mcpauth.OnceServer{{Name: "slack", Identity: tc.identity, URL: "https://mcp.slack.com/mcp"}}
			addManagedRecordUsability(facts, servers)
			if got := facts.Decisions[0].UsableRecord; got != tc.usable {
				t.Fatalf("UsableRecord = %v, want %v", got, tc.usable)
			}
		})
	}
}
