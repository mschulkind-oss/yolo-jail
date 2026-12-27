package mcpproxy

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// A human decline is answered upstream as action "decline" and never reaches the jail stream.
func TestDeclineAnswersUpstreamWithoutLeakingFrame(t *testing.T) {
	s := newSynth(t)
	h := newHarness(t, s)
	h.initialize(s)

	s.frames = []string{elicitFrame("srv-decline", formSchema)}
	s.expect = 1
	call := h.post(`{"jsonrpc":"2.0","id":"call-1","method":"tools/call","params":{}}`, "sess-1")
	streamed := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(call.Body)
		call.Body.Close()
		streamed <- b
	}()

	id := recv(t, h.filed)
	if _, err := h.store.DecideElicitation(id, brokerstore.ElicitDecision{Action: brokerstore.ActionDecline, Via: brokerstore.ViaHost}); err != nil {
		t.Fatal(err)
	}
	ans := string(recv(t, s.got))
	if !strings.Contains(ans, `"id":"srv-decline"`) || !strings.Contains(ans, `"action":"decline"`) {
		t.Fatalf("upstream answer = %s", ans)
	}
	if body := string(recv(t, streamed)); strings.Contains(body, "elicitation/create") || strings.Contains(body, "srv-decline") {
		t.Fatalf("declined elicitation leaked into the jail stream: %s", body)
	}
}

// The host-side mediation must never name a vendor or service. Core proxy sources are scanned
// directly so the guard fails on the file that gained the name.
func TestCoreProxySourceNamesNoVendorOrService(t *testing.T) {
	banned := []string{"github", "gitlab", "atlassian", "jira", "slack", "notion", "google",
		"openai", "anthropic", "linear", "sentry", "bitbucket", "microsoft", "azure", "stripe", "figma"}
	for _, f := range []string{"proxy.go", "proto/proto.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		// The module path itself contains "github"; drop it before scanning.
		low := strings.ReplaceAll(strings.ToLower(string(src)), "github.com/mschulkind-oss/yolo-jail", "")
		for _, name := range banned {
			if strings.Contains(low, name) {
				t.Fatalf("%s names vendor/service %q", f, name)
			}
		}
	}
}
