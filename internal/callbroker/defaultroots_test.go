package callbroker

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// A default-origin read-only root admits reads and refuses writes; a workspace root
// that matches the same chain stays writable.
func TestDefaultReadOnlyRootRefusesWriteButAdmitsRead(t *testing.T) {
	cells := []loopholedecl.CallBrokerCell{{Name: "list", Kind: "read"}, {Name: "update", Tables: []string{"all"}}}
	resources := []loopholedecl.CallBrokerResource{{Type: "project"}}
	defaultOnly := Classifier{Source: "fixture", Roots: []string{"team:alpha"}, DefaultReadOnlyRoots: []string{"team:public"}, Resources: resources, Cells: cells, ReadGrant: true}

	readCall := &Classification{Reads: [][]Resource{{{Type: "project", ID: "team:public"}}}, ReadDescriptors: []Read{{Cell: "list", Chain: []Resource{{Type: "project", ID: "team:public"}}}}}
	if err := defaultOnly.normalizeOperations(readCall, typedClassifierVersion, false, false); err != nil {
		t.Fatalf("default read-only root refused a read: %v", err)
	}

	writeCall := &Classification{Writes: []Write{{Cell: "update", Chain: []Resource{{Type: "project", ID: "team:public"}}, Description: "write public"}}}
	if err := defaultOnly.normalizeOperations(writeCall, typedClassifierVersion, false, false); err == nil {
		t.Fatal("write admitted on a default-only read-only root")
	}

	workspaceWrite := &Classification{Writes: []Write{{Cell: "update", Chain: []Resource{{Type: "project", ID: "team:alpha"}}, Description: "write alpha"}}}
	if err := defaultOnly.normalizeOperations(workspaceWrite, typedClassifierVersion, false, false); err != nil {
		t.Fatalf("workspace root write refused: %v", err)
	}
}
