package cli

// hostapplygateconverge_test.go pins the launch gate's per-kind convergence (JHL-D1, JHL-D2) at
// its call site: hostApplyGate is driven directly, off a terminal, beside a blocking decision in
// another kind, and each test names what would fail if the behaviour regressed.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeGateConfig rewrites the user config for a launch-gate test: `own`, the opt-in on, and the
// given pack list.
func writeGateConfig(t *testing.T, home, packList string) {
	t.Helper()
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs":[`+packList+`],"host_management":"own","host_apply_on_launch":true}`)
	stubDeclaredBins(t)
}

// THE DIRECT RETIRE (JHL-D2): a pack dropped from `packs` has its skill and file archived by the
// launch itself, with no --assert and no prompt, and the launch discloses each path and where it
// went. Driven through hostApplyGate off a terminal, so the call site is pinned.
func TestHostApplyGateRetiresADroppedPackDirectly(t *testing.T) {
	home, _ := dropFixture(t, dropPackJSON)
	writeGateConfig(t, home, `"claude",{"source":"file://`+dropPackDirOf(t, home)+`","name":"dropme"}`)
	if rc, report := applyWith(t, true, nil); rc != 0 {
		t.Fatalf("first apply rc=%d\n%s", rc, report)
	}
	skill, file := deliveredPaths(home)
	mustExist(t, skill, "the first apply delivered it")
	// Dropped from the config after the apply delivered it.
	writeGateConfig(t, home, `"claude"`)
	setGateTTY(t, false)

	stdin := &yesTrap{}
	var errw bytes.Buffer
	if !hostApplyGate(&errw, stdin, "claude") {
		t.Fatalf("a retire must not stop the launch:\n%s", errw.String())
	}
	report := errw.String()
	if stdin.read {
		t.Errorf("the launch asked a retire question through its buffer:\n%s", report)
	}
	mustNotExist(t, skill, "its pack left the config, so the launch retires it")
	mustNotExist(t, file, "its pack left the config, so the launch retires it")
	if archived := archivedUnder(t, home); len(archived) == 0 {
		t.Error("the direct retire must archive, not delete")
	}
	// NON-SUPPRESSIBLE DISCLOSURE: each retired path and where its archive went.
	if !strings.Contains(report, "retired") || !strings.Contains(report, "archive:") {
		t.Errorf("the launch must disclose the retire and the archive location:\n%s", report)
	}
	if !strings.Contains(report, string(hostArchiveRoot(archiveBucketRetired))) {
		t.Errorf("the disclosure must name the retired archive root %s:\n%s",
			hostArchiveRoot(archiveBucketRetired), report)
	}
}

// AN EMPTY `packs` RETIRES TOO (JHL-D2): packs = [] is still a complete pack set, so the direct
// retire runs there as well, with the same disclosure.
func TestHostApplyGateRetiresEverythingWhenPacksIsEmpty(t *testing.T) {
	home, _ := dropFixture(t, dropPackJSON)
	writeGateConfig(t, home, `"claude",{"source":"file://`+dropPackDirOf(t, home)+`","name":"dropme"}`)
	if rc, report := applyWith(t, true, nil); rc != 0 {
		t.Fatalf("first apply rc=%d\n%s", rc, report)
	}
	skill, file := deliveredPaths(home)
	writeGateConfig(t, home, ``)
	setGateTTY(t, false)

	var errw bytes.Buffer
	if !hostApplyGate(&errw, &yesTrap{}, "claude") {
		t.Fatalf("an empty packs list must not stop the launch:\n%s", errw.String())
	}
	mustNotExist(t, skill, "the packs list is empty, so every pack is dropped")
	mustNotExist(t, file, "the packs list is empty, so every pack is dropped")
	if !strings.Contains(errw.String(), "retired") {
		t.Errorf("the empty-packs retire must be disclosed:\n%s", errw.String())
	}
}

// NON-BLOCKED CONVERGENCE BESIDE A BLOCKING DECISION (JHL-D1, c2): a user skill the claude pack
// would adopt is a blocking decision off a terminal, and it is isolated — but the managed settings
// drift beside it is rendered back in the same launch, with no --assert.
func TestHostApplyGateConvergesNonBlockedSurfacesBesideAnAdoption(t *testing.T) {
	_, skill := adoptionHome(t)
	home := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(skill))))
	settings := driftTheHome(t, home)
	drifted, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	setGateTTY(t, false)

	var errw bytes.Buffer
	if !hostApplyGate(&errw, &yesTrap{}, "claude") {
		t.Fatalf("a blocked kind must not stop the launch:\n%s", errw.String())
	}
	if _, err := os.Stat(skill); err != nil {
		t.Errorf("the adoption is blocked off a terminal, so the user's skill must stay: %v\n%s",
			err, errw.String())
	}
	got, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(got, drifted) {
		t.Errorf("the non-blocked settings drift was not rendered beside the blocked adoption:\n%s",
			errw.String())
	}
}

// dropPackDirOf recovers the drop fixture's pack directory from the config dropFixture wrote.
func dropPackDirOf(t *testing.T, home string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".config", "yolo-jail", "config.jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	i := strings.Index(s, "file://")
	if i < 0 {
		t.Fatalf("fixture bug: no pack source in %s", s)
	}
	rest := s[i+len("file://"):]
	return rest[:strings.Index(rest, `"`)]
}
