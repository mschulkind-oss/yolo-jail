package run

import (
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// repoTable is a workspace [repos] map with one named table holding the given fields.
func repoTable(name string, fields map[string]any) *jsonx.OrderedMap {
	table := jsonx.NewOrderedMap()
	for k, v := range fields {
		table.Set(k, v)
	}
	repos := jsonx.NewOrderedMap()
	repos.Set(name, table)
	root := jsonx.NewOrderedMap()
	root.Set("repos", repos)
	return root
}

// TestARepoFieldOutsideTheScopeFileWaitsForRestart pins c3: a change to a field the scope file does
// not express is named and kept at the next restart, and a change to repo alone is not.
func TestARepoFieldOutsideTheScopeFileWaitsForRestart(t *testing.T) {
	boot := repoTable("infra", map[string]any{"repo": "github.com/acme/infra", "allow": "x"})
	cur := repoTable("infra", map[string]any{"repo": "github.com/acme/infra", "allow": "y"})
	if got := unexpressedRepoPaths(boot, cur); !slices.Equal(got, []string{"repos.infra.allow"}) {
		t.Fatalf("allow change: unexpressedRepoPaths = %v, want [repos.infra.allow]", got)
	}
	plan := buildApplyPlan(applyPlanInput{rt: "podman", running: true, bootOK: true, boot: boot, current: cur})
	var line *applyChange
	for i := range plan {
		if plan[i].key == "repos" {
			line = &plan[i]
		}
	}
	if line == nil {
		t.Fatal("a changed repos table must have a plan line")
	}
	if line.outcome != outcomeNextRestart || !strings.Contains(line.reason, "repos.infra.allow") {
		t.Fatalf("an allow change must wait for restart and name the field: outcome=%v reason=%q", line.outcome, line.reason)
	}

	repoOnly := repoTable("infra", map[string]any{"repo": "github.com/acme/docs", "allow": "x"})
	if got := unexpressedRepoPaths(boot, repoOnly); len(got) != 0 {
		t.Fatalf("repo change: unexpressedRepoPaths = %v, want none", got)
	}
}

// TestAScopeKeyWithNoSourceWaitsForRestart pins c1's fallback: a scopes change with no broker
// source to prove it is never reported as applied now.
func TestAScopeKeyWithNoSourceWaitsForRestart(t *testing.T) {
	boot := jsonx.NewOrderedMap()
	boot.Set("scopes", jsonx.NewOrderedMap())
	cur := jsonx.NewOrderedMap()
	cur.Set("scopes", "changed")
	plan := buildApplyPlan(applyPlanInput{rt: "podman", running: true, bootOK: true, boot: boot, current: cur})
	found := false
	for _, c := range plan {
		if c.key == "scopes" {
			found = true
			if c.outcome != outcomeNextRestart {
				t.Fatalf("scopes with no source: outcome = %v, want at next restart", c.outcome)
			}
		}
	}
	if !found {
		t.Fatal("a changed scopes key must have a plan line")
	}
}
