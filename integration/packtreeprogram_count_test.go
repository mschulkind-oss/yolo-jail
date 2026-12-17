package integration

import "testing"

// TestCountPrebuiltDisclosuresSplitsBySurface pins the line-prefix counter the prebuilt tests
// rely on: the run-surface copy is unprefixed, the host-floor copy carries "yolo host: ", and an
// aggregate count would conflate them. It runs without a jail.
func TestCountPrebuiltDisclosuresSplitsBySurface(t *testing.T) {
	const line = "x: prebuilt artifact from pack p (no tools/x in the pack) — sha256 abc verified, u"
	out := "noise\n" + line + "\nyolo host: " + line + "\nother line\n"
	run, host := countPrebuiltDisclosures(out, line)
	if run != 1 || host != 1 {
		t.Fatalf("countPrebuiltDisclosures = run %d, host %d; want 1, 1", run, host)
	}
	if run, host := countPrebuiltDisclosures("nothing here\n", line); run != 0 || host != 0 {
		t.Errorf("no disclosure counted as run %d, host %d", run, host)
	}
	if run, host := countPrebuiltDisclosures(line+"\n"+line+"\n", line); run != 2 || host != 0 {
		t.Errorf("two run-surface lines counted as run %d, host %d; want 2, 0", run, host)
	}
}
