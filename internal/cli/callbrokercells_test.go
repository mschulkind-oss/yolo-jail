package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestAllowAndRequestCallBrokerWriteCells(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Cleanup(packload.ReleaseEmbedded)

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("packs = [\"aws\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	if err := os.Chdir(ws); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })

	// 1. yolo allow aws on_request all.ec2_mutate --dry-run succeeds and seeds read
	var out, errOut bytes.Buffer
	rc := allowRunW([]string{"aws", "on_request", "all.ec2_mutate", "--dry-run"}, &out, &errOut)
	if rc != 0 {
		t.Fatalf("allow all.ec2_mutate failed rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "all.ec2_mutate") {
		t.Fatalf("expected all.ec2_mutate in allow output: %q", out.String())
	}

	// 2. yolo request aws working_set.ec2_mutate --local --dry-run succeeds
	out.Reset()
	errOut.Reset()
	rc = requestRunIn(ws, []string{"aws", "working_set.ec2_mutate", "--local", "--dry-run"}, &out, &errOut)
	if rc != 0 {
		t.Fatalf("request working_set.ec2_mutate failed rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "[requests.aws.working_set]") || !strings.Contains(out.String(), "ec2_mutate = true") {
		t.Fatalf("expected [requests.aws.working_set] ec2_mutate = true in output: %q", out.String())
	}

	// 3. yolo request aws all.ec2_mutate --ask --local --dry-run succeeds
	out.Reset()
	errOut.Reset()
	rc = requestRunIn(ws, []string{"aws", "all.ec2_mutate", "--ask", "--local", "--dry-run"}, &out, &errOut)
	if rc != 0 {
		t.Fatalf("request all.ec2_mutate --ask failed rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}

	// 4. Unknown kind (ec2_write) names the declared call-broker cells
	out.Reset()
	errOut.Reset()
	rc = requestRunIn(ws, []string{"aws", "ec2_write", "--local", "--dry-run"}, &out, &errOut)
	if rc == 0 {
		t.Fatalf("expected unknown kind ec2_write to fail")
	}
	if !strings.Contains(errOut.String(), "all.ec2_mutate") {
		t.Fatalf("expected refusal to name all.ec2_mutate, got: %q", errOut.String())
	}

	// 5. yolo request aws all.ec2_mutate --local (live write) auto-elevates working_set.ec2_mutate
	// so validation never rejects "working_set.ec2_mutate is less permissive than all.ec2_mutate".
	out.Reset()
	errOut.Reset()
	rc = requestRunIn(ws, []string{"aws", "all.ec2_mutate", "--local"}, &out, &errOut)
	if rc != 0 {
		t.Fatalf("request all.ec2_mutate --local failed rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
	localBytes, err := os.ReadFile(filepath.Join(ws, "yolo-jail.local.toml"))
	if err != nil {
		t.Fatalf("read yolo-jail.local.toml: %v", err)
	}
	got := string(localBytes)
	if !strings.Contains(got, "[requests.aws.working_set]") || !strings.Contains(got, "[requests.aws.all]") || !strings.Contains(got, "ec2_mutate = true") {
		t.Fatalf("expected both working_set and all ec2_mutate = true in yolo-jail.local.toml, got:\n%s", got)
	}
}
