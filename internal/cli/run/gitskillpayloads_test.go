package run

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/testconfig"
)

func TestMaterializePacksSkipsReadOnlySkillPayloadResolution(t *testing.T) {
	user := testconfig.User(t, "packs = []\n")
	t.Setenv("HOME", user.Root)
	calls := 0
	o := &Options{
		Workspace: t.TempDir(),
		skillPayloadResolver: func([]*packload.Pack, *packsrc.Store, packsrc.SkillResolveOptions, bool) []packsrc.SkillPayloadResult {
			calls++
			return nil
		},
	}
	root, _, _, _, err := o.materializePacks("yolo-test-materialize-skills", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { discardPackTree("yolo-test-materialize-skills", root) })
	if calls != 0 {
		t.Fatalf("materialization performed %d read-only skill payload resolutions, want 0", calls)
	}
}

func TestPrepareFreshSkillPayloadsRecordsSpans(t *testing.T) {
	user := testconfig.User(t, `packs = [{ pack = "local/corpus", skills = { only = ["*"] } }]`+"\n")
	t.Setenv("HOME", user.Root)
	t.Setenv("YOLO_VERSION", "")
	source := filepath.Join(filepath.Dir(user.Path), "packs/corpus")
	file := filepath.Join(source, "skills", "with-marker/SKILL.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("chosen\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var report bytes.Buffer
	starts := map[string]bool{}
	ends := map[string]bool{}
	o := &Options{
		Workspace: t.TempDir(),
		Stderr:    &report,
		Stdout:    &report,
		Perf: perf.New(time.Now, func(ev perf.Event) {
			switch ev.Kind {
			case perf.KindStart:
				starts[ev.Name] = true
			case perf.KindEnd:
				ends[ev.Name] = true
			}
		}),
	}
	const cname = "yolo-test-skills-spans"
	root, packs, briefings, err := o.stagePacks(cname)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { discardPackTree(cname, root) })
	staged := stagedPacks{root: root, packs: packs, briefings: briefings}
	if !o.prepareFreshSkillPayloads(cname, "podman", staged) {
		t.Fatal(report.String())
	}
	for _, name := range []string{
		"launch.prepare_fresh_skills",
		"launch.prepare_fresh_skills.resolve",
		"launch.prepare_fresh_skills.stage",
		"launch.prepare_fresh_skills.write_record",
	} {
		if !starts[name] || !ends[name] {
			t.Errorf("span %s missing start(%v) or end(%v)", name, starts[name], ends[name])
		}
	}
}
