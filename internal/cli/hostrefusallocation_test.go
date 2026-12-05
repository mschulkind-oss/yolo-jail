package cli

// hostrefusallocation_test.go pins the HOST notch naming where a refused key was written
// (userguide/reference/configuration.md#the-config-files). `yolo host`
// runs the provider and profile section of validation over the user scope alone, through its
// own call site (hostProviderSectionRefusal), so the location the launch and `yolo check` print
// has to reach this refusal separately — and this test drives the verb itself.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostLaunchRefusalNamesTheIncludedFileAndLine(t *testing.T) {
	rc, env, errs := hostGateRunIn(t, `{`+hostProfileKeyPacks+`, "include_if_found": ["old.jsonc"]}`,
		nil, nil, "claude", func(home string) {
			p := filepath.Join(home, ".config", "yolo-jail", "old.jsonc")
			if err := os.WriteFile(p, []byte("{\n  \"use_profiles\": {\"claude\": \"zai\"}\n}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	if rc == 0 || env != nil {
		t.Fatalf("use_profiles in an include must refuse `yolo host -- claude`: rc = %d\n%s", rc, errs)
	}
	want := "~/.config/yolo-jail/old.jsonc:2:19: config.use_profiles: yolo now calls this key `profile`"
	if !strings.Contains(errs, want) {
		t.Errorf("the host refusal does not say where use_profiles was written (want %q):\n%s", want, errs)
	}
}

// A `profile` entry for a command no pack installs refuses `yolo host -- <command>` on its own
// call site (composeHostVarsWith), located as the provider section's refusals are.
func TestHostUnknownProfileRefusalNamesTheIncludedFileAndLine(t *testing.T) {
	rc, env, errs := hostGateRunIn(t, `{`+hostProfileKeyPacks+`, "include_if_found": ["p.jsonc"]}`,
		nil, nil, "bash", func(home string) {
			p := filepath.Join(home, ".config", "yolo-jail", "p.jsonc")
			if err := os.WriteFile(p, []byte("{\n  \"profile\": {\"bash\": \"zai\"}\n}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	if rc == 0 || env != nil {
		t.Fatalf("a profile entry for bash must refuse `yolo host -- bash`: rc = %d\n%s", rc, errs)
	}
	want := "~/.config/yolo-jail/p.jsonc:2:23: config.profile.bash: no pack installs a program named"
	if !strings.Contains(errs, want) {
		t.Errorf("the host refusal does not say where the profile entry was written (want %q):\n%s", want, errs)
	}
}
