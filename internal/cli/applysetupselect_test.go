package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

// applysetupselect_test.go pins `yolo apply`'s selection: with no --setup it acts for the setup a
// launch from here would select (config.SelectSetup), so YOLO_SETUP and the user's `setup` move
// it as they move the launch; and a host setup run as the yolo account, which is not built, is
// refused by apply and the config verbs with `yolo host`'s words rather than answered for the
// real home.

// TestApplyWithoutSetupActsForTheSelectedSetup: YOLO_SETUP=host-self (and the user's `setup`)
// route a bare `yolo apply` to the host notch, which in a jail refuses with its own line; and
// YOLO_SETUP=podman-self outranks the user's host-self and keeps it at the jail notch.
func TestApplyWithoutSetupActsForTheSelectedSetup(t *testing.T) {
	const hostRefusal = "yolo apply: refusing — this process is inside a jail"
	for _, tc := range []struct {
		name, env, user string
		wantHost        bool
	}{
		{name: "YOLO_SETUP=host-self", env: "host-self", wantHost: true},
		{name: "the user's setup", user: "host-self", wantHost: true},
		{name: "YOLO_SETUP outranks the user's setup", env: "podman-self", user: "host-self"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, repo := withHomeAndCwd(t)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("YOLO_VERSION", "0.0.0-test") // in a jail: the host apply refuses, writing nothing
			t.Setenv("YOLO_RUNTIME", "")
			t.Setenv("YOLO_SETUP", tc.env)
			userCfg := "\n"
			if tc.user != "" {
				userCfg = "setup = \"" + tc.user + "\"\n"
			}
			writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"), userCfg)
			writeFile(t, filepath.Join(repo, "yolo-jail.toml"), "\n")
			var out, errw bytes.Buffer
			applyMain([]string{"--dry-run"}, &out, &errw, false, nil)
			got := out.String() + errw.String()
			if tc.wantHost != strings.Contains(got, hostRefusal) {
				t.Errorf("host notch reached = %v, want %v:\n%s", !tc.wantHost, tc.wantHost, got)
			}
			if !tc.wantHost && !strings.Contains(got, "apply at confinement jail") {
				t.Errorf("apply did not act at the jail notch:\n%s", got)
			}
		})
	}
}

// TestHostYoloAccountOnLinuxAndDarwin: on Linux every verb refuses `host-yolo-account`
// (no yolo account on Linux); on macOS `yolo host`, `yolo apply`, and `yolo config` all accept
// it as workspace-scoped rather than touching the user's real home.
func TestHostYoloAccountOnLinuxAndDarwin(t *testing.T) {
	home, ws := withHomeAndCwd(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_RUNTIME", "")
	t.Setenv("YOLO_SETUP", "")
	if err := os.WriteFile(filepath.Join(ws, paths.WorkspaceConfigTOMLName), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}

	// Linux: refused everywhere.
	onPlatform(t, false)
	var linuxHostErr bytes.Buffer
	if _, rc := resolveHostSetup("host-yolo-account", func(string) string { return "" }, "linux", &linuxHostErr); rc == 0 ||
		!strings.Contains(linuxHostErr.String(), "is not built yet on Linux") {
		t.Fatalf("linux yolo host did not refuse host-yolo-account (rc %d):\n%s", rc, linuxHostErr.String())
	}
	var linuxOut, linuxErr bytes.Buffer
	if rc := applyMain([]string{"--setup", "host-yolo-account"}, &linuxOut, &linuxErr, false, nil); rc != 2 ||
		!strings.Contains(linuxErr.String(), "is not built yet on Linux") {
		t.Errorf("linux apply --setup host-yolo-account rc=%d, want 2:\n%s%s", rc, linuxOut.String(), linuxErr.String())
	}
	if _, refusal := resolveConfigTarget("host-yolo-account"); !strings.Contains(refusal, "is not built yet on Linux") {
		t.Errorf("linux config --setup host-yolo-account refusal = %q", refusal)
	}

	// Darwin: accepted by host, workspace-scoped by apply and config.
	onPlatform(t, true)
	var darwinHostErr bytes.Buffer
	s, rc := resolveHostSetup("host-yolo-account", func(string) string { return "" }, "darwin", &darwinHostErr)
	if rc != 0 || s.Name != "host-yolo-account" {
		t.Fatalf("darwin resolveHostSetup = (%+v, %d), err:\n%s", s, rc, darwinHostErr.String())
	}

	var darwinOut, darwinErr bytes.Buffer
	if rc := applyMain([]string{"--setup", "host-yolo-account"}, &darwinOut, &darwinErr, false, nil); rc != 0 ||
		!strings.Contains(darwinOut.String(), "yolo host --setup host-yolo-account") {
		t.Errorf("darwin apply --setup host-yolo-account rc=%d, out=%q err=%q", rc, darwinOut.String(), darwinErr.String())
	}

	tgt, refusal := resolveConfigTarget("host-yolo-account")
	if refusal != "" || tgt.notch != render.KindJail {
		t.Errorf("darwin config --setup host-yolo-account = (%+v, %q), want KindJail", tgt, refusal)
	}
	if wantHome := run.HomeFor(ws, setup.MustBuiltIn("host-yolo-account")); tgt.home != wantHome {
		t.Errorf("darwin config --setup host-yolo-account home = %q, want %q", tgt.home, wantHome)
	}
	if hostTgt, hostRefusal := resolveConfigTarget("host-self"); hostRefusal != "" || hostTgt.notch != render.KindHost {
		t.Errorf("host-self is still the real home's target: %+v %q", hostTgt, hostRefusal)
	}
}
