package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// pairGrant is a valued kind whose values are `<project>:<role>` pairs, the shape fbp1 validates.
func pairGrant() GateLoophole {
	return GateLoophole{Pack: "procs", Loophole: "procs", Grants: []loopholedecl.Grant{
		{Kind: "view", Text: "see", Valued: true, ValueNoun: "project:role pairs",
			ValueFormat: "pair", RequestableByDefault: true}}}
}

// pairDecl is pairGrant as a config declaration.
func pairDecl() LoopholeGrantDeclaration {
	g := pairGrant()
	return LoopholeGrantDeclaration{Pack: g.Pack, Loophole: g.Loophole, Grants: g.Grants}
}

func pairRequests(values ...any) *jsonx.OrderedMap {
	table := jsonx.NewOrderedMap()
	table.Set("view", values)
	req := jsonx.NewOrderedMap()
	req.Set("procs", table)
	return req
}

// [requests.<pack>.<kind>] with malformed, duplicate, or same-key conflicting pairs is refused by
// the reader that feeds config check, check, and launch; the refusal names the entry and the remedy.
func TestRequestedPairsAreValidatedAtConfigResolution(t *testing.T) {
	bad := map[string][]any{
		"malformed":   {"payments"},
		"duplicate":   {"payments:writer", "payments:writer"},
		"same key":    {"payments:reader", "payments:writer"},
		"extra colon": {"a:b:c"},
	}
	for name, values := range bad {
		_, err := ResolveLoopholeGrants(LoopholeGrantInput{User: jsonx.NewOrderedMap(),
			Workspace: wsWith(pairRequests(values...)), Declarations: []LoopholeGrantDeclaration{pairDecl()}})
		if err == nil {
			t.Fatalf("%s pairs %v were accepted", name, values)
		}
		if !strings.Contains(err.Error(), "requests.procs.view") || !strings.Contains(err.Error(), "yolo request") {
			t.Fatalf("%s refusal does not name the entry and remedy: %v", name, err)
		}
	}
	// Concurrent distinct keys pass.
	if _, err := ResolveLoopholeGrants(LoopholeGrantInput{User: jsonx.NewOrderedMap(),
		Workspace: wsWith(pairRequests("payments:writer", "platform:reader")), Declarations: []LoopholeGrantDeclaration{pairDecl()}}); err != nil {
		t.Fatalf("concurrent valid pairs refused: %v", err)
	}
}

// [allow.<pack>.<kind>] is validated by the same grammar.
func TestUserSourcedPairsAreValidatedAtConfigResolution(t *testing.T) {
	user := jsonx.NewOrderedMap()
	allow := jsonx.NewOrderedMap()
	table := jsonx.NewOrderedMap()
	table.Set("view", []any{"payments:reader", "payments:writer"})
	allow.Set("procs", table)
	user.Set("allow", allow)
	_, err := ResolveLoopholeGrants(LoopholeGrantInput{User: user, Workspace: jsonx.NewOrderedMap(),
		Declarations: []LoopholeGrantDeclaration{pairDecl()}})
	if err == nil || !strings.Contains(err.Error(), "allow.procs.view") || !strings.Contains(err.Error(), "yolo config unset") {
		t.Fatalf("conflicting user-sourced pairs not refused with remedy: %v", err)
	}
}

// Concurrent valid pairs reach compareLoopholeGrants as kind=value rows; bad pairs refuse the gate.
func TestConcurrentPairsBecomeKindValueRowsAndBadPairsRefuseTheGate(t *testing.T) {
	ws := approvalWorkspace(t)
	writeGrantUserConfig(t, "[allow.procs]\non_request = [\"view\"]\n")
	write := func(body string) {
		if err := os.WriteFile(filepath.Join(ws, WorkspaceTOMLConfigName), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("[requests.procs]\nview = [\"payments:writer\", \"platform:reader\"]\n")
	read, err := ReadWorkspaceForGate(ws)
	if err != nil {
		t.Fatal(err)
	}
	check := WithLoopholeGrants(nil, ws, read, []GateLoophole{pairGrant()})
	if check != nil && check.Fatal != nil {
		t.Fatalf("concurrent valid pairs refused the gate: %v", check.Fatal)
	}
	out := compareLoopholeGrants(check, loopholeGrantRecord{})
	for _, row := range []string{"view=payments:writer", "view=platform:reader"} {
		if !containsRowFor(out.next, row) {
			t.Fatalf("missing kind=value row %q in %v", row, out.next)
		}
	}

	write("[requests.procs]\nview = [\"payments:reader\", \"payments:writer\"]\n")
	read, err = ReadWorkspaceForGate(ws)
	if err != nil {
		t.Fatal(err)
	}
	check = WithLoopholeGrants(nil, ws, read, []GateLoophole{pairGrant()})
	if check == nil || check.Fatal == nil {
		t.Fatal("same-key conflicting pairs did not refuse the gate")
	}
}

func wsWith(req *jsonx.OrderedMap) *jsonx.OrderedMap {
	ws := jsonx.NewOrderedMap()
	ws.Set("requests", req)
	return ws
}

// containsRowFor reports whether the record holds row (`kind=value`) under any pack.
func containsRowFor(rec loopholeGrantRecord, row string) bool {
	for _, rows := range rec {
		if slices.Contains(rows, row) {
			return true
		}
	}
	return false
}
