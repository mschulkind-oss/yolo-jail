package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// An ungranted call broker publishes no endpoint (no approved scope, so no daemon), and the launch
// must name its standing in YOLO_LOOPHOLE_NO_GRANT_<SLUG> so the forwarder can say why. A call broker
// holding a granted kind starts its daemon and publishes nothing here.
func TestUngrantedCallBrokerPublishesItsStandingAsNoGrantRefusal(t *testing.T) {
	manifest := `{"name":"aws-broker","transport":"loopback-tls","access":"read S3","call_broker":{"source":"aws-broker","front":"cli","program":"aws","classifier":["yolo","internal","call-broker-classify","aws"],"scope":{"roots":"declared"},"resource":[{"type":"project"}],"cell":[{"name":"update","tables":["working_set"],"default":{"working_set":false}}]},"grants":[{"kind":"read","text":"read S3","requestable_by_default":true}]}`
	module := filepath.Join(t.TempDir(), "aws-broker")
	if err := os.MkdirAll(module, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "manifest.jsonc"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	loopholes.SetPackModules([]loopholes.PackModule{{Dir: module, Pack: "aws", HostExecApproved: true}})
	t.Cleanup(func() { loopholes.SetPackModules(nil) })

	cfg := jsonx.NewOrderedMap()
	requestable := map[string]map[string]config.LoopholeGrantStanding{
		"aws-broker": {"read": {Standing: config.LoopholeGrantRequestable}},
	}
	o := &Options{approvedLoopholeGrants: requestable}
	env := o.loopholeNoGrantEnv("podman", cfg)
	raw, ok := env[paths.LoopholeNoGrantEnv("aws-broker")]
	if !ok {
		t.Fatalf("ungranted call broker published no no-grant refusal: %v", env)
	}
	parsed := loopholegrant.ParseEnvRefusal(raw, loopholegrant.Refusal{Client: "aws-broker"})
	if parsed.Standing != loopholegrant.Requestable || parsed.Pack != "aws" || parsed.Kind != "read" {
		t.Fatalf("refusal = %+v, want requestable read for pack aws", parsed)
	}

	granted := map[string]map[string]config.LoopholeGrantStanding{
		"aws-broker": {"read": {Standing: config.LoopholeGrantGranted}},
	}
	o = &Options{approvedLoopholeGrants: granted}
	if env := o.loopholeNoGrantEnv("podman", cfg); len(env) != 0 {
		t.Fatalf("granted call broker published a no-grant refusal: %v", env)
	}
}
