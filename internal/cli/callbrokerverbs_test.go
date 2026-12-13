package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
)

func newAWSCallBrokerVerbFixture(t *testing.T, wsBody, userExtra string) (string, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	userPath := filepath.Join(cfgDir, "config.toml")
	if err := os.WriteFile(userPath, []byte("packs = [\"aws\"]\n"+userExtra), 0o644); err != nil {
		t.Fatal(err)
	}
	wsPath := filepath.Join(ws, "yolo-jail.toml")
	if err := os.WriteFile(wsPath, []byte(wsBody), 0o644); err != nil {
		t.Fatal(err)
	}
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(ws); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
	prevInteractive := allowInteractive
	allowInteractive = func() bool { return false }
	t.Cleanup(func() { allowInteractive = prevInteractive })
	return ws, userPath
}

func TestAllowAWSProfileWritesContextScopeAndAccumulatesResources(t *testing.T) {
	_, userPath := newAWSCallBrokerVerbFixture(t, "", "")
	var out, errw bytes.Buffer
	if rc := allowRunW([]string{"aws", "read", "s3://bucket-one/", "--profile", "work"}, &out, &errw); rc != 0 {
		t.Fatalf("first allow rc=%d\nout:\n%s\nerr:\n%s", rc, out.String(), errw.String())
	}
	out.Reset()
	errw.Reset()
	if rc := allowRunW([]string{"aws", "read", "s3://bucket-two/", "--profile", "work"}, &out, &errw); rc != 0 {
		t.Fatalf("second allow rc=%d\nout:\n%s\nerr:\n%s", rc, out.String(), errw.String())
	}

	raw, err := os.ReadFile(userPath)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, want := range []string{
		"[contexts]",
		`source = "aws"`,
		`profile = "work"`,
		"[scopes]",
		`s3://bucket-one/`,
		`s3://bucket-two/`,
		`context = "work"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("user config missing %q:\n%s", want, body)
		}
	}

	routing, err := config.CurrentBrokerRouting("aws")
	if err != nil {
		t.Fatalf("resulting config did not validate for CurrentBrokerRouting: %v\n%s", err, body)
	}
	if routing.Contexts["work"].Fields["profile"] != "work" {
		t.Fatalf("routed context = %+v", routing.Contexts)
	}
}

func TestAllowAWSProfileWithoutResourceSetsDefaultContext(t *testing.T) {
	_, userPath := newAWSCallBrokerVerbFixture(t, "", "")
	var out, errw bytes.Buffer
	if rc := allowRunW([]string{"aws", "read", "--profile", "work"}, &out, &errw); rc != 0 {
		t.Fatalf("allow default context rc=%d\nout:\n%s\nerr:\n%s", rc, out.String(), errw.String())
	}
	raw, err := os.ReadFile(userPath)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if !strings.Contains(body, `context = "work"`) || !strings.Contains(body, `profile = "work"`) {
		t.Fatalf("expected default context in user config:\n%s", body)
	}
	if _, err := config.CurrentBrokerRouting("aws"); err != nil {
		t.Fatalf("CurrentBrokerRouting failed: %v\n%s", err, body)
	}
}

func TestAllowAWSProfileInJailRefusesWithFullHostCommand(t *testing.T) {
	newAWSCallBrokerVerbFixture(t, "", "")
	t.Setenv("YOLO_VERSION", "test")
	var out, errw bytes.Buffer
	if rc := allowRunW([]string{"aws", "read", "s3://bucket-one/", "--profile", "work"}, &out, &errw); rc != 1 {
		t.Fatalf("in-jail rc=%d, want 1", rc)
	}
	if !strings.Contains(errw.String(), "yolo allow aws read s3://bucket-one/ --profile work") {
		t.Errorf("in-jail refusal did not preserve --profile flag:\n%s", errw.String())
	}
}

func TestRequestAWSReadBucketWritesCallRootsAndNamesHostProfileStep(t *testing.T) {
	ws, _ := newAWSCallBrokerVerbFixture(t, "", "[allow.aws]\nalways = [\"read\"]\n")
	var out, errw bytes.Buffer
	if rc := requestRunIn(ws, []string{"aws", "read", "s3://acme-forms/"}, &out, &errw); rc != 0 {
		t.Fatalf("request rc=%d\nout:\n%s\nerr:\n%s", rc, out.String(), errw.String())
	}
	raw, err := os.ReadFile(filepath.Join(ws, "yolo-jail.toml"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if !strings.Contains(body, "s3://acme-forms/") || !strings.Contains(body, "call_roots") {
		t.Fatalf("workspace config missing call_roots.aws:\n%s", body)
	}
	if !strings.Contains(out.String(), "yolo allow aws read s3://acme-forms/ --profile <name>") {
		t.Errorf("request output missing host profile next step:\n%s", out.String())
	}
}
