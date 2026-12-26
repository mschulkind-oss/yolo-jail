package check

import (
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"

	"github.com/mschulkind-oss/yolo-jail/internal/broker"
	"github.com/mschulkind-oss/yolo-jail/internal/claudeview"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/nixdiag"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

// checkLoopholes surfaces loophole discovery + each
// loophole's own self-check. Bad manifests warn; non-zero self-checks fail.
func (o *Options) checkLoopholes(r *reporter) {
	if o.inJail() {
		r.skip("yolo check does not check host services from inside a jail", "Host services run on the host. Run `yolo check` on the host to see whether they are healthy.")
		return
	}
	// FIRST, before any loophole is reported: a still-populated retired directory
	// (OQ-LP10) means loopholes that WERE running host daemons are now inert. `yolo
	// check` is the command someone runs when that happens, and the discovery-time
	// stderr line is easy to scroll past — so it gets a graded row of its own, with the
	// whole migration instruction as the detail.
	if stranded := loopholes.RetiredUserLoopholes(); len(stranded) > 0 {
		r.warn("retired loopholes directory still holds "+
			fmt.Sprintf("%d module(s): %s", len(stranded), strings.Join(stranded, ", ")),
			loopholes.RetiredUserLoopholeNotice())
	}
	// The backend the next launch would use, for the per-backend admission below: what Check
	// resolved, else what the environment or config names, else "" (admit every service).
	admitRuntime := o.loopholeRuntime
	if admitRuntime == "" {
		if cfg := loadConfigLoose(o.Workspace); cfg != nil {
			admitRuntime = o.configuredRuntimeName(cfg)
		}
	}
	// ValidateSet, not ValidateLoopholes: the SAME walk, plus the ORIGIN GATE the
	// entries cannot carry — a ValidateEntry is a manifest, not a set. Both halves are
	// load-bearing here, and only the second one was missing: the walker already reads
	// the recorded pack modules, so a pack-shipped loophole was already LISTED, but the
	// doctor face went through the package-level RunDoctorChecks, which refuses every
	// SourcePack record by construction (a slice carries no gate). An APPROVED pack's
	// self-check therefore reported "could not run" and its output never reached the
	// screen.
	//
	// IT COST NOTHING WHEN IT LANDED AND IT DOES NOW: `host-processes` moved into a pack
	// on 2026-08-18 and it DOES declare a doctor_cmd, which is the case OQ-A12 was built
	// ahead of (docs/reference/loophole-system.md). Landing the conversion without this
	// fix would have printed a cheerful all-green while a pack-shipped loophole's
	// self-check went unreported — on exactly the command a user reaches for when a
	// loophole has silently stopped. The broker is the other one that declares a
	// doctor_cmd, and as of 2026-08-19 it is a pack's too — so both of yolo's own
	// doctor_cmds now reach the screen only through this fix.
	//
	// It is also the honest completion of docs/reference/pack-system.md's doctor
	// ruling: `check` reads loophole health through the manifest surface rather than
	// hand-rolled Go. Nothing about WHAT a doctor_cmd does or WHEN it runs moves — the
	// origin and placement gates still live in the callee, where a slice cannot forget
	// them, and an unapproved pack is still refused WITH its reason (below, in the
	// RC==nil branch). Only which loopholes this section can see changes.
	entries, set := loopholes.ValidateSet()
	// Every `supersedes` claim that matched no served capability, GRADED — the loophole
	// half of docs/reference/stringly-typed-references-principle.md (RM-D1). Discover warns
	// these to stderr as it applies the claims, but this section walks through ValidateSet
	// and never calls Discover, so until this row existed the did-you-mean reached neither
	// the screen nor the summary of the one command a user runs to find out why a
	// supersession did nothing. SupersessionProblems is PURE (it recomputes from the Set's
	// records and claims), so asking here duplicates nothing.
	//
	// BEFORE the "no loopholes installed" return, because a claim on a machine that serves
	// no capability at all is the case where it most certainly did nothing.
	//
	// A [FAIL], so `check` exits non-zero: the launch REFUSES an unmatched claim
	// (run.refuseUnmatchedSupersessions, §7 step 4), and a preflight predicts the launch's
	// disposition (RM-D1, which decided OQ-RM1). It was a [WARN] while the launch only warned.
	// The prediction reads the launch's own gate, not a copy: ValidateSet and the launch's
	// SupersessionProblemsFor are one construction (validateSetOf) over two inputs, the
	// recorded packs here and the staged ones there. The note carries what the refusal
	// carries under the sentence — the remedy and, only when version.SourceSkew proves it,
	// the skew clause (RM-D2) — computed once and only when a claim failed to match.
	if problems := set.SupersessionProblems(); len(problems) > 0 {
		fix := "The launch refuses this. " + strings.Join(
			loopholes.UnmatchedSupersessionFix(o.skewRepoRoot()), "\n")
		for _, problem := range problems {
			r.fail("pack supersession matched no served capability", problem+"\n"+fix)
		}
	}
	if len(entries) == 0 {
		r.ok(fmt.Sprintf("No loopholes installed (install one as a pack; %s is "+
			"selected implicitly when it exists)", paths.LocalPackDir()))
		return
	}
	o.checkDarwinTerminalNotifier(r, entries)
	// Every loophole here is a pack's (ValidateSet reads the recorded packs), and a pack's
	// loophole has no switch: it runs whenever its pack is selected and grants nothing until a
	// grant covers the project (docs/reference/loophole-grants.md §4.1). So an `enabled`
	// key an agent-editable workspace file writes for one switches nothing, and the row says so
	// in the launch's own words (config.SwitchesNothingDisclosure) and then carries on to the
	// self-check, because the loophole is about to run. A user-scope key draws no row here; the
	// launch's validation names it.
	//
	// The per-workspace file (config/workspacefile.go) is yolo's own, user scope, and so draws
	// no row of its own (OQ-A13); `Config Files` above names the file.
	switches := config.WorkspaceLoopholeSwitches(o.Workspace)
	wsFile := config.ReadWorkspaceFile(o.Workspace)
	// The merged `loopholes` block, read for each settings validator's snapshot below.
	settingsCfg := loadConfigLoose(o.Workspace)
	settingsBlock := loopholeConfigBlock(settingsCfg)
	for _, e := range entries {
		if e.Err != "" {
			r.warn("loophole "+filepath.Base(e.Path)+": invalid manifest",
				e.Err+"\nFix "+e.Path+" (`yolo pack --help` documents a loophole's fields), or remove it, "+recheck)
			continue
		}
		lp := e.Loophole
		if sw, wsScoped := switches[lp.Name]; wsScoped {
			if _, decided := wsFile.LoopholeSwitch(lp.Name); !decided {
				title := "loophole " + lp.Name + ": `enabled` in " + sw.File + " switches nothing"
				if loopholedecl.HasOffSwitch(lp.Name) {
					title = "loophole " + lp.Name + ": `enabled` in " + sw.File
				}
				r.warn(title, config.WorkspaceSwitchDisclosure(lp.Name, sw.File, sw.Enabled))
			}
		}
		if !lp.Enabled || (lp.Name == "aws-auth" && offSwitchedByLaunch(settingsCfg, lp.Name)) {
			r.ok("loophole " + lp.Name + ": disabled")
			continue
		}
		// Every gate of Active() but the switch — NOT RequirementsMet() alone. That
		// probe folds in neither supersession nor `platforms`, so a loophole a selected
		// pack superseded, or one this machine cannot run at all, used to fall through to
		// its doctor_cmd: executed on the host, graded as a live row ("self-check ok", or
		// a [FAIL] for something the user's own pack selection switched off), with the
		// broker's daemon-liveness block under it.
		if reason, inert := inertReason(lp); inert {
			// The one inactive answer with a fix the user runs: a downloaded binary not
			// fetched yet (docs/reference/pack-binaries.md BP-D5). A launch never
			// fetches, so this loophole the user switched on stays off until they do;
			// that is a warning, where an unsupported platform is a fact to note.
			if why, unfetched := lp.UnfetchedBinaryReason(); unfetched && why == reason {
				r.warn("loophole "+lp.Name+": inactive ("+reason+")",
					"Run `yolo pack install` on this machine; a launch never downloads a "+
						"loophole's program.")
				continue
			}
			r.ok("loophole " + lp.Name + ": inactive (" + reason + ")")
			continue
		}
		// HS-D34: a doorway whose host service the placement rule refuses refuses the launch, on
		// every backend. The prediction says so as a [FAIL], before the validator and self-check,
		// which the same rule would only skip.
		if o.reportPlacementRefusedDoorway(r, set, lp, admitRuntime) {
			continue
		}
		validates := lp.HostDaemon != nil && len(lp.HostDaemon.SettingsCheck) > 0
		if validates && !set.MayRunHostCode(lp) {
			// A settings_check is host execution just like doctor_cmd, so an ungated record's
			// validator is never invoked. Since OQ-TP9 deleted the fetched-pack approval, every
			// pack module a real caller resolves is approved (run.packLoopholeModules), so this
			// is the caller-resolved-no-packs case: the doctor gate calls the same refusal a yolo
			// bug. It skips the doctor_cmd too, which would only repeat it.
			r.warn(lp.Name+": yolo did not check this service's settings",
				"This is a yolo bug, not a problem with your config. Report it at "+issuesURL+
					" with the output of `yolo --version`.")
			continue
		}
		if validates && admitRuntime != "" &&
			!run.HostServiceAdmittedOn(admitRuntime, lp.Name, claudeview.Selected(admitRuntime, o.Getenv)) {
			// The launch on this backend does not start the service, so it never runs the
			// validator either; running it here would grade settings nothing reads.
			r.ok("loophole " + lp.Name + ": not started on " + admitRuntime + " (settings validator not run)")
			validates = false
		}
		var frozen []byte
		if validates {
			if problems := lp.PlacementProblems(o.Workspace); len(problems) > 0 {
				r.warn(lp.Name+": yolo did not check this service's settings", strings.Join(problems, "\n"))
				continue
			}
			var err error
			frozen, _, err = loopholes.FrozenSettingsBytes(lp, loopholes.WithProjectRequestSettings(settingsCfg, lp, loopholes.SuppliedSettings(settingsBlock, lp)))
			if err != nil {
				r.fail("loophole "+lp.Name+": settings validation failed",
					"Could not resolve the declared settings snapshot: "+err.Error()+"\n"+run.LoopholeSettingsFixStep(lp))
				continue
			}
			packName := settingsValidatorPackName(o.selectedPacks, lp)
			if packName == "" {
				packName = "selected pack"
			}
			r.dim(fmt.Sprintf("Running the settings validator from pack %q for host service %q on your machine", packName, lp.Name))
			checked := loopholes.RunSettingsCheck(lp, frozen)
			if checked.Outcome != hostservice.CommandAccepted {
				label := "settings validator failed"
				switch checked.Outcome {
				case hostservice.CommandRefused:
					label = "settings validation refused"
				case hostservice.CommandTimedOut:
					label = "settings validator timed out"
				case hostservice.CommandStartFailed:
					label = "settings validator could not start"
				}
				next := "\nThe launch will refuse these settings; correct them and run `yolo check --no-build` again."
				if checked.Outcome != hostservice.CommandRefused {
					// A timeout or a validator that cannot start says nothing about the settings.
					next = "\nThe launch will refuse until the validator completes; its remedy above is the next step."
				}
				r.fail("loophole "+lp.Name+": "+label, checked.Reason+"\nRemedy: "+checked.Remedy+next)
				continue
			}
			r.ok("loophole " + lp.Name + ": settings accepted")
		}
		if len(lp.DoctorCmd) == 0 {
			r.ok("loophole " + lp.Name + ": no self-check declared")
			continue
		}
		if len(lp.Settings) > 0 && frozen == nil {
			var err error
			frozen, _, err = loopholes.FrozenSettingsBytes(lp, loopholes.WithProjectRequestSettings(settingsCfg, lp, loopholes.SuppliedSettings(settingsBlock, lp)))
			if err != nil {
				r.fail("loophole "+lp.Name+": self-check settings could not be resolved",
					"Could not resolve the current settings snapshot: "+err.Error()+"\n"+run.LoopholeSettingsFixStep(lp))
				continue
			}
		}
		settings := map[string][]byte{}
		if len(lp.Settings) > 0 {
			settings[lp.Name] = frozen
		}
		// set.RunDoctorChecks, not the package-level function: the Set is what carries
		// the origin gate, and the ungated door is nailed shut rather than documented —
		// through it a pack-shipped record comes back RC=nil however approved its pack
		// actually is. An UNAPPROVED pack still comes back RC=nil, from the callee, and
		// lands in the RC==nil branch with the refusal as its note; that is visible
		// rather than silent, which is the whole difference between "withheld" and
		// "declares no self-check".
		// The backend decides whether the next launch starts this service at all, and only
		// this caller knows the backend: say so to the self-check, whose remedy otherwise
		// names the service's own log, a dead end where nothing started it (the Claude
		// broker on Apple Container, where Claude refreshes its own login).
		notStarted := admitRuntime != "" &&
			!run.HostServiceAdmittedOn(admitRuntime, lp.Name, claudeview.Selected(admitRuntime, o.Getenv))
		var doctorEnv map[string][]string
		if notStarted {
			doctorEnv = map[string][]string{lp.Name: {hostservice.DoctorNotStartedOnEnv + "=" + admitRuntime}}
		}
		results := set.RunDoctorChecksWithSettings([]*loopholes.Loophole{lp}, 10*time.Second, settings, doctorEnv)
		res := results[0]
		switch {
		case res.RC != nil && *res.RC == 0:
			r.ok("loophole " + lp.Name + ": self-check ok")
			reportSelfCheckLines(r, lp.Name, res.Output)
		case res.RC == nil:
			out := res.Output
			if out == "" {
				out = "command missing"
			}
			r.warn("loophole "+lp.Name+": self-check could not run", selfCheckNotRunNote(out, lp.DoctorCmd))
		default:
			if graded := reportSelfCheckLines(r, lp.Name, res.Output); graded == 0 {
				// Zero GRADED lines is not zero output: a doctor_cmd owes the protocol
				// nothing, and one that failed in its own words (openai-auth-broker's did,
				// until it spoke the protocol) was reported as "no output" over the one
				// sentence saying what broke. Show what it printed; say "no output" only
				// when that is true.
				note := strings.TrimSpace(res.Output)
				if note == "" {
					// Nothing says why, so the note names who can: the pack that ships the
					// self-check, and the config line that turns the loophole off meanwhile.
					note = "no output, so nothing says why. The pack or config that declares " + lp.Name + " owns this " +
						"self-check; removing that pack (`yolo pack remove <pack>`) turns it off meanwhile."
				}
				r.fail(fmt.Sprintf("loophole %s: self-check failed (rc=%d)", lp.Name, *res.RC), note)
			}
		}
		// OUTSIDE the switch, and deliberately: the daemon-liveness block is the
		// first thing you want when the self-check FAILED (expired shared creds
		// are usually a dead or wedged broker), and it used to hang off the rc=0
		// branch only — where the freshness grading also lived, so a bad grade
		// could not coexist with a non-zero rc. Now that the grading is behind
		// doctor_cmd, a bad grade IS a non-zero rc, and gating liveness on rc=0
		// would hide it in exactly the case it is diagnostic.
		//
		// Not where the next launch never starts the broker: its liveness rows promise that
		// "the first `yolo run` will spawn it", which is false there.
		if lp.Name == brokerLoopholeName {
			if notStarted {
				r.ok("loophole " + lp.Name + ": daemon not started on " + admitRuntime +
					" (Claude refreshes its own login there)")
			} else {
				o.reportBrokerDaemon(r)
			}
		}
	}
}

// reportPlacementRefusedDoorway reports, as a [FAIL], a loophole whose host service the placement
// rule (docs/reference/loophole-system.md#the-placement-rule) refuses while a doorway the next
// launch on rt serves forwards to it, and reports whether it did. That launch refuses on every
// backend (docs/reference/host-notch-services.md#HS-D34, run's refusePlacementOfDoorways), so the row
// says so and names the fix. Only where the backend's spawn would start the service
// (run.HostServiceAdmittedOn), as the launch judges it; a loophole with no served doorway keeps
// the rows below, since its launch only skips the service.
func (o *Options) reportPlacementRefusedDoorway(r *reporter, set loopholes.Set, lp *loopholes.Loophole, rt string) bool {
	if rt != "" && !run.HostServiceAdmittedOn(rt, lp.Name, claudeview.Selected(rt, o.Getenv)) {
		return false
	}
	served := loopholes.ServedJailDaemons(rt, set.JailDaemons([]*loopholes.Loophole{lp}, rt, nil))
	if len(loopholes.Doorways(served)) == 0 {
		return false
	}
	problems := lp.PlacementProblems(o.Workspace)
	if len(problems) == 0 {
		return false
	}
	pack := "its pack"
	if name := settingsValidatorPackName(o.selectedPacks, lp); name != "" {
		pack = fmt.Sprintf("pack %q", name)
	}
	r.fail(lp.Name+": the next launch will refuse to start this host service",
		strings.Join(problems, "\n")+"\n"+fmt.Sprintf("yolo will not start the %q host service from where "+
			"its files are now (the lines above name the folder). Move %s's files out of "+
			"that folder, then run `yolo check --no-build` again.", lp.Name, pack))
	return true
}

func settingsValidatorPackName(packs []*packload.Pack, lp *loopholes.Loophole) string {
	if lp == nil {
		return ""
	}
	moduleDir := filepath.Clean(lp.Path)
	for _, pack := range packs {
		if pack == nil {
			continue
		}
		mods, _, _ := pack.LoopholeModules()
		for _, mod := range mods {
			if filepath.Clean(mod.Dir) == moduleDir {
				return pack.Name
			}
		}
	}
	return ""
}

// inertReason reports why a loophole whose switch is ON still does nothing here, or
// ("", false) when a launch would run it. It is Active()'s gates minus `Enabled` —
// supersession, then `platforms`, then the `requires` probes — worded by InactiveReason,
// the one place that orders them (docs/reference/loophole-system.md: "the order is
// load-bearing and InactiveReason repeats it").
//
// Minus `Enabled` because both sections here answer the switch themselves, so the
// question is asked on a copy whose switch is set: a copy, never the record, because the
// record is the Set's and RunDoctorChecks reads it next.
func inertReason(lp *loopholes.Loophole) (string, bool) {
	on := *lp
	on.Enabled = true
	return on.InactiveReason()
}

// offSwitchedByLaunch reports whether the launch keeps the off-switch loophole name off under cfg:
// `[allow.<pack>] off = true` or a legacy `enabled: false`, as LaunchBlock reads them (LC-D3). The
// manifest's own `enabled` says nothing about the user's switch, so every check of an off-switch
// loophole asks this too, and a loophole it keeps off runs no host code and is not graded.
func offSwitchedByLaunch(cfg *jsonx.OrderedMap, name string) bool {
	if cfg == nil || !loopholedecl.HasOffSwitch(name) {
		return false
	}
	block := loopholes.LaunchBlock(cfg)
	if block == nil {
		return false
	}
	v, _ := block.Get(name)
	spec, _ := v.(*jsonx.OrderedMap)
	if spec == nil {
		return false
	}
	ev, _ := spec.Get("enabled")
	enabled, isBool := ev.(bool)
	return isBool && !enabled
}

// loopholeConfigBlock returns cfg's merged (user + workspace) `loopholes` block, or nil
// when there is no config or no block: what a launch reads a loophole's settings from, before a
// project's request-scope settings are laid over it (loopholes.WithProjectRequestSettings).
//
// LOOSE: cfg is loadConfigLoose's, so an unreadable or invalid config yields nil rather than an
// error, because the
// config's own validity is a different section's report and `yolo check` must not lose
// the loophole rows over it.
func loopholeConfigBlock(cfg *jsonx.OrderedMap) *jsonx.OrderedMap {
	if cfg == nil {
		return nil
	}
	// ConfigBlock: under a TOML user config a pack's settings are its `[allow.<pack>]` table.
	return loopholes.ConfigBlock(cfg)
}

// reportSelfCheckLines renders a self-check's own graded output — "FAIL:" as a
// fail, "NOTE:" as a warn, "OK:" as a pass — and returns how many lines it
// rendered. The trailing colon-less "OK" summary is not a graded line; the
// caller's "self-check ok" header covers that.
//
// Core used to render only the FAIL lines, and only when rc was non-zero, which
// meant a passing self-check's own findings never reached the screen. That is
// precisely what forced `yolo check` to re-implement the broker's shared-creds
// freshness grading in Go against `claudeAiOauth.expiresAt` (deleted with this
// change): the number existed, but there was no way for a loophole to REPORT a
// healthy-but-informative measurement through the doctor_cmd seam it already
// declared. Rendering the whole protocol is what makes doctor_cmd the extension
// point it was always documented to be — for every loophole, not just this one.
func reportSelfCheckLines(r *reporter, name, output string) int {
	lines := nixdiag.SplitSelfCheckLines(output)
	for _, l := range lines {
		switch l.Grade {
		case nixdiag.GradeFail:
			r.fail("loophole "+name+": "+l.Title, l.Detail)
		case nixdiag.GradeNote:
			r.warn("loophole "+name+": "+l.Title, l.Detail)
		case nixdiag.GradeOK:
			r.ok("loophole " + name + ": " + l.Title)
		}
	}
	return len(lines)
}

// reportBrokerDaemon reports the Claude broker's running copies: one row per jail's own copy,
// and an informational pass, with the optional cleanup, for a host-wide one an older yolo left.
//
// NOTHING RUNNING IS A PASS since HD-R1 (docs/reference/host-daemon-ownership.md#management-surface): each jail
// starts its own broker and ends it with the jail, so with no jail running there is no daemon,
// and "nothing to report" is the correct answer rather than the blind spot it was while one
// shared daemon was meant to be up whether or not a jail used it.
//
// LIVENESS HERE IS "the socket accepts" (broker.SingletonReachable, which writes nothing), not
// a protocol round trip: the daemon's first read on every connection is yolo's connection
// preamble, which a host-side check belonging to no jail must not forge. The round trip
// survives one row down, in checkBrokerEndpoint, which reaches a daemon through a jail's own
// front.
func (o *Options) reportBrokerDaemon(r *reporter) {
	insts := broker.RunningInstances(brokerLoopholeName)
	if len(insts) == 0 {
		r.ok("loophole " + brokerLoopholeName + ": no daemon running (each jail starts its own " +
			"and ends it with the jail)")
		return
	}
	var accepting []broker.Instance
	for _, i := range insts {
		pids := "unknown"
		if len(i.PIDs) > 0 {
			ps := make([]string, len(i.PIDs))
			for k, p := range i.PIDs {
				ps[k] = strconv.Itoa(p)
			}
			pids = strings.Join(ps, ",")
		}
		switch {
		case i.HostWide:
			// INFORMATIONAL, not a warning (the owner's coexistence decision, 2026-10-16), and only
			// what is known (HD-D31): no jail this yolo launched uses it, and whether a jail an
			// older yolo launched still does is not visible here, so it is the stop's condition.
			r.ok(fmt.Sprintf("loophole %s: a host-wide daemon an older yolo left is running "+
				"(pid=%s); jails this yolo launches do not use it", brokerLoopholeName, pids))
			r.note("Only a jail an older yolo launched can. Once none is running, `" +
				broker.StopHostWideCommand(brokerLoopholeName) + "` ends it.")
		case i.Accepting:
			if !o.Verbose {
				accepting = append(accepting, i)
				continue
			}
			r.ok(fmt.Sprintf("loophole %s: jail %s's daemon live (pid=%s, socket accepting)",
				brokerLoopholeName, i.Jail, pids))
		default:
			// A WARN, not a FAIL: a jail that ended without its teardown (a SIGKILLed launcher)
			// leaves exactly this socket, which is an ordinary state on a machine and not a
			// verdict that should fail `yolo check` for every workspace on it.
			r.warn(fmt.Sprintf("loophole %s: jail %s's daemon not accepting (socket %s)",
				brokerLoopholeName, i.Jail, i.Socket),
				"Its daemon died, or its jail ended without stopping it. If that jail is still "+
					"running, its Claude refreshes fail: leave it and launch it again, which "+
					"starts a fresh copy (`yolo "+broker.HostDaemonVerb+" logs "+brokerLoopholeName+
					"` shows why). If it is not, `yolo "+broker.HostDaemonVerb+" stop "+brokerLoopholeName+
					"` clears the socket it left, as does the next launch of that workspace.")
		}
	}
	if len(accepting) == 1 {
		i := accepting[0]
		pids := "unknown"
		if len(i.PIDs) > 0 {
			ps := make([]string, len(i.PIDs))
			for k, p := range i.PIDs {
				ps[k] = strconv.Itoa(p)
			}
			pids = strings.Join(ps, ",")
		}
		r.ok(fmt.Sprintf("loophole %s: jail %s's daemon live (pid=%s, socket accepting)",
			brokerLoopholeName, i.Jail, pids))
	} else if len(accepting) > 1 {
		r.ok(fmt.Sprintf("loophole %s: %d jail daemon(s) live (sockets accepting — run `yolo check --verbose` for per-jail PIDs)",
			brokerLoopholeName, len(accepting)))
	}
}

// checkBrokerEndpoint probes one jail's broker endpoint end-to-end THROUGH THE HOP
// THE JAIL USES — read the endpoint file, pin its certificate, present its token,
// then ping the jail's broker behind it — naming the failing LAYER.
//
// Probing the daemon's own Unix socket instead would test a path no jail
// travels: that socket is host-only, so it can be perfectly healthy while the
// jail's half is unpublished, stale, or mismatched. It is now also the ONLY probe
// in the tree that can still make the protocol round trip at all — going through
// the front is what puts yolo's connection preamble ahead of the ping, which the
// daemon requires and a host-side dial cannot honestly produce (brokerSocketAccepts).
//
// The prober can authenticate only because it runs as the uid that published the
// file and reads the same 0600 file the jail does — a property that exists because
// the token lives there rather than in the jail's environment. It never prints the
// file's contents.
//
// It was called checkBrokerRelay, and there is no relay: the per-jail process it
// named is deleted and svcendpoint's front does its job
// (docs/reference/loophole-system.md, "The per-jail relay is gone"). The hop this walks is unchanged.
func (o *Options) checkBrokerEndpoint(r *reporter, label, endpointPath, rt, cname string) {
	if !o.PathExists(endpointPath) {
		r.fail(label+": the sign-in service has not published its connection file",
			fmt.Sprintf("yolo expected the file %s. Either the service's listener failed to publish it, "+
				"the jail's own sign-in service never started, or the folder for host services was "+
				"removed. Stop the jail with `yolo stop`, then launch it again to publish the file.", endpointPath))
		return
	}
	if !svcendpoint.Probe(endpointPath) {
		r.fail(label+": the sign-in service's connection file is incomplete",
			fmt.Sprintf("%s exists but lacks part of what a connection needs (address, certificate, token). "+
				"It was cut short or written by an older yolo. Stop the jail with `yolo stop`, then launch it again to write it again.",
				endpointPath))
		return
	}
	// DialLocal, not Dial: the published address names the container runtime's
	// gateway, which a jail resolves and this host does not. Same port, same pinned
	// certificate, same token — only the name substituted. That substitution is why
	// the PASS below labels itself host-side; see hostSideProbeCaveat.
	conn, err := svcendpoint.DialLocal(endpointPath, 2*time.Second)
	if err != nil {
		if errors.Is(err, svcendpoint.ErrAuthRejected) {
			r.fail(label+": the sign-in service rejected this jail's token",
				fmt.Sprintf("The service's listener named by %s refused the token in that file, so "+
					"the file is out of date (an earlier jail's file was left behind). "+
					"Stop the jail with `yolo stop`, then launch it again to write a new one.",
					endpointPath))
			return
		}
		r.fail(label+": the sign-in service has stopped",
			fmt.Sprintf("yolo could not connect to the service's listener named by %s (%s). The yolo process "+
				"that launched this jail is gone, and the listener went with it. Stop the jail with "+
				"`yolo stop`, then launch it again.", endpointPath, err))
		return
	}
	ok := brokerPingConn(conn, 2*time.Second)
	_ = conn.Close()
	if ok {
		if v := o.brokerEndpointVisibleInJail(rt, cname); v != nil && !*v {
			r.fail(label+": the service runs on the host, but the jail cannot reach it",
				"Something removed and recreated the folder the jail uses to reach host services "+
					"(a cleanup of the host's /tmp, or a stop racing a start), so the jail still "+
					"points at the old, deleted folder and sign-in requests from the jail fail. "+
					"The new folder holds this jail's credential, so yolo cannot read it back either. "+
					"Stop the jail with `yolo stop`, then launch it again.")
		} else {
			r.ok(label + ": endpoint ok (cert-pinned, token-authenticated), broker answers " +
				"through it — host-side, says nothing about in-jail reachability")
		}
	} else {
		r.fail(label+": the sign-in service accepted the connection but did not answer",
			"`yolo broker logs` shows why. Leave the jail and launch it again to start a fresh sign-in service.")
	}
}

// checkHostServiceLiveness verifies, for each running jail, that each external
// host_daemon's socket or endpoint is alive. The loopholes it expects are this workspace's,
// so on a jail of another workspace it grades only what that jail published, and an absent
// file there is a [SKIP] rather than a [FAIL].
func (o *Options) checkHostServiceLiveness(r *reporter) {
	if o.inJail() {
		// Say so, rather than returning silently. Every sibling section announces why
		// it stepped aside; this one left its header standing over an empty block,
		// which reads as "probed, nothing to report" in exactly the place where the
		// honest answer is "not askable from here" — the host's per-jail service
		// directory is not mounted in, so there is nothing to probe.
		r.skip("yolo check does not test whether host services answer from inside a jail", "These probes dial host sockets; run `yolo check` on the host.")
		return
	}
	// ValidateSet, not ValidateLoopholes: only the Set construction applies the selected
	// packs' `supersedes` claims (ValidateSet says why), and without them a superseded
	// loophole's daemon — which no launch spawns — is queued below and probed as missing.
	entries, _ := loopholes.ValidateSet()
	var externals []*loopholes.Loophole
	enabled := map[string]*loopholes.Loophole{}
	for _, e := range entries {
		lp := e.Loophole
		if lp == nil || e.Err != "" {
			continue
		}
		if lp.Enabled {
			enabled[lp.Name] = lp
		}
		if _, inert := inertReason(lp); lp.Enabled && !inert && lp.HostDaemon != nil {
			externals = append(externals, lp)
		}
	}
	if len(externals) == 0 {
		r.ok("no host-side daemons to probe")
		// A broker an interrupted `yolo config apply` left can outlive the config that named it.
		if rt := o.detectRuntimeForListing(); rt == "podman" {
			cnames, _ := o.listRunningJailNames(rt)
			o.checkLiveBrokers(r, rt, cnames, enabled)
		}
		return
	}
	rt := o.detectRuntimeForListing()
	if rt == "" {
		r.warn("no container runtime found — skipping liveness probe",
			"Container Runtime, above, names the command that installs or starts one, "+recheck)
		return
	}
	cnames, listErr := o.listRunningJailNames(rt)
	if listErr != "" {
		r.warn("could not list running jails via "+rt, firstLine(listErr)+"\n"+probeNote(rt, "ps"))
		return
	}
	if len(cnames) == 0 {
		r.ok("no jails running — nothing to probe")
		return
	}
	o.checkLiveBrokers(r, rt, cnames, enabled)
	// Whether any loopback-TLS probe actually ran, so the caveat below appears only
	// under greens it qualifies. A run with nothing but AF_UNIX sockets has no
	// loopback hop to be wrong about — the socket is bind-mounted, not routed — and a
	// caveat printed there would train the reader to skip it where it matters.
	probedLoopbackTLS := false
	// THE LIST ABOVE IS THIS WORKSPACE'S, and the jails below are the machine's. externals
	// comes from this process's packs and this workspace's config, while the listing is
	// every running yolo jail, so a jail launched from ANOTHER workspace, whose config never
	// selected one of these loopholes, publishes nothing for it — and was graded "[FAIL] …
	// no endpoint published", telling the user to restart a jail that would publish nothing
	// after the restart either (reproduced 2026-09-29, a flaky integration test whenever
	// another suite's jail was up). This check cannot know another workspace's selection, so
	// on a foreign jail an ABSENT file is a skip; a file that jail DID publish is its own
	// service and is still probed below, and this workspace's own jail is graded as always.
	//
	// A jail of this workspace is any of its names: the legacy one an older yolo keyed it by, or
	// a setup's (runtime.IsJailOf, named-setups-plan.md SUP-D2).
	foreignCount := 0
	for _, cname := range cnames {
		if !runtime.IsJailOf(o.Workspace, cname) {
			foreignCount++
		}
	}
	for _, cname := range cnames {
		socketsDir := hostServiceSocketsDir(cname, o.IsMacOS)
		// Every service of this jail publishes into one directory, so a missing directory is
		// ONE cause: one row, naming the loopholes it takes down, rather than a FAIL per
		// loophole with remedies that disagree (one cause, one row: HE-D2,
		// docs/reference/host-agent-environment.md).
		if !o.PathExists(socketsDir) {
			names := make([]string, 0, len(externals))
			for _, lp := range externals {
				names = append(names, lp.Name)
			}
			r.fail(cname+": host-services directory missing ("+strings.Join(names, ", ")+")",
				fmt.Sprintf("Expected %s, where this jail's host services publish their "+
					"endpoints and sockets.  It was removed after the launch or never "+
					"created.  Relaunch the jail to recreate it.", socketsDir))
			continue
		}
		// Resolved once per jail, and only when a skip or compact foreign summary needs it: it can cost a runtime exec.
		isForeign := !runtime.IsJailOf(o.Workspace, cname)
		compactForeign := isForeign && !o.Verbose && foreignCount > 1
		foreignWorkspace, foreignResolved := "", false
		foreignPassed, foreignSkipped := 0, 0
		for _, lp := range externals {
			label := fmt.Sprintf("loophole %s @ %s", lp.Name, cname)
			published := publishedServicePath(socketsDir, lp)
			if isForeign && !o.PathExists(published) {
				if !foreignResolved {
					foreignWorkspace, foreignResolved = o.getContainerWorkspace(cname, rt), true
				}
				if compactForeign {
					foreignSkipped++
					continue
				}
				r.skip(label+": not graded from this workspace ("+foreignJailWhose(foreignWorkspace)+")",
					fmt.Sprintf("Nothing is published at %s, and this jail was launched from another "+
						"workspace, whose config may not select %s at all, so an absence there is "+
						"not a fault this check can see.  Run `yolo check` in that workspace to "+
						"grade it; a file it does publish is still probed from here.", published, lp.Name))
				continue
			}
			// When compacting a foreign jail, probe into a quiet scratch reporter so
			// healthy passes collapse to one summary line while any FAIL/WARN is
			// replayed verbatim to the real reporter.
			probeR := r
			var scratch *reporter
			if compactForeign {
				scratch = newReporter(io.Discard, false)
				probeR = scratch
			}
			if lp.Name == brokerLoopholeName {
				probedLoopbackTLS = true
				o.checkBrokerEndpoint(probeR, label, published, rt, cname)
			} else if lp.Transport == loopholes.TransportLoopbackTLS {
				probedLoopbackTLS = true
				o.checkLoopbackTLSService(probeR, label, published, lp.Name)
			} else {
				sockPath := published
				if !o.PathExists(sockPath) {
					probeR.fail(label+": no socket",
						fmt.Sprintf("Expected %s.  Daemon never started or "+
							"crashed at spawn.  Tail "+
							"~/.local/share/yolo-jail/logs/host-service-%s.log "+
							"for the reason; restart the jail to respawn.", sockPath, lp.Name))
				} else {
					conn, err := net.DialTimeout("unix", sockPath, 2*time.Second)
					if err != nil {
						probeR.fail(label+": socket dead",
							fmt.Sprintf("connect(%s) failed: %s.  "+
								"Daemon process likely exited; restart the jail.", sockPath, err))
					} else {
						_ = conn.Close()
						probeR.ok(label + ": socket accepting")
					}
				}
			}
			if compactForeign {
				if scratch.failed > 0 || scratch.warned > 0 {
					for _, f := range scratch.findings {
						switch f.Status {
						case "fail":
							r.fail(f.Message, f.Note)
						case "warn":
							r.warn(f.Message, f.Note)
						}
					}
				} else {
					foreignPassed += scratch.passed
					foreignSkipped += scratch.skipped
				}
			}
		}
		if compactForeign {
			if !foreignResolved {
				foreignWorkspace = o.getContainerWorkspace(cname, rt)
			}
			who := foreignJailWhose(foreignWorkspace)
			switch {
			case foreignPassed > 0 && foreignSkipped > 0:
				r.ok(fmt.Sprintf("%s (%s): %d service(s) accepting, %d not published — run `yolo check --verbose` for details", cname, who, foreignPassed, foreignSkipped))
			case foreignPassed > 0:
				r.ok(fmt.Sprintf("%s (%s): %d service(s) accepting", cname, who, foreignPassed))
			case foreignSkipped > 0:
				r.skip(fmt.Sprintf("%s (%s): %d service(s) not graded from this workspace", cname, who, foreignSkipped),
					"Run `yolo check` in that workspace to grade its services (or `yolo check --verbose` here).")
			}
		}
	}
	if probedLoopbackTLS {
		r.dim(hostSideProbeCaveat)
	}
}

// liveBrokerReport asks a jail's background yolo process about its live broker doorway; a variable so
// a test can answer for one.
var liveBrokerReport = run.LiveBrokerReport

// checkLiveBrokers says, for each running podman jail of this workspace, whether `yolo config apply`
// can start and stop host services in it, and names any it runs that no finished apply accounts for.
func (o *Options) checkLiveBrokers(r *reporter, rt string, cnames []string, enabled map[string]*loopholes.Loophole) {
	if rt != "podman" {
		return
	}
	exec := func(argv []string, dir string, env []string, timeout time.Duration) run.ExecResult {
		return run.ExecResult(o.Exec(argv, dir, env, timeout))
	}
	for _, cname := range cnames {
		if !runtime.IsJailOf(o.Workspace, cname) {
			continue
		}
		n := liveBrokerReport(o.Workspace, cname, exec, enabled)
		switch {
		case !n.Ready:
			r.dim(cname + ": host services cannot start or stop while it runs: " + n.Reason +
				". A loophole change waits for the next restart: run `yolo stop`, then `yolo`.")
		case len(n.Unrecorded) > 0:
			r.warn(cname+": host services left by an unfinished `yolo config apply`: "+strings.Join(n.Unrecorded, ", "),
				"Run `yolo config apply` in this workspace to clean them up, or `yolo stop`, then `yolo`.")
		case len(n.Active) > 0:
			r.ok(cname + ": host services started while it runs: " + strings.Join(n.Active, ", "))
		default:
			r.ok(cname + ": `yolo config apply` can start and stop host services while it runs")
		}
	}
}

// publishedServicePath is the one file a jail's host service lp publishes into socketsDir:
// the endpoint file for the Claude broker's front and every loopback-TLS service, the
// socket for everything else. The liveness section asks it both whether a foreign jail
// published anything and where each probe looks, so the two cannot name different files.
func publishedServicePath(socketsDir string, lp *loopholes.Loophole) string {
	if lp.Name == brokerLoopholeName || lp.Transport == loopholes.TransportLoopbackTLS {
		return filepath.Join(socketsDir, lp.Name+paths.ServiceEndpointExt)
	}
	return filepath.Join(socketsDir, lp.Name+".sock")
}

// foreignJailWhose names another workspace's jail for a skip row: with its workspace when
// the tracking file or the runtime says which (getContainerWorkspace), and without one when
// neither does, rather than printing that lookup's "unknown" placeholder as if it were a path.
func foreignJailWhose(workspace string) string {
	if workspace == "" || workspace == "unknown" {
		return "another workspace's jail"
	}
	return "another workspace's jail: " + workspace
}

// checkLoopbackTLSService probes one loopback-TLS host service end-to-end, naming
// the failing LAYER.
//
// The prober runs HOST-SIDE and as the same uid that published the file, so it can
// read the endpoint and authenticate exactly as the jail does — a property that only
// exists because the token lives in the file rather than in the jail's environment.
// It never prints the file's contents: that file is this jail's credential.
func (o *Options) checkLoopbackTLSService(r *reporter, label, endpointPath, name string) {
	if !o.PathExists(endpointPath) {
		r.fail(label+": no endpoint published",
			fmt.Sprintf("Expected %s.  Daemon never started or "+
				"crashed at spawn.  Tail "+
				"~/.local/share/yolo-jail/logs/host-service-%s.log "+
				"for the reason; restart the jail to respawn.", endpointPath, name))
		return
	}
	if !svcendpoint.Probe(endpointPath) {
		r.fail(label+": endpoint file incomplete",
			fmt.Sprintf("%s exists but does not parse as a complete endpoint "+
				"(address, certificate, token).  It was truncated or written by an "+
				"older yolo; restart the jail to republish it.", endpointPath))
		return
	}
	// DialLocal, not Dial: the published address names the runtime's gateway, which
	// a jail resolves and this host does not. Same port, same pinned cert, same
	// token — only the name substituted. That substitution is why the PASS below
	// labels itself host-side; see hostSideProbeCaveat.
	conn, err := svcendpoint.DialLocal(endpointPath, 2*time.Second)
	if err != nil {
		detail := fmt.Sprintf("Dialing the listener named by %s failed: %s.  "+
			"Daemon process likely exited; restart the jail.", endpointPath, err)
		if errors.Is(err, svcendpoint.ErrAuthRejected) {
			detail = fmt.Sprintf("The listener named by %s rejected the token in that "+
				"file.  The file is stale relative to the running daemon (it restarted "+
				"and republished, or a predecessor's file was left behind); restart the "+
				"jail.", endpointPath)
		}
		r.fail(label+": listener unreachable", detail)
		return
	}
	_ = conn.Close()
	r.ok(label + ": endpoint accepting (cert-pinned, token-authenticated) — host-side, " +
		"says nothing about in-jail reachability")
}

// hostSideProbeCaveat is the footnote under every green above, printed ONCE per run.
//
// It is here because the greens cannot be made honest by dialling differently. Both
// probes use svcendpoint.DialLocal, which keeps the published PORT and substitutes
// 127.0.0.1 — where the daemons bind, and the one address a jail cannot use. That
// substitution is not a wiring mistake to fix: `yolo check` runs HOST-SIDE, and the
// ADVERTISED address (the runtime's gateway name) is only meaningful from inside a
// network namespace the runtime built. A host-side prober therefore cannot fail for
// the reason a jail's clients fail, which is how a total loopback-TLS outage sat under
// an all-green check for four days (docs/reference/loopback-tls-reachability.md §7).
//
// So the output is made honest instead: each green says what it is, and this says
// where the answer it CANNOT give actually lives. Once, not per service — on a broken
// host every service fails for the same reason at the same instant, and a paragraph
// repeated under each one is a paragraph nobody reads (the same rule
// internal/entrypoint/reachability.go follows for its own shared explanation).
const hostSideProbeCaveat = "the probes above are HOST-SIDE: they dial 127.0.0.1, " +
	"where these daemons bind, so a green means the daemon answers — never that a JAIL " +
	"can reach it. Only the in-jail probe that runs at jail startup can say that."

// skewRepoRoot is the repo root the supersession row's skew clause compares against: the one
// the launch would resolve, or "" when none resolves, which version.SourceSkew answers with no
// skew. Asked only once a claim has failed to match.
func (o *Options) skewRepoRoot() string {
	if o.RepoRoot == nil {
		return ""
	}
	res, ok := o.RepoRoot()
	if !ok {
		return ""
	}
	return res.Root
}

// firstLine returns the first line of s, or "" when s is empty.
func firstLine(s string) string {
	if s == "" {
		return ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' || s[i] == '\r' {
			return s[:i]
		}
	}
	return s
}

// selfCheckNotRunNote is the next step for a self-check that reached no verdict (RC nil). A
// refusal before the run is the callee's ("not run: …"): an unfetched program names
// `yolo pack install` there, and a misplaced module where to install it, so its own words
// stand; the one that is yolo's own fault gains where to report it. Anything else is a program
// that would not start or did not finish, so the step is to run it by hand, where its own error
// shows.
func selfCheckNotRunNote(out string, doctorCmd []string) string {
	switch {
	case strings.Contains(out, "please report it"):
		return out + "\nReport it at " + issuesURL + " with the output of `yolo --version`."
	case strings.HasPrefix(out, "not run: "), len(doctorCmd) == 0:
		return out
	}
	return out + "\n" + probeNote(doctorCmd...)
}
