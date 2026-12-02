package macosuser

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestDenyDefaultProfileEmitsStaticHomebrewDeniesAfterHostSoftwareAllows(t *testing.T) {
	p := (ProfileParams{
		Workspace:   "/Users/alice/work",
		Home:        "/Users/alice/work/.yolo/home",
		HostHome:    "/Users/alice",
		StagingRoot: "/var/yolo-jail",
		SandboxTmp:  "/tmp/yolo-test",
	}).WithProductionRulings()
	sb := DenyDefaultProfile(p)

	allowIdx := strings.Index(sb, `(subpath "/opt/homebrew")`)
	if allowIdx < 0 {
		t.Fatalf("profile missing productionHostSoftware /opt/homebrew allow:\n%s", sb)
	}
	for _, want := range []string{
		"#seatbelt-test-id:homebrew-taps-deny#",
		`(subpath "/opt/homebrew/Library/Taps")`,
		`(subpath "/usr/local/Homebrew/Library/Taps")`,
		"#seatbelt-test-id:homebrew-etc-deny#",
		`(subpath "/opt/homebrew/etc/homebrew")`,
		`(subpath "/usr/local/etc/homebrew")`,
		`(subpath "/etc/homebrew")`,
		`(subpath "/private/etc/homebrew")`,
	} {
		idx := strings.Index(sb, want)
		if idx < 0 {
			t.Errorf("profile missing static Homebrew deny %q (PT-D9)", want)
			continue
		}
		if idx < allowIdx {
			t.Errorf("static Homebrew deny %q appeared before productionHostSoftware /opt/homebrew allow", want)
		}
	}
}

func TestBuildRunPlanStagesTapProgramsReadOnlyUnderStagingRoot(t *testing.T) {
	cfg := jsonx.NewOrderedMap()
	plan := BuildRunPlanWithStages(
		"/Users/alice/work",
		cfg,
		nil,
		[]string{"bash"},
		"/usr/local/bin/yolo",
		"",
		HomeOverlay{},
		HostContext{},
		jsonx.NewOrderedMap(),
		nil,
		nil,
		JailDaemons{},
		FloorStage{},
		ProgramReadinessStage{},
		PlanSession{
			ID:       "sess-tap-1",
			HostHome: "/Users/alice",
			TapPrograms: map[string]string{
				"swarf": "/Users/alice/.local/share/yolo-jail/tap-programs/blobs/deadbeef/swarf",
			},
		},
	)
	if plan.TapProgramsDir == "" {
		t.Fatal("TapProgramsDir empty when session.TapPrograms is set")
	}
	if !strings.HasPrefix(plan.TapProgramsDir, plan.StagedDir+"/") {
		t.Errorf("TapProgramsDir %q not under StagedDir %q", plan.TapProgramsDir, plan.StagedDir)
	}
	if !strings.Contains(plan.Seatbelt, `(subpath "`+plan.TapProgramsDir+`")`) {
		t.Errorf("Seatbelt profile does not grant StagedReads for TapProgramsDir %q", plan.TapProgramsDir)
	}
	if !strings.Contains(plan.EnvFileContent, paths.TapProgramDirEnv+"=") || !strings.Contains(plan.EnvFileContent, plan.TapProgramsDir) {
		t.Errorf("EnvFileContent missing %s pointing to %s:\n%s", paths.TapProgramDirEnv, plan.TapProgramsDir, plan.EnvFileContent)
	}
}
