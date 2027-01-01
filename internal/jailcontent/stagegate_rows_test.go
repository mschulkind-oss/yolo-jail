package jailcontent

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/pluginpack"
)

// gateEnv is one launch's inputs, built on disk and in memory (no Git): a pack source with a link
// behind it, a wrapped plugin with a sign-in format, a sourced registration, a tool snapshot and
// the destinations. Each row of the gate's input table is one mutation of it.
type gateEnv struct {
	root    string
	sources []PackSkillSource
	targets []SkillTarget
	tools   *ToolSkillsInput
	legacy  bool
	// linked is the file a pack source's link reads through; payload is the registration's payload
	// root, which does not exist on this machine, as on a Podman launch: the gate must not open it.
	linked, plugin, payload string
	toolBody                string
	ws                      *WorkspaceSkills
}

func newGateEnv(t *testing.T) *gateEnv {
	t.Helper()
	f := newWSFixture(t)
	root := f.ws
	e := &gateEnv{root: root, toolBody: "# deploy"}

	// A pack source: one skill whose reference file is a link to a file outside the source.
	src := filepath.Join(root, "pack-src")
	must(t, os.MkdirAll(filepath.Join(src, "my-skill"), 0o755))
	must(t, os.WriteFile(filepath.Join(src, "my-skill", "SKILL.md"), []byte("host skill"), 0o644))
	e.linked = filepath.Join(root, "outside.md")
	must(t, os.WriteFile(e.linked, []byte("linked v1"), 0o644))
	must(t, os.Symlink(e.linked, filepath.Join(src, "my-skill", "ref.md")))

	// A wrapped plugin: a tree with one file, and its sign-in format bound to its root.
	e.plugin = filepath.Join(root, "plugin")
	must(t, os.MkdirAll(e.plugin, 0o755))
	must(t, os.WriteFile(filepath.Join(e.plugin, "README.md"), []byte("plugin v1"), 0o644))

	// A workspace skill, read from the workspace's skills directory.
	must(t, os.MkdirAll(filepath.Join(root, "wsskills", "ws-skill"), 0o755))
	must(t, os.WriteFile(filepath.Join(root, "wsskills", "ws-skill", "SKILL.md"),
		[]byte("---\ndescription: ws\n---\nbody v1"), 0o644))

	// A sourced registration: its payload root is absent; the row's entries are linked into it.
	e.payload = filepath.Join(root, "absent", "payload")

	e.sources = []PackSkillSource{{
		Dir: src, Pack: "p", Plugins: []*pluginpack.Plugin{{Dir: e.plugin}},
		SignInFormats: map[string]string{e.plugin: "oauth"},
	}, {
		Pack: "p", Registration: e.registration(nil),
	}}
	e.ws = &WorkspaceSkills{Root: root, Dirs: []string{"wsskills"}}
	e.tools = &ToolSkillsInput{Workspace: root, Token: toolToken, Tools: []string{"packslip:x"}}
	e.writeTool(t)
	e.targets = []SkillTarget{{Staging: SkillStagingName("claude"), Dest: ".claude/skills", Agent: "claude"}}
	return e
}

// registration is the sourced row for the payload. marker overrides the SKILL.md bytes.
func (e *gateEnv) registration(marker []byte) *packload.SourcedSkill {
	if marker == nil {
		marker = []byte("---\ndescription: reg\n---\n")
	}
	return e.registrationRow("reg", marker)
}

// registrationAs is the row under another delivered name.
func (e *gateEnv) registrationAs(name string) *packload.SourcedSkill {
	return e.registrationRow(name, []byte("---\ndescription: reg\n---\n"))
}

// registrationWithheld is a row the policy withheld: it has no plan and only a notice.
func (e *gateEnv) registrationWithheld(reason string) *packload.SourcedSkill {
	r := e.registration(nil)
	r.Withheld = reason
	r.Plan = nil
	return r
}

func (e *gateEnv) registrationRow(name string, marker []byte) *packload.SourcedSkill {
	return &packload.SourcedSkill{
		By:          packdecl.Contribution{Source: "github.com/acme/skills/reg@v1", As: name},
		Outcome:     packsrc.SkillPayloadResult{State: packsrc.SkillReady},
		PayloadRoot: e.payload,
		Plan: &packsrc.SkillRowPlan{Kind: "files", MarkerState: "present", Path: ".",
			Marker: marker, Entries: []string{"refs"}},
	}
}

func (e *gateEnv) writeTool(t *testing.T) {
	t.Helper()
	writeToolSnapshot(t, e.root, toolToken, map[string]string{"packslip:x/deploy": e.toolBody},
		[][2]string{{"packslip:x", "deploy"}})
}

// stage runs one composition the way a launch does and returns the staging dir.
func (e *gateEnv) stage(t *testing.T) string {
	t.Helper()
	SetPackSkillDirs(e.sources)
	SetPackSkillTargets(e.targets)
	t.Cleanup(func() { SetPackSkillDirs(nil); SetPackSkillTargets(nil) })
	var staging string
	var err error
	if e.legacy {
		staging, _, err = PrepareSkillsWithLegacyMechanicsAndToolSkills("gate-rows", e.ws, e.tools)
	} else {
		staging, _, err = PrepareSkillsWithToolSkills("gate-rows", e.ws, nil, e.tools)
	}
	must(t, err)
	return staging
}

// TestStagingGateInputRows is the table the design asks for: a base entry matches, and changing
// exactly one input row rebuilds on the next entry. Each case starts from a fresh environment.
func TestStagingGateInputRows(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, e *gateEnv)
	}{
		{"mode: legacy mechanics preserved", func(t *testing.T, e *gateEnv) { e.legacy = true }},
		{"destination: Dest", func(t *testing.T, e *gateEnv) { e.targets[0].Dest = ".other/skills" }},
		{"destination: ProjectDirs", func(t *testing.T, e *gateEnv) { e.targets[0].ProjectDirs = []string{"sub"} }},
		{"destination: Reserved", func(t *testing.T, e *gateEnv) { e.targets[0].Reserved = []string{"other"} }},
		{"workspace skill: same-size edit", func(t *testing.T, e *gateEnv) {
			must(t, os.WriteFile(filepath.Join(e.root, "wsskills", "ws-skill", "SKILL.md"),
				[]byte("---\ndescription: ws\n---\nbody v2"), 0o644))
		}},
		{"plain field: layer Description", func(t *testing.T, e *gateEnv) { e.sources[0].Description = "changed" }},
		{"pack source: link target edited, same size", func(t *testing.T, e *gateEnv) {
			must(t, os.WriteFile(e.linked, []byte("linked v2"), 0o644))
		}},
		{"plugin: a file in its tree", func(t *testing.T, e *gateEnv) {
			must(t, os.WriteFile(filepath.Join(e.plugin, "README.md"), []byte("plugin v2"), 0o644))
		}},
		{"plugin: its sign-in format", func(t *testing.T, e *gateEnv) {
			e.sources[0].SignInFormats = map[string]string{e.plugin: "paste"}
		}},
		{"registration: marker bytes", func(t *testing.T, e *gateEnv) {
			e.sources[1].Registration = e.registration([]byte("---\ndescription: changed\n---\n"))
		}},
		{"registration: its link target", func(t *testing.T, e *gateEnv) {
			e.payload = filepath.Join(e.root, "absent", "moved")
			e.sources[1].Registration = e.registration(nil)
		}},
		{"registration: its license bytes", func(t *testing.T, e *gateEnv) {
			r := e.registration(nil)
			r.Plan.LicenseName, r.Plan.License = "LICENSE", []byte("MIT v1")
			e.sources[1].Registration = r
		}},
		{"registration: its withheld reason", func(t *testing.T, e *gateEnv) {
			e.sources[1].Registration = e.registrationWithheld("not allowed")
		}},
		{"registration: its delivered name", func(t *testing.T, e *gateEnv) {
			e.sources[1].Registration = e.registrationAs("reg2")
		}},
		{"tool-skills: a new snapshot body", func(t *testing.T, e *gateEnv) {
			e.toolBody = "# deploy v2"
			e.writeTool(t)
		}},
		{"tool-skills: the layer goes away", func(t *testing.T, e *gateEnv) { e.tools = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newGateEnv(t)
			staging := e.stage(t)
			base := recordBytes(t, staging)
			e.stage(t)
			if !bytes.Equal(base, recordBytes(t, staging)) {
				t.Fatal("the base entry did not match itself; the row cases below prove nothing")
			}
			tc.mutate(t, e)
			e.stage(t)
			if bytes.Equal(base, recordBytes(t, staging)) {
				t.Fatal("a changed input did not rebuild: the record is unchanged")
			}
		})
	}
}

// recordBytes is the staging record as the last composition left it. A rebuild rewrites it with
// the new digest, so the bytes change; a match leaves them as they are. (Compare bytes, not file
// identity: a rebuild can reuse the inode the removed record freed.)
func recordBytes(t *testing.T, staging string) []byte {
	t.Helper()
	b, err := os.ReadFile(stagingRecordFile(staging))
	if err != nil {
		t.Fatalf("no staging record: %v", err)
	}
	return b
}

// TestAnUnreadyRowWithAReservedNameMatchesTheGate: a row whose delivered name the destination
// reserves stages nothing and needs no plan, so an unchanged entry with it still matches, though
// the row is not ready (the composer skips its readiness check for a reserved name too).
func TestAnUnreadyRowWithAReservedNameMatchesTheGate(t *testing.T) {
	e := newGateEnv(t)
	row := e.registration(nil)
	row.Outcome = packsrc.SkillPayloadResult{State: packsrc.SkillRefused}
	row.Plan = nil
	e.sources[1].Registration = row
	e.targets[0].Reserved = []string{"reg"}
	staging := e.stage(t)
	base := recordBytes(t, staging)
	e.stage(t)
	if !bytes.Equal(base, recordBytes(t, staging)) {
		t.Fatal("an unchanged entry with a reserved, unready row rebuilt")
	}
}
