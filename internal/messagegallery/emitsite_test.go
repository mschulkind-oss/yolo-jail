package messagegallery

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestResolveEmitSiteMappingAndEdgeCases(t *testing.T) {
	tmp := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = resolved
	}
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte("module "+ModulePath+"\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	srcDir := filepath.Join(tmp, "internal", "sample")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	srcFile := filepath.Join(srcDir, "emit.go")
	src := `package sample

import (
	"fmt"
	"io"
)

type prompter struct{ w io.Writer }

func (p *prompter) Report() {
	fmt.Fprintln(p.w, "first")
	fn := func() {
		io.WriteString(p.w, "in closure")
	}
	fn()
	fmt.Fprintf(
		p.w,
		"multiline %s\n",
		"arg",
	)
	fmt.Fprintln(p.w, "a"); fmt.Fprintln(p.w, "b")
	helperPrint(p.w)
}

func helperPrint(w io.Writer) {}
`
	if err := os.WriteFile(srcFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	// Line 11: fmt.Fprintln -> #1
	ref1, err := ResolveEmitSite(tmp, srcFile, 11)
	if err != nil {
		t.Fatalf("line 11: %v", err)
	}
	if ref1.Site != "sample.(*prompter).Report#1" || ref1.CallForm != "fmt.Fprintln" || ref1.Ambiguous {
		t.Fatalf("unexpected ref1: %+v", ref1)
	}
	if ref1.File != "internal/sample/emit.go" {
		t.Fatalf("unexpected rel file: %q", ref1.File)
	}

	// Line 13: closure folds into enclosing top-level declaration -> #2 (A14)
	ref2, err := ResolveEmitSite(tmp, srcFile, 13)
	if err != nil {
		t.Fatalf("line 13: %v", err)
	}
	if ref2.Site != "sample.(*prompter).Report#2" || ref2.CallForm != "io.WriteString" {
		t.Fatalf("unexpected closure ref2: %+v", ref2)
	}

	// Multiline call expression across lines 16..20 (U8) via -trimpath frame path (U9)
	trimPath := ModulePath + "/internal/sample/emit.go"
	for _, ln := range []int{16, 18, 20} {
		ref3, err := ResolveEmitSite(tmp, trimPath, ln)
		if err != nil {
			t.Fatalf("multiline line %d: %v", ln, err)
		}
		if ref3.Site != "sample.(*prompter).Report#3" || ref3.CallForm != "fmt.Fprintf" {
			t.Fatalf("line %d unexpected ref3: %+v", ln, ref3)
		}
	}

	// Line 21: two listed calls on one line -> ambiguous with both ordinals (A12)
	refAmb, err := ResolveEmitSite(tmp, srcFile, 21)
	if err != nil {
		t.Fatalf("line 21: %v", err)
	}
	if !refAmb.Ambiguous || !reflect.DeepEqual(refAmb.Candidates, []string{"sample.(*prompter).Report#4", "sample.(*prompter).Report#5"}) {
		t.Fatalf("expected ambiguous #4 and #5, got: %+v", refAmb)
	}

	// Line 22: unlisted call form -> ErrCensusMiss (A13)
	_, err = ResolveEmitSite(tmp, srcFile, 22)
	if !errors.Is(err, ErrCensusMiss) {
		t.Fatalf("expected ErrCensusMiss on line 22, got: %v", err)
	}

	// A10: inserting comments and blank lines shifts line numbers, but EmitSiteRef is unchanged.
	shiftedSrc := `package sample

import (
	"fmt"
	"io"
)

type prompter struct{ w io.Writer }

// Comment added above Report.

func (p *prompter) Report() {
	// Comment and blank lines inside Report.

	fmt.Fprintln(p.w, "first")
}
`
	if err := os.WriteFile(srcFile, []byte(shiftedSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	refShifted, err := ResolveEmitSite(tmp, srcFile, 15)
	if err != nil {
		t.Fatalf("shifted line 15: %v", err)
	}
	if !reflect.DeepEqual(refShifted, ref1) {
		t.Fatalf("expected identical EmitSiteRef after comment/blank shift:\ngot:  %+v\nwant: %+v", refShifted, ref1)
	}

	// Under -trimpath, stdlib and external module frames are relative paths without
	// ModulePath and must be classified as outside the repository.
	if rel, abs, ok := NormalizeFramePath("fmt/print.go", tmp); ok {
		t.Fatalf("stdlib -trimpath frame should be outside repo, got rel=%q abs=%q", rel, abs)
	}
}
