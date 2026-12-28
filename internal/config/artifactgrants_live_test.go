package config

import (
	"testing"
)

// TestArtifactRevocationRestoresRefusal pins that removing the host-only record makes LiveArtifactGrant
// fail closed again, so a revoked private artifact is refused at the next use.
func TestArtifactRevocationRestoresRefusal(t *testing.T) {
	ws := mcpServerUserConfig(t, "[allow.artifacts]\non_request = [\"sys\"]\n")
	writeWorkspaceRequest(t, ws, "[requests]\nartifacts = [\"sys\"]\n")
	if err := WriteApprovedArtifacts(ws, []string{"sys"}); err != nil {
		t.Fatal(err)
	}
	granted, err := LiveArtifactGrant(ws, "sys")
	if err != nil || !granted {
		t.Fatalf("approved artifact: granted=%v err=%v, want granted", granted, err)
	}
	if err := WriteApprovedArtifacts(ws, nil); err != nil {
		t.Fatal(err)
	}
	granted, err = LiveArtifactGrant(ws, "sys")
	if err != nil {
		t.Fatal(err)
	}
	if granted {
		t.Fatal("revoked artifact still granted; revocation must restore the refusal")
	}
}

// TestArtifactKeyRefusesControlCharacters pins that an artifact key with an ASCII control character,
// or an empty key, is refused by the request reader rather than becoming a grant.
func TestArtifactKeyRefusesControlCharacters(t *testing.T) {
	for _, bad := range []string{`["a\u0001b"]`, `["a\u007fb"]`, `[""]`} {
		ws := decode(t, `{"requests": {"artifacts": `+bad+`}}`)
		if _, err := ReadArtifactRequests(ws); err == nil {
			t.Fatalf("requests.artifacts %s accepted", bad)
		}
	}
}
