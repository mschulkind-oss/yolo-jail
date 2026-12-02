package run

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

func TestNoteWorkspacePacksPrintsProvenanceAndVeto(t *testing.T) {
	var buf bytes.Buffer
	ev := config.WorkspacePacksResult{
		Outcomes: []config.WorkspacePackOutcome{
			{
				Name:   "guardrails",
				File:   "yolo-jail.toml",
				Status: config.WorkspacePackAdmitted,
			},
			{
				Name:   "chrome-devtools",
				File:   "yolo-jail.toml",
				Status: config.WorkspacePackVetoed,
			},
		},
	}

	(&Options{Stderr: &buf}).noteWorkspacePacks(ev)
	got := buf.String()

	for _, want := range []string{
		"pack guardrails: selected by yolo-jail.toml (the workspace)",
		"pack chrome-devtools (from yolo-jail.toml): skipped — vetoed by user-scope `workspace_packs`",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("noteWorkspacePacks output missing %q:\n%s", want, got)
		}
	}
}
