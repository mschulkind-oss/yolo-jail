package integration

// compat_import_try_test.go is the container integration tier for
// docs/reference/sandvault-safehouse-compat.md: `yolo try safehouse --trust-workdir-config`,
// required source lock enforcement against workspace `workspace_readonly` overrides (`[]` and
// legacy JSONC `null`), `yolo import safehouse` applying on the next fresh launch with its
// one-line disclosure, and `yolo import --remove` clearing the imported layer.
//
// All tests run offline with no real agents or host accounts.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

func TestCompatTrySafehouseAndSourceLockSurvivesOverrides(t *testing.T) {
	requireJail(t)

	roSrc := t.TempDir()
	const marker = "safehouse-ro-marker"
	if err := os.WriteFile(filepath.Join(roSrc, "marker.txt"), []byte(marker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	roBase := filepath.Base(roSrc)

	cases := []struct {
		name  string
		setup func(t *testing.T) string
	}{
		{
			name: "toml-empty-list",
			setup: func(t *testing.T) string {
				return writeWorkspaceTOML(t, "workspace_readonly = []\n")
			},
		},
		{
			name: "legacy-jsonc-null",
			setup: func(t *testing.T) string {
				return writeProject(t, "{\"workspace_readonly\": null}\n")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.setup(t)
			safehouseBody := "add-dirs-ro=" + roSrc + "\n"
			safehousePath := filepath.Join(dir, ".safehouse")
			if err := os.WriteFile(safehousePath, []byte(safehouseBody), 0o644); err != nil {
				t.Fatal(err)
			}

			// Approve the workspace config non-interactively so `yolo try` does not
			// hit the TTY config-approval prompt for `workspace_readonly`.
			chk := runYoloCLI(t, dir, "check", "--no-build", config.AcceptConfigChangesFlag)
			if chk.rc != 0 {
				t.Fatalf("yolo check --accept-config-changes failed: rc %d\n%s", chk.rc, chk.combined())
			}

			script := "cat /ctx/" + roBase + "/marker.txt\n" +
				"touch /ctx/" + roBase + "/nope 2>/dev/null || echo RO-MOUNT-LOCKED\n" +
				"touch /workspace/.safehouse 2>/dev/null || echo SAFEHOUSE-LOCKED\n"
			r := runYoloCLI(t, dir, "try", "safehouse", "--trust-workdir-config", "--", "bash", "-lc", script)
			if r.rc != 0 {
				t.Fatalf("yolo try safehouse failed: rc %d\n%s", r.rc, r.combined())
			}

			for _, want := range []string{marker, "RO-MOUNT-LOCKED", "SAFEHOUSE-LOCKED"} {
				if !strings.Contains(r.stdout, want) {
					t.Errorf("jail stdout missing %q:\n%s", want, r.combined())
				}
			}
			for _, want := range []string{
				"Trying yolo on your Agent Safehouse",
				"no configuration written",
				"undo with: rm -rf .yolo",
				"Keep it: yolo import safehouse",
			} {
				if !strings.Contains(r.stderr, want) {
					t.Errorf("trial disclosure missing %q:\n%s", want, r.stderr)
				}
			}

			if _, err := os.Stat(filepath.Join(roSrc, "nope")); err == nil {
				t.Errorf("read-only mount allowed write to host path %s", roSrc)
			}
			gotSafehouse, err := os.ReadFile(safehousePath)
			if err != nil || string(gotSafehouse) != safehouseBody {
				t.Errorf(".safehouse changed on host: err=%v body=%q", err, string(gotSafehouse))
			}

			canonDir, _ := filepath.EvalSymlinks(dir)
			if canonDir == "" {
				canonDir = dir
			}
			if _, err := os.Stat(config.ImportedFilePath(canonDir)); !os.IsNotExist(err) {
				t.Errorf("yolo try must not write %s", config.ImportedFilePath(canonDir))
			}
		})
	}
}

func TestCompatImportSafehouseAndRemove(t *testing.T) {
	requireJail(t)

	roSrc := t.TempDir()
	const marker = "imported-ro-marker"
	if err := os.WriteFile(filepath.Join(roSrc, "marker.txt"), []byte(marker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	roBase := filepath.Base(roSrc)

	dir := writeWorkspaceTOML(t, "workspace_readonly = []\n")
	safehousePath := filepath.Join(dir, ".safehouse")
	if err := os.WriteFile(safehousePath, []byte("add-dirs-ro="+roSrc+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	imp := runYoloCLI(t, dir, "import", "safehouse", "--trust-workdir-config", "--", "bash", "-lc", "true")
	if imp.rc != 0 {
		t.Fatalf("yolo import safehouse failed: rc %d\n%s", imp.rc, imp.combined())
	}

	canonDir, _ := filepath.EvalSymlinks(dir)
	if canonDir == "" {
		canonDir = dir
	}
	impPath := config.ImportedFilePath(canonDir)
	if _, err := os.Stat(impPath); err != nil {
		t.Fatalf("expected imported file at %s: %v", impPath, err)
	}

	// Next fresh launch reads .imported.toml, prints the one-line disclosure,
	// delivers the read-only mount, and enforces the .safehouse source lock
	// despite `workspace_readonly = []` in yolo-jail.toml.
	launch := runYolo(t, dir,
		"cat /ctx/"+roBase+"/marker.txt\n"+
			"touch /workspace/.safehouse 2>/dev/null || echo SAFEHOUSE-LOCKED\n")
	if launch.rc != 0 {
		t.Fatalf("fresh launch after import failed: rc %d\n%s", launch.rc, launch.combined())
	}
	if !strings.Contains(launch.combined(), "Imported from safehouse: "+impPath) {
		t.Errorf("missing one-line import disclosure (%q):\n%s", "Imported from safehouse: "+impPath, launch.combined())
	}
	for _, want := range []string{marker, "SAFEHOUSE-LOCKED"} {
		if !strings.Contains(launch.stdout, want) {
			t.Errorf("imported launch stdout missing %q:\n%s", want, launch.combined())
		}
	}

	// `yolo import --remove` clears the imported file for the next fresh launch.
	rm := runYoloCLI(t, dir, "import", "--remove")
	if rm.rc != 0 {
		t.Fatalf("yolo import --remove failed: rc %d\n%s", rm.rc, rm.combined())
	}
	if _, err := os.Stat(impPath); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed, stat err=%v", impPath, err)
	}

	after := runYolo(t, dir,
		"[ ! -e /ctx/"+roBase+" ] && echo CTX-GONE\n"+
			"touch /workspace/.safehouse && echo SAFEHOUSE-WRITABLE\n")
	if after.rc != 0 {
		t.Fatalf("fresh launch after import --remove failed: rc %d\n%s", after.rc, after.combined())
	}
	if strings.Contains(after.combined(), "Imported from safehouse:") {
		t.Errorf("launch after import --remove still printed import disclosure:\n%s", after.combined())
	}
	for _, want := range []string{"CTX-GONE", "SAFEHOUSE-WRITABLE"} {
		if !strings.Contains(after.stdout, want) {
			t.Errorf("post-remove launch stdout missing %q:\n%s", want, after.combined())
		}
	}
}
