package run

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestApprovalPresentationIncludesEveryGroupInBothViews(t *testing.T) {
	previous := presentationTree(t, `{"install":{"nix":["jq"]},"example":{"gone":true}}`)
	current := presentationTree(t, `{"install":{"nix":["jq","ripgrep"]},"example":{"added":{"z":1,"a":2}}}`)
	changes := config.BuildApprovalChangeSet(previous, current, false)
	lines := strings.Join(approvalPresentationLines(&changes, false, 0), "\n")
	for _, want := range []string{"Workspace config: 3 changes in 3 areas", "Interpreted", "Exact", "install: Nix packages and mise tools", "[1]", "[2]", "[3]", "adds 1 item: \"ripgrep\"", "gone: stops setting it", "example.added.a = 2", "example.added.z = 1"} {
		if !strings.Contains(lines, want) {
			t.Errorf("presentation missing %q:\n%s", want, lines)
		}
	}
	if strings.Count(lines, "[1]") != 2 || strings.Count(lines, "[2]") != 2 || strings.Count(lines, "[3]") != 2 {
		t.Fatalf("each group number must appear exactly once in each block:\n%s", lines)
	}
}

func TestApprovalPresentationUsesTOMLValidASCIIForValuesAndPaths(t *testing.T) {
	previous := jsonx.NewOrderedMap()
	current := jsonx.NewOrderedMap()
	current.Set("a.b", "emoji 😀 control \x1b bidi \u202e")
	changes := config.BuildApprovalChangeSet(previous, current, false)
	lines := strings.Join(approvalPresentationLines(&changes, false, 0), "\n")
	for _, want := range []string{`"a.b"`, `\U0001F600`, `\u001B`, `\u202E`} {
		if !strings.Contains(lines, want) {
			t.Errorf("presentation missing escaped %q:\n%s", want, lines)
		}
	}
	for _, forbidden := range []string{"😀", "\x1b", "\u202e", `\uD83D\uDE00`} {
		if strings.Contains(lines, forbidden) {
			t.Errorf("presentation contains unsafe/raw %q:\n%s", forbidden, lines)
		}
	}
	if !changes.ReplayVerified {
		t.Fatal("presentation fixture does not replay")
	}
}

func TestApprovalPresentationWrapsWithoutTruncatingOrSplittingEscapes(t *testing.T) {
	previous := jsonx.NewOrderedMap()
	current := jsonx.NewOrderedMap()
	current.Set("banner", strings.Repeat("!", 50)+"😀"+strings.Repeat("^", 50))
	changes := config.BuildApprovalChangeSet(previous, current, false)
	wrapped := strings.Join(approvalPresentationLines(&changes, false, 40), "\n")
	if !strings.Contains(wrapped, `\U0001F600`) || strings.Count(wrapped, "!") != 50 || strings.Count(wrapped, "^") != 50 {
		t.Fatalf("wrap truncated or lost value characters:\n%s", wrapped)
	}
	if strings.Contains(wrapped, `\U0001F6\n`) || strings.Contains(wrapped, `\U0001F60\n`) {
		t.Fatalf("wrap split a TOML escape:\n%s", wrapped)
	}
	if plain := strings.Join(approvalPresentationLines(&changes, false, 0), "\n"); !strings.Contains(plain, strings.Repeat("!", 50)) || !strings.Contains(plain, strings.Repeat("^", 50)) {
		t.Fatalf("non-TTY rendering hard-wrapped a value:\n%s", plain)
	}
}

func TestApprovalPresentationLabelsEveryWorkspaceSettableReadableRoot(t *testing.T) {
	missing := make([]string, 0)
	seen := make(map[string]bool)
	for _, key := range config.ReadableSchemaKeys() {
		if strings.ContainsAny(key.Path, ".*") || key.Scope == config.SchemaScopeUserOnly {
			continue
		}
		if seen[key.Path] {
			continue
		}
		seen[key.Path] = true
		if _, ok := approvalAreaLabels[key.Path]; !ok {
			missing = append(missing, key.Path)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("workspace-settable roots lack an accurate label or deliberate fallback: %v", missing)
	}
}

func TestApprovalPresentationWidthSeam(t *testing.T) {
	// Non-TTY always returns 0, even when StderrWidth is injected.
	for _, o := range []*Options{
		{},
		{IsTTYStderr: func() bool { return false }},
		{IsTTYStderr: func() bool { return false }, StderrWidth: func() int { return 80 }},
	} {
		if got := approvalPresentationWidth(o); got != 0 {
			t.Fatalf("non-TTY approvalPresentationWidth = %d, want 0", got)
		}
	}

	// Injected StderrWidth values on a TTY preserve the 40-column floor.
	for _, tc := range []struct {
		injected int
		want     int
	}{
		{0, 40},
		{25, 40},
		{40, 40},
		{60, 60},
		{80, 80},
		{120, 120},
	} {
		o := &Options{
			IsTTYStderr: func() bool { return true },
			StderrWidth: func() int { return tc.injected },
		}
		if got := approvalPresentationWidth(o); got != tc.want {
			t.Errorf("approvalPresentationWidth(injected=%d) = %d, want %d", tc.injected, got, tc.want)
		}
	}
}

func TestApprovalPresentationCompactsMultiKeyRequestsAcrossBothViews(t *testing.T) {
	previous := presentationTree(t, `{"requests":{"github":{"existing":true}}}`)
	current := presentationTree(t, `{"requests":{"github":{"existing":true,"issue_read":true,"issue_write":true,"pr_read":true,"pr_write":true,"repo_read":true,"workflow_run":true}}}`)
	changes := config.BuildApprovalChangeSet(previous, current, false)
	if !changes.ReplayVerified {
		t.Fatal("multi-key fixture does not replay")
	}

	rendered := approvalPresentationLines(&changes, false, 80)
	text := strings.Join(rendered, "\n")

	if !strings.Contains(text, "Workspace config: 6 changes in 1 area") {
		t.Fatalf("missing count header:\n%s", text)
	}
	if !strings.Contains(text, "Interpreted") || !strings.Contains(text, "Exact") {
		t.Fatalf("missing Interpreted or Exact heading:\n%s", text)
	}
	if !strings.Contains(text, "requests.github: Permission requests") {
		t.Fatalf("missing area label:\n%s", text)
	}

	// Each group number [1]..[6] must appear once in Interpreted and once in Exact.
	for i := 1; i <= 6; i++ {
		marker := "[" + string(rune('0'+i)) + "]"
		if got := strings.Count(text, marker); got != 2 {
			t.Errorf("group marker %s appeared %d times, want 2:\n%s", marker, got, text)
		}
	}

	// Interpreted packs the 6 keys rather than emitting 6 separate lines; Exact uses 1 line per scalar.
	if len(rendered) > 16 {
		t.Errorf("multi-key presentation too tall (%d lines, want <= 16):\n%s", len(rendered), text)
	}
	for _, capName := range []string{"issue_read", "issue_write", "pr_read", "pr_write", "repo_read", "workflow_run"} {
		wantExact := "requests.github." + capName + " = true"
		if !strings.Contains(text, wantExact) {
			t.Errorf("Exact block missing %q:\n%s", wantExact, text)
		}
	}
}

func TestApprovalPresentationCompactsMultiKeyChangesAndRemovals(t *testing.T) {
	// Multi-key changes
	prevChange := presentationTree(t, `{"requests":{"github":{"a":false,"b":false,"c":false}}}`)
	curChange := presentationTree(t, `{"requests":{"github":{"a":true,"b":true,"c":true}}}`)
	changeSet := config.BuildApprovalChangeSet(prevChange, curChange, false)
	changeText := strings.Join(approvalPresentationLines(&changeSet, false, 0), "\n")
	for _, want := range []string{
		"changes: [1] a: false -> true",
		"[1] changed  requests.github.a: was false, now true",
		"[3] changed  requests.github.c: was false, now true",
	} {
		if !strings.Contains(changeText, want) {
			t.Errorf("multi-key change output missing %q:\n%s", want, changeText)
		}
	}

	// Multi-key removals preserve the trust disclosure and complete Exact values.
	prevRem := presentationTree(t, `{"requests":{"github":{"a":true,"b":true,"c":true,"keep":true}}}`)
	curRem := presentationTree(t, `{"requests":{"github":{"keep":true}}}`)
	remSet := config.BuildApprovalChangeSet(prevRem, curRem, false)
	remText := strings.Join(approvalPresentationLines(&remSet, false, 0), "\n")
	for _, want := range []string{
		"stops setting (user config or built-in default applies, not part of this approval):",
		"[1] a (was true)",
		"[1] removed  requests.github.a: was  true",
		"[3] removed  requests.github.c: was  true",
	} {
		if !strings.Contains(remText, want) {
			t.Errorf("multi-key removal output missing %q:\n%s", want, remText)
		}
	}
}

func presentationTree(t *testing.T, text string) *jsonx.OrderedMap {
	t.Helper()
	value, err := jsonx.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	mapped, ok := value.(*jsonx.OrderedMap)
	if !ok {
		t.Fatalf("decoded %T, want ordered map", value)
	}
	return mapped
}
