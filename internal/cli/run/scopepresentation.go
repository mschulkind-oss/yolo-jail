package run

import (
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// scopepresentation.go is the terminal presenter for the broker-scope part of a change report
// (docs/reference/broker-scope-approval-ui.md#layout, BSP-D4). It renders the typed ScopeChangeSet
// through config.FormatScopeChangeSet and config.FormatScopeSummaryCounts, colours each line by
// its semantic tag (the colours go through the printer, so NO_COLOR and a non-TTY stream strip
// them), escapes every untrusted string with richtext.Escape before any markup is parsed, and
// wraps at the presentation width. A report with no typed set (ScopeChanges == nil) falls back
// to its legacy ScopeBlock, wrapped and escaped the same way.

// scopeTagStyle is the colour markup a formatted line's semantic tag takes.
func scopeTagStyle(tag string) (head, tail string) {
	switch tag {
	case config.ScopeTagHeading, config.ScopeTagSubheading:
		return "[bold]", "[/bold]"
	case config.ScopeTagAdded:
		return "[bold green]", "[/bold green]"
	case config.ScopeTagRemoved:
		return "[bold red]", "[/bold red]"
	case config.ScopeTagChanged:
		return "[bold yellow]", "[/bold yellow]"
	case config.ScopeTagContext, config.ScopeTagNote:
		return "[dim]", "[/dim]"
	}
	return "", ""
}

// wrapEscaped escapes text for the markup printer and wraps it at width columns. A width of 0
// (a non-TTY stream) leaves the line unwrapped. Escaping comes first, so a hostile `[red]` in a
// resource name prints as the text it is, and wrapping counts the escaped words.
func wrapEscaped(text string, width int) []string {
	esc := richtext.Escape(text)
	if width > 0 {
		esc = wrapApprovalLine(esc, width)
	}
	return strings.Split(esc, "\n")
}

// printScopeLine prints one formatted line in its tag's colour, wrapped at width.
func printScopeLine(out printer, tag, text string, width int) {
	head, tail := scopeTagStyle(tag)
	for _, line := range wrapEscaped(text, width) {
		out.print(head + line + tail)
	}
}

// legacyScopeTag guesses the tag of a legacy ScopeBlock line from its indentation and sign.
func legacyScopeTag(line string) string {
	switch {
	case strings.HasPrefix(line, "  + "):
		return config.ScopeTagAdded
	case strings.HasPrefix(line, "  - "):
		return config.ScopeTagRemoved
	case !strings.HasPrefix(line, "  "):
		return config.ScopeTagHeading
	}
	return config.ScopeTagContext
}

// printScopeCard renders the broker-scope card of r, then a blank line when it printed anything.
// The typed set's own footer closes the card, so the persistence statement sits beside the
// changes it describes. recorded is true for the unattended path that has already written.
func printScopeCard(out printer, cs *config.ScopeChangeSet, legacy []string, recorded bool, width int) {
	if cs == nil {
		for _, line := range legacy {
			printScopeLine(out, legacyScopeTag(line), line, width)
		}
		if len(legacy) > 0 {
			out.print("")
		}
		return
	}
	lines := config.FormatScopeChangeSet(cs, config.ScopeFormatOptions{Recorded: recorded})
	for _, l := range lines {
		printScopeLine(out, l.Tag, l.Text, width)
	}
	if len(lines) > 0 {
		out.print("")
	}
}

// scopeCountLines are the count lines of r's broker-scope part: one per changed broker, with
// only the non-zero clauses (BSP-D4), or the legacy ScopeCounts when there is no typed set.
func scopeCountLines(cs *config.ScopeChangeSet, legacy []string) []string {
	if cs == nil {
		return legacy
	}
	return config.FormatScopeSummaryCounts(cs)
}

// ScopeChangeCardLines is the plain, unwrapped broker-scope card of a change report, for
// `yolo check --accept-config-changes`, whose output is not a colour terminal. It is the same
// layout the launch prompt prints.
func ScopeChangeCardLines(r config.ChangeReport, recorded bool) []string {
	if r.ScopeChanges == nil {
		return r.ScopeBlock
	}
	var out []string
	for _, l := range config.FormatScopeChangeSet(r.ScopeChanges, config.ScopeFormatOptions{Recorded: recorded}) {
		out = append(out, l.Text)
	}
	return out
}

// ScopeChangeCountLines is the count lines of a change report, for `yolo check`.
func ScopeChangeCountLines(r config.ChangeReport) []string {
	return scopeCountLines(r.ScopeChanges, r.ScopeCounts)
}

// scopeItemsNoun is what a changed scope's items are called: "resources" for a non-repository
// scope, "repositories" otherwise, so a broker's card never names repositories it does not have.
func scopeItemsNoun(nonRepo bool) string {
	if nonRepo {
		return "resources"
	}
	return "repositories"
}

// capitalized upper-cases the first letter of s.
func capitalized(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
