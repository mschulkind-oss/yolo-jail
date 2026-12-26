package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// A user-scope `mcp_sign_in_store = "file"` is read back as "file" (MA-D19), and the store
// read from the user config is what host and macos-user launches hand their derive callers.
func TestMCPSignInStoreReadsTheUserValueFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	userConfigWith(t, home, `{"mcp_sign_in_store": "file"}`)
	if got := MCPSignInStore(); got != MCPSignInStoreFile {
		t.Fatalf("MCPSignInStore with user mcp_sign_in_store file = %q, want file", got)
	}
	if got := MCPSignInStoreFrom(decode(t, `{"mcp_sign_in_store": "file"}`)); got != MCPSignInStoreFile {
		t.Fatalf("MCPSignInStoreFrom file = %q, want file", got)
	}
}

// Anything other than "agent" or "file" is refused by validation, and a non-string value reads as
// the default rather than as "file".
func TestMCPSignInStoreRefusesAnUnknownValue(t *testing.T) {
	ws := t.TempDir()
	errs, _ := ValidateConfig(decode(t, `{"mcp_sign_in_store": "keychain"}`), ws, nil)
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, `config.mcp_sign_in_store: must be "agent" or "file"`) {
		t.Errorf("ValidateConfig errors = %q, want the value refused with the two allowed words", joined)
	}
	if got := MCPSignInStoreFrom(decode(t, `{"mcp_sign_in_store": true}`)); got != MCPSignInStoreAgent {
		t.Fatalf("MCPSignInStoreFrom non-string = %q, want agent", got)
	}
}
