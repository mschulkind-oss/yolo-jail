package configedit

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
)

func TestPlanEditRemoveTOMLKeyRetainsItsInlineComment(t *testing.T) {
	source := []byte("[settings]\r\nvalue = 1 # preserve me\r\nother = 2\r\n")
	p, err := PlanEdit(source, configdoc.TOML, Mutation{Action: Remove, Path: []configdoc.Step{{Key: "settings"}, {Key: "value"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(p.Updated), " # preserve me\r\n") {
		t.Fatalf("comment lost or moved: %q", p.Updated)
	}
	if _, err := configdoc.Parse(p.Updated, configdoc.TOML); err != nil {
		t.Fatalf("result invalid: %v\n%s", err, p.Updated)
	}
}

// A member of a TOML inline table takes its separating comma with it, whichever member it is
// (docs/reference/providers.md: `yolo config secret` removes one name from `set = { … }`).
func TestPlanEditRemoveTOMLInlineTableMemberTakesItsComma(t *testing.T) {
	for _, tc := range []struct{ name, key, want string }{
		{"first", "A", "[env]\nset = { B = \"2\", C = \"3\" }\n"},
		{"middle", "B", "[env]\nset = { A = \"1\", C = \"3\" }\n"},
		{"last", "C", "[env]\nset = { A = \"1\", B = \"2\" }\n"},
		{"only", "A", "[env]\nset = {}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "[env]\nset = { A = \"1\", B = \"2\", C = \"3\" }\n"
			if tc.name == "only" {
				source = "[env]\nset = { A = \"1\" }\n"
			}
			p, err := PlanEdit([]byte(source), configdoc.TOML, Mutation{Action: Remove, Path: []configdoc.Step{{Key: "env"}, {Key: "set"}, {Key: tc.key}}})
			if err != nil {
				t.Fatal(err)
			}
			if string(p.Updated) != tc.want {
				t.Fatalf("want %q, got %q", tc.want, p.Updated)
			}
		})
	}
}

func TestPlanEditCreatesTOMLTableWithParsedNumericValue(t *testing.T) {
	plan, err := PlanEdit(nil, configdoc.TOML, Mutation{Action: Add, Path: []configdoc.Step{{Key: "runtime"}, {Key: "count"}}, Value: 3})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(plan.Updated), "[runtime]\ncount = 3\n"; got != want {
		t.Fatalf("want %q, got %q", want, got)
	}
	if _, err := configdoc.Parse(plan.Updated, configdoc.TOML); err != nil {
		t.Fatalf("numeric table invalid: %v", err)
	}
}

func TestPlanEditCreatesTableUsingExistingCRLFStyle(t *testing.T) {
	source := []byte("name = 'workspace'\r\n")
	p, err := PlanEdit(source, configdoc.TOML, Mutation{Action: Add, Path: []configdoc.Step{{Key: "providers"}, {Key: "bedrock"}, {Key: "region"}}, Value: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	want := "name = 'workspace'\r\n\r\n[providers.bedrock]\r\nregion = \"us-east-1\"\r\n"
	if string(p.Updated) != want {
		t.Fatalf("want %q, got %q", want, p.Updated)
	}
	if _, err := configdoc.Parse(p.Updated, configdoc.TOML); err != nil {
		t.Fatalf("CRLF table invalid: %v", err)
	}
}

func TestPlanEditRemoveLastItemOfEmptyListRemovalKeyRemovesKey(t *testing.T) {
	cases := []struct {
		name   string
		before string
		path   []configdoc.Step
		prune  bool
		want   string
	}{
		{
			name:   "inline mounts",
			before: "mounts = [\"/only\"]\n",
			path:   []configdoc.Step{{Key: "mounts"}, {Index: 0, IsIndex: true}},
			want:   "",
		},
		{
			name:   "array-table mounts",
			before: "[[mounts]]\nhost = \"/only\"\nat = \"/ctx/only\"\n",
			path:   []configdoc.Step{{Key: "mounts"}, {Index: 0, IsIndex: true}},
			want:   "",
		},
		{
			name:   "nested env.files with prune",
			before: "[env]\nfiles = [\".env\"]\n",
			path:   []configdoc.Step{{Key: "env"}, {Key: "files"}, {Index: 0, IsIndex: true}},
			prune:  true,
			want:   "",
		},
		{
			name:   "multi-item mounts keeps remaining item",
			before: "mounts = [\"/a\", \"/b\"]\n",
			path:   []configdoc.Step{{Key: "mounts"}, {Index: 0, IsIndex: true}},
			want:   "mounts = [ \"/b\"]\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := PlanEdit([]byte(tc.before), configdoc.TOML, Mutation{
				Action:            Remove,
				Path:              tc.path,
				PruneEmptiedTable: tc.prune,
			})
			if err != nil {
				t.Fatalf("PlanEdit: %v", err)
			}
			if string(p.Updated) != tc.want {
				t.Fatalf("got %q, want %q", p.Updated, tc.want)
			}
			if strings.Contains(string(p.Updated), "= []") {
				t.Fatalf("emitted empty-list reset: %q", p.Updated)
			}
		})
	}
}
