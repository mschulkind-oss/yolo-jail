package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

// terminateWorkspace builds a host-side workspace the way a torn-down jail leaves
// one: the prism sidecar dir with a last_render baseline, and the ws_state overlay
// holding the (edited) surface file at the podman location.
// It also pins HOME at an empty temp dir. Not hygiene for its own sake: a
// regression that resolved surfaces through expandHome would otherwise read the
// developer's (or the CI runner's) REAL dotfiles, which both hides the bug behind
// ambient state and makes the test capture whatever happens to be in that home.
func terminateWorkspace(t *testing.T, rel, baseline, current string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	prism := filepath.Join(ws, ".yolo", "prism")
	if err := os.MkdirAll(prism, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prism, "claude-settings.last_render"),
		[]byte(baseline), 0o644); err != nil {
		t.Fatal(err)
	}
	surface := filepath.Join(ws, ".yolo", "home", rel)
	if err := os.MkdirAll(filepath.Dir(surface), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(surface, []byte(current), 0o644); err != nil {
		t.Fatal(err)
	}
	return ws
}

func readOverlay(t *testing.T, ws, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(ws, ".yolo", "prism", name+".overlay.json"))
	if err != nil {
		return ""
	}
	return string(data)
}

// TestCaptureOnTerminateFoldsThisSessionsEdits is E3 itself: after the jail is
// gone, an edit made inside it is in the overlay, so `yolo config diff` answers
// about the session that just ended.
func TestCaptureOnTerminateFoldsThisSessionsEdits(t *testing.T) {
	ws := terminateWorkspace(t, filepath.Join("claude", "settings.json"),
		`{"model":"base"}`, `{"model":"base","myEdit":"present"}`)

	var warnings []string
	captureOnTerminateIn(ws, paths.LegacyHomeState(ws), "podman", func(m string) { warnings = append(warnings, m) })

	if got := readOverlay(t, ws, "claude-settings"); !strings.Contains(got, "myEdit") {
		t.Errorf("the in-jail edit was not captured at teardown:\n%s", got)
	}
	if len(warnings) != 0 {
		t.Errorf("clean teardown warned: %v", warnings)
	}
}

// TestCaptureOnTerminateUsesTheStoreBesideTheHome (named-setups-plan.md SUP-D35): a jail that
// bound a setup's home is captured against the baseline beside that home,
// `.yolo/setups/<name>/prism`, never the legacy home's `.yolo/prism`, which another setup's boots
// keep. Red if captureOnTerminateIn goes back to one store per project.
func TestCaptureOnTerminateUsesTheStoreBesideTheHome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	setupStore := filepath.Join(paths.SetupStateDir(ws, "lab"), "prism")
	legacyStore := filepath.Join(paths.WorkspaceStateDir(ws), "prism")
	for dir, baseline := range map[string]string{
		setupStore:  `{"model":"base"}`,
		legacyStore: `{"model":"base","myEdit":"present"}`, // another setup's render: no edit against it
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "claude-settings.last_render"), []byte(baseline), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	home := paths.SetupHomeState(ws, "lab")
	surface := filepath.Join(home, "claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(surface), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(surface, []byte(`{"model":"base","myEdit":"present"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	captureOnTerminateIn(ws, home, "podman", func(string) {})

	data, err := os.ReadFile(filepath.Join(setupStore, "claude-settings.overlay.json"))
	if err != nil || !strings.Contains(string(data), "myEdit") {
		t.Errorf("the edit was not captured into the store beside the setup's home: %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(legacyStore, "claude-settings.overlay.json")); !os.IsNotExist(err) {
		t.Errorf("the capture wrote the legacy home's store (err %v)", err)
	}
}

// TestCaptureOnTerminateNeverReadsTheRealHome is the privacy guard, and the reason
// this cannot reuse expandHome. Host-side, `~` is the invoking HUMAN's home; a
// capture that resolved there would copy their own dotfiles into the workspace
// overlay (BACKLOG G2), which is exactly what refuseHostSideWrite refuses the
// interactive command at the host to prevent.
func TestCaptureOnTerminateNeverReadsTheRealHome(t *testing.T) {
	// The workspace's own copy carries one edit...
	ws := terminateWorkspace(t, filepath.Join("claude", "settings.json"),
		`{"model":"base"}`, `{"model":"base","jailEdit":"present"}`)
	// ...and a real dotfile at the surface's `~` path carries a different one, with
	// a key nothing else has. (After terminateWorkspace, which pins HOME itself.)
	home := t.TempDir()
	t.Setenv("HOME", home)
	realHome := filepath.Join(home, ".claude")
	if err := os.MkdirAll(realHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realHome, "settings.json"),
		[]byte(`{"model":"base","hostOnlySecret":"leaked"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	captureOnTerminateIn(ws, paths.LegacyHomeState(ws), "podman", func(string) {})

	got := readOverlay(t, ws, "claude-settings")
	if strings.Contains(got, "hostOnlySecret") {
		t.Errorf("capture-on-terminate read the invoking user's REAL home:\n%s", got)
	}
	if !strings.Contains(got, "jailEdit") {
		t.Errorf("capture-on-terminate did not read the workspace's own copy:\n%s", got)
	}
}

// TestCaptureOnTerminateNeverBreaksTeardown is R7. A capture failure warns and the
// teardown proceeds — a jail that will not exit cleanly because an observability
// fold failed is a worse bug than the stale `diff` this fixes.
func TestCaptureOnTerminateNeverBreaksTeardown(t *testing.T) {
	ws := terminateWorkspace(t, filepath.Join("claude", "settings.json"),
		`{"model":"base"}`, `{"model":"base","myEdit":"present"}`)
	// Make the sidecar dir unwritable so the overlay write fails.
	prism := filepath.Join(ws, ".yolo", "prism")
	if err := os.Chmod(prism, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(prism, 0o755) })
	if f, err := os.OpenFile(filepath.Join(prism, "probe"), os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		// Running as root (the jail's own uid) ignores the mode bits, so the write
		// would succeed and the assertion would be vacuous. Fall back to making the
		// overlay path a NON-EMPTY DIRECTORY, which no uid can write a file over (the
		// capture replaces anything else at a sidecar name, an empty directory included,
		// but it removes nothing with content under it).
		_ = f.Close()
		_ = os.Remove(filepath.Join(prism, "probe"))
		_ = os.Chmod(prism, 0o755)
		overlayDir := filepath.Join(prism, "claude-settings.overlay.json")
		if err := os.MkdirAll(filepath.Join(overlayDir, "keep"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var warnings []string
	captureOnTerminateIn(ws, paths.LegacyHomeState(ws), "podman", func(m string) { warnings = append(warnings, m) })

	if len(warnings) == 0 {
		t.Fatal("a failed capture must warn — silence makes the stale diff undiagnosable")
	}
	if !strings.Contains(strings.Join(warnings, "\n"), "claude/settings") {
		t.Errorf("the warning does not name the surface: %v", warnings)
	}
}

// TestCaptureOnTerminateSurvivesAPanickingCapture: the recover is part of R7, not
// belt-and-braces. A nil-map or index panic deep in the compose engine must still
// leave the teardown running.
func TestCaptureOnTerminateSurvivesAPanickingCapture(t *testing.T) {
	ws := t.TempDir()
	// A sidecar dir that is a FILE, not a dir: Stat succeeds, IsDir is false.
	if err := os.MkdirAll(filepath.Join(ws, ".yolo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".yolo", "prism"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	captureOnTerminateIn(ws, paths.LegacyHomeState(ws), "podman", func(string) {}) // must simply return
}

// TestCaptureOnTerminateIsANoOpWithoutABaseline: a workspace no jail has rendered
// into has no last_render, so there is nothing to tell an edit from yolo's own
// output. It must record nothing rather than freeze the whole file as an edit.
func TestCaptureOnTerminateIsANoOpWithoutABaseline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	prism := filepath.Join(ws, ".yolo", "prism")
	if err := os.MkdirAll(prism, 0o755); err != nil {
		t.Fatal(err)
	}
	surface := filepath.Join(ws, ".yolo", "home", "claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(surface), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(surface, []byte(`{"model":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	captureOnTerminateIn(ws, paths.LegacyHomeState(ws), "podman", func(string) {})

	if got := readOverlay(t, ws, "claude-settings"); got != "" {
		t.Errorf("captured with no baseline — yolo's own output would freeze as an edit:\n%s", got)
	}
}

// TestJailHomeHostPath pins, through jailHomeSurfaceRel and configTarget.surfaceStateFile, the two backend layouts and the decline. The rule is
// load-bearing: get it wrong and capture either reads nothing (silent no-op) or
// reads the wrong file.
func TestJailHomeHostPath(t *testing.T) {
	ws := t.TempDir()
	mk := func(rel string) {
		t.Helper()
		p := filepath.Join(ws, ".yolo", "home", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// podman: the writable overlay is named with the leading dot stripped.
	mk("claude/settings.json")
	mk("config/mise/config.toml")
	mk("go/env")
	// Apple Container: the whole ws_state IS the home, so the dot survives.
	mk(".gemini/antigravity-cli/settings.json")

	cases := []struct {
		runtime, surface, wantRel string
		wantOK                    bool
	}{
		{"podman", "~/.claude/settings.json", "claude/settings.json", true},
		{"podman", "~/.config/mise/config.toml", "config/mise/config.toml", true},
		{"podman", "~/go/env", "go/env", true}, // no dot to strip
		{"container", "~/.gemini/antigravity-cli/settings.json",
			".gemini/antigravity-cli/settings.json", true},
		// macos-user: HOME IS the workspace's sidecar in both modes (MMP-D5, MMP-D25), so the dot
		// survives as on Apple Container. Stripping it read the podman spelling and folded
		// nothing (the Mac run of 2026-11-03, TestMacosUserCapturesConfigEditsWhenTheSessionEnds).
		{"macos-user", "~/.gemini/antigravity-cli/settings.json",
			".gemini/antigravity-cli/settings.json", true},
		{"macos-user", "~/.claude/settings.json", "", false},
		// Declines: wrong layout for the runtime, absent file, non-home path.
		{"container", "~/.claude/settings.json", "", false},
		{"podman", "~/.gemini/antigravity-cli/settings.json", "", false},
		{"podman", "~/.nothing/here.json", "", false},
		{"podman", "/etc/passwd", "", false},
	}
	home, err := os.OpenRoot(filepath.Join(ws, ".yolo", "home"))
	if err != nil {
		t.Fatal(err)
	}
	defer home.Close()
	for _, tc := range cases {
		got, ok := jailHomeSurfaceRel(home, tc.runtime, tc.surface)
		if ok != tc.wantOK {
			t.Errorf("jailHomeSurfaceRel(%s, %q) ok = %v, want %v", tc.runtime, tc.surface, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if want := filepath.FromSlash(tc.wantRel); got != want {
			t.Errorf("jailHomeSurfaceRel(%s, %q) = %q, want %q", tc.runtime, tc.surface, got, want)
		}
		// A workspace target's `yolo config` verbs answer the same file, beneath the overlay.
		f, ok := configTarget{notch: render.KindJail, workspace: ws, runtime: tc.runtime}.surfaceStateFile(tc.surface)
		if want := filepath.Join(ws, ".yolo", "home", filepath.FromSlash(tc.wantRel)); !ok || !f.rooted() || f.path() != want {
			t.Errorf("surfaceStateFile(%s, %q) = %q (rooted %v), %v, want %q", tc.runtime, tc.surface,
				f.path(), f.rooted(), ok, want)
		}
	}
}

// TestTerminateCaptureSurfacesCoversCaptureModeAndUserSidecars: the surface set is
// the manifest's capture-mode surfaces plus the host_files (`user`) sidecars, which
// live in config rather than the manifest and so must be discovered from disk.
func TestTerminateCaptureSurfacesCoversCaptureModeAndUserSidecars(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "user-_2egitconfig.overlay.json"),
		[]byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got := terminateCaptureSurfaces(r)

	byKey := map[string]manifest.Surface{}
	for _, s := range got {
		byKey[s.Agent+"/"+s.Name] = s
	}
	if _, ok := byKey["claude/settings"]; !ok {
		t.Errorf("claude/settings (mode: capture) missing from the surface set: %v", byKey)
	}
	u, ok := byKey["user/_2egitconfig"]
	if !ok {
		t.Fatalf("the host_files sidecar was not discovered: %v", byKey)
	}
	if u.Path != "~/.gitconfig" {
		t.Errorf("user sidecar path = %q, want ~/.gitconfig (the slug must be unescaped)", u.Path)
	}
	// A non-capture surface must not be in the set: capture is never implicit.
	for k := range byKey {
		if k == "claude/config" || k == "copilot/mcp" {
			t.Errorf("%s is not a capture surface but was included", k)
		}
	}
}

// writeTeardownSurface seeds one surface's baseline, composed file and a stale overlay
// sentinel under a podman workspace, as a torn-down jail leaves them. The sentinel is what a
// skipped capture must leave untouched: a capture that ran would rewrite the overlay.
func writeTeardownSurface(t *testing.T, ws, agentName, name, rel, baseline, current string) string {
	t.Helper()
	prism := filepath.Join(ws, ".yolo", "prism")
	if err := os.MkdirAll(prism, 0o755); err != nil {
		t.Fatal(err)
	}
	sidecar := filepath.Join(prism, agentName+"-"+name)
	if err := os.WriteFile(sidecar+".last_render", []byte(baseline), 0o644); err != nil {
		t.Fatal(err)
	}
	const sentinel = `{"sentinel":true}`
	if err := os.WriteFile(sidecar+".overlay.json", []byte(sentinel), 0o644); err != nil {
		t.Fatal(err)
	}
	surface := filepath.Join(ws, ".yolo", "home", rel)
	if err := os.MkdirAll(filepath.Dir(surface), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(surface, []byte(current), 0o644); err != nil {
		t.Fatal(err)
	}
	return sidecar + ".overlay.json"
}

// TestCaptureOnTerminateLeavesAnUneditedSurfaceAlone (CBT-D16): a surface whose file equals
// yolo's last render byte for byte has no edit, so the teardown capture writes none of its
// capture files. Red if the teardown drops the comparison and captures every surface.
func TestCaptureOnTerminateLeavesAnUneditedSurfaceAlone(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	const same = `{"model":"base"}`
	overlay := writeTeardownSurface(t, ws, "claude", "settings",
		filepath.Join("claude", "settings.json"), same, same)

	captureOnTerminateIn(ws, paths.LegacyHomeState(ws), "podman", func(string) {})

	data, err := os.ReadFile(overlay)
	if err != nil || string(data) != `{"sentinel":true}` {
		t.Errorf("an unedited surface's capture file was rewritten: %q, %v", data, err)
	}
}

// TestCaptureOnTerminateCapturesOnlyTheEditedSurface (CBT-D16): with one edited and one
// unedited surface in the same teardown, only the edited one is captured. Both go through the
// teardown hook, so dropping the comparison fails the unedited half.
func TestCaptureOnTerminateCapturesOnlyTheEditedSurface(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	edited := writeTeardownSurface(t, ws, "claude", "settings",
		filepath.Join("claude", "settings.json"), `{"model":"base"}`, `{"model":"base","myEdit":"present"}`)
	unedited := writeTeardownSurface(t, ws, "pi", "settings",
		filepath.Join("pi", "agent", "settings.json"), `{"theme":"dark"}`, `{"theme":"dark"}`)

	captureOnTerminateIn(ws, paths.LegacyHomeState(ws), "podman", func(string) {})

	if data, err := os.ReadFile(edited); err != nil || !strings.Contains(string(data), "myEdit") {
		t.Errorf("the edited surface was not captured: %q, %v", data, err)
	}
	if data, err := os.ReadFile(unedited); err != nil || string(data) != `{"sentinel":true}` {
		t.Errorf("the unedited surface's capture file was rewritten: %q, %v", data, err)
	}
}
