package entrypoint

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestADarwinLayoutRefusalStopsTheBoot pins FS-D10 (docs/design/pack-files-for-agent-state.md
// §7.2): on the macos-user bootstrap a failed darwin_home_layout ends the run, because every
// later step writes into the home the layout lays, and the refusal's last line says why nothing
// else ran. The container boot keeps A12's report-every-problem rule. The real table's step is
// looked up by name, so renaming it away from what runSteps keys on fails here.
func TestADarwinLayoutRefusalStopsTheBoot(t *testing.T) {
	mustBootStep(t, darwinHomeLayoutStep)

	table := func(ran *[]string) []bootStep {
		return []bootStep{
			{name: "before", run: func(*bootRun) { *ran = append(*ran, "before") }},
			{name: darwinHomeLayoutStep, gen: func(*Env) error {
				*ran = append(*ran, darwinHomeLayoutStep)
				return errors.New("1 path is real, where the workspace tier's symlink belongs")
			}},
			{name: "after_gen", gen: func(*Env) error {
				*ran = append(*ran, "after_gen")
				return errors.New("a second failure")
			}},
			{name: "after_run", run: func(*bootRun) { *ran = append(*ran, "after_run") }},
		}
	}

	var ran []string
	e := testEnv(t)
	runSteps(&bootRun{e: e, target: bootDarwin}, table(&ran))
	if want := []string{"before", darwinHomeLayoutStep}; !slices.Equal(ran, want) {
		t.Errorf("macos-user bootstrap ran %v after a failed layout, want %v", ran, want)
	}
	err := genFailuresError(e)
	if err == nil {
		t.Fatal("a failed layout must refuse the bootstrap")
	}
	msg := err.Error()
	if !strings.Contains(msg, "1 boot step(s) failed") || strings.Contains(msg, "a second failure") {
		t.Errorf("the refusal must list the layout failure alone:\n%s", msg)
	}
	lines := strings.Split(msg, "\n")
	if last := lines[len(lines)-1]; last != darwinLayoutStopLine {
		t.Errorf("the refusal's last line = %q, want %q", last, darwinLayoutStopLine)
	}

	ran = nil
	e = testEnv(t)
	runSteps(&bootRun{e: e, target: bootContainer}, table(&ran))
	if want := []string{"before", darwinHomeLayoutStep, "after_gen", "after_run"}; !slices.Equal(ran, want) {
		t.Errorf("container boot ran %v, want every step %v — the stop is macos-user only", ran, want)
	}
	if err := genFailuresError(e); err == nil || strings.Contains(err.Error(), darwinLayoutStopLine) {
		t.Errorf("the container refusal must report both failures without the stop line: %v", err)
	}

	ran = nil
	e = testEnv(t)
	ok := table(&ran)
	ok[1].gen = func(*Env) error { ran = append(ran, darwinHomeLayoutStep); return nil }
	ok[2].gen = func(*Env) error { ran = append(ran, "after_gen"); return nil }
	runSteps(&bootRun{e: e, target: bootDarwin}, ok)
	if want := []string{"before", darwinHomeLayoutStep, "after_gen", "after_run"}; !slices.Equal(ran, want) {
		t.Errorf("a passing layout must let the bootstrap run on: ran %v, want %v", ran, want)
	}
}
