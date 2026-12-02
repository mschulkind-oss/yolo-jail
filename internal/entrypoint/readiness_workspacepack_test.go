package entrypoint

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestReadinessNamesWorkspaceFileAndVetoCommand(t *testing.T) {
	e := &Env{Home: t.TempDir()}
	var chrome *packload.Pack
	for _, p := range packload.Embedded() {
		if p.Name == "chrome-devtools" {
			cp := *p
			cp.WorkspaceFile = "yolo-jail.toml"
			chrome = &cp
			break
		}
	}
	if chrome == nil {
		t.Fatal("shipped pack chrome-devtools not found")
	}

	progs := selectedReadyPrograms(e, []*packload.Pack{chrome}, "", "linux", "amd64")
	if len(progs) != 1 {
		t.Fatalf("selectedReadyPrograms = %+v, want 1", progs)
	}
	for _, want := range []string{
		"program chrome-devtools-mcp",
		"pack chrome-devtools",
		"selected by yolo-jail.toml",
		"yolo config set workspace_packs.chrome-devtools false --user",
	} {
		if !strings.Contains(progs[0].Who, want) {
			t.Errorf("Who = %q, missing %q", progs[0].Who, want)
		}
	}
}
