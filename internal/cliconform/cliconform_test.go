package cliconform

import (
	"reflect"
	"testing"
)

func TestHelpHintsReadsTheExamplesBlockOnly(t *testing.T) {
	help := "Usage:\n  tool a\n\nExamples:\n  tool x --y   # note\n  tool z\n\nExit codes: 0\n  tool nope\n"
	got := HelpHints(help, "tool")
	want := []string{"tool x --y", "tool z"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("HelpHints = %q, want %q", got, want)
	}
}
