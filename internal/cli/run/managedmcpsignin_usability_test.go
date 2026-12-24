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

// HMA-D2 / OQ-HMA1 Option A: a bare launch's usable record is one whose access token is still
// unexpired. An expired live record is refreshed by the early pre-launch pass before the host gate
// (not by this read), and a missing, dead, or other-identity record fails closed. Making
// addManagedRecordUsability treat expired records as usable would fail these cases.
func TestAddManagedRecordUsabilityFailsClosedWithoutAnUnexpiredLiveRecord(t *testing.T) {
	identity, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	now := time.Now()
	for _, tc := range []struct {
		name     string
		record   *mcpauth.Record
		identity string
		usable   bool
	}{
		{"unexpired live record", &mcpauth.Record{State: "live", AccessToken: "at", ExpiresAtMS: now.Add(time.Hour).UnixMilli()}, identity, true},
		{"expired live record", &mcpauth.Record{State: "live", AccessToken: "at", ExpiresAtMS: now.Add(-time.Minute).UnixMilli()}, identity, false},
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
