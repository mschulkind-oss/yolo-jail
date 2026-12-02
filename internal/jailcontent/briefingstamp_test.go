package jailcontent

import (
	"strings"
	"testing"
)

func TestBriefingStampFormatParseAndVerify(t *testing.T) {
	st := BriefingStamp{
		Setup:       "podman-self",
		Confinement: "jail",
		Workspace:   "/home/alice/my project",
	}
	composed := ComposeBriefingFile(BriefingParts{
		Base:  "# YOLO Environment\n",
		Stamp: &st,
	})
	wantHeader := "<!-- yolo-briefing: setup=podman-self confinement=jail workspace=/home/alice/my project -->"
	if !strings.HasPrefix(composed, wantHeader+"\n") {
		t.Fatalf("composed briefing does not start with expected stamp:\n%s", composed)
	}
	got, ok := ParseBriefingStamp(composed)
	if !ok {
		t.Fatal("ParseBriefingStamp returned false")
	}
	if got != st {
		t.Fatalf("ParseBriefingStamp = %+v, want %+v", got, st)
	}
	if err := VerifyBriefingStamp(composed, st); err != nil {
		t.Fatalf("VerifyBriefingStamp(matching) failed: %v", err)
	}
	// Mismatched confinement/setup is refused loudly.
	wrong := BriefingStamp{Setup: "host-self", Confinement: "host", Workspace: st.Workspace}
	if err := VerifyBriefingStamp(composed, wrong); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("VerifyBriefingStamp(mismatched) = %v, want mismatch error", err)
	}
	// Missing stamp is refused loudly.
	if err := VerifyBriefingStamp("# plain markdown\n", st); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("VerifyBriefingStamp(missing) = %v, want missing error", err)
	}
}
