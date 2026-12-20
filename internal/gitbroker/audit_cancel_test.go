package gitbroker

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A call whose client has already gone away still writes its audit line, and the
// write neither warns nor uses up the process's one audit warning. finish must not
// pass the client's canceled context to brokeraudit, which would count as a write failure.
func TestCanceledClientStillAuditsWithoutWarning(t *testing.T) {
	f := newFixture(t, "")
	var warnings []string
	f.broker.audit = brokeraudit.Open(paths.BrokerAuditLog(), func(s string) { warnings = append(warnings, s) })

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	var out, errb bytes.Buffer
	f.broker.serveRequest(canceled, request{Service: "git-upload-archive", URL: origin}, "fixture", nil, &out, &errb)

	if len(warnings) != 0 {
		t.Fatalf("canceled call warned: %q", warnings)
	}
	var sawCall bool
	for _, e := range auditEvents(t) {
		if e.Event == "call" && e.Outcome == "refused" {
			sawCall = true
		}
	}
	if !sawCall {
		t.Fatalf("canceled call's refused audit line missing: %+v", auditEvents(t))
	}

	// Writes that really fail (the audit path sits under a regular file) warn once.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	warnings = nil
	f.broker.audit = brokeraudit.Open(filepath.Join(blocker, "audit.jsonl"), func(s string) { warnings = append(warnings, s) })
	for range 2 {
		f.broker.serveRequest(context.Background(), request{Service: "git-upload-archive", URL: origin}, "fixture", nil, &out, &errb)
	}
	if len(warnings) != 1 {
		t.Fatalf("want exactly one warning, got %d: %q", len(warnings), warnings)
	}
}
