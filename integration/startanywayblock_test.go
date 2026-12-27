package integration

import "testing"

// TestStartAnywayPairedPinsTheHatchBlock pins startAnywayPaired, the helper that binds a refusal's
// "run v1.1.0 (" label and its YOLO_ALLOW_PATCH_FAILURES command to the Start anyway: block. It is
// Linux-runnable: it reads only strings.
func TestStartAnywayPairedPinsTheHatchBlock(t *testing.T) {
	const label = "  run v1.1.0 ("
	const command = "  YOLO_ALLOW_PATCH_FAILURES=owner yolo "
	const heading = "ERROR: fork owner: patch series does not apply\n\nRepair:\n    git rebase abc\n\nStart anyway:\n"
	cases := []struct {
		name string
		out  string
		want bool
	}{
		{"single hatch", heading + label + "1.1.0 (the good build):\n" + command + "x\n", true},
		{"single hatch at end of output without trailing newline", heading + label + "1.1.0:\n" + command + "x", true},
		{"multi hatch, pair second", heading + "  other hatch:\n  other command\n" + label + "1.1.0:\n" + command + "x\n", true},
		{"override before Start anyway", command + "x\n\n" + heading + label + "1.1.0:\n  other command\n", false},
		{"override after the block ends at a blank line", heading + label + "1.1.0:\n  other command\n\n" + command + "x\n", false},
		{"override after a non-indented line ends the block", heading + label + "1.1.0:\n  other command\nDone.\n" + command + "x\n", false},
		{"label not directly above the command", heading + label + "1.1.0:\n  unrelated line\n" + command + "x\n", false},
		{"no label line in the block", heading + command + "x\n", false},
		{"no Start anyway heading", label + "1.1.0:\n" + command + "x\n", false},
	}
	for _, c := range cases {
		if got := startAnywayPaired(c.out, label, command); got != c.want {
			t.Errorf("%s: startAnywayPaired = %v, want %v\n%s", c.name, got, c.want, c.out)
		}
	}
}
