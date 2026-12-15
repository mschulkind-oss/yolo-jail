package check

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

func runCPUPrioritySection(t *testing.T, opts *Options, merged *jsonx.OrderedMap, rt string) (string, *reporter) {
	t.Helper()
	var buf bytes.Buffer
	var errBuf bytes.Buffer
	opts.Stdout = &buf
	opts.Stderr = &errBuf
	savedPathExists := opts.PathExists
	savedGetenv := opts.Getenv
	savedExec := opts.Exec
	savedReadFile := opts.readFile
	fillDefaults(opts)
	if savedPathExists != nil {
		opts.PathExists = savedPathExists
	} else {
		opts.PathExists = func(string) bool { return false }
	}
	if savedGetenv != nil {
		opts.Getenv = savedGetenv
	} else {
		opts.Getenv = func(string) string { return "" }
	}
	if savedExec != nil {
		opts.Exec = savedExec
	}
	if savedReadFile != nil {
		opts.readFile = savedReadFile
	}
	r := newReporter(&buf, false)
	if opts.PodmanReadiness.Attempt == nil {
		opts.PodmanReadiness.Attempt = func(_ []string, _ time.Time, _ <-chan struct{}) runtime.Attempt {
			t.Fatal("PodmanReadiness.Attempt called unexpectedly")
			return runtime.Attempt{}
		}
	}
	opts.sectionCPUPriority(r, merged, rt)
	return buf.String(), r
}

func readyPodmanGate(rootless bool, cgroupManager string) runtime.ReadySeams {
	info := fmt.Sprintf(`{"host":{"cgroupManager":%q,"security":{"rootless":%t}}}`, cgroupManager, rootless)
	return runtime.ReadySeams{
		Attempt: func(_ []string, _ time.Time, _ <-chan struct{}) runtime.Attempt {
			return runtime.Attempt{Exited: true, RC: 0, Stdout: info, Pid: 1}
		},
	}
}

func TestCPUPriorityCheckLinuxActiveAndPending(t *testing.T) {
	cgRoot := t.TempDir()
	userSvcDir := filepath.Join(cgRoot, "user.slice", "user-1000.slice", "user@1000.service")
	sliceDir := filepath.Join(userSvcDir, "yolo-jails.slice")
	if err := os.MkdirAll(sliceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mountInfo := fmt.Sprintf("29 23 0:26 / %s rw,nosuid - cgroup2 cgroup rw\n", cgRoot)

	readFn := func(path string) ([]byte, error) {
		switch path {
		case "/proc/self/cgroup":
			return []byte("0::/user.slice/user-1000.slice/user@1000.service/app.slice/t.scope\n"), nil
		case "/proc/self/mountinfo":
			return []byte(mountInfo), nil
		default:
			return os.ReadFile(path)
		}
	}

	t.Run("active yolo-jails.slice with cpu.idle=1", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(sliceDir, "cpu.idle"), []byte("1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		o := &Options{
			PodmanReadiness:   readyPodmanGate(true, "systemd"),
			readFile:          readFn,
			cpuPriorityGetuid: func() int { return 1000 },
		}
		got, r := runCPUPrioritySection(t, o, jsonx.NewOrderedMap(), "podman")
		if r.warned != 0 || r.failed != 0 || !strings.Contains(got, "yolo-jails.slice active with cpu.idle=1") {
			t.Fatalf("warned=%d failed=%d out:\n%s", r.warned, r.failed, got)
		}
	})

	t.Run("not yet started but cpu.idle available on user@1000.service", func(t *testing.T) {
		_ = os.Remove(filepath.Join(sliceDir, "cpu.idle"))
		if err := os.WriteFile(filepath.Join(userSvcDir, "cpu.idle"), []byte("0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		o := &Options{
			PodmanReadiness:   readyPodmanGate(true, "systemd"),
			readFile:          readFn,
			cpuPriorityGetuid: func() int { return 1000 },
		}
		got, r := runCPUPrioritySection(t, o, jsonx.NewOrderedMap(), "podman")
		if r.warned != 0 || r.failed != 0 || !strings.Contains(got, "cpu.idle available on user@1000.service") {
			t.Fatalf("warned=%d failed=%d out:\n%s", r.warned, r.failed, got)
		}
	})

	t.Run("missing cpu.idle on user@1000.service warns", func(t *testing.T) {
		_ = os.Remove(filepath.Join(userSvcDir, "cpu.idle"))
		o := &Options{
			PodmanReadiness:   readyPodmanGate(true, "systemd"),
			readFile:          readFn,
			cpuPriorityGetuid: func() int { return 1000 },
		}
		got, r := runCPUPrioritySection(t, o, jsonx.NewOrderedMap(), "podman")
		if r.warned != 1 || !strings.Contains(got, "cpu.idle is unavailable") {
			t.Fatalf("warned=%d out:\n%s", r.warned, got)
		}
	})
}

func TestCPUPriorityCheckOptOutRootfulAndInJail(t *testing.T) {
	t.Run("opted out normal", func(t *testing.T) {
		cfg := jsonx.NewOrderedMap()
		res := jsonx.NewOrderedMap()
		res.Set("cpu_priority", "normal")
		cfg.Set("resources", res)
		o := &Options{}
		got, r := runCPUPrioritySection(t, o, cfg, "podman")
		if r.warned != 0 || !strings.Contains(got, "normal (opted out)") {
			t.Fatalf("warned=%d out:\n%s", r.warned, got)
		}
	})

	t.Run("rootful podman warns", func(t *testing.T) {
		o := &Options{
			PodmanReadiness: readyPodmanGate(false, "systemd"),
		}
		got, r := runCPUPrioritySection(t, o, jsonx.NewOrderedMap(), "podman")
		if r.warned != 1 || !strings.Contains(got, "rootful") {
			t.Fatalf("warned=%d out:\n%s", r.warned, got)
		}
	})

	t.Run("cgroupfs podman warns", func(t *testing.T) {
		o := &Options{
			PodmanReadiness: readyPodmanGate(true, "cgroupfs"),
		}
		got, r := runCPUPrioritySection(t, o, jsonx.NewOrderedMap(), "podman")
		if r.warned != 1 || !strings.Contains(got, "cgroupfs") {
			t.Fatalf("warned=%d out:\n%s", r.warned, got)
		}
	})

	t.Run("in-jail makes zero host probes", func(t *testing.T) {
		o := &Options{
			Getenv: func(k string) string {
				if k == "YOLO_VERSION" {
					return "9.9.9-test"
				}
				return ""
			},
			readFile: func(p string) ([]byte, error) {
				t.Fatalf("in-jail readFile(%q) called", p)
				return nil, nil
			},
			Exec: func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				t.Fatalf("in-jail Exec(%v) called", argv)
				return ExecResult{}
			},
		}
		got, r := runCPUPrioritySection(t, o, jsonx.NewOrderedMap(), "podman")
		if r.warned != 0 || r.failed != 0 || !strings.Contains(got, "[SKIP]") {
			t.Fatalf("warned=%d failed=%d out:\n%s", r.warned, r.failed, got)
		}
	})

	t.Run("macOS silent when unset, warns when explicit", func(t *testing.T) {
		o := &Options{IsMacOS: true}
		got, _ := runCPUPrioritySection(t, o, jsonx.NewOrderedMap(), "podman")
		if got != "" {
			t.Fatalf("macOS unset should be silent, got:\n%s", got)
		}
		cfg := jsonx.NewOrderedMap()
		res := jsonx.NewOrderedMap()
		res.Set("cpu_priority", "normal")
		cfg.Set("resources", res)
		got, r := runCPUPrioritySection(t, o, cfg, "podman")
		if r.warned != 1 || !strings.Contains(got, "Linux VM") {
			t.Fatalf("macOS explicit warned=%d out:\n%s", r.warned, got)
		}
	})
}
