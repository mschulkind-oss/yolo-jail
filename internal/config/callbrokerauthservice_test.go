package config

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// authServiceBrokerResolver selects one call broker whose HTTP credential is an auth_service.
func authServiceBrokerResolver() callBrokerFenceResolver {
	return callBrokerFenceResolver{"drive-broker": {Name: "drive-broker", CallBroker: &loopholedecl.CallBroker{
		Source: "drive", Front: "http", Program: "drive", Executor: "{program:drive-exec}",
		Scope: loopholedecl.CallBrokerScope{Roots: "declared"},
		HTTP: &loopholedecl.CallBrokerHTTP{Origin: "https://drive.example", Credential: loopholedecl.CallBrokerHTTPCredential{
			Source: "auth_service", Key: "google-drive", Header: "Authorization", Prefix: "Bearer "}},
	}}}
}

// TestCallBrokerAuthServiceCredentialNeedsRegistration pins the c2 cross-check: a selected
// auth_service binding is refused in ValidateConfig when the user scope lacks [auth_services.<key>],
// and loads once it is registered. Disclosure names the service, never a token.
func TestCallBrokerAuthServiceCredentialNeedsRegistration(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no [auth_services.*] registrations in the user scope
	t.Setenv("XDG_CONFIG_HOME", "")
	ws := t.TempDir()
	errs, _ := ValidateConfig(decode(t, "{}"), ws, authServiceBrokerResolver())
	if len(containing(errs, "config.auth_services.google-drive")) == 0 {
		t.Fatalf("unregistered auth_service credential was not refused; errs=%v", errs)
	}
	if hits := containing(errs, "yolo config set auth_services.google-drive.type oauth2 --user"); len(hits) == 0 {
		t.Fatalf("refusal names no next step: %v", errs)
	}

	ws = authServiceUserConfig(t, "google-drive")
	errs, _ = ValidateConfig(decode(t, "{}"), ws, authServiceBrokerResolver())
	if hits := containing(errs, "config.auth_services.google-drive"); len(hits) != 0 {
		t.Fatalf("registered auth_service credential still refused: %v", hits)
	}

	disclosure := strings.Join(CallBrokerDisclosure(authServiceBrokerResolver()["drive-broker"].CallBroker), "\n")
	if !strings.Contains(disclosure, "credential_source=auth_service credential_key=google-drive") {
		t.Fatalf("disclosure does not name the auth_service credential:\n%s", disclosure)
	}
}
