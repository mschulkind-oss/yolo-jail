package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// A6: config-ref promised "`yolo config reset` re-seeds" a `once` host_files
// entry. That cannot happen: reset discards CAPTURED edits by deleting the §5
// sidecars (capturedSurfaces gates on mode == "capture"), and a `once` surface
// writes no sidecar at all. The doc now says to delete the file instead, which is
// what actually re-seeds — `once` keys off the destination's absence.
//
// This test pins the CODE side of that claim so the doc cannot drift back: reset
// must not consider a non-capture surface.
func TestResetOnlyCoversCaptureSurfaces(t *testing.T) {
	tgt, _ := withSidecarDir(t)
	for _, s := range capturedSurfaces(tgt, "claude", "") {
		if surfaceMode(s) != "capture" {
			t.Errorf("reset considered non-capture surface %s/%s", s.Agent, s.Name)
		}
	}
	// claude/config is unrendered, so reset must never pick it up.
	for _, s := range capturedSurfaces(tgt, "claude", "config") {
		t.Errorf("reset must not cover the unrendered claude/config: got %s/%s", s.Agent, s.Name)
	}
}

// Ruling 1 / B1: `reset` must survive adopt-on-first-migration.
//
// Deleting the two sidecars used to BE the discard: no baseline meant the next boot
// re-seeded from scratch. B1 changed that path to ADOPT the on-disk file, and "no
// baseline" is indistinguishable from "the user asked to discard" — so reset must
// also truncate the surface, or reset → no baseline → adopt resurrects the very
// edits the user discarded and reset is a silent no-op.
//
// This asserts the truncation half directly: an edited surface goes back to its
// pure render, so there is nothing left for the next boot to adopt.
func TestResetTruncatesSurfaceSoAdoptionFindsNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	s, ok := surfaceManifest().Lookup("copilot", "config")
	if !ok {
		t.Fatal("missing copilot/config")
	}
	path := expandHome(s.Path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// An "edited" surface carrying a key yolo does not assert.
	if err := os.WriteFile(path, []byte(`{"yolo":true,"myEdit":"keep-me-not"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	tgt, _ := withLocalSidecarDir(t)
	written, _, err := truncateSurfaceToPureRender(tgt, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The bytes it hands back ARE the bytes it wrote. reset re-seeds last_render from this
	// return (reseedResetBaseline), so a baseline that disagreed with the file would have the
	// next render capture the difference as a user edit — the discard coming back as a
	// tombstone instead of as nothing.
	if string(written) != string(data) {
		t.Errorf("the truncation returned a baseline that is not what it wrote:\n"+
			" returned: %q\n on disk:  %q", written, data)
	}
	if strings.Contains(string(data), "myEdit") {
		t.Errorf("reset left the discarded edit in the file, so the next boot would adopt it back:\n%s", data)
	}
	if !strings.Contains(string(data), "yolo") {
		t.Errorf("reset must leave the PURE RENDER, not an empty file:\n%s", data)
	}
}

// An absent surface stays absent: reset discards edits, it does not create files
// the jail has not written yet.
func TestResetTruncationLeavesAbsentFileAbsent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, _ := surfaceManifest().Lookup("copilot", "config")
	tgt, _ := withLocalSidecarDir(t)
	baseline, _, err := truncateSurfaceToPureRender(tgt, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(expandHome(s.Path)); !os.IsNotExist(err) {
		t.Errorf("reset created a file that did not exist (stat err = %v)", err)
	}
	// And it reports no baseline, which is what keeps reset from writing a last_render for a
	// file that does not exist: the next render would read the absent file as an empty one,
	// diff it against that baseline, and capture a tombstone for every key in it.
	if baseline != nil {
		t.Errorf("an absent surface yielded a baseline (%q) for reset to re-seed", baseline)
	}
}

// E3: `config capture` must fold the CURRENT on-disk edits into the overlay
// immediately, so `diff` reflects edits made this session instead of showing a stale
// answer until the next boot.
//
// Nothing is lost without it — every composed surface lives under a host-backed bind,
// so an edit and its baseline both survive --rm and the next boot captures normally.
// What lags is VISIBILITY, and a user checking their own divergence has no way to tell
// the answer is stale.
func TestConfigCaptureFoldsCurrentEditsImmediately(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tgt, _ := withLocalSidecarDir(t)

	s, ok := surfaceManifest().Lookup("claude", "settings")
	if !ok {
		t.Fatal("missing claude/settings")
	}
	// Seed a baseline (what yolo "last rendered") and an edited surface.
	path := expandHome(s.Path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	baseline := `{"model":"base"}`
	if err := os.WriteFile(tgt.lastRenderPath("claude", "settings"), []byte(baseline), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"model":"base","myEdit":"present"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	n, err := captureSurface(tgt, s)
	if err != nil {
		t.Fatal(err)
	}
	if n <= 0 {
		t.Fatalf("captureSurface recorded %d keys, want at least 1", n)
	}
	data, err := os.ReadFile(tgt.overlayPath("claude", "settings"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "myEdit") {
		t.Errorf("the edit was not captured into the overlay:\n%s", data)
	}
}

// With NO baseline the surface has never been rendered here, so there is nothing to
// diff against. That must be reported as "nothing to capture" rather than treated as
// an edit — capturing the whole file would freeze yolo's own output as a user edit.
func TestConfigCaptureWithNoBaselineIsANoOp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	tgt, _ := withLocalSidecarDir(t)

	s, _ := surfaceManifest().Lookup("claude", "settings")
	path := expandHome(s.Path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"model":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := captureSurface(tgt, s)
	if err != nil {
		t.Fatal(err)
	}
	if n != -1 {
		t.Errorf("captureSurface = %d, want -1 (no baseline, nothing to capture)", n)
	}
}

// Phase-0 data-loss guard: host-side (surfaces resolve against a REAL home, not a
// jail's), `capture` must REFUSE by default and only proceed with --force — so a stray
// host-side invocation cannot copy host config into a workspace. The resolved target's
// `local` is false when YOLO_VERSION is unset, which is exactly the host-side condition.
//
// ⚠ IT USED TO COVER `reset` TOO, and [OQ-CR4] took that half away deliberately: a
// host-side reset at a JAIL notch is the fourth disposition, and it acts on the workspace's
// own home overlay rather than on a real home, so the premise this guard rests on is false
// for it. What replaces the refusal there is an ordering condition — see
// confighostjailreset_test.go. The asymmetry is the ownership design's own: capture's
// premise is PRIVACY (a credential copied out of a real file into the WORKSPACE tree), which
// a workspace target does not answer and `own` answers only at the HOST notch, where the store
// is the host's own 0600 one (hostownedreset_test.go, OQ-CO3).
//
// It drives configRunW, so the RESOLUTION runs for real and the cwd has to be a scratch
// workspace — see withWorkspaceCwd's ⚠ for what a `--force` reset would otherwise delete.
func TestCaptureRefusesHostSideWithoutForce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YOLO_VERSION", "") // force the host-side branch (the target is not local)
	_, dir := withWorkspaceCwd(t)
	writeSidecar(t, dir, "claude", "settings", `{"theme":"dark"}`, `{"theme":"light"}`)

	var out, errw bytes.Buffer
	// Without --force: refused, and the sidecar is left intact.
	rc := surfaceRunW([]string{"capture", "claude/settings"}, &out, &errw)
	if rc == 0 {
		t.Errorf("capture host-side without --force should refuse, got rc=0")
	}
	if !strings.Contains(errw.String(), "refusing") {
		t.Errorf("capture refusal message unclear:\n%s", errw.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "claude-settings.overlay.json")); err != nil {
		t.Errorf("capture without --force removed the sidecar (err=%v) — it must not touch anything", err)
	}

	// With --force it proceeds — the escape hatch works.
	out.Reset()
	errw.Reset()
	if rc := surfaceRunW([]string{"capture", "claude/settings", "--force"}, &out, &errw); rc != 0 {
		t.Fatalf("capture --force host-side should proceed, got rc=%d: %s", rc, errw.String())
	}
}

// lastRenderDiffFixture seeds a workspace-local sidecar pair for one surface and
// returns overlayDiffLines against readLastRenderKeys (the comparison configPromote
// uses for the last_render sidecar).
func lastRenderDiffFixture(t *testing.T, agent, name, lastRender, overlayJSON string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	tgt, _ := withSidecarDir(t)
	surfs := capturedSurfaces(tgt, agent, name)
	if len(surfs) == 0 {
		t.Fatalf("%s/%s is not a capture surface, so the fixture proves nothing", agent, name)
	}
	if err := os.WriteFile(tgt.lastRenderPath(agent, name), []byte(lastRender), 0o644); err != nil {
		t.Fatal(err)
	}
	overlay, err := jsonx.Decode([]byte(overlayJSON))
	if err != nil {
		t.Fatal(err)
	}
	baseline := readLastRenderKeys(tgt.lastRenderFile(agent, name), surfs[0])
	return strings.Join(overlayDiffLines(overlay, baseline), "\n")
}

// A capture that is byte-for-byte the last_render baseline must decode in the
// surface's own codec (TOML for mise/config, JSON for the rest) so readLastRenderKeys
// does not fail to decode TOML and misreport it as "(added in-jail)".
func TestDiffReadsTheLastRenderInTheSurfacesOwnCodec(t *testing.T) {
	// mise/config is core's own TOML surface — no pack needed to reach it.
	got := lastRenderDiffFixture(t, "mise", "config",
		"[tools]\nneovim = \"nightly\"\n",
		`{"tools":{"neovim":"nightly"}}`)
	if strings.Contains(got, "added in-jail") {
		t.Errorf("a TOML capture identical to the last render reported as a NEW edit:\n%s", got)
	}
	if !strings.Contains(got, "redundant capture") {
		t.Errorf("a TOML capture identical to the last render was not reported redundant:\n%s", got)
	}
}

// A TOML surface whose capture genuinely differs from the last render must still read
// as a real edit — the fix above must not make every TOML key look redundant.
func TestDiffStillReportsARealTOMLEdit(t *testing.T) {
	got := lastRenderDiffFixture(t, "mise", "config",
		"[tools]\nneovim = \"nightly\"\n",
		`{"tools":{"neovim":"stable"}}`)
	if strings.Contains(got, "redundant capture") {
		t.Errorf("a changed TOML value reported as redundant:\n%s", got)
	}
	if !strings.Contains(got, `(was {"neovim": "nightly"})`) {
		t.Errorf("a changed TOML value did not report what it was:\n%s", got)
	}
}

// The codec swap alone would have traded the TOML bug for a JSON one, so this pins the
// other half: the baseline is re-encoded through the JSON codec and re-decoded with
// jsonx, which is exactly the transform agentcfg.marshalOverlay applied to the overlay
// sidecar. Without it an integer arrives as a jsonx integer literal on the overlay side
// ("5") and as float64 on the codec side ("5.0"), and every integer-valued key in a
// JSON surface starts misreporting as an edit.
func TestDiffComparesIntegersAcrossTheTwoSidecarModels(t *testing.T) {
	got := lastRenderDiffFixture(t, "claude", "settings",
		`{"cleanupPeriodDays":5}`,
		`{"cleanupPeriodDays":5}`)
	if !strings.Contains(got, "redundant capture") {
		t.Errorf("an integer key identical to the last render did not report redundant:\n%s", got)
	}
}

// TestDiffDoesNotMislabelLiveCapturedKeysAsRedundantAgainstLastRender pins the
// fix: after one boot, last_render includes the captured overlay keys
// (because ComposeStateful writes Result.Encoded to last_render). configDiff must
// compare overlay against yolo's declared render, not last_render, so live captured
// keys such as pi's extensionChangelogVersions and lastChangelogVersion are reported
// as "(added in-jail)" rather than mislabeled as redundant captures.
func TestDiffDoesNotMislabelLiveCapturedKeysAsRedundantAgainstLastRender(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	tgt, _ := withSidecarDir(t)
	t.Chdir(tgt.workspace)
	if err := os.WriteFile(filepath.Join(tgt.workspace, ".yolo-jail.toml"), []byte("packs = [\"pi\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Simulate boot 2: last_render has both yolo's defaults/managed keys AND the
	// previously captured pi changelog keys.
	lastRender := `{"defaultProjectTrust":"always","extensionChangelogVersions":{"v1":"1.0"},"lastChangelogVersion":"1.0","theme":"light/dark"}`
	overlay := `{"extensionChangelogVersions":{"v1":"1.0"},"lastChangelogVersion":"1.0"}`
	if err := os.WriteFile(tgt.lastRenderPath("pi", "settings"), []byte(lastRender), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tgt.overlayPath("pi", "settings"), []byte(overlay), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if rc := configDiff(tgt, []string{"pi/settings"}, &out, io.Discard, false); rc != 0 {
		t.Fatalf("configDiff rc=%d\n%s", rc, out.String())
	}
	got := out.String()
	if strings.Contains(got, "redundant capture") {
		t.Errorf("live captured keys were mislabeled redundant against last_render:\n%s", got)
	}
	for _, want := range []string{
		"extensionChangelogVersions",
		"lastChangelogVersion",
		"(added in-jail)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("configDiff output missing %q:\n%s", want, got)
		}
	}
}

// TestDiffReportsRedundantAndChangedAgainstDeclaredRender verifies that configDiff
// still flags a key identical to yolo's declared render (including integer values) as
// redundant, and reports a changed key with its declared "(was ...)" value.
func TestDiffReportsRedundantAndChangedAgainstDeclaredRender(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	tgt, _ := withSidecarDir(t)
	t.Chdir(tgt.workspace)
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packDir := filepath.Join(t.TempDir(), "custom")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pack := `{"name":"custom","contributes":[{"kind":"config-overlay","surface":"claude/settings","config":{"managed":{"cleanupPeriodDays":5,"theme":"light"}}}]}`
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"), []byte(pack), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := `{"packs":["claude",{"source":"file://` + packDir + `","name":"custom"}]}`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tgt.overlayPath("claude", "settings"), []byte(`{"cleanupPeriodDays":5,"theme":"dark"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if rc := configDiff(tgt, []string{"claude/settings"}, &out, io.Discard, false); rc != 0 {
		t.Fatalf("configDiff rc=%d\n%s", rc, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "cleanupPeriodDays  5 (same as yolo's declared render — redundant capture)") {
		t.Errorf("declared integer key not reported redundant:\n%s", got)
	}
	if !strings.Contains(got, `theme  "dark" (was "light")`) {
		t.Errorf("changed key did not report declared value:\n%s", got)
	}
}

// TestCaptureRetiresKeysConvergedWithDeclaredLayers verifies that captureSurface
// drops keys whose on-disk value already matches yolo's declared layers (e.g. a
// pack's config-overlay), rather than persisting them into the overlay sidecar.
func TestCaptureRetiresKeysConvergedWithDeclaredLayers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	tgt, _ := withLocalSidecarDir(t)
	t.Chdir(tgt.workspace)
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packDir := filepath.Join(t.TempDir(), "custom")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pack := `{"name":"custom","contributes":[{"kind":"config-overlay","surface":"claude/settings","config":{"managed":{"model":"declared-model"}}}]}`
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"), []byte(pack), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := `{"packs":["claude",{"source":"file://` + packDir + `","name":"custom"}]}`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	s, ok := surfaceManifest().Lookup("claude", "settings")
	if !ok {
		t.Fatal("missing claude/settings")
	}
	path := expandHome(s.Path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tgt.lastRenderPath("claude", "settings"), []byte(`{"model":"old-model"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"model":"declared-model","myEdit":"kept"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	n, err := captureSurface(tgt, s)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("captureSurface recorded %d keys, want 1 (only myEdit)", n)
	}
	data, err := os.ReadFile(tgt.overlayPath("claude", "settings"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "declared-model") || strings.Contains(string(data), `"model"`) {
		t.Errorf("converged key persisted into overlay:\n%s", data)
	}
	if !strings.Contains(string(data), "myEdit") {
		t.Errorf("live edit myEdit missing from overlay:\n%s", data)
	}
}

func TestSurfaceDiffPrintsSurfaceResetHint(t *testing.T) {
	tgt, dir := withSidecarDir(t)
	writeSidecar(t, dir, "claude", "settings", `{"theme":"dark"}`, `{"theme":"light"}`)

	var out bytes.Buffer
	if rc := configDiff(tgt, []string{"claude/settings"}, &out, io.Discard, false); rc != 0 {
		t.Fatalf("configDiff rc=%d\n%s", rc, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "Discard them with: yolo surface reset claude/settings") {
		t.Errorf("configDiff output missing updated surface reset hint:\n%s", got)
	}
	if strings.Contains(got, "yolo config reset") {
		t.Errorf("configDiff output still contains stale yolo config reset hint:\n%s", got)
	}
}
