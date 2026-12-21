package durable

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// HoldsNothing is true only when LaunchLines would print nothing about the durable dir whatever
// its size: the walk and the background count may then be skipped. Each scan that holds
// anything, or that could not be read or capped, must still reach the walk.
func TestHoldsNothingMatchesWhatLaunchLinesReports(t *testing.T) {
	now := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	cases := map[string]struct {
		sc   Scan
		want bool
	}{
		"empty":         {Scan{}, true},
		"other entry":   {Scan{Others: []string{"notes.md"}}, false},
		"worktree":      {Scan{Worktrees: []Worktree{{}}}, false},
		"worktree dirs": {Scan{NotGit: true, WorktreeDirs: 2}, false},
		"prunable":      {Scan{Prunable: []string{"/gone"}}, false},
		"capped":        {Scan{Capped: true}, false},
		"unreadable":    {Scan{Err: errors.New("denied")}, false},
	}
	for name, c := range cases {
		if got := c.sc.HoldsNothing(); got != c.want {
			t.Errorf("%s: HoldsNothing() = %t, want %t", name, got, c.want)
		}
		if !c.want {
			continue
		}
		// The skip is sound only if no size could change the report: the figure is not read.
		for _, sz := range []Size{{}, {Bytes: 410_000_000_000}, {Partial: true, Counting: true}} {
			if lines := LaunchLines(c.sc, sz, errors.New("walk failed"), WalkBudget, now); len(lines) != 0 {
				t.Errorf("%s: LaunchLines printed %q for a scan HoldsNothing skips", name, strings.Join(lines, " | "))
			}
		}
	}
}
