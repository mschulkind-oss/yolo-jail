package packload

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestResolveDestinationsWithExposesAndTo(t *testing.T) {
	tmp := t.TempDir()
	piRoot := filepath.Join(tmp, "pi")
	claudeRoot := filepath.Join(tmp, "claude")
	contentRoot := filepath.Join(tmp, "content")

	for _, dir := range []string{
		piRoot,
		claudeRoot,
		filepath.Join(contentRoot, "briefing"),
		filepath.Join(contentRoot, "skills", "my-skill"),
		filepath.Join(contentRoot, "ext-a"),
		filepath.Join(contentRoot, "ext-b"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(contentRoot, "briefing", "rules.md"), []byte("be concise\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contentRoot, "skills", "my-skill", "SKILL.md"), []byte("# skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	piPack := &Pack{
		Name: "pi",
		Root: piRoot,
		Decl: &packdecl.Manifest{
			Agent: "pi",
			Exposes: []packdecl.Slot{
				{Name: "briefing", Into: ".pi/agent/AGENTS.md"},
				{Name: "skills", Into: ".pi/agent/skills"},
				{
					Name:     "extensions",
					Into:     ".pi/agent/extensions",
					Accepts:  packdecl.AcceptsTree,
					Expects:  []string{"index.ts"},
					Register: &packdecl.FilesRegister{Surface: "pi/settings", Path: "/packages", Entry: "~/{landing}"},
				},
			},
		},
	}
	claudePack := &Pack{
		Name: "claude",
		Root: claudeRoot,
		Decl: &packdecl.Manifest{
			Agent: "claude",
			Exposes: []packdecl.Slot{
				{Name: "briefing", Into: ".claude/CLAUDE.md"},
			},
		},
	}
	contentPack := &Pack{
		Name: "content",
		Root: contentRoot,
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				// List `to`: two deliveries of one source.
				{Kind: packdecl.KindBriefing, From: "briefing/rules.md", To: packdecl.SlotTargets{"claude/briefing", "pi/briefing"}},
				// Omitted `to` on skills: broadcast to kind-named `skills` slots.
				{Kind: packdecl.KindSkills},
				// Scalar `to` on files: lands at <slot>/<pack>.
				{Kind: packdecl.KindFiles, From: "ext-a", To: packdecl.SlotTargets{"pi/extensions"}},
			},
		},
	}

	set := []*Pack{piPack, claudePack, contentPack}
	resolved, outcomes := ResolveDestinations(set)
	if len(resolved) != 3 || len(outcomes) != 3 {
		t.Fatalf("got %d resolved, %d outcomes, want 3", len(resolved), len(outcomes))
	}
	d := outcomes[2]
	if len(d.Orphaned) != 0 {
		t.Fatalf("unexpected orphaned: %+v", d.Orphaned)
	}
	var gotBriefing, gotSkills, gotFiles []string
	for _, c := range d.Inferred {
		switch c.Kind {
		case packdecl.KindBriefing:
			gotBriefing = append(gotBriefing, c.Into)
		case packdecl.KindSkills:
			gotSkills = append(gotSkills, c.Into)
		case packdecl.KindFiles:
			gotFiles = append(gotFiles, c.Into)
		}
	}
	if len(gotBriefing) != 2 || gotBriefing[0] != ".pi/agent/AGENTS.md" || gotBriefing[1] != ".claude/CLAUDE.md" {
		t.Errorf("briefing inferred = %v, want [.pi/agent/AGENTS.md .claude/CLAUDE.md]", gotBriefing)
	}
	if len(gotSkills) != 1 || gotSkills[0] != ".pi/agent/skills" {
		t.Errorf("skills inferred = %v, want [.pi/agent/skills]", gotSkills)
	}
	if len(gotFiles) != 1 || gotFiles[0] != ".pi/agent/extensions/content" {
		t.Errorf("files inferred = %v, want [.pi/agent/extensions/content]", gotFiles)
	}

	regs := Registrations(set)
	if len(regs) != 1 || regs[0].Landing != ".pi/agent/extensions/content" || regs[0].Surface != "pi/settings" {
		t.Errorf("Registrations = %+v, want landing .pi/agent/extensions/content on pi/settings", regs)
	}
	notes := ExpectsNotes([]*Pack{contentPack}, set)
	if len(notes) != 1 || !strings.Contains(notes[0].Msg, "pi/extensions") {
		t.Errorf("ExpectsNotes = %+v, want note naming pi/extensions", notes)
	}
}

func TestFootprintAndAgentClaimsWithExposesAndTo(t *testing.T) {
	p1 := &Pack{
		Name: "pack-a",
		Decl: &packdecl.Manifest{
			Agent: "pi",
			Exposes: []packdecl.Slot{
				{Name: "briefing", Into: ".pi/agent/AGENTS.md"},
				{Name: "extensions", Into: ".pi/agent/extensions", Accepts: packdecl.AcceptsTree},
			},
		},
	}
	p2 := &Pack{
		Name: "pack-b",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindFiles, From: "ext-b", To: packdecl.SlotTargets{"pi/extensions"}},
			},
		},
	}
	p3 := &Pack{
		Name: "pack-c",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindFiles, From: "ext-c", To: packdecl.SlotTargets{"pi/extensions"}},
			},
		},
	}

	if names := AgentNames([]*Pack{p1, p2}); len(names) != 1 || names[0] != "pi" {
		t.Errorf("AgentNames = %v, want [pi]", names)
	}
	if cols := Collisions([]*Pack{p1, p2, p3}); len(cols) != 0 {
		t.Errorf("Collisions = %+v, want none (to-addressed files must not collide on blank target)", cols)
	}

	fp1 := FootprintOf(p1)
	if len(fp1.Claims) != 2 {
		t.Errorf("FootprintOf(exposes) = %+v, want 2 claims", fp1.Claims)
	}
	for _, c := range fp1.Claims {
		if c.Target == "" {
			t.Errorf("FootprintOf(exposes) produced blank target: %+v", c)
		}
	}

	// Two packs claiming the same Agent must collide in AgentNameCollisions.
	pDup := &Pack{
		Name: "pack-dup",
		Decl: &packdecl.Manifest{Agent: "pi"},
	}
	if cols := AgentNameCollisions([]*Pack{p1, pDup}); len(cols) != 1 || cols[0].Target != "pi" {
		t.Errorf("AgentNameCollisions = %+v, want collision on pi", cols)
	}
}

func TestCheckSlotTargetsFourWaySeverity(t *testing.T) {
	piPack := &Pack{
		Name: "pi",
		Decl: &packdecl.Manifest{
			Agent: "pi",
			Exposes: []packdecl.Slot{
				{Name: "briefing", Into: ".pi/agent/AGENTS.md"},
				{Name: "extensions", Into: ".pi/agent/extensions", Accepts: packdecl.AcceptsTree},
			},
		},
	}
	claudeShipped := &Pack{
		Name: "claude",
		Decl: &packdecl.Manifest{
			Agent: "claude",
			Exposes: []packdecl.Slot{
				{Name: "briefing", Into: ".claude/CLAUDE.md"},
			},
		},
	}
	sender := &Pack{
		Name: "sender",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				// Arm 2: unknown <agent> (claude is not in selected).
				{Kind: packdecl.KindBriefing, From: "b1.md", To: packdecl.SlotTargets{"claude/briefing"}},
				// Arm 3: known <agent> (pi), missing <slot> (themes).
				{Kind: packdecl.KindFiles, From: "themes", To: packdecl.SlotTargets{"pi/themes"}},
				// Arm 4: known <agent> and <slot> (pi/extensions accepts tree), incompatible kind (briefing).
				{Kind: packdecl.KindBriefing, From: "b2.md", To: packdecl.SlotTargets{"pi/extensions"}},
			},
		},
	}

	selected := []*Pack{piPack, sender}
	shipped := []*Pack{piPack, claudeShipped}

	skips := AgentAudienceSkips(selected, shipped)
	if len(skips) != 1 || skips[0].Agent != "claude" || skips[0].Provider != "claude" {
		t.Fatalf("AgentAudienceSkips = %+v, want skip for claude with provider claude", skips)
	}

	diag := CheckSlotTargets(selected)
	if len(diag.MissingSlots) != 1 {
		t.Fatalf("MissingSlots = %+v, want 1", diag.MissingSlots)
	}
	if line := diag.MissingSlots[0].Line(); !strings.Contains(line, "briefing, extensions") || !strings.Contains(line, `"themes"`) {
		t.Errorf("MissingSlot.Line() = %q, want exposed slots and missing slot", line)
	}
	if len(diag.AcceptsMismatches) != 1 {
		t.Fatalf("AcceptsMismatches = %+v, want 1", diag.AcceptsMismatches)
	}
	if msg := diag.AcceptsMismatches[0].Message(); !strings.Contains(msg, "pi/extensions") || !strings.Contains(msg, `"tree"`) || !strings.Contains(msg, `"briefing"`) {
		t.Errorf("AcceptsMismatch.Message() = %q, want slot, accepts, and kind", msg)
	}
}
