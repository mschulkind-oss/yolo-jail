package packdecl

import (
	"reflect"
	"strings"
	"testing"
)

// repoFilesManifest is a manifest holding one `files` entry whose from is the given spelling.
func repoFilesManifest(from string) string {
	return "name = \"demo\"\ndescription = \"demo\"\n\n[[files]]\nfrom = \"" + from + "\"\ninto = \".pi/agent/demo\"\n"
}

func TestRepoSourceFilesEntryAcceptsDoubleSlashSpelling(t *testing.T) {
	m, probs := DecodeTOML([]byte(repoFilesManifest("//shared/rules")))
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
	c := m.Contributes[0]
	want := SourceSpec{Root: SourceRootRepo, Path: "shared/rules"}
	if got := c.SourceSpec(); got != want {
		t.Fatalf("SourceSpec() = %+v, want %+v", got, want)
	}
	if got := c.SourceSpec().StagedRelPath(); got != ".yolo-repo-sources/shared/rules" {
		t.Errorf("StagedRelPath() = %q, want .yolo-repo-sources/shared/rules", got)
	}
}

func TestRepoSourcePackRelativeSpellingUnchanged(t *testing.T) {
	m, probs := DecodeTOML([]byte(repoFilesManifest("files/rules")))
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %v", probs)
	}
	got := m.Contributes[0].SourceSpec()
	if got.Root != SourceRootPack || got.Path != "files/rules" || got.StagedRelPath() != "files/rules" {
		t.Errorf("pack-relative SourceSpec() = %+v staged %q, want pack root files/rules", got, got.StagedRelPath())
	}
}

func TestRepoSourceRefusals(t *testing.T) {
	cases := []struct {
		name, from, wantSubstr string
	}{
		{"dotdot", "//tools/../secret", "\"..\""},
		{"colon", "//tools/a:b", "\":\""},
		{"dot-git", "//.git/config", "\".git\""},
		{"staged-dir", "//.yolo-repo-sources/x", ".yolo-repo-sources"},
		{"whole-repo-files", "//.", "whole repository"},
		{"no-path", "//", "names no repository path"},
		{"unclean", "//tools//demo", "clean repository-relative"},
		{"dot-yolo", "//.yolo", "\".yolo\""},
		{"dot-yolo-state", "//.yolo/state", "\".yolo\""},
		{"node-modules", "//node_modules", "\"node_modules\""},
		{"nested-node-modules", "//a/node_modules/b", "\"node_modules\""},
		{"nested-dot-yolo", "//a/.yolo/b", "\".yolo\""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, probs := DecodeTOML([]byte(repoFilesManifest(tc.from)))
			if !problemsMention(probs, tc.wantSubstr) {
				t.Fatalf("from %q: problems %v, want one containing %q", tc.from, probs, tc.wantSubstr)
			}
		})
	}
}

func TestRepoSourceRefusedOnNonReadingKind(t *testing.T) {
	toml := "name = \"demo\"\ndescription = \"demo\"\n\n[[skills]]\nfrom = \"//skills/demo\"\n"
	_, probs := DecodeTOML([]byte(toml))
	if !problemsMention(probs, "taken only by a files entry or a program") {
		t.Fatalf("problems %v, want the non-reader refusal", probs)
	}
}

func TestPlanRepoSourcesSortsAndCollapsesNestedPaths(t *testing.T) {
	contributions := []Contribution{
		{Kind: KindFiles, From: "//shared/rules/deep"},
		{Kind: KindFiles, From: "//shared/rules"},
		{Kind: KindFiles, From: "files/local"},
		{Kind: KindFiles, From: "//tools/demo"},
		{Kind: KindFiles, From: "//shared/rules"},
	}
	got := PlanRepoSources(contributions)
	want := []string{"shared/rules", "tools/demo"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PlanRepoSources() = %v, want %v", got, want)
	}
}

func TestPlanRepoSourcesIgnoresPackRelativeAndDestinations(t *testing.T) {
	contributions := []Contribution{
		{Kind: KindFiles, From: "files/local"},
		{Kind: KindFiles, Agent: "pi", From: "//not/read"},
	}
	if got := PlanRepoSources(contributions); len(got) != 0 {
		t.Fatalf("PlanRepoSources() = %v, want none", got)
	}
}

func problemsMention(problems []string, sub string) bool {
	for _, p := range problems {
		if strings.Contains(p, sub) {
			return true
		}
	}
	return false
}
