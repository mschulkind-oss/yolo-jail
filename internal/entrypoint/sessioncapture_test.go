package entrypoint

// sessioncapture_test.go pins capture from session homes (docs/reference/per-session-profiles.md,
// Capture from session homes, OQ-SP2) through the real boot table, over the harness sessionhome_test.go builds: a
// setting a program saved in one session's home reaches the sessions entered after it, a
// half-written file is skipped, the jail's own boot captures what the previous container left and
// then removes it, and a stray is named.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/sessionhome"
)

// editSessionSettings is session A's program saving a theme and installing a package, in its home.
func editSessionSettings(t *testing.T, p string) {
	t.Helper()
	setJSONKey(t, p, "theme", "session-theme")
	pkgs, _ := jsonKey(t, p, "packages").([]any)
	setJSONKey(t, p, "packages", append(pkgs, "npm:session-pkg"))
}

func hasPackage(t *testing.T, p, want string) bool {
	t.Helper()
	pkgs, _ := jsonKey(t, p, "packages").([]any)
	for _, v := range pkgs {
		if v == want {
			return true
		}
	}
	return false
}

func TestASettingSavedInOneSessionReachesTheNext(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, sessionA, "beta", true)
	aSettings := filepath.Join(j.sessionHome(t, sessionA), "settings.json")
	editSessionSettings(t, aSettings)
	aBefore := readBytes(t, aSettings)
	sharedBaseline := filepath.Join(j.workspace, ".yolo", "prism", "pi-settings.last_render")
	sharedBaselineBefore := readBytes(t, sharedBaseline)

	j.cleanPass(t, sessionB, "acme", true)
	if !bytes.Equal(readBytes(t, sharedBaseline), sharedBaselineBefore) {
		t.Error("the capture moved the shared baseline: it diffs and records against session A's own")
	}
	aBaseline := filepath.Join(j.workspace, ".yolo", "prism", "sessions", sessionA, "pi-settings.last_render")
	if !bytes.Equal(readBytes(t, aBaseline), aBefore) {
		t.Error("session A's baseline is not its file as captured, so the edit would be captured again")
	}
	bSettings := filepath.Join(j.sessionHome(t, sessionB), "settings.json")
	if got := jsonKey(t, bSettings, "theme"); got != "session-theme" {
		t.Errorf("session B's theme = %v, want session A's saved one", got)
	}
	if !hasPackage(t, bSettings, "npm:session-pkg") {
		t.Errorf("session B's packages lack session A's install: %v", jsonKey(t, bSettings, "packages"))
	}
	if got := defaultProviderIn(t, bSettings); got != "acme" {
		t.Errorf("session B selects %q: a capture must not carry A's profile", got)
	}
	if !bytes.Equal(readBytes(t, aSettings), aBefore) {
		t.Error("session B's pass changed session A's settings.json: a running session keeps its own copy")
	}
	// Captured once: a third session's pass captures nothing new from A, and still has it.
	j.cleanPass(t, "cccccccccccccccccccccccccccccccc", "beta", true)
	if got := jsonKey(t, filepath.Join(j.sessionHome(t, "cccccccccccccccccccccccccccccccc"), "settings.json"), "theme"); got != "session-theme" {
		t.Errorf("a later session's theme = %v", got)
	}
}

func TestAHalfWrittenSessionFileIsSkippedNeverADeletion(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	setJSONKey(t, j.shared("settings.json"), "theme", "boot-theme")
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, sessionA, "beta", true)
	aSettings := filepath.Join(j.sessionHome(t, sessionA), "settings.json")
	if err := os.WriteFile(aSettings, []byte(`{"theme": "half`), 0o644); err != nil {
		t.Fatal(err)
	}
	baseline := filepath.Join(j.workspace, ".yolo", "prism", "sessions", sessionA, "pi-settings.last_render")
	baselineBefore := readBytes(t, baseline)
	e, errw := j.pass(t, sessionB, "acme", true)
	mustBootClean(t, e, errw)
	if !bytes.Equal(readBytes(t, baseline), baselineBefore) {
		t.Error("a skipped capture moved session A's baseline, so its next whole edit would never be captured")
	}
	if got := jsonKey(t, filepath.Join(j.sessionHome(t, sessionB), "settings.json"), "theme"); got != "boot-theme" {
		t.Errorf("session B's theme = %v, want the captured boot-theme kept", got)
	}
	if string(readBytes(t, aSettings)) != `{"theme": "half` {
		t.Error("the pass touched session A's half-written file")
	}
}

func TestTheJailsBootCapturesLeftoverHomesThenRemovesThem(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, sessionA, "beta", true)
	editSessionSettings(t, filepath.Join(j.sessionHome(t, sessionA), "settings.json"))

	// The next container's own boot: the main process of a hold jail.
	e, errw := j.pass(t, "", "acme", false, JailMainEnv, JailMainHold)
	mustBootClean(t, e, errw)
	if got := jsonKey(t, j.shared("settings.json"), "theme"); got != "session-theme" {
		t.Errorf("the shared theme = %v, want the leftover session's saved one", got)
	}
	if !hasPackage(t, j.shared("settings.json"), "npm:session-pkg") {
		t.Errorf("the shared packages lack the leftover session's install")
	}
	if _, err := os.Lstat(sessionhome.SessionsRoot(filepath.Join(j.home, ".pi", "agent"))); !os.IsNotExist(err) {
		t.Errorf("the leftover session homes were not removed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(j.workspace, ".yolo", "prism", "sessions")); !os.IsNotExist(err) {
		t.Errorf("the leftover session sidecars were not removed: %v", err)
	}
	// A pass that is not the hold jail's boot removes nothing.
	j.cleanPass(t, sessionB, "acme", true)
	j.cleanPass(t, "", "acme", false)
	if _, err := os.Lstat(j.sessionHome(t, sessionB)); err != nil {
		t.Errorf("a pass that is not the jail's own boot removed a session home: %v", err)
	}
}

func TestAStrayIsNamedOnceAndKept(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, sessionA, "beta", true)
	stray := filepath.Join(j.sessionHome(t, sessionA), "new-state.json")
	if err := os.WriteFile(stray, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, errw := j.pass(t, sessionB, "acme", true)
	mustBootClean(t, e, errw)
	if n := strings.Count(errw.String(), "new-state.json"); n != 1 {
		t.Errorf("the stray is named %d times, want once:\n%s", n, errw.String())
	}
	// The jail's own boot keeps a home holding a stray, so nothing is lost (SP-D15).
	e, errw = j.pass(t, "", "acme", false, JailMainEnv, JailMainHold)
	mustBootClean(t, e, errw)
	if _, err := os.Stat(stray); err != nil {
		t.Errorf("the boot removed a session home holding a stray: %v", err)
	}
	if _, err := os.Lstat(j.sessionHome(t, sessionB)); !os.IsNotExist(err) {
		t.Errorf("the boot kept a session home holding no stray: %v", err)
	}
}

// A top-level directory the program created in its session home is what an extension does when it
// keeps state under the config dir. It belongs in the shared directory, where the program meant it
// (design §3, SHR-D4): the jail's own boot moves it there, removes the home, and the next session
// links it — so the name cannot become a stray again.
func TestTheJailsBootMovesAStrayDirectoryIntoTheSharedDirectory(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, sessionA, "beta", true)
	stray := filepath.Join(j.sessionHome(t, sessionA), "pi-web-access")
	if err := os.MkdirAll(stray, 0o755); err != nil {
		t.Fatal(err)
	}
	const stamp = `{"version":"0.45.0"}`
	if err := os.WriteFile(filepath.Join(stray, "last-seen-version.json"), []byte(stamp), 0o644); err != nil {
		t.Fatal(err)
	}
	e, errw := j.pass(t, "", "acme", false, JailMainEnv, JailMainHold)
	mustBootClean(t, e, errw)
	if got, err := os.ReadFile(j.shared(filepath.Join("pi-web-access", "last-seen-version.json"))); err != nil || string(got) != stamp {
		t.Fatalf("the stray directory did not reach the shared directory: %q (%v)", got, err)
	}
	if _, err := os.Lstat(j.sessionHome(t, sessionA)); !os.IsNotExist(err) {
		t.Errorf("the home whose stray was moved was not removed: %v", err)
	}
	if !strings.Contains(errw.String(), "moved pi-web-access") {
		t.Errorf("the boot must say what it moved:\n%s", errw.String())
	}
	// The next session links it, so the program writes through to the shared copy.
	j.cleanPass(t, sessionB, "acme", true)
	info, err := os.Lstat(filepath.Join(j.sessionHome(t, sessionB), "pi-web-access"))
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the next session did not link the repatriated directory: %v (%v)", info, err)
	}
}

// A name the shared directory already holds is two divergent copies: the boot keeps the home and
// says why, and overwrites nothing (SHR-D4).
func TestTheJailsBootKeepsAStrayWhoseNameTheSharedDirectoryHolds(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	// The shared directory already holds the name, so session A's home links it.
	if err := os.MkdirAll(j.shared("pi-web-access"), 0o755); err != nil {
		t.Fatal(err)
	}
	const mine = "mine"
	if err := os.WriteFile(j.shared(filepath.Join("pi-web-access", "last-seen-version.json")), []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	j.cleanPass(t, sessionA, "beta", true)
	// The program replaced that link with a real directory, so the home holds a stray.
	stray := filepath.Join(j.sessionHome(t, sessionA), "pi-web-access")
	if err := os.Remove(stray); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stray, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stray, "last-seen-version.json"), []byte(`{"version":"0.45.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	e, errw := j.pass(t, "", "acme", false, JailMainEnv, JailMainHold)
	mustBootClean(t, e, errw)
	if got, err := os.ReadFile(j.shared(filepath.Join("pi-web-access", "last-seen-version.json"))); err != nil || string(got) != mine {
		t.Fatalf("the boot overwrote the shared copy: %q (%v)", got, err)
	}
	if _, err := os.Stat(filepath.Join(stray, "last-seen-version.json")); err != nil {
		t.Errorf("the boot removed a home holding a stray it could not move: %v", err)
	}
	if !strings.Contains(errw.String(), "already holds that name") {
		t.Errorf("the line must say why it was kept:\n%s", errw.String())
	}
}

// M1 of the review: capturing ANOTHER session's home must take only that file's own edits, never
// the capturing pass's profile selection. A pass on no profile capturing a home a profile wrote
// used to read every key that profile's selection wrote as "deselected" and clear it from the
// shared overlay, deleting a default model the user had saved in another session (OQ-SP2).
func TestCapturingAProfiledHomeKeepsAUsersSavedSelection(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, sessionA, "acme", true)
	const d, f, g = "dddddddddddddddddddddddddddddddd", "ffffffffffffffffffffffffffffffff", "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	j.cleanPass(t, d, "", true)
	dSettings := filepath.Join(j.sessionHome(t, d), "settings.json")
	setJSONKey(t, dSettings, "defaultModel", "user-picked")
	setJSONKey(t, dSettings, "defaultProvider", "beta")
	j.cleanPass(t, f, "", true)
	j.cleanPass(t, g, "", true)
	gSettings := filepath.Join(j.sessionHome(t, g), "settings.json")
	if got := jsonKey(t, gSettings, "defaultModel"); got != "user-picked" {
		t.Errorf("a later unprofiled session's defaultModel = %v, want the one saved in session D", got)
	}
	if got := jsonKey(t, gSettings, "defaultProvider"); got != "beta" {
		t.Errorf("a later unprofiled session's defaultProvider = %v, want the one saved in session D", got)
	}
}

// The review's minor 5: the jail's own boot keeps a leftover home whose file it could not capture
// (pi mid-write when the container stopped), so the edit is read again at the next entry.
func TestTheJailsBootKeepsAHomeItCouldNotCapture(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, sessionA, "beta", true)
	aSettings := filepath.Join(j.sessionHome(t, sessionA), "settings.json")
	if err := os.WriteFile(aSettings, []byte(`{"theme": "half`), 0o644); err != nil {
		t.Fatal(err)
	}
	e, errw := j.pass(t, "", "acme", false, JailMainEnv, JailMainHold)
	mustBootClean(t, e, errw)
	if string(readBytes(t, aSettings)) != `{"theme": "half` {
		t.Error("the jail's boot removed or changed a session home whose file it could not capture")
	}
}

// The review's minor 3: a session whose render wrote its file but never replaced the seeded
// baseline is not captured, so its profile's values never reach the shared overlay as edits.
func TestAHomeWhoseRenderNeverFinishedIsNotCaptured(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, sessionA, "beta", true)
	baseline := filepath.Join(j.workspace, ".yolo", "prism", "sessions", sessionA, "pi-settings.last_render")
	if err := os.WriteFile(baseline, readBytes(t, filepath.Join(j.workspace, ".yolo", "prism", "pi-settings.last_render")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(baseline+seededBaselineSuffix, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(j.workspace, ".yolo", "prism", "pi-settings.overlay.json")
	before := readBytes(t, overlay)
	// An unprofiled pass: its layers set none of beta's selection, so nothing filters it out.
	j.cleanPass(t, sessionB, "", true)
	if !bytes.Equal(readBytes(t, overlay), before) {
		t.Errorf("an unfinished session render was captured into the shared overlay:\n%s", readBytes(t, overlay))
	}
	if got := defaultProviderIn(t, filepath.Join(j.sessionHome(t, sessionB), "settings.json")); got == "beta" {
		t.Errorf("session B selects session A's beta: A's profile reached the shared overlay")
	}
}

func TestPiCrashesJSONIsLinkedAndProducesNoStrayWarning(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, sessionA, "beta", true)

	homeA := j.sessionHome(t, sessionA)
	crashesPath := filepath.Join(homeA, "crashes.json")
	target, err := os.Readlink(crashesPath)
	if err != nil || target != j.shared("crashes.json") {
		t.Fatalf("crashes.json -> %q (%v), want a link to %s", target, err, j.shared("crashes.json"))
	}
	if err := os.WriteFile(crashesPath, []byte(`[{"error":"boom"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(j.shared("crashes.json")); err != nil {
		t.Fatalf("writing crashes.json in session home did not create the shared file: %v", err)
	}

	e, errw := j.pass(t, sessionB, "acme", true)
	mustBootClean(t, e, errw)
	if strings.Contains(errw.String(), "crashes.json") || strings.Contains(errw.String(), "session homes hold") {
		t.Errorf("unexpected stray warning for crashes.json:\n%s", errw.String())
	}

	e, errw = j.pass(t, "", "acme", false, JailMainEnv, JailMainHold)
	mustBootClean(t, e, errw)
	if strings.Contains(errw.String(), "crashes.json") || strings.Contains(errw.String(), "session homes hold") {
		t.Errorf("unexpected stray warning for crashes.json on boot:\n%s", errw.String())
	}
	if _, err := os.Lstat(homeA); !os.IsNotExist(err) {
		t.Errorf("the boot kept session A's home after crashes.json was written: %v", err)
	}
}

func TestManySessionStraysAreSummarizedAndNamePrune(t *testing.T) {
	j := newSessionHomeJail(t)
	j.cleanPass(t, "", "acme", false)
	j.cleanPass(t, sessionA, "beta", true)
	for _, name := range []string{"extra-1.jsonl", "extra-2.jsonl", "extra-3.jsonl", "extra-4.jsonl", "extra-5.jsonl"} {
		stray := filepath.Join(j.sessionHome(t, sessionA), name)
		if err := os.WriteFile(stray, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e, errw := j.pass(t, sessionB, "acme", true)
	mustBootClean(t, e, errw)
	out := errw.String()
	for _, want := range []string{
		"session homes hold 5 entries",
		"so they are kept where they are:",
		"(+2 more)",
		"yolo prune --apply --session-strays",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("warning missing %q in:\n%s", want, out)
		}
	}
}

func TestSessionHomeStrayWarningGroupsSharedReasonsAndKeepsDistinctOnes(t *testing.T) {
	home, shared := t.TempDir(), t.TempDir()
	for _, name := range []string{"a.json", "b.json"} {
		writeTestFile(t, filepath.Join(home, name), "x")
	}
	for _, dir := range []string{filepath.Join(home, "collision"), filepath.Join(shared, "collision")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	e := NewEnv(nil)
	e.Stderr = &out
	noteSessionHomeStrays(e, []sessionCaptureHome{{home: home, decl: sessionDecl{shared: shared}}})
	text := out.String()
	for _, reason := range []string{"a file may be a rendered file the program renamed", "the shared directory already holds that name"} {
		if strings.Count(text, reason) != 1 {
			t.Errorf("reason %q must appear once: %s", reason, text)
		}
	}
	for _, want := range []string{"session homes hold 3 entries", "a.json, " + filepath.Join(home, "b.json"), "collision", "yolo prune --session-strays", "yolo prune --apply --session-strays"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q: %s", want, text)
		}
	}
}
