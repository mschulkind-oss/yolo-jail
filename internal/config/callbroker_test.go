package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func callBrokerCellFixture(t *testing.T) *loopholedecl.CallBroker {
	t.Helper()
	body := `{"name":"tasks","transport":"loopback-tls","call_broker":{"source":"local-tasks","front":"cli","program":"tasks","classifier":["{program:classifier}"],"scope":{"roots":"declared"},"resource":[{"type":"project"}],"cell":[{"name":"rerun_workflows","tables":["working_set","all"],"default":{"working_set":true}}]}}`
	m, err := loopholedecl.Decode([]byte(body), "/packs/tasks/loopholes/tasks")
	if err != nil {
		t.Fatal(err)
	}
	return m.CallBroker
}
func testConfigMap(t *testing.T, raw string) *jsonx.OrderedMap {
	t.Helper()
	m, err := jsonx.Decode([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	o, ok := m.(*jsonx.OrderedMap)
	if !ok {
		t.Fatalf("config=%T", m)
	}
	return o
}

func TestValidateConfigRefusesCallBrokerRequestForUndeclaredTableCell(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, WorkspaceConfigName), []byte(`{"requests":{"local-tasks":{"all":{"rerun_workflows":true}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	pack := selectedCallBrokerFixturePack(t, t.TempDir(), "", []string{"working_set"})
	resolver := explicitPackLoopholeResolver{packs: []*packload.Pack{pack}}
	errs, _ := ValidateConfig(decode(t, `{"requests":{"local-tasks":{"all":{"rerun_workflows":true}}}}`), workspace, resolver)
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "does not accept rerun_workflows under all") {
		t.Fatalf("request to undeclared table/cell pair was not refused: %v", errs)
	}

	emptyUnknownTable := decode(t, `{"requests":{"local-tasks":{"not_a_table":{}}}}`)
	errs, _ = ValidateConfig(emptyUnknownTable, workspace, resolver)
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "does not accept this setting here") {
		t.Fatalf("empty request table not declared by the call-broker was not refused: %v", errs)
	}

	emptyDeclaredTable := decode(t, `{"requests":{"local-tasks":{"working_set":{}}}}`)
	errs, _ = ValidateConfig(emptyDeclaredTable, workspace, resolver)
	if strings.Contains(strings.Join(errs, "\n"), "does not accept this setting here") {
		t.Fatalf("empty declared request table was refused: %v", errs)
	}
}

func TestCallBrokerConfigDefersOnlyTheMissingPreStageRootIdentity(t *testing.T) {
	resolver := callBrokerFenceResolver{
		"tasks": {Name: "tasks", CallBroker: callBrokerCellFixture(t)},
	}
	broker := resolver["tasks"].CallBroker
	broker.ProgramIdentityError = "selected staged pack root is unavailable"
	broker.ProgramIdentityPending = true
	if _, problems := callBrokerInfoBySource(resolver); len(problems) != 0 {
		t.Fatalf("the pre-stage-only missing root should be deferred to staged launch validation: %v", problems)
	}
	broker.ProgramIdentityPending = false
	if _, problems := callBrokerInfoBySource(resolver); len(problems) != 1 || !strings.Contains(problems[0], "program identity") {
		t.Fatalf("a non-pending program identity error must remain fatal: %v", problems)
	}
}

func TestDeclaredCellsRespectCeilingAndInvariant(t *testing.T) {
	decl := callBrokerCellFixture(t)
	user := testConfigMap(t, `{"allow":{"local-tasks":{"always":[]}}}`)
	ws := testConfigMap(t, `{"requests":{"local-tasks":{"working_set":{"rerun_workflows":true}}}}`)
	var errs, warns []string
	validateCallBrokerCells("local-tasks", decl, user, ws, &errs, &warns)
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "your config does not allow this request") {
		t.Fatalf("ceiling warnings=%v", warns)
	}

	ws = testConfigMap(t, `{"requests":{"local-tasks":{"working_set":{"rerun_workflows":false},"all":{"rerun_workflows":true}}}}`)
	errs, warns = nil, nil
	validateCallBrokerCells("local-tasks", decl, user, ws, &errs, &warns)
	if len(errs) != 1 || !strings.Contains(errs[0], "working_set at least as permissive") {
		t.Fatalf("invariant errors=%v", errs)
	}

	ws = testConfigMap(t, `{"requests":{"local-tasks":{"working_set":{"unknown_cell":true}}}}`)
	errs, warns = nil, nil
	validateCallBrokerCells("local-tasks", decl, user, ws, &errs, &warns)
	if len(errs) != 1 || !strings.Contains(errs[0], "has no setting named unknown_cell") {
		t.Fatalf("unknown-cell errors=%v", errs)
	}
}

// A `<table>.<cell>` ceiling token is skipped by the grant reader, so the call-broker reader
// must name one that matches no declared table/cell pair instead of ignoring a typo.
func TestUndeclaredCallBrokerCeilingTokenIsNamed(t *testing.T) {
	decl := callBrokerCellFixture(t)
	ws := testConfigMap(t, `{}`)
	user := testConfigMap(t, `{"allow":{"local-tasks":{"on_request":["all.rerun_workflow","working_set.rerun_workflows"]}}}`)
	var errs, warns []string
	validateCallBrokerCells("local-tasks", decl, user, ws, &errs, &warns)
	if len(errs) != 0 || len(warns) != 1 || !strings.Contains(warns[0], "all.rerun_workflow is not a setting local-tasks declares") {
		t.Fatalf("errs=%v warns=%v", errs, warns)
	}
}

func TestAWSDirectReplacementRejectsOldDeclaredSource(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YOLO_VERSION", "")
	workspace := t.TempDir()
	selected, err := ResolvePack(EmbeddedPackEntry("aws"), ResolvePackSpec{})
	if err != nil {
		t.Fatal(err)
	}
	resolver := explicitPackLoopholeResolver{packs: []*packload.Pack{selected.Pack}}
	for _, raw := range []string{
		`{"packs":["aws"],"brokered":{"aws-s3":{"roots":["s3://bkt"]}}}`,
	} {
		errs, _ := ValidateConfig(decode(t, raw), workspace, resolver)
		if len(errs) == 0 {
			t.Fatalf("retired identity was accepted: %s", raw)
		}
	}
	if _, err := ResolvePack(EmbeddedPackEntry("aws-s3"), ResolvePackSpec{}); err == nil {
		t.Fatal("retired pack resolved")
	}
	errs, _ := ValidateConfig(decode(t, `{"packs":["aws"],"brokered":{"aws":{"roots":["s3://bkt","ce://host-login"]}}}`), workspace, resolver)
	if len(errs) != 0 {
		t.Fatalf("new declared roots: %v", errs)
	}
}

// TestCallBrokerDisclosureNamesTheJoinResource pins that a pinned creation resource is shown
// to the approver, and an unpinned join shows none.
func TestCallBrokerDisclosureNamesTheJoinResource(t *testing.T) {
	b := callBrokerCellFixture(t)
	b.Joins = []loopholedecl.CallBrokerJoin{{Cell: "rerun_workflows", Resource: "project"}, {Cell: "rerun_workflows"}}
	joined := strings.Join(CallBrokerDisclosure(b), "\n")
	if !strings.Contains(joined, "joins working set: cell=rerun_workflows resource=project\n") {
		t.Fatalf("disclosure: %s", joined)
	}
	if strings.Count(joined, "resource=project") != 1 {
		t.Fatalf("unpinned join disclosed a resource: %s", joined)
	}
}

// Requesting working_set.<cell> and all.<cell> both, with neither allowed, advises only the
// all.<cell> line: allowing all covers working_set (GW-D44). Requesting working_set alone still
// advises working_set.
func TestUnallowedWorkingSetIsNotAdvisedBesideAllForTheSameCell(t *testing.T) {
	decl := callBrokerCellFixture(t)
	user := testConfigMap(t, `{"allow":{"local-tasks":{"always":[]}}}`)

	both := testConfigMap(t, `{"requests":{"local-tasks":{"working_set":{"rerun_workflows":true},"all":{"rerun_workflows":true}}}}`)
	var errs, warns []string
	validateCallBrokerCells("local-tasks", decl, user, both, &errs, &warns)
	if len(errs) != 0 || len(warns) != 1 || !strings.Contains(warns[0], "all.rerun_workflows") || strings.Contains(warns[0], "working_set.rerun_workflows") {
		t.Fatalf("both requested: errs=%v warns=%v, want one warning naming only all.rerun_workflows", errs, warns)
	}

	alone := testConfigMap(t, `{"requests":{"local-tasks":{"working_set":{"rerun_workflows":true}}}}`)
	errs, warns = nil, nil
	validateCallBrokerCells("local-tasks", decl, user, alone, &errs, &warns)
	if len(errs) != 0 || len(warns) != 1 || !strings.Contains(warns[0], "working_set.rerun_workflows") {
		t.Fatalf("working_set alone: errs=%v warns=%v, want one warning naming working_set.rerun_workflows", errs, warns)
	}
}
