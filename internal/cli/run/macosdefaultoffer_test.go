package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func newMacOSDefaultOfferTestOptions(t *testing.T, stdin string, tty bool, bins map[string]bool) (*Options, *bytes.Buffer) {
	t.Helper()
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv(setup.EnvVar, "")
	t.Setenv("YOLO_VERSION", "")

	var stderr bytes.Buffer
	o := &Options{
		Workspace:   ws,
		IsMacOS:     true,
		setupOS:     "darwin",
		Stdin:       strings.NewReader(stdin),
		Stderr:      &stderr,
		IsTTYStdin:  func() bool { return tty },
		IsTTYStderr: func() bool { return tty },
		Getenv:      os.Getenv,
		LookPath: func(bin string) (string, bool) {
			if bins[bin] {
				return "/usr/bin/" + bin, true
			}
			return "", false
		},
		SetupRef: &SetupRef{},
	}
	return o, &stderr
}

func seedPriorPodmanState(t *testing.T, ws string) {
	t.Helper()
	if err := os.MkdirAll(paths.SetupStateDir(ws, "podman-self"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestMacOSDefaultOfferFreshMacLaunchesSeatbeltSelfSilently(t *testing.T) {
	o, stderr := newMacOSDefaultOfferTestOptions(t, "", true, nil)
	rc, refused := o.resolveSetup(nil)
	if refused || rc != 0 {
		t.Fatalf("fresh Mac refused: rc=%d stderr=%s", rc, stderr.String())
	}
	if o.Setup.Name != "seatbelt-self" || o.SetupRef.Source != setup.FromDefault {
		t.Fatalf("got setup=%q src=%v, want seatbelt-self/FromDefault", o.Setup.Name, o.SetupRef.Source)
	}
	if stderr.Len() != 0 {
		t.Errorf("fresh Mac printed unexpected offer:\n%s", stderr.String())
	}
	if !macOSDefaultSeatbeltSelfAcked() {
		t.Error("fresh Mac did not record seatbelt-self acknowledgement marker")
	}
}

func TestMacOSDefaultOfferPriorPodmanAcceptRecordsAckAndDoesNotReask(t *testing.T) {
	o, stderr := newMacOSDefaultOfferTestOptions(t, "y\n", true, nil)
	seedPriorPodmanState(t, o.Workspace)

	rc, refused := o.resolveSetup(nil)
	if refused || rc != 0 {
		t.Fatalf("accept failed: rc=%d stderr=%s", rc, stderr.String())
	}
	if o.Setup.Name != "seatbelt-self" || o.SetupRef.Source != setup.FromDefault {
		t.Fatalf("got setup=%q src=%v, want seatbelt-self/FromDefault", o.Setup.Name, o.SetupRef.Source)
	}
	if !strings.Contains(stderr.String(), "Use seatbelt-self as your default and launch now?") {
		t.Errorf("missing transition offer prompt:\n%s", stderr.String())
	}
	if !macOSDefaultSeatbeltSelfAcked() {
		t.Error("accepted offer did not record acknowledgement marker")
	}

	// Second launch must not prompt again.
	stderr.Reset()
	o.Stdin = strings.NewReader("")
	rc, refused = o.resolveSetup(nil)
	if refused || rc != 0 {
		t.Fatalf("second launch failed: rc=%d stderr=%s", rc, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("second launch re-prompted after ack:\n%s", stderr.String())
	}
}

func TestMacOSDefaultOfferPriorPodmanDeclineAndWriteConfig(t *testing.T) {
	o, stderr := newMacOSDefaultOfferTestOptions(t, "n\ny\n", true, map[string]bool{"podman": true})
	seedPriorPodmanState(t, o.Workspace)

	rc, refused := o.resolveSetup(nil)
	if refused || rc != 0 {
		t.Fatalf("decline+write failed: rc=%d stderr=%s", rc, stderr.String())
	}
	if o.Setup.Name != "podman-self" || o.SetupRef.Source != setup.FromUserConfig {
		t.Fatalf("got setup=%q src=%v, want podman-self/FromUserConfig\nstderr:\n%s", o.Setup.Name, o.SetupRef.Source, stderr.String())
	}
	if macOSDefaultSeatbeltSelfAcked() {
		t.Error("declining seatbelt-self must not record seatbelt-self ack marker")
	}
	data, err := os.ReadFile(paths.UserConfigDisplayPath())
	if err != nil {
		t.Fatalf("expected user config to be written: %v", err)
	}
	if !strings.Contains(string(data), `setup = "podman-self"`) {
		t.Fatalf("user config lacks setup = \"podman-self\":\n%s", data)
	}

	// Next launch picks podman-self from user config without prompting.
	stderr.Reset()
	o.Stdin = strings.NewReader("")
	rc, refused = o.resolveSetup(nil)
	if refused || rc != 0 {
		t.Fatalf("next launch failed: rc=%d stderr=%s", rc, stderr.String())
	}
	if o.Setup.Name != "podman-self" || o.SetupRef.Source != setup.FromUserConfig {
		t.Fatalf("next launch got setup=%q src=%v, want podman-self/FromUserConfig", o.Setup.Name, o.SetupRef.Source)
	}
	if stderr.Len() != 0 {
		t.Errorf("next launch prompted after writing user config:\n%s", stderr.String())
	}
}

func TestMacOSDefaultOfferPriorPodmanDeclineWithoutWritingConfig(t *testing.T) {
	o, stderr := newMacOSDefaultOfferTestOptions(t, "n\nn\n", true, map[string]bool{"podman": true})
	seedPriorPodmanState(t, o.Workspace)

	rc, refused := o.resolveSetup(nil)
	if refused || rc != 0 {
		t.Fatalf("decline+no-write failed: rc=%d stderr=%s", rc, stderr.String())
	}
	if o.Setup.Name != "podman-self" {
		t.Fatalf("got setup=%q, want podman-self for this launch", o.Setup.Name)
	}
	if _, err := os.Stat(paths.UserConfigDisplayPath()); !os.IsNotExist(err) {
		t.Fatalf("user config should not have been created: err=%v", err)
	}
	if !strings.Contains(stderr.String(), "yolo config set setup podman-self --user") {
		t.Errorf("missing permanent opt-out command:\n%s", stderr.String())
	}
}

func TestMacOSDefaultOfferPriorPodmanNonTTYOrDryRunPrintsNoticeWithoutBlocking(t *testing.T) {
	o, stderr := newMacOSDefaultOfferTestOptions(t, "", false, nil)
	o.DryRun = true
	seedPriorPodmanState(t, o.Workspace)

	rc, refused := o.resolveSetup(nil)
	if refused || rc != 0 {
		t.Fatalf("non-tty/dry-run failed: rc=%d stderr=%s", rc, stderr.String())
	}
	if o.Setup.Name != "seatbelt-self" {
		t.Fatalf("got setup=%q, want seatbelt-self", o.Setup.Name)
	}
	if !strings.Contains(stderr.String(), "yolo config set setup podman-self --user") {
		t.Errorf("missing non-interactive notice:\n%s", stderr.String())
	}
	if macOSDefaultSeatbeltSelfAcked() {
		t.Error("--dry-run must not write the ack marker")
	}
}
