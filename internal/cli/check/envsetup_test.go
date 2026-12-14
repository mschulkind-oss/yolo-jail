package check

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestPacksSectionResolvesSelectedSetupEnv(t *testing.T) {
	packsFixture(t, `{"packs":[]}`)
	raw, err := jsonx.Decode([]byte(`{"env":{"host":{"secrets":{"set":{"HOST_ONLY":"host-secret"}}},"container":{"secrets":{"set":{"CONTAINER_ONLY":"container-secret"}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := &reporter{w: &out}
	o := &Options{Workspace: t.TempDir(), Setup: "host-self", Getenv: func(string) string { return "" }}
	o.sectionPacks(r, raw.(*jsonx.OrderedMap))
	if !strings.Contains(out.String(), "HOST_ONLY: withheld") || strings.Contains(out.String(), "CONTAINER_ONLY") || strings.Contains(out.String(), "host-secret") {
		t.Fatalf("wrong setup diagnostics: %s", out.String())
	}
}

func TestEntrypointPreflightResolvesSelectedSetupEnv(t *testing.T) {
	packsFixture(t, `{"packs":[]}`)
	raw, err := jsonx.Decode([]byte(`{"env":{"host":{"files":["active-host.env"]},"container":{"files":["inactive-container.env"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r := &reporter{w: &out}
	o := &Options{Workspace: t.TempDir(), Setup: "host-self", Getenv: func(string) string { return "" }}
	o.runEntrypointPreflight(r, "", o.Workspace, raw.(*jsonx.OrderedMap))
	if !strings.Contains(out.String(), "active-host.env") || strings.Contains(out.String(), "inactive-container.env") {
		t.Fatalf("wrong setup file warnings: %s", out.String())
	}
}
