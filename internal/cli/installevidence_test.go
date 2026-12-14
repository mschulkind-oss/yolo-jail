package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostDependencyAdviceRequiresDeclaredInstallEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, program, manager, remedy string
	}{
		{"unknown", "", "pacman", ""},
		{"explicit mapping", `install = { pacman = "verified-package" }`, "pacman", "sudo pacman -S --noconfirm verified-package"},
		{"other manager", `install = { apt = "verified-deb" }`, "pacman", ""},
		{"unavailable manager", `install = { pacman = "verified-package" }`, "", ""},
		{"declared recipe", "via = \"npm\"\npackage = \"verified-npm-package\"", "pacman", "npm install -g verified-npm-package"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			pack := t.TempDir()
			t.Chdir(t.TempDir())
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			defaultReport(t)
			writeFile(t, filepath.Join(pack, "pack.toml"), "name = \"evidencepack\"\n[[program]]\nbin = \"unknown-evidence-tool\"\n"+tc.program+"\n")
			selectPacksWith(t, home, `{"source":"file://`+pack+`","name":"evidencepack"}`, `,"host_management":"own","host_wrappers":false`)
			if tc.manager == "" {
				fakeBinDir(t)
			} else {
				dir := fakeBinDir(t, tc.manager)
				writeFile(t, filepath.Join(dir, tc.manager), "#!/bin/sh\nprintf executed > "+filepath.Join(home, "unexpected-execution")+"\n")
			}
			doc, raw, _ := hostApplyJSON(t, "--format", "json")
			var group *hostApplyDocGroup
			for i := range doc.Groups {
				if doc.Groups[i].Key == "unknown-evidence-tool" {
					group = &doc.Groups[i]
				}
			}
			if group == nil {
				t.Fatalf("no missing-dependency verdict: %s", raw)
			}
			if group.Remedy != tc.remedy {
				t.Fatalf("remedy = %q, want %q", group.Remedy, tc.remedy)
			}
			text := runHostApplyDry(t)
			rc, check := runCheckDepsT(t)
			if rc != 1 {
				t.Fatalf("check-deps rc=%d, want missing verdict: %s", rc, check)
			}
			if tc.remedy != "" {
				if !strings.Contains(text, tc.remedy) || !strings.Contains(check, tc.remedy) {
					t.Fatalf("reports disagree: %s\n%s", text, check)
				}
			} else {
				if !strings.Contains(group.NoRemedy, "ask the pack author") || !strings.Contains(text, group.NoRemedy) || !strings.Contains(check, "ask the pack author") {
					t.Fatalf("missing responsible next action: %s\n%s", raw, text)
				}
				for _, report := range []string{raw, text, check} {
					for _, guessed := range []string{"sudo pacman -S", "sudo apt install", "brew install", "nix profile install", "sudo dnf install"} {
						if strings.Contains(report, guessed) {
							t.Fatalf("unsupported command %q: %s", guessed, report)
						}
					}
				}
			}
			if tc.name == "unknown" {
				previous := depInstallRun
				t.Cleanup(func() { depInstallRun = previous })
				depInstallRun = func(string, []string, io.Writer, bool) error {
					t.Fatal("unknown dependency offered an install")
					return nil
				}
				// An assert must refuse, never propose or run a guessed command.
				var out, errw bytes.Buffer
				if rc := hostApply([]string{"--assert"}, &out, &errw, false, nil); rc != 1 {
					t.Fatalf("assert rc=%d: %s%s", rc, &out, &errw)
				}
				if strings.Contains(out.String()+errw.String(), "sudo pacman") {
					t.Fatalf("assert guessed a package: %s%s", &out, &errw)
				}
			}
			// Probes must only look up programs/managers, never execute --version to guess recipes.
			if _, err := os.Stat(filepath.Join(home, "unexpected-execution")); !os.IsNotExist(err) {
				t.Fatalf("unexpected execution marker: %v", err)
			}
		})
	}
}
