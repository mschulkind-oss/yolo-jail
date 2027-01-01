package cli

// actionresult.go is the shared front end for the changing subcommands of `pack`,
// `config`, `nix-roots` and `programs` (docs/design/goldfish-compliance.md#42-action-results-gf-d6).
//
// Text mode is untouched: the subcommand runs exactly as it always did, and actionStep and
// actionNoChange do nothing. In JSON mode (`--json`, `--format json` or `--output json`) stdout
// carries exactly one document:
//   - it finished            -> ActionResult ok:true; steps = the mutations it recorded
//   - it changed nothing     -> ActionResult ok:true; summary = the reason (actionNoChange)
//   - it failed after steps  -> ActionResult ok:false; steps = the mutations completed before
//     the failure, and nothing else
//   - it exited nonzero with no step recorded (a refusal) -> DecisionEnvelope; stdout prose moves
//     to stderr, so the decision follows the outcome, never the printed text
//   - the arguments were wrong, or two output spellings disagree (exit 2) -> nothing on stdout
// Warnings and disclosures stay on stderr in both modes.
//
// Steps are recorded by the mutation itself, never inferred from printed text: a line such as
// "Nothing was removed" is prose, not a change.

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/mschulkind-oss/goldfish/pkg/decision"
	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
)

// Kinds of subcommand. Every subcommand of the four verbs is listed in actionSubcommands
// with one of these, and TestActionSubcommandsAreClassified fails for one that is not.
const (
	actionChanging  = "changing"  // changes something; wrapped by runActionVerb
	actionReporting = "reporting" // only reports state; text output unchanged
	actionOwnJSON   = "own-json"  // already prints JSON; keeps its own document
	actionRedirect  = "redirect"  // refused with a pointer to another command
	actionRetired   = "retired"   // removed; refused with a pointer to its replacement
	actionHelp      = "help"      // a help spelling, not a subcommand
)

// actionSubcommands classifies every subcommand of the four verbs.
var actionSubcommands = map[string]map[string]string{
	"pack": {
		"add": actionChanging, "remove": actionChanging, "source": actionChanging,
		"init": actionChanging, "migrate": actionChanging, "install": actionChanging,
		"update": actionChanging, "prepare": actionChanging, "build": actionChanging,
		"upgrade": actionChanging,
		"lint":    actionReporting, "explain": actionReporting, "footprint": actionReporting,
		"map": actionReporting, "status": actionReporting, "series": actionReporting,
		"ls": actionOwnJSON, "conformance": actionOwnJSON,
		"rebase": actionRetired,
		"-h":     actionHelp, "--help": actionHelp, "help": actionHelp,
	},
	"config": {
		"set": actionChanging, "add": actionChanging, "unset": actionChanging,
		"secret": actionChanging, "unsecret": actionChanging, "migrate": actionChanging,
		"apply":         actionChanging,
		"promote":       actionOwnJSON,
		"check":         actionOwnJSON,
		"drift":         actionOwnJSON,
		"why":           actionReporting,
		"dump":          actionReporting,
		"approval-diff": actionReporting,
		"ls":            actionRedirect, "render": actionRedirect, "diff": actionRedirect,
		"reset": actionRedirect, "capture": actionRedirect,
	},
	"nix-roots": {
		"keep": actionChanging, "release": actionChanging, "rm": actionChanging,
		"prune": actionChanging,
		"list":  actionOwnJSON, "ls": actionOwnJSON,
	},
	"programs": {
		"remove": actionChanging, "rm": actionChanging, "override": actionChanging,
		"ls": actionReporting, "list": actionReporting,
		"-h": actionHelp, "--help": actionHelp, "help": actionHelp,
	},
}

// actionInspect is the read-only command an agent runs next when a changing subcommand is
// refused. It is a real subcommand of the same verb, so the refusal passes decision.Validate
// and names something that can show the state the refusal is about.
var actionInspect = map[string]string{
	"pack":      "yolo pack status",
	"config":    "yolo config check",
	"nix-roots": "yolo nix-roots list",
	"programs":  "yolo programs ls",
}

// isChangingSubcommand reports whether verb sub of group is a changing subcommand.
func isChangingSubcommand(group, sub string) bool {
	return actionSubcommands[group][sub] == actionChanging
}

// actionCall runs a subcommand given its arguments after the verb.
type actionCall func(rest []string, out, errw io.Writer) int

// actionRecorder holds what one JSON-mode run of a changing subcommand did.
type actionRecorder struct {
	steps []string
	noop  string
}

// activeRecorder is set only while runActionVerb runs a subcommand in JSON mode. The CLI runs
// one subcommand per process, so a package variable is enough; nothing here runs concurrently.
var activeRecorder *actionRecorder

// actionStep records one mutation that has just succeeded. Call it at the point of success,
// once per completed change, never for prose. Text mode records nothing.
func actionStep(format string, args ...any) {
	if activeRecorder != nil {
		activeRecorder.steps = append(activeRecorder.steps, fmt.Sprintf(format, args...))
	}
}

// actionNoChange records that the subcommand ran and changed nothing, and why. It becomes the
// ActionResult summary in JSON mode. Text mode records nothing.
func actionNoChange(format string, args ...any) {
	if activeRecorder != nil {
		activeRecorder.noop = fmt.Sprintf(format, args...)
	}
}

// stripActionJSON removes the JSON spelling flags from args and reports whether JSON was asked for.
// ok=false means the flags were wrong (a bad value, or two spellings that disagree) and the caller
// must return 2 before anything runs.
func stripActionJSON(verb string, args []string, errw io.Writer) (rest []string, jsonMode, ok bool) {
	var sawJSON, sawText bool
	note := func(v string) {
		if v == outfmt.JSON {
			sawJSON = true
		} else {
			sawText = true
		}
	}
	done := func() ([]string, bool, bool) {
		if sawJSON && sawText {
			fmt.Fprintf(errw, "yolo %s: --json (or --format json / --output json) and a text format disagree; pass one\n", verb)
			return nil, false, false
		}
		return rest, sawJSON, true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			rest = append(rest, args[i:]...)
			return done()
		case a == "--json":
			note(outfmt.JSON)
		case a == "--format" || a == "--output":
			if i+1 >= len(args) {
				fmt.Fprintf(errw, "yolo %s: %s needs a value (%s|%s)\n", verb, a, outfmt.Text, outfmt.JSON)
				return nil, false, false
			}
			i++
			if !validOutputFormat(verb, args[i], errw) {
				return nil, false, false
			}
			note(args[i])
		case strings.HasPrefix(a, "--format="):
			v := a[len("--format="):]
			if !validOutputFormat(verb, v, errw) {
				return nil, false, false
			}
			note(v)
		default:
			rest = append(rest, a)
		}
	}
	return done()
}

// actionDispatch is the registry-side gate: rest is a verb's arguments after the verb's own
// name. A changing subcommand runs through runActionVerb; everything else, and any help request,
// goes straight to text, the unchanged dispatcher.
func actionDispatch(group string, rest []string, out, errw io.Writer, text actionCall) int {
	if len(rest) == 0 || !isChangingSubcommand(group, rest[0]) || helpRequested(rest[1:]) {
		return text(rest, out, errw)
	}
	sub := rest[0]
	return runActionVerb(group+" "+sub, rest[1:], out, errw, func(r []string, o, e io.Writer) int {
		return text(append([]string{sub}, r...), o, e)
	})
}

// runActionVerb runs one changing subcommand. verb is "pack add" and so on; args are the
// arguments after the subcommand name.
func runActionVerb(verb string, args []string, out, errw io.Writer, call actionCall) int {
	rest, jsonMode, ok := stripActionJSON(verb, args, errw)
	if !ok {
		return 2
	}
	if !jsonMode {
		return call(rest, out, errw)
	}
	rec := &actionRecorder{}
	prev := activeRecorder
	activeRecorder = rec
	defer func() { activeRecorder = prev }()

	var so, se bytes.Buffer
	rc := call(rest, &so, &se)
	// Warnings, disclosures and prose stay on stderr, so stdout holds only the one document below.
	_, _ = io.Copy(errw, &se)
	_, _ = io.Copy(errw, &so)
	if rc == 2 && len(rec.steps) == 0 {
		return 2 // the arguments were wrong: nothing on stdout, usage went to stderr
	}
	if rc != 0 && len(rec.steps) == 0 {
		// Refused before anything was recorded, so nothing changed. The decision follows the outcome,
		// not what the command printed: a refusal that printed prose is still a refusal.
		why := fmt.Sprintf("yolo %s exited %d", verb, rc)
		if lines := strings.Split(strings.TrimSpace(se.String()), "\n"); len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			why = strings.TrimSpace(lines[len(lines)-1])
		}
		group := strings.SplitN(verb, " ", 2)[0]
		env := newDecisionEnvelope("deny", "precondition", why, "agent",
			[]string{actionInspect[group]}, nil)
		env.Details = map[string]any{"command": "yolo " + verb}
		return emitDecisionWithExit(env, rc, out, errw, true)
	}
	res := decision.NewActionResult(out, true)
	var summary string
	ok = rc == 0
	switch {
	case ok && rec.noop != "":
		summary = rec.noop
	case ok:
		summary = fmt.Sprintf("yolo %s finished: %d step(s)", verb, len(rec.steps))
	default:
		summary = fmt.Sprintf("yolo %s failed after %d completed step(s); exit %d", verb, len(rec.steps), rc)
	}
	for _, s := range rec.steps {
		res.Line("%s", s)
	}
	_ = res.Finish(ok, summary)
	return rc
}
