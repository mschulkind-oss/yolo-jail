package hostcmdcheck

import (
	"fmt"
	"strings"
)

// RenderStyle selects which surface a human rendering answers for (HCH-D1).
type RenderStyle int

const (
	// StyleCheck is `yolo host-run check`: the verdict is printed to stdout, host run line included.
	StyleCheck RenderStyle = iota
	// StyleHostRunRefusal is the legacy in-jail bare `yolo host-run`: the framing it has always
	// printed to stderr with exit 64, naming the verdict instead of a blind paste line.
	StyleHostRunRefusal
)

// RenderHuman renders r as plain text (pure, deterministic). It names the verbatim command and the
// next steps, and never mentions a bypass token as a step.
func RenderHuman(r CheckResult, style RenderStyle) string {
	var b strings.Builder
	head := "yolo host-run check"
	if style == StyleHostRunRefusal {
		head = "yolo host-run"
	}
	fmt.Fprintf(&b, "%s: %s — %s\n", head, r.Decision, r.Why)
	fmt.Fprintf(&b, "command: %s\n", r.HostCommand)
	for _, a := range r.AgentNext {
		fmt.Fprintf(&b, "agent next: %s\n", a.Text)
	}
	for _, a := range r.HumanNext {
		fmt.Fprintf(&b, "human next: %s\n", a.Text)
	}
	if style == StyleCheck && r.HostRunLine != "" {
		fmt.Fprintf(&b, "host run line: %s\n", r.HostRunLine)
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(&b, "warning: %s\n", w)
	}
	return b.String()
}
