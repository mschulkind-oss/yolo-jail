package callbrokerinput

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
)

// PublishDelivered takes a /2 or /3 input on a scope file whose broker has not started, and
// refuses a version it does not know. Each case has its own scope file: a second publication to
// one file is refused whatever its version, which would hide a missing version check.
func TestPublishDeliveredAcceptsBothLaunchVersionsAndRefusesAnyOther(t *testing.T) {
	for _, tc := range []struct {
		version string
		publish bool
	}{
		{"yolo.call-broker-launch/2", true},
		{SnapshotLaunchVersion, true},
		{"yolo.call-broker-launch/1", false},
		{"yolo.call-broker-launch/9", false},
		{"", false},
	} {
		t.Run(tc.version, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			path, err := brokerscope.Write(brokerscope.File{Source: "tasks", LaunchID: "1234567890abcdef", Workspace: t.TempDir(), PID: os.Getpid(),
				Container: "private", Form: brokerscope.FormCallRoot, Repos: []string{"alpha"}, CallInput: filepath.Join(t.TempDir(), "input.json")})
			if err != nil {
				t.Fatal(err)
			}
			scope, err := brokerscope.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			hash := strings.Repeat("b", 64)
			data, err := json.Marshal(Launch{Version: tc.version, Source: "tasks", ScopeFile: path, DeclarationHash: hash})
			if err != nil {
				t.Fatal(err)
			}
			asks := brokerscope.DeliveredAsks{Requests: json.RawMessage(`{"source":true}`), Scopes: json.RawMessage(`{}`), PackRead: json.RawMessage(`null`), Model: "scoped/1"}
			err = PublishDelivered(path, data, asks)
			if !tc.publish {
				if err == nil {
					t.Fatal("an unknown launch version was published")
				}
				if _, err := os.Lstat(brokerscope.DeliveredBaselinePath(scope)); !os.IsNotExist(err) {
					t.Fatalf("a refused version left a delivered baseline: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := brokerscope.ReadDelivered(scope, hash, InputDigest(data))
			if err != nil || string(got.Asks.Requests) != `{"source":true}` {
				t.Fatalf("published asks: %s, %v", got.Asks.Requests, err)
			}
		})
	}
}
