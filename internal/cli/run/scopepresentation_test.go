package run

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// ansiSeq matches the SGR colour sequences the printer writes to a colour stream.
var ansiSeq = regexp.MustCompile("\x1b\\[[0-9;]*m")

// scopeCardPrinter writes the card through the real markup printer; color is what the stream
// resolves to (requested and on a TTY), so false is NO_COLOR or a redirected stream.
func scopeCardPrinter(buf *bytes.Buffer, color bool) printer {
	return printer{rt: richtext.Printer{W: buf, Color: color}}
}

// scopeCardSet is a one-broker change with a long target, the shape the card wraps.
func scopeCardSet(target string) *config.ScopeChangeSet {
	return &config.ScopeChangeSet{Brokers: []config.BrokerScopeChange{{
		Label:        "gb",
		ResourceKind: "repositories",
		Added:        []config.ResourceDelta{{Target: target}},
	}}}
}

// visibleWidth counts the runes a reader sees: markup stripped, the zero-width word joiner that
// Escape inserts not counted.
func visibleWidth(line string) int {
	return utf8.RuneCountInString(strings.ReplaceAll(richtext.Strip(line), "\u2060", ""))
}

// TestTheCardWrapsAtTheTerminalWidth: a TTY wraps every line at the width, a non-TTY leaves the
// card unwrapped (width 0), and the width is clamped to 40 (min 40 on TTY, approvalPresentationWidth).
func TestTheCardWrapsAtTheTerminalWidth(t *testing.T) {
	target := strings.Repeat("github.com/owner/repository-", 6) + "end"
	cs := scopeCardSet(target)
	for _, width := range []int{0, 40, 60, 80} {
		var buf bytes.Buffer
		printScopeCard(scopeCardPrinter(&buf, false), cs, nil, false, width)
		lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
		if width == 0 {
			if len(lines) == 0 || !strings.Contains(buf.String(), target) {
				t.Fatalf("width 0 must not wrap the target:\n%s", buf.String())
			}
			continue
		}
		if len(lines) < 2 {
			t.Fatalf("width %d: expected the long target to wrap:\n%s", width, buf.String())
		}
		for _, line := range lines {
			if w := visibleWidth(line); w > width {
				t.Errorf("width %d: line is %d columns: %q", width, w, line)
			}
		}
	}
}

// TestTheCardHonoursNoColor: with color off (NO_COLOR or a redirected stream) no escape byte
// reaches the output, and the words are the same.
func TestTheCardHonoursNoColor(t *testing.T) {
	cs := scopeCardSet("o/r")
	var plain, colored bytes.Buffer
	printScopeCard(scopeCardPrinter(&plain, false), cs, nil, false, 0)
	printScopeCard(scopeCardPrinter(&colored, true), cs, nil, false, 0)
	if strings.Contains(plain.String(), "\x1b[") {
		t.Fatalf("NO_COLOR output carries an escape sequence: %q", plain.String())
	}
	if !strings.Contains(colored.String(), "\x1b[") {
		t.Fatalf("a colour stream lost its colour: %q", colored.String())
	}
	if ansiSeq.ReplaceAllString(colored.String(), "") != plain.String() {
		t.Errorf("colour changes the words:\nplain: %q\ncolor: %q", plain.String(), colored.String())
	}
}

// TestHostileTextIsEscaped: a repository name carrying a style tag and an ANSI sequence prints
// as the text it is, not as markup or a terminal escape.
func TestHostileTextIsEscaped(t *testing.T) {
	cs := scopeCardSet("[red]evil\x1b[31m[/red]")
	var buf bytes.Buffer
	printScopeCard(scopeCardPrinter(&buf, true), cs, nil, false, 0)
	out := buf.String()
	if strings.Contains(out, "\x1b[31m") {
		t.Fatalf("a hostile ANSI sequence reached the terminal: %q", out)
	}
	shown := strings.ReplaceAll(richtext.Strip(out), "\u2060", "")
	if !strings.Contains(shown, "[red]") {
		t.Fatalf("the hostile tag was dropped instead of shown: %q", shown)
	}
}

// TestNilSetFallsBackToTheLegacyBlock: a report without a typed set prints its legacy block, the
// same wrapped and escaped way, and an empty legacy block prints nothing.
func TestNilSetFallsBackToTheLegacyBlock(t *testing.T) {
	var buf bytes.Buffer
	printScopeCard(scopeCardPrinter(&buf, false), nil, []string{"  + legacy [red]x"}, false, 0)
	if !strings.Contains(buf.String(), "+ legacy") || strings.Contains(buf.String(), "\x1b[") {
		t.Fatalf("legacy fallback lost its line: %q", buf.String())
	}
	var empty bytes.Buffer
	printScopeCard(scopeCardPrinter(&empty, false), nil, nil, false, 0)
	if empty.Len() != 0 {
		t.Fatalf("an empty legacy block printed %q", empty.String())
	}
}

// TestSkippedRequestsAreShownBesideTheChanges: a skipped request is named in the card, so a `y`
// is never read as approving it.
func TestSkippedRequestsAreShownBesideTheChanges(t *testing.T) {
	cs := scopeCardSet("o/r")
	cs.SkippedRequests = []string{"skipped request runs everything"}
	var buf bytes.Buffer
	printScopeCard(scopeCardPrinter(&buf, false), cs, nil, false, 0)
	if !strings.Contains(buf.String(), "skipped request runs everything") {
		t.Fatalf("the skipped request is not shown:\n%s", buf.String())
	}
}
