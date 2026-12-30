package jailcontent

import (
	"strings"
	"testing"
)

// The core says a narrowed tool is only narrowed, so an agent does not take a
// single-file grep for a refused one; a fully blocked tool still reads as blocked.
func TestCoreBlockedLineDistinguishesNarrowedFromBlocked(t *testing.T) {
	narrowed := coreBlockedLine([]BlockedTool{
		{Name: "grep", Narrowed: true, Replacement: "rg"},
		{Name: "find", Narrowed: true, Replacement: "fd"},
	})
	if !strings.Contains(narrowed, "`grep` (use `rg`, where `-r` means replace) and `find` (use `fd`) are only narrowed") {
		t.Errorf("narrowed tools misdescribed: %q", narrowed)
	}
	if strings.Contains(narrowed, "blocked or narrowed") {
		t.Errorf("narrowed tools still read as ambiguous: %q", narrowed)
	}

	blocked := coreBlockedLine([]BlockedTool{{Name: "curl", Message: "use the broker."}})
	if !strings.Contains(blocked, "`curl` is blocked") || strings.Contains(blocked, "narrowed") {
		t.Errorf("a fully blocked tool misdescribed: %q", blocked)
	}

	both := coreBlockedLine([]BlockedTool{
		{Name: "curl", Message: "use the broker."},
		{Name: "grep", Narrowed: true, Replacement: "rg"},
	})
	if !strings.Contains(both, "`curl` is blocked") || !strings.Contains(both, "`grep` (use `rg`, where `-r` means replace) is only narrowed") {
		t.Errorf("a mixed list misdescribed: %q", both)
	}
}
