package configedit

import (
	"fmt"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
)

func TestPlanEditAddIndexedTOMLCreatesParentsOnlyInSelectedArrayTable(t *testing.T) {
	source := []byte("# keep all layers\n[[env.layers]]\n[env.layers.host.set]\nKEEP = 'first'\n[[env.layers]]\n[env.layers.host.set]\nKEEP = 'middle'\n[[env.layers]]\n[env.layers.host.set]\nKEEP = 'last'\n")
	for index := 0; index < 3; index++ {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			path := []configdoc.Step{{Key: "env"}, {Key: "layers"}, {IsIndex: true, Index: index}, {Key: "host"}, {Key: "secrets"}, {Key: "set"}, {Key: "VALUE"}}
			plan, err := PlanEdit(source, configdoc.TOML, Mutation{Action: Add, Path: path, Value: "test-value"})
			if err != nil {
				t.Fatal(err)
			}
			doc, err := configdoc.Parse(plan.Updated, configdoc.TOML)
			if err != nil {
				t.Fatal(err)
			}
			for other := 0; other < 3; other++ {
				probe := append([]configdoc.Step(nil), path...)
				probe[2].Index = other
				value, present := lookup(doc.Values, probe)
				if present != (other == index) {
					t.Fatalf("target %d changed membership in %d", index, other)
				}
				if present && value != "test-value" {
					t.Fatalf("wrong value %v", value)
				}
				keepPath := append([]configdoc.Step(nil), probe[:4]...)
				keepPath = append(keepPath, configdoc.Step{Key: "set"}, configdoc.Step{Key: "KEEP"})
				if _, present := lookup(doc.Values, keepPath); !present {
					t.Fatal("lost unrelated layer assignment")
				}
			}
		})
	}
}

func TestPlanEditAddIndexedTOMLDoesNotCreateMissingArrayElements(t *testing.T) {
	path := []configdoc.Step{{Key: "env"}, {Key: "layers"}, {IsIndex: true, Index: 1}, {Key: "host"}, {Key: "set"}, {Key: "VALUE"}}
	if _, err := PlanEdit([]byte("[[env.layers]]\n"), configdoc.TOML, Mutation{Action: Add, Path: path, Value: "value"}); err == nil {
		t.Fatal("created an unauthored array element")
	}
}
