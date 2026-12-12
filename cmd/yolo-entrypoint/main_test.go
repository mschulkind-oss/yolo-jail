package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestHelpArgIsRecognizedBeforeBoot(t *testing.T) {
	for _, a := range []string{"--help", "-h"} {
		if !isHelp([]string{a}) {
			t.Errorf("isHelp(%q) = false", a)
		}
	}
	if isHelp(nil) || isHelp([]string{"bash", "--help"}) {
		t.Error("isHelp must only match a leading --help/-h")
	}
	if !strings.Contains(helpText, "Usage:") || !strings.Contains(helpText, "Examples:") || strings.Contains(helpText, "\x1b[") {
		t.Errorf("helpText lacks usage/examples or has ANSI")
	}
}

// TestAnswerHelpPrintsWithoutBooting pins the helper main() calls first: a boot never
// starts for --help, and any other argument is left for Main.
func TestAnswerHelpPrintsWithoutBooting(t *testing.T) {
	var b strings.Builder
	if !answerHelp([]string{"--help"}, &b) || b.String() != helpText {
		t.Fatalf("answerHelp(--help) printed %q", b.String())
	}
	b.Reset()
	if answerHelp([]string{"bash"}, &b) || b.Len() != 0 {
		t.Fatalf("answerHelp(bash) must not answer")
	}
}

// TestMainAnswersHelpBeforeBoot runs main() itself: the call site must exit 0 with the help.
func TestMainAnswersHelpBeforeBoot(t *testing.T) {
	if os.Getenv("YOLO_ENTRYPOINT_HELP_CHILD") == "1" {
		os.Args = []string{"yolo-entrypoint", "--help"}
		main()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainAnswersHelpBeforeBoot$")
	cmd.Env = append(testtmp.ChildEnv(os.Environ()), "YOLO_ENTRYPOINT_HELP_CHILD=1")
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), "Usage:") {
		t.Fatalf("main --help: err=%v out=%q", err, out)
	}
}
