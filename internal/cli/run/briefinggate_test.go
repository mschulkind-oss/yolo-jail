package run

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// gateLaunch is one workspace's briefing refresh through the production refreshJailBriefings,
// the way the sizeline test drives it: the official packs, staged, then composed.
type gateLaunch struct {
	t         *testing.T
	o         *Options
	cname     string
	cfg       *jsonx.OrderedMap
	workspace string
	home      string
	staging   string
	packs     []*packload.Pack
}

func newGateLaunch(t *testing.T) *gateLaunch {
	t.Helper()
	home, workspace := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)
	pinLauncherInJail(t, false)
	o := goldenOptions(workspace, home)
	o.Stdout, o.Stderr = discardBuf(), discardBuf()
	cname := "yolo-ws-abcd1234"
	agentsPath := filepath.Join(paths.AgentsDir(), cname)
	wsState := filepath.Join(workspace, ".yolo", "home")
	if err := os.MkdirAll(agentsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsState, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := newConfig("agents", []any{"claude"}, "security", newConfig("blocked_tools", []any{}))
	packs := claudePackFixture(t)
	in := &assembleInput{
		cfg: cfg, rt: "podman", cname: cname, packs: packs,
		agentsPath: agentsPath, wsState: wsState,
		miseStore: "/mise-store", yoloVersion: "test", mountTargets: map[string]struct{}{},
	}
	o.assembleRunCmd(in)
	if in.assemblyErr != nil {
		t.Fatalf("assembleRunCmd: %v", in.assemblyErr)
	}
	return &gateLaunch{t: t, o: o, cname: cname, cfg: cfg, workspace: workspace,
		home: home, packs: packs}
}

// refresh runs one entry and returns the claude destination's staged bytes.
func (g *gateLaunch) refresh() string {
	g.t.Helper()
	raw, _ := g.refreshAt()
	return raw
}

// refreshAt is refresh, and also returns the staged file's path for tests that damage it.
func (g *gateLaunch) refreshAt() (string, string) {
	g.t.Helper()
	staging, err := g.o.refreshJailBriefings(g.cname, g.cfg, "podman",
		stagedPacks{packs: g.packs}, appliedIOPriority("podman", g.o.IsMacOS, cfgMap(g.cfg, "resources")))
	if err != nil {
		g.t.Fatalf("refreshJailBriefings: %v", err)
	}
	g.staging = staging
	path := filepath.Join(staging, briefingStagingName(".claude/CLAUDE.md"))
	raw, err := os.ReadFile(path)
	if err != nil {
		g.t.Fatalf("the claude briefing was not staged: %v", err)
	}
	return string(raw), path
}

// countCompositions swaps the composer for one that counts, and returns the counter.
func countCompositions(t *testing.T) *int {
	t.Helper()
	n := 0
	prev := composeBriefingFileSeam
	composeBriefingFileSeam = func(p jailcontent.BriefingParts) string {
		n++
		return prev(p)
	}
	t.Cleanup(func() { composeBriefingFileSeam = prev })
	return &n
}

func TestBriefingGateSkipsComposingAnUnchangedDestination(t *testing.T) {
	g := newGateLaunch(t)
	n := countCompositions(t)
	first := g.refresh()
	if *n == 0 {
		t.Fatal("the first entry composed no briefing")
	}
	if _, err := os.Stat(filepath.Join(g.staging, briefingGateName)); err != nil {
		t.Fatalf("the first entry wrote no briefing record: %v", err)
	}
	*n = 0
	second := g.refresh()
	if *n != 0 {
		t.Errorf("an unchanged entry composed %d briefings; want none", *n)
	}
	if second != first {
		t.Error("the reused briefing differs from the composed one")
	}
}

func TestBriefingGateRecomposesWhenTheHostBriefingChanges(t *testing.T) {
	g := newGateLaunch(t)
	g.refresh()
	hostFile := filepath.Join(g.home, ".claude", "CLAUDE.md")
	if err := os.MkdirAll(filepath.Dir(hostFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostFile, []byte("# my changed rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	n := countCompositions(t)
	got := g.refresh()
	if *n == 0 {
		t.Error("a changed host briefing was reused, not recomposed")
	}
	if !strings.Contains(got, "# my changed rules") {
		t.Errorf("the changed host briefing is not in the staged file:\n%s", got)
	}
}

func TestBriefingGateRecomposesWhenTheHandoffChanges(t *testing.T) {
	g := newGateLaunch(t)
	g.refresh()
	stateDir := paths.WorkspaceStateDir(g.workspace)
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const task = "finish the gate tests"
	if err := os.WriteFile(filepath.Join(stateDir, handoffPointer), []byte(task), 0o644); err != nil {
		t.Fatal(err)
	}
	n := countCompositions(t)
	got := g.refresh()
	if *n == 0 {
		t.Error("a changed handoff was reused, not recomposed")
	}
	if !strings.Contains(got, task) {
		t.Errorf("the handoff is not in the staged briefing:\n%s", got)
	}
}

func TestBriefingGateRecomposesADamagedStagedBriefing(t *testing.T) {
	g := newGateLaunch(t)
	want, staged := g.refreshAt()
	damaged := bytes.Repeat([]byte("x"), len(want))
	if err := os.WriteFile(staged, damaged, 0o644); err != nil {
		t.Fatal(err)
	}
	n := countCompositions(t)
	got := g.refresh()
	if *n == 0 {
		t.Error("a damaged staged briefing was reused, not recomposed")
	}
	if got != want {
		t.Error("the damaged briefing was not restored to the composed bytes")
	}
}

// gateDest is the destination the digest tests key on; the digest must not depend on anything else.
var gateDest = briefingDest{Into: ".claude/CLAUDE.md", Agent: "claude", After: "host:.claude/CLAUDE.md"}

// perturbValue sets v to a non-zero value of its type, recursing into exported fields, so a test
// can show a digest reacts to it.
func perturbValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.Ptr:
		p := reflect.New(v.Type().Elem())
		perturbValue(p.Elem())
		v.Set(p)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		perturbValue(s.Index(0))
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k := reflect.New(v.Type().Key()).Elem()
		perturbValue(k)
		e := reflect.New(v.Type().Elem()).Elem()
		perturbValue(e)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Interface:
		v.Set(reflect.ValueOf("x"))
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				perturbValue(v.Field(i))
			}
		}
	}
}

// TestBriefingGateDigestCoversEveryInputField walks every field of BriefingInput and of
// BriefingParts, and shows that each one, set alone, changes the digest, except Base, whose
// input the gate digests as the BriefingInput instead. It also fails on any unexported field the
// JSON encoding would silently drop, anywhere reachable from BriefingInput, so a new field cannot
// leave the gate blind to it. The json:"-" fields are among the ones it perturbs.
func TestBriefingGateDigestCoversEveryInputField(t *testing.T) {
	rootIn := reflect.TypeOf(jailcontent.BriefingInput{})
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type, string)
	walk = func(tt reflect.Type, at string) {
		switch tt.Kind() {
		case reflect.Ptr, reflect.Slice, reflect.Map:
			walk(tt.Elem(), at)
		case reflect.Struct:
			if seen[tt] || tt.PkgPath() == "time" {
				return
			}
			seen[tt] = true
			for i := 0; i < tt.NumField(); i++ {
				f := tt.Field(i)
				if !f.IsExported() {
					t.Errorf("%s.%s is unexported: the gate's JSON digest cannot see it", at, f.Name)
					continue
				}
				walk(f.Type, at+"."+f.Name)
			}
		}
	}
	walk(rootIn, "BriefingInput")

	base, ok := briefingGateDigest(jailcontent.BriefingInput{}, jailcontent.BriefingParts{}, gateDest, "/staged/b")
	if !ok {
		t.Fatal("the zero input has no digest; the gate would never match")
	}
	for i := 0; i < rootIn.NumField(); i++ {
		name := rootIn.Field(i).Name
		in := jailcontent.BriefingInput{}
		perturbValue(reflect.ValueOf(&in).Elem().Field(i))
		got, ok := briefingGateDigest(in, jailcontent.BriefingParts{}, gateDest, "/staged/b")
		if !ok || got == base {
			t.Errorf("BriefingInput.%s does not change the gate digest", name)
		}
	}

	partsType := reflect.TypeOf(jailcontent.BriefingParts{})
	for i := 0; i < partsType.NumField(); i++ {
		name := partsType.Field(i).Name
		parts := jailcontent.BriefingParts{}
		perturbValue(reflect.ValueOf(&parts).Elem().Field(i))
		got, ok := briefingGateDigest(jailcontent.BriefingInput{}, parts, gateDest, "/staged/b")
		if name == "Base" {
			if !ok || got != base {
				t.Error("BriefingParts.Base changed the gate digest; its input is digested as the BriefingInput")
			}
			continue
		}
		if !ok || got == base {
			t.Errorf("BriefingParts.%s does not change the gate digest", name)
		}
	}

	// The two json:"-" fields the JSON encoding cannot see are named here on purpose.
	for _, name := range []string{"InlineTopics", "MechanicsSkillPath"} {
		if _, ok := rootIn.FieldByName(name); !ok {
			t.Fatalf("BriefingInput has no %s", name)
		}
	}
}
