package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A separate mount namespace keeps the writable child fixture off the host's mount
// table. Podman inherits it just like a relocated project bind on the real host.
func TestReadOnlyContextCannotInheritWritableHostSubmount(t *testing.T) {
	requireJail(t)
	if detectRuntime() != "podman" {
		t.Skip("Linux Podman inherited bind regression")
	}
	for _, tool := range []string{"unshare", "mount", "bash"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("mount namespace fixture requires %s: %v", tool, err)
		}
	}
	rootless := liveCtxPodmanRootless(t)
	t.Logf("podman info Host.Security.Rootless=%t; launcher euid=%d", rootless, os.Geteuid())
	prefix := []string{"unshare", "--mount", "--"}
	if rootless {
		prefix = append([]string{"podman", "unshare"}, prefix...)
	}
	probe := exec.Command(prefix[0], append(append([]string{}, prefix[1:]...), "true")...)
	if out, err := probe.CombinedOutput(); err != nil {
		t.Skipf("cannot create the fixture's private mount namespace: %v\n%s", err, out)
	}

	parent := resolvedTempDir(t)
	child := filepath.Join(parent, "child")
	source := resolvedTempDir(t)
	if err := os.Mkdir(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "sentinel"), []byte("host fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	packHome(t, `{"packs":[]}`)
	dir := writeProject(t, `{"mounts":["`+parent+`:/ctx/readonly"]}`)
	// Only disposable fixture bytes are writable. A future runtime that enforces
	// recursive readonly may start successfully, but both parent and child must
	// reject writes while /workspace remains writable.
	script := `test "$(cat /ctx/readonly/child/sentinel)" = 'host fixture' || exit 80
if touch /ctx/readonly/child/probe 2>/dev/null; then echo writable-child-reached-agent; exit 81; fi
if touch /ctx/readonly/probe 2>/dev/null; then echo writable-parent-reached-agent; exit 82; fi
touch /workspace/agent-ran`
	launchArgs := append(jailRunArgs(), "--", "bash", "-lc", script)
	args := append([]string{}, prefix[1:]...)
	args = append(args, "bash", "-ec", `mount --make-rprivate /; mount --bind "$1" "$2"; shift 2; exec "$@"`, "context-submount", source, child, yoloBin)
	args = append(args, launchArgs...)
	ctx, cancel := context.WithTimeout(context.Background(), jailTimeout())
	defer cancel()
	cmd := exec.CommandContext(ctx, prefix[0], args...)
	cmd.Dir = dir
	cmd.Env = launchEnvironment(runConfig{})
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("context mount launch hung: %v\n%s", ctx.Err(), out)
	}
	if err != nil {
		for _, want := range []string{"read-only context", "/ctx/readonly/child", "writable mount", "yolo config set mounts"} {
			if !strings.Contains(string(out), want) {
				t.Errorf("unsafe context was not refused with %q (%v):\n%s", want, err, out)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "agent-ran")); !os.IsNotExist(err) {
			t.Errorf("agent command ran before the refusal: %v", err)
		}
	} else if _, err := os.Stat(filepath.Join(dir, "agent-ran")); err != nil {
		t.Errorf("safe runtime did not preserve writable /workspace: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(source, "probe")); !os.IsNotExist(err) {
		t.Errorf("write escaped into the writable host child: %v\n%s", err, out)
	}
	if data, err := os.ReadFile(filepath.Join(source, "sentinel")); err != nil || string(data) != "host fixture\n" {
		t.Errorf("host fixture changed: %q, %v", data, err)
	}
	t.Logf("context-submount launch: err=%v\n%s", err, out)
}
