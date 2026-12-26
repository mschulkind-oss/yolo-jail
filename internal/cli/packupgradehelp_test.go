package cli

import (
	"bytes"
	"strings"
	"testing"
)

// packupgradehelp_test.go pins that `yolo pack upgrade --help` (and -h) prints the upgrade verb's
// own help, not the generic `yolo pack` authoring text that every other verb's --help prints.

func TestPackUpgradeHelpPrintsItsOwnUsage(t *testing.T) {
	for _, args := range [][]string{{"upgrade", "--help"}, {"upgrade", "-h"}, {"upgrade", "claude", "--help"}} {
		var out, errw bytes.Buffer
		rc := packMain(args, &out, &errw, false)
		if rc != 0 || errw.Len() != 0 {
			t.Fatalf("`yolo pack %s`: rc=%d, stderr:\n%s", strings.Join(args, " "), rc, errw.String())
		}
		got := out.String()
		if got != packUpgradeHelp+"\n" {
			t.Errorf("`yolo pack %s` did not print the upgrade help:\n%s", strings.Join(args, " "), got)
		}
		for _, want := range []string{"in-jail", "--force", "Apple Container", "relaunch", "yolo stop"} {
			if !strings.Contains(got, want) {
				t.Errorf("`yolo pack upgrade` help lacks %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "pack authoring") || strings.Contains(got, "yolo pack init") {
			t.Errorf("`yolo pack upgrade --help` printed the generic yolo pack help:\n%s", got)
		}
	}
}
