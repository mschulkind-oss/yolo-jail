package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/oauthterminator"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

func TestClaudeUsageCLI(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		want       int
		diagnostic string
	}{
		{"success", 200, `{"five_hour":{"utilization":18.5}}`, 0, ""},
		{"limited", 429, `{"error":"limited"}`, 1, "retry after 120 seconds"},
		{"upstream", 503, `unavailable`, 1, "HTTP 503"},
		{"bad-json", 200, `not JSON`, 1, "malformed usage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			endpoint := filepath.Join(dir, "claude-oauth-broker.endpoint")
			listener, err := svcendpoint.Listen(endpoint, "127.0.0.1")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			done := make(chan error, 1)
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					done <- err
					return
				}
				defer conn.Close()
				if _, err := svcendpoint.ReadPreamble(conn); err != nil {
					done <- err
					return
				}
				raw, err := frameproto.ReadRequestBytes(conn)
				if err != nil {
					done <- err
					return
				}
				var request map[string]any
				if err := json.Unmarshal(raw, &request); err != nil {
					done <- err
					return
				}
				if request["action"] != "usage" {
					t.Errorf("action = %v", request["action"])
				}
				body, _ := json.Marshal(map[string]any{"status": tc.status, "headers": map[string]string{"Retry-After": "120"}, "body_b64": base64.StdEncoding.EncodeToString([]byte(tc.body))})
				if _, err := frameproto.WriteFrame(conn, frameproto.StreamStdout, body); err != nil {
					done <- err
					return
				}
				_, err = frameproto.WriteExit(conn, 0)
				done <- err
			}()
			getenv := func(key string) string {
				if key == oauthterminator.BrokerEndpointEnv {
					return endpoint
				}
				return ""
			}
			var out, errout bytes.Buffer
			if rc := runClaudeUsage(nil, getenv, &out, &errout); rc != tc.want {
				t.Fatalf("rc=%d stderr=%s", rc, &errout)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if tc.want == 0 {
				if out.String() != tc.body || errout.Len() != 0 {
					t.Fatalf("stdout=%s stderr=%s", &out, &errout)
				}
			} else if out.Len() != 0 || !strings.Contains(errout.String(), tc.diagnostic) {
				t.Fatalf("stdout=%s stderr=%s", &out, &errout)
			}
		})
	}
}

func TestClaudeUsageHelpAndUnavailable(t *testing.T) {
	getenv := func(string) string { return "" }
	for _, tc := range []struct {
		args []string
		rc   int
	}{{[]string{"--help"}, 0}, {[]string{"unexpected"}, 2}, {nil, 1}} {
		var out, errout bytes.Buffer
		if got := runClaudeUsage(tc.args, getenv, &out, &errout); got != tc.rc {
			t.Fatalf("rc=%d, want %d", got, tc.rc)
		}
	}
	// Pin the production dispatcher too; deleting its case must fail this test.
	if rc := runInternal([]string{"claude-usage", "--help"}); rc != 0 {
		t.Fatalf("dispatch --help rc=%d", rc)
	}
}
