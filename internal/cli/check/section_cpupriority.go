package check

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/resourcegroups"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

const (
	idleSliceUnit        = "yolo-jails.slice"
	cpuPriorityOptOutCmd = "yolo config set machine.resources.cpu_priority normal --user"
)

func hasExplicitCPUPriority(cfg *jsonx.OrderedMap) bool {
	res := config.Resources(cfg)
	if res == nil {
		return false
	}
	v, ok := res.Get("cpu_priority")
	return ok && v != nil
}

type podmanCPUFacts struct {
	Host struct {
		CgroupManager string `json:"cgroupManager"`
		Security      struct {
			Rootless *bool `json:"rootless"`
		} `json:"security"`
	} `json:"host"`
}

// sectionCPUPriority reports the read-only status of background CPU priority
// (docs/design/background-cpu-priority.md §4). It never mutates systemd units and
// makes zero host probes when run inside a jail.
func (o *Options) sectionCPUPriority(r *reporter, merged *jsonx.OrderedMap, runtimeSel string) {
	p := config.ResourcesCPUPriority(merged)
	explicit := hasExplicitCPUPriority(merged)

	if o.IsMacOS {
		if !explicit {
			return
		}
		r.sectionHeader("Background CPU priority")
		defer r.blank()
		key := `machine.resources.cpu_priority "` + string(p) + `"`
		switch {
		case inStrSlice(paths.NativeRuntimes, runtimeSel):
			r.warn(key+" is not applied on macos-user", "Background CPU priority is Linux cgroup v2 only in v1; session runs at normal macOS CPU scheduling.")
		case runtimeSel == "container":
			r.warn(key+" is not applied on Apple Container", "The jail runs in a Linux VM; host macOS CPU scheduling is unaffected.")
		default:
			r.warn(key+" is not applied on podman on macOS", "The jail runs in a Linux VM; host macOS CPU scheduling is unaffected.")
		}
		return
	}

	r.sectionHeader("Background CPU priority")
	defer r.blank()

	if o.inJail() {
		r.skip("Background CPU priority: host systemd slice status is not visible from inside a jail", "")
		return
	}

	if p == config.CPUPriorityNormal {
		r.ok("machine.resources.cpu_priority: normal (opted out) — jails run at normal host CPU priority")
		return
	}

	label := "idle (default)"
	if explicit {
		label = "idle"
	}

	if runtimeSel != "podman" {
		r.skip("machine.resources.cpu_priority: "+label+" — background CPU priority applies to Linux Podman", "")
		return
	}

	gate := o.podmanGate()
	if gate.Outcome != runtime.PodmanReady {
		r.warn("machine.resources.cpu_priority: "+label+" — Podman is not ready, so rootless/cgroupManager could not be checked",
			"To opt out: "+cpuPriorityOptOutCmd)
		return
	}
	var facts podmanCPUFacts
	if err := json.Unmarshal([]byte(gate.Info), &facts); err != nil {
		r.warn("machine.resources.cpu_priority: "+label+" — Podman info could not be parsed",
			"To opt out: "+cpuPriorityOptOutCmd)
		return
	}
	if facts.Host.Security.Rootless == nil || !*facts.Host.Security.Rootless {
		r.warn("machine.resources.cpu_priority: "+label+" — Podman is rootful (containers run outside your systemd user manager)",
			"To opt out: "+cpuPriorityOptOutCmd)
		return
	}
	if facts.Host.CgroupManager != "systemd" {
		r.warn(fmt.Sprintf("machine.resources.cpu_priority: %s — Podman cgroup_manager is %q (requires \"systemd\")", label, facts.Host.CgroupManager),
			"Set cgroup_manager = \"systemd\" in containers.conf, or opt out: "+cpuPriorityOptOutCmd)
		return
	}

	readFile := o.readFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	getuid := o.cpuPriorityGetuid
	if getuid == nil {
		getuid = os.Getuid
	}
	uid := getuid()

	var userSvcDir string
	var mountInfo []byte
	if cgData, err := readFile("/proc/self/cgroup"); err == nil {
		if userSvcPath, ok := resourcegroups.UserServiceControlGroup(cgData, uid); ok {
			if mi, err := readFile("/proc/self/mountinfo"); err == nil {
				mountInfo = mi
				if dir, err := resourcegroups.ResolveControlGroupDir(mountInfo, userSvcPath); err == nil {
					userSvcDir = dir
				}
			}
		}
	}

	// Check yolo-jails.slice/cpu.idle directly if userSvcDir is known, or via read-only systemctl show.
	var sliceDir string
	if userSvcDir != "" {
		sliceDir = filepath.Join(userSvcDir, idleSliceUnit)
	} else if o.Exec != nil {
		res := o.Exec([]string{"systemctl", "--user", "show", "--property=ControlGroup", "--value", idleSliceUnit}, "", nil, 2*time.Second)
		if res.Ran && !res.Timeout && res.RC == 0 {
			cgPath := strings.TrimSpace(res.Stdout)
			if cgPath != "" {
				if mountInfo == nil {
					mountInfo, _ = readFile("/proc/self/mountinfo")
				}
				if mountInfo != nil {
					if dir, err := resourcegroups.ResolveControlGroupDir(mountInfo, cgPath); err == nil {
						sliceDir = dir
					}
				}
			}
		}
	}

	if sliceDir != "" {
		if data, err := readFile(filepath.Join(sliceDir, "cpu.idle")); err == nil {
			val := strings.TrimSpace(string(data))
			if val == "1" {
				r.ok(fmt.Sprintf("machine.resources.cpu_priority: %s — rootless Podman (cgroupManager=systemd), %s active with cpu.idle=1", label, idleSliceUnit))
				return
			}
			r.warn(fmt.Sprintf("machine.resources.cpu_priority: %s — %s exists but cpu.idle=%q (expected \"1\")", label, idleSliceUnit, val),
				"To opt out: "+cpuPriorityOptOutCmd)
			return
		}
	}

	// Not yet started in this session: check cpu.idle on user@<uid>.service.
	if userSvcDir != "" {
		if _, err := readFile(filepath.Join(userSvcDir, "cpu.idle")); err == nil {
			r.ok(fmt.Sprintf("machine.resources.cpu_priority: %s — rootless Podman (cgroupManager=systemd), %s not yet started (cpu.idle available on user@%d.service; next launch will create it)", label, idleSliceUnit, uid))
			return
		}
		r.warn(fmt.Sprintf("machine.resources.cpu_priority: %s — cpu.idle is unavailable on user@%d.service (requires Linux >= 5.15, cgroup v2, and cpu controller delegation)", label, uid),
			"To opt out: "+cpuPriorityOptOutCmd)
		return
	}

	r.skip(fmt.Sprintf("machine.resources.cpu_priority: %s — rootless Podman (cgroupManager=systemd), %s not yet started", label, idleSliceUnit), "")
}
