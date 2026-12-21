package loopholedecl_test

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
)

// TestAuthServiceNameMirrorsMcpauth pins loopholedecl's service-name check to the owner in mcpauth.
func TestAuthServiceNameMirrorsMcpauth(t *testing.T) {
	for _, name := range []string{"google-drive", "a", "0x", "a_b-c", "Bad", "-x", "_x", "a b", "", "a.b"} {
		if got, want := loopholedecl.ValidAuthServiceName(name), mcpauth.ServiceNamePattern.MatchString(name); got != want {
			t.Fatalf("name %q: loopholedecl=%v mcpauth=%v", name, got, want)
		}
	}
	long := make([]byte, 65)
	for i := range long {
		long[i] = 'a'
	}
	if loopholedecl.ValidAuthServiceName(string(long)) || mcpauth.ServiceNamePattern.MatchString(string(long)) {
		t.Fatal("65-character name must be refused by both")
	}
}
