package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
	// Inspect per-mount flags, never try a context write. The child content must
	// survive recursion; top-level runtime metadata alone is insufficient.
	script := `test "$(cat /ctx/readonly/child/sentinel)" = 'host fixture' || exit 80
awk '$5 == "/ctx/readonly" {root=1} $5 == "/ctx/readonly/child" {child=1} $5 == "/ctx/readonly" || index($5,"/ctx/readonly/")==1 {if ($6 !~ /(^|,)ro(,|$)/) bad=1} END {exit bad || !root || !child}' /proc/self/mountinfo || exit 81
touch /workspace/agent-ran`

	launchArgs := append(jailRunArgs(), "--", "bash", "-lc", script)
	args := append([]string{}, prefix[1:]...)
	args = append(args, "bash", "-ec", `mount --make-rprivate /; mount --bind "$1" "$2"; child="$2"; shift 2; "$@"; result=$?; awk -v child="$child" '$5 == child {found=1; if ($6 !~ /(^|,)rw(,|$)/) exit 90} END {if (!found) exit 91}' /proc/self/mountinfo; exit "$result"`, "context-submount", source, child, yoloBin)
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
		t.Fatalf("recursive read-only context launch failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "agent-ran")); err != nil {
		t.Fatalf("agent/workspace marker: %v\n%s", err, out)
	}

	if data, err := os.ReadFile(filepath.Join(source, "sentinel")); err != nil || string(data) != "host fixture\n" {
		t.Errorf("host fixture changed: %q, %v", data, err)
	}
	t.Logf("context-submount launch: err=%v\n%s", err, out)
}
