package run

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func cpuPodmanFacts(rootless *bool, cgroupManager string) *podmanFacts {
	f := &podmanFacts{parsed: true}
	f.info.Host.Security.Rootless = rootless
	f.info.Host.CgroupManager = cgroupManager
	return f
}

func TestPlanCPUPriority(t *testing.T) {
	rootlessFacts := cpuPodmanFacts(boolPtr(true), "systemd")
	rootfulFacts := cpuPodmanFacts(boolPtr(false), "systemd")
	cgroupfsFacts := cpuPodmanFacts(boolPtr(true), "cgroupfs")

	t.Run("nested jail skips silently with zero probes", func(t *testing.T) {
		p := planCPUPriority("podman", false, true, true, config.CPUPriorityIdle, false, "", rootlessFacts)
		if p.action != cpuPrioSkip || p.disclosure != "" {
			t.Fatalf("got %+v, want silent skip", p)
		}
	})

	t.Run("opt-out normal skips silently", func(t *testing.T) {
		p := planCPUPriority("podman", false, true, false, config.CPUPriorityNormal, true, "", rootlessFacts)
		if p.action != cpuPrioSkip || p.disclosure != "" {
			t.Fatalf("got %+v, want silent skip", p)
		}
	})

	t.Run("mapped resource_groups governs (OQ-BCP1)", func(t *testing.T) {
		p := planCPUPriority("podman", false, true, false, config.CPUPriorityIdle, false, "batch-yolo.slice", rootlessFacts)
		if p.action != cpuPrioMapped || p.isWarning {
			t.Fatalf("got %+v, want non-warning cpuPrioMapped", p)
		}
		if !strings.Contains(p.disclosure, "batch-yolo.slice") || !strings.Contains(p.disclosure, "CPUWeight=idle") {
			t.Fatalf("disclosure %q missing mapped slice / CPUWeight=idle hint", p.disclosure)
		}
	})

	t.Run("rootful podman degrades with opt-out disclosure", func(t *testing.T) {
		p := planCPUPriority("podman", false, true, false, config.CPUPriorityIdle, false, "", rootfulFacts)
		if p.action != cpuPrioDegrade || !p.isWarning {
			t.Fatalf("got %+v, want warning degrade", p)
		}
		if !strings.Contains(p.disclosure, "rootful") || !strings.Contains(p.disclosure, cpuPriorityOptOutCmd) {
			t.Fatalf("disclosure %q missing rootful or opt-out", p.disclosure)
		}
	})

	t.Run("cgroupfs podman degrades with opt-out disclosure", func(t *testing.T) {
		p := planCPUPriority("podman", false, true, false, config.CPUPriorityIdle, false, "", cgroupfsFacts)
		if p.action != cpuPrioDegrade || !p.isWarning {
			t.Fatalf("got %+v, want warning degrade", p)
		}
		if !strings.Contains(p.disclosure, "cgroupfs") || !strings.Contains(p.disclosure, cpuPriorityOptOutCmd) {
			t.Fatalf("disclosure %q missing cgroupfs or opt-out", p.disclosure)
		}
	})

	t.Run("unreadable podmanFacts degrades with opt-out disclosure", func(t *testing.T) {
		p := planCPUPriority("podman", false, true, false, config.CPUPriorityIdle, false, "", nil)
		if p.action != cpuPrioDegrade || !p.isWarning {
			t.Fatalf("got %+v, want warning degrade", p)
		}
		if !strings.Contains(p.disclosure, cpuPriorityOptOutCmd) {
			t.Fatalf("disclosure %q missing opt-out", p.disclosure)
		}
	})

	t.Run("macOS VM backends silent when unset, warn when explicit", func(t *testing.T) {
		for _, rt := range []string{"podman", "container"} {
			unset := planCPUPriority(rt, true, false, false, config.CPUPriorityIdle, false, "", nil)
			if unset.action != cpuPrioSkip || unset.disclosure != "" {
				t.Fatalf("%s unset: got %+v, want silent skip", rt, unset)
			}
			exp := planCPUPriority(rt, true, false, false, config.CPUPriorityIdle, true, "", nil)
			if exp.action != cpuPrioSkip || !exp.isWarning || !strings.Contains(exp.disclosure, "Linux VM") {
				t.Fatalf("%s explicit: got %+v, want Linux VM warning", rt, exp)
			}
		}
	})

	t.Run("rootless systemd Linux podman realizes", func(t *testing.T) {
		p := planCPUPriority("podman", false, true, false, config.CPUPriorityIdle, false, "", rootlessFacts)
		if p.action != cpuPrioRealize {
			t.Fatalf("got %+v, want cpuPrioRealize", p)
		}
	})
}

func TestRealizeIdleCPUPriorityWarmFastPath(t *testing.T) {
	cgRoot := t.TempDir()
	userSvcDir := filepath.Join(cgRoot, "user.slice", "user-1000.slice", "user@1000.service")
	sliceDir := filepath.Join(userSvcDir, "yolo-jails.slice")
	if err := os.MkdirAll(sliceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sliceDir, "cpu.idle"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mountInfo := fmt.Sprintf("29 23 0:26 / %s rw,nosuid - cgroup2 cgroup rw\n", cgRoot)

	execCalls := 0
	out := realizeIdleCPUPriority(cpuPrioritySeams{
		getuid: func() int { return 1000 },
		readFile: func(path string) ([]byte, error) {
			switch path {
			case "/proc/self/cgroup":
				return []byte("0::/user.slice/user-1000.slice/user@1000.service/app.slice/term.scope\n"), nil
			case "/proc/self/mountinfo":
				return []byte(mountInfo), nil
			default:
				return os.ReadFile(path)
			}
		},
		exec: func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
			execCalls++
			return ExecResult{}
		},
	})
	if execCalls != 0 {
		t.Fatalf("warm fast path ran %d subprocesses, want 0", execCalls)
	}
	if out.cgroupParent != "yolo-jails.slice" || out.disclosure != "" {
		t.Fatalf("got %+v, want cgroupParent=yolo-jails.slice with no disclosure", out)
	}
}

func TestRealizeIdleCPUPriorityColdPath(t *testing.T) {
	cgRoot := t.TempDir()
	sliceCG := "/user.slice/user-1000.slice/user@1000.service/yolo-jails.slice"
	sliceDir := filepath.Join(cgRoot, "user.slice", "user-1000.slice", "user@1000.service", "yolo-jails.slice")
	if err := os.MkdirAll(sliceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mountInfo := fmt.Sprintf("29 23 0:26 / %s rw,nosuid - cgroup2 cgroup rw\n", cgRoot)

	var calls [][]string
	out := realizeIdleCPUPriority(cpuPrioritySeams{
		getuid: func() int { return 1000 },
		readFile: func(path string) ([]byte, error) {
			switch path {
			case "/proc/self/cgroup":
				// Not inside user@1000.service -> forces cold path.
				return []byte("0::/user.slice/user-1000.slice/session-1.scope\n"), nil
			case "/proc/self/mountinfo":
				return []byte(mountInfo), nil
			default:
				return os.ReadFile(path)
			}
		},
		exec: func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
			calls = append(calls, argv)
			if slices.Equal(argv, []string{"systemctl", "--user", "set-property", "--runtime", "yolo-jails.slice", "CPUWeight=idle"}) {
				return ExecResult{Ran: true, RC: 0}
			}
			if slices.Equal(argv, []string{"systemctl", "--user", "start", "yolo-jails.slice"}) {
				if err := os.WriteFile(filepath.Join(sliceDir, "cpu.idle"), []byte("1\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				return ExecResult{Ran: true, RC: 0}
			}
			if slices.Equal(argv, []string{"systemctl", "--user", "show", "--property=ControlGroup", "--value", "yolo-jails.slice"}) {
				return ExecResult{Ran: true, RC: 0, Stdout: sliceCG + "\n"}
			}
			return ExecResult{Ran: true, RC: 1, Stderr: "unexpected argv"}
		},
	})
	if len(calls) != 3 {
		t.Fatalf("cold path ran %d systemctl calls, want 3: %v", len(calls), calls)
	}
	if out.cgroupParent != "yolo-jails.slice" || out.disclosure != "" {
		t.Fatalf("got %+v, want cgroupParent=yolo-jails.slice with no disclosure", out)
	}
}

func TestRealizeIdleCPUPriorityDegradations(t *testing.T) {
	cgRoot := t.TempDir()
	sliceCG := "/user.slice/user-1000.slice/user@1000.service/yolo-jails.slice"
	sliceDir := filepath.Join(cgRoot, "user.slice", "user-1000.slice", "user@1000.service", "yolo-jails.slice")
	if err := os.MkdirAll(sliceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mountInfo := fmt.Sprintf("29 23 0:26 / %s rw,nosuid - cgroup2 cgroup rw\n", cgRoot)

	t.Run("set-property failure carries stderr and opt-out", func(t *testing.T) {
		out := realizeIdleCPUPriority(cpuPrioritySeams{
			readFile: func(path string) ([]byte, error) {
				if path == "/proc/self/cgroup" {
					return []byte("0::/user.slice/session-1.scope\n"), nil
				}
				return nil, os.ErrNotExist
			},
			exec: func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				return ExecResult{Ran: true, RC: 1, Stderr: "Failed to parse CPUWeight=idle"}
			},
		})
		if out.cgroupParent != "" || !out.isWarning {
			t.Fatalf("got %+v, want degraded warning", out)
		}
		if !strings.Contains(out.disclosure, "Failed to parse CPUWeight=idle") || !strings.Contains(out.disclosure, cpuPriorityOptOutCmd) {
			t.Fatalf("disclosure %q missing stderr or opt-out", out.disclosure)
		}
	})

	t.Run("missing cpu.idle degrades cleanly", func(t *testing.T) {
		_ = os.Remove(filepath.Join(sliceDir, "cpu.idle"))
		out := realizeIdleCPUPriority(cpuPrioritySeams{
			readFile: func(path string) ([]byte, error) {
				switch path {
				case "/proc/self/cgroup":
					return []byte("0::/user.slice/session-1.scope\n"), nil
				case "/proc/self/mountinfo":
					return []byte(mountInfo), nil
				default:
					return os.ReadFile(path)
				}
			},
			exec: func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				if len(argv) > 2 && argv[2] == "show" {
					return ExecResult{Ran: true, RC: 0, Stdout: sliceCG + "\n"}
				}
				return ExecResult{Ran: true, RC: 0}
			},
		})
		if out.cgroupParent != "" || !out.isWarning || !strings.Contains(out.disclosure, "cpu.idle") || !strings.Contains(out.disclosure, cpuPriorityOptOutCmd) {
			t.Fatalf("got %+v, want missing cpu.idle warning with opt-out", out)
		}
	})

	t.Run("cpu.idle != 1 degrades cleanly", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(sliceDir, "cpu.idle"), []byte("0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		out := realizeIdleCPUPriority(cpuPrioritySeams{
			readFile: func(path string) ([]byte, error) {
				switch path {
				case "/proc/self/cgroup":
					return []byte("0::/user.slice/session-1.scope\n"), nil
				case "/proc/self/mountinfo":
					return []byte(mountInfo), nil
				default:
					return os.ReadFile(path)
				}
			},
			exec: func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				if len(argv) > 2 && argv[2] == "show" {
					return ExecResult{Ran: true, RC: 0, Stdout: sliceCG + "\n"}
				}
				return ExecResult{Ran: true, RC: 0}
			},
		})
		if out.cgroupParent != "" || !out.isWarning || !strings.Contains(out.disclosure, "cpu.idle") {
			t.Fatalf("got %+v, want cpu.idle != 1 warning", out)
		}
	})
}

func TestPrepareCPUPriorityAndAssembleRunCmd(t *testing.T) {
	cgRoot := t.TempDir()
	userSvcDir := filepath.Join(cgRoot, "user.slice", "user-1000.slice", "user@1000.service")
	sliceDir := filepath.Join(userSvcDir, "yolo-jails.slice")
	if err := os.MkdirAll(sliceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sliceDir, "cpu.idle"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mountInfo := fmt.Sprintf("29 23 0:26 / %s rw,nosuid - cgroup2 cgroup rw\n", cgRoot)

	t.Run("unmapped Linux rootless podman emits --cgroup-parent=yolo-jails.slice", func(t *testing.T) {
		o, _ := pastaHostOptions(t, "/ws", t.TempDir(), false)
		o.podmanFacts = cpuPodmanFacts(boolPtr(true), "systemd")
		o.CPUPriorityGetuid = func() int { return 1000 }
		o.CPUPriorityReadFile = func(path string) ([]byte, error) {
			switch path {
			case "/proc/self/cgroup":
				return []byte("0::/user.slice/user-1000.slice/user@1000.service/app.slice/t.scope\n"), nil
			case "/proc/self/mountinfo":
				return []byte(mountInfo), nil
			default:
				return os.ReadFile(path)
			}
		}
		o.prepareCPUPriority("podman", jsonx.NewOrderedMap())
		argv := o.assembleRunCmd(relocationInput(t, "podman", t.TempDir(), nil))
		if !slices.Contains(argv, "--cgroup-parent=yolo-jails.slice") {
			t.Fatalf("argv %v missing --cgroup-parent=yolo-jails.slice", argv)
		}
	})

	t.Run("mapped resource_groups emits only resource-group --cgroup-parent", func(t *testing.T) {
		o, _ := pastaHostOptions(t, "/ws", t.TempDir(), false)
		o.podmanFacts = cpuPodmanFacts(boolPtr(true), "systemd")
		o.resourceGroupPlaced = &placedResourceGroup{Unit: "batch-yolo.slice", Child: "batch-yolo-agent.slice"}
		o.prepareCPUPriority("podman", jsonx.NewOrderedMap())
		argv := o.assembleRunCmd(relocationInput(t, "podman", t.TempDir(), nil))
		if !slices.Contains(argv, "--cgroup-parent=batch-yolo-agent.slice") {
			t.Fatalf("argv %v missing --cgroup-parent=batch-yolo-agent.slice", argv)
		}
		if slices.Contains(argv, "--cgroup-parent=yolo-jails.slice") {
			t.Fatalf("argv %v unexpectedly contains --cgroup-parent=yolo-jails.slice", argv)
		}
	})
}

func TestRunContainerCallsPrepareAndNoteCPUPriority(t *testing.T) {
	src, err := os.ReadFile("run.go")
	if err != nil {
		t.Fatal(err)
	}
	fn := afterFunc(string(src), "func (o *Options) runContainer(")
	prep := strings.Index(fn, "o.prepareCPUPriority(")
	asm := strings.Index(fn, "runCmd := o.assembleRunCmd(")
	banner := strings.Index(fn, "o.emitLaunchBanner(")
	note := strings.Index(fn, "o.noteCPUPriority(")
	if prep < 0 || asm < 0 || banner < 0 || note < 0 {
		t.Fatalf("missing call site in runContainer: prep=%d asm=%d banner=%d note=%d", prep, asm, banner, note)
	}
	if !(prep < asm && banner < note) {
		t.Fatalf("ordering violation in runContainer: prep=%d asm=%d banner=%d note=%d", prep, asm, banner, note)
	}
}
