package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestMacosUserSeatbeltDisclosure pins §8.3 of docs/research/agent-safehouse.md on a real
// macos-user launch: every live launch prints the Seatbelt profile path, posture, and line count
// to both the launch stream and <workspace>/.yolo/logs/launch.log without printing the profile
// body, and prints the full SBPL profile body under YOLO_VERBOSE=1.
func TestMacosUserSeatbeltDisclosure(t *testing.T) {
	requireMacosUser(t)

	headerRe := regexp.MustCompile(`sandbox: Seatbelt profile .+ \((allow-default with targeted denies|deny-default), [1-9][0-9]* lines\)`)

	t.Run("default", func(t *testing.T) {
		ws := macosUserWorkspace(t, `{}`)
		r := macosUserRunProbe(t, "seatbelt disclosure", ws, `echo "=== END ==="`, withEnv("YOLO_VERBOSE="))

		logBytes, err := os.ReadFile(filepath.Join(ws, ".yolo", "logs", "launch.log"))
		if err != nil {
			t.Fatalf("read launch.log: %v", err)
		}

		for where, text := range map[string]string{
			"launch output": r.combined(),
			"launch.log":    string(logBytes),
		} {
			if !headerRe.MatchString(text) {
				t.Errorf("%s missing Seatbelt profile disclosure header (posture + line count):\n%s", where, text)
			}
			if !strings.Contains(text, "--verbose prints it in full") {
				t.Errorf("%s missing `--verbose prints it in full` hint:\n%s", where, text)
			}
			if strings.Contains(text, "(version 1)") {
				t.Errorf("%s printed full SBPL profile body without --verbose / YOLO_VERBOSE:\n%s", where, text)
			}
		}
	})

	t.Run("verbose", func(t *testing.T) {
		ws := macosUserWorkspace(t, `{}`)
		r := macosUserRunProbe(t, "seatbelt disclosure verbose", ws, `echo "=== END ==="`, withEnv("YOLO_VERBOSE=1"))

		logBytes, err := os.ReadFile(filepath.Join(ws, ".yolo", "logs", "launch.log"))
		if err != nil {
			t.Fatalf("read launch.log: %v", err)
		}

		for where, text := range map[string]string{
			"launch output": r.combined(),
			"launch.log":    string(logBytes),
		} {
			loc := headerRe.FindStringIndex(text)
			if loc == nil {
				t.Errorf("%s missing Seatbelt profile disclosure header (posture + line count):\n%s", where, text)
				continue
			}
			if !strings.Contains(text[loc[1]:], "(version 1)") {
				t.Errorf("%s missing full SBPL profile body `(version 1)` after disclosure header:\n%s", where, text)
			}
		}
	})
}
