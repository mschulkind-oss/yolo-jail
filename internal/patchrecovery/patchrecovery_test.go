package patchrecovery

import (
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

var piFork = Subject{Key: "pi-fork/pi", Pack: "pi-fork", Name: "pi"}
var ext = Subject{Key: "matt/pi-subagents", Pack: "matt", Name: "pi-subagents"}

func TestParseGrammar(t *testing.T) {
	cases := []struct {
		value     string
		set, all  bool
		names     []string
		covers    []Subject
		uncovered []Subject
	}{
		{value: "", set: false},
		{value: "  ", set: false},
		{value: "1", set: true, all: true, covers: []Subject{piFork, ext}},
		{value: "pi", set: true, names: []string{"pi"}, covers: []Subject{piFork}, uncovered: []Subject{ext}},
		{value: "pi-fork", set: true, names: []string{"pi-fork"}, covers: []Subject{piFork}, uncovered: []Subject{ext}},
		{value: "matt/pi-subagents, pi-fork/pi,,pi-fork/pi", set: true,
			names: []string{"matt/pi-subagents", "pi-fork/pi"}, covers: []Subject{piFork, ext}},
		{value: "0", set: true, names: []string{"0"}, uncovered: []Subject{piFork, ext}},
	}
	for _, c := range cases {
		s := Parse(c.value)
		if s.Set() != c.set || s.All() != c.all || !reflect.DeepEqual(s.Names(), c.names) {
			t.Errorf("Parse(%q) = set %v all %v names %v; want %v %v %v", c.value, s.Set(), s.All(), s.Names(), c.set, c.all, c.names)
		}
		for _, sub := range c.covers {
			if !s.Covers(sub) {
				t.Errorf("Parse(%q) does not cover %s", c.value, sub.Key)
			}
		}
		for _, sub := range c.uncovered {
			if s.Covers(sub) {
				t.Errorf("Parse(%q) covers %s", c.value, sub.Key)
			}
		}
	}
}

func TestReadNamesItsVariable(t *testing.T) {
	s := Read(func(k string) string {
		if k == SkipPatchesEnv {
			return "pi"
		}
		return ""
	}, SkipPatchesEnv)
	if s.Env != SkipPatchesEnv || !s.Covers(piFork) {
		t.Fatalf("Read = %+v", s)
	}
}

func TestUnmatchedIsAWarningNamingWhatIsHere(t *testing.T) {
	s := Parse("pi,typo")
	got := s.Unmatched([]Subject{piFork, ext})
	if !reflect.DeepEqual(got, []string{"typo"}) {
		t.Fatalf("Unmatched = %v", got)
	}
	line := UnmatchedLine(SkipPatchesEnv, got, []Subject{piFork, ext})
	want := "Warning: YOLO_SKIP_PATCHES names typo, which matches no patched build here (patched builds: matt/pi-subagents, pi-fork/pi)"
	if line != want {
		t.Fatalf("UnmatchedLine =\n%s\nwant\n%s", line, want)
	}
	if Parse("1").Unmatched(nil) != nil || UnmatchedLine(SkipPatchesEnv, nil, nil) != "" {
		t.Fatal("1 and nothing unmatched must say nothing")
	}
}

func TestTextMergesExistingScopedHatchSelection(t *testing.T) {
	for _, env := range append(append([]string{}, Scoped...), UseInstalledEnv) {
		t.Run(env, func(t *testing.T) {
			t.Setenv(env, "other/one, other-two,,other/one")
			got := (Hatch{Env: env, Value: "target/key", Command: "yolo -- supplied --args"}).Text()
			want := env + "=other/one,other-two,target/key yolo -- supplied --args"
			if got != want {
				t.Fatalf("Text() = %q, want %q", got, want)
			}
		})
	}
}

func TestTextScopedMergeGrammarAndShellQuoting(t *testing.T) {
	cases := []struct {
		name, current, requested, want string
	}{
		{name: "append", current: "other1,other2", requested: "target", want: "other1,other2,target"},
		{name: "deduplicate target", current: "other1,target,other2", requested: "target", want: "other1,target,other2"},
		{name: "empty current", current: " , , ", requested: "target", want: "target"},
		{name: "trim and deduplicate", current: " other1 ,, other2, other1 ", requested: " target , target ", want: "other1,other2,target"},
		{name: "preserve global", current: " 1 ", requested: "target", want: "1"},
		{name: "a 1 selector in a list is not global", current: "1,other", requested: "target", want: "1,other,target"},
		{name: "quote shell metacharacters", current: "other;$(printf injected)'", requested: "target", want: "other;$(printf injected)',target"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(AllowPatchFailuresEnv, tc.current)
			got := (Hatch{Env: AllowPatchFailuresEnv, Value: tc.requested, Command: "yolo"}).Text()
			want := AllowPatchFailuresEnv + "=" + shquote.Quote(tc.want) + " yolo"
			if got != want {
				t.Fatalf("Text() = %q, want %q", got, want)
			}
		})
	}
}

func TestTextExecutesComposedShellAssignmentWithoutInjection(t *testing.T) {
	marker := t.TempDir() + "/unexpected"
	current := "other one;$(touch " + marker + ")'"
	t.Setenv(AllowPatchFailuresEnv, current)
	hint := (Hatch{Env: AllowPatchFailuresEnv, Value: "target", Command: `sh -c 'printf %s "$YOLO_ALLOW_PATCH_FAILURES"'`}).Text()
	out, err := exec.Command("/bin/sh", "-c", hint).Output()
	if err != nil {
		t.Fatalf("execute recovery hint: %v", err)
	}
	if want := current + ",target"; string(out) != want {
		t.Fatalf("hint set value %q, want %q", out, want)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("shell injection created marker %q (stat err %v)", marker, err)
	}
}

func TestTextKeepsSimpleHintWhenScopedVariableIsAbsent(t *testing.T) {
	old, wasSet := os.LookupEnv(AllowPatchFailuresEnv)
	if err := os.Unsetenv(AllowPatchFailuresEnv); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if wasSet {
			_ = os.Setenv(AllowPatchFailuresEnv, old)
		} else {
			_ = os.Unsetenv(AllowPatchFailuresEnv)
		}
	})
	got := (Hatch{Env: AllowPatchFailuresEnv, Value: "target/key", Command: "yolo -- supplied --args"}).Text()
	if want := AllowPatchFailuresEnv + "=target/key yolo -- supplied --args"; got != want {
		t.Fatalf("Text() = %q, want %q", got, want)
	}
}

func TestTextDoesNotChangeNonScopedHatchesOrEmptyScopedFormatting(t *testing.T) {
	t.Setenv(AllowMissingProgramsEnv, "other")
	if got, want := (Hatch{Env: AllowMissingProgramsEnv, Value: "1", Command: "yolo"}).Text(), AllowMissingProgramsEnv+"=1 yolo"; got != want {
		t.Fatalf("boolean hatch Text() = %q, want %q", got, want)
	}
	t.Setenv(AllowPatchFailuresEnv, "")
	if got, want := (Hatch{Env: AllowPatchFailuresEnv, Value: "target/key", Command: "yolo"}).Text(), AllowPatchFailuresEnv+"=target/key yolo"; got != want {
		t.Fatalf("empty scoped hatch Text() = %q, want %q", got, want)
	}
	if got, want := (Hatch{Env: "YOLO_RUNTIME", Value: "container", Command: "yolo"}).Text(), "YOLO_RUNTIME=container yolo"; got != want {
		t.Fatalf("unrelated hatch Text() = %q, want %q", got, want)
	}
}

// TestSectionGolden pins the hatch list's shape (ruled 2026-10-16): a blank line, the heading, one
// copyable command per line in one column, a few words of label after it.
func TestSectionGolden(t *testing.T) {
	for _, env := range append(append([]string{}, Scoped...), UseInstalledEnv) {
		t.Setenv(env, "")
	}
	hatches := []Hatch{
		{Env: AllowPatchFailuresEnv, Value: "pi-fork/pi", Command: "yolo", Label: "run v1.1.0 + 2 patches"},
		{Env: AllowOlderUpstreamEnv, Value: "pi-fork/pi", Command: "yolo", Label: "build on an older release"},
		{Env: AllowMissingProgramsEnv, Value: "1", Label: "start without it"},
	}
	want := strings.Join([]string{
		"",
		"Start anyway:",
		"  run v1.1.0 + 2 patches:\n  YOLO_ALLOW_PATCH_FAILURES=pi-fork/pi yolo",
		"  build on an older release:\n  YOLO_ALLOW_OLDER_UPSTREAM=pi-fork/pi yolo",
		"  start without it:\n  YOLO_ALLOW_MISSING_PROGRAMS=1 yolo",
		"",
	}, "\n")
	if got := Section(StartAnyway, hatches, false); got != want {
		t.Fatalf("Section =\n%s\nwant\n%s", got, want)
	}
	colored := Section(StartAnyway, hatches, true)
	if !strings.Contains(colored, "\x1b[1m\x1b[36mYOLO_ALLOW_PATCH_FAILURES=pi-fork/pi yolo\x1b[0m") {
		t.Fatalf("color does not style the command:\n%q", colored)
	}
	if Section(StartAnyway, nil, true) != "" {
		t.Fatal("no hatches is no section")
	}
}
