package entrypoint

// updaterefusal_helpers_test.go holds the fakes the launchers' no-silent-fallback cells share
// (docs/reference/program-delivery/rulings.md PD-NF1..PD-NF6): a stand-in npm registry whose reachability a
// cell decides, and installer hosts that answer or do not. Nothing here reaches a network.

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

// registryDownEnv makes fakeRegistryDir's npm say the registry cannot be reached.
const registryDownEnv = "FAKE_REGISTRY_DOWN=1"

// fakeRegistryDir writes a stand-in `npm` whose `ping` — the launchers' registry probe
// (_yolo_registry_reachable) — answers, or fails under FAKE_REGISTRY_DOWN, and returns the
// directory to put first on PATH. Every other npm call exits 0 having done nothing, so a cell that
// prepends it reaches no registry, real or not.
func fakeRegistryDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "fakeregistry")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	npm := `#!/bin/bash
if [ "${1:-}" = ping ] && [ -n "${FAKE_REGISTRY_DOWN:-}" ]; then
    echo "npm error code ENOTFOUND" >&2
    exit 1
fi
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "npm"), []byte(npm), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// useInstalledLines is the exact "Start anyway:" list a jail refusal ends with (PD-NF2): the hatch
// typed in this jail, then typed in front of `yolo --` on the host, whose bare bin would be the
// host's own. The second command is always eight characters longer, so the first label sits twelve
// spaces after its command and the second four. what is "version" or the installed version.
func useInstalledLines(value, bin, what string) string {
	return "  YOLO_USE_INSTALLED=" + value + " " + bin + "            in this jail: run the installed " + what + "\n" +
		"  YOLO_USE_INSTALLED=" + value + " yolo -- " + bin + "    from the host: run the installed " + what + "\n"
}

// answeringHost is an installer host that answers every request, for an update whose upstream is
// reachable; its URL is returned.
func answeringHost(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("#!/bin/bash\nexit 0\n"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/install.sh"
}

// exitCode is a command's exit status from its Run error: 0 for nil, -1 when it did not exit.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// silentHost is the URL of an installer host that is gone: a TCP socket bound on loopback
// without calling listen(), so the kernel holds the port exclusively for the life of the test
// (no concurrent test can grab it) and every connect() receives immediate ECONNREFUSED.
func silentHost(t *testing.T) string {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("silentHost socket: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Close(fd) })
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatalf("silentHost bind: %v", err)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatalf("silentHost getsockname: %v", err)
	}
	in4, ok := sa.(*syscall.SockaddrInet4)
	if !ok {
		t.Fatalf("silentHost getsockname = %T, want *syscall.SockaddrInet4", sa)
	}
	return fmt.Sprintf("http://127.0.0.1:%d/install.sh", in4.Port)
}
