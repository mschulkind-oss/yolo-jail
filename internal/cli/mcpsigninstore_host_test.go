package cli

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
)

// The host composition hands its derive callers the user's mcp_sign_in_store (MA-D19): "agent" by
// default and "file" when the user config sets it.
func TestHostInputsCarryTheUserMCPSignInStore(t *testing.T) {
	for _, tc := range []struct{ cfg, want string }{
		{`{}`, "agent"},
		{`{"mcp_sign_in_store": "file"}`, "file"},
	} {
		home := hostComputedHome(t, tc.cfg)
		c, err := composeHostInputs(config.UserScopeConfigOrEmpty(), selectConfiguredHostPacks().packs, home)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.inputs.Vars[entrypoint.MCPSignInStoreWireEnv]; got != tc.want {
			t.Errorf("user config %s: %s = %q, want %q", tc.cfg, entrypoint.MCPSignInStoreWireEnv, got, tc.want)
		}
	}
}
