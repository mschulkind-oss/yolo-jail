package mcpproxy

import (
	"io"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// A human choosing Cancel in the broker is answered upstream as action "cancel" and the prompt
// never reaches the jail stream.
func TestBrokerCancelAnswersUpstreamWithoutLeakingFrame(t *testing.T) {
	s := newSynth(t)
	h := newHarness(t, s)
	h.initialize(s)

	s.frames = []string{elicitFrame("srv-cancel-human", formSchema)}
	s.expect = 1
	call := h.post(`{"jsonrpc":"2.0","id":"call-1","method":"tools/call","params":{}}`, "sess-1")
	streamed := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(call.Body)
		call.Body.Close()
		streamed <- b
	}()

	id := recv(t, h.filed)
	if _, err := h.store.DecideElicitation(id, brokerstore.ElicitDecision{Action: brokerstore.ActionCancel, Via: brokerstore.ViaHost}); err != nil {
		t.Fatal(err)
	}
	ans := string(recv(t, s.got))
	if !strings.Contains(ans, `"id":"srv-cancel-human"`) || !strings.Contains(ans, `"action":"cancel"`) {
		t.Fatalf("upstream answer = %s", ans)
	}
	if body := string(recv(t, streamed)); strings.Contains(body, "elicitation/create") || strings.Contains(body, "srv-cancel-human") {
		t.Fatalf("cancelled elicitation leaked into the jail stream: %s", body)
	}
}
