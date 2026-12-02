package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestExposesAndToSlotParityAndReaders(t *testing.T) {
	tmp := t.TempDir()
	piRoot := filepath.Join(tmp, "pi")
	extRoot := filepath.Join(tmp, "ext")
	if err := os.MkdirAll(filepath.Join(extRoot, "my-ext"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(piRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extRoot, "my-ext", "index.ts"), []byte("// ext\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	piPack := &packload.Pack{
		Name: "pi",
		Root: piRoot,
		Decl: &packdecl.Manifest{
			Agent:            "pi",
			MCPSignInFormats: []string{"claude-plugin"},
			Exposes: []packdecl.Slot{
				{Name: "briefing", Into: ".pi/agent/AGENTS.md", After: "host:.pi/agent/AGENTS.md"},
				{Name: "skills", Into: ".pi/agent/skills", ProjectDirs: []string{".pi/skills"}},
				{Name: "extensions", Into: ".pi/agent/extensions", Accepts: packdecl.AcceptsTree},
			},
		},
	}
	extPack := &packload.Pack{
		Name: "ext",
		Root: extRoot,
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindFiles, From: "my-ext", To: packdecl.SlotTargets{"pi/extensions"}},
			},
		},
	}
	set := []*packload.Pack{piPack, extPack}

	// Jail destinations.
	bDests := briefingDestinations(set)
	if len(bDests) != 1 || bDests[0].Into != ".pi/agent/AGENTS.md" || bDests[0].Agent != "pi" {
		t.Errorf("briefingDestinations = %+v", bDests)
	}
	sTargets := packSkillTargets(set)
	if len(sTargets) != 1 || sTargets[0].Dest != ".pi/agent/skills" || sTargets[0].Agent != "pi" {
		t.Errorf("packSkillTargets = %+v", sTargets)
	}

	// MCPAdviceContext sees exposes skills slot.
	user := jsonx.NewOrderedMap()
	user.Set("packs", []any{"pi"})
	advice := MCPAdviceContext(user, set, []string{"pi"})
	if len(advice.Formats) != 1 || advice.Formats[0] != "claude-plugin" {
		t.Errorf("MCPAdviceContext Formats = %v, want [claude-plugin]", advice.Formats)
	}

	// Jail vs Host files SlotLanding parity.
	jailTargets := packFilesTargets(set, nil)
	if len(jailTargets) != 1 || jailTargets[0].Dest != ".pi/agent/extensions/ext" {
		t.Fatalf("jail packFilesTargets = %+v, want Dest .pi/agent/extensions/ext", jailTargets)
	}

	home := t.TempDir()
	resolved, _ := packload.ResolveDestinations(set)
	for _, p := range resolved {
		if _, err := entrypoint.RenderHostFiles(p, home, entrypoint.HostFilesRequest{
			Manifest: &hostskills.Manifest{},
		}, false); err != nil {
			t.Fatal(err)
		}
	}
	hostFile := filepath.Join(home, ".pi", "agent", "extensions", "ext", "index.ts")
	if _, err := os.Stat(hostFile); err != nil {
		t.Errorf("host RenderHostFiles did not write %s: %v", hostFile, err)
	}
}

func TestStagePacksEnforcesFourWayToSeverity(t *testing.T) {
	// Arm 4: fatal incompatible accepts.
	o := twoLocalPacks(t,
		"pi", `{"agent":"pi","exposes":[{"name":"extensions","into":".pi/agent/extensions","accepts":"tree"}]}`,
		"bad", `{"contributes":[{"kind":"briefing","from":"b.md","to":"pi/extensions"}]}`)
	if _, _, _, err := o.stagePacks("yolo-test-sc-d6-fatal"); err == nil {
		t.Fatal("stagePacks accepted briefing sent to tree slot; want fatal error")
	} else if !strings.Contains(err.Error(), "pi/extensions") || !strings.Contains(err.Error(), `"tree"`) {
		t.Errorf("stagePacks error = %q, want slot and accepts", err.Error())
	}

	// Arm 3: non-fatal missing slot on known agent.
	o2 := twoLocalPacks(t,
		"pi", `{"agent":"pi","exposes":[{"name":"briefing","into":".pi/agent/AGENTS.md"}]}`,
		"missing", `{"contributes":[{"kind":"files","from":"themes","to":"pi/themes"}]}`)
	stderr := &strings.Builder{}
	o2.Stderr = stderr
	if _, _, _, err := o2.stagePacks("yolo-test-sc-d6-missing"); err != nil {
		t.Fatalf("stagePacks failed on non-fatal missing slot: %v", err)
	}
	if !strings.Contains(stderr.String(), "pi/themes") || !strings.Contains(stderr.String(), "briefing") {
		t.Errorf("stderr = %q, want missing slot warning naming pi/themes and exposed slot briefing", stderr.String())
	}
}
