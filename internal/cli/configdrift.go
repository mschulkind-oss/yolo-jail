package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/changetiming"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// configDrift compares the workspace config the jail was BUILT from against the
// workspace config on disk NOW, and prints the difference. It exists so an agent
// running inside a jail can tell whether the human has retuned yolo-jail.jsonc since
// the jail started — i.e. whether a restart is needed to pick up the change.
//
// Exit codes are the interface for an agent (no output parsing needed):
//
//	0  in sync — the workspace config on disk matches what started this jail
//	3  DRIFT — they differ (the unified diff is printed)
//	4  cannot determine — no boot baseline (a pre-feature jail, or run outside one), or a
//	   later launch of this workspace replaced the baseline this session started from
//	   (config.ErrBaselineReplaced, which a macos-user session can meet)
//	1  an error occurred
//
// Drift compares the CANONICAL form of each config (sorted keys, stable formatting),
// so reordering keys or reformatting the source file is not drift; only a real
// value or structure change is.
//
// WORKSPACE-ONLY, AND SINCE OQ-LP9 THAT LIMIT HAS TO BE SAID OUT LOUD. The user half of the
// config is not comparable from inside a jail, and the reason is structural rather than
// missing work: what a jail sees as user scope is a GENERATED, FILTERED render of the host's
// effective config (internal/config/inherit.go), so there is no host file in here to diff
// against — and diffing the generated file against itself would answer a question nobody
// asked. Before OQ-LP9 the host's real config.jsonc was bind-mounted live, so a user-half
// edit was visible instantly and drift never came up; now it is LAUNCH-FROZEN like every
// other jail input (env, image, relay wiring).
//
// So this command reports what it can compare and NAMES what it cannot, rather than saying
// "in sync" and letting the reader conclude the user half was checked. That over-claim is
// exactly the shape of bug this batch already shipped a fix for elsewhere — a surface that
// answered confidently about a scope it had never looked at.
func configDrift(args []string, out, errw io.Writer, color bool) int {
	if len(args) > 0 && args[0] == "--json" {
		if len(args) > 1 {
			fmt.Fprintf(errw, "yolo config drift: unexpected argument %q\n", args[1])
			return 2
		}
		return configDriftJSON(out, errw)
	}
	if len(args) > 0 {
		if isHelpToken(args[0]) {
			writeConfigUsage(out, color)
			return 0
		}
		fmt.Fprintf(errw, "yolo config drift: unexpected argument %q\n", args[0])
		return 2
	}

	// Empty workspace → WorkspaceConfigDrift defaults to cwd, which is /workspace
	// in a container jail and the invoking dir on the host — the place the baseline
	// and the live workspace config both live.
	diffLines, hasDrift, ok, err := config.WorkspaceConfigDrift("", recordSetupName())
	pr := richtext.Printer{W: out, Color: color}
	if errors.Is(err, config.ErrBaselineReplaced) {
		// A macos-user session, whose workspace was launched again after it started: that
		// launch froze its own config in the file, so neither answer would be about this one.
		pr.Printf("[yellow]Cannot determine drift[/yellow] — this workspace was launched again " +
			"after this session started, and that launch replaced the config this session was " +
			"started from. Exit and relaunch this session to compare against it.")
		return 4
	}
	if err != nil {
		fmt.Fprintf(errw, "yolo config drift: %v\n", err)
		return 1
	}
	if !ok {
		pr.Printf("[yellow]No boot baseline found[/yellow] — this does not look like a jail " +
			"started by a yolo that writes one (or it was started before this feature). " +
			"Cannot determine drift.")
		return 4
	}
	if !hasDrift {
		pr.Printf("[green]In sync[/green] — the workspace config on disk matches the config this " +
			"jail has. No restart needed for config reasons.")
		printUserScopeDriftLimit(pr)
		return 0
	}
	pr.Printf("[bold yellow]Workspace config has drifted since this jail started.[/bold yellow]")
	pr.Printf("[dim]Run `yolo config apply` on the host to approve these changes and apply what the " +
		"running jail can take; the rest waits for a restart (yolo stop, then yolo).[/dim]")
	pr.Printf("")
	for _, line := range diffLines {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			pr.Printf("[dim]%s[/dim]", line)
		case strings.HasPrefix(line, "+"):
			pr.Printf("[green]%s[/green]", line)
		case strings.HasPrefix(line, "-"):
			pr.Printf("[red]%s[/red]", line)
		case strings.HasPrefix(line, "@@"):
			pr.Printf("[cyan]%s[/cyan]", line)
		default:
			pr.Print(line)
		}
	}
	printUserScopeDriftLimit(pr)
	return 3
}

// printUserScopeDriftLimit names the scope this command does NOT compare — in a jail only.
//
// OQ-LP9 R7: the inherited user scope is launch-frozen, so a host-side user-config edit is
// invisible until the next launch and this command cannot detect it (there is no host file in
// here to diff — the jail's user scope is a generated render). Saying so is the whole point:
// an agent that reads "In sync" and concludes nothing changed anywhere would go on to debug
// a stale `packs` list or a missing loophole as if it were a code problem.
//
// Printed on BOTH the in-sync and drifted paths, because the limit is a property of the
// command rather than of the result. Not printed on the host, where the user config is right
// there and live. Exit codes are untouched: the limit is not itself drift, and an agent keying
// on 0/3/4 must keep working.
func printUserScopeDriftLimit(pr richtext.Printer) {
	if os.Getenv("YOLO_VERSION") == "" {
		return
	}
	pr.Printf("")
	pr.Printf("[dim]Note: this compares the WORKSPACE config only. Your user-level config " +
		"(in ~/.config/yolo-jail on the host) reaches this jail as a generated, " +
		"filtered snapshot taken at launch, so an edit to it is not visible in here and not " +
		"detectable as drift — it applies on the next launch. `yolo config dump` shows the " +
		"effective config this jail is actually running under.[/dim]")
}

// configDump prints the full COMPUTED config as canonical snapshot JSON — the same
// form the startup config-change diff validates against (sorted keys, ASCII-escaped,
// 2-space indent). This is the effective, merged config yolo actually assembled: the
// authoritative machine-readable answer to "what config is this jail running under".
//
// In a jail this is the boot snapshot read verbatim (LoadConfig prefers it); on the
// host it is the freshly assembled user+workspace merge. Either way it is the canonical
// serialization, so its bytes are stable and diffable.
func configDump(args []string, out, errw io.Writer) int {
	if len(args) > 0 {
		if isHelpToken(args[0]) {
			writeConfigUsage(out, colorForWriter(out))
			return 0
		}
		fmt.Fprintf(errw, "yolo config dump: unexpected argument %q\n", args[0])
		return 2
	}
	cfg, err := config.LoadConfig("", false, func(string) {})
	if err != nil {
		fmt.Fprintf(errw, "yolo config dump: %v\n", err)
		return 1
	}
	j, err := config.SnapshotJSON(config.RedactPrivateEnvValues(cfg))
	if err != nil {
		fmt.Fprintf(errw, "yolo config dump: %v\n", err)
		return 1
	}
	fmt.Fprintln(out, j)
	return 0
}

// driftReport is `yolo config drift --json`'s contract (zero-restart-live-operation.md §2.4, ZRL-D5).
// Fields are declared in sorted key order, and changes are sorted by key, so the bytes are stable.
// Exit codes are the same as the human form: 0 in_sync, 3 drifted, 4 indeterminate.
type driftReport struct {
	Backend          string        `json:"backend"`
	Changes          []driftChange `json:"changes"`
	ContractTags     []string      `json:"contract_tags"`
	Setup            string        `json:"setup"`
	Status           string        `json:"status"`
	UserScopeChecked bool          `json:"user_scope_checked"`
}

// driftChange is one top-level key whose value differs from the launch baseline.
type driftChange struct {
	Bucket      int    `json:"bucket"`
	Key         string `json:"key"`
	NextCommand string `json:"next_command"`
	Outcome     string `json:"outcome"`
	Reason      string `json:"reason"`
}

// configDriftJSON reports drift as the sorted contract. Classification is pure: it reads the
// frozen baseline, the workspace config on disk, and the frozen launch facts below, and never a
// failure cache (ZRL-D9). user_scope_checked is false everywhere, because this command compares
// the workspace config only (see printUserScopeDriftLimit).
func configDriftJSON(out, errw io.Writer) int {
	setup := workspaceSetup()
	inJail := config.InJail()
	tags := run.DriftContractTags(inJail, os.Getenv(entrypoint.ContractTagsEnv))
	report := driftReport{
		Backend:          driftBackendName(setup.Backend()),
		Changes:          []driftChange{},
		ContractTags:     tags,
		Setup:            setup.Name,
		UserScopeChecked: false,
	}
	_, hasDrift, ok, err := config.WorkspaceConfigDrift("", recordSetupName())
	code := 0
	switch {
	case errors.Is(err, config.ErrBaselineReplaced):
		report.Status = "indeterminate"
		code = 4
	case err != nil:
		fmt.Fprintf(errw, "yolo config drift: %v\n", err)
		return 1
	case !ok:
		report.Status = "indeterminate"
		code = 4
	case !hasDrift:
		report.Status = "in_sync"
	default:
		report.Status = "drifted"
		code = 3
		keys, err := config.WorkspaceConfigDriftKeys("", recordSetupName())
		if err != nil {
			fmt.Fprintf(errw, "yolo config drift: %v\n", err)
			return 1
		}
		report.Changes = driftChanges(keys, driftTimingContext(setup.Backend(), inJail, tags))
	}
	j, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		fmt.Fprintf(errw, "yolo config drift: %v\n", err)
		return 1
	}
	fmt.Fprintln(out, string(j))
	return code
}

// driftBackendName maps a setup's backend ("" for host) to the name the contract reports.
func driftBackendName(backend string) string {
	if backend == "" {
		return string(changetiming.Host)
	}
	return backend
}

// driftTimingContext is the frozen launch facts a drift classification reads. Inside a jail they
// come from the frozen contract tags and the setup's own backend; the live-capability facts
// (live mounts, live scope, live resources) are left false, because a jail records no proof of
// them and a claim of "applied now" the runtime never proved would be a false report. A false
// fact only ever reports the later, restart timing.
func driftTimingContext(backend string, inJail bool, tags []string) changetiming.Context {
	ctx := changetiming.Context{Backend: driftTimingBackend(backend), PackageDelivery: changetiming.BakedImage}
	if ctx.Backend == changetiming.MacOSUser {
		ctx.PackageDelivery = changetiming.StoreDelivered
	}
	ctx.Rebuild = ctx.PackageDelivery == changetiming.BakedImage
	if inJail {
		for _, t := range tags {
			switch t {
			case run.DriftSessionInputsTag:
				ctx.SessionInputs = true
			case run.DriftLiveBrokerAsksTag:
				ctx.LiveBrokerAsks = true
			}
		}
	} else {
		ctx.SessionInputs = true
		ctx.LiveBrokerAsks = true
	}
	return ctx
}

// driftTimingBackend maps a setup's backend name to the timing backend, "" being host.
func driftTimingBackend(backend string) changetiming.Backend {
	switch backend {
	case "podman":
		return changetiming.Podman
	case "container":
		return changetiming.AppleContainer
	case "macos-user":
		return changetiming.MacOSUser
	}
	return changetiming.Host
}

// driftChanges classifies each drifted key, sorted by key. A key the timing contract does not know
// reports bucket 0 and outcome "unknown", naming the error, rather than a guessed timing.
func driftChanges(keys []string, ctx changetiming.Context) []driftChange {
	out := make([]driftChange, 0, len(keys))
	for _, key := range keys {
		c := ctx
		c.UserScopeOnly = config.WorkspaceUserScopeOnlyKey(key)
		row, err := changetiming.Classify(key, c)
		if err != nil {
			out = append(out, driftChange{Key: key, Outcome: "unknown", Reason: err.Error()})
			continue
		}
		bucket, _ := changetiming.AuditBucketOf(key)
		out = append(out, driftChange{
			Bucket: int(bucket), Key: key, Outcome: string(row.Outcome),
			Reason: row.Reason, NextCommand: driftNextCommand(row),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// driftNextCommand is the single easiest next step for one drifted key's outcome.
func driftNextCommand(row changetiming.Row) string {
	switch row.Outcome {
	case changetiming.AppliedNow:
		if row.Backend == changetiming.Host {
			return "yolo host apply"
		}
		return "yolo config apply"
	case changetiming.NextSession:
		return "yolo"
	case changetiming.AtNextRestart, changetiming.RestartAndRebuild:
		return "yolo stop, then yolo"
	}
	return ""
}
