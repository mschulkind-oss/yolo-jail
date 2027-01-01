package entrypoint

import (
	"os"
	"testing"
)

// A boot with no old copy of a RetireIfMatchesRender surface composes nothing extra (CBT-D13's
// look-first rule): the second, capture-free render is composed only once a candidate copy exists
// and decodes. The probe counts the compose through composeAloneHook.
func TestRetireLooksForACopyBeforeComposing(t *testing.T) {
	e, home := piMCPEnv(t)
	e.Vars["YOLO_MCP_SERVERS"] = probeMCPServers
	calls := 0
	composeAloneHook = func() { calls++ }
	t.Cleanup(func() { composeAloneHook = nil })

	bootJail(t, e, shippedPi(t))
	if calls != 0 {
		t.Fatalf("a boot with no old mcp-adapter.json composed the capture-free render %d time(s); "+
			"it must look for the copy first", calls)
	}

	// With a copy present, the compose runs and the copy still goes.
	calls = 0
	adapter := plant(t, home, piAdapterRel,
		`{"mcpServers":{"probe-mcp":{"command":"/bin/probe-mcp","args":["--stdio"]}}}`)
	bootJail(t, e, shippedPi(t))
	if calls == 0 {
		t.Fatalf("a boot with an old copy did not compose the render it compares it against")
	}
	if _, err := os.Stat(adapter); !os.IsNotExist(err) {
		t.Fatalf("the matching old copy survived the boot (stat err %v)", err)
	}
}
