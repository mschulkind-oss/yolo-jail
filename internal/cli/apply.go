package cli

// apply.go is `yolo apply` — "make this environment match its description," split from
// "run something in it" (env-manager plan Phase 3, design §3.1). Today `yolo` means
// launch, and provisioning is a side effect of launching; `apply` names the make-it-so
// half so there is an answer to "set up my environment but don't run anything," and an
// answer at all at the host notch, where there is nothing to enter.
//
// Scope of THIS phase: the verb, its flags, and the notch routing. The heavy lifting
// differs by notch:
//   - jail: provision (build image, stage packs, render config, install every program the
//     selected packs declare) then exit. That is the launch `yolo -- true` performs, and the
//     verb runs exactly that launch (JR-D1, docs/reference/program-readiness.md) rather than
//     a second provisioner beside it; `--dry-run` prints the description instead.
//   - host: render the applicable config into the real home. That is Phase 4
//     (`yolo host apply`), gated on the host-render work; here it is recognized and routed
//     with an honest "not yet" rather than silently doing nothing.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/darwinpkg"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packoverlay"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

func runApply(args []string) int {
	// The host floor's nix closure (hostFloorNixMaterialize, darwinpkg.MaterializeAt) is tracked
	// through nixchildren.Start: a SIGTERM to yolo alone must stop it. SIGINT is left to the
	// interrupt scopes the patched advances run under.
	defer nixchildren.StopOnSigterm()()
	return applyMain(args[1:], os.Stdout, os.Stderr, colorForWriter(os.Stdout), os.Stdin)
}

// applyMain parses the flags and routes to a notch. stdin is the reader the host notch's
// destructive-change confirmation reads; a nil stdin (a test, or any non-interactive run)
// means "not confirmed", matching packMain's fail-closed contract — a scripted
// `yolo host apply --assert` must not destroy a user's MCP server because nobody was there to
// answer.
func applyMain(args []string, out, errw io.Writer, color bool, stdin io.Reader) int {
	// Read off the same argv before anything else, and refused here if the value is not one
	// yolo emits (outputformat.go). What the format is FOR is the host notch's dry run
	// ([OQ-RO4]); the refusal for every other route is below, where the notch is known.
	format, ok := parseOutputFormat("apply", args, errw)
	if !ok {
		return 2
	}
	var setupName string
	var dryRun, sealed, assert, revert, timing bool
	for i := 0; i < len(args); i++ {
		a := args[i]
		// Already consumed by the format parse above; this parser refuses an unrecognized
		// argument, so a `--format json` it did not skip would be rejected as one.
		if n := outputFormatTokens(args, i); n > 0 {
			i += n - 1
			continue
		}
		switch {
		case isHelpToken(a):
			io.WriteString(out, applyUsage+"\n")
			return 0
		case a == "--setup" || hasPrefix(a, "--setup="):
			fl, _ := readValueFlag(args, i, "--setup")
			if fl.err != nil {
				fmt.Fprintf(errw, "yolo apply: %v (a setup's name; `yolo setup list` names them)\n", fl.err)
				return 2
			}
			setupName, i = fl.value, fl.last
		case a == atFlag || hasPrefix(a, atFlag+"="):
			fl, _ := readValueFlag(args, i, atFlag)
			fmt.Fprintf(errw, "yolo apply: %v\n", atRemovedFor("apply", fl.value))
			return 2
		case a == "--dry-run":
			dryRun = true
		case a == "--assert":
			assert = true // write (the assert posture); default is observe/dry-run
		case a == "--sealed":
			sealed = true
		case a == "--revert":
			revert = true
		case a == hostTimingFlag:
			timing = true // the host notch's alone; refused below once the notch is known
		default:
			fmt.Fprintf(errw, "yolo apply: unexpected argument %q\n\n%s\n", a, applyUsage)
			return 2
		}
	}

	if _, err := config.LoadConfig("", false, func(string) {}); err != nil {
		fmt.Fprintf(errw, "yolo apply: %v\n", err)
		return 1
	}
	// THE SETUP is the one a launch from here would select (config.SelectSetup): --setup, then
	// YOLO_SETUP, then the user's `setup`, then the OS default, so each moves apply as it moves
	// the launch, and the verb acts at that setup's notch (setup.Setup.Kind). Exit 2 for a refused
	// --setup (misuse), 1 for a selection the machine refuses.
	refusedRC := 1
	if setupName != "" {
		refusedRC = 2
	}
	choice, err := config.SelectSetup(config.SetupInputs{
		Verb:      config.SetupForLaunch,
		Flag:      setupName,
		Getenv:    os.Getenv,
		GOOS:      platformGOOS(),
		InSession: os.Getenv("YOLO_VERSION") != "",
	})
	for _, w := range choice.Warnings {
		fmt.Fprintln(errw, w)
	}
	if err != nil {
		fmt.Fprintf(errw, "yolo apply: %v\n", err)
		return refusedRC
	}
	selected := choice.Setup
	notch := setupNotch(selected)
	hostAccount := notch == config.ConfinementHost && selected.RunAs == setup.RunAsYoloAccount
	// A guest on Linux is refused below with its own next steps (render.NotchUnbuilt); every
	// other setup this machine cannot run is refused here as `yolo host` refuses it.
	if !(notch == config.ConfinementGuest && !paths.IsMacOS) {
		if msg := verbSetupRefusal(selected, platformGOOS()); msg != "" {
			fmt.Fprintf(errw, "yolo apply: %s\n", msg)
			return refusedRC
		}
	}

	pr := richtext.Printer{W: out, Color: color}
	// THE FLAG BELONGS TO ONE ROUTE, and every other one refuses it rather than answering a
	// request for data with prose — which is the failure the flag exists to prevent, and the
	// shape `yolo broker` already uses for its acting verbs. `--sealed` is a refusal verb, the
	// jail notch's apply is a launch (JR-D1), at a macOS guest (or host-yolo-account) this verb
	// is a pointer at launch, and a Linux guest is unbuilt: none of them has a document to emit,
	// and each would otherwise print a human report to something that asked for JSON.
	if outfmt.IsJSON(format) && (sealed || notch != config.ConfinementHost || hostAccount) {
		fmt.Fprintln(errw, "yolo apply: --format json only works for the dry run on the host. "+
			"Run `yolo apply --setup host-self --format json`, or `yolo host apply --format json`. "+
			"In a jail this verb is a launch, so it has no document to print.")
		return 2
	}
	// --timing TIMES THE HOST NOTCH'S APPLY (perf-logging.md D18), and only that, by the JSON
	// flag's reasoning above: at jail this verb is a launch and at a macOS guest a pointer at
	// one (the launch's own --timing is where that time goes), a Linux guest is unbuilt, and
	// --sealed refuses rather than applies. Refused by name rather than silently ignored.
	if timing && (sealed || notch != config.ConfinementHost || hostAccount) {
		fmt.Fprintln(errw, "yolo apply: --timing only times the apply on the host. "+
			"Run `yolo apply --setup host-self --timing`, or `yolo host apply --timing`. "+
			"To time a jail launch, run `yolo --timing -- <cmd>`.")
		return 2
	}
	if sealed {
		return applySealed(out, errw, color)
	}

	if revert && (notch != config.ConfinementHost || hostAccount) {
		// The verb consumes the HOST provenance record, which is the only notch that keeps
		// one (render.Target.ProvenanceDir: jail sidecars live in the workspace and are
		// removed by discarding the jail). Naming that beats silently reverting nothing.
		fmt.Fprintf(errw, "yolo apply: --revert only works on the host, where it removes what yolo wrote to "+
			"the config files in your real home. Pass `--setup host-self`, or run `yolo host apply --revert`.\n")
		return 2
	}

	switch notch {
	case config.ConfinementHost:
		if refuseIfForbidHost("yolo apply", errw) {
			return 1
		}
		if hostAccount {
			return applyAtMacosGuest(pr, setupName, selected)
		}
		// IN A JAIL, NOTHING, at this spelling too (hostapplyinjail.go): `--setup host-self`, its
		// --revert, and a config whose `confinement` is host all render into the home of whoever
		// runs them, which in a jail is the jail's own.
		if rc, refused := refuseHostApplyInJail("yolo apply", revert, errw); refused {
			return rc
		}
		if !outfmt.IsJSON(format) {
			printOpenClosureSummary(pr, workspaceRoot(), sealedConfigTarget())
		}
		finish := startHostApplyTiming(timing, errw)
		rc := applyAtHost(out, errw, color, assert && !dryRun, revert, stdin, format)
		finish(rc)
		return rc
	case config.ConfinementGuest:
		if paths.IsMacOS {
			printOpenClosureSummary(pr, workspaceRoot(), sealedConfigTarget())
			return applyAtMacosGuest(pr, setupName, selected)
		}
		// render.NotchUnbuilt is the sentence, not a literal: `run.Run` refuses a Linux guest
		// LAUNCH with the same words (OQ-DP3), and two spellings of one notch's status is
		// the drift docs/reference/declaration-parity.md exists to name. The verb is the
		// parameter; the next step is this verb's own.
		pr.Printf("[yellow]%s[/yellow]", render.NotchUnbuilt("apply"))
		// THE JAIL STEP DEPENDS ON WHAT A BARE LAUNCH SELECTS, not on whether `--setup` was
		// typed: where YOLO_SETUP or the user's `setup` names the Seatbelt setup, `yolo -- <cmd>`
		// refuses as this verb does, and the step is the change that moves it (or `--setup` for
		// one launch).
		jailSetup := setup.Default(platformGOOS()).Name
		jail := "the default setup, " + jailSetup + ", launches here with `yolo -- <cmd>` " +
			"(`yolo apply` alone points at that launch)"
		bare, berr := config.SelectSetup(config.SetupInputs{
			Verb:      config.SetupForLaunch,
			Getenv:    os.Getenv,
			GOOS:      platformGOOS(),
			InSession: os.Getenv("YOLO_VERSION") != "",
		})
		if berr == nil && setupNotch(bare.Setup) == config.ConfinementGuest {
			move := "`yolo config set setup " + jailSetup + " --user`"
			if bare.Source == setup.FromEnv {
				move = "unsetting " + setup.EnvVar
			}
			jail = bare.Setup.Name + " is selected by " + bare.From() + ", so `yolo -- <cmd>` refuses too: " +
				move + " makes it launch the default setup here, or `yolo --setup " + jailSetup +
				" -- <cmd>` launches it once"
		}
		pr.Printf("[dim]Instead: %s; `yolo host -- <cmd>` runs a command on the real machine "+
			"with no sandbox, and `yolo apply --setup host-self` renders your config into your "+
			"real home.[/dim]", jail)
		return 1
	default: // jail
		pr.Printf("[bold]apply[/bold] at confinement [cyan]jail[/cyan].")
		printOpenClosureSummary(pr, workspaceRoot(), sealedConfigTarget())
		if dryRun {
			// The observe posture: what the act would stage, and nothing launched.
			pr.Printf("[dim]--dry-run: nothing is launched. `yolo apply` runs the jail's readiness " +
				"act, the launch `yolo -- true` performs; this is the description it would " +
				"provision.[/dim]")
			pr.Printf("")
			return describeMain(nil, out, errw, color)
		}
		// THE JAIL NOTCH'S READINESS ACT IS THE LAUNCH, with no target (JR-D1,
		// docs/reference/program-readiness.md): the same path `yolo -- true` takes, never a
		// second provisioner, now that the launch installs every program a selected pack
		// declares (OQ-JR1). An attach is the one launch that provisions nothing, so it is said
		// before the launch rather than left to be inferred from its banner.
		pr.Printf("[dim]Running the jail's readiness act, the launch `yolo -- true` performs: it " +
			"builds the image (on a container runtime; macos-user has none), stages the selected " +
			"packs, renders their config and installs every program they declare (on a container " +
			"runtime; on macos-user each installs the first time it is run), then exits. A " +
			"jail already running for this workspace is attached to instead, and that installs " +
			"nothing: its readiness act ran when it started (`yolo stop`, then `yolo apply`, " +
			"runs it again).[/dim]")
		return applyJailLaunch(setupName)
	}
}

// applyJailLaunch is the launch `yolo apply` at the jail notch runs (JR-D1): run's own
// pipeline with `true` as its command, exactly `yolo -- true`. A package var so a test can
// assert the verb reaches it without starting a container.
//
// It carries the `--setup` the verb was given, because the verb has already decided the setup:
// the launch otherwise selects its own (run.resolveSetup), so `yolo apply --setup podman-self`
// under a config selecting another setup would provision that one instead. With no flag the
// launch selects exactly as `yolo -- true` does.
var applyJailLaunch = func(setupName string) int {
	argv := []string{"run"}
	if setupName != "" {
		argv = append(argv, "--setup", setupName)
	}
	return runRun(append(argv, "--", "true"))
}

// applyAtMacosGuest is `yolo apply` at the guest notch on macOS, where that notch is the
// macos-user backend (env-manager plan Phase 7.1, EMP-D1): a POINTER at the launch, because a
// macos-user launch is where that backend provisions — it builds the sandbox's nix profile,
// stages the selected packs and renders their config in the sandbox account's home, then runs
// the command. The jail notch's apply IS that launch (JR-D1, applyJailLaunch); this notch's
// stays a pointer, so rc 0: nothing failed.
//
// setupName is the `--setup` the verb was given ("" when the notch came from the config), so
// the launch it points at carries the same flag; a config at `confinement: "guest"` needs none.
func applyAtMacosGuest(pr richtext.Printer, setupName string, s setup.Setup) int {
	if s.Confinement == setup.ConfinementHost && s.RunAs == setup.RunAsYoloAccount {
		launch := "`yolo host --setup " + s.Name + " -- <cmd>`"
		pr.Printf("[bold]apply[/bold] for setup [cyan]%s[/cyan].", s.Name)
		pr.Printf("[dim]For %s on macOS, `yolo apply` provisions nothing itself: that work happens "+
			"when `yolo host` launches. %s runs <cmd> as the macos-user backend's sandbox account with "+
			"no Seatbelt, after building its nix profile, staging the selected packs and rendering "+
			"their config in that account's home. The programs those packs declare (agent CLIs "+
			"included) install from their launchers the first time each is run there, not at launch.[/dim]",
			s.Name, launch)
		return 0
	}
	launch := "`yolo -- <cmd>`"
	if setupName != "" {
		launch = "`yolo --setup " + setupName + " -- <cmd>`"
	}
	who := "as the macos-user backend's sandbox account"
	home := "that account's home"
	if s.RunAs == setup.RunAsSelf {
		who, home = "as you", "the sandbox's home"
	}
	pr.Printf("[bold]apply[/bold] at confinement [cyan]guest[/cyan].")
	pr.Printf("[dim]In a macOS sandbox account, `yolo apply` provisions nothing itself: "+
		"that work happens when the sandbox launches. %s runs <cmd> %s under Seatbelt, "+
		"after building its nix profile, staging the selected packs and rendering their "+
		"config in %s. The programs "+
		"those packs declare (agent CLIs included) install from their launchers the first "+
		"time each is run there, not at launch. `yolo describe` prints what yolo "+
		"sets up there.[/dim]", launch, who, home)
	return 0
}

// applyAtHost is `yolo apply`'s host notch: the declared ownership contract decides whether there
// is a host render at all (hostmanagementgate.go). Both spellings of the verb are one operation
// (OQ-7), so both ask — a key that stopped `yolo host apply` and not `yolo apply --setup host-self` would
// be a contract with a way around it — and both run the same stages (hostApplyRevert,
// hostApplyRefreshAndRender), spanned the same way.
func applyAtHost(out, errw io.Writer, color, write, revert bool, stdin io.Reader, format string) int {
	if revert {
		return hostApplyRevert(out, errw, color, write)
	}
	// [OQ-RO4]'s refusal FIRST, as `yolo host apply` makes it: an --assert has no document, so
	// it refuses the flag (exit 2, stdout empty) before the ownership gate below, which emits
	// the dry run's document when it refuses one.
	if jsonRefusedForPosture(format, write) {
		return refuseJSONForActingApply(errw)
	}
	if rc, refused := refuseHostManagement(out, errw, format); refused {
		return rc
	}
	if refuseInterruptedMigration(errw) {
		return 1
	}
	return hostApplyRefreshAndRender(out, errw, color, write, stdin, format, "")
}

// refuseInterruptedMigration refuses a host verb while a `yolo config migrate` is part way, and
// says so on errw. The host reads the user config alone, through readers that read an unreadable
// file as empty (config.UserScopeConfigOrEmpty), so mid-migration it would compose the host from
// no config at all without a word. The one step is to finish the migration (RC-D45).
func refuseInterruptedMigration(errw io.Writer) bool {
	journal := config.InterruptedMigration("")
	if journal == "" {
		return false
	}
	fmt.Fprintln(errw, "yolo: "+config.InterruptedMigrationRefusal(journal)+".")
	return true
}

// applyHost renders the configured packs' config surfaces into the invoking user's REAL
// home (env-manager plan Phase 4). Default posture is OBSERVE (dry-run): it prints what
// would change and writes nothing; --assert (write=true) actually renders. Pure RMW, no
// computed layer over the host's own inputs since OQ-HC1, user-scoped — the resolved OQ-2..4 model. (OQ-1's "no --revert" half was
// REVERSED on 2026-09-11 by docs/reference/config-ownership.md#revert, on
// grounds that ruling did not have: it named the missing memory as the blocker, and the
// provenance record is that memory. The verb is hostrevert.go; this render is untouched by
// it.) Non-config
// kinds are refused by name via the host FieldSet, and `program` resolves to the host's
// real dep state (present/missing + the remedy for the detected manager) without running
// an install — that stays confirm-gated behind env-manager plan Phase 4.3.
func applyHost(out, errw io.Writer, color bool, write bool, stdin io.Reader) int {
	// The verb takes the host agent floor stage; the launch gate's apply never does.
	return applyHostSurveyed(out, errw, color, write, stdin, &hostApplySurvey{floorStage: true})
}

// applyHostFormatted is applyHost plus the output-format family (report-tiers.md's machine
// consumers, self-documenting-cli.md item 7). Both spellings of the verb route through it,
// because `yolo host apply` and `yolo apply --setup host-self` are one operation and only differ in how
// they are typed (OQ-7) — a flag that worked at one of them would be a flag an agent has to
// guess about.
//
// THE POSTURE DECIDES, NOT THE VERB ([OQ-RO4]). The dry run's whole output is a state
// report, so it emits the document; --assert ACTS, so it refuses the flag rather than
// growing a second output mode — exit 2, and stdout stays empty because nothing has been
// written to it yet. The refusal is HERE, above the render, for the reason the format parse
// is above the probes: a refusal after the work is a refusal that cost something.
//
// The human report is DISCARDED, never reshaped (outfmt.Sink): the text form is the contract
// existing readers have, and the same single pass fills the survey the document is built
// from. stdin is nil in the JSON branch by construction — the observe posture prompts for
// nothing, and promptYesNo reads nil as NO, so a document can never be the thing that
// answered a question.
//
// act is the apply's act interrupt (PF-D57): the one its patched extensions' advances ran under,
// which the floor stage's patched forks' advances share; nil for none.
func applyHostFormatted(out, errw io.Writer, color bool, write bool, stdin io.Reader,
	format string, act *run.ActInterrupt) int {
	return applyHostFormattedDeferring(out, errw, color, write, stdin, format, "", act)
}

// applyHostFormattedDeferring is applyHostFormatted for an apply that runs no patched advance,
// deferred naming why and the act that does (hostApplySurvey.advanceDeferred); "" runs them.
func applyHostFormattedDeferring(out, errw io.Writer, color bool, write bool, stdin io.Reader,
	format, deferred string, act *run.ActInterrupt) int {
	if !outfmt.IsJSON(format) {
		return applyHostSurveyed(out, errw, color, write, stdin,
			&hostApplySurvey{floorStage: true, advanceDeferred: deferred, act: act})
	}
	if jsonRefusedForPosture(format, write) {
		return refuseJSONForActingApply(errw)
	}
	survey := &hostApplySurvey{floorStage: true, advanceDeferred: deferred, act: act}
	rc := applyHostSurveyed(outfmt.Sink(out, format), errw, false, false, nil, survey)
	return emitHostApplyDoc(out, errw, format, survey, rc)
}

// applyHostSurveyed is applyHost with the change-predicate ROLL-UP handed back to the caller
// (hostapplysurvey.go). It is the same operation and the same output; the survey is an extra
// return channel, not a mode.
//
// It exists so §4.3's launch gate can ask "would an --assert change anything in this home?"
// by running THIS pass in observe posture with the output discarded, rather than growing its
// own traversal of the four written kinds — which would be a second model of the apply, free
// to drift out of step with the apply it describes.
// jsonRefusedForPosture answers [OQ-RO4]'s question from ARGV ALONE — is this
// format+posture pair the one an acting apply refuses? — so a caller can ask it before
// running anything, rather than inferring it from an exit code afterwards.
//
// It exists because the refusal has to stop a COMMAND, not a render. Reached only through
// applyHostFormatted it stopped the render and left every later stage running: `yolo host
// apply --assert --shell-init --format json` exited 2 with an empty stdout and STILL
// appended the PATH line to the user's shell rc, silently — the confirmation line went
// through outfmt.Sink, which JSON mode discards. A refusal that edits a shell rc file is
// the write P3 forbids. That flag is removed now (hostapply.go, refuseShellInit), and the
// rule it taught stays: a refusal decided from argv ends the command.
func jsonRefusedForPosture(format string, write bool) bool {
	return outfmt.IsJSON(format) && write
}

// refuseJSONForActingApply prints the refusal and returns its exit code. ONE function, so
// the two callers that must both stop cannot come to say different things about why.
func refuseJSONForActingApply(errw io.Writer) int {
	fmt.Fprintln(errw, "yolo host apply: --format json only works for the dry run, and --assert writes files. "+
		"Drop --assert to see what an apply would do, as data.")
	return 2
}

func applyHostSurveyed(out, errw io.Writer, color bool, write bool, stdin io.Reader,
	survey *hostApplySurvey) int {
	defer hostApplySpan("host_apply.render.survey").End()
	pr := richtext.Printer{W: out, Color: color}
	// The roll-up is always collected, even when the caller wants none: the observe posture
	// ends with it, and a nil survey there would mean the dry run could not report the very
	// summary §10 step 1 asks for. See hostapplysurvey.go.
	if survey == nil {
		survey = &hostApplySurvey{}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(errw, "yolo host apply: cannot resolve your home: %v\n", err)
		return 1
	}
	// The survey carries the home from here on: the verdict's footer names it and so does
	// the machine document, and a fact resolved once and passed twice is a fact two readers
	// can come to disagree about.
	survey.noteHome(home)
	// A broken `local_clones` decides which copy of a patch branch every patched pack builds, so apply refuses it
	// before it writes or builds anything, as every launch does (PF-D100).
	if refuseLocalClones(errw, "yolo host apply") {
		return 1
	}
	// LoadPackEntries rather than LoadPacks: a malformed `packs` entry is a pack the config asks
	// for and this run cannot resolve, which the selection below reports and --assert refuses
	// (NC-D5). Dropped in silence, a list of only malformed entries read as an empty `packs`, and
	// the branch below retired every pack's output from the home.
	entries, entryProblems, err := config.LoadPackEntries()
	if err != nil {
		fmt.Fprintf(errw, "yolo host apply: %v\n", err)
		return 1
	}
	// WithoutSelectedByDefault: the shipped default pack (cgroup-delegate, PD-13) is selected with no
	// line and contributes nothing the host notch renders, so a `packs` that names nothing still
	// takes this branch and its "No packs configured" verdict.
	if len(config.WithoutSelectedByDefault(entries)) == 0 && len(entryProblems) == 0 {
		// "Nothing to apply" is not "nothing to clean up" — emptying `packs` is the MOST complete
		// drop there is, and returning here left every pack's delivered output in the home with
		// nothing that would ever ask about it again. So the retire pass still runs, against an empty
		// configured set. Nothing else does: with no pack to render there is no surface, no briefing,
		// and no candidate whose destination to visit, which is why this is a narrow second call
		// rather than a fall-through into the loop below. A HEADER for the retire passes below, not
		// the result — the result is the verdict this branch now ends with (report-tiers.md's verdict
		// block). It says what is about to happen rather than repeating the verdict's own sentence
		// two lines ahead of it.
		pr.Printf("[dim]No packs configured — nothing to apply, so this run only retires " +
			"what dropped packs left behind.[/dim]")
		// HERE TOO, and for the reason this whole branch exists: `packages:` is a config key,
		// not a pack kind, so an empty `packs` says nothing about it. Reporting it only in the
		// branch below would leave the one config that declares packages and no pack — which
		// `describe` reports in full — as the one config this command is silent about.
		reportHostPackages(pr, errw, home)
		// host_files and mise_tools HERE TOO, for `packages:`' reason: they are config keys, not
		// pack kinds, and a jail with no pack still renders them (OQ-NC8). The inert ones are
		// named by the same notch printer the main branch uses; the rest render below.
		userCfg := config.UserScopeConfigOrEmpty()
		userFiles := readHostUserFiles(userCfg)
		// And every other config key the host leaves undone, from the census (OQ-DP5): a jail
		// with no pack still honors `mounts` or `mise_tools`, so at the host they are named here.
		// So is an inline loophole, a config entry rather than a pack's: with no pack selected
		// every `loopholes.<name>` entry with a command is one, and a jail still runs it.
		printNotchFacts(pr, notchFacts{InertConfig: userFiles.inertNames(),
			InertLoopholes: inertInlineLoopholes(userCfg, nil),
			InertKeys:      inertConfigKeys(userCfg, render.HostFields())})
		// The BRANCH, recorded: "no packs are configured" and "every configured pack changed
		// nothing" are different results with different next actions, and both reach the
		// survey as an empty changed set. Nothing can derive it downstream, so it is stated
		// here, where it is known.
		survey.noteZeroPacks()
		// The overlay-key half runs here too, and for the same reason: with `packs` empty every
		// key any pack ever contributed is an orphan, so the most complete drop there is must
		// not be the one case that cleans up nothing. No live overlays exist to cross-check
		// against, which a nil OverlaySet expresses exactly (For returns nil).
		empty := map[string]bool{}
		stamp := time.Now().UTC().Format("20060102-150405")
		// The BRIEFING and SKILLS halves too, now that both destinations are whole yolo-owned
		// content rather than something inside the user's. With no pack contributing anywhere,
		// every composed destination is an orphan — generated content with nobody left to
		// regenerate it — which is precisely what the retire passes archive. A nil active set
		// would be refused, so the honest empty map is passed; the pack set is trivially
		// COMPLETE, since an empty config names nothing that could have failed to resolve.
		// nil reload: with no pack configured there is nothing for a migration to compose back,
		// so re-resolving would find the same empty set.
		//
		// Each stage's failure is noted for the verdict, as below the branch: an empty `packs`
		// whose retire failed exited 1 under "No packs configured — nothing to apply, and nothing
		// left to retire."
		userFilesSp := hostApplySpan("host_apply.render.user_files")
		rc := applyHostUserFiles(pr, survey, userFiles, home, write)
		userFilesSp.End()
		briefingsSp := hostApplySpan("host_apply.render.briefings")
		if brc := applyHostBriefings(pr, out, stdin, nil, embeddedPacksForPrune(), empty, true,
			home, stamp, write, nil, nil, survey); brc != 0 {
			rc = brc
			survey.noteStageFailure(stageBriefing)
		}
		briefingsSp.End()
		// nil lsp_servers: with no pack there is no skills destination to deliver Claude's LSP
		// plugin into, so every plugin a previous apply wrote is retired with the rest.
		skillsSp := hostApplySpan("host_apply.render.skills")
		if src := applyHostSkills(pr, out, stdin, nil, embeddedPacksForPrune(), empty, empty, true,
			home, stamp, write, nil, nil, userCfg, nil, survey); src != 0 {
			rc = src
			survey.noteStageFailure(stageSkills)
		}
		skillsSp.End()
		retireSp := hostApplySpan("host_apply.render.retire")
		if prc := pruneDroppedPackOutput(pr, out, stdin, embeddedPacksForPrune(), empty,
			home, stamp, write,
			planOverlayKeyRetirement(pr, packload.Embedded(), empty, nil, home), survey); prc != 0 {
			rc = prc
			survey.noteStageFailure(stageRetire)
		}
		retireSp.End()
		// Wrappers too, and for this branch's own stated reason: with no pack configured
		// there is no program left to wrap, so every wrapper on the user's PATH is an
		// orphan pointing at something nothing will reinstall. Leaving them behind is
		// exactly the "delivered output nobody will ever ask about again" this branch
		// exists to prevent — and these are EXECUTABLES, at the front of a PATH.
		sp := hostApplySpan("host_apply.wrappers")
		if wrc := applyHostWrappers(pr, errw, home, nil, write, survey); wrc != 0 {
			rc = wrc
			survey.noteStageFailure(stageWrappers)
		}
		sp.End()
		// The FLOOR too, for the same reason: with no pack configured, every agent yolo keeps in
		// its host prefix is one no selected pack delivers, and this is the act that removes it.
		if survey.floorStage {
			sp := hostApplySpan("host_apply.floor")
			if frc := applyHostFloor(pr, out, nil, write, true, survey); frc != 0 {
				rc = frc
			}
			sp.End()
		}
		// THE TIER-3 GROUPS, HERE TOO. This branch can retire content, and the remedy contract's rule
		// is that no default view omits a loss — a branch that cannot currently produce one must
		// still be a caller, or the first loss it learns to produce is silent.
		printRemedyGroups(pr, hostApplyRemedyGroups(survey, home, write))
		printUnpublishedDepMisses(pr, survey)
		// THE VERDICT, HERE TOO. This branch returns before the tail below, so an empty
		// `packs` ended with no count, no verdict and no "nothing written" line at all
		// (verified 2026-09-11) — the one posture in which the reader has
		// least context got the least output.
		printHostApplyVerdict(pr, survey, write)
		return rc
	}

	// One archive generation per apply, so everything this run retires groups under one
	// directory and the user can undo a whole apply rather than hunting per-file.
	stamp := time.Now().UTC().Format("20060102-150405")

	// THE HEADER SAYS IT IN PLAIN WORDS (the verdict block, the report vocabulary). It used to
	// read `host apply  home <path>  posture observe (dry-run)` — `posture` is a word the reader
	// has never met, and `observe (dry-run)` is the two-word spelling the report vocabulary rules
	// against: `observe` is the posture's name at the CALL SITE and in the design, and exactly one
	// word reaches the user. The home path stays — it is the fact an in-jail reader needs, because
	// this command renders into *this* jail's home when run from inside one.
	posture := fmt.Sprintf("dry run into %s; nothing is written", home)
	if write {
		posture = fmt.Sprintf("applying into %s", home)
	}
	pr.Printf("[bold]host apply[/bold] — %s", posture)
	// The `packages:` key, said the way `describe` says it. Second line of the run because it
	// is a fact about the NOTCH and the CONFIG rather than about any destination below — the
	// one thing in this report that does not depend on which packs are selected — and because
	// every refusal further down returns before the render loop, where a reader who asked
	// "where do my tools come from here?" would never reach it. Inert, it is folded into the
	// one tier-1 line below instead (reportHostPackages).
	inertPackages := reportHostPackages(pr, errw, home)
	// host_files, from user scope (OQ-NC8, applyhostuserfiles.go): the source-less entries
	// render below, the rest are named in the notch line.
	userCfg := config.UserScopeConfigOrEmpty()
	userFiles := readHostUserFiles(userCfg)

	hostFields := render.HostFields()
	rc := 0
	// active names the packs this apply is asserting; every other pack yolo SHIPS is a
	// prune candidate. Collected as we go and consumed after the loop (see the prune call),
	// because "which briefing destinations are orphaned?" is only answerable once the whole
	// active set is known — a pack dropped from config never appears in `entries` at all.
	active := map[string]bool{}
	// configured is every pack the config NAMES, resolvable or not. The retire pass below
	// keys on this rather than on `active`, because a pack that does not resolve this run
	// would otherwise look dropped.
	configured := map[string]bool{}
	// resolvedAll is whether `active` and `configured` agree — i.e. whether the pack set is
	// COMPLETE this run. The briefing retire needs it for the same reason the skills one keys on
	// `configured`: since §6a a briefing destination is a whole yolo-owned file, so archiving it
	// on a bad guess costs the user a trip to the state dir rather than self-healing on the next
	// reachable launch (which is what a delimited block did).
	//
	// ONLY THE DRY RUN CAN REACH THE RETIRE PASSES WITH IT FALSE any more: an --assert over an
	// incomplete set is refused below, before anything is written. The guards stay, because the
	// dry run still walks those passes (and must not report as orphaned what an unresolved pack
	// owns), and because a guard that is only unreachable by an ordering is one reorder from live.
	resolvedAll := true
	var loaded []*packload.Pack
	var unresolved []unresolvedPack
	// Resolve the packs FIRST, before rendering any of them, because config-overlay is
	// cross-pack: an overlay in pack B targets a surface pack A owns, so the per-pack loop
	// below cannot discover it. Two passes over `entries` is the price of the one thing the
	// kind exists to do (docs/reference/pack-system.md §6).
	//
	// THE LAUNCH'S SELECTION (selectHostPacks, notch-convergence item 6): each entry through
	// resolveConfiguredPack → config.ResolvePack (embedded from the binary, local from its path,
	// git from the pack store with no network HERE), then every pack the selection closure joins,
	// as a jail launch stages it. The fetch already happened at the command's entry
	// (refreshHostPacks, before applyHostFormatted), not in this render, which the launch gate's
	// observe pass also runs inside a one-second budget.
	resolveSp := hostApplySpan("host_apply.render.resolve")
	defer resolveSp.End()
	sel := selectHostPacksFrom(entries, entryProblems, resolveConfiguredPack, config.UserScopeSelection())
	for _, e := range entries {
		configured[e.Name] = true
	}
	for _, p := range sel.added {
		configured[p.Name] = true
	}
	for _, p := range sel.packs {
		active[p.Name] = true
	}
	loaded = sel.packs
	for _, cause := range sel.causes {
		pr.Printf("[dim]  pack       joined — %s[/dim]", cause)
	}
	for _, u := range sel.problems() {
		// LOUD, and not a skip. It used to be a dim "— skipped" line, and the rest of the set
		// was applied without the pack: a half state in a real home, reported as a footnote.
		pr.Printf("  [bold red]pack       cannot be resolved[/bold red] — %s: %s", u.Name, u.Reason)
		unresolved = append(unresolved, u)
		survey.noteUnresolved(u)
		resolvedAll = false
	}
	// A CONTRIBUTION THIS YOLO CANNOT READ is the same hole one level down
	// (docs/reference/patched-forks.md PF-D70). The pack resolves, and a launch runs it without the
	// contribution, saying so (PF-D68); but an --assert rendered around it would retire from the
	// real home whatever an earlier render of that contribution wrote, which is the half state
	// the ruling above refuses. So it joins the incomplete set: named here, refused at --assert,
	// and the launch gate renders nothing and launches on the last apply.
	for _, u := range sel.skewed() {
		for _, note := range u.Skipped {
			pr.Printf("  [bold red]pack       cannot be read whole[/bold red] — %s: %s", u.Name, note)
		}
		unresolved = append(unresolved, u)
		survey.noteUnresolved(u)
		resolvedAll = false
	}
	// NO HALF STATES (maintainer ruling). An --assert renders the WHOLE configured set or
	// nothing: one pack missing from the render means its skills, prose and config keys are
	// absent from a home whose other packs were applied around the hole — and the retire passes
	// cannot tell that hole from a pack the user dropped. So the refusal is here, after
	// resolution and before the first write, like the collision refusals below.
	//
	// The dry run is NOT stopped. It is information (OQ-RO5): it walks the resolvable part, lists
	// the unresolvable packs as a tier-3 blocker group, and ends in a verdict saying an --assert
	// would refuse.
	if write && len(unresolved) > 0 {
		printRemedyGroups(pr, unresolvedPackGroups(unresolved))
		pr.Printf("[bold red]host apply: refused — %d configured %s could not be resolved or "+
			"read whole, and an incomplete pack set is never applied. Nothing was written.[/bold red]",
			len(unresolved), plural(len(unresolved), "pack", "packs"))
		return 1
	}
	skillResults := packload.ResolveSelectedSkillPayloads(loaded, packsrc.LaunchStore(paths.PacksDir()),
		packsrc.SkillResolveOptions{LockPath: packsrc.SkillsLockPath(paths.UserConfigPath())}, write)
	hostskills.PrintSourcedSkillApply(pr, loaded, reportVerbose())
	for _, result := range skillResults {
		if result.Warning != "" {
			pr.Printf("  [yellow]skills: %s[/yellow]", richtext.Escape(result.Warning))
		}
		if result.State != packsrc.SkillReady {
			pr.Printf("  skills: %s", richtext.Escape(result.Diagnostic(packload.SkillPayloadRowLabels(loaded, result))))
			if write {
				pr.Printf("host apply: refused before destination writes — correct the sourced skills row or pin a usable full commit")
				return 1
			}
		}
	}
	// reloadPacks re-runs exactly the resolution above. The briefing migration CREATES the local
	// pack (it moves the user's prose into ~/.config/yolo-jail/local/briefing/local.md), and the
	// local pack is included by CONVENTION — implicitly, on the strength of that directory
	// existing. So the set resolved before the migration does not contain it, and without a
	// re-resolve the migrated prose would only reach the destinations on the NEXT apply: the same
	// apply that promised "your instructions still reach your agents" would have removed them
	// for one run. The move of an older local pack's root AGENTS.md into that file needs it too:
	// until the move, that prose is in a file no reader reads.
	// Found by asserting idempotency, not by reading the flow.
	reloadPacks := func() []*packload.Pack {
		fresh := selectConfiguredHostPacks()
		if len(fresh.problems()) > 0 {
			// ALL OR NOTHING here too: a set that resolved a moment ago and now does not is
			// not one to compose a destination from, so keep the already-resolved set.
			return nil
		}
		packload.BindSelectedSkillPayloads(fresh.packs, skillResults)
		out, _ := packload.ResolveDestinations(fresh.packs)
		return out
	}
	// ZERO CEREMONY, AT BOTH NOTCHES (finding F1). A pack with no pack.json — the layout
	// `yolo pack --help` and the migration guide promote as THE starting point — declares no
	// destination, so a render that iterates declarations found nothing to do and said nothing
	// about it: `✓ pack ok` at lint, zero files in a real home, no warning. The jail never had
	// that gap, because it infers a destination from the pack SET (every agent pack's `skills`
	// contribution names the dir its agent reads); this is that same inference, so the two
	// notches now agree about where a silent pack's content goes.
	//
	// Applied HERE — after resolution, before anything reads a declaration — because the whole
	// point is that nothing downstream needs a zero-ceremony branch: `loaded` from this line on
	// holds packs that declare their destinations, whether their author wrote them or the set
	// did. `active`/`configured` are keyed on NAME, which the resolution preserves, so the
	// prune passes are unaffected.
	// An `agents` selector naming an agent this pack set does not HAVE is SKIPPED, never
	// refused (FS-D6, docs/reference/pack-system.md#FS-D6): yolo cannot tell a
	// misspelling from an agent whose pack the user did not select. Each skip is disclosed here,
	// in the launch's words (run's discloseAudienceSkips), at every verbosity: content that is
	// not delivered is a tier-3 fact. Its sibling case — a good name whose owner declares no
	// destination of that kind — is R1 and stays reportInferredDestinations' `no effect` line,
	// which `vocab` keeps from repeating a skip with the wrong remedy.
	for _, s := range packload.AgentAudienceSkips(loaded, packload.Embedded()) {
		next := ""
		if n := s.NextStep(); n != "" {
			next = " [dim](" + richtext.Escape(n) + ")[/dim]"
		}
		pr.Printf("  [yellow]%-10s skipped[/yellow] — %s%s", string(s.Kind),
			richtext.Escape(s.Line()), next)
	}
	slotDiag := packload.CheckSlotTargets(loaded)
	for _, m := range slotDiag.MissingSlots {
		pr.Printf("  [yellow]%-10s no effect[/yellow] — %s", string(m.Kind),
			richtext.Escape(m.Line()))
	}
	// A path-addressed `files` destination inside a folder a known, unselected pack keeps its
	// state in (FS-D8, docs/reference/pack-system.md#FS-D8): written all the same — at the
	// host it is where an unmanaged agent reads — with the agent-addressed spelling as the advice.
	for _, f := range packload.ForeignParentDeliveries(loaded, packload.Embedded()) {
		pr.Printf("  [yellow]%-10s warning[/yellow] — %s [dim](%s)[/dim]", string(packdecl.KindFiles),
			richtext.Escape(f.Line()), richtext.Escape(f.NextStep()))
	}
	vocab := packload.AgentVocabulary(loaded)
	loaded, destinations := packload.ResolveDestinations(loaded)
	survey.noteLoaded(loaded)
	// THE HOST'S DELIVERY CENSUS, once, over the resolved set: per pack, the kinds of its own
	// contributions some host verb delivers, by the notch line's own per-contribution outcome
	// (hostDelivery). A briefing's `describes` is gated on it (BB-D69), so the destinations
	// report below, the notch line and the briefing composer read one answer. The doorways are
	// the ones `yolo host --` can open for these packs (run.HostDoorwayLoopholes: PlanHostDoorways'
	// composition and admission check, read with every selected loophole switched on and no
	// selection filter, as its header says), so a credential loophole is named as delivered at
	// launch by the check the launch decides with. Discovering them says the loader's warnings on
	// stderr, here, above the notch line whose loophole outcome they explain.
	doorways := run.HostDoorwayLoopholes(userCfg, loaded)
	delivery := hostDelivery(loaded, hostFields, doorways)
	for _, d := range destinations {
		if drc, refused := reportInferredDestinations(pr, d, delivery, vocab); drc != 0 {
			rc = drc
			// Named in the verdict by the kinds its `<kind> refused` lines lead with.
			survey.noteStageFailureAs(stageDestinations, refused...)
		}
	}
	// REFUSE a doubly-declared config surface before writing anything into a real home
	// (docs/reference/pack-system.md Option 1 / R1). This is also R4: the double
	// `rendered` line was one line per DECLARING pack for one file — the collision made
	// visible while nothing called it one. Refusing the apply is what removes the second
	// line, rather than deduping the output and leaving the ambiguity in place.
	//
	// Before the render loop, not inside it: which pack's `mode`/`path` won is a property of
	// the whole set, so a per-pack check would let the first pack write with a definition the
	// second was about to replace.
	if cols := packload.ConfigSurfaceCollisions(loaded); len(cols) > 0 {
		for _, c := range cols {
			pr.Printf("  [red]config     refused[/red] — config file %s claimed by %s: %s",
				c.Target, strings.Join(c.Packs, ", "), c.Reason)
		}
		pr.Printf("[bold red]host apply: refused — %d config file(s) claimed by more than one "+
			"pack. Nothing was written.[/bold red]", len(cols))
		return 1
	}
	// And a host_files destination a selected pack composes: the jail's two-writers refusal
	// (OQ-LM6), now that the entry renders here too (OQ-NC8), in the same position and for the
	// same reason — whichever wrote last would win, in a real home.
	if cols := hostUserFileCollisions(userFiles, loaded); len(cols) > 0 {
		for _, c := range cols {
			pr.Printf("  [red]host_files refused[/red] — %s", c)
		}
		pr.Printf("[bold red]host apply: refused — %d host_files %s a config file a selected pack "+
			"also writes. Nothing was written.[/bold red]", len(cols),
			plural(len(cols), "entry names", "entries name"))
		return 1
	}
	// And REFUSE an agent NAME claimed by two packs, for the same reason and in the same
	// position (docs/reference/agent-briefings.md#oq-ba6, #oq-ba7). It matters most at THIS notch: the render
	// below routes an addressed contribution to "where <name> reads", so with two owners the
	// prose lands wherever the resolution loop saw first — in a real home, with nothing said.
	// And one program NAME with a recipe in two selected packs (PS-D18), for the same reason:
	// the user chose the provider by choosing the pack, and yolo does not pick for them.
	if cols := packload.ProgramProviderCollisions(loaded); len(cols) > 0 {
		for _, c := range cols {
			pr.Printf("  [red]program    refused[/red] — %s provided by %s: %s",
				c.Target, strings.Join(c.Packs, ", "), c.Reason)
		}
		pr.Printf("[bold red]host apply: refused — %d program(s) with more than one "+
			"provider. Nothing was written.[/bold red]", len(cols))
		return 1
	}
	if cols := packload.AgentNameCollisions(loaded); len(cols) > 0 {
		for _, c := range cols {
			pr.Printf("  [red]agent      refused[/red] — name %s claimed by %s: %s",
				c.Target, strings.Join(c.Packs, ", "), c.Reason)
		}
		pr.Printf("[bold red]host apply: refused — %d agent name(s) with more than one "+
			"owning pack. Nothing was written.[/bold red]", len(cols))
		return 1
	}
	if len(slotDiag.AcceptsMismatches) > 0 {
		for _, m := range slotDiag.AcceptsMismatches {
			pr.Printf("  [red]%-10s refused[/red] — %s", string(m.Kind),
				richtext.Escape(m.Message()))
		}
		pr.Printf("[bold red]host apply: refused — %d incompatible slot target(s). Nothing was "+
			"written.[/bold red]", len(slotDiag.AcceptsMismatches))
		return 1
	}
	// Two entries given one namespace or one landing (docs/reference/pack-system.md#pack-name-clashes); a skill
	// name two packs deliver alike is refused by the skills step (reportSkillCollisions).
	if cols := packload.NameCollisions(loaded); len(cols) > 0 {
		for _, c := range cols {
			pr.Printf("  [red]packs      refused[/red] — %s", c)
		}
		pr.Printf("[bold red]host apply: refused — %d pack name collision(s). Nothing was "+
			"written.[/bold red]", len(cols))
		return 1
	}
	// A converted config whose entries now get a default namespace: say which skills it renames.
	for _, w := range packload.DefaultNamespaceRenames(loaded,
		packload.ConvertedConfigIn(filepath.Dir(paths.UserConfigPath()))) {
		pr.Printf("  [yellow]packs      renamed[/yellow] — %s", richtext.Escape(w))
	}
	// The §4.2 autonomy policy comes from THIS apply's render target, not from the `false`
	// that used to sit here (C3, plan §6c step 1). It resolves to OFF — the guarded posture
	// — so the owner set matches the surfaces RenderHostPack will actually produce, which is
	// the property this call needs; but it now reads that from the same render.Host target
	// the render itself keys on, so the two cannot disagree about the notch. The literal
	// could only agree by inspection. The profile table is the host notch's own (see
	// overlayGateProfiles): a `profile`-gated overlay renders here only while its name is
	// active at the surface's agent.
	// AN UNMODIFIED EXTENSION THE HOST HAS NO TREE FOR takes its fallback here, in its own pack's
	// lists, before they fold (hostTreeFallbacks, XB-D7): its tree arm below says why there is none.
	// A SKIPPED one (YOLO_SKIP_EXTENSIONS) has its entries left out there too, and its arm says so.
	listPacks, _ := hostTreeFallbacks(loaded)
	if line := hostSkipUnmatchedLine(loaded); line != "" {
		pr.Printf("  [yellow]%s[/yellow]", richtext.Escape(line))
	}
	overlays := packoverlay.Collect(listPacks, render.Host(home, nil, hostOwnership()).Profile().AgentAutonomy,
		overlayGateProfiles(render.KindHost, loaded))
	for _, prob := range overlays.Problems {
		kind := collectProblemKind(prob)
		pr.Printf("  [red]%s refused[/red] — %s", kind, prob)
		rc = 1
		// Named in the verdict by the kind this line leads with.
		survey.noteStageFailureAs(stageOverlays, kind)
	}
	// A writing apply stops on a config-overlay leaf collision (OQ-CO) before anything is written,
	// and before the dependency gate and the loss confirmation, which both ask the user something
	// a refused run must not ask. The colliding overlays would still land, in pack order, so the
	// stop is the only thing standing between the user and a silent winner. A dry run keeps going:
	// its output is the finding, and the lines above already name each collision.
	if write && len(overlays.Collisions) > 0 {
		pr.Printf("[bold red]host apply: refused — %s. Nothing was written.[/bold red]",
			plural(len(overlays.Collisions), "a config-overlay collision", "config-overlay collisions"))
		return 1
	}
	for _, orphan := range overlays.Orphans {
		// R2: inert, and named. Not an error — a pack the user did not select is not a
		// mistake — but never silent either, which is the whole no-silent-skip invariant
		// this command's census test enforces. Led by the kind the author WROTE: an
		// ownerless config-list is inert by the same rule, and a line calling it a
		// config-overlay would send its author looking for a declaration they never made.
		pr.Printf("  [yellow]%s  %s[/yellow] [dim](pack %s)[/dim]",
			orphan.KindName(), orphan.Reason(), orphan.Pack)
	}

	// THE HOST'S DERIVE INPUTS, composed ONCE for this invocation (HC-D11) and handed to every
	// render below — the loss pre-flight's observe pass and the render loop — so the prompt and
	// the write derive from one composition (OQ-HC1: the host runs the jail's derives over
	// inputs composed at user scope, docs/reference/host-agent-environment.md). A composition
	// that fails refuses the apply before anything is written, in both postures (HC-D7): it is
	// an input every derived surface shares.
	inputs, cerr := composeHostInputs(config.UserScopeConfigOrEmpty(), loaded, home)
	resolveSp.End()
	if cerr != nil {
		pr.Printf("[bold red]host apply: refused — %v. Nothing was written.[/bold red]", cerr)
		survey.noteStageFailure(stageInputs)
		return 1
	}
	// What the composition left out, each once, so a config key the host does not honor is
	// never silent (a preset, an entry naming a jail-only path, a selection the host refuses).
	for _, line := range sortedOmitted(inputs.omitted) {
		pr.Printf("  [yellow]input      %s[/yellow]", line)
	}
	detail(pr, "  [dim]input      %s[/dim]", inputs.summary())

	// THE DEPENDENCY PRE-FLIGHT (report-tiers.md's dependency rule, point 1). Every configured
	// pack's declared binaries, probed once, BEFORE anything is written — including before
	// the one-way door below, which is the other thing that can stop this run.
	//
	// It used to be one `resolveHostDeps(p)` inside the render loop. That position is fine
	// while the answer is only a line, and wrong the moment it can stop the run: detail on demand
	// makes a declined install fatal, and a fatal from inside the loop would leave the packs
	// already visited written and the rest not. "We cannot continue" has to also mean
	// "nothing was written", and only a pre-flight delivers both.
	//
	// It is also the ONE COLLECTOR: it records what it learned in the survey as it goes, so
	// the gate below, the verdict's counts and the per-contribution lines are three renderings
	// of one answer rather than three walks that could disagree about which binary is missing.
	depsSp := hostApplySpan("host_apply.render.deps")
	deps := probeHostDeps(loaded, hostFields, survey)

	// THE DEPENDENCY GATE (the dependency rule), and it comes FIRST — before the one-way door, and
	// before anything is written.
	//
	// Before the loss confirmation because a decline here is fatal: asking the user to approve
	// losing their MCP entries and then refusing the run over a missing binary would spend a
	// `y` on a run that was never going to complete. The gate that can stop the run asks first.
	//
	// --assert only. The dry run reports the same blockers through the tier-3 groups below,
	// names them in its verdict, exits 0 and never prompts (OQ-RO5): its output IS the finding.
	if write && !survey.LaunchGate() {
		if grc := gateHostDeps(pr, out, stdin, deps, survey); grc != 0 {
			depsSp.End()
			return grc
		}
	}
	depsSp.End()

	// THE ONE-WAY DOOR. Before writing anything, ask an observe pass what an --assert would
	// destroy, and if the answer is "a value yolo has never asserted in this home", require a
	// confirmation. Maintainer ruling (2026-08-02): "let's just warn during the first apply
	// that things will be lost and wait for confirm" — warn-and-confirm, not warn-and-refuse.
	// See confirmHostLosses for the three properties that make it not-noise.
	if write {
		lossSp := hostApplySpan("host_apply.render.confirm_losses")
		confirmed, keep := confirmHostLosses(pr, out, stdin, loaded, home, overlays,
			inputs.inputs)
		lossSp.End()
		if !confirmed {
			pr.Printf("[bold red]host apply: not confirmed — nothing was written.[/bold red]")
			// ONE remedy string, read here and at the two other places this sentence used to
			// be written out (the per-surface loss line and confirmHostLosses' own trailer).
			// The three had drifted — see hostapplyremedy.go. Built from the losses the prompt
			// listed, so both lines name the same surfaces and keys.
			pr.Printf("[dim]Re-run and answer `y`, or keep them: %s.[/dim]", keep)
			return 1
		}
	}

	// THE TIER-1 FACTS, ONCE FOR THE WHOLE RUN (report-tiers.md's tiers). Which kinds
	// this notch does nothing with, and which autonomy posture it renders, are properties of
	// the NOTCH: the same sentences in every home on every machine. They used to print per
	// CONTRIBUTION — nineteen ~40-word refusal paragraphs naming seven kinds, plus five
	// identical autonomy lines — and the census invariant they serve is satisfied by NAMING
	// (P5: "appearing once is appearing"), not by repetition. See hostapplynotch.go.
	//
	// Before the loop, so "folded into the config files below" is a true word about what
	// comes next, and so a reader meets the notch before they meet this home.
	//
	// Over the doorways and the delivery census taken after resolution, above.
	notch := surveyNotchFacts(loaded, hostFields, overlays, doorways, delivery)
	notch.InertPackages = inertPackages
	notch.InertConfig = userFiles.inertNames()
	// The user's own inline loopholes, per entry: the `loopholes` key is honored here, so the
	// key census below cannot name one, and a jail runs it while no host verb does.
	notch.InertLoopholes = inertInlineLoopholes(userCfg, loaded)
	// THE CONFIG-KEY CENSUS (docs/reference/declaration-parity.md OQ-DP5's second half, DP-B31):
	// every key the user scope declares that the host's FieldSet says this notch leaves undone
	// is named on the same line as the kinds, from the same FieldSet the kinds are read off.
	notch.InertKeys = inertConfigKeys(userCfg, hostFields)
	survey.noteNotch(notch)
	printNotchFacts(pr, notch)

	// Compose skills pack-wide before derived config reads native placement. A
	// declaration or would-copy result alone cannot create a sign-in point.
	candidates := append(loaded, embeddedPacksForPrune()...)
	// Skills FIRST, deliberately. Both migrations create the local pack and both re-resolve after
	// a confirmed one, so either order converges — but a user answering two prompts should be
	// asked about the bigger move first, and moving a directory of skills is bigger than moving
	// one file's prose.
	// The lsp_servers table the composition above carries (jail-only paths already left out and
	// named), for Claude's yolo-lsp plugin — written beside the composed skills (applyHostLSPPlugin).
	skillsSp := hostApplySpan("host_apply.render.skills")
	if src := applyHostSkills(pr, out, stdin, loaded, candidates, active, configured, resolvedAll,
		home, stamp, write, reloadPacks, inputs.lsp, userCfg, delivery, survey); src != 0 {
		rc = src
		survey.noteStageFailure(stageSkills)
	}
	refreshHostMCPSignIn(inputs.inputs, userCfg, loaded, home)
	skillsSp.End()

	packsSp := hostApplySpan("host_apply.render.packs")
	filesManifest := newHostFilesManifest(hostSkillsManifestPath())
	var filesDur, configsDur time.Duration
	for _, p := range loaded {
		// Account for EVERY kind the pack declares. Three outcomes, and the invariant is that
		// there is no fourth: named once above — as a kind `yolo host --` delivers at launch, or
		// as one this notch does not apply (whether the FieldSet refuses it or honors it with no
		// renderer behind it) — rendered below, or — for the two dep kinds — probed here. A kind that produced no line at all was the
		// G1 bug: `skills`/`briefing` were honored by the FieldSet but rendered by nothing, so
		// they vanished silently, which is strictly worse than a loud refusal.
		packDeps := deps.of(p) // probed in the pre-flight above, consulted here
		for _, c := range p.Decl.Contributions() {
			// The dep kinds are the one class whose answer is a property of THIS HOST rather
			// than of the notch, so they are the one class still reported per contribution.
			// The SAME predicate the pre-flight counted with, so the set that reaches the
			// verdict and the set that reaches the report are one set (isProbedDep).
			if !isProbedDep(hostFields, c) || !hostProgramRequired(p.Name, c.IsNeed()) {
				continue
			}
			// program AND requires: resolved dep state, not a static "confirm-gated" line —
			// which kind asked, which bin, present or missing
			// (docs/reference/pack-system.md, program install_hints). A need (a `program` with no recipe)
			// shares this path because below the jail notch the two shapes ask the host the same question.
			//
			// The SURVEY is not fed here any more: the pre-flight above records every finding, because
			// the gate needs the merged answer before this loop runs at all. What is left here is the
			// line — and the line is DETAIL (detail on demand): the verdict counts every probed
			// dependency, a missing one is itemized by its tier-3 group with its remedy, and this
			// per-contribution rendering is the auditor's third copy.
			detail(pr, "%s", packDeps.depLine(c))
		}
		filesStart := time.Now()
		if frc := applyHostFilesWithManifest(pr, errw, p, loaded, home, stamp, write, survey, filesManifest); frc != 0 {
			rc = frc // attributed to p by applyHostFiles itself
		}
		filesDur += time.Since(filesStart)
		// THE DECLARED CONTRACT, read once per invocation and passed down: it is what selects
		// the mechanism each surface renders through (render.HostOwnership).
		cfgStart := time.Now()
		results, rerr := entrypoint.RenderHostPack(p, home, hostOwnership(), !write, overlays,
			inputs.inputs)
		if rerr != nil {
			configsDur += time.Since(cfgStart)
			// A tier-3 BLOCKER, and it has to reach the verdict: this pack's surfaces are
			// absent from every count below, so a verdict built from those counts alone
			// would claim a completed apply out of a traversal that lost a pack. Stated ONCE,
			// with its fix, by the failure group above the verdict (hostapplyfailures.go) —
			// never as a stderr line interleaved with the report and a verdict saying "see
			// stderr".
			survey.noteRenderFailure(p.Name, rerr.Error())
			rc = 1
			continue
		}
		if shortfalls := entrypoint.ReconcileHostPackResults(p, render.Host(home, nil, hostOwnership()), results); len(shortfalls) > 0 {
			msgs := make([]string, 0, len(shortfalls))
			for _, sf := range shortfalls {
				msgs = append(msgs, sf.String())
			}
			survey.noteRenderFailure(p.Name, "config file reconciliation shortfall: "+strings.Join(msgs, "; "))
			rc = 1
		}
		for _, r := range results {
			reportConfigResult(pr, survey, p.Name, r, home, write)
		}
		configsDur += time.Since(cfgStart)
	}
	if write {
		saveStart := time.Now()
		filesManifest.save(pr)
		filesDur += time.Since(saveStart)
	}
	hostApplyRecord("host_apply.render.files", filesDur)
	hostApplyRecord("host_apply.render.configs", configsDur)
	packsSp.End()
	// THE USER'S OWN host_files ENTRIES, after the packs' surfaces and through the same loop and
	// report (OQ-NC8): a config surface like theirs, owned by the user rather than a pack.
	userFilesSp := hostApplySpan("host_apply.render.user_files")
	if urc := applyHostUserFiles(pr, survey, userFiles, home, write); urc != 0 {
		rc = urc
	}
	userFilesSp.End()

	// Compose briefing after the pack-wide skill and config passes.
	briefingsSp := hostApplySpan("host_apply.render.briefings")
	if brc := applyHostBriefings(pr, out, stdin, loaded, candidates, active, resolvedAll,
		home, stamp, write, reloadPacks, delivery, survey); brc != 0 {
		rc = brc
		survey.noteStageFailure(stageBriefing)
	}
	briefingsSp.End()

	// Retire the SKILLS, FILES, and CONFIG-OVERLAY KEYS a dropped pack left in the home. After
	// the briefing prune, not folded into it: a briefing block's removal restores the file's own
	// bytes and is unconditional (ruling R4), while these are content and assertions IN files
	// the user owns and ride an explicit confirmation (R1 and R3's first sentence). Keeping them
	// separate is what preserves that asymmetry — one prompt, for the destructive half only, at
	// the end of the report it is about.
	//
	// The key half is PLANNED first and committed inside the prune, so both halves appear in one
	// prompt rather than each getting its own [y/N] for the same edit to `packs`. `configured`,
	// not `active`, for the same offline-remote reason the path half uses it.
	retireSp := hostApplySpan("host_apply.render.retire")
	keys := planOverlayKeyRetirement(pr, candidates, configured, overlays, home)
	if prc := pruneDroppedPackOutput(
		pr, out, stdin, candidates, configured, home, stamp, write, keys, survey); prc != 0 {
		rc = prc
		survey.noteStageFailure(stageRetire)
	}
	noteRetainedHostTreeVersions(pr, write)
	retireSp.End()
	// Launch wrappers, last: they are the only stage that writes OUTSIDE the composed
	// surfaces, and generating them after the surfaces means a wrapper never appears for
	// a pack whose own apply just failed. Silent unless opted in (§5.5).
	sp := hostApplySpan("host_apply.wrappers")
	if wrc := applyHostWrappers(pr, errw, home, loaded, write, survey); wrc != 0 {
		rc = wrc
		survey.noteStageFailure(stageWrappers)
	}
	sp.End()
	// THE HOST AGENT FLOOR (host-agent-environment.md): the same provisioning a launch does, for
	// every program the selection delivers, and the one place an entry no selected pack delivers
	// any more is removed. After the surfaces for the wrappers' reason: it writes outside them.
	if survey.floorStage {
		sp := hostApplySpan("host_apply.floor")
		if frc := applyHostFloor(pr, out, loaded, write, resolvedAll, survey); frc != 0 {
			rc = frc
		}
		sp.End()
	}

	// A destination refused under the broken-link rule was not written, so an --assert that met
	// one did not complete and says so in its exit code (OQ-RO5). The dry run stays 0: its
	// output is the finding.
	if write {
		for _, f := range survey.Failures() {
			if f.Link != nil {
				rc = 1
				break
			}
		}
	}

	// THE TIER-3 GROUPS (report-tiers.md's remedy contract): every loss and blocker this run
	// found, grouped by the FIX rather than by the emitter that noticed it, each group stating
	// its remedy once and every group represented in the verdict below. See
	// hostapplyremedy.go.
	//
	// After every stage that can produce one — the render loop, skills, briefings, the retire
	// passes — because a group is a property of the whole run: three surfaces dropping one
	// server is one fix, and nothing can say so until the third surface has been visited.
	printRemedyGroups(pr, hostApplyRemedyGroups(survey, home, write))
	// Beside them, the miss line of each program with no build for this host: not a group, but a
	// lookup of the launch PATH that found nothing (host-agent-environment.md HE-D17).
	printUnpublishedDepMisses(pr, survey)

	if !write {
		// THE DESTINATION ROLL-UP, and it is the point of the change predicate at this surface:
		// an observe pass over an already-applied home used to end in N identical `would render`
		// lines with nothing saying they were all no-ops (§10 step 1). It counts DESTINATIONS,
		// which is the launch gate's question and not the reader's (report-tiers.md, P6), so it
		// sits above the verdict as the detail it is — and it IS detail now: a tier-2
		// itemization, moved behind --verbose by detail on demand, which is what this block's own
		// comment predicted one step ago. 70 of the measured home's 76 lines were fourteen
		// skills counted once per agent directory.
		detail(pr, "[bold]%s[/bold]", survey.Summary())
		for _, c := range survey.Changed {
			detail(pr, "  [yellow]would change[/yellow] [cyan]%-10s %s[/cyan] [dim]%s[/dim]",
				c.Kind, c.Surface, c.Path)
		}
	}
	// THE VERDICT, OUTSIDE THE POSTURE GUARD. The verdict block requires it on every path in every
	// posture, and the block above used to be the whole tail: an --assert therefore ended
	// with no summary at all, having just written into a real home.
	printHostApplyVerdict(pr, survey, write)
	reportHostApplyAgentDirectories(pr, home, loaded, survey, write)
	return rc
}

// reportConfigResult is one config surface's part of the report: the survey's note, the
// destination line and every line under it. ONE function for both writers of config rows, a
// pack's surfaces and the user's own host_files entries (OQ-NC8), so a user surface is
// reported exactly as a pack's is. owner is who the broken-link group attributes a blocker to.
func reportConfigResult(pr richtext.Printer, survey *hostApplySurvey, owner string,
	r entrypoint.HostRenderResult, home string, write bool) {
	// THE BROKEN-LINK RULE's report half: a blocker, stated once in its group with the
	// fix, and never also as this surface's own line. An --assert that could not write
	// it did not complete, so it exits non-zero (OQ-RO5); the rest of the pack did.
	if r.BrokenLink != nil {
		survey.noteBrokenLink([]string{owner}, *r.BrokenLink)
		return
	}
	// ONE call, carrying the predicate, the report tier and every loss the verdict
	// counts: they are facts about the same render, and splitting them at the call
	// site is how one of them comes to be forgotten at the next one.
	survey.noteConfig(r)
	// THE ONE TIER-2 LINE THE DEFAULT VIEW KEEPS (the tiers' tier-2 row): a config
	// surface that would change is itemized — there are few of them and they are what
	// the auditor came for — while one that is unchanged, skipped or refused is a
	// settled run fact the verdict counts and `--verbose` lists.
	reportDestination(pr, configResultTier(r), r.WouldChange,
		"  [cyan]%-20s[/cyan] %s  [dim]%s[/dim]", r.Surface, r.Action, r.Path)
	// Which packs contributed config-overlay keys to this surface (ruling R3). An
	// overlay folds BELOW the owner's managed layer, so it leaves no trace in the
	// resulting file — without this line the only answer to "which pack set that
	// key?" is a sidecar the host render does not even write.
	if len(r.Overlays) > 0 {
		detail(pr, "    [magenta]config-overlay keys from: %s[/magenta] [dim](below this "+
			"config file's own managed keys, which still win a conflict)[/dim]",
			strings.Join(r.Overlays, ", "))
	}
	// Which packs appended ENTRIES to one of this surface's arrays (config-list,
	// pack-system.md#config-list-visibility).
	// An assembled array reads in the file exactly like one the owner declared, so this
	// line is the only place the run says whose entries they are. Detail, beside its
	// overlay twin: the per-entry account is `yolo config ls`'s.
	if len(r.Lists) > 0 {
		detail(pr, "    [magenta]config-list entries from: %s[/magenta] [dim](appended "+
			"to the owner's array; a managed or computed value there still replaces "+
			"it)[/dim]", strings.Join(r.Lists, ", "))
	}
	// The overlay keys the owner OUTRANKED, by name and by cause (finding F4). The line
	// above says a conflict would go the owner's way; this one says one DID, and which
	// key. Without it the loss was worse than silent: the overlay was listed as
	// contributing and the ⚠ below fired for the same key, so the report read as though
	// the overlay had won. Its own line rather than folded into that ⚠ because nothing
	// was overwritten BY THE OVERLAY here — the policy simply held.
	for _, o := range r.Outranked {
		pr.Printf("    [yellow]↳ %s[/yellow]", o)
	}
	// An input this surface's derive was not handed at the host — an MCP server whose
	// requires_env this agent's composed environment lacks (HC-D6) — named once per
	// (server, missing env) across the apply, since the file shows no trace of it.
	for _, skip := range r.InputSkips {
		if survey.noteInputSkip(skip) {
			pr.Printf("  [cyan]%-20s[/cyan] [yellow]%s[/yellow]", r.Surface, skip)
		}
	}
	// Warn on every managed key that overwrites a DIFFERING existing value — the
	// host-notch "always warn" (§4.2 / Phase 9). Shown in observe too, so the
	// preview is not path-only (finding D2): you see the collision before writing.
	// The REPLACED values are not repeated here: their group (hostapplyremedy.go's
	// replacedValueGroups) names each key with its file and the remedy its winner
	// allows, once. This line used to say it a second time, per surface.
	//
	// A KEPT value is this surface's own fact, with no group: under `own` the user's
	// captured edit outranks a config-overlay, so the pack's value is not in effect.
	// Self-contained, because the surface's own line above is usually hidden (nothing
	// changed): it names the surface and the file itself.
	for _, k := range r.Kept {
		key, pack := splitOverwriteLabel(k)
		pr.Printf("  [cyan]%-20s[/cyan] %s: your own edit is kept over %s's config-overlay",
			r.Surface, key, pack)
		pr.Printf("    [dim]→ to take %s's value, set %s in %s to it and apply again; "+
			"`yolo surface reset %s --setup host-self` drops every edit yolo captured there[/dim]",
			pack, key, prettyHomePath(home, r.Path), r.Surface)
	}
	// Named-ENTRY casualties: a server whose record comes out merged or gone. Louder
	// than an overwrite because nothing in the resulting file says what it used to be
	// — and on a first apply this is the line the confirmation prompt is about.
	if len(r.EntryLosses) > 0 {
		verb := "would damage"
		if write {
			verb = "damaged"
		}
		// The REMEDY is not here any more: this line fires once per surface, and the
		// same three servers dropped from three agents produced three copies of one
		// fix (P1). The fix is stated once, for every entry that shares it, in the
		// tier-3 group below (hostapplyremedy.go). What stays is the fact that is
		// true of THIS surface — yolo owns this table, so an undeclared entry goes.
		pr.Printf("    [bold yellow]⚠ %s your existing entry: %s[/bold yellow] "+
			"[dim](yolo owns this table)[/dim]",
			verb, strings.Join(r.EntryLosses, ", "))
	}
	// WHERE THE FILE YOLO ADOPTED WENT (OQ-CO7). Under `host_management: own` the
	// first render composes the whole file out of what it already holds, and this is
	// the copy of it taken beforehand — the net for the deep-merged leaf the ⚠ above
	// cannot see, because EntryLosses is defined over named entries in a table and
	// that loss is neither.
	//
	// NOT behind detail(). It is a disclosure, and by OQ-RO3 a disclosure is never
	// suppressible: an archive the user cannot find is a deletion from where they
	// stand. It fires at most once per surface per home, so the density argument that
	// moved other lines behind --verbose does not reach it.
	if r.Archived != "" {
		pr.Printf("    [cyan]archived your file as yolo found it: %s[/cyan] "+
			"[dim](once, before adopting it)[/dim]", r.Archived)
	}
	// A ONE-SHOT REPAIR OF YOLO'S OWN OUTPUT: a value yolo shipped as a default that
	// the program reading this file cannot load, deleted so the current default fills
	// the key again (entrypoint.HostRenderResult.Repaired). The sentence is built
	// there, tense included, because the jail's boot notice says the same thing from
	// the same builder.
	//
	// NOT behind detail(), for Archived's reason: yolo is editing a key in the user's
	// own file, and by OQ-RO3 a disclosure is never suppressible. It fires at most
	// once per surface per home — the second apply finds nothing to repair — so the
	// density argument does not reach it either.
	for _, rep := range r.Repaired {
		pr.Printf("    [cyan]repaired %s[/cyan]", rep)
	}
	// The ${workspace}-keyed keys this render DROPPED, by name — a TIER-2 fact under
	// its surface, so the --verbose view's since detail on demand ("every tier-2 destination
	// itemized: the skipped surfaces and why").
	//
	// NOT the carve-out a refusal gets. This comment used to argue the opposite — "a line for
	// the same reason a refusal does" — while the line below it was moved behind detail(), which
	// is a written argument, in this file, for reverting the code or for generalising detail()
	// onto a real refusal by the analogy. The two are different classes: a pruned key has
	// another representation (the key is still in the pack that declared it, and `yolo
	// config-ref` says why the host notch does not honor it), where a refused skill adoption has
	// none — which is why THAT one is explicitly exempted from detail() (applyhostskills.go, the
	// remedy contract). The no-silent-drop rule is unchanged: the key is still named, in the
	// view that itemizes a destination's keys at all.
	if len(r.Pruned) > 0 {
		detail(pr, "    [dim]skipped ${workspace}-keyed (no host referent): %s[/dim]",
			strings.Join(r.Pruned, ", "))
	}
	// What the canonical re-emit costs beyond values — a TOML file's comments. Not an
	// overwrite and not an entry loss: nothing the user CONFIGURED changes, so it does
	// not belong in either ⚠ above. It is still a loss they should see before the
	// write, which is why it has a line of its own.
	//
	// E4 shipped the `rmw` half, so this line has narrowed rather than disappeared: a
	// comment now survives whenever the value it sits above does, and what remains is
	// the exceptions — a comment over a key this render CHANGES (dropped rather than
	// left lying about a value that is gone), and one attached to no key at all.
	for _, f := range r.Formatting {
		pr.Printf("    [yellow]⚠ %s[/yellow]", f)
	}
}

// reportHostPackages says what `yolo describe` says about `packages:`, at the host notch
// (docs/reference/provisioner-sets.md, OQ-NX8).
//
// TWO SHIPPED COMMANDS DISAGREED, which is the whole defect. `packages` is a config KEY and
// not a pack KIND, so the host FieldSet census never sees it and this command printed nothing
// at all about it — the silently-absent failure mode render.HostUnimplemented exists to
// prevent, for the one key that has a real off-container implementation — while `describe`
// has reported the resolved profile whenever PrimBakedImage is absent since 2026-08-05. OQ-NX8
// also retires the env-manager design's promised `✗ packages  yolo does not manage packages
// here` line: it is contradicted by the command that already reports one, so the agreement is
// reached by reporting, never by declaring the key inapplicable.
//
// IT IS describe's OWN RENDERER, not a second one. printPackageProfile (describe.go) is called
// with the arguments describe computes for this notch, so parity is a property of the call
// rather than of two wordings kept in step by inspection — the same reason mcpEntryRemedy is
// one body every emitter of that sentence reads. The three arguments:
//
//   - render.ProfileFor(render.KindHost), which is jailcontent.ConfinementProfile's answer for
//     KindHost at every mechanism and platform (both return render.HostProfile()). The host
//     composes no PrimBakedImage, so the gate is open here by construction: a jail's packages
//     come from the image, and the host applies none (HP-DIR3), so the line says inert.
//   - config.EffectivePackages(cfg, runtime.GOOS) — describe's own platform filter, so a
//     darwin-only entry is not counted into a Linux host's closure.
//   - the GC root under THIS apply's home rather than paths.Home(). The two cannot differ
//     where this runs: paths.Home() falls back to the passwd database only when $HOME is
//     unset, and os.UserHomeDir() errors there, so applyHostSurveyed has already returned.
//     The home this command renders into is the one it should report about.
//
// The config is re-read rather than threaded down from applyMain: applyHost's signature is
// the one the launch gate and every command-level test hold, and this is the same read
// describe makes for the same line.
//
//   - materializes, DERIVED THE WAY describe DERIVES IT (packagesMaterializeAt) rather than
//     hardcoded, so the two commands cannot drift. At the host notch that answer is false
//     whatever the runtime (OQ-NX8, ruled 2026-10-23): a `runtime: "macos-user"` setting
//     provisions a profile for that backend's launches, never for `yolo host`, so the line
//     says inert, as `check`'s does (section_packageprofile.go).
//
// ⚠ WHAT THIS DOES NOT CLAIM. This command reports; it provisions nothing. `packages:` is
// delivered by a baked image or by the boot-written farm at /run/yolo/packages, and the host
// notch has neither (§6.4).
//
// COMPRESSED BY DEFAULT WHEN INERT (report-tiers.md's tier 1). An inert `packages:` is a fact
// about the notch — the same sentence every run — so outside --verbose it is not printed here and
// its count is returned instead, for the one tier-1 line (printNotchFacts) to name. A RESOLVED
// profile is a fact about this machine, with a path the user needs, and still prints.
func reportHostPackages(pr richtext.Printer, errw io.Writer, home string) (inert int) {
	cfg, err := config.LoadConfig("", false, func(string) {})
	if err != nil {
		// Named, not swallowed: a report that cannot read the config is exactly the silence
		// this function exists to end, and the apply itself is unaffected — it resolved its
		// packs from the same config through its own load.
		fmt.Fprintf(errw, "yolo host apply: cannot read `packages:` for this report: %v\n", err)
		return 0
	}
	prof := render.ProfileFor(render.KindHost)
	packages := config.EffectivePackages(cfg, runtime.GOOS)
	root := darwinpkg.ProfileRootLink(home)
	materializes := packagesMaterializeAt(render.KindHost, resolvedMechanism(cfg))
	if !reportVerbose() && packageProfileInert(render.KindHost, prof, packages, root, materializes) {
		return len(packages)
	}
	printPackageProfile(pr, render.KindHost, prof, packages, root, materializes)
	return 0
}

// confirmHostLosses gates a WRITING host apply on an explicit confirmation when it would
// destroy a value the user has and yolo has never asserted in this home. Returns true to
// proceed (nothing to lose, or the user said yes) and false to abort without writing.
//
// This is the one-way door. Wholesale table regeneration is correct POLICY — the maintainer
// ruled that managing `mcpServers` through yolo means giving up `claude mcp add`, so an
// undeclared server is stale by definition — but that only holds once the user has opted in.
// On the FIRST apply into a home they have not opted in yet: their hand-added server predates
// the pack, and replacing it before they have declared it anywhere is not policy, it is data
// loss. Warn-and-confirm rather than warn-and-refuse (maintainer ruling 2026-08-02), because
// a refusal leaves no path forward short of hand-editing the file yolo is about to manage.
//
// Three properties make it a real gate instead of noise:
//
//   - ONLY WHEN SOMETHING IS ACTUALLY LOST. Gated on FirstApply && EntryLosses — a clean
//     home, or any home yolo has asserted before, prompts not at all. A confirmation that
//     fires on every run trains people to hit `y` without reading, which is worse than no
//     gate. NOT `Overwrites` — and the relation is not containment either way, because the
//     two read DIFFERENT LAYERS (hostrender.go): `Overwrites` walks the MANAGED and OVERLAY
//     layers against the existing file key by key, `EntryLosses` walks the wholesale TABLE
//     layer against it entry by entry, and the managed half has the table keys stripped out
//     of it before it is walked. So swapping the gate would be wrong in both directions at
//     once. It would fire on every scalar flip — exactly the every-run confirmation this
//     property refuses — AND it would miss the one-way door it exists for: an `mcpServers`
//     entry dropped for not being declared is asserted by no layer `Overwrites` reads, so
//     `EntryLosses` is the only field that names it. See the loop below, and
//     HostRenderResult.EntryLosses for why the two are split.
//   - OBSERVE NEVER REACHES HERE (the caller checks `write`). A dry-run writes nothing, so
//     there is nothing to confirm; it just reports the same collisions as ⚠ lines, which is
//     how the user gets the information BEFORE the prompt ever appears.
//   - FAIL-CLOSED on stdin. promptYesNo reads a nil or EOF stdin as NO (pack.go's contract),
//     so a CI or scripted `yolo host apply --assert` aborts rather than silently destroying a
//     server because no human was present.
//
// It runs a full OBSERVE pass first, which is deliberately a second render: observe writes
// nothing and consumes no first-apply signal, so asking it "what would be lost?" is free and
// cannot itself be the thing that closes the door.
//
// It returns the remedy its prompt's trailer printed alongside the answer, so the caller's abort
// line names the same fix for the same losses.
func confirmHostLosses(pr richtext.Printer, out io.Writer, stdin io.Reader,
	loaded []*packload.Pack, home string, overlays *packoverlay.OverlaySet,
	inputs *entrypoint.HostInputs) (bool, string) {
	type loss struct {
		surface, path string
		keys          []string
	}
	var losses []loss
	for _, p := range loaded {
		results, err := entrypoint.RenderHostPack(p, home, hostOwnership(), true, overlays, inputs)
		if err != nil {
			// A preflight that cannot answer must not be read as "nothing to lose". The real
			// render below will report the same error properly; here, fail closed by treating
			// an unanswerable preflight as no confirmation needed only if it found nothing —
			// which it did, since it errored. Reporting it and continuing keeps this function
			// from becoming a second error path for the same failure.
			continue
		}
		for _, r := range results {
			// EntryLosses, not Overwrites: a scalar whose value changes is named, reversible,
			// and already reported as an ordinary ⚠. Only a mangled or destroyed named ENTRY
			// leaves the user with nothing in the file saying what it used to be.
			if !r.FirstApply || len(r.EntryLosses) == 0 {
				continue
			}
			losses = append(losses, loss{surface: r.Surface, path: r.Path, keys: r.EntryLosses})
		}
	}
	if len(losses) == 0 {
		return true, "" // nothing would be lost — no prompt (see property 1)
	}
	if buffered, ok := stdin.(*noPromptStdin); ok {
		// A BUFFERED WRITE CANNOT ASK (c4): the question would land in a buffer nobody reads. Refuse the
		// write before anything is written; the launch gate routes a first-apply loss to a visible apply.
		buffered.declined()
		return false, "yolo host apply --assert"
	}
	// "THESE SURFACES", not "this home". FirstApply is per SURFACE — hostProvenanceExists
	// asks whether yolo has ever written THAT surface here — and a home yolo has applied
	// into for months grows a first-apply surface the day a pack starts claiming one it
	// did not before. Saying "this home" made that run self-contradictory: the same output
	// reported 77 destinations already in sync, which cannot be true of a first apply into
	// a home. Reported by the maintainer 2026-09-18 on a real host, against a new
	// config-overlay on claude/config.
	pr.Printf("[bold yellow]⚠ First apply of %s — the following existing values "+
		"will be REPLACED by what your packs declare:[/bold yellow]",
		plural(len(losses), "this config file", "these config files"))
	for _, l := range losses {
		pr.Printf("  [cyan]%s[/cyan] [dim]%s[/dim]", l.surface, l.path)
		for _, k := range l.keys {
			pr.Printf("    [yellow]%s[/yellow]", k)
		}
	}
	var tables []droppedTable
	gated := false
	for _, l := range losses {
		tables = append(tables, droppedTablesOf(l.surface, l.keys)...)
		for _, k := range l.keys {
			gated = gated || entrypoint.IsGatedEntryLoss(k)
		}
	}
	sortDroppedTables(tables)
	// Two remedies, each for its own losses: an entry not in config is kept by declaring it, and
	// a declared server the requires_env gate left out by delivering its variable, for which
	// declaring it again keeps nothing.
	var keep []string
	if len(tables) > 0 {
		pr.Printf("[dim]yolo regenerates the keys it manages wholesale, so anything above that "+
			"is not in your config is dropped. To KEEP them: %s — then re-run.[/dim]",
			mcpEntryRemedy(home, tables))
		keep = append(keep, mcpEntryRemedy(home, tables))
	}
	if gated {
		remedy := entrypoint.GatedEntryLossRemedy(userConfigPathIn(home))
		pr.Printf("[dim]An entry marked `required env not set` is declared, and its agent's "+
			"environment lacks the variable it needs. To KEEP it: %s — then re-run.[/dim]", remedy)
		keep = append(keep, "for an entry marked `required env not set`, "+remedy)
	}
	return promptYesNo(out, stdin, "  Proceed and replace the values above? [y/N] "),
		strings.Join(keep, "; ")
}

// reportInferredDestinations names what the zero-ceremony inference concluded for one pack, and
// returns an rc contribution for the pack it could conclude nothing at all for.
//
// Both halves are reported, because both change what lands in a real home and neither is
// something the user wrote down:
//
//   - INFERRED. yolo is about to write into a directory the pack never named. That is the
//     documented promise being kept rather than a problem, so it is dim — one line per kind,
//     naming the destinations, so "why is there a skill in ~/.pi/agent/skills?" has its answer
//     in the report that put it there.
//   - ORPHANED. The pack carries content that reached nothing. TWO CAUSES, and they get two
//     phrasings, because the fields to change are different ones. Either no pack in `packs`
//     names a destination for the kind at all — fixed by selecting an agent pack or writing an
//     `into` — or the contribution named an AUDIENCE (its `agents` selector) that no
//     destination's declared `agent` matches, which `into` cannot fix and is refused alongside
//     (packdecl's validateContribution: a contribution names an audience or a destination,
//     never both). The orphan carries which one it is (packload.Orphan.Agents); this function
//     must not guess, and before it carried the reason the reader of the second case was told
//     to declare `into`.
//
// The severity of an orphan turns on whether the pack reaches anything AT ALL, and the split is
// ruling R2's, already applied to an orphaned config-overlay a few lines above: inert is named
// but is not an error, because a pack the user did not select is not a mistake. A pack that
// delivers its skills and happens to carry an AGENTS.md no selected pack has a destination for
// is in exactly that position — the ordinary shape of a `skills` pack, and failing the apply
// over it would make a warning out of correct usage.
//
// A pack that after resolution declares NOTHING is the other case, and it is finding F1 reached
// by the other route: a zero-ceremony content pack selected with no agent pack renders nothing,
// silently, which is the whole defect. `len(Contributions()) == 0` is the honest test for it
// rather than a heuristic — after ResolveDestinations a pack's declaration is everything it
// will ever be asked to do, so an empty one means it will do nothing. An ADDRESSED contribution
// is the third half, added by the audience selector (docs/reference/agent-briefings.md#ba-r1), and it needed its own line rather than a
// wider one: "declares no destination" is FALSE of it. A pack saying `agents: ["claude"]`
// declared exactly who its prose is for and deliberately not where that prose goes (P4), so
// reporting it as silence describes the opposite of what the author did — and leaves them
// unable to tell a working selector from a typo, since both produce the same line. The audience
// is named, so the report answers "did my selector reach claude?".
//
// NEITHER LINE CLAIMS A DELIVERY THE `describes` GATE WITHHELD (BB-D69). delivery is the
// census the briefing composer withholds by (hostDelivery), and a contribution that reaches a
// destination only to deliver withheld files merges nothing there
// (entrypoint.HostWithholdsBorrowing, the composer's own ownership rule): it is left off both
// lines, since the notch line already names each withheld file once. The github pack's
// briefing/gh.md is that case, and the merge line used to name ~/.claude/CLAUDE.md for it in the
// same run whose destination line read claude/briefing.
//
// The second return is the kinds its `<kind> refused` lines named, the words the verdict names
// this stage's failure by (noteStageFailureAs).
//
// vocab is the selected set's agent names (packload.AgentVocabulary). An addressed contribution
// none of whose names is in it was SKIPPED (FS-D6) and disclosed by applyHost's skip lines, so it
// earns no `no effect` line here.
func reportInferredDestinations(pr richtext.Printer, d packload.Destinations,
	delivery entrypoint.HostDelivery, vocab map[string]bool) (int, []string) {
	// withheld reports whether c, one of this pack's briefing contributions, delivers nothing
	// at the host (see above). Asked only of a delivery that resolved somewhere.
	// A skills tree is gated the same way (hostskills.WithheldKinds, agent-briefings.md BD-D3).
	withheld := func(c packdecl.Contribution) bool {
		if c.Kind == packdecl.KindSkills {
			return len(hostskills.WithheldKinds(d.Pack, c, delivery.Delivers)) > 0
		}
		return entrypoint.HostWithholdsBorrowing(delivery, d.Pack, c)
	}
	// Destinations an ADDRESSED contribution accounted for. Subtracted from the silent-inference
	// line below so one delivery is not reported twice, in two voices — a pack MAY carry both a
	// bare into-less contribution (broadcast) and an addressed one, in which case the addressed
	// line names its destinations and the broadcast line names the rest. An addressed delivery
	// the gate withheld accounts for nothing, so a broadcast into the same file is still named.
	addressed := map[string]bool{}
	for _, a := range d.Addressed {
		if len(a.Into) > 0 && withheld(packdecl.Contribution{Kind: a.Kind, From: a.From}) {
			continue
		}
		for _, into := range a.Into {
			addressed[string(a.Kind)+"\x00"+into] = true
		}
		if len(a.Into) == 0 {
			continue // R1 — reported by the orphan branch below, which carries the severity
		}
		// DETAIL (detail on demand): "where did this land, and why there" is the auditor's and the
		// diagnoser's question about a destination that resolved correctly. The ORPHAN
		// branches below are not this — they report content that reached NOTHING, which is a
		// tier-3 fact and prints at every verbosity.
		targets := a.Agents
		if len(a.To) > 0 {
			targets = a.To
		}
		detail(pr, "  [dim]%-10s %s addresses %s — %s reaches %s, and nothing else[/dim]",
			string(a.Kind), d.Pack.Name, strings.Join(targets, ", "),
			addressedSourceLabel(a.From), strings.Join(a.Into, ", "))
	}

	byKind := map[packdecl.Kind][]string{}
	var order []packdecl.Kind
	for _, c := range d.Inferred {
		if addressed[string(c.Kind)+"\x00"+c.Into] || withheld(c) {
			continue
		}
		if _, seen := byKind[c.Kind]; !seen {
			order = append(order, c.Kind)
		}
		byKind[c.Kind] = append(byKind[c.Kind], c.Into)
	}
	for _, kind := range order {
		detail(pr, "  [dim]%-10s %s declares no destination — merging into the ones your packs "+
			"name: %s[/dim]", string(kind), d.Pack.Name, strings.Join(byKind[kind], ", "))
	}
	// R1, AND THE PART Orphaned CANNOT SAY. An audience that matched nothing is reported by
	// NAME, before the kind-level orphan line below, because the two have different remedies
	// and only one of them is legible from the kind: the addressing pack's `agents` is FINE
	// (a name no selected pack provides was skipped above, FS-D6, and is not reported here), so
	// what is missing is an `agent` on the OWNING pack's destination of this kind. Telling
	// that author to "declare `into`" is the one thing they must not do (P4), which is why
	// this line comes first and says something else.
	unmatched := map[packdecl.Kind]bool{}
	for _, a := range d.Addressed {
		if len(a.Into) > 0 {
			continue
		}
		unmatched[a.Kind] = true
		if len(a.To) > 0 {
			continue // SC-D6: reported by MissingSlots / AgentAudienceSkips
		}
		if !packload.AudienceKnown(a.Agents, vocab) {
			continue // skipped (FS-D6), and already said so in applyHost's skip line
		}
		// THE AUDIENCE IS UNMATCHED, NOT MISSING, and the kind-level line below is not true of
		// it: destinations for this kind may well exist and be receiving other packs' content.
		// So the remedy is the owner of the NAME — one name, one owning pack (P5) — or the
		// selector itself. Naming a path is not on the list, and saying so is the point: it is
		// what the reader would otherwise try.
		//
		// Severity is deliberately the `no effect` warning at rc 0. Whether an unmatched
		// audience should refuse outright is a live disagreement between P3 and risk R1 —
		// roadmap 💬 20 — and this reporter is not where it gets settled.
		kind := string(a.Kind)
		pr.Printf("  [yellow]%-10s no effect[/yellow] — %s addresses %s (its `agents` "+
			"selector: the launcher commands this %s content is FOR), and no %s destination "+
			"your packs name declares a matching `agent` (the identity an agent pack "+
			"declares beside its own `into`) [dim](select the pack that owns %s, or correct "+
			"`agents` in %s's pack.json — declaring `into` is not the remedy: "+
			"a declaration names an audience or a destination, never both)[/dim]",
			kind, d.Pack.Name, quotedAgents(a.Agents), kind, kind, quotedAgents(a.Agents),
			d.Pack.Name)
	}
	if len(d.Orphaned) == 0 {
		return 0, nil
	}
	inert := len(d.Pack.Decl.Contributions()) == 0 && len(d.Pack.Decl.Slots()) == 0
	var refused []string
	for _, o := range d.Orphaned {
		kind := string(o.Kind)
		// TWO SUPPRESSIONS, ONE INTENT: do not print the kind-level line about an orphan whose
		// cause is an unmatched AUDIENCE, because that line's remedy ("declare `into`") is the
		// one thing that author must not do. `unmatched` catches it from the Addressed side;
		// `len(o.Agents) > 0` catches it from the Orphan side. Either alone would be enough for
		// the paths built so far — both are here because the two records are produced
		// independently (see Destinations.Addressed) and a future caller may populate one
		// without the other, at which point the missing guard is a wrong remedy in a refusal
		// rather than a compile error.
		if unmatched[o.Kind] || len(o.Agents) > 0 || len(o.To) > 0 {
			continue
		}
		if !inert {
			pr.Printf("  [yellow]%-10s no effect[/yellow] — %s carries %s content, and no pack "+
				"in `packs` names a %s destination [dim](select the agent pack that owns one, "+
				"or declare `into` in %s's pack.json)[/dim]",
				kind, d.Pack.Name, kind, kind, d.Pack.Name)
			continue
		}
		pr.Printf("  [yellow]%-10s refused[/yellow] — %s ships %s but no pack in `packs` names a "+
			"destination for it, so this pack renders NOTHING. Select the agent pack that owns "+
			"the destination, or declare `into` in %s's pack.json.",
			kind, d.Pack.Name, kind, d.Pack.Name)
		refused = append(refused, kind)
	}
	if inert {
		return 1, refused
	}
	return 0, nil
}

// quotedAgents renders an audience for the orphan report: the names quoted, joined with "or"
// because the selector is an allowlist — any ONE of them matching would have routed the
// content, so "select the pack that owns X or Y" is the remedy as stated.
func quotedAgents(agents []string) string {
	quoted := make([]string, 0, len(agents))
	for _, a := range agents {
		quoted = append(quoted, fmt.Sprintf("%q", a))
	}
	if len(quoted) < 2 {
		return strings.Join(quoted, "")
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + " or " + quoted[len(quoted)-1]
}

// addressedSourceLabel names the file an addressed contribution delivers, for the report. An
// absent `from` is the pack's CONVENTIONAL source, and saying so beats printing `""` — the
// author who omitted the field is the one most likely to be checking which file was read.
func addressedSourceLabel(from string) string {
	if from == "" {
		return "its conventional source"
	}
	return from
}

// embeddedPacksForPrune returns the packs yolo SHIPS, as prune candidates. A pack the user
// removed from config is not in `entries`, so its briefing destination would otherwise never
// be visited — and its block would outlive the pack silently, unattributed.
//
// packload.Embedded() is every pack yolo ships, selected or not, which is exactly what makes
// it the right source here: the point is to visit the destination of a pack that is NOT
// selected.
func embeddedPacksForPrune() []*packload.Pack {
	resolved, _ := packload.ResolveDestinations(packload.Embedded())
	return resolved
}

// applySealed enumerates the input closure (env-manager design §3.3) and refuses if any
// UNDECLARED input shaped the environment. Sealing does not mean "no host reads" — a
// named-but-impure input (the user config, a pack's reads-host) is declared, nix's
// fixed-output derivation. It means no input that NOTHING names. The three refusals today:
//   - yolo-jail.local.jsonc: auto-merged, conventionally untracked, needs no include entry.
//   - an outstanding capture overlay: in-jail edits that outrank every layer but
//     `computed` and `managed` (the fold is stated in configls.go's header; `managed` is
//     itself declared, which is why this is not "every declared layer"), yet nothing
//     declares them (they are a staging area to promote, §3.3).
//   - an UNSET `host_management`: the host-ownership contract is unstated
//     (docs/reference/config-ownership.md#the-unset-state item 3).
//
// ⚠ THE THIRD IS A DIFFERENT SENSE OF "UNDECLARED", and the two are four lines apart. The
// first two are the input-closure tier: a VALUE inside an agent's config file that shapes
// the environment while nothing names it, whose remedy is to promote it or discard it. The
// third is the ordinary word UNSET: a yolo config key with no value at all, whose remedy is
// to write it. config-ownership.md#the-unset-state's note reserves "undeclared" for the closure sense on purpose, so the
// refusal below says "unset" and the ones above say "declares".
//
// It belongs here rather than in the apply because this is where the user asked the question
// about declaredness. An unset key changes NO apply — config-ownership.md#the-unset-state rules the default carries the
// whole migration, silently — so `--sealed` is the one place it bites, and a `--sealed` that
// passed while the ownership contract was unstated would be answering a narrower question
// than the one it was asked.
func applySealed(out, errw io.Writer, color bool) int {
	pr := richtext.Printer{W: out, Color: color}
	ws := workspaceRoot()

	var refusals []string
	// (1) a local config present in the workspace root: yolo-jail.local.toml, or the legacy
	// yolo-jail.local.jsonc / yolo-jail.local.json the loader reads (ResolveReadableWorkspaceConfigPath).
	localPath, localName := config.ResolveReadableWorkspaceConfigPath(ws, config.WorkspaceLocalConfigName)
	if _, err := os.Stat(localPath); err == nil {
		_, wsName := config.ResolveReadableWorkspaceConfigPath(ws, config.WorkspaceConfigName)
		refusals = append(refusals,
			localName+" is present and merges into the config, but "+
				"nothing declares it (it is machine-local and conventionally untracked; yolo does not "+
				"git-ignore it). Fold its keys into "+
				wsName+" or remove it to seal.")
	}
	// (2) any capture surface carrying outstanding overlay keys.
	store := sealedConfigTarget()
	for _, s := range surfaceManifest().Surfaces() {
		if n := overlayKeyCount(store, s.Agent, s.Name); n > 0 {
			// BOTH EXITS ARE NAMED AS COMMANDS. This line said "promote them into a
			// pack" in English while `yolo config promote` shipped (configpromote.go),
			// so the one remedy a reader could act on was the DISCARDING one — a
			// refusal steering toward data loss by being vaguer about the alternative.
			// docs/reference/declaration-parity.md DP-B33 / DP-L14; §9 records the sweep
			// row that claimed the verb did not exist.
			refusals = append(refusals, fmt.Sprintf(
				"%s/%s has %d captured in-jail edit(s) outranking every layer but "+
					"`computed` and `managed` — "+
					"`yolo surface promote %s/%s` to declare them, or "+
					"`yolo surface reset %s/%s` to discard.",
				s.Agent, s.Name, n, s.Agent, s.Name, s.Agent, s.Name))
		}
	}
	// A sidecar the count refused to read is not a sidecar with no keys: sealing over it
	// would certify a store this verb did not read (stateRefusals).
	for _, err := range store.refusals.errs {
		refusals = append(refusals, fmt.Sprintf(
			"the capture store could not be read, so whether it holds captured in-jail edits "+
				"is unknown: %v", err))
	}

	// (3) the host-ownership contract, unstated — or spelled with the retired "assert", which
	// states nothing yolo can read (OQ-CO14 face 1) and so gets that refusal's own words.
	if msg := config.HostManagementRetired(); msg != "" {
		refusals = append(refusals, "host_management: "+msg)
	} else if _, declared, loadErr := config.HostManagementLoad(); loadErr != nil {
		refusals = append(refusals, "host_management: "+config.HostManagementUnreadable(loadErr))
	} else if !declared {
		refusals = append(refusals,
			"`host_management` is unset, so who owns the config files in your real home is "+
				"undeclared (it behaves as \"none\"). Run `yolo config set host_management own --user` or `yolo config set host_management none --user`, "+
				"then run `yolo apply --sealed` again. `yolo config-ref` says what each one means.")
	}

	if len(refusals) > 0 {
		pr.Printf("[bold red]apply --sealed: refused — %d undeclared input(s):[/bold red]", len(refusals))
		for _, r := range refusals {
			pr.Printf("  [red]✗[/red] %s", r)
		}
		if entries, _, perr := config.LoadPackEntries(); perr == nil {
			for _, rh := range declaredReadsHostSurfaces(entries) {
				pr.Printf("  [green]✓[/green] declared readsHost: %s ← %s [dim](pack %s)[/dim]",
					richtext.Escape(rh.Surface), richtext.Escape(rh.Path), richtext.Escape(rh.Pack))
			}
		}
		return 1
	}
	pr.Printf("[green]apply --sealed: nothing undeclared[/green] — the environment is built only from inputs your config declares.")
	if entries, _, perr := config.LoadPackEntries(); perr == nil {
		for _, rh := range declaredReadsHostSurfaces(entries) {
			pr.Printf("  [green]✓[/green] declared readsHost: %s ← %s [dim](pack %s)[/dim]",
				richtext.Escape(rh.Surface), richtext.Escape(rh.Path), richtext.Escape(rh.Pack))
		}
	}
	pr.Printf("[dim]Its `describe --hash` is now a reproducibility pin, not just a cache key.[/dim]")
	return 0
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }

const applyUsage = `yolo apply — make this environment match its description, without running anything

  yolo apply                provision the environment for the configured setup
                            (in a jail: the launch ` + "`yolo -- true`" + ` performs — builds the
                            image, stages the packs, installs every program they declare
                            (not yet on macos-user) — then exits; a jail already running is
                            attached to, installing nothing)
  yolo apply --setup <name>   … for that setup instead, for this run only (` + "`yolo setup list`" + `
                            names them; a Seatbelt setup: macOS only, a pointer to the
                            macos-user launch). The removed --at is refused naming it.
  yolo apply --setup host-self
                            render your config into your real home
                            (yolo host apply is the same thing, more typeable)
                            (a DRY RUN by default — prints what would change, writes nothing)
  yolo apply --setup host-self --assert
                            write the changes: update only the keys yolo manages, and
                            leave your own keys alone
  yolo apply --setup host-self --revert
                            remove what yolo wrote, using the record it keeps of each
                            change. Your own keys are never touched. A DRY RUN until --assert.
                            It runs when host_management is none (the default) and refuses when it is own.
  yolo apply --sealed       refuse if any UNDECLARED input shaped the environment
                            (yolo-jail.local.toml, an outstanding capture overlay,
                            an unset host_management)
  yolo apply --dry-run      show what would change, write nothing
                            (at jail: the description the launch would provision, and no launch)
  yolo apply --setup host-self --timing
                            time the host apply's stages; the table goes to stderr
                            (refused for every other setup, and with --sealed)

On the host, apply refuses inside a jail and writes nothing, because it writes into the
home of whoever runs it, which in a jail is the jail's own. Run it on the host.

Machine-readable output works only for the host dry run (` + "`yolo apply --setup host-self --format json`" + `).
A command that writes refuses the flag and exits 2.
` + outputFormatUsage + `

apply splits "make it so" from "run something in it": ` + "`yolo -- <cmd>`" + ` is
"apply, then run." Every setup has both halves. On the host, the second half is
` + "`yolo host -- <cmd>`" + `, which composes the environment a config file cannot carry.
Examples:
  yolo apply                              # at jail: provision the jail, run nothing
  yolo apply --setup host-self            # what would change in your real home?
  yolo apply --setup host-self --assert   # write it
  yolo apply --setup host-self --revert   # what would withdrawing yolo remove?
  yolo apply --sealed                     # refuse if an undeclared input shaped this

See ` + "`yolo describe`" + ` for what the current description resolves to, and
` + "`yolo host`" + ` for the host's own commands.`

// collectProblemKind is the kind a packoverlay.Collect problem is about, for the line that
// refuses it: "config-list" for a malformed list contribution, "autonomy" for a malformed
// posture list (an autonomy posture's `lists`), "files" for a files slot's bad `register`,
// "config-overlay" for every other problem Collect reports. Read off the problem's own text,
// whose shape Collect fixes — `pack <name>: config-list…` for a list,
// `pack <name>: autonomy <posture>.lists…` for a posture list, `pack <name>: files slot…` for a
// slot — because the set carries its problems as strings, and a list or slot problem printed
// under a config-overlay label names a declaration the author never wrote.
func collectProblemKind(prob string) string {
	_, rest, ok := strings.Cut(prob, ": ")
	if !ok {
		return string(packdecl.KindConfigOverlay)
	}
	for _, k := range []packdecl.Kind{packdecl.KindConfigList, packdecl.KindAutonomy, packdecl.KindFiles, packdecl.KindInstructions} {
		if strings.HasPrefix(rest, string(k)+" ") || strings.HasPrefix(rest, string(k)+":") {
			return string(k)
		}
	}
	return string(packdecl.KindConfigOverlay)
}
