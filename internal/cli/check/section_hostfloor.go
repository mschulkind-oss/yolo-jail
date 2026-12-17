package check

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostpath"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// sectionHostFloor reports the HOST AGENT FLOOR (docs/reference/host-agent-environment.md, "What `yolo check` reports for the floor"): one
// row per program the selected packs declare, with its disposition — provisioned (the copy
// `yolo host` runs: its version, when it was installed, where it is), missing (and what installs
// it), or no floor entry (why, and what `yolo host` runs instead) — and beside it every OTHER copy
// of that program on PATH or at a hint location, named as not run by `yolo host`. It also reports
// an install running now, an interrupted one left behind, and an entry no selected pack delivers.
//
// It INSTALLS NOTHING and reaches no network: every fact comes from the prefix itself
// (hostfloor.Floor.Status), so `yolo check` stays an observe verb.
//
// Grading: a provisioned entry passes; a missing one is ungraded — it is not broken, the next
// launch installs it (HP-D3) — and so is a program that is not the floor's to hold
// (Floor.OutsideTheFloor, HNR-D4), which the launch looks up on its PATH. A program the floor
// cannot hold on this machine warns, because every `yolo host` launch refuses on it (HNR-D2), and
// so does an interrupted install's leftover, because it is disk nothing but `yolo prune --apply`
// will reclaim.
func (o *Options) sectionHostFloor(r *reporter) {
	if o.inJail() || !o.selectedPacksKnown {
		// A jail provisions its agents through its own launchers and has no host prefix; a
		// section driven without sectionPacks knows no selection and says nothing rather than
		// guessing.
		return
	}
	var in []hostfloor.PackPrograms
	for _, p := range o.selectedPacks {
		installs, _ := p.HonoredInstalls()
		in = append(in, hostfloor.PackPrograms{Pack: p.Name, Installs: installs})
	}
	progs := hostfloor.Programs(in)
	floor := o.hostFloor(progs)
	records := floor.Records()
	leftovers := floor.Leftovers()
	if len(progs) == 0 && len(records) == 0 && len(leftovers) == 0 {
		return
	}

	r.sectionHeader("yolo's copies of your agents")
	r.dim("yolo's own copies of your selected packs' agents, which `yolo host -- <agent>` runs, in " +
		floor.Dir)
	// THE LAUNCH PATH, as a launch from this shell would read it (hostpath; HE-D7): the PATH this
	// check was started with, then host_path's folders, as the child of `yolo host` searches it.
	lp := hostpath.Resolve(o.Getenv("PATH")).Child()
	home := paths.Home()
	selected := map[string]bool{}
	compactHealthy := !o.Verbose && len(progs) > 3
	healthyInstalled, healthyPending := 0, 0
	for _, p := range progs {
		selected[p.Bin()] = true
		st := floor.Status(p)
		lk := floor.Lock(p.Bin())
		share := config.ExplainHostShareMode(p.Pack, p.Bin(), p.Install.HostWrapper)
		hasStaleShim := false
		if share.Mode != config.HostShareWithShim {
			if _, err := os.Lstat(filepath.Join(paths.WrapDir(), p.Bin())); err == nil {
				hasStaleShim = true
			}
		}
		var otherCopies []string
		if st.Disposition != hostfloor.NoEntry {
			otherCopies = floor.OtherCopies(p.Bin(), lp.Value(), home, hostpath.ManagedDirs())
		}
		if compactHealthy && st.Disposition == hostfloor.Provisioned && !lk.Held && !hasStaleShim && len(otherCopies) == 0 && p.Install.AdvisoryMinVersion == nil {
			healthyInstalled++
			if st.Pending != "" {
				healthyPending++
			}
			continue
		}
		switch st.Disposition {
		case hostfloor.Provisioned:
			r.ok(fmt.Sprintf("%s: yolo's own copy is version %s, installed %s (%s)", p.Bin(), st.Record.Version,
				st.Record.Installed.Local().Format(time.DateOnly), st.Launcher))
			o.warnAdvisoryMinVersion(r, p, st.Record.Version, true)
			if st.Pending != "" {
				r.dim(fmt.Sprintf("%s: the next `yolo host -- %s` installs it again. %s", p.Bin(), p.Bin(), st.Pending))
			}
		case hostfloor.Missing:
			if st.Newer {
				// A newer yolo's record, which no launch of this yolo installs over (Ensure
				// refuses): the reason is that refusal, and its step is `yolo update`.
				r.dim(fmt.Sprintf("%s: %s", p.Bin(), st.Reason))
				break
			}
			// The launch installs at every host-management mode; the apply only under "own".
			by := "The first `yolo host -- " + p.Bin() + "` installs it."
			if hostOwned() {
				by = "The first `yolo host -- " + p.Bin() + "`, or `yolo host apply --assert`, installs it."
			}
			r.dim(fmt.Sprintf("%s: yolo has not installed its own copy yet (%s). %s", p.Bin(), st.Reason, by))
		case hostfloor.NoEntry:
			if !floor.OutsideTheFloor(p) {
				// THIS MACHINE cannot hold it: `yolo host` refuses to launch it rather than run a PATH
				// copy, and every launch's readiness act stops on it (host-agent-environment.md HNR-D1,
				// HNR-D2). The reason carries its own fix.
				// A WARNING, not a fact about the machine: every `yolo host` launch refuses on it.
				r.warn(fmt.Sprintf("%s: yolo has not installed its own copy (%s)", p.Bin(), st.Reason),
					fmt.Sprintf("`yolo host` will not start %s until yolo installs it. To use the one on your PATH "+
						"instead, run `%s`, then run `yolo check` again.", p.Bin(), config.HostFloorLeaveOutCommand(p.Pack)))
				if _, left := records[p.Bin()]; left {
					r.dim(fmt.Sprintf("%s: yolo still has a copy it no longer keeps, which `yolo host` "+
						"does not run. Next step: %s", p.Bin(), floor.StaleCopyStep(hostOwned(), p.Bin())))
				}
				break
			}
			// Not the floor's to hold (HNR-D4), so the copy on the launch's PATH IS what runs, and it
			// is named as that rather than as a copy `yolo host` does not run. The PATH is the
			// launch PATH as read here — the one this check was started with, then host_path's
			// folders — through the exec's own lookup: a launcher with another PATH may find
			// another copy, or none.
			runs := "and this check's PATH, with host_path's folders, has none"
			pathCopy := ""
			if c, err := lp.LookPathSkipping(p.Bin(), floor.BinDir()); err == nil {
				runs = "here, " + c
				pathCopy = c
			}
			r.dim(fmt.Sprintf("%s: yolo has no copy of its own (%s). `yolo host -- %s` runs the one on the PATH it is "+
				"started with, then host_path's folders (%s)", p.Bin(), st.Reason, p.Bin(), runs))
			if pathCopy != "" && p.Install.AdvisoryMinVersion != nil {
				o.warnAdvisoryMinVersion(r, p, o.probeProgramVersion(pathCopy, p.Install.ProbeArgs), false)
			}
			// A copy the floor installed before it stopped holding this program is a deselected entry,
			// which yolo host never runs (the launch's lookup skips the floor's bin/).
			if _, left := records[p.Bin()]; left {
				r.dim(fmt.Sprintf("%s: yolo still has a copy it no longer keeps, which `yolo host` "+
					"does not run. Next step: %s", p.Bin(), floor.StaleCopyStep(hostOwned(), p.Bin())))
			}
		}
		if lk.Held {
			r.dim(fmt.Sprintf("%s: an install is running now (pid %d)", p.Bin(), lk.PID))
		}
		if o.Verbose || !compactHealthy {
			r.dim(fmt.Sprintf("%s: sharing mode: %s (%s: %s)", p.Bin(), share.Mode, share.Source, share.Detail))
		}
		if hasStaleShim {
			shimPath := filepath.Join(paths.WrapDir(), p.Bin())
			fix := "Run `yolo host apply --assert` to remove the stale shim."
			if !hostOwned() {
				fix = "Remove it with `rm -f " + shquote.Quote(shimPath) + "` (or set `host_management = \"own\"` and run `yolo host apply --assert`)."
			}
			r.warn(fmt.Sprintf("%s: stale shim at %s (sharing mode is %s)", p.Bin(), shimPath, share.Mode),
				fix+" "+recheckLine)
		}
		for _, other := range otherCopies {
			r.dim(fmt.Sprintf("%s: also at %s, which `yolo host` does not run", p.Bin(), other))
		}
	}
	if healthyInstalled > 0 {
		msg := fmt.Sprintf("%d host-floor program(s) installed", healthyInstalled)
		if healthyPending > 0 {
			msg += fmt.Sprintf(" (%d pending refresh on next run)", healthyPending)
		}
		r.ok(msg + " — run `yolo check --verbose` for per-program details")
	}
	var stale []string
	for _, bin := range sortedRecordBins(records) {
		if !selected[bin] {
			stale = append(stale, bin)
		}
	}
	if len(stale) > 0 {
		r.dim(fmt.Sprintf("yolo has copies of %s, but no selected pack delivers them any more. Next step: %s",
			strings.Join(stale, ", "), floor.StaleCopyStep(hostOwned(), stale...)))
	}
	if len(leftovers) > 0 {
		var ps []string
		for _, l := range leftovers {
			ps = append(ps, l.Path)
		}
		r.warn(fmt.Sprintf("%d interrupted install(s) left files in yolo's install folder", len(leftovers)),
			"`yolo prune --apply` removes them:\n"+strings.Join(ps, "\n")+"\n"+recheckLine)
	}
	r.blank()
}

// hostFloor is the floor this section reads: Options.HostFloor when the CLI wired it (the
// launch's own construction), otherwise the prefix under this home with the user-scope
// `host_floor`, which is all a disposition reads.
func (o *Options) hostFloor(progs []hostfloor.Program) *hostfloor.Floor {
	if o.HostFloor != nil {
		return o.HostFloor(progs)
	}
	wire := config.HostFloorWire()
	return &hostfloor.Floor{
		Dir: paths.HostFloorDir(), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		NodeFloor: hostfloor.HighestNodeFloor(progs),
		Include:   func(pack string) bool { return entrypoint.PackPolicyAllows(wire, pack) },
		Outranked: hostfloor.Outranker(func(bin string) []string {
			return config.ProvisionerOrder(config.ProvisionerEnvHost, bin)
		}, o.lookup()),
	}
}

func sortedRecordBins(m map[string]*hostfloor.Record) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// hostOwned reports whether the declared host-management mode is "own", the one mode whose
// `yolo host apply --assert` removes what the floor no longer keeps (hostfloor.StaleCopyStep).
func hostOwned() bool { return config.HostManagementMode() == config.HostManagementOwn }

// observedVersionRe extracts the first dotted version (X.Y or X.Y.Z, optional leading "v")
// from a floor record or a program's version-probe output.
var observedVersionRe = regexp.MustCompile(`(?:^|[^0-9A-Za-z._])v?(\d+\.\d+(?:\.\d+)?)(?:$|[^0-9A-Za-z._]|[-+][0-9A-Za-z.-]+)`)

func parseObservedVersion(raw string) string {
	m := observedVersionRe.FindStringSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

const advisoryVersionProbeTimeout = 3 * time.Second

// probeProgramVersion runs a PATH-managed program with its first declared `probe_args` flag
// under a short timeout and extracts its version. Silent ("") when no probe_args are declared,
// when the command fails or times out, or when its output carries no parseable version.
func (o *Options) probeProgramVersion(binPath string, probeArgs []string) string {
	if binPath == "" || len(probeArgs) == 0 {
		return ""
	}
	execFn := o.Exec
	if execFn == nil {
		execFn = realExec
	}
	res := execFn([]string{binPath, probeArgs[0]}, "", nil, advisoryVersionProbeTimeout)
	if !res.Ran || res.Timeout || res.RC != 0 {
		return ""
	}
	if v := parseObservedVersion(res.Stdout); v != "" {
		return v
	}
	return parseObservedVersion(res.Stderr)
}

// warnAdvisoryMinVersion warns when an installed host copy's observed version is strictly below
// the program's declared `advisory_min_versions` entry (docs/reference/mcp-configuration.md MC-D1).
// Silent when no floor is declared, when the version is absent or unparseable, or when it meets
// the advisory minimum.
func (o *Options) warnAdvisoryMinVersion(r *reporter, p hostfloor.Program, rawVersion string, fromFloor bool) {
	amv := p.Install.AdvisoryMinVersion
	if amv == nil {
		return
	}
	observed := parseObservedVersion(rawVersion)
	if observed == "" || packdecl.CompareVersions(observed, amv.Version) >= 0 {
		return
	}
	where := "PATH copy"
	var step string
	if fromFloor {
		where = "yolo's own copy"
		if hostOwned() {
			step = fmt.Sprintf("update yolo's own copy: `yolo host -- %s` (or `yolo host apply --assert`)", p.Bin())
		} else {
			step = fmt.Sprintf("update yolo's own copy: `yolo host -- %s`", p.Bin())
		}
	} else if cmd := pathProgramUpdateCommand(p.Install); cmd != "" {
		step = fmt.Sprintf("update it: `%s`", cmd)
	} else {
		step = fmt.Sprintf("update %s to %s or newer", p.Bin(), amv.Version)
	}
	r.warn(fmt.Sprintf("%s: %s is version %s, below the %s yolo recommends (%s)",
		p.Bin(), where, observed, amv.Version, amv.Reason), step)
}

// pathProgramUpdateCommand derives the one-command update step for a PATH-managed copy from the
// program's pack declaration (MC-D1: no agent-name switch in core).
func pathProgramUpdateCommand(in packdecl.Install) string {
	if in.Kind == "npm" {
		if name, _ := packdecl.SplitNpmSpec(in.Package); name != "" {
			return "npm install -g " + name + "@latest"
		}
	}
	if len(in.UpdateVerb) > 0 {
		argv := append([]string{in.Bin}, in.UpdateVerb...)
		return shquote.Join(argv)
	}
	return ""
}
