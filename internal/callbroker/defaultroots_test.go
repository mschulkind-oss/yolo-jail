package callbroker

import (
	"path/filepath"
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

// TestShippedAWSRootPatternsPassValidateChainEndToEnd: every root form packs/aws admits offline
// must also pass the real Classifier.validateChain on the chain the AWS classifier emits for it,
// and a trailing-slash EC2 root must fail validateChain once the classifier emits the canonical
// ec2://<fence> terminal, which the offline grammar also refuses.
func TestShippedAWSRootPatternsPassValidateChainEndToEnd(t *testing.T) {
	declaration, err := loopholedecl.LoadDir(filepath.Join("..", "..", "packs", "aws", "loopholes", "aws-broker"))
	if err != nil {
		t.Fatal(err)
	}
	scope := declaration.CallBroker.Scope
	newClassifier := func(roots ...string) Classifier {
		return Classifier{Source: "aws", Roots: roots, Resources: declaration.CallBroker.Resources, Cells: declaration.CallBroker.Cells}
	}
	for _, tc := range []struct {
		name, root string
		chain      []Resource
	}{
		{"s3-bucket-without-slash", "s3://bkt", []Resource{{Type: "object", ID: "s3://bkt/team/report"}, {Type: "location", ID: "s3://bkt"}}},
		{"s3-bucket-with-slash", "s3://bkt/", []Resource{{Type: "object", ID: "s3://bkt/team/report"}, {Type: "location", ID: "s3://bkt/"}}},
		{"s3-prefix", "s3://bkt/team/", []Resource{{Type: "prefix", ID: "s3://bkt/team/"}, {Type: "location", ID: "s3://bkt/team/"}}},
		{"ce-host-login", "ce://host-login", []Resource{{Type: "cost_query", ID: "ce://host-login/get-tags"}, {Type: "location", ID: "ce://host-login"}}},
		{"ec2-fence", "ec2://dev-fence", []Resource{{Type: "ec2_instance", ID: "ec2://dev-fence/i-0123"}, {Type: "location", ID: "ec2://dev-fence"}}},
		{"cloudwatch-host-login", "cloudwatch://host-login", []Resource{{Type: "cloudwatch_query", ID: "cloudwatch://host-login/GetMetricData"}, {Type: "location", ID: "cloudwatch://host-login"}}},
		{"cloudwatch-namespace", "cloudwatch://AWS/Bedrock", []Resource{{Type: "cloudwatch_query", ID: "cloudwatch://AWS/Bedrock/GetMetricData"}, {Type: "location", ID: "cloudwatch://AWS/Bedrock"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !scope.AdmitsRootCandidate(tc.root) {
				t.Fatalf("offline AdmitsRootCandidate(%q) = false, want true", tc.root)
			}
			if err := newClassifier(tc.root).validateChain(tc.chain); err != nil {
				t.Fatalf("validateChain(%+v) under root %q: %v", tc.chain, tc.root, err)
			}
		})
	}
	t.Run("ec2-trailing-slash-root-refused", func(t *testing.T) {
		const root = "ec2://dev-fence/"
		if scope.AdmitsRootCandidate(root) {
			t.Fatalf("offline AdmitsRootCandidate(%q) = true, want false", root)
		}
		// The classifier emits the canonical terminal ec2://dev-fence (no trailing slash).
		chain := []Resource{{Type: "ec2_instance", ID: "ec2://dev-fence/i-0123"}, {Type: "location", ID: "ec2://dev-fence"}}
		if err := newClassifier(root).validateChain(chain); err == nil {
			t.Fatalf("validateChain accepted terminal ec2://dev-fence under approved root %q; byte-equality must refuse it", root)
		}
	})
}
