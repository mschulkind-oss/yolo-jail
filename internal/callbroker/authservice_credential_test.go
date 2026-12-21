package callbroker

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

const testServiceToken = "tok-SECRET-VALUE-123"

func authServiceSpec() loopholedecl.CallBrokerHTTPCredential {
	return loopholedecl.CallBrokerHTTPCredential{Source: loopholedecl.CallBrokerHTTPCredentialAuthService,
		Key: "google-drive", Header: "Authorization", Prefix: "Bearer "}
}

// TestAuthServiceCredentialIsDefaultOff pins GS-D5: with no frozen grant the provider is never
// consulted, and the refusal names the grant commands and the approval record.
func TestAuthServiceCredentialIsDefaultOff(t *testing.T) {
	called := false
	h := &CLIHandler{input: callbrokerinput.Launch{AuthServiceApprovalPath: "/state/x.auth-services.json"},
		serviceToken: func(context.Context, string) (string, error) { called = true; return testServiceToken, nil }}
	_, err := h.loadCredential(context.Background(), authServiceSpec(), nil)
	if err == nil || called {
		t.Fatalf("ungranted auth_service loaded: err=%v providerCalled=%v", err, called)
	}
	for _, want := range []string{"yolo request auth_services google-drive", "yolo allow auth_services on_request google-drive", "/state/x.auth-services.json"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal lacks next step %q: %v", want, err)
		}
	}
}

// stubLiveAuthServiceGrant replaces the live re-resolution for the test and restores it after.
func stubLiveAuthServiceGrant(t *testing.T, err error) {
	t.Helper()
	orig := liveAuthServiceGrant
	liveAuthServiceGrant = func(string, string) error { return err }
	t.Cleanup(func() { liveAuthServiceGrant = orig })
}

// TestAuthServiceCredentialRevokedLiveRefusesBeforeProvider pins c1: a grant frozen at launch
// is not enough; a live revocation refuses the next request before any token is fetched.
func TestAuthServiceCredentialRevokedLiveRefusesBeforeProvider(t *testing.T) {
	stubLiveAuthServiceGrant(t, errors.New("auth_service \"google-drive\" is not granted to this workspace now"))
	called := false
	h := &CLIHandler{input: callbrokerinput.Launch{GrantedAuthServices: []string{"google-drive"}},
		serviceToken: func(context.Context, string) (string, error) { called = true; return testServiceToken, nil }}
	_, err := h.loadCredential(context.Background(), authServiceSpec(), nil)
	if err == nil || called || strings.Contains(err.Error(), testServiceToken) {
		t.Fatalf("revoked auth_service loaded: err=%v providerCalled=%v", err, called)
	}
}

// TestAuthServiceCredentialInjectsTokenWithoutLeak pins c4: a granted service yields its token to
// the caller only, and a provider failure never echoes token material.
func TestAuthServiceCredentialInjectsTokenWithoutLeak(t *testing.T) {
	stubLiveAuthServiceGrant(t, nil)
	h := &CLIHandler{input: callbrokerinput.Launch{GrantedAuthServices: []string{"google-drive"}},
		serviceToken: func(context.Context, string) (string, error) { return testServiceToken, nil }}
	got, err := h.loadCredential(context.Background(), authServiceSpec(), nil)
	if err != nil || got != testServiceToken {
		t.Fatalf("granted auth_service: got %q err %v", got, err)
	}

	h.serviceToken = func(context.Context, string) (string, error) {
		return "", errors.New("refresh failed with body " + testServiceToken)
	}
	_, err = h.loadCredential(context.Background(), authServiceSpec(), nil)
	if err == nil || strings.Contains(err.Error(), testServiceToken) {
		t.Fatalf("provider failure must not echo token material: %v", err)
	}

	h.serviceToken = func(context.Context, string) (string, error) { return "bad\x07token", nil }
	if _, err := h.loadCredential(context.Background(), authServiceSpec(), nil); err == nil {
		t.Fatal("control-character token was sent")
	}
}

// TestAuthServiceCredentialWithoutProviderRefuses pins that a binding is refused, not sent
// unauthenticated, when the daemon was started without a host token source.
func TestAuthServiceCredentialWithoutProviderRefuses(t *testing.T) {
	stubLiveAuthServiceGrant(t, nil)
	h := &CLIHandler{input: callbrokerinput.Launch{GrantedAuthServices: []string{"google-drive"}}}
	if _, err := h.loadCredential(context.Background(), authServiceSpec(), nil); err == nil {
		t.Fatal("auth_service with no provider was sent")
	}
}
