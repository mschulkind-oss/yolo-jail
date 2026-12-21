package loopholedecl

import (
	"strings"
	"testing"
)

// TestCallBrokerHTTPAuthServiceBinding pins GS-D4: source "auth_service" needs only a service
// name, never env_from_host or credential_paths, and a malformed service name is refused.
func TestCallBrokerHTTPAuthServiceBinding(t *testing.T) {
	const bare = `"source":"local-tasks","http":{"origin":"https://fixture.example","credential":{"source":"auth_service","key":"google-drive","header":"Authorization","prefix":"Bearer "},"request_headers":["Content-Type"]}`
	valid := strings.Replace(callBrokerFixture, `"source":"local-tasks"`, bare, 1)
	valid = strings.Replace(valid, `"credential_paths":["~/.config/tasks"], "env_from_host":["TASKS_TOKEN"],`, ``, 1)
	if _, err := callBrokerManifest(valid); err != nil {
		t.Fatalf("auth_service binding without env_from_host or credential_paths must load: %v", err)
	}
	for _, key := range []string{"Google Drive", "-leading", "_leading", "UPPER", "a/b", strings.Repeat("a", 65)} {
		bad := strings.Replace(valid, `"key":"google-drive"`, `"key":"`+key+`"`, 1)
		if _, err := callBrokerManifest(bad); err == nil || !strings.Contains(err.Error(), "GS-D4") {
			t.Fatalf("malformed auth_service key %q: err %v; want GS-D4 refusal", key, err)
		}
	}
}
