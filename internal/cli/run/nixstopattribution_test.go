package run

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

const nixStopAttributionChildArg = "-nix-stop-attribution-child="

var nixStopAttributionChildMode string

// The explicit argv marker, not test selection alone, permits the deliberate process stop.
func TestNixStopAttributionChild(t *testing.T) {
	if nixStopAttributionChildMode == "" {
		t.Skip("only run as the attribution test's child")
	}
	t.Run("isolated", func(t *testing.T) {
		nixchildren.Isolate(t)
		isolatedNixStopCaller()
	})
	if nixStopAttributionChildMode == "process" {
		firstProcessNixStopCaller("synthetic-sensitive-argument-must-not-be-printed")
		secondProcessNixStopCaller()
	}
}

func isolatedNixStopCaller() { nixchildren.Stop(nil) }
func firstProcessNixStopCaller(sensitive string) {
	nixchildren.Stop(func() { _ = sensitive })
}
func secondProcessNixStopCaller() { nixchildren.Stop(nil) }

func TestTestMainAttributesTheFirstProcessNixStopWithoutWeakeningTheGuard(t *testing.T) {
	for _, mode := range []string{"process", "isolated"} {
		t.Run(mode, func(t *testing.T) {
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(executable, "-test.run=^TestNixStopAttributionChild$", nixStopAttributionChildArg+mode)
			cmd.Env = testtmp.ChildEnv(os.Environ())
			output, err := cmd.CombinedOutput()
			text := string(output)
			if mode == "isolated" {
				if err != nil || strings.Contains(text, "first process nix stop") {
					t.Fatalf("isolated stop affected the process guard: %v\n%s", err, text)
				}
				return
			}
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
				t.Fatalf("deliberate invariant violation exit = %v, want 1\n%s", err, text)
			}
			for _, want := range []string{
				"PASS\nFAIL: a test stopped this process's own set of tracked nix children:",
				"first process nix stop:",
				"run.firstProcessNixStopCaller\n",
				"nixstopattribution_test.go:",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q in child output:\n%s", want, text)
				}
			}
			for _, unwanted := range []string{"run.secondProcessNixStopCaller", "run.isolatedNixStopCaller", "synthetic-sensitive-argument-must-not-be-printed"} {
				if strings.Contains(text, unwanted) {
					t.Errorf("attributed a later or isolated stop (%s):\n%s", unwanted, text)
				}
			}
		})
	}
}
