package cli

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// TestUsageTextListsCommands guards that the root `yolo --help` renders the
// curated front-door (4-6 daily commands in task order, >= 2 runnable
// examples, pointer to `yolo docs`), omits the hidden `internal` namespace,
// and does not dump the full registry.
func TestUsageTextListsCommands(t *testing.T) {
	// Assert on the STRIPPED form: usageText carries rich markup ([bold]/[cyan]),
	// rendered on a TTY and stripped off a pipe. The command names/blurbs are
	// unchanged text, so stripping is byte-stable.
	got := richtext.Strip(usageText())
	for _, want := range []string{"run", "host", "check", "ps", "stop", "config"} {
		if !strings.Contains(got, want) {
			t.Errorf("usageText() missing curated command %q\n%s", want, got)
		}
	}
	if strings.Contains(got, "internal") {
		t.Errorf("usageText() must not advertise the hidden 'internal' namespace\n%s", got)
	}
	if !strings.Contains(got, "yolo docs") {
		t.Errorf("usageText() must point to `yolo docs`\n%s", got)
	}
	if !strings.Contains(got, "yolo") {
		t.Errorf("usageText() should mention the program name\n%s", got)
	}
}

// TestRootHelpFrontDoorBudget pins GF-D1: root `yolo --help` renders 4-6 daily
// commands in task order from live registry descriptions, >= 2 runnable
// examples, and a pointer to `yolo docs`.
func TestRootHelpFrontDoorBudget(t *testing.T) {
	names := listedCommandNamesFrom(t, usageText())
	if len(names) < 4 || len(names) > 6 {
		t.Errorf("root `yolo --help` lists %d commands (%v), want 4-6", len(names), names)
	}
	for name := range names {
		if _, ok := registry[name]; !ok {
			t.Errorf("root `yolo --help` lists %q, which is not in the dispatch registry", name)
		}
	}
	stripped := richtext.Strip(usageText())
	examples, found := exampleBlock(stripped)
	if !found || len(examples) < 2 {
		t.Errorf("root `yolo --help` must include >= 2 runnable examples, got %d (found=%v)", len(examples), found)
	}
	if !strings.Contains(stripped, "yolo docs") {
		t.Errorf("root `yolo --help` must point to `yolo docs`")
	}
}

// TestUsageTextStripsToStableText: the rendered-off-TTY form contains no ANSI
// and no leftover style tags (a parity guard for the help output).
func TestUsageTextStripsToStableText(t *testing.T) {
	stripped := richtext.Strip(usageText())
	if strings.Contains(stripped, "\x1b[") {
		t.Error("stripped usage should contain no ANSI escapes")
	}
	if strings.Contains(stripped, "[bold]") || strings.Contains(stripped, "[cyan]") {
		t.Errorf("stripped usage leaked a style tag:\n%s", stripped)
	}
}

// TestUsageListedCommandsAreRegistered guards that every command advertised in
// help is actually a dispatch registry key — a rename can't leave a stale help
// line pointing at a nonexistent command.
func TestUsageListedCommandsAreRegistered(t *testing.T) {
	for _, c := range commandHelp {
		if _, ok := registry[c.name]; !ok {
			t.Errorf("commandHelp advertises %q, which is not in the dispatch registry", c.name)
		}
	}
}

// listedCommandNamesFrom returns the command names rendered in text's
// `Commands:` block.
//
// Parsing the render rather than reading commandHelp is the whole point. The
// slice is data; the rendered text is the surface an operator sees, and the loop
// that turns one into the other is a CALL SITE that can be deleted or narrowed
// with a slice-reading test still green. Asserting on the output pins both
// halves at once.
func listedCommandNamesFrom(t *testing.T, text string) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	inCommands := false
	for _, ln := range strings.Split(richtext.Strip(text), "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "Commands:" {
			inCommands = true
			continue
		}
		if !inCommands {
			continue
		}
		// The block is sections of two-space-indented "name  blurb" lines under
		// "Title:" headers, ending at "Examples:", "Topics:", or "Global options:".
		if trimmed == "" {
			continue
		}
		if trimmed == "Examples:" || trimmed == "Topics:" || trimmed == "Global options:" {
			break
		}
		if !strings.HasPrefix(ln, "  ") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		names[fields[0]] = true
	}
	// Without this, every assertion built on the returned set passes vacuously
	// the moment the render or this parse stops agreeing about the block's shape.
	if len(names) == 0 {
		t.Fatalf("parsed no command lines out of the rendered usage — the "+
			"`Commands:` block moved or this scan is wrong:\n%s", richtext.Strip(text))
	}
	return names
}

// TestEveryRegisteredCommandIsListedInHelp is the REVERSE direction of
// TestUsageListedCommandsAreRegistered, and the standard's enforcement item 2
// (docs/reference/self-documenting-cli.md) moved to `yolo docs` under GF-D1:
// registry → `yolo docs`, so a command that exists and is not advertised fails
// the build.
func TestEveryRegisteredCommandIsListedInHelp(t *testing.T) {
	rendered := richtext.Strip(docsText())
	listed := listedCommandNamesFrom(t, rendered)

	for _, sub := range slices.Sorted(maps.Keys(registry)) {
		if listed[sub] {
			continue
		}
		reason, hidden := hiddenFromCommandHelp[sub]
		if !hidden {
			t.Errorf("`yolo %s` is a dispatch registry key but `yolo docs` never lists "+
				"it — add it to commandHelp, or to hiddenFromCommandHelp with the reason "+
				"it is deliberately unlisted", sub)
			continue
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("hiddenFromCommandHelp[%q] has no reason; an unlisted command needs "+
				"one on the record", sub)
		}
		// Hiding a command from the LIST must never hide it from the PAGE.
		if !strings.Contains(rendered, sub) {
			t.Errorf("%q is hidden from the command list, but its name appears nowhere in "+
				"`yolo docs` at all — hiding may not cost discoverability (reason on "+
				"file: %s)", sub, reason)
		}
	}

	for _, name := range slices.Sorted(maps.Keys(hiddenFromCommandHelp)) {
		if _, ok := registry[name]; !ok {
			t.Errorf("hiddenFromCommandHelp names %q, which is not a dispatch registry "+
				"key — a rename left the exception behind", name)
		}
		if listed[name] {
			t.Errorf("%q is BOTH listed in `yolo docs` and marked hidden; one of the two "+
				"is stale", name)
		}
	}

	// The forward direction again, but asserted on the RENDER rather than on the
	// slice — so a hand-written line smuggled into docsText's own body (not via
	// commandHelp) is caught too.
	for _, name := range slices.Sorted(maps.Keys(listed)) {
		if _, ok := registry[name]; !ok {
			t.Errorf("`yolo docs` lists %q, which is not a dispatch registry key", name)
		}
	}
}

// TestEveryListedCommandHasOneSection fails when a commandHelp entry is in no
// section (it would render blank) or in two, or a section names a command that
// has no commandHelp entry.
func TestEveryListedCommandHasOneSection(t *testing.T) {
	count := map[string]int{}
	for _, sec := range commandSections {
		for _, n := range sec.names {
			count[n]++
		}
	}
	for _, c := range commandHelp {
		if count[c.name] != 1 {
			t.Errorf("command %q is in %d help sections, want exactly 1 — add it to commandSections", c.name, count[c.name])
		}
		delete(count, c.name)
	}
	for n := range count {
		t.Errorf("commandSections names %q, which has no commandHelp entry", n)
	}
	rendered := richtext.Strip(docsText())
	for _, title := range []string{"Launch:", "Setup & Check:", "Config & Packs:", "Approvals & Brokers:"} {
		if !strings.Contains(rendered, "\n"+title+"\n") {
			t.Errorf("rendered docs index has no %q section", title)
		}
	}
}

// TestMainHelpExitsZero pins the papercut fix: an EXPLICIT --help / -h / help
// prints usage and exits 0 (before the fix they hit the "unknown command"
// branch → exit 1).
func TestMainHelpExitsZero(t *testing.T) {
	for _, flag := range []string{"--help", "-h", "help"} {
		if rc := Main([]string{"yolo", flag}); rc != 0 {
			t.Errorf("Main([yolo %s]) = %d, want 0", flag, rc)
		}
	}
}

// TestRouteDecision pins how Main routes, without executing anything. The
// load-bearing regression: a BARE `yolo` (and `yolo <flags>` with no `--`) must
// route to `run` (interactive jail shell), NOT to help — help is only for an
// explicit help token.
func TestRouteDecision(t *testing.T) {
	cases := map[string]string{
		"":                 "run", // bare yolo → shell, NOT help
		"--new":            "run", // flags-only, no subcommand → run
		"-h":               "help",
		"--help":           "help",
		"help":             "help",
		"check":            "dispatch:check",
		"ps":               "dispatch:ps",
		"-- echo hi":       "dispatch:run", // --→run rewrite
		"--new -- bash":    "dispatch:run",
		"definitely-bogus": "unknown", // a typo'd subcommand errors, not silent run
	}
	for in, want := range cases {
		var args []string
		if in != "" {
			args = strings.Fields(in)
		}
		if got := routeDecision(args); got != want {
			t.Errorf("routeDecision(%q) = %q, want %q", in, got, want)
		}
	}
}
