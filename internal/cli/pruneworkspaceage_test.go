package cli

import (
	"bytes"
	"strings"
	"testing"
)

// TestPruneWorkspaceAgeFlagWiring pins the CLI call site for
// --workspace-durable-age, --workspace-setups-age, and --workspace-unified-home-age:
// default is 0 (strictly off), valid positive integers reach prune.Options, and
// missing/non-positive values are refused before scanning disk.
func TestPruneWorkspaceAgeFlagWiring(t *testing.T) {
	def := pruneOptions([]string{"prune"})
	if def.WorkspaceDurableAge != 0 || def.WorkspaceSetupsAge != 0 || def.WorkspaceUnifiedHomeAge != 0 {
		t.Fatalf("default workspace age flags = (%d, %d, %d), want (0, 0, 0)",
			def.WorkspaceDurableAge, def.WorkspaceSetupsAge, def.WorkspaceUnifiedHomeAge)
	}

	args := []string{
		"prune",
		"--workspace-durable-age", "30",
		"--workspace-setups-age=14",
		"--workspace-unified-home-age", "7",
	}
	var errw bytes.Buffer
	if refuseUnknownFlags("prune", args, pruneKnownFlags, &errw) {
		t.Fatalf("refuseUnknownFlags rejected %q: %s", args, errw.String())
	}
	if !validatePruneWorkspaceAgeFlags(args, &errw) {
		t.Fatalf("validatePruneWorkspaceAgeFlags rejected %q: %s", args, errw.String())
	}
	opts := pruneOptions(args)
	if opts.WorkspaceDurableAge != 30 || opts.WorkspaceSetupsAge != 14 || opts.WorkspaceUnifiedHomeAge != 7 {
		t.Errorf("parsed ages = (%d, %d, %d), want (30, 14, 7)",
			opts.WorkspaceDurableAge, opts.WorkspaceSetupsAge, opts.WorkspaceUnifiedHomeAge)
	}

	for _, bad := range [][]string{
		{"prune", "--workspace-durable-age"},
		{"prune", "--workspace-durable-age=0"},
		{"prune", "--workspace-setups-age", "-5"},
		{"prune", "--workspace-unified-home-age", "abc"},
	} {
		var berr bytes.Buffer
		if validatePruneWorkspaceAgeFlags(bad, &berr) {
			t.Errorf("validatePruneWorkspaceAgeFlags accepted invalid %q", bad)
		}
		if !strings.Contains(berr.String(), "--workspace-") {
			t.Errorf("refusal for %q should name flag; got %q", bad, berr.String())
		}
	}
}
