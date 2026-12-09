package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testconfig"
)

func TestHostApplyCompactsScopedPackSummaryByDefaultAndRestoresUnderVerbose(t *testing.T) {
	project := testconfig.Workspace(t, "")
	user := testconfig.User(t, "host_management = \"own\"\npacks = [{ pack = \"local/corpus\", skills = { dir = \"skills\", exclude = [\"skip-me\"] } }]\n")
	t.Setenv("HOME", user.Root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(user.Root, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(user.Root, ".local/share"))
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	t.Setenv(paths.VerboseEnv, "")

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(project.Root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })

	corpus := filepath.Join(filepath.Dir(user.Path), "packs/corpus")
	for _, name := range []string{"alpha", "beta", "gamma", "delta", "skip-me"} {
		dir := filepath.Join(corpus, "skills", name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\n---\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	var out, errw bytes.Buffer
	rc := applyMain([]string{"--setup", "host-self"}, &out, &errw, false, nil)
	if rc != 0 {
		t.Fatalf("host apply default rc=%d\nout:\n%s\nerr:\n%s", rc, out.String(), errw.String())
	}
	defaultOut := out.String()
	if !strings.Contains(defaultOut, "scoped pack local/corpus: 4 of 5 (alpha, beta, delta, +1 more)") {
		t.Fatalf("default output missing compact scoped pack summary:\n%s", defaultOut)
	}
	for _, forbidden := range []string{
		"candidates:",
		"excluded:",
		"projection ",
		"origin:",
		"copied selected carrier:",
		"delivers registration",
		"marker name rewritten",
	} {
		if strings.Contains(defaultOut, forbidden) {
			t.Fatalf("default output leaked verbose scoped-pack line %q:\n%s", forbidden, defaultOut)
		}
	}

	// Under --verbose (YOLO_VERBOSE=1, as set by the global --verbose flag),
	// the full scoped-pack projection details are preserved.
	t.Setenv(paths.VerboseEnv, "1")
	out.Reset()
	errw.Reset()
	rc = applyMain([]string{"--setup", "host-self"}, &out, &errw, false, nil)
	if rc != 0 {
		t.Fatalf("host apply verbose rc=%d\nout:\n%s\nerr:\n%s", rc, out.String(), errw.String())
	}
	verboseOut := out.String()
	for _, want := range []string{
		"scoped pack local/corpus:",
		"candidates:",
		"excluded:",
		"projection ",
		"origin:",
	} {
		if !strings.Contains(verboseOut, want) {
			t.Fatalf("verbose output missing %q:\n%s", want, verboseOut)
		}
	}
}
