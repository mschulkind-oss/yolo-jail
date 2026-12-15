package run

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/resourcegroups"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/termsafe"
)

const (
	idleSliceUnit        = "yolo-jails.slice"
	cpuPriorityOptOutCmd = "yolo config set machine.resources.cpu_priority normal --user"
	cpuPriorityTimeout   = 10 * time.Second
)

type cpuPriorityAction int

const (
	cpuPrioSkip cpuPriorityAction = iota
	cpuPrioRealize
	cpuPrioDegrade
	cpuPrioMapped
)

type cpuPriorityPlan struct {
	action     cpuPriorityAction
	disclosure string
	isWarning  bool
}

type cpuPriorityOutcome struct {
	cgroupParent string
	disclosure   string
	isWarning    bool
}

type cpuPrioritySeams struct {
	exec     func(argv []string, dir string, env []string, timeout time.Duration) ExecResult
	readFile func(string) ([]byte, error)
	getuid   func() int
}

// planCPUPriority is the pure planner for background CPU priority
// (docs/design/background-cpu-priority.md). It decides whether a fresh launch
// should realize yolo-jails.slice, degrade with a disclosure, defer to a
// mapped resource_groups slice (OQ-BCP1), or skip silently.
func planCPUPriority(
	rt string,
	isMacOS, isLinux, inContainer bool,
	priority config.CPUPriority,
	explicit bool,
	mappedUnit string,
	facts *podmanFacts,
) cpuPriorityPlan {
	if inContainer {
		return cpuPriorityPlan{action: cpuPrioSkip}
	}
	if isMacOS || !isLinux {
		if explicit && (rt == "podman" || rt == "container") { // parity: Warned — podman-macos and AC run in a Linux VM where host macOS CPU scheduling is unaffected; explicit setting warns and skips
			backend := "podman on macOS"
			if rt == "container" { // parity: Warned — names Apple Container in the macOS VM skip disclosure
				backend = "Apple Container"
			}
			return cpuPriorityPlan{
				action: cpuPrioSkip,
				disclosure: fmt.Sprintf(
					"machine.resources.cpu_priority is not applied on %s — the jail runs in a Linux VM, so host macOS CPU scheduling is unaffected.",
					backend,
				),
				isWarning: true,
			}
		}
		return cpuPriorityPlan{action: cpuPrioSkip}
	}
	if rt != "podman" { // parity: NotApplicable — cgroup CPUWeight slice placement is Linux podman-only
		return cpuPriorityPlan{action: cpuPrioSkip}
	}
	if priority == config.CPUPriorityNormal {
		return cpuPriorityPlan{action: cpuPrioSkip}
	}
	if mappedUnit != "" {
		return cpuPriorityPlan{
			action: cpuPrioMapped,
			disclosure: fmt.Sprintf(
				"CPU priority: governed by resource group %q (to apply idle CPU priority to the whole group, set CPUWeight=idle on %s).",
				mappedUnit, mappedUnit,
			),
		}
	}
	if facts == nil || !facts.parsed {
		return cpuPriorityPlan{
			action: cpuPrioDegrade,
			disclosure: "background CPU priority disabled (Podman's cgroup manager could not be read); running at normal CPU priority. To opt out: " +
				cpuPriorityOptOutCmd,
			isWarning: true,
		}
	}
	host := facts.info.Host
	if host.Security.Rootless == nil || !*host.Security.Rootless {
		return cpuPriorityPlan{
			action: cpuPrioDegrade,
			disclosure: "background CPU priority disabled (Podman is rootful, so containers run outside your systemd user manager); running at normal CPU priority. To opt out: " +
				cpuPriorityOptOutCmd,
			isWarning: true,
		}
	}
	if host.CgroupManager != "systemd" {
		return cpuPriorityPlan{
			action: cpuPrioDegrade,
			disclosure: fmt.Sprintf(
				"background CPU priority disabled (Podman cgroup_manager is %q; set cgroup_manager = \"systemd\" in containers.conf); running at normal CPU priority. To opt out: %s",
				host.CgroupManager, cpuPriorityOptOutCmd,
			),
			isWarning: true,
		}
	}
	return cpuPriorityPlan{action: cpuPrioRealize}
}

func realizeIdleCPUPriority(seams cpuPrioritySeams) cpuPriorityOutcome {
	readFile := seams.readFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	getuid := seams.getuid
	if getuid == nil {
		getuid = os.Getuid
	}
	execFn := seams.exec

	// Warm-launch fast path: if the launcher is already inside user@<uid>.service
	// and <user_service_dir>/yolo-jails.slice/cpu.idle reads "1", skip systemctl.
	var mountInfo []byte
	if cgData, err := readFile("/proc/self/cgroup"); err == nil {
		if userSvcPath, ok := resourcegroups.UserServiceControlGroup(cgData, getuid()); ok {
			if mi, err := readFile("/proc/self/mountinfo"); err == nil {
				mountInfo = mi
				if userSvcDir, err := resourcegroups.ResolveControlGroupDir(mountInfo, userSvcPath); err == nil {
					if idleData, err := readFile(filepath.Join(userSvcDir, idleSliceUnit, "cpu.idle")); err == nil {
						if strings.TrimSpace(string(idleData)) == "1" {
							return cpuPriorityOutcome{cgroupParent: idleSliceUnit}
						}
					}
				}
			}
		}
	}

	if execFn == nil {
		return cpuPriorityOutcome{
			disclosure: "background CPU priority disabled (systemctl is unavailable); running at normal CPU priority. To opt out: " + cpuPriorityOptOutCmd,
			isWarning:  true,
		}
	}

	runSystemctl := func(args ...string) (string, error) {
		argv := append([]string{"systemctl", "--user"}, args...)
		res := execFn(argv, "", nil, cpuPriorityTimeout)
		switch {
		case !res.Ran:
			return "", fmt.Errorf("systemctl could not be run")
		case res.Timeout:
			return "", fmt.Errorf("%s timed out", strings.Join(argv, " "))
		case res.RC != 0:
			msg := strings.TrimSpace(termsafe.Visible(res.Stderr))
			if msg == "" {
				return "", fmt.Errorf("%s exited %d", strings.Join(argv, " "), res.RC)
			}
			return "", fmt.Errorf("%s exited %d: %s", strings.Join(argv, " "), res.RC, msg)
		}
		return res.Stdout, nil
	}

	if _, err := runSystemctl("set-property", "--runtime", idleSliceUnit, "CPUWeight=idle"); err != nil {
		return cpuPriorityOutcome{
			disclosure: fmt.Sprintf("background CPU priority disabled (%s); running at normal CPU priority. To opt out: %s", err, cpuPriorityOptOutCmd),
			isWarning:  true,
		}
	}
	if _, err := runSystemctl("start", idleSliceUnit); err != nil {
		return cpuPriorityOutcome{
			disclosure: fmt.Sprintf("background CPU priority disabled (%s); running at normal CPU priority. To opt out: %s", err, cpuPriorityOptOutCmd),
			isWarning:  true,
		}
	}
	cgRaw, err := runSystemctl("show", "--property=ControlGroup", "--value", idleSliceUnit)
	if err != nil {
		return cpuPriorityOutcome{
			disclosure: fmt.Sprintf("background CPU priority disabled (%s); running at normal CPU priority. To opt out: %s", err, cpuPriorityOptOutCmd),
			isWarning:  true,
		}
	}
	cgPath := strings.TrimSpace(cgRaw)
	if mountInfo == nil {
		mountInfo, err = readFile("/proc/self/mountinfo")
		if err != nil {
			return cpuPriorityOutcome{
				disclosure: fmt.Sprintf("background CPU priority disabled (cannot read /proc/self/mountinfo: %s); running at normal CPU priority. To opt out: %s", err, cpuPriorityOptOutCmd),
				isWarning:  true,
			}
		}
	}
	sliceDir, err := resourcegroups.ResolveControlGroupDir(mountInfo, cgPath)
	if err != nil {
		return cpuPriorityOutcome{
			disclosure: fmt.Sprintf("background CPU priority disabled (cannot resolve %s cgroup %q: %s); running at normal CPU priority. To opt out: %s", idleSliceUnit, cgPath, err, cpuPriorityOptOutCmd),
			isWarning:  true,
		}
	}
	idleData, err := readFile(filepath.Join(sliceDir, "cpu.idle"))
	if err != nil {
		return cpuPriorityOutcome{
			disclosure: fmt.Sprintf("background CPU priority disabled (missing cpu.idle / cpu controller delegation on %s: %s); running at normal CPU priority. To opt out: %s", idleSliceUnit, err, cpuPriorityOptOutCmd),
			isWarning:  true,
		}
	}
	if strings.TrimSpace(string(idleData)) != "1" {
		return cpuPriorityOutcome{
			disclosure: fmt.Sprintf("background CPU priority disabled (%s/cpu.idle is %q, expected \"1\"; check cpu controller delegation); running at normal CPU priority. To opt out: %s", idleSliceUnit, strings.TrimSpace(string(idleData)), cpuPriorityOptOutCmd),
			isWarning:  true,
		}
	}
	return cpuPriorityOutcome{cgroupParent: idleSliceUnit}
}

func hasExplicitCPUPriority(cfg *jsonx.OrderedMap) bool {
	res := config.Resources(cfg)
	if res == nil {
		return false
	}
	v, ok := res.Get("cpu_priority")
	return ok && v != nil
}

func (o *Options) prepareCPUPriority(rt string, cfg *jsonx.OrderedMap) {
	mappedUnit := ""
	if o.resourceGroupPlaced != nil {
		mappedUnit = o.resourceGroupPlaced.Unit
	}
	plan := planCPUPriority(
		rt,
		o.IsMacOS,
		o.IsLinux,
		o.inContainer(),
		config.ResourcesCPUPriority(cfg),
		hasExplicitCPUPriority(cfg),
		mappedUnit,
		o.podmanFacts,
	)
	if plan.action != cpuPrioRealize {
		out := cpuPriorityOutcome{
			disclosure: plan.disclosure,
			isWarning:  plan.isWarning,
		}
		o.cpuPriorityOutcome = &out
		return
	}
	out := realizeIdleCPUPriority(cpuPrioritySeams{
		exec:     o.Exec,
		readFile: o.CPUPriorityReadFile,
		getuid:   o.CPUPriorityGetuid,
	})
	o.cpuPriorityOutcome = &out
}

func (o *Options) cpuPriorityContainerArgs() []string {
	if o.cpuPriorityOutcome == nil || o.cpuPriorityOutcome.cgroupParent == "" {
		return nil
	}
	return []string{"--cgroup-parent=" + o.cpuPriorityOutcome.cgroupParent}
}

func (o *Options) noteCPUPriority() {
	if o.cpuPriorityOutcome == nil || o.cpuPriorityOutcome.disclosure == "" {
		return
	}
	msg := richtext.Escape(termsafe.Visible(o.cpuPriorityOutcome.disclosure))
	if o.cpuPriorityOutcome.isWarning {
		o.pr(o.Stderr).printf("[yellow]Warning: %s[/yellow]", msg)
		return
	}
	o.pr(o.Stderr).print("[dim]" + msg + "[/dim]")
}
