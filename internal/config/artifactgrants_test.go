package config

import (
	"os"
	"path/filepath"
	"testing"
)

// privateArtifact is one declared private artifact keyed by ref.
func privateArtifact(ref string) []ArtifactConfig {
	return []ArtifactConfig{{Ref: ref, NeedsApproval: true}}
}

// writeWorkspaceRequest writes a workspace yolo-jail.toml with the given [requests] body.
func writeWorkspaceRequest(t *testing.T, ws, body string) {
	t.Helper()
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "yolo-jail.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestArtifactGrantKeyPrefersRef pins the canonical key: trimmed ref, else trimmed url.
func TestArtifactGrantKeyPrefersRef(t *testing.T) {
	if got := ArtifactGrantKey("  android/sysimg@34 ", "https://x/y"); got != "android/sysimg@34" {
		t.Fatalf("ref key = %q", got)
	}
	if got := ArtifactGrantKey("  ", " https://x/y "); got != "https://x/y" {
		t.Fatalf("url fallback key = %q", got)
	}
}

// TestArtifactDefaultOffNeedsAllow pins that a private artifact is unapproved with no ceiling.
func TestArtifactDefaultOffNeedsAllow(t *testing.T) {
	ws := mcpServerUserConfig(t, "")
	arts := privateArtifact("sys")
	if err := ResolveArtifactApprovals(ws, arts); err != nil {
		t.Fatal(err)
	}
	if arts[0].Approved {
		t.Fatal("private artifact approved with no user permit; grants must be default-off")
	}
}

// TestArtifactAlwaysGrants pins that an always ceiling approves a private artifact with no request.
func TestArtifactAlwaysGrants(t *testing.T) {
	ws := mcpServerUserConfig(t, "[allow.artifacts]\nalways = [\"sys\"]\n")
	arts := privateArtifact("sys")
	if err := ResolveArtifactApprovals(ws, arts); err != nil {
		t.Fatal(err)
	}
	if !arts[0].Approved {
		t.Fatal("always-permitted private artifact not approved")
	}
}

// TestArtifactOnRequestNeedsGateRecord pins that on_request plus a request is approved only by the
// host-only record, never by the request alone.
func TestArtifactOnRequestNeedsGateRecord(t *testing.T) {
	ws := mcpServerUserConfig(t, "[allow.artifacts]\non_request = [\"sys\"]\n")
	writeWorkspaceRequest(t, ws, "[requests]\nartifacts = [\"sys\"]\n")

	arts := privateArtifact("sys")
	if err := ResolveArtifactApprovals(ws, arts); err != nil {
		t.Fatal(err)
	}
	if arts[0].Approved {
		t.Fatal("on_request artifact approved without the host record")
	}
	if err := WriteApprovedArtifacts(ws, []string{"sys"}); err != nil {
		t.Fatal(err)
	}
	arts = privateArtifact("sys")
	if err := ResolveArtifactApprovals(ws, arts); err != nil {
		t.Fatal(err)
	}
	if !arts[0].Approved {
		t.Fatal("on_request artifact with host record not approved")
	}
}

// TestArtifactNeverWins pins that never refuses even when always also names the artifact.
func TestArtifactNeverWins(t *testing.T) {
	ws := mcpServerUserConfig(t, "[allow.artifacts]\nalways = [\"sys\"]\nnever = [\"sys\"]\n")
	arts := privateArtifact("sys")
	if err := ResolveArtifactApprovals(ws, arts); err != nil {
		t.Fatal(err)
	}
	if arts[0].Approved {
		t.Fatal("never did not win over always")
	}
}

// TestArtifactRecordFailsClosedOnVersion pins that an unsupported record version is an error and
// leaves every artifact unapproved.
func TestArtifactRecordFailsClosedOnVersion(t *testing.T) {
	ws := mcpServerUserConfig(t, "[allow.artifacts]\nalways = [\"sys\"]\n")
	path := ApprovalArtifactsPath(ws)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"version": 2, "approved": ["sys"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	arts := privateArtifact("sys")
	arts[0].Approved = true
	if err := ResolveArtifactApprovals(ws, arts); err == nil {
		t.Fatal("unsupported record version accepted")
	}
	if arts[0].Approved {
		t.Fatal("artifact stayed approved after an unreadable record")
	}
}

// TestArtifactPublicNeedsNoConfig pins that public artifacts are never judged by the grant.
func TestArtifactPublicNeedsNoConfig(t *testing.T) {
	ws := mcpServerUserConfig(t, "")
	arts := []ArtifactConfig{{Ref: "pub", NeedsApproval: false}}
	if err := ResolveArtifactApprovals(ws, arts); err != nil {
		t.Fatalf("public artifact refused: %v", err)
	}
	if arts[0].Approved {
		t.Fatal("public artifact marked Approved; only private artifacts carry the grant")
	}
}
