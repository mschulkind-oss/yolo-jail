package hostskills

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

func TestPrintSourcedSkillApplyCompactVsVerbose(t *testing.T) {
	fsys := fstest.MapFS{
		"skills/alpha/SKILL.md":   &fstest.MapFile{Data: []byte("---\nname: alpha\n---\n")},
		"skills/beta/SKILL.md":    &fstest.MapFile{Data: []byte("---\nname: beta\n---\n")},
		"skills/gamma/SKILL.md":   &fstest.MapFile{Data: []byte("---\nname: gamma\n---\n")},
		"skills/delta/SKILL.md":   &fstest.MapFile{Data: []byte("---\nname: delta\n---\n")},
		"skills/epsilon/SKILL.md": &fstest.MapFile{Data: []byte("---\nname: epsilon\n---\n")},
	}
	base, problems, err := packload.ReadSkillsProjectionSource(fsys, "/fixture/root", "org/corpus")
	if err != nil || len(problems) != 0 {
		t.Fatalf("ReadSkillsProjectionSource: err=%v problems=%v", err, problems)
	}
	projected, err := packload.ProjectSkills(base, fsys, packload.SkillProjectionSpec{
		Selection: packsrc.SkillSelection{
			Dir:     "skills",
			Exclude: []string{"epsilon"},
		},
		Origin:         "~/.config/yolo-jail/config.toml",
		ImportIdentity: "org/corpus",
		Source:         "git+https://example.invalid/org/corpus?ref=main",
		Commit:         "e435a22deadbeef1234567890abcdef1234567890",
	})
	if err != nil {
		t.Fatalf("ProjectSkills: %v", err)
	}
	// Populate payload plans so verbose mode exercises payload deployment lines too.
	var rowPlans []packsrc.SkillRowPlan
	for i, c := range projected.Decl.Contributes {
		if !c.IsSourcedSkill() {
			continue
		}
		rowPlans = append(rowPlans, packsrc.SkillRowPlan{
			Request: packsrc.SkillRequest{
				Label:   fmt.Sprintf("pack %s import %q skills[%d]", projected.Name, projected.Projection.ImportIdentity, i),
				Source:  c.Source,
				License: c.License,
			},
			Path:        "skills/" + c.As,
			MarkerState: "present",
			Executables: 1,
			LicenseNote: "fixture license",
		})
	}
	plan := &packsrc.SkillPayloadPlan{
		Files:       5,
		Executables: 1,
		Entries:     []packsrc.SkillEntry{{Path: "skills/alpha/SKILL.md", Size: 120}},
		Omissions:   []packsrc.SkillOmission{{Path: "hooks/run", Reason: "unselected hook"}},
		Rows:        rowPlans,
	}
	addr, err := packsrc.Parse(projected.Decl.Contributes[0].Source)
	if err != nil {
		t.Fatalf("packsrc.Parse: %v", err)
	}
	results := []packsrc.SkillPayloadResult{{
		Repo:    addr.Repo,
		Ref:     addr.Ref,
		Commit:  projected.Projection.Commit,
		State:   packsrc.SkillReady,
		Payload: "/tmp/payload",
		Plan:    plan,
	}}
	packload.BindSelectedSkillPayloads([]*packload.Pack{projected}, results)

	var compactBuf bytes.Buffer
	PrintSourcedSkillApply(richtext.Printer{W: &compactBuf}, []*packload.Pack{projected}, false)
	compact := compactBuf.String()
	lines := strings.Split(strings.TrimSpace(compact), "\n")
	if len(lines) != 1 {
		t.Fatalf("compact output has %d lines, want 1:\n%s", len(lines), compact)
	}
	for _, want := range []string{
		"scoped pack org/corpus @ e435a22",
		"4 of 5 (alpha, beta, delta, +1 more)",
		"repository readable as data",
		"1 executable",
	} {
		if !strings.Contains(compact, want) {
			t.Fatalf("compact output missing %q:\n%s", want, compact)
		}
	}
	for _, forbidden := range []string{
		projected.Projection.Digest,
		"candidates:",
		"excluded:",
		"origin:",
		"payload deployment",
		"whole repository readable as supporting data",
		"delivers registration",
		"marker name rewritten",
	} {
		if strings.Contains(compact, forbidden) {
			t.Fatalf("compact output leaked verbose detail %q:\n%s", forbidden, compact)
		}
	}

	var verboseBuf bytes.Buffer
	PrintSourcedSkillApply(richtext.Printer{W: &verboseBuf}, []*packload.Pack{projected}, true)
	verbose := verboseBuf.String()
	for _, want := range []string{
		"projection " + projected.Projection.Digest,
		"candidates:",
		"excluded:",
		"origin:",
		"payload deployment",
		"delivers registration",
	} {
		if !strings.Contains(verbose, want) {
			t.Fatalf("verbose output missing %q:\n%s", want, verbose)
		}
	}

	// Explicit projection printer remains full-detail for inspection/pack commands.
	var explicitBuf bytes.Buffer
	PrintSourcedSkillProjection(richtext.Printer{W: &explicitBuf}, []*packload.Pack{projected})
	if explicitBuf.String() != verbose {
		t.Fatalf("PrintSourcedSkillProjection drifted from verbose apply output:\ngot:\n%s\nwant:\n%s", explicitBuf.String(), verbose)
	}
}

func TestPrintSourcedSkillApplyCompactWithheldAndUnready(t *testing.T) {
	p := &packload.Pack{
		Name:                  "legacy/pack",
		SourcedSkillsWithheld: "filtered by legacy only",
		Decl: &packdecl.Manifest{
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindSkills, Source: "git+https://example.invalid/a/b//skills/one?ref=main", As: "one"},
			},
		},
	}
	var buf bytes.Buffer
	PrintSourcedSkillApply(richtext.Printer{W: &buf}, []*packload.Pack{p}, false)
	out := buf.String()
	if strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("expected 1 line, got:\n%s", out)
	}
	if !strings.Contains(out, "skills from legacy/pack: 0 of 0 (none); 1 withheld") {
		t.Fatalf("unexpected withheld summary:\n%s", out)
	}
}
