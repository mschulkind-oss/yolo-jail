package cli

// packbriefingderive_test.go pins the authoring-time view of a computed briefing producer:
// `yolo pack lint` lists it from the declaration alone (never invoking a producer body), checks
// the registration pairing both ways, and `yolo pack footprint` discloses the declared reads
// before launch without a credential or exec banner. All through packMain, so deleting the
// call sites fails them.

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

const producerManifest = `{"name":"house","contributes":[` +
	`{"kind":"briefing","derive":"finishing","agents":["claude","pi"],"reads":[{"access":"git","optional":true}]}]}`

func producerPack(t *testing.T, lua string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "pack.json"), producerManifest)
	if lua != "" {
		writeFile(t, filepath.Join(dir, "derive.lua"), lua)
	}
	return dir
}

func TestPackLintListsBriefingProducerWithoutInvokingIt(t *testing.T) {
	// The body raises: were lint to invoke it, the run would fail.
	dir := producerPack(t, `yolo.briefing("finishing", function(ctx) error("must not run") end)`)
	rc, report := lintReport(t, dir)
	if rc != 0 {
		t.Fatalf("lint rc=%d:\n%s", rc, report)
	}
	if !hasLine(report, "derive:finishing → claude, pi (reads access: git, optional)") {
		t.Errorf("lint does not list the producer:\n%s", report)
	}
	if strings.Contains(report, "must not run") {
		t.Errorf("lint invoked a producer body:\n%s", report)
	}
}

func TestPackLintWarnsOnDeclaredProducerWithNoRegistration(t *testing.T) {
	for name, lua := range map[string]string{"no derive.lua": "", "script registers nothing": "-- empty\n"} {
		t.Run(name, func(t *testing.T) {
			rc, report := lintReport(t, producerPack(t, lua))
			if rc != 0 {
				t.Fatalf("lint rc=%d, want a warning only:\n%s", rc, report)
			}
			if !hasLine(report, "⚠", "`derive` \"finishing\" is declared", "registers no yolo.briefing") {
				t.Errorf("no missing-registration warning:\n%s", report)
			}
		})
	}
}

func TestPackLintRefusesSurplusRegistrationAndDuplicate(t *testing.T) {
	for name, lua := range map[string]string{
		"surplus": `yolo.briefing("finishing", function() return "" end)
yolo.briefing("extra", function() return "" end)`,
		"duplicate": `yolo.briefing("finishing", function() return "" end)
yolo.briefing("finishing", function() return "" end)`,
	} {
		t.Run(name, func(t *testing.T) {
			rc, report := lintReport(t, producerPack(t, lua))
			if rc == 0 {
				t.Fatalf("lint passed:\n%s", report)
			}
		})
	}
	_, report := lintReport(t, producerPack(t, `yolo.briefing("extra", function() return "" end)
yolo.briefing("finishing", function() return "" end)`))
	if !hasLine(report, "✗", `registers yolo.briefing("extra")`) {
		t.Errorf("surplus refusal does not name the registration:\n%s", report)
	}
}

func TestPackFootprintDisclosesProducerReadsWithoutABanner(t *testing.T) {
	dir := producerPack(t, `yolo.briefing("finishing", function() return "" end)`)
	var out, errw bytes.Buffer
	if rc := packMain([]string{"footprint", dir}, &out, &errw, false); rc != 0 {
		t.Fatalf("footprint rc=%d: %s", rc, errw.String())
	}
	report := out.String()
	if !hasLine(report, "briefing", "computed by derive:finishing", "reads access: git, optional") {
		t.Errorf("footprint does not disclose the declared read:\n%s", report)
	}
	if strings.Contains(report, "RUNS CODE") || strings.Contains(report, "⚠ review") {
		t.Errorf("a producer's read added a credential/exec banner:\n%s", report)
	}
}
