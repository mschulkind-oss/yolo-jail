package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestSectionHostSharedCredentialsReportsSwitchAndPacks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("YOLO_VERSION", "")

	piPack := &packload.Pack{
		Name: "pi",
		Decl: &packdecl.Manifest{
			Name: "pi",
			Contributes: []packdecl.Contribution{{
				Kind:     packdecl.KindHook,
				Hook:     "shared_credentials",
				From:     ".pi/agent/auth.json",
				At:       ".pi-shared-credentials",
				HostView: &packdecl.HostViewDecl{Mode: packdecl.HostViewModeSessionHome},
			}},
		},
	}
	musePack := &packload.Pack{
		Name: "muse-code",
		Decl: &packdecl.Manifest{
			Name: "muse-code",
			Contributes: []packdecl.Contribution{{
				Kind: packdecl.KindHook,
				Hook: "shared_credentials",
				From: ".config/muse/auth.json",
				At:   ".muse-shared-credentials",
			}},
		},
	}

	o := &Options{
		Getenv:             func(string) string { return "" },
		selectedPacksKnown: true,
		selectedPacks:      []*packload.Pack{piPack, musePack},
	}

	// Default off.
	var buf bytes.Buffer
	o.sectionHostSharedCredentials(newReporter(&buf, false))
	out := buf.String()
	if !strings.Contains(out, "host_shared_credentials is off") {
		t.Errorf("expected off status, got:\n%s", out)
	}
	if !strings.Contains(out, "yolo config set host_shared_credentials true --user") {
		t.Errorf("expected enable command, got:\n%s", out)
	}
	if !strings.Contains(out, "pi (session_home)") {
		t.Errorf("expected pi (session_home), got:\n%s", out)
	}
	if !strings.Contains(out, "muse-code") {
		t.Errorf("expected muse-code listed without host_view, got:\n%s", out)
	}

	// Opted in.
	cfgPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("host_shared_credentials = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	o.sectionHostSharedCredentials(newReporter(&buf, false))
	out = buf.String()
	if !strings.Contains(out, "host_shared_credentials is on") {
		t.Errorf("expected on status, got:\n%s", out)
	}
	if !strings.Contains(out, "yolo config set host_shared_credentials false --user") {
		t.Errorf("expected disable command, got:\n%s", out)
	}
}
