package run

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/ioprio"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// TestUnchangedEntryWithASourcedSkillMatchesTheStagingGate goes through refreshJailBriefings, the
// production call, with a sourced registration row in the pack sources. The row's payload is built
// in memory and never read (no Git): the gate hashes its link text, so a second entry with nothing
// changed must keep the record the first one wrote, and therefore write no staged skill file.
func TestUnchangedEntryWithASourcedSkillMatchesTheStagingGate(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	pinLauncherInJail(t, false)
	emptyLoopholeDirs(t)
	ws := t.TempDir()
	o := goldenOptions(ws, home)
	o.Stdout, o.Stderr = discardBuf(), discardBuf()
	_, packs, proses, err := o.stagePacks("yolo-ws-gate0001")
	if err != nil {
		t.Fatalf("stagePacks: %v", err)
	}

	// The payload root does not exist here, as a Podman launch's /ctx/packs path does not exist on
	// the host: a gate that opened the target would find no tree and never match.
	payload := filepath.Join(t.TempDir(), "absent", "payload")
	row := &packload.SourcedSkill{
		By:          packdecl.Contribution{Source: "github.com/acme/skills/reg@v1", As: "reg"},
		Outcome:     packsrc.SkillPayloadResult{State: packsrc.SkillReady},
		PayloadRoot: payload,
		Plan: &packsrc.SkillRowPlan{Kind: "files", MarkerState: "present", Path: ".",
			Marker: []byte("---\ndescription: reg\n---\n"), Entries: []string{"refs"}},
	}
	jailcontent.SetPackSkillDirs(append(jailcontent.PackSkillDirs(),
		jailcontent.PackSkillSource{Pack: "acme", Registration: row}))

	cfg, _ := persistenceFixture(t, "")
	o.ensureDurableDir("podman", cfg)
	refresh := func() string {
		t.Helper()
		staging, err := o.refreshJailBriefings("yolo-ws-gate0001", cfg, "podman",
			stagedPacks{packs: packs, briefings: proses}, ioprio.Normal)
		if err != nil {
			t.Fatalf("refreshJailBriefings: %v", err)
		}
		return staging
	}
	staging := refresh()
	record := filepath.Join(staging, ".staging-gate.json")
	first, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("the first entry wrote no staging record: %v", err)
	}
	refresh()
	second, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("the second entry removed the staging record: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("an unchanged entry with a sourced skill rebuilt the staged tree")
	}
}
