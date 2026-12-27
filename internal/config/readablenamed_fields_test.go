package config

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"testing"
)

// repoFieldsReadByParser returns every literal field the named-repo parser reads from a
// `[repos.<name>]` table: each readableValue(table, "field") call in readablenamed.go, where
// `table` is the variable the parser names a repo table by. The source is the parser
// itself, so a new field read there is found here whether or not anyone updates a list.
func repoFieldsReadByParser(t *testing.T) []string {
	t.Helper()
	// go test runs a package's tests in its directory.
	file := "readablenamed.go"
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}
	seen := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		fn, ok := call.Fun.(*ast.Ident)
		if !ok || fn.Name != "readableValue" {
			return true
		}
		recv, ok := call.Args[0].(*ast.Ident)
		if !ok || recv.Name != "table" {
			return true
		}
		lit, ok := call.Args[1].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true // a loop over the table's own keys, not a named field
		}
		name, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatalf("unquote %s: %v", lit.Value, err)
		}
		seen[name] = true
		return true
	})
	var out []string
	for name := range seen {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// TestNamedRepoFieldsAreClassified fails when the parser reads a `[repos.<name>]` field that is on
// neither side of the scope-file list (NamedRepoScopeFields, namedRepoFieldsOutsideScopeFile), when a
// field is on both, or when a listed field is no longer read at all. A new field must be classified
// before the apply may fold a change to it (ZRL-D13).
func TestNamedRepoFieldsAreClassified(t *testing.T) {
	read := repoFieldsReadByParser(t)
	if len(read) == 0 {
		t.Fatal("found no repos field reads in the parser; the scan is broken")
	}
	for _, field := range read {
		inScope := slices.Contains(NamedRepoScopeFields, field)
		outside := slices.Contains(namedRepoFieldsOutsideScopeFile, field)
		if inScope == outside {
			t.Errorf("repos field %q is read by the parser and must be on exactly one side: in NamedRepoScopeFields=%v, outside=%v", field, inScope, outside)
		}
	}
	for _, field := range append(slices.Clone(NamedRepoScopeFields), namedRepoFieldsOutsideScopeFile...) {
		if !slices.Contains(read, field) {
			t.Errorf("repos field %q is listed but the parser no longer reads it; remove it from the list", field)
		}
	}
	if NamedRepoFieldInScopeFile("allow") {
		t.Error("allow must not fold: a scope file never holds the user ceiling")
	}
	if !NamedRepoFieldInScopeFile("repo") || !NamedRepoFieldInScopeFile("requests") {
		t.Error("repo and requests must fold: the scope file holds the repositories and grants they name")
	}
	if NamedRepoFieldInScopeFile("some_unknown_field") {
		t.Error("an unclassified field must stay at the restart")
	}
}
